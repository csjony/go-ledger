package ledger_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/csjony/go-ledger/internal/ledger"
	"github.com/csjony/go-ledger/internal/testdb"
)

var ctx = context.Background()

func account(t *testing.T, l *ledger.Ledger, name, currency string, overdraft bool) ledger.Account {
	t.Helper()
	a, err := l.CreateAccount(ctx, ledger.NewAccount{Name: name, Currency: currency, AllowOverdraft: overdraft})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func balance(t *testing.T, l *ledger.Ledger, id int64) int64 {
	t.Helper()
	a, err := l.GetAccount(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return a.Balance
}

// funded returns a "bank" account that may go negative (where money enters
// the system) and a customer account holding the given amount.
func funded(t *testing.T, l *ledger.Ledger, amount int64) (bank, alice ledger.Account) {
	t.Helper()
	bank = account(t, l, "bank", "EUR", true)
	alice = account(t, l, "alice", "EUR", false)
	_, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{
		IdempotencyKey: "fund-alice", FromAccountID: bank.ID, ToAccountID: alice.ID, Amount: amount, Currency: "EUR",
	})
	if err != nil {
		t.Fatal(err)
	}
	return bank, alice
}

func TestTransferMovesMoneyAndBooksBalance(t *testing.T) {
	l := testdb.New(t)
	bank, alice := funded(t, l, 10_000)
	bob := account(t, l, "bob", "EUR", false)

	tr, replayed, err := l.CreateTransfer(ctx, ledger.NewTransfer{
		IdempotencyKey: "t1", FromAccountID: alice.ID, ToAccountID: bob.ID, Amount: 2_500, Currency: "EUR",
	})
	if err != nil || replayed {
		t.Fatalf("transfer: %v replayed=%v", err, replayed)
	}
	if got := balance(t, l, alice.ID); got != 7_500 {
		t.Errorf("alice = %d, want 7500", got)
	}
	if got := balance(t, l, bob.ID); got != 2_500 {
		t.Errorf("bob = %d, want 2500", got)
	}
	if got := balance(t, l, bank.ID); got != -10_000 {
		t.Errorf("bank = %d, want -10000", got)
	}
	entries, err := l.ListEntries(ctx, alice.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].TransferID != tr.ID || entries[0].Amount != -2_500 {
		t.Errorf("unexpected entries for alice: %+v", entries)
	}
	if err := l.CheckInvariants(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestInsufficientFundsIsDeclinedAndMovesNothing(t *testing.T) {
	l := testdb.New(t)
	_, alice := funded(t, l, 1_000)
	bob := account(t, l, "bob", "EUR", false)
	req := ledger.NewTransfer{IdempotencyKey: "too-much", FromAccountID: alice.ID, ToAccountID: bob.ID, Amount: 1_001, Currency: "EUR"}

	tr, _, err := l.CreateTransfer(ctx, req)
	if !errors.Is(err, ledger.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}
	if tr.Status != "declined" || tr.DeclineReason != ledger.ReasonInsufficientFunds {
		t.Errorf("declined transfer = %+v", tr)
	}
	if got := balance(t, l, alice.ID); got != 1_000 {
		t.Errorf("alice = %d, want 1000", got)
	}
	detail, err := l.GetTransferDetail(ctx, tr.ID)
	if err != nil || len(detail.Entries) != 0 || len(detail.Events) != 1 || detail.Events[0].Type != "transfer.declined" {
		t.Errorf("a declined transfer has no entries and one event: %+v %v", detail, err)
	}
	// Retrying gives the same decline back, even after the money arrives.
	again, replayed, err := l.CreateTransfer(ctx, req)
	if !errors.Is(err, ledger.ErrInsufficientFunds) || !replayed || again.ID != tr.ID {
		t.Errorf("retry of a decline: id=%d replayed=%v err=%v", again.ID, replayed, err)
	}
	if err := l.CheckInvariants(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFrozenAccountsDecline(t *testing.T) {
	l := testdb.New(t)
	_, alice := funded(t, l, 1_000)
	bob := account(t, l, "bob", "EUR", false)
	if _, err := l.SetFrozen(ctx, bob.ID, true); err != nil {
		t.Fatal(err)
	}
	tr, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{IdempotencyKey: "to-frozen", FromAccountID: alice.ID,
		ToAccountID: bob.ID, Amount: 10, Currency: "EUR"})
	if !errors.Is(err, ledger.ErrAccountFrozen) || tr.DeclineReason != ledger.ReasonAccountFrozen {
		t.Fatalf("err = %v, transfer = %+v", err, tr)
	}
	events, _ := l.ListEvents(ctx, ledger.EventFilter{Type: "account.frozen"})
	if len(events) != 1 || events[0].SubjectID != bob.ID {
		t.Errorf("freezing writes an account.frozen event, got %+v", events)
	}
}

func TestReverseOnceAndOnlyPosted(t *testing.T) {
	l := testdb.New(t)
	_, alice := funded(t, l, 1_000)
	bob := account(t, l, "bob", "EUR", false)
	tr, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{IdempotencyKey: "buy", FromAccountID: alice.ID,
		ToAccountID: bob.ID, Amount: 400, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	rev, _, err := l.Reverse(ctx, tr.ID, "")
	if err != nil || rev.ReversesID == nil || *rev.ReversesID != tr.ID {
		t.Fatalf("reverse: %+v %v", rev, err)
	}
	if balance(t, l, alice.ID) != 1_000 || balance(t, l, bob.ID) != 0 {
		t.Error("a reversal moves the money back")
	}
	// The same call again is a replay; a new key is refused.
	if again, replayed, err := l.Reverse(ctx, tr.ID, ""); err != nil || !replayed || again.ID != rev.ID {
		t.Errorf("retry: %v replayed=%v", err, replayed)
	}
	if _, _, err := l.Reverse(ctx, tr.ID, "other-key"); !errors.Is(err, ledger.ErrAlreadyReversed) {
		t.Errorf("second reversal: err = %v, want ErrAlreadyReversed", err)
	}
	if _, _, err := l.Reverse(ctx, rev.ID, ""); !errors.Is(err, ledger.ErrNotReversible) {
		t.Errorf("reversing a reversal: err = %v, want ErrNotReversible", err)
	}
	got, _ := l.GetTransfer(ctx, tr.ID)
	if got.ReversedByID == nil || *got.ReversedByID != rev.ID {
		t.Errorf("original should point at its reversal: %+v", got)
	}
	if err := l.CheckInvariants(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestCurrencyMustMatch(t *testing.T) {
	l := testdb.New(t)
	_, alice := funded(t, l, 1_000)
	usd := account(t, l, "usd", "USD", false)
	_, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{
		IdempotencyKey: "fx", FromAccountID: alice.ID, ToAccountID: usd.ID, Amount: 10, Currency: "EUR",
	})
	if !errors.Is(err, ledger.ErrCurrencyMismatch) {
		t.Fatalf("err = %v, want ErrCurrencyMismatch", err)
	}
}

func TestRetryWithSameKeyMovesMoneyOnce(t *testing.T) {
	l := testdb.New(t)
	_, alice := funded(t, l, 1_000)
	bob := account(t, l, "bob", "EUR", false)
	req := ledger.NewTransfer{IdempotencyKey: "pay-1", FromAccountID: alice.ID, ToAccountID: bob.ID, Amount: 300, Currency: "EUR"}

	first, _, err := l.CreateTransfer(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	again, replayed, err := l.CreateTransfer(ctx, req)
	if err != nil || !replayed || again.ID != first.ID {
		t.Fatalf("retry: id=%d replayed=%v err=%v", again.ID, replayed, err)
	}
	if got := balance(t, l, bob.ID); got != 300 {
		t.Errorf("bob = %d, want 300 (money moved once)", got)
	}

	req.Amount = 999
	if _, _, err := l.CreateTransfer(ctx, req); !errors.Is(err, ledger.ErrIdempotencyConflict) {
		t.Errorf("same key, different amount: err = %v, want ErrIdempotencyConflict", err)
	}
}

func TestValidation(t *testing.T) {
	l := testdb.New(t)
	var verr *ledger.ValidationError
	cases := []ledger.NewTransfer{
		{IdempotencyKey: "", FromAccountID: 1, ToAccountID: 2, Amount: 1, Currency: "EUR"},
		{IdempotencyKey: "k", FromAccountID: 1, ToAccountID: 1, Amount: 1, Currency: "EUR"},
		{IdempotencyKey: "k", FromAccountID: 1, ToAccountID: 2, Amount: 0, Currency: "EUR"},
		{IdempotencyKey: "k", FromAccountID: 1, ToAccountID: 2, Amount: 1, Currency: "euro"},
	}
	for i, c := range cases {
		if _, _, err := l.CreateTransfer(ctx, c); !errors.As(err, &verr) {
			t.Errorf("case %d: err = %v, want ValidationError", i, err)
		}
	}
	if _, err := l.CreateAccount(ctx, ledger.NewAccount{Name: " ", Currency: "EUR"}); !errors.As(err, &verr) {
		t.Errorf("blank name: err = %v, want ValidationError", err)
	}
}

// Many transfers at once in both directions: no deadlocks, no lost updates,
// no account below zero, and the books still balance.
func TestConcurrentTransfersKeepBooksBalanced(t *testing.T) {
	l := testdb.New(t)
	bank := account(t, l, "bank", "EUR", true)
	a := account(t, l, "a", "EUR", false)
	b := account(t, l, "b", "EUR", false)
	for i, acc := range []ledger.Account{a, b} {
		if _, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{
			IdempotencyKey: fmt.Sprintf("fund-%d", i), FromAccountID: bank.ID, ToAccountID: acc.ID, Amount: 1_000, Currency: "EUR",
		}); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			from, to := a, b
			if i%2 == 1 {
				from, to = b, a
			}
			_, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{
				IdempotencyKey: fmt.Sprintf("c-%d", i), FromAccountID: from.ID, ToAccountID: to.ID, Amount: 37, Currency: "EUR",
			})
			if err != nil && !errors.Is(err, ledger.ErrInsufficientFunds) {
				// Declines are expected when one side runs out.
				t.Errorf("transfer %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	if total := balance(t, l, a.ID) + balance(t, l, b.ID); total != 2_000 {
		t.Errorf("a + b = %d, want 2000", total)
	}
	if err := l.CheckInvariants(ctx); err != nil {
		t.Fatal(err)
	}
}

// The same request fired at once from many clients creates exactly one transfer.
func TestConcurrentRetriesCreateOneTransfer(t *testing.T) {
	l := testdb.New(t)
	_, alice := funded(t, l, 1_000)
	bob := account(t, l, "bob", "EUR", false)
	req := ledger.NewTransfer{IdempotencyKey: "same", FromAccountID: alice.ID, ToAccountID: bob.ID, Amount: 100, Currency: "EUR"}

	var wg sync.WaitGroup
	ids := make([]int64, 20)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tr, _, err := l.CreateTransfer(ctx, req)
			if err != nil {
				t.Errorf("request %d: %v", i, err)
				return
			}
			ids[i] = tr.ID
		}(i)
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] {
			t.Fatalf("got different transfer ids %v", ids)
		}
	}
	if got := balance(t, l, bob.ID); got != 100 {
		t.Errorf("bob = %d, want 100", got)
	}
}

func TestStressTestTransfersCanBeLeftOut(t *testing.T) {
	l := testdb.New(t)
	_, alice := funded(t, l, 10_000)
	bob := account(t, l, "bob", "EUR", false)
	for i, key := range []string{"real-1", ledger.TestKeyPrefix + "a", ledger.TestKeyPrefix + "b"} {
		if _, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{
			IdempotencyKey: key, FromAccountID: alice.ID, ToAccountID: bob.ID, Amount: int64(100 * (i + 1)), Currency: "EUR",
		}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := l.ListTransfers(ctx, ledger.TransferFilter{})
	if err != nil {
		t.Fatal(err)
	}
	shown, err := l.ListTransfers(ctx, ledger.TransferFilter{HideTests: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 || len(shown) != 2 {
		t.Fatalf("listed %d transfers in all and %d without tests, want 4 and 2", len(all), len(shown))
	}
	s, err := l.Stats(ctx, 14)
	if err != nil {
		t.Fatal(err)
	}
	if s.Posted24h != 2 || s.Tests24h != 2 || s.Volume24h["EUR"] != 10_100 {
		t.Fatalf("stats: posted %d, tests %d, volume %d; want 2, 2 and 10100", s.Posted24h, s.Tests24h, s.Volume24h["EUR"])
	}
	if err := l.CheckInvariants(ctx); err != nil {
		t.Fatal(err)
	}
}

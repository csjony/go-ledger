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

func TestInsufficientFundsWritesNothing(t *testing.T) {
	l := testdb.New(t)
	_, alice := funded(t, l, 1_000)
	bob := account(t, l, "bob", "EUR", false)

	_, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{
		IdempotencyKey: "too-much", FromAccountID: alice.ID, ToAccountID: bob.ID, Amount: 1_001, Currency: "EUR",
	})
	if !errors.Is(err, ledger.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}
	if got := balance(t, l, alice.ID); got != 1_000 {
		t.Errorf("alice = %d, want 1000", got)
	}
	if _, err := l.GetTransfer(ctx, 2); !errors.Is(err, ledger.ErrNotFound) {
		t.Errorf("a failed transfer must not be stored, got %v", err)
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

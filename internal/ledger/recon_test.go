package ledger_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/csjony/go-ledger/internal/ledger"
	"github.com/csjony/go-ledger/internal/testdb"
)

func TestReconcileFindsEachKindOfDifference(t *testing.T) {
	l := testdb.New(t)
	bank, alice := funded(t, l, 10_000) // key fund-alice: bank -100.00
	for i, amount := range []int64{1_000, 2_000, 3_000} {
		if _, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{IdempotencyKey: fmt.Sprintf("po-%d", i),
			FromAccountID: alice.ID, ToAccountID: bank.ID, Amount: amount, Currency: "EUR"}); err != nil {
			t.Fatal(err)
		}
	}
	day := time.Now().UTC().Format("2006-01-02")
	csv := "date,reference,amount\n" +
		day + ",fund-alice,-100.00\n" + // matches
		day + ",po-0,10.00\n" + // matches
		day + ",po-1,21.00\n" + // the bank says 21, the ledger 20
		day + ",FEE-1,-4.90\n" // only the bank knows; po-2 is only in the ledger
	lines, err := ledger.ParseStatement(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := l.Reconcile(ctx, bank.ID, lines)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"matched": 2, "amount_mismatch": 1, "missing_in_ledger": 1, "missing_in_statement": 1}
	for k, v := range want {
		if rep.Counts[k] != v {
			t.Errorf("%s = %d, want %d (%+v)", k, rep.Counts[k], v, rep.Counts)
		}
	}
	if rep.Difference != (-10000+1000+2100-490)-(-10000+1000+2000+3000) {
		t.Errorf("difference = %d", rep.Difference)
	}
	if _, err := ledger.ParseStatement(strings.NewReader("date,amount\n2026-01-01,1\n")); err == nil {
		t.Error("a statement without a reference column is refused")
	}
}

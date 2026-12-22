package demo_test

import (
	"context"
	"testing"

	"github.com/csjony/go-ledger/internal/demo"
	"github.com/csjony/go-ledger/internal/testdb"
)

func TestSeedTwiceGivesTheSameBalancedBooks(t *testing.T) {
	ctx := context.Background()
	l := testdb.New(t)
	for range 2 {
		if err := demo.Seed(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	accounts, err := l.ListAccounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 7 || accounts[0].ID != 1 {
		t.Fatalf("got %d accounts starting at %d, want 7 starting at 1", len(accounts), accounts[0].ID)
	}
	if accounts[1].Name != "Ana's wallet" || accounts[1].Balance != 250000-480-95000+2350-1500 {
		t.Errorf("Ana: %+v", accounts[1])
	}
	transfers, err := l.ListTransfers(ctx, 0)
	if err != nil || len(transfers) != 9 || transfers[0].ID != 9 {
		t.Fatalf("transfers: %d, %v", len(transfers), err)
	}
	if err := l.CheckInvariants(ctx); err != nil {
		t.Fatal(err)
	}
}

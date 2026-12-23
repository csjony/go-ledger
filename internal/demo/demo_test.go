package demo_test

import (
	"context"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/csjony/go-ledger/internal/demo"
	"github.com/csjony/go-ledger/internal/ledger"
	"github.com/csjony/go-ledger/internal/testdb"
)

func TestSeedTellsTwoWeeksAndBalances(t *testing.T) {
	ctx := context.Background()
	l := testdb.New(t)
	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	for range 2 {
		if err := demo.Seed(ctx, l, demo.Options{Now: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.CheckInvariants(ctx); err != nil {
		t.Fatal(err)
	}
	accounts, err := l.ListAccounts(ctx)
	if err != nil || len(accounts) != 15 || accounts[0].Name != "Settlement (bank)" {
		t.Fatalf("accounts: %d %v", len(accounts), err)
	}
	customers, _ := l.ListCustomers(ctx, "")
	if len(customers) != 12 {
		t.Errorf("customers = %d, want 12", len(customers))
	}
	posted, _ := l.ListTransfers(ctx, ledger.TransferFilter{Status: "posted", Limit: 200})
	declined, _ := l.ListTransfers(ctx, ledger.TransferFilter{Status: "declined", Limit: 200})
	if len(posted) < 200 || len(declined) == 0 {
		t.Errorf("posted %d, declined %d", len(posted), len(declined))
	}
	if declined[0].DeclineReason != ledger.ReasonAccountFrozen {
		t.Errorf("the newest decline is the frozen wallet: %+v", declined[0])
	}
	eps, _ := l.ListEndpoints(ctx)
	if len(eps) != 3 || eps[0].Pending == 0 {
		t.Errorf("endpoints with today's deliveries: %+v", eps)
	}
	if err := demo.Traffic(ctx, l, rand.New(rand.NewPCG(1, 2))); err != nil {
		t.Fatal(err)
	}
	if err := l.CheckInvariants(ctx); err != nil {
		t.Fatal(err)
	}
}

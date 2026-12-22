// Package demo loads made-up accounts and transfers for the public demo.
// The server only calls it with LEDGER_DEMO=true; every start begins from the same books.
package demo

import (
	"context"
	"fmt"

	"github.com/csjony/go-ledger/internal/ledger"
)

type account struct {
	name      string
	currency  string
	overdraft bool
}

// Accounts in the order they are created, so their ids are 1, 2, 3...
var accounts = []account{
	{"Funding (bank)", "EUR", true},
	{"Ana's wallet", "EUR", false},
	{"Ben's wallet", "EUR", false},
	{"Café Lumen", "EUR", false},
	{"Rent escrow", "EUR", false},
	{"Funding (US bank)", "USD", true},
	{"Grace's wallet (USD)", "USD", false},
}

type transfer struct {
	from, to int64
	amount   int64 // cents
	currency string
	what     string
}

var transfers = []transfer{
	{1, 2, 250000, "EUR", "Salary"},
	{1, 3, 180000, "EUR", "Salary"},
	{2, 4, 480, "EUR", "Flat white and a croissant"},
	{2, 5, 95000, "EUR", "December rent"},
	{3, 2, 2350, "EUR", "Half of the concert tickets"},
	{3, 4, 1290, "EUR", "Lunch"},
	{6, 7, 320000, "USD", "Salary"},
	{2, 3, 1500, "EUR", "Pizza night"},
	{4, 1, 1500, "EUR", "Card takings paid out"},
}

// Seed empties the ledger and loads the demo books.
func Seed(ctx context.Context, l *ledger.Ledger) error {
	if err := l.DeleteEverything(ctx); err != nil {
		return err
	}
	for _, a := range accounts {
		if _, err := l.CreateAccount(ctx, ledger.NewAccount{Name: a.name, Currency: a.currency, AllowOverdraft: a.overdraft}); err != nil {
			return fmt.Errorf("demo account %q: %w", a.name, err)
		}
	}
	for i, t := range transfers {
		_, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{
			IdempotencyKey: fmt.Sprintf("demo-%02d", i+1),
			FromAccountID:  t.from, ToAccountID: t.to, Amount: t.amount, Currency: t.currency, Description: t.what,
		})
		if err != nil {
			return fmt.Errorf("demo transfer %d: %w", i+1, err)
		}
	}
	return nil
}

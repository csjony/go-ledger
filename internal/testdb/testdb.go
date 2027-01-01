// Package testdb gives tests a clean ledger on a real PostgreSQL database.
package testdb

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/csjony/go-ledger/internal/ledger"
)

// New connects to TEST_DATABASE_URL, drops the ledger tables and migrates
// from scratch. Tests are skipped when the variable isn't set.
func New(t *testing.T) *ledger.Ledger {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP TABLE IF EXISTS webhook_attempts, webhook_deliveries, webhook_endpoints, events,
		entries, transfers, accounts, customers, api_keys CASCADE`); err != nil {
		t.Fatal(err)
	}
	l := ledger.New(pool)
	if err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return l
}

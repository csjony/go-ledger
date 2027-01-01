package ledger_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/csjony/go-ledger/internal/ledger"
	"github.com/csjony/go-ledger/internal/testdb"
)

// The database itself refuses what the code would never do.
func TestHistoryCannotBeRewritten(t *testing.T) {
	l := testdb.New(t)
	bank, alice := funded(t, l, 1_000)
	for name, sql := range map[string]string{
		"edit an entry":     `UPDATE entries SET amount = amount * 2`,
		"delete an entry":   `DELETE FROM entries`,
		"edit a transfer":   `UPDATE transfers SET amount = 1`,
		"delete a transfer": `DELETE FROM transfers`,
	} {
		if _, err := l.Pool().Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: err = %v, want a refusal", name, err)
		}
	}

	// A transfer with only one side can't be committed.
	tx, err := l.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // the commit below is meant to fail
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO transfers (idempotency_key, from_account_id, to_account_id, amount, currency)
		VALUES ('one-sided', $1, $2, 100, 'EUR') RETURNING id`, bank.ID, alice.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO entries (transfer_id, account_id, amount) VALUES ($1, $2, 100)`, id, alice.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err == nil || !strings.Contains(err.Error(), "not zero") {
		t.Errorf("one-sided transfer: err = %v, want a refusal at commit", err)
	}
	if err := l.CheckInvariants(ctx); err != nil {
		t.Error(err)
	}
}

// Several copies of the service may start at the same moment.
func TestMigrateTogether(t *testing.T) {
	l := testdb.New(t)
	if _, err := l.Pool().Exec(ctx, `DROP TABLE webhook_attempts, webhook_deliveries, webhook_endpoints, events,
		entries, transfers, accounts, customers, api_keys CASCADE`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := l.Migrate(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestAPIKeys(t *testing.T) {
	l := testdb.New(t)
	key, k, err := l.CreateKey(ctx, "checkout", []string{ledger.ScopeRead, ledger.ScopeWrite})
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := l.Pool().QueryRow(ctx, `SELECT row_to_json(api_keys)::text FROM api_keys`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, key[len(k.Prefix):]) {
		t.Error("the table holds the key itself")
	}
	got, err := l.Authenticate(ctx, key)
	if err != nil || got.ID != k.ID || !got.Allows(ledger.ScopeWrite) || got.Allows(ledger.ScopeAdmin) {
		t.Errorf("authenticate: %+v %v", got, err)
	}
	if _, err := l.Authenticate(ctx, key+"0"); err != ledger.ErrBadKey {
		t.Errorf("wrong key: %v", err)
	}
	if err := l.RevokeKey(ctx, k.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Authenticate(ctx, key); err != ledger.ErrBadKey {
		t.Errorf("revoked key: %v", err)
	}
	if err := l.RevokeKey(ctx, k.ID); err != ledger.ErrNotFound {
		t.Errorf("revoking twice: %v", err)
	}
	for _, scopes := range [][]string{nil, {"root"}} {
		if _, _, err := l.CreateKey(ctx, "x", scopes); err == nil {
			t.Errorf("scopes %v accepted", scopes)
		}
	}
}

// One endpoint that hangs must not keep the others waiting.
func TestSlowEndpointHoldsUpOnlyItself(t *testing.T) {
	l := testdb.New(t)
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)
	arrived := make(chan struct{}, 8)
	quick := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { arrived <- struct{}{} }))
	defer quick.Close()
	for _, u := range []string{slow.URL, quick.URL} {
		if _, err := l.CreateEndpoint(ctx, ledger.NewEndpoint{URL: u, Events: []string{"*"}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	funded(t, l, 500)
	go l.DeliverDue(ctx, ledger.NewClient(true), 20) //nolint:errcheck // the slow one times out
	select {
	case <-arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("the quick endpoint waited for the slow one")
	}
}

// Workers that run side by side share the work and never send the same delivery twice.
func TestWorkersShareDeliveries(t *testing.T) {
	l := testdb.New(t)
	var mu sync.Mutex
	seen := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen[r.Header.Get("Ledger-Event-Id")]++
	}))
	defer srv.Close()
	if _, err := l.CreateEndpoint(ctx, ledger.NewEndpoint{URL: srv.URL, Events: []string{"*"}}, nil); err != nil {
		t.Fatal(err)
	}
	bank, alice := funded(t, l, 500)
	for i := range 59 {
		if _, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{IdempotencyKey: "w" + string(rune('A'+i)),
			FromAccountID: bank.ID, ToAccountID: alice.ID, Amount: 1, Currency: "EUR"}); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 10 {
				if _, err := l.DeliverDue(ctx, ledger.NewClient(true), 7); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if len(seen) != 60 {
		t.Errorf("%d events arrived, want 60", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("event %s arrived %d times", id, n)
		}
	}
}

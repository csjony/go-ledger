package httpapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/csjony/go-ledger/internal/httpapi"
	"github.com/csjony/go-ledger/internal/testdb"
)

// Every route, and the scope it needs. A route missing here, or added without a scope,
// fails the test below.
var scopes = map[string]string{
	"GET /stats": "read", "GET /metrics": "read", "GET /healthz?deep=1": "read",
	"GET /customers": "read", "POST /customers": "write", "GET /customers/1": "read",
	"GET /accounts": "read", "POST /accounts": "write", "GET /accounts/1": "read",
	"PATCH /accounts/1": "admin", "GET /accounts/1/entries": "read",
	"GET /transfers": "read", "POST /transfers": "write", "GET /transfers/1": "read", "POST /transfers/1/reverse": "write",
	"GET /events": "read", "GET /webhooks/endpoints": "admin", "POST /webhooks/endpoints": "admin",
	"PATCH /webhooks/endpoints/1": "admin", "DELETE /webhooks/endpoints/1": "admin",
	"GET /webhooks/deliveries": "read", "GET /webhooks/deliveries/1": "read", "POST /webhooks/deliveries/1/retry": "admin",
	"POST /reconciliations": "read", "GET /sandbox/statement.csv": "read", "GET /sandbox/receiver/log": "read",
}

func TestEveryRouteNeedsItsScope(t *testing.T) {
	l := testdb.New(t)
	h := httpapi.New(l, slog.New(slog.NewTextHandler(io.Discard, nil)))
	keys := map[string]string{}
	for _, s := range []string{"read", "write", "admin"} {
		key, _, err := l.CreateKey(t.Context(), s, []string{s})
		if err != nil {
			t.Fatal(err)
		}
		keys[s] = key
	}
	status := func(route, key string) int {
		method, path, _ := strings.Cut(route, " ")
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for route, needs := range scopes {
		if got := status(route, ""); got != http.StatusUnauthorized {
			t.Errorf("%s without a key: %d, want 401", route, got)
		}
		if got := status(route, "ledger_guess"); got != http.StatusUnauthorized {
			t.Errorf("%s with a made-up key: %d, want 401", route, got)
		}
		for scope, key := range keys {
			got := status(route, key)
			if scope != needs && got != http.StatusForbidden {
				t.Errorf("%s with %s: %d, want 403", route, scope, got)
			}
			if scope == needs && (got == http.StatusForbidden || got == http.StatusUnauthorized) {
				t.Errorf("%s with %s: %d, want it let in", route, scope, got)
			}
		}
	}
	for _, open := range []string{"GET /", "GET /healthz", "GET /config"} {
		if got := status(open, ""); got != http.StatusOK {
			t.Errorf("%s: %d, want 200 without a key", open, got)
		}
	}
}

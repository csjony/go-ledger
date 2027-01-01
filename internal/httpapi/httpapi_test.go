package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/csjony/go-ledger/internal/httpapi"
	"github.com/csjony/go-ledger/internal/testdb"
)

func do(t *testing.T, h http.Handler, method, path, key, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestTransferOverHTTP(t *testing.T) {
	h := httpapi.New(testdb.New(t), slog.New(slog.NewTextHandler(io.Discard, nil)), httpapi.Options{NoAuth: true})

	rec, _ := do(t, h, "POST", "/accounts", "", `{"name":"bank","currency":"EUR","allow_overdraft":true}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create bank: %d %s", rec.Code, rec.Body)
	}
	do(t, h, "POST", "/accounts", "", `{"name":"alice","currency":"EUR"}`)

	body := `{"from_account_id":1,"to_account_id":2,"amount":500,"currency":"EUR"}`
	if rec, _ := do(t, h, "POST", "/transfers", "", body); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("missing Idempotency-Key: got %d, want 422", rec.Code)
	}
	if rec, _ := do(t, h, "POST", "/transfers", "k1", body); rec.Code != http.StatusCreated {
		t.Fatalf("transfer: %d %s", rec.Code, rec.Body)
	}
	rec, _ = do(t, h, "POST", "/transfers", "k1", body)
	if rec.Code != http.StatusOK || rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Errorf("retry: got %d replayed=%q", rec.Code, rec.Header().Get("Idempotent-Replayed"))
	}

	_, acc := do(t, h, "GET", "/accounts/2", "", "")
	if acc["balance"] != float64(500) {
		t.Errorf("alice balance = %v, want 500", acc["balance"])
	}
	if rec, _ := do(t, h, "GET", "/accounts/99", "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown account: got %d, want 404", rec.Code)
	}
	if rec, _ := do(t, h, "POST", "/accounts", "", `{"name":"x","currency":"EUR","admin":true}`); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: got %d, want 400", rec.Code)
	}
	if rec, out := do(t, h, "GET", "/healthz?deep=1", "", ""); rec.Code != http.StatusOK {
		t.Errorf("deep health: %d %v", rec.Code, out)
	}
}

func TestDeclinesReversalsAndConsoleRoutes(t *testing.T) {
	h := httpapi.New(testdb.New(t), slog.New(slog.NewTextHandler(io.Discard, nil)),
		httpapi.Options{Demo: true, NoAuth: true, SandboxBase: "http://127.0.0.1:9999"})
	do(t, h, "POST", "/customers", "", `{"name":"Café Lumen","kind":"business","country":"DE"}`)
	do(t, h, "POST", "/accounts", "", `{"name":"bank","currency":"EUR","allow_overdraft":true}`)
	do(t, h, "POST", "/accounts", "", `{"name":"shop","currency":"EUR","customer_id":1}`)

	if rec, out := do(t, h, "POST", "/transfers", "big", `{"from_account_id":2,"to_account_id":1,"amount":500,"currency":"EUR"}`); rec.Code != http.StatusPaymentRequired || out["decline_reason"] != "insufficient_funds" {
		t.Errorf("decline: %d %v", rec.Code, out)
	}
	if rec, _ := do(t, h, "POST", "/transfers", "in", `{"from_account_id":1,"to_account_id":2,"amount":500,"currency":"EUR"}`); rec.Code != http.StatusCreated {
		t.Fatalf("transfer: %d", rec.Code)
	}
	if rec, out := do(t, h, "POST", "/transfers/2/reverse", "", ""); rec.Code != http.StatusCreated || out["reverses_id"] != float64(2) {
		t.Errorf("reverse: %d %v", rec.Code, out)
	}
	if rec, _ := do(t, h, "POST", "/transfers/2/reverse", "again", ""); rec.Code != http.StatusConflict {
		t.Errorf("second reversal: %d, want 409", rec.Code)
	}
	if rec, out := do(t, h, "GET", "/customers/1", "", ""); rec.Code != http.StatusOK || len(out["accounts"].([]any)) != 1 {
		t.Errorf("customer: %d %v", rec.Code, out)
	}
	if rec, _ := do(t, h, "PATCH", "/accounts/2", "", `{"frozen":true}`); rec.Code != http.StatusOK {
		t.Errorf("freeze: %d", rec.Code)
	}
	// The public demo only sends webhooks to its own sandbox receiver.
	if rec, _ := do(t, h, "POST", "/webhooks/endpoints", "", `{"url":"https://example.com/hook","events":["*"]}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("outside URL in demo: %d, want 422", rec.Code)
	}
	if rec, _ := do(t, h, "POST", "/webhooks/endpoints", "", `{"url":"http://127.0.0.1:9999/sandbox/receiver/ok","events":["transfer.posted"]}`); rec.Code != http.StatusCreated {
		t.Errorf("sandbox URL: %d", rec.Code)
	}
	if rec, out := do(t, h, "GET", "/stats", "", ""); rec.Code != http.StatusOK || out["ledger"].(map[string]any)["books_balance"] != true {
		t.Errorf("stats: %d %v", rec.Code, out)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if !bytes.Contains(rec.Body.Bytes(), []byte(`ledger_transfers_total{outcome="declined"} 1`)) ||
		!bytes.Contains(rec.Body.Bytes(), []byte(`route="POST /transfers"`)) {
		t.Errorf("metrics:\n%s", rec.Body)
	}
	req := httptest.NewRequest("POST", "/reconciliations?account_id=1", bytes.NewBufferString("date,reference,amount\n2026-01-01,x,1.00\n"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"missing_in_ledger":1`)) {
		t.Errorf("reconcile: %d %s", rec.Code, rec.Body)
	}
}

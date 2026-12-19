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
	h := httpapi.New(testdb.New(t), slog.New(slog.NewTextHandler(io.Discard, nil)))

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

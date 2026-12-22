// Package httpapi exposes the ledger as a JSON HTTP API using the standard library router.
package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/csjony/go-ledger/internal/ledger"
	"github.com/csjony/go-ledger/internal/web"
)

type API struct {
	ledger *ledger.Ledger
	log    *slog.Logger
	opts   Options
}

// Options change what the server offers beyond the API.
type Options struct {
	// Demo marks the public demo, so the web app can say the data is made up.
	Demo bool
}

func New(l *ledger.Ledger, log *slog.Logger, opts ...Options) http.Handler {
	a := &API{ledger: l, log: log}
	if len(opts) > 0 {
		a.opts = opts[0]
	}
	mux := http.NewServeMux()
	// A small web app on top of the API, served from files embedded in the binary.
	mux.Handle("GET /", http.FileServerFS(web.FS))
	mux.HandleFunc("GET /config", a.config)
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("GET /accounts", a.listAccounts)
	mux.HandleFunc("GET /transfers", a.listTransfers)
	mux.HandleFunc("POST /accounts", a.createAccount)
	mux.HandleFunc("GET /accounts/{id}", a.getAccount)
	mux.HandleFunc("GET /accounts/{id}/entries", a.listEntries)
	mux.HandleFunc("POST /transfers", a.createTransfer)
	mux.HandleFunc("GET /transfers/{id}", a.getTransfer)
	return a.logRequests(mux)
}

const maxBody = 1 << 16 // 64 KiB is plenty for these requests

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("deep") == "1" {
		if err := a.ledger.CheckInvariants(r.Context()); err != nil {
			a.log.Error("invariant check failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "books do not balance"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) config(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"demo": a.opts.Demo})
}

func (a *API) listAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := a.ledger.ListAccounts(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}

func (a *API) listTransfers(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	transfers, err := a.ledger.ListTransfers(r.Context(), limit)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"transfers": transfers})
}

func (a *API) createAccount(w http.ResponseWriter, r *http.Request) {
	var in ledger.NewAccount
	if !decode(w, r, &in) {
		return
	}
	acc, err := a.ledger.CreateAccount(r.Context(), in)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, acc)
}

func (a *API) getAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	acc, err := a.ledger.GetAccount(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, acc)
}

func (a *API) listEntries(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	entries, err := a.ledger.ListEntries(r.Context(), id, before, limit)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	resp := map[string]any{"entries": entries}
	if n := len(entries); n > 0 {
		resp["next_before"] = entries[n-1].ID
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *API) createTransfer(w http.ResponseWriter, r *http.Request) {
	var in ledger.NewTransfer
	if !decode(w, r, &in) {
		return
	}
	in.IdempotencyKey = r.Header.Get("Idempotency-Key")
	t, replayed, err := a.ledger.CreateTransfer(r.Context(), in)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotent-Replayed", "true")
		writeJSON(w, http.StatusOK, t)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (a *API) getTransfer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	t, err := a.ledger.GetTransfer(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// fail maps domain errors to HTTP status codes. Unknown errors are logged
// and returned as a plain 500, so internal details never reach the client.
func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	var verr *ledger.ValidationError
	switch {
	case errors.As(err, &verr):
		writeError(w, http.StatusUnprocessableEntity, verr.Msg)
	case errors.Is(err, ledger.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, ledger.ErrInsufficientFunds):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, ledger.ErrCurrencyMismatch):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, ledger.ErrIdempotencyConflict):
		writeError(w, http.StatusConflict, err.Error())
	default:
		a.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "id must be a positive integer")
		return 0, false
	}
	return id, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// logRequests writes one structured log line per request.
func (a *API) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		a.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status)
	})
}

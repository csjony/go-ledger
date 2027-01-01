// Package httpapi exposes the ledger as a JSON HTTP API using the standard library router.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/csjony/go-ledger/internal/ledger"
	"github.com/csjony/go-ledger/internal/metrics"
	"github.com/csjony/go-ledger/internal/web"
)

type API struct {
	ledger   *ledger.Ledger
	log      *slog.Logger
	opts     Options
	metrics  *metrics.Registry
	receiver *receiver
}

// Options change what the server offers beyond the API.
type Options struct {
	// Demo marks the public demo: the web app says the data is made up, and webhook
	// endpoints may only point at the built-in sandbox receiver.
	Demo bool
	// NoAuth opens every route to anyone. Only the public demo, and tests, run like this.
	NoAuth bool
	// SandboxBase is how the server reaches itself, e.g. http://127.0.0.1:8080. The
	// sandbox receiver's URLs start with it.
	SandboxBase string
	Metrics     *metrics.Registry
}

func New(l *ledger.Ledger, log *slog.Logger, opts ...Options) http.Handler {
	a := &API{ledger: l, log: log, receiver: newReceiver(l)}
	if len(opts) > 0 {
		a.opts = opts[0]
	}
	a.metrics = a.opts.Metrics
	if a.metrics == nil {
		a.metrics = metrics.New()
	}
	mux := http.NewServeMux()
	// The operator console on top of the API, served from files embedded in the binary.
	mux.Handle("GET /", http.FileServerFS(web.FS))
	mux.HandleFunc("GET /config", a.config)
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("GET /metrics", a.need(ledger.ScopeRead, a.prometheus))
	mux.HandleFunc("GET /stats", a.need(ledger.ScopeRead, a.stats))

	mux.HandleFunc("GET /customers", a.need(ledger.ScopeRead, a.listCustomers))
	mux.HandleFunc("POST /customers", a.need(ledger.ScopeWrite, a.createCustomer))
	mux.HandleFunc("GET /customers/{id}", a.need(ledger.ScopeRead, a.getCustomer))

	mux.HandleFunc("GET /accounts", a.need(ledger.ScopeRead, a.listAccounts))
	mux.HandleFunc("POST /accounts", a.need(ledger.ScopeWrite, a.createAccount))
	mux.HandleFunc("GET /accounts/{id}", a.need(ledger.ScopeRead, a.getAccount))
	mux.HandleFunc("PATCH /accounts/{id}", a.need(ledger.ScopeAdmin, a.updateAccount))
	mux.HandleFunc("GET /accounts/{id}/entries", a.need(ledger.ScopeRead, a.listEntries))

	mux.HandleFunc("GET /transfers", a.need(ledger.ScopeRead, a.listTransfers))
	mux.HandleFunc("POST /transfers", a.need(ledger.ScopeWrite, a.createTransfer))
	mux.HandleFunc("GET /transfers/{id}", a.need(ledger.ScopeRead, a.getTransfer))
	mux.HandleFunc("POST /transfers/{id}/reverse", a.need(ledger.ScopeWrite, a.reverseTransfer))

	mux.HandleFunc("GET /events", a.need(ledger.ScopeRead, a.listEvents))
	mux.HandleFunc("GET /webhooks/endpoints", a.need(ledger.ScopeAdmin, a.listEndpoints))
	mux.HandleFunc("POST /webhooks/endpoints", a.need(ledger.ScopeAdmin, a.createEndpoint))
	mux.HandleFunc("PATCH /webhooks/endpoints/{id}", a.need(ledger.ScopeAdmin, a.updateEndpoint))
	mux.HandleFunc("DELETE /webhooks/endpoints/{id}", a.need(ledger.ScopeAdmin, a.deleteEndpoint))
	mux.HandleFunc("GET /webhooks/deliveries", a.need(ledger.ScopeRead, a.listDeliveries))
	mux.HandleFunc("GET /webhooks/deliveries/{id}", a.need(ledger.ScopeRead, a.getDelivery))
	mux.HandleFunc("POST /webhooks/deliveries/{id}/retry", a.need(ledger.ScopeAdmin, a.retryDelivery))

	mux.HandleFunc("POST /reconciliations", a.need(ledger.ScopeRead, a.reconcile))
	mux.HandleFunc("GET /sandbox/statement.csv", a.need(ledger.ScopeRead, a.sampleStatement))

	// A receiver to point webhooks at, so they can be tried without another service.
	mux.HandleFunc("POST /sandbox/receiver/{mode}", a.receiver.receive)
	mux.HandleFunc("GET /sandbox/receiver/log", a.need(ledger.ScopeRead, a.receiver.log))
	return a.instrument(mux)
}

const maxBody = 1 << 16 // 64 KiB is plenty for these requests

// health answers load balancers, without a key. The deep check reads every entry, so it
// needs one: otherwise anybody could keep the database busy with it.
func (a *API) health(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("deep") == "1" {
		a.need(ledger.ScopeRead, a.checkBooks)(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) checkBooks(w http.ResponseWriter, r *http.Request) {
	if err := a.ledger.CheckInvariants(r.Context()); err != nil {
		a.log.Error("invariant check failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "books do not balance"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) config(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"demo": a.opts.Demo, "needs_key": !a.opts.NoAuth, "event_types": ledger.EventTypes, "sandbox_receiver": a.opts.SandboxBase + "/sandbox/receiver/",
	})
}

func (a *API) prometheus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	a.metrics.Write(w)
}

func (a *API) stats(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 90 {
		days = 14
	}
	s, err := a.ledger.Stats(r.Context(), days)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ledger": s, "runtime": a.metrics.Summary()})
}

// ---- customers ----

func (a *API) listCustomers(w http.ResponseWriter, r *http.Request) {
	cs, err := a.ledger.ListCustomers(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"customers": cs})
}

func (a *API) createCustomer(w http.ResponseWriter, r *http.Request) {
	var in ledger.NewCustomer
	if !decode(w, r, &in) {
		return
	}
	c, err := a.ledger.CreateCustomer(r.Context(), in)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (a *API) getCustomer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	c, err := a.ledger.GetCustomer(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	accounts, err := a.ledger.CustomerAccounts(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	transfers, err := a.ledger.ListTransfers(r.Context(), ledger.TransferFilter{CustomerID: id, Limit: 25})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"customer": c, "accounts": accounts, "transfers": transfers})
}

// ---- accounts ----

func (a *API) listAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := a.ledger.ListAccounts(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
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

func (a *API) updateAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Frozen *bool `json:"frozen"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Frozen == nil {
		writeError(w, http.StatusUnprocessableEntity, "nothing to change: send frozen")
		return
	}
	acc, err := a.ledger.SetFrozen(r.Context(), id, *in.Frozen)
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

// ---- transfers ----

func (a *API) listTransfers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := ledger.TransferFilter{Status: q.Get("status"), Query: q.Get("q"), HideTests: q.Get("tests") == "hide"}
	f.AccountID, _ = strconv.ParseInt(q.Get("account_id"), 10, 64)
	f.CustomerID, _ = strconv.ParseInt(q.Get("customer_id"), 10, 64)
	f.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	transfers, err := a.ledger.ListTransfers(r.Context(), f)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	resp := map[string]any{"transfers": transfers}
	if n := len(transfers); n > 0 {
		resp["next_before"] = transfers[n-1].ID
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
	a.answerTransfer(w, r, t, replayed, err)
}

func (a *API) reverseTransfer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	t, replayed, err := a.ledger.Reverse(r.Context(), id, r.Header.Get("Idempotency-Key"))
	a.answerTransfer(w, r, t, replayed, err)
}

// answerTransfer writes 201 for a new transfer, 200 for a replay, and 402 with the
// stored transfer when it was declined, like a card network's "payment required".
func (a *API) answerTransfer(w http.ResponseWriter, r *http.Request, t ledger.Transfer, replayed bool, err error) {
	if replayed {
		w.Header().Set("Idempotent-Replayed", "true")
		a.metrics.Inc("ledger_transfers_total", "outcome", "replayed")
	}
	if t.ID != 0 && (errors.Is(err, ledger.ErrInsufficientFunds) || errors.Is(err, ledger.ErrAccountFrozen)) {
		if !replayed {
			a.metrics.Inc("ledger_transfers_total", "outcome", "declined")
		}
		writeJSON(w, http.StatusPaymentRequired, map[string]any{
			"error": err.Error(), "decline_reason": t.DeclineReason, "transfer": t,
		})
		return
	}
	if err != nil {
		a.metrics.Inc("ledger_transfers_total", "outcome", "rejected")
		a.fail(w, r, err)
		return
	}
	if replayed {
		writeJSON(w, http.StatusOK, t)
		return
	}
	a.metrics.Inc("ledger_transfers_total", "outcome", "posted")
	writeJSON(w, http.StatusCreated, t)
}

func (a *API) getTransfer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	t, err := a.ledger.GetTransferDetail(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// ---- events and webhooks ----

func (a *API) listEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := ledger.EventFilter{Type: q.Get("type")}
	f.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	events, err := a.ledger.ListEvents(r.Context(), f)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (a *API) listEndpoints(w http.ResponseWriter, r *http.Request) {
	eps, err := a.ledger.ListEndpoints(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"endpoints": eps})
}

func (a *API) createEndpoint(w http.ResponseWriter, r *http.Request) {
	var in ledger.NewEndpoint
	if !decode(w, r, &in) {
		return
	}
	var policy ledger.URLPolicy
	if a.opts.Demo {
		prefix := a.opts.SandboxBase + "/sandbox/receiver/"
		policy = func(u *url.URL) error {
			if !strings.HasPrefix(u.String(), prefix) {
				return fmt.Errorf("the public demo only sends webhooks to its sandbox receiver (%sok, flaky or down)", prefix)
			}
			return nil
		}
	}
	ep, err := a.ledger.CreateEndpoint(r.Context(), in, policy)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, ep)
}

func (a *API) updateEndpoint(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Active *bool `json:"active"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Active == nil {
		writeError(w, http.StatusUnprocessableEntity, "nothing to change: send active")
		return
	}
	ep, err := a.ledger.SetEndpointActive(r.Context(), id, *in.Active)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ep)
}

func (a *API) deleteEndpoint(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.ledger.DeleteEndpoint(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) listDeliveries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := ledger.DeliveryFilter{Status: q.Get("status")}
	f.EndpointID, _ = strconv.ParseInt(q.Get("endpoint_id"), 10, 64)
	f.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	ds, err := a.ledger.ListDeliveries(r.Context(), f)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": ds})
}

func (a *API) getDelivery(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := a.ledger.GetDelivery(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (a *API) retryDelivery(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := a.ledger.RetryDelivery(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// ---- reconciliation ----

func (a *API) reconcile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("account_id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "account_id must be a positive integer")
		return
	}
	lines, err := ledger.ParseStatement(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	rep, err := a.ledger.Reconcile(r.Context(), id, lines)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (a *API) sampleStatement(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("account_id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "account_id must be a positive integer")
		return
	}
	csv, err := a.ledger.SampleStatement(r.Context(), id, time.Now())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="bank-statement.csv"`)
	_, _ = io.WriteString(w, csv)
}

// ---- helpers ----

// fail maps domain errors to HTTP status codes. Unknown errors are logged
// and returned as a plain 500, so internal details never reach the client.
func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	var verr *ledger.ValidationError
	switch {
	case errors.As(err, &verr):
		writeError(w, http.StatusUnprocessableEntity, verr.Msg)
	case errors.Is(err, ledger.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, ledger.ErrCurrencyMismatch), errors.Is(err, ledger.ErrNotReversible):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, ledger.ErrIdempotencyConflict), errors.Is(err, ledger.ErrAlreadyReversed):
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
	key    string // the prefix of the API key used, if any
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// instrument writes one structured log line per request and records its metrics,
// labelled by route pattern (not raw path) so ids don't explode the label set.
func (a *API) instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; "+
			"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(rec, r)
		took := time.Since(start)
		route := r.Pattern
		if route == "" || route == "GET /" {
			route = r.Method + " static"
		}
		// The sandbox receiver's answers are the demo's, not this service's, so they
		// don't count toward its latency or error rate.
		if route != "GET /metrics" && !strings.HasPrefix(route, "POST /sandbox/") {
			a.metrics.ObserveRequest(route, rec.status, took)
		}
		a.log.Info("request", "method", r.Method, "path", r.URL.Path, "route", route, "status", rec.status,
			"ms", took.Milliseconds(), "key", rec.key)
	})
}

package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/csjony/go-ledger/internal/ledger"
)

// receiver stands in for a customer's webhook endpoint, so retries and signature checks
// can be seen without running another service. Its mode is in the URL:
//
//	ok     always answers 200
//	flaky  fails the first attempt of every other event with a 500, then accepts it
//	down   always answers 503, so deliveries run out of retries and fail
type receiver struct {
	ledger *ledger.Ledger

	mu       sync.Mutex
	attempts map[string]int
	entries  []receipt
}

type receipt struct {
	At             time.Time `json:"at"`
	Mode           string    `json:"mode"`
	EventID        int64     `json:"event_id"`
	EventType      string    `json:"event_type"`
	Status         int       `json:"status"`
	SignatureValid bool      `json:"signature_valid"`
}

func newReceiver(l *ledger.Ledger) *receiver {
	return &receiver{ledger: l, attempts: map[string]int{}}
}

func (rc *receiver) receive(w http.ResponseWriter, r *http.Request) {
	mode := r.PathValue("mode")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return
	}
	eventID, _ := strconv.ParseInt(r.Header.Get("Ledger-Event-Id"), 10, 64)
	endpointID, _ := strconv.ParseInt(r.Header.Get("Ledger-Webhook-Id"), 10, 64)
	valid := rc.verify(r.Context(), endpointID, r.Header.Get("Ledger-Signature"), body)

	rc.mu.Lock()
	key := r.Header.Get("Ledger-Webhook-Id") + "/" + r.Header.Get("Ledger-Event-Id")
	rc.attempts[key]++
	n := rc.attempts[key]
	rc.mu.Unlock()

	status := http.StatusOK
	switch {
	case !valid:
		status = http.StatusUnauthorized
	case mode == "down":
		status = http.StatusServiceUnavailable
	case mode == "flaky" && eventID%2 == 1 && n == 1:
		status = http.StatusInternalServerError
	case mode != "ok" && mode != "flaky":
		status = http.StatusNotFound
	}
	rc.record(receipt{At: time.Now(), Mode: mode, EventID: eventID, EventType: eventType(body), Status: status, SignatureValid: valid})
	w.WriteHeader(status)
}

func (rc *receiver) verify(ctx context.Context, endpointID int64, header string, body []byte) bool {
	ep, err := rc.ledger.GetEndpoint(ctx, endpointID)
	if err != nil {
		return false
	}
	return ledger.VerifySignature(ep.Secret, header, body, time.Now(), 5*time.Minute)
}

func (rc *receiver) record(r receipt) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.entries = append(rc.entries, r)
	if len(rc.entries) > 100 {
		rc.entries = rc.entries[len(rc.entries)-100:]
	}
}

func (rc *receiver) log(w http.ResponseWriter, r *http.Request) {
	rc.mu.Lock()
	out := make([]receipt, 0, len(rc.entries))
	for i := len(rc.entries) - 1; i >= 0; i-- {
		out = append(out, rc.entries[i])
	}
	rc.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"received": out})
}

func eventType(body []byte) string {
	var ev struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(body, &ev)
	return ev.Type
}

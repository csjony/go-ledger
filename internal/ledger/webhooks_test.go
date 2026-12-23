package ledger_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/csjony/go-ledger/internal/ledger"
	"github.com/csjony/go-ledger/internal/testdb"
)

func TestWebhooksAreSignedRetriedAndGiveUp(t *testing.T) {
	l := testdb.New(t)
	var calls atomic.Int32
	var secret string
	var badSignature atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !ledger.VerifySignature(secret, r.Header.Get("Ledger-Signature"), body, time.Now(), time.Minute) {
			badSignature.Store(true)
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError) // the first attempt fails
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	ok, err := l.CreateEndpoint(ctx, ledger.NewEndpoint{URL: srv.URL + "/hook", Events: []string{"transfer.posted"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	secret = ok.Secret
	if _, err := l.CreateEndpoint(ctx, ledger.NewEndpoint{URL: "http://127.0.0.1:1/down", Events: []string{"*"}}, nil); err != nil {
		t.Fatal(err)
	}
	funded(t, l, 500) // one transfer.posted event, for both endpoints

	client := ledger.NewClient(true)
	if _, err := l.DeliverDue(ctx, client, 10); err != nil {
		t.Fatal(err)
	}
	ds, _ := l.ListDeliveries(ctx, ledger.DeliveryFilter{EndpointID: ok.ID})
	if len(ds) != 1 || ds[0].Status != "pending" || ds[0].Attempts != 1 || *ds[0].LastStatusCode != 500 {
		t.Fatalf("after a 500 the delivery waits for a retry: %+v", ds)
	}
	// Not due yet: nothing is sent.
	if res, _ := l.DeliverDue(ctx, client, 10); len(res) != 0 {
		t.Fatalf("sent %d deliveries before their retry time", len(res))
	}
	if _, err := l.RetryDelivery(ctx, ds[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.DeliverDue(ctx, client, 10); err != nil {
		t.Fatal(err)
	}
	d, _ := l.GetDelivery(ctx, ds[0].ID)
	if d.Status != "succeeded" || len(d.History) != 2 || !strings.Contains(string(d.Payload), `"transfer.posted"`) {
		t.Errorf("delivery after retry: %+v", d)
	}
	if badSignature.Load() {
		t.Error("the receiver saw an invalid signature")
	}

	// The unreachable endpoint fails for good after the last retry.
	_, err = l.Pool().Exec(ctx, `UPDATE webhook_deliveries SET attempts = $1, next_attempt_at = now() WHERE status = 'pending'`, len(ledger.Backoff))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.DeliverDue(ctx, client, 10); err != nil {
		t.Fatal(err)
	}
	failed, _ := l.ListDeliveries(ctx, ledger.DeliveryFilter{Status: "failed"})
	if len(failed) != 1 || failed[0].LastError == "" {
		t.Errorf("want one failed delivery with an error, got %+v", failed)
	}
}

func TestWebhookClientRefusesInternalAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	_, err := ledger.NewClient(false).Get(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "internal address") {
		t.Errorf("err = %v, want a refusal", err)
	}
}

func TestSignature(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	h := ledger.Sign("whsec_x", now.Unix(), []byte(`{"a":1}`))
	if !ledger.VerifySignature("whsec_x", h, []byte(`{"a":1}`), now, time.Minute) {
		t.Error("a fresh signature verifies")
	}
	if ledger.VerifySignature("whsec_x", h, []byte(`{"a":2}`), now, time.Minute) {
		t.Error("a changed body fails")
	}
	if ledger.VerifySignature("whsec_x", h, []byte(`{"a":1}`), now.Add(10*time.Minute), time.Minute) {
		t.Error("an old signature fails (replay protection)")
	}
}

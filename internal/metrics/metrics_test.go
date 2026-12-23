package metrics

import (
	"strings"
	"testing"
	"time"
)

func TestHistogramAndQuantiles(t *testing.T) {
	r := New()
	for i := 0; i < 90; i++ {
		r.ObserveRequest("GET /accounts", 200, 3*time.Millisecond)
	}
	for i := 0; i < 10; i++ {
		r.ObserveRequest("GET /accounts", 500, 200*time.Millisecond)
	}
	s := r.Summary()
	if s.Requests != 100 || s.Errors != 10 {
		t.Fatalf("summary: %+v", s)
	}
	if s.P50MS > 5 || s.P99MS < 100 || s.P99MS > 250 {
		t.Errorf("p50 %.1f p99 %.1f", s.P50MS, s.P99MS)
	}
	var b strings.Builder
	r.Write(&b)
	for _, want := range []string{
		`ledger_http_request_duration_seconds_bucket{route="GET /accounts",le="0.005"} 90`,
		`ledger_http_request_duration_seconds_count{route="GET /accounts"} 100`,
		`ledger_http_requests_total{route="GET /accounts",code="500"} 10`,
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in\n%s", want, b.String())
		}
	}
}

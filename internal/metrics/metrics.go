// Package metrics keeps a few counters and a latency histogram in memory and writes
// them in the Prometheus text format. It's small on purpose: no client library needed
// for what this service measures.
package metrics

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Buckets are the upper bounds of the request-duration histogram, in seconds.
var Buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5}

type histogram struct {
	counts []uint64 // one per bucket, plus +Inf
	sum    float64
	n      uint64
}

type Registry struct {
	mu       sync.Mutex
	started  time.Time
	counters map[string]map[string]float64 // metric -> labels -> value
	help     map[string]string
	hist     map[string]*histogram // labels -> histogram
}

func New() *Registry {
	return &Registry{
		started:  time.Now(),
		counters: map[string]map[string]float64{},
		help: map[string]string{
			"ledger_http_requests_total":           "HTTP requests by route and status code.",
			"ledger_transfers_total":               "Transfer requests by outcome.",
			"ledger_webhook_deliveries_total":      "Webhook delivery attempts by outcome.",
			"ledger_http_request_duration_seconds": "HTTP request duration.",
		},
		hist: map[string]*histogram{},
	}
}

// labels turns pairs into a stable Prometheus label string.
func labels(kv ...string) string {
	parts := make([]string, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		parts = append(parts, fmt.Sprintf(`%s=%q`, kv[i], kv[i+1]))
	}
	return strings.Join(parts, ",")
}

func (r *Registry) Inc(metric string, kv ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.counters[metric]
	if m == nil {
		m = map[string]float64{}
		r.counters[metric] = m
	}
	m[labels(kv...)]++
}

// ObserveRequest records one HTTP request.
func (r *Registry) ObserveRequest(route string, code int, d time.Duration) {
	r.Inc("ledger_http_requests_total", "route", route, "code", fmt.Sprint(code))
	r.mu.Lock()
	defer r.mu.Unlock()
	key := labels("route", route)
	h := r.hist[key]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(Buckets)+1)}
		r.hist[key] = h
	}
	secs := d.Seconds()
	i := sort.SearchFloat64s(Buckets, secs)
	h.counts[i]++
	h.sum += secs
	h.n++
}

// Write prints every metric in the Prometheus text exposition format.
func (r *Registry) Write(w io.Writer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.counters))
	for n := range r.counters {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", n, r.help[n], n)
		keys := make([]string, 0, len(r.counters[n]))
		for k := range r.counters[n] {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(w, "%s{%s} %g\n", n, k, r.counters[n][k])
		}
	}
	const hn = "ledger_http_request_duration_seconds"
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", hn, r.help[hn], hn)
	keys := make([]string, 0, len(r.hist))
	for k := range r.hist {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h := r.hist[k]
		var cum uint64
		for i, b := range Buckets {
			cum += h.counts[i]
			fmt.Fprintf(w, "%s_bucket{%s,le=\"%g\"} %d\n", hn, k, b, cum)
		}
		cum += h.counts[len(Buckets)]
		fmt.Fprintf(w, "%s_bucket{%s,le=\"+Inf\"} %d\n%s_sum{%s} %g\n%s_count{%s} %d\n", hn, k, cum, hn, k, h.sum, hn, k, h.n)
	}
	fmt.Fprintf(w, "# HELP ledger_uptime_seconds Seconds since the process started.\n# TYPE ledger_uptime_seconds gauge\nledger_uptime_seconds %d\n",
		int(time.Since(r.started).Seconds()))
}

// Summary is what the console shows: totals and latency percentiles across all routes.
type Summary struct {
	Requests  uint64             `json:"requests"`
	Errors    float64            `json:"errors_5xx"`
	P50MS     float64            `json:"p50_ms"`
	P95MS     float64            `json:"p95_ms"`
	P99MS     float64            `json:"p99_ms"`
	Uptime    int                `json:"uptime_seconds"`
	Transfers map[string]float64 `json:"transfers"`
	Webhooks  map[string]float64 `json:"webhooks"`
	PerRoute  map[string]uint64  `json:"per_route"`
}

func (r *Registry) Summary() Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := Summary{Uptime: int(time.Since(r.started).Seconds()), Transfers: map[string]float64{},
		Webhooks: map[string]float64{}, PerRoute: map[string]uint64{}}
	total := make([]uint64, len(Buckets)+1)
	for k, h := range r.hist {
		s.Requests += h.n
		s.PerRoute[strings.TrimSuffix(strings.TrimPrefix(k, `route="`), `"`)] = h.n
		for i, c := range h.counts {
			total[i] += c
		}
	}
	for k, v := range r.counters["ledger_http_requests_total"] {
		if strings.Contains(k, `code="5`) {
			s.Errors += v
		}
	}
	for k, v := range r.counters["ledger_transfers_total"] {
		s.Transfers[strings.TrimSuffix(strings.TrimPrefix(k, `outcome="`), `"`)] = v
	}
	for k, v := range r.counters["ledger_webhook_deliveries_total"] {
		s.Webhooks[strings.TrimSuffix(strings.TrimPrefix(k, `outcome="`), `"`)] = v
	}
	s.P50MS, s.P95MS, s.P99MS = quantile(total, s.Requests, 0.5), quantile(total, s.Requests, 0.95), quantile(total, s.Requests, 0.99)
	return s
}

// quantile estimates a percentile by linear interpolation inside the bucket, the way
// Prometheus's histogram_quantile does.
func quantile(counts []uint64, n uint64, q float64) float64 {
	if n == 0 {
		return 0
	}
	rank := q * float64(n)
	var cum uint64
	for i, c := range counts {
		if float64(cum+c) >= rank {
			lo := 0.0
			if i > 0 {
				lo = Buckets[i-1]
			}
			hi := Buckets[len(Buckets)-1]
			if i < len(Buckets) {
				hi = Buckets[i]
			}
			frac := 0.0
			if c > 0 {
				frac = (rank - float64(cum)) / float64(c)
			}
			return math.Round((lo+(hi-lo)*frac)*1000*10) / 10
		}
		cum += c
	}
	return Buckets[len(Buckets)-1] * 1000
}

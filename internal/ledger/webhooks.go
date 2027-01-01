package ledger

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

type Endpoint struct {
	ID          int64     `json:"id"`
	URL         string    `json:"url"`
	Description string    `json:"description"`
	Secret      string    `json:"secret"`
	Events      []string  `json:"events"`
	Active      bool      `json:"active"`
	CreatedAt   time.Time `json:"created_at"`
	// Delivery counts over the last 24 hours.
	Succeeded int `json:"succeeded_24h"`
	Failed    int `json:"failed_24h"`
	Pending   int `json:"pending"`
}

type NewEndpoint struct {
	URL         string   `json:"url"`
	Description string   `json:"description"`
	Events      []string `json:"events"`
}

// URLPolicy decides which endpoint URLs are allowed. The public demo only allows its
// own sandbox receiver, so visitors can't make the server call arbitrary addresses.
type URLPolicy func(u *url.URL) error

func (l *Ledger) CreateEndpoint(ctx context.Context, in NewEndpoint, policy URLPolicy) (Endpoint, error) {
	in.URL, in.Description = strings.TrimSpace(in.URL), strings.TrimSpace(in.Description)
	u, err := url.Parse(in.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(in.URL) > 500 {
		return Endpoint{}, invalid("url must be an http or https address")
	}
	if policy != nil {
		if err := policy(u); err != nil {
			return Endpoint{}, invalid("%s", err.Error())
		}
	}
	if len(in.Description) > 100 {
		return Endpoint{}, invalid("description must be 100 characters or fewer")
	}
	if !validEventTypes(in.Events) {
		return Endpoint{}, invalid("events must list event types (%s) or *", strings.Join(EventTypes, ", "))
	}
	secret := make([]byte, 24)
	if _, err := rand.Read(secret); err != nil {
		return Endpoint{}, err
	}
	var id int64
	err = l.pool.QueryRow(ctx, `
		INSERT INTO webhook_endpoints (url, description, secret, events) VALUES ($1, $2, $3, $4) RETURNING id`,
		in.URL, in.Description, "whsec_"+hex.EncodeToString(secret), in.Events).Scan(&id)
	if err != nil {
		return Endpoint{}, err
	}
	return l.GetEndpoint(ctx, id)
}

const endpointSelect = `
	SELECT e.id, e.url, e.description, e.secret, e.events, e.active, e.created_at,
	       count(d.id) FILTER (WHERE d.status = 'succeeded' AND d.created_at > now() - interval '24 hours'),
	       count(d.id) FILTER (WHERE d.status = 'failed' AND d.created_at > now() - interval '24 hours'),
	       count(d.id) FILTER (WHERE d.status = 'pending')
	FROM webhook_endpoints e LEFT JOIN webhook_deliveries d ON d.endpoint_id = e.id`

func scanEndpoint(row pgx.Row) (Endpoint, error) {
	var e Endpoint
	err := row.Scan(&e.ID, &e.URL, &e.Description, &e.Secret, &e.Events, &e.Active, &e.CreatedAt,
		&e.Succeeded, &e.Failed, &e.Pending)
	if errors.Is(err, pgx.ErrNoRows) {
		return Endpoint{}, ErrNotFound
	}
	return e, err
}

func (l *Ledger) GetEndpoint(ctx context.Context, id int64) (Endpoint, error) {
	return scanEndpoint(l.pool.QueryRow(ctx, endpointSelect+` WHERE e.id = $1 GROUP BY e.id`, id))
}

func (l *Ledger) ListEndpoints(ctx context.Context) ([]Endpoint, error) {
	rows, err := l.pool.Query(ctx, endpointSelect+` GROUP BY e.id ORDER BY e.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Endpoint, error) { return scanEndpoint(r) })
}

// SetEndpointActive pauses or resumes an endpoint. A paused endpoint gets no new deliveries.
func (l *Ledger) SetEndpointActive(ctx context.Context, id int64, active bool) (Endpoint, error) {
	tag, err := l.pool.Exec(ctx, `UPDATE webhook_endpoints SET active = $2 WHERE id = $1`, id, active)
	if err != nil {
		return Endpoint{}, err
	}
	if tag.RowsAffected() == 0 {
		return Endpoint{}, ErrNotFound
	}
	return l.GetEndpoint(ctx, id)
}

func (l *Ledger) DeleteEndpoint(ctx context.Context, id int64) error {
	tag, err := l.pool.Exec(ctx, `DELETE FROM webhook_endpoints WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

type Delivery struct {
	ID             int64           `json:"id"`
	EventID        int64           `json:"event_id"`
	EventType      string          `json:"event_type"`
	EndpointID     int64           `json:"endpoint_id"`
	EndpointURL    string          `json:"endpoint_url"`
	Status         string          `json:"status"` // pending, succeeded or failed
	Attempts       int             `json:"attempts"`
	NextAttemptAt  *time.Time      `json:"next_attempt_at"`
	LastStatusCode *int            `json:"last_status_code"`
	LastError      string          `json:"last_error"`
	DeliveredAt    *time.Time      `json:"delivered_at"`
	CreatedAt      time.Time       `json:"created_at"`
	History        []Attempt       `json:"history,omitempty"`
	Payload        json.RawMessage `json:"payload,omitempty"`
}

type Attempt struct {
	At         time.Time `json:"at"`
	StatusCode *int      `json:"status_code"`
	Error      string    `json:"error"`
	DurationMS int       `json:"duration_ms"`
}

const deliverySelect = `
	SELECT d.id, d.event_id, ev.type, d.endpoint_id, e.url, d.status, d.attempts,
	       CASE WHEN d.status = 'pending' THEN d.next_attempt_at END,
	       d.last_status_code, d.last_error, d.delivered_at, d.created_at
	FROM webhook_deliveries d
	JOIN events ev ON ev.id = d.event_id
	JOIN webhook_endpoints e ON e.id = d.endpoint_id`

func scanDelivery(row pgx.Row) (Delivery, error) {
	var d Delivery
	err := row.Scan(&d.ID, &d.EventID, &d.EventType, &d.EndpointID, &d.EndpointURL, &d.Status, &d.Attempts,
		&d.NextAttemptAt, &d.LastStatusCode, &d.LastError, &d.DeliveredAt, &d.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, ErrNotFound
	}
	return d, err
}

type DeliveryFilter struct {
	EndpointID int64
	Status     string
	Before     int64
	Limit      int
}

func (l *Ledger) ListDeliveries(ctx context.Context, f DeliveryFilter) ([]Delivery, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Before <= 0 {
		f.Before = 1<<63 - 1
	}
	rows, err := l.pool.Query(ctx, deliverySelect+`
		WHERE ($1 = 0 OR d.endpoint_id = $1) AND ($2 = '' OR d.status = $2) AND d.id < $3
		ORDER BY d.id DESC LIMIT $4`, f.EndpointID, f.Status, f.Before, f.Limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Delivery, error) { return scanDelivery(r) })
}

// GetDelivery returns a delivery with its payload and every attempt.
func (l *Ledger) GetDelivery(ctx context.Context, id int64) (Delivery, error) {
	d, err := scanDelivery(l.pool.QueryRow(ctx, deliverySelect+` WHERE d.id = $1`, id))
	if err != nil {
		return Delivery{}, err
	}
	ev, err := l.eventBody(ctx, d.EventID)
	if err != nil {
		return Delivery{}, err
	}
	d.Payload = ev
	rows, err := l.pool.Query(ctx, `
		SELECT attempted_at, status_code, error, duration_ms FROM webhook_attempts
		WHERE delivery_id = $1 ORDER BY id`, id)
	if err != nil {
		return Delivery{}, err
	}
	d.History, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Attempt, error) {
		var a Attempt
		err := r.Scan(&a.At, &a.StatusCode, &a.Error, &a.DurationMS)
		return a, err
	})
	return d, err
}

// RetryDelivery queues a delivery to be sent again now, whatever its state.
func (l *Ledger) RetryDelivery(ctx context.Context, id int64) (Delivery, error) {
	tag, err := l.pool.Exec(ctx, `
		UPDATE webhook_deliveries SET status = 'pending', next_attempt_at = now() WHERE id = $1`, id)
	if err != nil {
		return Delivery{}, err
	}
	if tag.RowsAffected() == 0 {
		return Delivery{}, ErrNotFound
	}
	return l.GetDelivery(ctx, id)
}

// eventBody is the JSON an endpoint receives.
func (l *Ledger) eventBody(ctx context.Context, eventID int64) ([]byte, error) {
	var body []byte
	err := l.pool.QueryRow(ctx, `
		SELECT jsonb_build_object('id', id, 'type', type, 'created_at', created_at, 'data', payload)
		FROM events WHERE id = $1`, eventID).Scan(&body)
	return body, err
}

// Backoff is how long to wait before each retry. After the last one the delivery fails.
var Backoff = []time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute}

// Sign returns the Ledger-Signature header value: a timestamp and an HMAC-SHA256 of
// "timestamp.body" with the endpoint's secret. Receivers recompute it and compare,
// and reject old timestamps to stop replays.
func Sign(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.", ts)
	mac.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(mac.Sum(nil)))
}

// VerifySignature checks a Ledger-Signature header, allowing the given clock skew.
func VerifySignature(secret, header string, body []byte, now time.Time, tolerance time.Duration) bool {
	var ts int64
	var sig string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			ts, _ = strconv.ParseInt(v, 10, 64)
		case "v1":
			sig = v
		}
	}
	if ts == 0 || sig == "" || now.Sub(time.Unix(ts, 0)).Abs() > tolerance {
		return false
	}
	want := Sign(secret, ts, body)
	_, wantSig, _ := strings.Cut(want, "v1=")
	return hmac.Equal([]byte(sig), []byte(wantSig))
}

// DeliveryResult is what happened to one delivery in a worker run.
type DeliveryResult struct {
	Succeeded bool
	Duration  time.Duration
}

// How many deliveries one worker sends at the same time. Together with the 5 s limit on
// each, a full batch is over well inside the one-minute lease.
const sendersPerWorker = 8

// DeliverDue sends up to batch due deliveries and returns what happened to each.
//
// Deliveries are claimed with FOR UPDATE SKIP LOCKED and a one-minute lease, so several
// worker processes can run side by side without sending the same delivery twice at once.
// They go out side by side too: an endpoint that hangs holds up itself, not everyone
// behind it. Delivery is at least once: receivers should de-duplicate on the event id.
func (l *Ledger) DeliverDue(ctx context.Context, client *http.Client, batch int) ([]DeliveryResult, error) {
	rows, err := l.pool.Query(ctx, `
		UPDATE webhook_deliveries SET next_attempt_at = now() + interval '1 minute'
		WHERE id IN (
		    SELECT id FROM webhook_deliveries
		    WHERE status = 'pending' AND next_attempt_at <= now()
		    ORDER BY next_attempt_at LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING id, event_id, endpoint_id, attempts`, batch)
	if err != nil {
		return nil, err
	}
	jobs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (job, error) {
		var j job
		err := r.Scan(&j.id, &j.eventID, &j.endpointID, &j.attempts)
		return j, err
	})
	if err != nil {
		return nil, err
	}
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results []DeliveryResult
		errs    []error
		slots   = make(chan struct{}, sendersPerWorker)
	)
	for _, j := range jobs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			res, err := l.deliver(ctx, client, j)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
			} else if res != nil {
				results = append(results, *res)
			}
		})
	}
	wg.Wait()
	return results, errors.Join(errs...)
}

// job is a delivery this worker has claimed.
type job struct {
	id, eventID, endpointID int64
	attempts                int
}

// deliver sends one delivery and records the attempt. It returns nil when there's nothing
// to send any more, because the endpoint was deleted in the meantime.
func (l *Ledger) deliver(ctx context.Context, client *http.Client, j job) (*DeliveryResult, error) {
	var u, secret string
	err := l.pool.QueryRow(ctx, `SELECT url, secret FROM webhook_endpoints WHERE id = $1`, j.endpointID).Scan(&u, &secret)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // deleted; its deliveries went with it
	}
	if err != nil {
		return nil, err
	}
	body, err := l.eventBody(ctx, j.eventID)
	if err != nil {
		return nil, err
	}
	code, sendErr, took := send(ctx, client, u, secret, j.endpointID, j.eventID, body)
	ok := sendErr == "" && code >= 200 && code < 300
	if !ok && sendErr == "" {
		sendErr = fmt.Sprintf("HTTP %d", code)
	}
	var codePtr *int
	if code > 0 {
		codePtr = &code
	}
	attempts := j.attempts + 1
	status, next := "pending", time.Now()
	switch {
	case ok:
		status = "succeeded"
	case attempts > len(Backoff):
		status = "failed"
	default:
		next = next.Add(Backoff[attempts-1])
	}
	q := &pgx.Batch{}
	q.Queue(`INSERT INTO webhook_attempts (delivery_id, status_code, error, duration_ms) VALUES ($1, $2, $3, $4)`,
		j.id, codePtr, sendErr, int(took.Milliseconds()))
	q.Queue(`
		UPDATE webhook_deliveries SET status = $2, attempts = $3, next_attempt_at = $4, last_status_code = $5,
		       last_error = $6, delivered_at = CASE WHEN $2 = 'succeeded' THEN now() END
		WHERE id = $1`, j.id, status, attempts, next, codePtr, sendErr)
	if err := l.pool.SendBatch(ctx, q).Close(); err != nil {
		return nil, err
	}
	return &DeliveryResult{Succeeded: ok, Duration: took}, nil
}

func send(ctx context.Context, client *http.Client, u, secret string, endpointID, eventID int64, body []byte) (int, string, time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return 0, err.Error(), 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "go-ledger-webhooks/1.0")
	req.Header.Set("Ledger-Event-Id", strconv.FormatInt(eventID, 10))
	req.Header.Set("Ledger-Webhook-Id", strconv.FormatInt(endpointID, 10))
	req.Header.Set("Ledger-Signature", Sign(secret, time.Now().Unix(), body))
	start := time.Now()
	resp, err := client.Do(req)
	took := time.Since(start)
	if err != nil {
		return 0, shortErr(err), took
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode, "", took
}

func shortErr(err error) string {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		err = uerr.Err
	}
	msg := err.Error()
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

// NewClient returns the HTTP client for webhook deliveries. Unless allowPrivate is set,
// it refuses to connect to loopback, private, link-local and other internal addresses.
// The check runs on the address actually dialled, after DNS, so a hostname that
// resolves to an internal address (or changes to one) is refused too.
func NewClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	if !allowPrivate {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return err
			}
			ip = ip.Unmap()
			if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
				ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() ||
				netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
				return fmt.Errorf("refusing to connect to internal address %s", ip)
			}
			return nil
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = dialer.DialContext
	transport.Proxy = nil
	return &http.Client{
		Transport: transport,
		Timeout:   5 * time.Second,
		// Redirects could lead somewhere the check above didn't see; don't follow them.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

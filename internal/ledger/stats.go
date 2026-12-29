package ledger

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// DayStats is one day of activity in one currency.
type DayStats struct {
	Day      time.Time `json:"day"`
	Currency string    `json:"currency"`
	Posted   int       `json:"posted"`
	Declined int       `json:"declined"`
	Volume   int64     `json:"volume"`
}

type Stats struct {
	Customers   int              `json:"customers"`
	Accounts    int              `json:"accounts"`
	Posted24h   int              `json:"posted_24h"`
	Declined24h int              `json:"declined_24h"`
	Volume24h   map[string]int64 `json:"volume_24h"`
	Reversed7d  int              `json:"reversed_7d"`
	Tests24h    int              `json:"tests_24h"` // stress-test transfers, left out of the other figures
	Days        []DayStats       `json:"days"`
	Declines    map[string]int   `json:"declines_7d"`
	Webhooks    struct {
		Succeeded24h int `json:"succeeded_24h"`
		Failed24h    int `json:"failed_24h"`
		Pending      int `json:"pending"`
		Retried24h   int `json:"retried_24h"`
	} `json:"webhooks"`
	Balanced bool   `json:"books_balance"`
	Problem  string `json:"problem,omitempty"`
}

// Stats summarises the ledger for the console's home page.
func (l *Ledger) Stats(ctx context.Context, days int) (Stats, error) {
	var s Stats
	s.Volume24h = map[string]int64{}
	s.Declines = map[string]int{}
	err := l.pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM customers), (SELECT count(*) FROM accounts),
		       count(*) FILTER (WHERE status = 'posted' AND created_at > now() - interval '24 hours'),
		       count(*) FILTER (WHERE status = 'declined' AND created_at > now() - interval '24 hours'),
		       count(*) FILTER (WHERE status = 'posted' AND reverses_id IS NOT NULL AND created_at > now() - interval '7 days'),
		       (SELECT count(*) FROM transfers t WHERE NOT (`+notTest+`) AND created_at > now() - interval '24 hours')
		FROM transfers t WHERE `+notTest).Scan(&s.Customers, &s.Accounts, &s.Posted24h, &s.Declined24h, &s.Reversed7d, &s.Tests24h)
	if err != nil {
		return s, err
	}
	rows, err := l.pool.Query(ctx, `
		SELECT currency, SUM(amount) FROM transfers t
		WHERE status = 'posted' AND created_at > now() - interval '24 hours' AND `+notTest+` GROUP BY currency`)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		var c string
		var v int64
		if err := rows.Scan(&c, &v); err != nil {
			rows.Close()
			return s, err
		}
		s.Volume24h[c] = v
	}
	rows.Close()

	rows, err = l.pool.Query(ctx, `
		SELECT decline_reason, count(*) FROM transfers t
		WHERE status = 'declined' AND created_at > now() - interval '7 days' AND `+notTest+` GROUP BY 1`)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		var r string
		var n int
		if err := rows.Scan(&r, &n); err != nil {
			rows.Close()
			return s, err
		}
		s.Declines[r] = n
	}
	rows.Close()

	// generate_series gives every day a row, so quiet days show as zero, not as gaps.
	rows, err = l.pool.Query(ctx, `
		SELECT d.day, c.currency,
		       count(t.id) FILTER (WHERE t.status = 'posted'),
		       count(t.id) FILTER (WHERE t.status = 'declined'),
		       COALESCE(SUM(t.amount) FILTER (WHERE t.status = 'posted'), 0)
		FROM generate_series(date_trunc('day', now()) - make_interval(days => $1 - 1), date_trunc('day', now()), interval '1 day') AS d(day)
		CROSS JOIN (SELECT DISTINCT currency FROM accounts) c
		LEFT JOIN transfers t ON t.currency = c.currency
		     AND t.created_at >= d.day AND t.created_at < d.day + interval '1 day' AND `+notTest+`
		GROUP BY d.day, c.currency ORDER BY d.day, c.currency`, days)
	if err != nil {
		return s, err
	}
	s.Days, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (DayStats, error) {
		var d DayStats
		err := r.Scan(&d.Day, &d.Currency, &d.Posted, &d.Declined, &d.Volume)
		return d, err
	})
	if err != nil {
		return s, err
	}
	err = l.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'succeeded' AND created_at > now() - interval '24 hours'),
		       count(*) FILTER (WHERE status = 'failed' AND created_at > now() - interval '24 hours'),
		       count(*) FILTER (WHERE status = 'pending'),
		       count(*) FILTER (WHERE attempts > 1 AND created_at > now() - interval '24 hours')
		FROM webhook_deliveries`).Scan(&s.Webhooks.Succeeded24h, &s.Webhooks.Failed24h, &s.Webhooks.Pending, &s.Webhooks.Retried24h)
	if err != nil {
		return s, err
	}
	if err := l.CheckInvariants(ctx); err != nil {
		s.Problem = err.Error()
	} else {
		s.Balanced = true
	}
	return s, nil
}

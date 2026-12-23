package ledger

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Event is something that happened in the ledger, kept for the audit trail and
// delivered to webhook endpoints.
type Event struct {
	ID        int64           `json:"id"`
	Type      string          `json:"type"`
	SubjectID int64           `json:"subject_id"`
	Payload   json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
}

// EventTypes are the events a webhook endpoint can subscribe to.
var EventTypes = []string{
	"transfer.posted", "transfer.declined", "transfer.reversed",
	"account.frozen", "account.unfrozen",
}

// emit writes an event and queues a delivery for every active endpoint that wants it,
// inside the caller's transaction (the outbox pattern).
func emit(ctx context.Context, tx pgx.Tx, typ string, subjectID int64, payload any, at *time.Time) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var id int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO events (type, subject_id, payload, created_at) VALUES ($1, $2, $3, COALESCE($4, now()))
		RETURNING id`, typ, subjectID, body, at).Scan(&id); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO webhook_deliveries (event_id, endpoint_id, created_at, next_attempt_at)
		SELECT $1, id, COALESCE($3, now()), COALESCE($3, now()) FROM webhook_endpoints
		WHERE active AND ($2 = ANY(events) OR '*' = ANY(events))`, id, typ, at)
	return err
}

type EventFilter struct {
	Type      string
	Prefix    string
	SubjectID int64
	Before    int64
	Limit     int
}

func (l *Ledger) ListEvents(ctx context.Context, f EventFilter) ([]Event, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Before <= 0 {
		f.Before = 1<<63 - 1
	}
	rows, err := l.pool.Query(ctx, `
		SELECT id, type, subject_id, payload, created_at FROM events
		WHERE ($1 = '' OR type = $1) AND ($2 = '' OR starts_with(type, $2))
		  AND ($3 = 0 OR subject_id = $3) AND id < $4
		ORDER BY id DESC LIMIT $5`,
		f.Type, f.Prefix, f.SubjectID, f.Before, f.Limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanEvent)
}

func scanEvent(r pgx.CollectableRow) (Event, error) {
	var e Event
	err := r.Scan(&e.ID, &e.Type, &e.SubjectID, &e.Payload, &e.CreatedAt)
	return e, err
}

func validEventTypes(types []string) bool {
	if len(types) == 0 {
		return false
	}
	for _, t := range types {
		if t == "*" {
			continue
		}
		ok := false
		for _, known := range EventTypes {
			ok = ok || t == known
		}
		if !ok || strings.TrimSpace(t) == "" {
			return false
		}
	}
	return true
}

package ledger

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// What an API key may do. Each scope stands alone: a key that writes transfers can't read
// balances unless it has both.
const (
	ScopeRead  = "read"  // look at accounts, transfers, events and reports
	ScopeWrite = "write" // move money and open accounts
	ScopeAdmin = "admin" // freeze accounts, and manage webhooks, whose secrets it can see
)

// Scopes lists every scope a key can have.
var Scopes = []string{ScopeRead, ScopeWrite, ScopeAdmin}

// ErrBadKey is the one answer for a key that is unknown, mistyped or revoked.
var ErrBadKey = errors.New("invalid API key")

// APIKey describes a key. The key itself exists only in the answer to CreateKey.
type APIKey struct {
	ID         int64
	Name       string
	Prefix     string // the first characters, to recognise it in a list or a log
	Scopes     []string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

// Allows reports whether the key has a scope.
func (k APIKey) Allows(scope string) bool { return slices.Contains(k.Scopes, scope) }

func hashKey(key string) []byte {
	sum := sha256.Sum256([]byte(key))
	return sum[:]
}

const keyColumns = `id, name, prefix, scopes, created_at, last_used_at, revoked_at`

func scanKey(row pgx.Row) (APIKey, error) {
	var k APIKey
	err := row.Scan(&k.ID, &k.Name, &k.Prefix, &k.Scopes, &k.CreatedAt, &k.LastUsedAt, &k.RevokedAt)
	return k, err
}

// CreateKey makes a key and returns it in full, once.
func (l *Ledger) CreateKey(ctx context.Context, name string, scopes []string) (string, APIKey, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", APIKey{}, invalid("name must be 1 to 100 characters")
	}
	if len(scopes) == 0 {
		return "", APIKey{}, invalid("give the key at least one scope: %s", strings.Join(Scopes, ", "))
	}
	for _, s := range scopes {
		if !slices.Contains(Scopes, s) {
			return "", APIKey{}, invalid("unknown scope %q (there are %s)", s, strings.Join(Scopes, ", "))
		}
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", APIKey{}, err
	}
	key := "ledger_" + hex.EncodeToString(random)
	k, err := scanKey(l.pool.QueryRow(ctx, `
		INSERT INTO api_keys (name, prefix, hash, scopes) VALUES ($1, $2, $3, $4) RETURNING `+keyColumns,
		name, key[:13], hashKey(key), scopes))
	return key, k, err
}

// Authenticate finds the key a request came with. Looking it up by hash means the time it
// takes says nothing about how close a guess was.
func (l *Ledger) Authenticate(ctx context.Context, key string) (APIKey, error) {
	k, err := scanKey(l.pool.QueryRow(ctx, `SELECT `+keyColumns+` FROM api_keys WHERE hash = $1`, hashKey(key)))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && k.RevokedAt != nil) {
		return APIKey{}, ErrBadKey
	}
	if err != nil {
		return APIKey{}, err
	}
	// Once a minute is precise enough to see which keys are in use, without a write per request.
	if k.LastUsedAt == nil || time.Since(*k.LastUsedAt) > time.Minute {
		if _, err := l.pool.Exec(ctx, `UPDATE api_keys SET last_used_at = now() WHERE id = $1`, k.ID); err != nil {
			return APIKey{}, err
		}
	}
	return k, nil
}

// ListKeys returns every key, revoked ones included, oldest first.
func (l *Ledger) ListKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := l.pool.Query(ctx, `SELECT `+keyColumns+` FROM api_keys ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (APIKey, error) { return scanKey(r) })
}

// RevokeKey stops a key from working, from the next request on.
func (l *Ledger) RevokeKey(ctx context.Context, id int64) error {
	tag, err := l.pool.Exec(ctx, `UPDATE api_keys SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

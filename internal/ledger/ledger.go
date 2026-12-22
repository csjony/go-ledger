// Package ledger is a double-entry ledger on PostgreSQL.
//
// Every transfer writes two entries, a debit and a credit, that sum to zero.
// Balances are cached on the account row and updated in the same database
// transaction as the entries, so they can never drift from the entry history.
package ledger

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/csjony/go-ledger/migrations"
)

var (
	ErrNotFound            = errors.New("not found")
	ErrInsufficientFunds   = errors.New("insufficient funds")
	ErrCurrencyMismatch    = errors.New("account currency does not match transfer currency")
	ErrIdempotencyConflict = errors.New("idempotency key already used for a different transfer")
)

// ValidationError is returned for bad input; its message is safe to show to API clients.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

type Account struct {
	ID             int64     `json:"id"`
	Name           string    `json:"name"`
	Currency       string    `json:"currency"`
	AllowOverdraft bool      `json:"allow_overdraft"`
	Balance        int64     `json:"balance"` // minor units, e.g. cents
	CreatedAt      time.Time `json:"created_at"`
}

type Transfer struct {
	ID             int64     `json:"id"`
	IdempotencyKey string    `json:"idempotency_key"`
	FromAccountID  int64     `json:"from_account_id"`
	ToAccountID    int64     `json:"to_account_id"`
	Amount         int64     `json:"amount"`
	Currency       string    `json:"currency"`
	Description    string    `json:"description"`
	CreatedAt      time.Time `json:"created_at"`
}

type Entry struct {
	ID         int64     `json:"id"`
	TransferID int64     `json:"transfer_id"`
	AccountID  int64     `json:"account_id"`
	Amount     int64     `json:"amount"` // negative = debit, positive = credit
	CreatedAt  time.Time `json:"created_at"`
}

type Ledger struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Ledger { return &Ledger{pool: pool} }

// Migrate applies the embedded SQL files in name order. Each file is idempotent.
func (l *Ledger) Migrate(ctx context.Context) error {
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		sql, err := migrations.FS.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := l.pool.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)

type NewAccount struct {
	Name           string `json:"name"`
	Currency       string `json:"currency"`
	AllowOverdraft bool   `json:"allow_overdraft"`
}

func (l *Ledger) CreateAccount(ctx context.Context, in NewAccount) (Account, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return Account{}, invalid("name must be 1 to 100 characters")
	}
	if !currencyRe.MatchString(in.Currency) {
		return Account{}, invalid("currency must be a 3-letter code like EUR")
	}
	var a Account
	err := l.pool.QueryRow(ctx, `
		INSERT INTO accounts (name, currency, allow_overdraft) VALUES ($1, $2, $3)
		RETURNING id, name, currency, allow_overdraft, balance, created_at`,
		in.Name, in.Currency, in.AllowOverdraft,
	).Scan(&a.ID, &a.Name, &a.Currency, &a.AllowOverdraft, &a.Balance, &a.CreatedAt)
	return a, err
}

func (l *Ledger) GetAccount(ctx context.Context, id int64) (Account, error) {
	var a Account
	err := l.pool.QueryRow(ctx, `
		SELECT id, name, currency, allow_overdraft, balance, created_at
		FROM accounts WHERE id = $1`, id,
	).Scan(&a.ID, &a.Name, &a.Currency, &a.AllowOverdraft, &a.Balance, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}

// ListEntries returns an account's entries newest first. Pass the last id you
// saw as before to get the next page (keyset pagination: fast at any depth).
func (l *Ledger) ListEntries(ctx context.Context, accountID, before int64, limit int) ([]Entry, error) {
	if _, err := l.GetAccount(ctx, accountID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if before <= 0 {
		before = 1<<63 - 1
	}
	rows, err := l.pool.Query(ctx, `
		SELECT id, transfer_id, account_id, amount, created_at
		FROM entries WHERE account_id = $1 AND id < $2
		ORDER BY id DESC LIMIT $3`, accountID, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Entry, error) {
		var e Entry
		err := r.Scan(&e.ID, &e.TransferID, &e.AccountID, &e.Amount, &e.CreatedAt)
		return e, err
	})
}

type NewTransfer struct {
	IdempotencyKey string `json:"-"`
	FromAccountID  int64  `json:"from_account_id"`
	ToAccountID    int64  `json:"to_account_id"`
	Amount         int64  `json:"amount"`
	Currency       string `json:"currency"`
	Description    string `json:"description"`
}

func (in NewTransfer) validate() error {
	switch {
	case in.IdempotencyKey == "" || len(in.IdempotencyKey) > 100:
		return invalid("Idempotency-Key header is required (1 to 100 characters)")
	case in.FromAccountID <= 0 || in.ToAccountID <= 0:
		return invalid("from_account_id and to_account_id are required")
	case in.FromAccountID == in.ToAccountID:
		return invalid("from and to accounts must differ")
	case in.Amount <= 0:
		return invalid("amount must be a positive number of minor units")
	case !currencyRe.MatchString(in.Currency):
		return invalid("currency must be a 3-letter code like EUR")
	case len(in.Description) > 200:
		return invalid("description must be 200 characters or fewer")
	}
	return nil
}

// sameRequest reports whether a stored transfer matches a retried request.
func (t Transfer) sameRequest(in NewTransfer) bool {
	return t.FromAccountID == in.FromAccountID && t.ToAccountID == in.ToAccountID &&
		t.Amount == in.Amount && t.Currency == in.Currency && t.Description == in.Description
}

// CreateTransfer moves money between two accounts, exactly once per idempotency key.
// It returns replayed=true when the key was already used for the same request,
// so a client that retries after a timeout gets the original result back.
func (l *Ledger) CreateTransfer(ctx context.Context, in NewTransfer) (t Transfer, replayed bool, err error) {
	if err := in.validate(); err != nil {
		return Transfer{}, false, err
	}
	if t, err := l.transferByKey(ctx, in.IdempotencyKey); err == nil {
		if !t.sameRequest(in) {
			return Transfer{}, false, ErrIdempotencyConflict
		}
		return t, true, nil
	} else if !errors.Is(err, ErrNotFound) {
		return Transfer{}, false, err
	}

	tx, err := l.pool.Begin(ctx)
	if err != nil {
		return Transfer{}, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit

	// Lock both accounts in id order. A fixed lock order means two transfers
	// in opposite directions can't deadlock each other.
	rows, err := tx.Query(ctx, `
		SELECT id, currency, allow_overdraft, balance FROM accounts
		WHERE id = ANY($1) ORDER BY id FOR UPDATE`,
		[]int64{in.FromAccountID, in.ToAccountID})
	if err != nil {
		return Transfer{}, false, err
	}
	type locked struct {
		currency       string
		allowOverdraft bool
		balance        int64
	}
	accounts := map[int64]locked{}
	for rows.Next() {
		var id int64
		var a locked
		if err := rows.Scan(&id, &a.currency, &a.allowOverdraft, &a.balance); err != nil {
			rows.Close()
			return Transfer{}, false, err
		}
		accounts[id] = a
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Transfer{}, false, err
	}

	from, okFrom := accounts[in.FromAccountID]
	to, okTo := accounts[in.ToAccountID]
	if !okFrom || !okTo {
		return Transfer{}, false, ErrNotFound
	}
	if from.currency != in.Currency || to.currency != in.Currency {
		return Transfer{}, false, ErrCurrencyMismatch
	}
	if !from.allowOverdraft && from.balance < in.Amount {
		return Transfer{}, false, ErrInsufficientFunds
	}

	// ON CONFLICT covers a race: another request with the same key committed
	// after our first lookup. We then return that one instead of moving money twice.
	err = tx.QueryRow(ctx, `
		INSERT INTO transfers (idempotency_key, from_account_id, to_account_id, amount, currency, description)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING id, idempotency_key, from_account_id, to_account_id, amount, currency, description, created_at`,
		in.IdempotencyKey, in.FromAccountID, in.ToAccountID, in.Amount, in.Currency, in.Description,
	).Scan(&t.ID, &t.IdempotencyKey, &t.FromAccountID, &t.ToAccountID, &t.Amount, &t.Currency, &t.Description, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = tx.Rollback(ctx)
		existing, err := l.transferByKey(ctx, in.IdempotencyKey)
		if err != nil {
			return Transfer{}, false, err
		}
		if !existing.sameRequest(in) {
			return Transfer{}, false, ErrIdempotencyConflict
		}
		return existing, true, nil
	}
	if err != nil {
		return Transfer{}, false, err
	}

	batch := &pgx.Batch{}
	batch.Queue(`INSERT INTO entries (transfer_id, account_id, amount) VALUES ($1, $2, $3), ($1, $4, $5)`,
		t.ID, in.FromAccountID, -in.Amount, in.ToAccountID, in.Amount)
	batch.Queue(`UPDATE accounts SET balance = balance - $2 WHERE id = $1`, in.FromAccountID, in.Amount)
	batch.Queue(`UPDATE accounts SET balance = balance + $2 WHERE id = $1`, in.ToAccountID, in.Amount)
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return Transfer{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Transfer{}, false, err
	}
	return t, false, nil
}

func (l *Ledger) GetTransfer(ctx context.Context, id int64) (Transfer, error) {
	return l.scanTransfer(l.pool.QueryRow(ctx, transferSelect+` WHERE id = $1`, id))
}

func (l *Ledger) transferByKey(ctx context.Context, key string) (Transfer, error) {
	return l.scanTransfer(l.pool.QueryRow(ctx, transferSelect+` WHERE idempotency_key = $1`, key))
}

const transferSelect = `
	SELECT id, idempotency_key, from_account_id, to_account_id, amount, currency, description, created_at
	FROM transfers`

func (l *Ledger) scanTransfer(row pgx.Row) (Transfer, error) {
	var t Transfer
	err := row.Scan(&t.ID, &t.IdempotencyKey, &t.FromAccountID, &t.ToAccountID, &t.Amount, &t.Currency, &t.Description, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, ErrNotFound
	}
	return t, err
}

// CheckInvariants verifies the books balance: all entries sum to zero, and each
// cached balance equals the sum of that account's entries. Used by tests and /healthz?deep=1.
func (l *Ledger) CheckInvariants(ctx context.Context) error {
	var total int64
	if err := l.pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount), 0) FROM entries`).Scan(&total); err != nil {
		return err
	}
	if total != 0 {
		return fmt.Errorf("entries sum to %d, expected 0", total)
	}
	var drifted int
	err := l.pool.QueryRow(ctx, `
		SELECT count(*) FROM accounts a
		WHERE a.balance <> (SELECT COALESCE(SUM(e.amount), 0) FROM entries e WHERE e.account_id = a.id)`,
	).Scan(&drifted)
	if err != nil {
		return err
	}
	if drifted > 0 {
		return fmt.Errorf("%d account balances differ from their entries", drifted)
	}
	return nil
}

// ListAccounts returns every account, oldest first.
func (l *Ledger) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := l.pool.Query(ctx, `
		SELECT id, name, currency, allow_overdraft, balance, created_at
		FROM accounts ORDER BY id LIMIT 500`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Account, error) {
		var a Account
		err := row.Scan(&a.ID, &a.Name, &a.Currency, &a.AllowOverdraft, &a.Balance, &a.CreatedAt)
		return a, err
	})
}

// ListTransfers returns the most recent transfers, newest first.
func (l *Ledger) ListTransfers(ctx context.Context, limit int) ([]Transfer, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := l.pool.Query(ctx, transferSelect+` ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Transfer, error) {
		var t Transfer
		err := row.Scan(&t.ID, &t.IdempotencyKey, &t.FromAccountID, &t.ToAccountID, &t.Amount, &t.Currency, &t.Description, &t.CreatedAt)
		return t, err
	})
}

// DeleteEverything empties the ledger. Only the public demo calls it, to start over.
func (l *Ledger) DeleteEverything(ctx context.Context) error {
	_, err := l.pool.Exec(ctx, `TRUNCATE entries, transfers, accounts RESTART IDENTITY`)
	return err
}

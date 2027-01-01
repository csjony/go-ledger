// Package ledger is a double-entry ledger on PostgreSQL.
//
// Every posted transfer writes two entries, a debit and a credit, that sum to zero.
// Balances are cached on the account row and updated in the same database
// transaction as the entries, so they can never drift from the entry history.
// Each change also writes an event in that transaction (the outbox), which the
// webhook worker delivers later.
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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/csjony/go-ledger/migrations"
)

var (
	ErrNotFound            = errors.New("not found")
	ErrInsufficientFunds   = errors.New("insufficient funds")
	ErrAccountFrozen       = errors.New("account is frozen")
	ErrCurrencyMismatch    = errors.New("account currency does not match transfer currency")
	ErrIdempotencyConflict = errors.New("idempotency key already used for a different transfer")
	ErrAlreadyReversed     = errors.New("transfer has already been reversed")
	ErrNotReversible       = errors.New("only posted transfers that aren't reversals can be reversed")
)

// Decline reasons stored on declined transfers.
const (
	ReasonInsufficientFunds = "insufficient_funds"
	ReasonAccountFrozen     = "account_frozen"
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
	CustomerID     *int64    `json:"customer_id"`
	CustomerName   string    `json:"customer_name,omitempty"`
	Frozen         bool      `json:"frozen"`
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
	Status         string    `json:"status"` // posted or declined
	DeclineReason  string    `json:"decline_reason,omitempty"`
	ReversesID     *int64    `json:"reverses_id"`
	CreatedAt      time.Time `json:"created_at"`
	// Filled in by the listing queries for display.
	FromName     string `json:"from_name,omitempty"`
	ToName       string `json:"to_name,omitempty"`
	ReversedByID *int64 `json:"reversed_by_id,omitempty"`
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

// Pool is the connection pool, for the reports in this package's callers' tests.
func (l *Ledger) Pool() *pgxpool.Pool { return l.pool }

// migrationLock is an arbitrary number that every copy of this service agrees on.
const migrationLock = 7_240_113

// Migrate applies the embedded SQL files in name order, all or nothing. Each file is
// idempotent, and a lock makes copies of the service that start together take turns.
func (l *Ledger) Migrate(ctx context.Context) error {
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	tx, err := l.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLock); err != nil {
		return err
	}
	for _, name := range names {
		sql, err := migrations.FS.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return tx.Commit(ctx)
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)

type NewAccount struct {
	Name           string `json:"name"`
	Currency       string `json:"currency"`
	AllowOverdraft bool   `json:"allow_overdraft"`
	CustomerID     *int64 `json:"customer_id"`
}

const accountSelect = `
	SELECT a.id, a.name, a.currency, a.allow_overdraft, a.balance, a.customer_id,
	       COALESCE(c.name, ''), a.frozen, a.created_at
	FROM accounts a LEFT JOIN customers c ON c.id = a.customer_id`

func scanAccount(row pgx.Row) (Account, error) {
	var a Account
	err := row.Scan(&a.ID, &a.Name, &a.Currency, &a.AllowOverdraft, &a.Balance, &a.CustomerID,
		&a.CustomerName, &a.Frozen, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}

func (l *Ledger) CreateAccount(ctx context.Context, in NewAccount) (Account, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return Account{}, invalid("name must be 1 to 100 characters")
	}
	if !currencyRe.MatchString(in.Currency) {
		return Account{}, invalid("currency must be a 3-letter code like EUR")
	}
	if in.CustomerID != nil {
		if _, err := l.GetCustomer(ctx, *in.CustomerID); err != nil {
			return Account{}, err
		}
	}
	var id int64
	err := l.pool.QueryRow(ctx, `
		INSERT INTO accounts (name, currency, allow_overdraft, customer_id) VALUES ($1, $2, $3, $4)
		RETURNING id`, in.Name, in.Currency, in.AllowOverdraft, in.CustomerID).Scan(&id)
	if err != nil {
		return Account{}, err
	}
	return l.GetAccount(ctx, id)
}

func (l *Ledger) GetAccount(ctx context.Context, id int64) (Account, error) {
	return scanAccount(l.pool.QueryRow(ctx, accountSelect+` WHERE a.id = $1`, id))
}

// SetFrozen freezes or unfreezes an account and records an event for it.
func (l *Ledger) SetFrozen(ctx context.Context, id int64, frozen bool) (Account, error) {
	tx, err := l.pool.Begin(ctx)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	tag, err := tx.Exec(ctx, `UPDATE accounts SET frozen = $2 WHERE id = $1 AND frozen <> $2`, id, frozen)
	if err != nil {
		return Account{}, err
	}
	if tag.RowsAffected() == 1 {
		a, err := scanAccount(tx.QueryRow(ctx, accountSelect+` WHERE a.id = $1`, id))
		if err != nil {
			return Account{}, err
		}
		kind := "account.unfrozen"
		if frozen {
			kind = "account.frozen"
		}
		if err := emit(ctx, tx, kind, a.ID, a, nil); err != nil {
			return Account{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Account{}, err
	}
	return l.GetAccount(ctx, id)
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
	return pgx.CollectRows(rows, scanEntry)
}

func scanEntry(r pgx.CollectableRow) (Entry, error) {
	var e Entry
	err := r.Scan(&e.ID, &e.TransferID, &e.AccountID, &e.Amount, &e.CreatedAt)
	return e, err
}

type NewTransfer struct {
	IdempotencyKey string `json:"-"`
	FromAccountID  int64  `json:"from_account_id"`
	ToAccountID    int64  `json:"to_account_id"`
	Amount         int64  `json:"amount"`
	Currency       string `json:"currency"`
	Description    string `json:"description"`
	// Set by Reverse, not by API clients.
	ReversesID int64 `json:"-"`
	// When it happened, for loading history (the demo). Zero means now.
	At time.Time `json:"-"`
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
	case in.Amount > 1_000_000_000_00:
		return invalid("amount is larger than this ledger accepts")
	case !currencyRe.MatchString(in.Currency):
		return invalid("currency must be a 3-letter code like EUR")
	case len(in.Description) > 200:
		return invalid("description must be 200 characters or fewer")
	}
	return nil
}

// sameRequest reports whether a stored transfer matches a retried request.
func (t Transfer) sameRequest(in NewTransfer) bool {
	reverses := int64(0)
	if t.ReversesID != nil {
		reverses = *t.ReversesID
	}
	return t.FromAccountID == in.FromAccountID && t.ToAccountID == in.ToAccountID &&
		t.Amount == in.Amount && t.Currency == in.Currency && t.Description == in.Description &&
		reverses == in.ReversesID
}

// declineErr turns a stored decline into the error callers check for.
func declineErr(t Transfer) error {
	switch t.DeclineReason {
	case ReasonInsufficientFunds:
		return ErrInsufficientFunds
	case ReasonAccountFrozen:
		return ErrAccountFrozen
	case "":
		return nil
	}
	return errors.New(t.DeclineReason)
}

// replay answers a retried request with the stored result, decline included.
func replay(t Transfer, in NewTransfer) (Transfer, bool, error) {
	if !t.sameRequest(in) {
		return Transfer{}, false, ErrIdempotencyConflict
	}
	return t, true, declineErr(t)
}

// CreateTransfer moves money between two accounts, exactly once per idempotency key.
//
// It returns replayed=true when the key was already used for the same request, so a
// client that retries after a timeout gets the original result back. A transfer that
// fails a business rule (not enough money, a frozen account) is stored as declined,
// with no entries, and returned together with ErrInsufficientFunds or ErrAccountFrozen.
func (l *Ledger) CreateTransfer(ctx context.Context, in NewTransfer) (t Transfer, replayed bool, err error) {
	if err := in.validate(); err != nil {
		return Transfer{}, false, err
	}
	if t, err := l.transferByKey(ctx, in.IdempotencyKey); err == nil {
		return replay(t, in)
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
		SELECT id, currency, allow_overdraft, balance, frozen FROM accounts
		WHERE id = ANY($1) ORDER BY id FOR UPDATE`,
		[]int64{in.FromAccountID, in.ToAccountID})
	if err != nil {
		return Transfer{}, false, err
	}
	type locked struct {
		currency       string
		allowOverdraft bool
		balance        int64
		frozen         bool
	}
	accounts := map[int64]locked{}
	for rows.Next() {
		var id int64
		var a locked
		if err := rows.Scan(&id, &a.currency, &a.allowOverdraft, &a.balance, &a.frozen); err != nil {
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
	status, reason := "posted", ""
	switch {
	case from.frozen || to.frozen:
		status, reason = "declined", ReasonAccountFrozen
	case !from.allowOverdraft && from.balance < in.Amount:
		status, reason = "declined", ReasonInsufficientFunds
	}

	var at *time.Time
	if !in.At.IsZero() {
		at = &in.At
	}
	var reverses *int64
	if in.ReversesID != 0 {
		reverses = &in.ReversesID
	}
	// ON CONFLICT covers a race: another request with the same key committed
	// after our first lookup. We then return that one instead of moving money twice.
	err = tx.QueryRow(ctx, `
		INSERT INTO transfers (idempotency_key, from_account_id, to_account_id, amount, currency,
		                       description, status, decline_reason, reverses_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, COALESCE($10, now()))
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING `+transferColumns,
		in.IdempotencyKey, in.FromAccountID, in.ToAccountID, in.Amount, in.Currency, in.Description,
		status, reason, reverses, at,
	).Scan(transferDest(&t)...)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = tx.Rollback(ctx)
		existing, err := l.transferByKey(ctx, in.IdempotencyKey)
		if err != nil {
			return Transfer{}, false, err
		}
		return replay(existing, in)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "transfers_one_reversal" {
		return Transfer{}, false, ErrAlreadyReversed
	}
	if err != nil {
		return Transfer{}, false, err
	}

	event := "transfer.declined"
	if status == "posted" {
		batch := &pgx.Batch{}
		batch.Queue(`INSERT INTO entries (transfer_id, account_id, amount, created_at) VALUES ($1, $2, $3, $6), ($1, $4, $5, $6)`,
			t.ID, in.FromAccountID, -in.Amount, in.ToAccountID, in.Amount, t.CreatedAt)
		batch.Queue(`UPDATE accounts SET balance = balance - $2 WHERE id = $1`, in.FromAccountID, in.Amount)
		batch.Queue(`UPDATE accounts SET balance = balance + $2 WHERE id = $1`, in.ToAccountID, in.Amount)
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			if errors.As(err, &pgErr) && pgErr.ConstraintName == "transfers_one_reversal" {
				return Transfer{}, false, ErrAlreadyReversed
			}
			return Transfer{}, false, err
		}
		event = "transfer.posted"
		if reverses != nil {
			event = "transfer.reversed"
		}
	}
	if err := emit(ctx, tx, event, t.ID, t, at); err != nil {
		return Transfer{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		if errors.As(err, &pgErr) && pgErr.ConstraintName == "transfers_one_reversal" {
			return Transfer{}, false, ErrAlreadyReversed
		}
		return Transfer{}, false, err
	}
	return t, false, declineErr(t)
}

// Reverse refunds a posted transfer by moving the same amount back, once.
// The reversal can itself be declined, for example when the receiver has spent the money.
func (l *Ledger) Reverse(ctx context.Context, id int64, key string) (Transfer, bool, error) {
	return l.ReverseAt(ctx, id, key, time.Time{})
}

// ReverseAt is Reverse with the time it happened, for loading history.
func (l *Ledger) ReverseAt(ctx context.Context, id int64, key string, at time.Time) (Transfer, bool, error) {
	orig, err := l.GetTransfer(ctx, id)
	if err != nil {
		return Transfer{}, false, err
	}
	if orig.Status != "posted" || orig.ReversesID != nil {
		return Transfer{}, false, ErrNotReversible
	}
	if key == "" {
		key = fmt.Sprintf("reverse-%d", id)
	}
	in := NewTransfer{
		IdempotencyKey: key, FromAccountID: orig.ToAccountID, ToAccountID: orig.FromAccountID,
		Amount: orig.Amount, Currency: orig.Currency, Description: fmt.Sprintf("Reversal of transfer #%d", id),
		ReversesID: id, At: at,
	}
	// A retry of an earlier, successful reversal is answered from the idempotency key.
	if existing, err := l.transferByKey(ctx, key); err == nil {
		return replay(existing, in)
	}
	if orig.ReversedByID != nil {
		return Transfer{}, false, ErrAlreadyReversed
	}
	return l.CreateTransfer(ctx, in)
}

const transferColumns = `id, idempotency_key, from_account_id, to_account_id, amount, currency,
	description, status, decline_reason, reverses_id, created_at`

func transferDest(t *Transfer) []any {
	return []any{&t.ID, &t.IdempotencyKey, &t.FromAccountID, &t.ToAccountID, &t.Amount, &t.Currency,
		&t.Description, &t.Status, &t.DeclineReason, &t.ReversesID, &t.CreatedAt}
}

const transferSelect = `
	SELECT t.id, t.idempotency_key, t.from_account_id, t.to_account_id, t.amount, t.currency,
	       t.description, t.status, t.decline_reason, t.reverses_id, t.created_at,
	       fa.name, ta.name,
	       (SELECT r.id FROM transfers r WHERE r.reverses_id = t.id AND r.status = 'posted')
	FROM transfers t
	JOIN accounts fa ON fa.id = t.from_account_id
	JOIN accounts ta ON ta.id = t.to_account_id`

func scanTransferRow(row pgx.Row) (Transfer, error) {
	var t Transfer
	dest := append(transferDest(&t), &t.FromName, &t.ToName, &t.ReversedByID)
	err := row.Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, ErrNotFound
	}
	return t, err
}

func (l *Ledger) GetTransfer(ctx context.Context, id int64) (Transfer, error) {
	return scanTransferRow(l.pool.QueryRow(ctx, transferSelect+` WHERE t.id = $1`, id))
}

func (l *Ledger) transferByKey(ctx context.Context, key string) (Transfer, error) {
	return scanTransferRow(l.pool.QueryRow(ctx, transferSelect+` WHERE t.idempotency_key = $1`, key))
}

// TransferDetail is one transfer with everything an operator needs to look into it.
type TransferDetail struct {
	Transfer
	Entries []Entry `json:"entries"`
	Events  []Event `json:"events"`
}

func (l *Ledger) GetTransferDetail(ctx context.Context, id int64) (TransferDetail, error) {
	t, err := l.GetTransfer(ctx, id)
	if err != nil {
		return TransferDetail{}, err
	}
	rows, err := l.pool.Query(ctx, `
		SELECT id, transfer_id, account_id, amount, created_at FROM entries
		WHERE transfer_id = $1 ORDER BY id`, id)
	if err != nil {
		return TransferDetail{}, err
	}
	entries, err := pgx.CollectRows(rows, scanEntry)
	if err != nil {
		return TransferDetail{}, err
	}
	events, err := l.ListEvents(ctx, EventFilter{SubjectID: id, Prefix: "transfer.", Limit: 20})
	if err != nil {
		return TransferDetail{}, err
	}
	return TransferDetail{Transfer: t, Entries: entries, Events: events}, nil
}

// TransferFilter narrows ListTransfers. Zero values mean "any".
type TransferFilter struct {
	AccountID  int64
	CustomerID int64
	Status     string
	Query      string // matches the description or the idempotency key
	Before     int64  // keyset pagination: ids below this one
	Limit      int
	HideTests  bool // leave out stress-test transfers (idempotency keys starting with TestKeyPrefix)
}

// TestKeyPrefix marks transfers sent by the console's stress test. They are real
// transfers and stay in the books, but the console can leave them out of its lists
// and figures so a burst of identical test payments doesn't drown the story.
const TestKeyPrefix = "test_"

// notTest is a SQL condition on transfers aliased t that leaves stress tests out.
const notTest = `t.idempotency_key NOT LIKE 'test\_%'`

// ListTransfers returns transfers newest first.
func (l *Ledger) ListTransfers(ctx context.Context, f TransferFilter) ([]Transfer, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	where := []string{"TRUE"}
	args := []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}
	if f.AccountID > 0 {
		add("(t.from_account_id = ? OR t.to_account_id = ?)", f.AccountID)
	}
	if f.CustomerID > 0 {
		add("(fa.customer_id = ? OR ta.customer_id = ?)", f.CustomerID)
	}
	if f.Status != "" {
		add("t.status = ?", f.Status)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		add("(t.description ILIKE ? OR t.idempotency_key ILIKE ?)", "%"+q+"%")
	}
	if f.Before > 0 {
		add("t.id < ?", f.Before)
	}
	if f.HideTests {
		where = append(where, notTest)
	}
	args = append(args, f.Limit)
	rows, err := l.pool.Query(ctx, transferSelect+` WHERE `+strings.Join(where, " AND ")+
		fmt.Sprintf(` ORDER BY t.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Transfer, error) { return scanTransferRow(r) })
}

// CheckInvariants verifies the books balance: all entries sum to zero, each transfer's
// entries sum to zero, declined transfers have none, and each cached balance equals the
// sum of that account's entries. Used by tests and /healthz?deep=1.
func (l *Ledger) CheckInvariants(ctx context.Context) error {
	var total int64
	if err := l.pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount), 0) FROM entries`).Scan(&total); err != nil {
		return err
	}
	if total != 0 {
		return fmt.Errorf("entries sum to %d, expected 0", total)
	}
	var unbalanced int
	err := l.pool.QueryRow(ctx, `
		SELECT count(*) FROM transfers t
		WHERE (t.status = 'posted' AND (SELECT count(*) FROM entries e WHERE e.transfer_id = t.id) <> 2)
		   OR (t.status = 'declined' AND EXISTS (SELECT 1 FROM entries e WHERE e.transfer_id = t.id))
		   OR (SELECT COALESCE(SUM(e.amount), 0) FROM entries e WHERE e.transfer_id = t.id) <> 0`,
	).Scan(&unbalanced)
	if err != nil {
		return err
	}
	if unbalanced > 0 {
		return fmt.Errorf("%d transfers have the wrong entries", unbalanced)
	}
	var drifted int
	err = l.pool.QueryRow(ctx, `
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
	rows, err := l.pool.Query(ctx, accountSelect+` ORDER BY a.id LIMIT 500`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Account, error) { return scanAccount(r) })
}

// DeleteEverything empties the ledger. Only the public demo calls it, to start over.
func (l *Ledger) DeleteEverything(ctx context.Context) error {
	_, err := l.pool.Exec(ctx, `TRUNCATE webhook_attempts, webhook_deliveries, webhook_endpoints, events,
		entries, transfers, accounts, customers RESTART IDENTITY`)
	return err
}

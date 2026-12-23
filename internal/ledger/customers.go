package ledger

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Customer struct {
	ID        int64            `json:"id"`
	Name      string           `json:"name"`
	Email     string           `json:"email"`
	Kind      string           `json:"kind"` // business or person
	Country   string           `json:"country"`
	CreatedAt time.Time        `json:"created_at"`
	Accounts  int              `json:"accounts"`
	Balances  map[string]int64 `json:"balances"` // per currency, minor units
	Frozen    bool             `json:"frozen"`   // any of their accounts is frozen
}

type NewCustomer struct {
	Name    string `json:"name"`
	Email   string `json:"email"`
	Kind    string `json:"kind"`
	Country string `json:"country"`
}

var (
	countryRe = regexp.MustCompile(`^[A-Z]{2}$`)
	emailRe   = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

func (l *Ledger) CreateCustomer(ctx context.Context, in NewCustomer) (Customer, error) {
	in.Name, in.Email = strings.TrimSpace(in.Name), strings.TrimSpace(in.Email)
	if in.Kind == "" {
		in.Kind = "business"
	}
	if in.Country == "" {
		in.Country = "DE"
	}
	switch {
	case in.Name == "" || len(in.Name) > 100:
		return Customer{}, invalid("name must be 1 to 100 characters")
	case in.Email != "" && (!emailRe.MatchString(in.Email) || len(in.Email) > 200):
		return Customer{}, invalid("email doesn't look like an email address")
	case in.Kind != "business" && in.Kind != "person":
		return Customer{}, invalid("kind must be business or person")
	case !countryRe.MatchString(in.Country):
		return Customer{}, invalid("country must be a 2-letter code like DE")
	}
	var id int64
	err := l.pool.QueryRow(ctx, `INSERT INTO customers (name, email, kind, country) VALUES ($1, $2, $3, $4) RETURNING id`,
		in.Name, in.Email, in.Kind, in.Country).Scan(&id)
	if err != nil {
		return Customer{}, err
	}
	return l.GetCustomer(ctx, id)
}

const customerSelect = `
	SELECT c.id, c.name, c.email, c.kind, c.country, c.created_at,
	       (SELECT count(*) FROM accounts a WHERE a.customer_id = c.id),
	       EXISTS (SELECT 1 FROM accounts a WHERE a.customer_id = c.id AND a.frozen),
	       (SELECT COALESCE(jsonb_object_agg(currency, total), '{}') FROM (
	           SELECT currency, SUM(balance) AS total FROM accounts a
	           WHERE a.customer_id = c.id GROUP BY currency) s)
	FROM customers c`

func scanCustomer(row pgx.Row) (Customer, error) {
	var c Customer
	err := row.Scan(&c.ID, &c.Name, &c.Email, &c.Kind, &c.Country, &c.CreatedAt, &c.Accounts, &c.Frozen, &c.Balances)
	if errors.Is(err, pgx.ErrNoRows) {
		return Customer{}, ErrNotFound
	}
	return c, err
}

func (l *Ledger) GetCustomer(ctx context.Context, id int64) (Customer, error) {
	return scanCustomer(l.pool.QueryRow(ctx, customerSelect+` WHERE c.id = $1`, id))
}

// ListCustomers returns customers by name; q matches the name or email.
func (l *Ledger) ListCustomers(ctx context.Context, q string) ([]Customer, error) {
	rows, err := l.pool.Query(ctx, customerSelect+`
		WHERE $1 = '' OR c.name ILIKE '%' || $1 || '%' OR c.email ILIKE '%' || $1 || '%'
		ORDER BY c.name LIMIT 200`, strings.TrimSpace(q))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Customer, error) { return scanCustomer(r) })
}

// CustomerAccounts lists the accounts a customer owns.
func (l *Ledger) CustomerAccounts(ctx context.Context, id int64) ([]Account, error) {
	rows, err := l.pool.Query(ctx, accountSelect+` WHERE a.customer_id = $1 ORDER BY a.id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Account, error) { return scanAccount(r) })
}

// Package demo loads made-up customers, accounts and two weeks of payments for the
// public demo. The server only calls it with LEDGER_DEMO=true; every start begins from
// fresh books that end at the current time.
package demo

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/csjony/go-ledger/internal/ledger"
)

type Options struct {
	// SandboxBase is how the server reaches its own sandbox receiver.
	SandboxBase string
	// Now is when the history ends. Zero means time.Now().
	Now time.Time
}

type customer struct {
	name, email, kind, country, currency string
	// For businesses: what a typical payment to them costs, in whole units.
	low, high int
	// How often people pay them, relative to the others.
	weight int
}

var customers = []customer{
	{"Café Lumen", "hello@cafelumen.example", "business", "DE", "EUR", 3, 14, 10},
	{"Nordlicht Books", "orders@nordlicht.example", "business", "DE", "EUR", 9, 48, 4},
	{"Harbor Bikes", "shop@harborbikes.example", "business", "NL", "EUR", 35, 420, 1},
	{"Pixel & Pine Studio", "billing@pixelpine.example", "business", "IE", "EUR", 60, 320, 1},
	{"Atlas Freight", "ar@atlasfreight.example", "business", "US", "USD", 20, 95, 1},
	{"Ana Weber", "ana.weber@mail.example", "person", "DE", "EUR", 0, 0, 0},
	{"Ben Okafor", "ben.okafor@mail.example", "person", "IE", "EUR", 0, 0, 0},
	{"Clara Jensen", "clara.j@mail.example", "person", "DK", "EUR", 0, 0, 0},
	{"Hugo Martin", "hugo.martin@mail.example", "person", "FR", "EUR", 0, 0, 0},
	{"Iris Novak", "iris.novak@mail.example", "person", "CZ", "EUR", 0, 0, 0},
	{"Dev Patel", "dev.patel@mail.example", "person", "GB", "EUR", 0, 0, 0},
	{"Grace Liu", "grace.liu@mail.example", "person", "US", "USD", 0, 0, 0},
}

const days = 14

// Platform accounts, created first, so their ids are 1, 2 and 3.
const (
	settlementEUR = 1
	feesEUR       = 2
	settlementUSD = 3
)

type op struct {
	at  time.Time
	run func(at time.Time) error
}

type sim struct {
	ctx       context.Context
	l         *ledger.Ledger
	rng       *rand.Rand
	acct      map[string]int64 // customer name -> account id
	byCur     map[string][]customer
	received  map[int64]int64 // business account -> volume received today, for fees
	keyN      int
	reversals []int64 // transfer ids to refund later
}

func (s *sim) key(prefix string) string {
	s.keyN++
	const letters = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, 10)
	for i := range b {
		b[i] = letters[s.rng.IntN(len(letters))]
	}
	return fmt.Sprintf("%s_%s", prefix, b)
}

// transfer posts one transfer. Declines are part of the story, not errors.
func (s *sim) transfer(at time.Time, prefix string, from, to int64, amount int64, currency, what string) (ledger.Transfer, error) {
	t, _, err := s.l.CreateTransfer(s.ctx, ledger.NewTransfer{
		IdempotencyKey: s.key(prefix), FromAccountID: from, ToAccountID: to, Amount: amount,
		Currency: currency, Description: what, At: at,
	})
	if errors.Is(err, ledger.ErrInsufficientFunds) || errors.Is(err, ledger.ErrAccountFrozen) {
		return t, nil
	}
	return t, err
}

func (s *sim) persons(currency string) []customer {
	var out []customer
	for _, c := range s.byCur[currency] {
		if c.kind == "person" {
			out = append(out, c)
		}
	}
	return out
}

func (s *sim) pickBusiness(currency string) customer {
	var pool []customer
	for _, c := range s.byCur[currency] {
		for range c.weight {
			pool = append(pool, c)
		}
	}
	return pool[s.rng.IntN(len(pool))]
}

func (s *sim) cents(low, high int) int64 {
	return int64(low*100 + s.rng.IntN((high-low)*100+1))
}

// Seed empties the ledger and loads the demo books, ending at opts.Now.
func Seed(ctx context.Context, l *ledger.Ledger, opts Options) error {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	if err := l.DeleteEverything(ctx); err != nil {
		return err
	}
	for _, a := range []ledger.NewAccount{
		{Name: "Settlement (bank)", Currency: "EUR", AllowOverdraft: true},
		{Name: "Platform fees", Currency: "EUR"},
		{Name: "Settlement (US bank)", Currency: "USD", AllowOverdraft: true},
	} {
		if _, err := l.CreateAccount(ctx, a); err != nil {
			return err
		}
	}
	s := &sim{ctx: ctx, l: l, rng: rand.New(rand.NewPCG(2026, 12)), acct: map[string]int64{},
		byCur: map[string][]customer{}, received: map[int64]int64{}}
	for _, c := range customers {
		cust, err := l.CreateCustomer(ctx, ledger.NewCustomer{Name: c.name, Email: c.email, Kind: c.kind, Country: c.country})
		if err != nil {
			return err
		}
		name := c.name + " · main"
		if c.kind == "person" {
			name = c.name + " · wallet"
		}
		a, err := l.CreateAccount(ctx, ledger.NewAccount{Name: name, Currency: c.currency, CustomerID: &cust.ID})
		if err != nil {
			return err
		}
		s.acct[c.name] = a.ID
		s.byCur[c.currency] = append(s.byCur[c.currency], c)
	}

	start := now.Truncate(24*time.Hour).AddDate(0, 0, -(days - 1))
	var ops []op
	add := func(at time.Time, run func(time.Time) error) {
		if at.Before(now) {
			ops = append(ops, op{at, run})
		}
	}
	for d := range days {
		day := start.AddDate(0, 0, d)
		at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
		random := func() time.Time { return at(7+s.rng.IntN(15), s.rng.IntN(60)) }

		// People top up their wallets from their bank card every few days.
		if d%4 == 0 {
			for _, cur := range []string{"EUR", "USD"} {
				bank := int64(settlementEUR)
				if cur == "USD" {
					bank = settlementUSD
				}
				for _, p := range s.persons(cur) {
					p, bank, cur := p, bank, cur
					amount := s.cents(150, 600)
					add(at(8, s.rng.IntN(50)), func(t time.Time) error {
						_, err := s.transfer(t, "top", bank, s.acct[p.name], amount, cur, "Top-up from bank card")
						return err
					})
				}
			}
		}
		// Card payments to the businesses, more at weekends.
		n := 14 + s.rng.IntN(8)
		if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
			n += 6
		}
		for range n {
			payer := s.persons("EUR")[s.rng.IntN(len(s.persons("EUR")))]
			biz := s.pickBusiness("EUR")
			amount := s.cents(biz.low, biz.high)
			add(random(), func(t time.Time) error {
				tr, err := s.transfer(t, "pay", s.acct[payer.name], s.acct[biz.name], amount, "EUR", "Card payment · "+biz.name)
				if err == nil && tr.Status == "posted" {
					s.received[s.acct[biz.name]] += amount
					if (biz.name == "Nordlicht Books" || biz.name == "Harbor Bikes") && s.rng.IntN(9) == 0 {
						s.reversals = append(s.reversals, tr.ID)
					}
				}
				return err
			})
		}
		// Friends paying each other back.
		for range 1 + s.rng.IntN(3) {
			ps := s.persons("EUR")
			i, j := s.rng.IntN(len(ps)), s.rng.IntN(len(ps)-1)
			if j >= i {
				j++
			}
			from, to := ps[i], ps[j]
			what := []string{"Dinner, my half", "Concert tickets", "Train to Hamburg", "Birthday gift for Sam", "Groceries"}[s.rng.IntN(5)]
			amount := s.cents(8, 90)
			add(random(), func(t time.Time) error {
				_, err := s.transfer(t, "p2p", s.acct[from.name], s.acct[to.name], amount, "EUR", what)
				return err
			})
		}
		// The US side: a freight customer paying invoices.
		for range 1 + s.rng.IntN(2) {
			amount := s.cents(20, 95)
			add(random(), func(t time.Time) error {
				_, err := s.transfer(t, "pay", s.acct["Grace Liu"], s.acct["Atlas Freight"], amount, "USD", "Invoice payment · Atlas Freight")
				return err
			})
		}
		// Refunds a few days after the purchase.
		if d >= 3 {
			add(at(11, s.rng.IntN(60)), func(t time.Time) error {
				if len(s.reversals) == 0 {
					return nil
				}
				id := s.reversals[0]
				s.reversals = s.reversals[1:]
				_, _, err := l.ReverseAt(ctx, id, fmt.Sprintf("refund_%d", id), t)
				if errors.Is(err, ledger.ErrInsufficientFunds) {
					return nil
				}
				return err
			})
		}
		// Processing fees at the end of each day: 1.4% of what each business took in.
		dateLabel := day.Format("2 Jan")
		add(at(23, 30), func(t time.Time) error {
			for _, c := range s.byCur["EUR"] {
				acc := s.acct[c.name]
				fee := s.received[acc] * 14 / 1000
				s.received[acc] = 0
				if c.kind != "business" || fee == 0 {
					continue
				}
				if _, err := s.transfer(t, "fee", acc, feesEUR, fee, "EUR", "Processing fees for "+dateLabel); err != nil {
					return err
				}
			}
			return nil
		})
		// Payouts to the businesses' bank accounts every other day.
		if d%2 == 1 {
			add(at(18, 0), func(t time.Time) error {
				for _, c := range customers {
					if c.kind != "business" {
						continue
					}
					a, err := l.GetAccount(ctx, s.acct[c.name])
					if err != nil {
						return err
					}
					bank := int64(settlementEUR)
					if c.currency == "USD" {
						bank = settlementUSD
					}
					if amount := a.Balance * 8 / 10; amount > 1000 {
						if _, err := s.transfer(t, "po", a.ID, bank, amount, c.currency, "Payout to bank account"); err != nil {
							return err
						}
					}
				}
				return nil
			})
		}
	}
	sort.SliceStable(ops, func(i, j int) bool { return ops[i].at.Before(ops[j].at) })

	// Webhook endpoints were added a day ago, so the last day's events have deliveries.
	today := now.Add(-24 * time.Hour)
	endpointsMade := false
	for _, o := range ops {
		if !endpointsMade && !o.at.Before(today) {
			if err := makeEndpoints(ctx, l, opts.SandboxBase); err != nil {
				return err
			}
			endpointsMade = true
		}
		if err := o.run(o.at); err != nil {
			return err
		}
	}
	if !endpointsMade {
		if err := makeEndpoints(ctx, l, opts.SandboxBase); err != nil {
			return err
		}
	}

	if err := backfillDeliveries(ctx, l, now); err != nil {
		return err
	}

	// Compliance froze one wallet; her next payment is declined.
	iris := s.acct["Iris Novak"]
	if _, err := l.SetFrozen(ctx, iris, true); err != nil {
		return err
	}
	if _, err := s.transfer(time.Time{}, "pay", iris, s.acct["Café Lumen"], 420, "EUR", "Card payment · Café Lumen"); err != nil {
		return err
	}
	return nil
}

func makeEndpoints(ctx context.Context, l *ledger.Ledger, base string) error {
	if base == "" {
		base = "http://127.0.0.1:8080"
	}
	for _, e := range []ledger.NewEndpoint{
		{URL: base + "/sandbox/receiver/ok", Description: "Order service", Events: []string{"transfer.posted", "transfer.declined", "transfer.reversed"}},
		{URL: base + "/sandbox/receiver/flaky", Description: "Accounting sync", Events: []string{"transfer.posted", "transfer.reversed"}},
		{URL: base + "/sandbox/receiver/down", Description: "Legacy CRM (being retired)", Events: []string{"*"}},
	} {
		if _, err := l.CreateEndpoint(ctx, e, nil); err != nil {
			return err
		}
	}
	return nil
}

// Traffic posts one made-up payment, so the live demo keeps moving while someone watches.
func Traffic(ctx context.Context, l *ledger.Ledger, rng *rand.Rand) error {
	accounts, err := l.ListAccounts(ctx)
	if err != nil {
		return err
	}
	kinds := map[string]string{}
	for _, c := range customers {
		kinds[c.name] = c.kind
	}
	var people, shops []ledger.Account
	for _, a := range accounts {
		if a.Currency != "EUR" || a.CustomerID == nil || a.Frozen {
			continue
		}
		switch kinds[a.CustomerName] {
		case "person":
			people = append(people, a)
		case "business":
			shops = append(shops, a)
		}
	}
	if len(people) == 0 || len(shops) == 0 {
		return nil
	}
	p, b := people[rng.IntN(len(people))], shops[rng.IntN(len(shops))]
	key := fmt.Sprintf("live_%d_%d", time.Now().UnixNano(), rng.IntN(1000))
	if p.Balance < 2000 {
		_, _, err := l.CreateTransfer(ctx, ledger.NewTransfer{IdempotencyKey: key + "_top", FromAccountID: settlementEUR,
			ToAccountID: p.ID, Amount: 30000, Currency: "EUR", Description: "Top-up from bank card"})
		return err
	}
	amount := int64(300 + rng.IntN(4500))
	_, _, err = l.CreateTransfer(ctx, ledger.NewTransfer{IdempotencyKey: key, FromAccountID: p.ID, ToAccountID: b.ID,
		Amount: amount, Currency: "EUR", Description: "Card payment · " + b.CustomerName})
	if errors.Is(err, ledger.ErrInsufficientFunds) || errors.Is(err, ledger.ErrAccountFrozen) {
		return nil
	}
	return err
}

// backfillDeliveries writes what the webhook worker would have done with deliveries
// older than 45 minutes, so the demo opens with a history: the healthy endpoint took
// everything at once, the flaky one needed a second try for every other event, and the
// one that's down ran out of retries.
func backfillDeliveries(ctx context.Context, l *ledger.Ledger, now time.Time) error {
	_, err := l.Pool().Exec(ctx, `
		WITH old AS (
		    SELECT d.id, d.created_at, d.event_id, e.url FROM webhook_deliveries d
		    JOIN webhook_endpoints e ON e.id = d.endpoint_id
		    WHERE d.created_at < $1::timestamptz - interval '45 minutes'
		), plan AS (
		    SELECT id, created_at, CASE
		        WHEN url LIKE '%/down' THEN 6
		        WHEN url LIKE '%/flaky' AND event_id % 2 = 1 THEN 2
		        ELSE 1 END AS tries,
		      url LIKE '%/down' AS dead
		    FROM old
		), attempts AS (
		    INSERT INTO webhook_attempts (delivery_id, attempted_at, status_code, error, duration_ms)
		    SELECT p.id,
		           p.created_at + (ARRAY[0, 10, 40, 160, 760, 2560])[n] * interval '1 second',
		           CASE WHEN p.dead OR n < p.tries THEN (CASE WHEN p.dead THEN 503 ELSE 500 END) ELSE 200 END,
		           CASE WHEN p.dead OR n < p.tries THEN 'HTTP ' || (CASE WHEN p.dead THEN 503 ELSE 500 END) ELSE '' END,
		           3 + (p.id * 7 + n * 13) % 40
		    FROM plan p, generate_series(1, p.tries) AS n
		    RETURNING delivery_id
		)
		UPDATE webhook_deliveries d SET
		    attempts = p.tries,
		    status = CASE WHEN p.dead THEN 'failed' ELSE 'succeeded' END,
		    last_status_code = CASE WHEN p.dead THEN 503 ELSE 200 END,
		    last_error = CASE WHEN p.dead THEN 'HTTP 503' ELSE '' END,
		    delivered_at = CASE WHEN p.dead THEN NULL
		        ELSE p.created_at + (ARRAY[0, 10])[p.tries] * interval '1 second' END
		FROM plan p WHERE d.id = p.id`, now)
	return err
}

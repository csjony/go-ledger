package ledger

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// StatementLine is one line of an outside statement, such as the bank's, for an account.
// Amount is signed from the account's point of view: money in is positive.
type StatementLine struct {
	Date      time.Time `json:"date"`
	Reference string    `json:"reference"`
	Amount    int64     `json:"amount"`
}

// ParseStatement reads a CSV with date, reference and amount columns (in any order,
// header required). Amounts are decimals like 1250.00 or -12.30.
func ParseStatement(r io.Reader) ([]StatementLine, error) {
	rows, err := csv.NewReader(io.LimitReader(r, 1<<20)).ReadAll()
	if err != nil {
		return nil, invalid("couldn't read the CSV: %v", err)
	}
	if len(rows) < 2 {
		return nil, invalid("the statement has no lines")
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	di, okD := col["date"]
	ri, okR := col["reference"]
	ai, okA := col["amount"]
	if !okD || !okR || !okA {
		return nil, invalid("the CSV needs date, reference and amount columns")
	}
	var out []StatementLine
	for n, row := range rows[1:] {
		if len(row) <= max(di, ri, ai) {
			return nil, invalid("line %d has too few columns", n+2)
		}
		d, err := time.Parse("2006-01-02", strings.TrimSpace(row[di]))
		if err != nil {
			return nil, invalid("line %d: date must look like 2026-12-01", n+2)
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(row[ai]), 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) || math.Abs(f) > 1e10 {
			return nil, invalid("line %d: amount must be a number like -12.30", n+2)
		}
		out = append(out, StatementLine{Date: d, Reference: strings.TrimSpace(row[ri]), Amount: int64(math.Round(f * 100))})
	}
	return out, nil
}

// ReconRow is one reference compared between the statement and the ledger.
type ReconRow struct {
	Reference       string     `json:"reference"`
	Status          string     `json:"status"` // matched, amount_mismatch, missing_in_ledger, missing_in_statement
	StatementAmount *int64     `json:"statement_amount"`
	LedgerAmount    *int64     `json:"ledger_amount"`
	TransferID      *int64     `json:"transfer_id"`
	Description     string     `json:"description"`
	Date            *time.Time `json:"date"`
}

type ReconReport struct {
	AccountID      int64          `json:"account_id"`
	Currency       string         `json:"currency"`
	From           time.Time      `json:"from"`
	To             time.Time      `json:"to"`
	StatementTotal int64          `json:"statement_total"`
	LedgerTotal    int64          `json:"ledger_total"`
	Difference     int64          `json:"difference"`
	Counts         map[string]int `json:"counts"`
	Rows           []ReconRow     `json:"rows"`
}

// Reconcile compares an outside statement with the account's posted transfers over the
// statement's dates. Lines are matched on the reference, which is the idempotency key.
func (l *Ledger) Reconcile(ctx context.Context, accountID int64, lines []StatementLine) (ReconReport, error) {
	acc, err := l.GetAccount(ctx, accountID)
	if err != nil {
		return ReconReport{}, err
	}
	if len(lines) == 0 {
		return ReconReport{}, invalid("the statement has no lines")
	}
	from, to := lines[0].Date, lines[0].Date
	for _, ln := range lines {
		if ln.Date.Before(from) {
			from = ln.Date
		}
		if ln.Date.After(to) {
			to = ln.Date
		}
	}
	rows, err := l.pool.Query(ctx, `
		SELECT t.id, t.idempotency_key, t.description, t.created_at,
		       CASE WHEN t.to_account_id = $1 THEN t.amount ELSE -t.amount END
		FROM transfers t
		WHERE t.status = 'posted' AND (t.from_account_id = $1 OR t.to_account_id = $1)
		  AND t.created_at >= $2::timestamptz AND t.created_at < $3::timestamptz + interval '1 day'`, accountID, from, to)
	if err != nil {
		return ReconReport{}, err
	}
	type posted struct {
		id     int64
		desc   string
		at     time.Time
		amount int64
	}
	ledger := map[string]posted{}
	for rows.Next() {
		var key string
		var p posted
		if err := rows.Scan(&p.id, &key, &p.desc, &p.at, &p.amount); err != nil {
			rows.Close()
			return ReconReport{}, err
		}
		ledger[key] = p
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ReconReport{}, err
	}

	rep := ReconReport{AccountID: accountID, Currency: acc.Currency, From: from, To: to, Counts: map[string]int{}}
	seen := map[string]bool{}
	for _, ln := range lines {
		ln := ln
		rep.StatementTotal += ln.Amount
		row := ReconRow{Reference: ln.Reference, StatementAmount: &ln.Amount, Date: &ln.Date}
		if p, ok := ledger[ln.Reference]; ok && !seen[ln.Reference] {
			seen[ln.Reference] = true
			row.LedgerAmount, row.TransferID, row.Description = &p.amount, &p.id, p.desc
			row.Status = "matched"
			if p.amount != ln.Amount {
				row.Status = "amount_mismatch"
			}
		} else {
			row.Status = "missing_in_ledger"
		}
		rep.Rows = append(rep.Rows, row)
	}
	for key, p := range ledger {
		rep.LedgerTotal += p.amount
		if !seen[key] {
			p := p
			at := p.at.UTC().Truncate(24 * time.Hour)
			rep.Rows = append(rep.Rows, ReconRow{Reference: key, Status: "missing_in_statement",
				LedgerAmount: &p.amount, TransferID: &p.id, Description: p.desc, Date: &at})
		}
	}
	order := map[string]int{"amount_mismatch": 0, "missing_in_ledger": 1, "missing_in_statement": 2, "matched": 3}
	sort.SliceStable(rep.Rows, func(i, j int) bool {
		a, b := rep.Rows[i], rep.Rows[j]
		if order[a.Status] != order[b.Status] {
			return order[a.Status] < order[b.Status]
		}
		return a.Date.Before(*b.Date)
	})
	for _, r := range rep.Rows {
		rep.Counts[r.Status]++
	}
	rep.Difference = rep.StatementTotal - rep.LedgerTotal
	return rep, nil
}

// SampleStatement builds a bank statement for an account from its last week of
// transfers, with the kinds of differences a real one has: a bank fee the ledger
// doesn't know about, a payout still in transit, and one amount that doesn't match.
func (l *Ledger) SampleStatement(ctx context.Context, accountID int64, now time.Time) (string, error) {
	if _, err := l.GetAccount(ctx, accountID); err != nil {
		return "", err
	}
	from := now.UTC().AddDate(0, 0, -6).Truncate(24 * time.Hour)
	rows, err := l.pool.Query(ctx, `
		SELECT t.idempotency_key, t.created_at, CASE WHEN t.to_account_id = $1 THEN t.amount ELSE -t.amount END
		FROM transfers t
		WHERE t.status = 'posted' AND (t.from_account_id = $1 OR t.to_account_id = $1) AND t.created_at >= $2
		ORDER BY t.id`, accountID, from)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("date,reference,amount\n")
	type line struct {
		key    string
		at     time.Time
		amount int64
	}
	var lines []line
	for rows.Next() {
		var ln line
		if err := rows.Scan(&ln.key, &ln.at, &ln.amount); err != nil {
			return "", err
		}
		lines = append(lines, ln)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	for i, ln := range lines {
		switch {
		case i == len(lines)-1 && len(lines) > 3:
			continue // the newest one hasn't reached the bank yet
		case i == len(lines)/2 && len(lines) > 3:
			ln.amount += 100 // the bank booked one euro more
		}
		fmt.Fprintf(&b, "%s,%s,%.2f\n", ln.at.UTC().Format("2006-01-02"), ln.key, float64(ln.amount)/100)
	}
	fmt.Fprintf(&b, "%s,BANK-FEE-%s,-4.90\n", now.UTC().Format("2006-01-02"), now.UTC().Format("200601"))
	return b.String(), nil
}

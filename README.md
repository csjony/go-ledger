# go-ledger

**A payments ledger in Go and PostgreSQL, with an operator console.** It moves money between customer accounts exactly once, records declines, refunds once, tells other systems about every change through signed webhooks with retries, reconciles against the bank's statement, and exports Prometheus metrics.

> Portfolio project, built with AI-assisted engineering. I designed it, reviewed every file and can walk through any part of it.

**[Open the live console](https://ledger-demo-hk31.onrender.com/)**: two weeks of made-up payments between 12 customers, with a little live traffic while you watch. It runs on a free server that sleeps when idle, so the first visit can take about a minute, and it resets when it restarts.

**[See it working](https://csjony.github.io/go-ledger/)**: screenshots taken by CI from the running server on every push.

![The console's home page: volume, approval rate, webhook delivery, latency and the books check](https://csjony.github.io/go-ledger/shots/home.png)

## What it does

| | |
| --- | --- |
| **Double-entry bookkeeping** | Every posted transfer writes a debit and a credit that sum to zero. Cached balances are updated in the same transaction. A check confirms the books balance, on demand and on every console refresh. |
| **Exactly once** | Each transfer needs an `Idempotency-Key`. A retry gets the original answer back, a decline included; reusing a key for a different request is refused. Safe under concurrency: row locks in a fixed order, so no deadlocks and no lost updates. |
| **Declines are recorded** | Not enough money or a frozen account declines the transfer with HTTP 402. It's stored without entries, so the approval rate and decline reasons can be reported. |
| **Refunds, once** | `POST /transfers/{id}/reverse` moves the money back. A partial unique index means a transfer can be refunded once, even with two operators clicking at the same moment. |
| **Customers and accounts** | Businesses and people own accounts in EUR or USD. Compliance can freeze an account; transfers in and out are then declined. |
| **Webhooks with retries** | Events are written in the same transaction as the change (the outbox pattern). A worker claims due deliveries with `FOR UPDATE SKIP LOCKED`, signs them with HMAC-SHA256 and a timestamp, and retries after 10 s, 30 s, 2, 10 and 30 minutes before giving up. Every attempt is logged and can be replayed. |
| **SSRF protection** | The delivery client refuses loopback, private and link-local addresses after DNS resolution, and doesn't follow redirects. The public demo only allows its own sandbox receiver. |
| **Reconciliation** | Upload the bank's CSV for an account: each line is matched to a transfer by reference and amount, and the report lists matches, amount differences, lines only the bank has (fees) and transfers the bank hasn't seen yet. |
| **Metrics** | `/metrics` in the Prometheus format: requests by route and status, a latency histogram, transfer outcomes and webhook attempts. The console shows p50, p95 and p99 from the same histogram. |

## The console

| Page | What you can do |
| --- | --- |
| Home | Volume, approval rate, webhook delivery rate and API latency; 14 days of volume; a live feed; the books check |
| Transfers | Search and filter, keyset pages, a drawer with entries and events, refund |
| Customers | Profiles, accounts, balances, freeze and unfreeze |
| Accounts | Every account and its entries with the running balance |
| Webhooks | Endpoints with their success rates and secrets, deliveries with next retry, each attempt and the payload, send again |
| Reconciliation | Load a sample bank statement and reconcile it |
| Events | The outbox, filterable, with each payload |
| Developers | 40 concurrent transfers, the books check, the API list and live Prometheus metrics |

## Architecture

```mermaid
flowchart LR
  C[Console / API client] -->|JSON, Idempotency-Key| H[httpapi<br/>stdlib router, metrics middleware]
  H --> L[ledger package]
  L -->|one transaction: transfer, entries, balances, event, deliveries| P[(PostgreSQL)]
  W[Webhook worker] -->|FOR UPDATE SKIP LOCKED| P
  W -->|signed POST, retries| E[Customer endpoints]
  H --> M[/metrics/]
```

```
cmd/server/          main: config, pool, HTTP server, webhook worker, graceful shutdown
internal/ledger/     accounts, customers, transfers, refunds, events, webhooks, reconciliation, stats
internal/httpapi/    JSON handlers, error-to-status mapping, metrics and logs, the sandbox receiver
internal/metrics/    counters and a histogram in the Prometheus text format, with no dependencies
internal/demo/       two weeks of made-up payments, and the live traffic for the public demo
internal/web/        the console, embedded in the binary with go:embed
migrations/          the SQL schema, embedded and applied on start
```

A transfer runs in one database transaction:

1. **Check the idempotency key.** If it was used, return the stored result (same request) or refuse (different request).
2. **Lock both accounts** with `SELECT … FOR UPDATE`, always in id order, so opposite transfers can't deadlock.
3. **Decide:** currencies must match; a frozen account or missing money means declined.
4. **Insert the transfer** with `ON CONFLICT (idempotency_key) DO NOTHING`, so a racing duplicate returns the winner's result.
5. **If posted, write both entries and update both balances** in one batch.
6. **Write the event and a delivery row for each subscribed endpoint**, then commit. Nothing is sent from inside the transaction; the worker picks it up.

### Why these choices

- **Money is integer minor units**, never floats.
- **Database constraints as a backstop:** positive amounts, no negative balance unless allowed, unique keys, one refund per transfer, valid statuses.
- **The outbox, not a message broker:** a webhook can't announce a transfer that rolled back, and can't be lost for one that committed. Delivery is at least once, so receivers de-duplicate on the event id.
- **Keyset pagination** (`WHERE id < $before`) stays fast at any depth.
- **Standard library HTTP** (Go 1.22+ routing patterns, which also label the metrics), `pgx` for PostgreSQL, `log/slog` JSON logs.

## Quick start

```bash
docker compose up --build                  # API and console on http://localhost:8080
LEDGER_DEMO=true docker compose up --build # the same, with the demo's customers and history
```

Or with Go 1.27 and PostgreSQL: `DATABASE_URL=postgres://postgres@localhost:5432/ledger go run ./cmd/server`. Set `WEBHOOKS_ALLOW_PRIVATE=true` to let webhooks reach addresses on your own network while developing.

```bash
curl -X POST localhost:8080/accounts -d '{"name":"bank","currency":"EUR","allow_overdraft":true}'
curl -X POST localhost:8080/accounts -d '{"name":"alice","currency":"EUR"}'
curl -i -X POST localhost:8080/transfers -H 'Idempotency-Key: topup-1' \
  -d '{"from_account_id":1,"to_account_id":2,"amount":2500,"currency":"EUR","description":"Top-up"}'
curl -X POST localhost:8080/transfers/1/reverse          # refund it
curl "localhost:8080/healthz?deep=1"                     # check the books
```

## Endpoints

| Method | Path | What it does |
| --- | --- | --- |
| GET, POST | `/customers` | List (`?q=`) or create customers |
| GET | `/customers/{id}` | A customer with accounts and recent transfers |
| GET, POST | `/accounts` | Accounts with balances and owners |
| GET, PATCH | `/accounts/{id}` | One account; freeze or unfreeze with `{"frozen":true}` |
| GET | `/accounts/{id}/entries?before=&limit=` | Entries, newest first, keyset pages |
| POST | `/transfers` | Move money (`Idempotency-Key` header required) |
| GET | `/transfers?status=&q=&account_id=&customer_id=&before=` | Search and filter |
| GET | `/transfers/{id}` | A transfer with its entries and events |
| POST | `/transfers/{id}/reverse` | Refund once |
| GET | `/events?type=` | The event log |
| GET, POST | `/webhooks/endpoints` | Endpoints with 24-hour delivery counts |
| PATCH, DELETE | `/webhooks/endpoints/{id}` | Pause, resume or delete |
| GET | `/webhooks/deliveries[/{id}]` | Deliveries, and one with every attempt and its payload |
| POST | `/webhooks/deliveries/{id}/retry` | Send again now |
| POST | `/reconciliations?account_id=` | Compare a bank CSV (`date,reference,amount`) with the ledger |
| GET | `/stats`, `/metrics`, `/healthz?deep=1` | Console numbers, Prometheus metrics, books check |

| Status | When |
| --- | --- |
| 201 | Transfer posted |
| 200 + `Idempotent-Replayed: true` | Same key and same request: the stored result |
| 402 | Declined (insufficient funds or a frozen account); the stored transfer is in the body |
| 409 | Same key for a different request, or a second refund |
| 422 | Validation error or currency mismatch |

## Tests

```bash
createdb ledger_test
make test     # go test -race -p 1 ./... against a real PostgreSQL
make lint     # gofmt and go vet
```

18 tests cover posting and balances, declines and their replays, frozen accounts, refunds (once, only posted, not a refund of a refund), validation, idempotent retries and conflicts, 100 concurrent transfers in both directions, 20 identical retries at once, webhook signing, retries, giving up and the internal-address guard, reconciliation, the metrics histogram, the HTTP layer and the demo data. CI runs them with the race detector against a PostgreSQL service, and builds the Docker image; another workflow drives the console with Playwright for the screenshots.

## What I'd add next

- Holds and two-phase transfers (authorise, then capture or release)
- Multi-leg transfers, e.g. a payment and its fee in one transfer
- API keys with scopes, and per-tenant data
- An OpenAPI spec

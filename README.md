<div align="center">

# Ledger

**A payments ledger in Go and PostgreSQL: exactly-once transfers, refunds, signed webhooks, bank reconciliation and an operator console.**

<p><a href="https://csjony.github.io/go-ledger/app/"><img alt="Open the console" src="https://img.shields.io/badge/Console-open%20now-0f766e?style=for-the-badge"></a>
<a href="https://ledger-demo-hk31.onrender.com/"><img alt="Live server" src="https://img.shields.io/badge/Live%20server-may%20take%20a%20minute%20to%20wake-1e293b?style=for-the-badge"></a></p>

<sub>The console link opens at once with data recorded from the real server in CI. The live server takes transfers too; it sleeps when idle, so its first visit can take up to a minute.</sub>

<p><a href="https://github.com/csjony/go-ledger/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/csjony/go-ledger/actions/workflows/ci.yml/badge.svg"></a>
<a href="https://github.com/csjony/go-ledger/actions/workflows/pages.yml"><img alt="Demo site build" src="https://github.com/csjony/go-ledger/actions/workflows/pages.yml/badge.svg"></a><br>
<img alt="Go" src="https://img.shields.io/badge/Go-00ADD8?style=flat-square&logo=go&logoColor=white">
<img alt="PostgreSQL" src="https://img.shields.io/badge/PostgreSQL-4169E1?style=flat-square&logo=postgresql&logoColor=white">
<img alt="pgx" src="https://img.shields.io/badge/pgx-336791?style=flat-square">
<img alt="Prometheus" src="https://img.shields.io/badge/Prometheus-E6522C?style=flat-square&logo=prometheus&logoColor=white">
<img alt="Docker" src="https://img.shields.io/badge/Docker-2496ED?style=flat-square&logo=docker&logoColor=white">
<img alt="license MIT" src="https://img.shields.io/badge/license%20MIT-64748b?style=flat-square"></p>

</div>

> Portfolio project, built with AI-assisted engineering.

![Ledger console walkthrough: home, transfers, idempotency, webhooks, reconciliation](docs/walkthrough.gif)

Two weeks of made-up payments between 12 customers run in the live console, with a little live traffic while you watch.

The live app runs on a free server that sleeps when idle, so the first visit can take about a minute; the data is made up and resets when it restarts. The demo site opens instantly: screenshots CI takes of the running app on every push.

## For reviewers

**What it shows, in 30 seconds**

- Correctness under concurrency: row locks taken in a fixed order, so parallel transfers neither deadlock nor lose updates; a test fires 100 transfers at once and checks the books still balance.
- Idempotency keys on every write, including declines, and a partial unique index that allows one refund per transfer.
- Outbound webhooks signed with HMAC, retried with backoff, with every attempt kept.
- A history that can't be edited: PostgreSQL itself refuses to change or delete a transfer or an entry, and won't commit a transfer whose two sides don't cancel out.
- API keys with read, write and admin scopes, stored only as hashes; a test walks every route with every scope.
- Plain SQL migrations, Prometheus metrics, and tests against a real PostgreSQL database.

**Code worth reading**

| File | Why |
| --- | --- |
| [`internal/ledger/ledger.go`](internal/ledger/ledger.go#L310) | `CreateTransfer`: locking order, balance checks, double entry and idempotent replay |
| [`internal/ledger/ledger_test.go`](internal/ledger/ledger_test.go#L221) | Concurrency tests: parallel transfers and parallel retries of one key |
| [`internal/ledger/webhooks.go`](internal/ledger/webhooks.go) | Webhook signing, retry schedule and delivery history |
| [`internal/ledger/recon.go`](internal/ledger/recon.go) | Matching the bank's statement against posted transfers |
| [`migrations/003_guards.sql`](migrations/003_guards.sql) | The triggers that keep history append-only and every transfer balanced |
| [`internal/httpapi/auth_test.go`](internal/httpapi/auth_test.go) | Every route against every scope |
| [`migrations/001_init.sql`](migrations/001_init.sql) | Schema with the constraints that keep the books honest |

## What it does

| | |
| --- | --- |
| **Double-entry bookkeeping** | Every posted transfer writes a debit and a credit that sum to zero. Cached balances are updated in the same transaction. A check confirms the books balance, on demand and on every console refresh. |
| **Exactly once** | Each transfer needs an `Idempotency-Key`. A retry gets the original answer back, a decline included; reusing a key for a different request is refused. Safe under concurrency: row locks in a fixed order, so no deadlocks and no lost updates. |
| **Declines are recorded** | Not enough money or a frozen account declines the transfer with HTTP 402. It's stored without entries, so the approval rate and decline reasons can be reported. |
| **Refunds, once** | `POST /transfers/{id}/reverse` moves the money back. A partial unique index means a transfer can be refunded once, even with two operators clicking at the same moment. |
| **Customers and accounts** | Businesses and people own accounts in EUR or USD. Compliance can freeze an account; transfers in and out are then declined. |
| **Webhooks with retries** | Events are written in the same transaction as the change (the outbox pattern). Workers claim due deliveries with `FOR UPDATE SKIP LOCKED` and send several at a time, so one endpoint that hangs holds up only itself. They sign them with HMAC-SHA256 and a timestamp, and retry after 10 s, 30 s, 2, 10 and 30 minutes before giving up. Every attempt is logged and can be replayed. |
| **API keys** | Every route but the plain health check needs a key with the right scope: `read`, `write` (move money) or `admin` (freeze accounts, manage webhooks). Keys are made and revoked on the server with `server keys`, never over HTTP, and only a SHA-256 hash is stored. The public demo runs without them. |
| **Append-only books** | Triggers refuse `UPDATE` and `DELETE` on transfers and entries, and a deferred constraint checks at commit that a transfer's entries add up to zero. A correction is a reversal, as in any real ledger. |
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
cmd/server/          main: config, pool, HTTP server, webhook worker, graceful shutdown; the keys command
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
- **The database as a backstop:** positive amounts, no negative balance unless allowed, unique keys, one refund per transfer, valid statuses, balanced entries and no rewriting of history, whoever is connected.
- **A fast hash for API keys** is right here, unlike for passwords: a key is 256 random bits, so there is nothing to guess, and the lookup by hash leaks nothing through timing.
- **The outbox, not a message broker:** a webhook can't announce a transfer that rolled back, and can't be lost for one that committed. Delivery is at least once, so receivers de-duplicate on the event id.
- **Keyset pagination** (`WHERE id < $before`) stays fast at any depth.
- **Standard library HTTP** (Go 1.22+ routing patterns, which also label the metrics), `pgx` for PostgreSQL, `log/slog` JSON logs.

## Quick start

```bash
docker compose up --build                  # API and console on http://localhost:8080
LEDGER_DEMO=true docker compose up --build # the same, with the demo's customers and history
```

Or with Go 1.27 and PostgreSQL: `DATABASE_URL=postgres://postgres@localhost:5432/ledger go run ./cmd/server`. Set `WEBHOOKS_ALLOW_PRIVATE=true` to let webhooks reach addresses on your own network while developing.

The API needs a key (only the demo doesn't). Make one, and use it in the console too:

```bash
docker compose exec api /ledger keys create -name console -scopes read,write,admin
export AUTH="Authorization: Bearer ledger_..."

curl -H "$AUTH" -X POST localhost:8080/accounts -d '{"name":"bank","currency":"EUR","allow_overdraft":true}'
curl -H "$AUTH" -X POST localhost:8080/accounts -d '{"name":"alice","currency":"EUR"}'
curl -i -H "$AUTH" -X POST localhost:8080/transfers -H 'Idempotency-Key: topup-1' \
  -d '{"from_account_id":1,"to_account_id":2,"amount":2500,"currency":"EUR","description":"Top-up"}'
curl -H "$AUTH" -X POST localhost:8080/transfers/1/reverse   # refund it
curl -H "$AUTH" "localhost:8080/healthz?deep=1"              # check the books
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
| 401, 403 | No valid API key, or one without the scope this route needs |
| 402 | Declined (insufficient funds or a frozen account); the stored transfer is in the body |
| 409 | Same key for a different request, or a second refund |
| 422 | Validation error or currency mismatch |

## Tests

```bash
createdb ledger_test
make test     # go test -race -p 1 ./... against a real PostgreSQL
make lint     # gofmt and go vet
```

25 tests cover posting and balances, declines and their replays, frozen accounts, refunds (once, only posted, not a refund of a refund), validation, idempotent retries and conflicts, 100 concurrent transfers in both directions, 20 identical retries at once, webhook signing, retries, giving up, slow endpoints, several workers at once and the internal-address guard, API keys and the scope of every route, the refusal to edit history, reconciliation, the metrics histogram, the HTTP layer, the demo data, and leaving stress-test transfers out of the console's figures. CI runs them with the race detector against a PostgreSQL service, and builds the Docker image; another workflow drives the console with Playwright for the screenshots, and checks every view with axe for accessibility at desktop and phone width.

## What I'd add next

- Holds and two-phase transfers (authorise, then capture or release)
- Multi-leg transfers, e.g. a payment and its fee in one transfer
- Per-tenant data, with idempotency keys scoped to the tenant
- An OpenAPI spec

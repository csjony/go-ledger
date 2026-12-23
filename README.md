# go-ledger

A double-entry money ledger API in **Go** and **PostgreSQL**. It moves money between accounts exactly once, even when clients retry, run requests at the same time, or send transfers in opposite directions.

> Portfolio project, built with AI-assisted engineering. I designed it, reviewed every file and can walk through any part of it.

## Demo

**[Open the live app](https://ledger-demo-hk31.onrender.com/)**: runs on a free server that sleeps when idle, so the first visit can take about a minute. The data is made up and resets when it restarts.

**[See it working](https://csjony.github.io/go-ledger/)**: screenshots taken by CI from the running server.

![40 transfers at once, and the books still balance](https://csjony.github.io/go-ledger/shots/stress.png)

The server also serves a small web app at `/` (plain JavaScript, embedded in the binary with `go:embed`): accounts and balances, a transfer form with a "send the same request again" button to show idempotency, a stress test that fires 40 transfers at once, and a "check the books" button that runs the invariant check.

With `LEDGER_DEMO=true` the server empties the ledger and loads made-up accounts and transfers at every start. For hosting, it also accepts a Neon connection string (`NEON_URL`) plus a database name (`DEMO_DB`) in place of `DATABASE_URL`.

## What it shows

- **Double-entry bookkeeping.** Every transfer writes a debit and a credit that sum to zero. A built-in check confirms the books balance.
- **Idempotent transfers.** Each transfer needs an `Idempotency-Key`. Retrying with the same key returns the original transfer instead of moving money twice. Reusing a key for a different transfer is refused.
- **Safe under concurrency.** Row locks in a fixed order prevent deadlocks and lost updates. Tests fire 100 transfers at once in both directions, and 20 identical retries at once, with Go's race detector on.
- **No overdrafts by default.** Checked in code and enforced again by a database constraint.
- **Money as integers** (minor units, like cents), never floats.
- Standard library only for HTTP (Go 1.22+ routing), `pgx` for PostgreSQL, structured JSON logs (`log/slog`), graceful shutdown, a small non-root Docker image, and CI.

## Quick start

```bash
docker compose up --build
```

Or with Go 1.27 and a local PostgreSQL:

```bash
DATABASE_URL=postgres://postgres@localhost:5432/ledger go run ./cmd/server
```

The server applies the schema on startup and listens on `:8080`.

## Try it

```bash
# A "bank" account may go negative: it's where money enters the system.
curl -X POST localhost:8080/accounts -d '{"name":"bank","currency":"EUR","allow_overdraft":true}'
curl -X POST localhost:8080/accounts -d '{"name":"alice","currency":"EUR"}'

# Move 25.00 EUR (2500 cents). Run it twice: the second call returns the same transfer.
curl -i -X POST localhost:8080/transfers -H 'Idempotency-Key: topup-1' \
  -d '{"from_account_id":1,"to_account_id":2,"amount":2500,"currency":"EUR","description":"Top-up"}'

curl localhost:8080/accounts/2              # balance: 2500
curl localhost:8080/accounts/2/entries      # the credit entry
curl "localhost:8080/healthz?deep=1"        # checks the books balance
```

## Endpoints

| Method | Path | What it does |
| --- | --- | --- |
| GET | `/accounts` | All accounts with balances |
| POST | `/accounts` | Create an account (`name`, `currency`, optional `allow_overdraft`) |
| GET | `/accounts/{id}` | Account with its current balance |
| GET | `/accounts/{id}/entries?before=&limit=` | Entries, newest first, with keyset pagination |
| POST | `/transfers` | Move money. Needs an `Idempotency-Key` header |
| GET | `/transfers?limit=` | Recent transfers, newest first |
| GET | `/transfers/{id}` | One transfer |
| GET | `/healthz` | Liveness. Add `?deep=1` to also check the books balance |

| Status | When |
| --- | --- |
| 201 | Transfer created |
| 200 + `Idempotent-Replayed: true` | Same key and same request: the original transfer is returned |
| 409 | Same key, different request |
| 422 | Validation error, insufficient funds or currency mismatch |
| 404 | Unknown account or transfer |

## How it works

```
cmd/server/          main: config, database pool, HTTP server, graceful shutdown
internal/ledger/     the domain: accounts, transfers, entries, invariants
internal/demo/       made-up books for the public demo
internal/web/        the browser app, embedded in the binary
internal/httpapi/    JSON handlers, error-to-status mapping, request logging
internal/testdb/     gives each test a fresh schema on a real PostgreSQL
migrations/          the SQL schema, embedded into the binary
```

A transfer runs in one database transaction:

1. **Check the idempotency key.** If a transfer with that key exists, return it (same request) or refuse (different request).
2. **Lock both accounts** with `SELECT … FOR UPDATE`, always in id order. Two transfers going opposite ways lock in the same order, so they can't deadlock.
3. **Validate:** both accounts exist, currencies match, and the sender has enough money unless overdraft is allowed.
4. **Insert the transfer** with `ON CONFLICT (idempotency_key) DO NOTHING`. If another request with the same key committed in the meantime, roll back and return that one.
5. **Write the two entries and update both cached balances** in a single batch, then commit.

`CheckInvariants` verifies that all entries sum to zero and that each cached balance equals the sum of its entries.

### Why these choices

- **Cached balance and entries in the same transaction.** Reading a balance is one row read, and it can't drift from the entry history.
- **Database constraints as a backstop.** Positive amounts, non-negative balances unless overdraft is allowed, a unique idempotency key and valid currency codes are all enforced by PostgreSQL even if the code had a bug.
- **Keyset pagination** (`WHERE id < $before`) stays fast at any depth, unlike `OFFSET`.
- **Unknown JSON fields are rejected**, request bodies are capped at 64 KiB, and internal errors are logged but never sent to clients.

## Tests

The tests run against a real PostgreSQL database.

```bash
createdb ledger_test
make test     # go test -race -p 1 ./...
make lint     # gofmt and go vet
```

They cover transfers and balances, insufficient funds, currency mismatch, validation, idempotent retries and conflicts, concurrent transfers in both directions, concurrent identical retries, and the HTTP layer. CI runs lint and tests against a PostgreSQL service container and builds the Docker image.

## What I'd add next

- Multi-leg transfers (more than two entries, e.g. a payment with a fee)
- Holds and two-phase transfers (reserve, then capture or release)
- An audit endpoint and daily balance snapshots
- Authentication and per-tenant accounts
- OpenAPI spec and Prometheus metrics

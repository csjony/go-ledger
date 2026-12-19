-- Accounts hold money in one currency. Amounts are integer minor units (cents).
CREATE TABLE IF NOT EXISTS accounts (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    currency        CHAR(3)     NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    allow_overdraft BOOLEAN     NOT NULL DEFAULT FALSE,
    -- Cached sum of this account's entries, updated in the same transaction as the entries.
    balance         BIGINT      NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT balance_not_negative CHECK (allow_overdraft OR balance >= 0)
);

-- One row per money movement. The idempotency key makes retries safe.
CREATE TABLE IF NOT EXISTS transfers (
    id              BIGSERIAL PRIMARY KEY,
    idempotency_key TEXT        NOT NULL UNIQUE CHECK (length(idempotency_key) BETWEEN 1 AND 100),
    from_account_id BIGINT      NOT NULL REFERENCES accounts(id),
    to_account_id   BIGINT      NOT NULL REFERENCES accounts(id),
    amount          BIGINT      NOT NULL CHECK (amount > 0),
    currency        CHAR(3)     NOT NULL,
    description     TEXT        NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (from_account_id <> to_account_id)
);

-- Double entry: every transfer writes one debit (negative) and one credit (positive),
-- so the entries of a transfer always sum to zero.
CREATE TABLE IF NOT EXISTS entries (
    id          BIGSERIAL PRIMARY KEY,
    transfer_id BIGINT      NOT NULL REFERENCES transfers(id),
    account_id  BIGINT      NOT NULL REFERENCES accounts(id),
    amount      BIGINT      NOT NULL CHECK (amount <> 0),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS entries_account_id_id ON entries (account_id, id DESC);

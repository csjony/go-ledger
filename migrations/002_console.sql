-- Customers own accounts. A platform's own accounts (settlement, fees) have no customer.
CREATE TABLE IF NOT EXISTS customers (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    email      TEXT        NOT NULL DEFAULT '' CHECK (length(email) <= 200),
    kind       TEXT        NOT NULL DEFAULT 'business' CHECK (kind IN ('business', 'person')),
    country    CHAR(2)     NOT NULL DEFAULT 'DE' CHECK (country ~ '^[A-Z]{2}$'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE accounts ADD COLUMN IF NOT EXISTS customer_id BIGINT REFERENCES customers(id);
-- A frozen account can't send or receive; attempts are declined and recorded.
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS frozen BOOLEAN NOT NULL DEFAULT FALSE;

-- Declined attempts are kept (with no entries), so the decline rate is visible and a
-- retry with the same key gets the same answer back.
ALTER TABLE transfers ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'posted';
ALTER TABLE transfers ADD COLUMN IF NOT EXISTS decline_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE transfers ADD COLUMN IF NOT EXISTS reverses_id BIGINT REFERENCES transfers(id);
DO $$ BEGIN
    ALTER TABLE transfers ADD CONSTRAINT transfers_status_check CHECK (status IN ('posted', 'declined'));
EXCEPTION WHEN duplicate_object THEN NULL; END $$;
-- A transfer can be reversed once.
CREATE UNIQUE INDEX IF NOT EXISTS transfers_one_reversal
    ON transfers (reverses_id) WHERE reverses_id IS NOT NULL AND status = 'posted';
CREATE INDEX IF NOT EXISTS transfers_created_at ON transfers (created_at);
CREATE INDEX IF NOT EXISTS transfers_from ON transfers (from_account_id, id DESC);
CREATE INDEX IF NOT EXISTS transfers_to ON transfers (to_account_id, id DESC);

-- The outbox: events are written in the same transaction as the change they describe,
-- so a webhook is never sent for money that didn't move, and never lost for money that did.
CREATE TABLE IF NOT EXISTS events (
    id         BIGSERIAL PRIMARY KEY,
    type       TEXT        NOT NULL,
    subject_id BIGINT      NOT NULL,
    payload    JSONB       NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS events_subject ON events (subject_id, id);

CREATE TABLE IF NOT EXISTS webhook_endpoints (
    id          BIGSERIAL PRIMARY KEY,
    url         TEXT        NOT NULL CHECK (length(url) BETWEEN 8 AND 500),
    description TEXT        NOT NULL DEFAULT '' CHECK (length(description) <= 100),
    secret      TEXT        NOT NULL,
    events      TEXT[]      NOT NULL,
    active      BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS webhook_deliveries (
    id               BIGSERIAL PRIMARY KEY,
    event_id         BIGINT      NOT NULL REFERENCES events(id),
    endpoint_id      BIGINT      NOT NULL REFERENCES webhook_endpoints(id) ON DELETE CASCADE,
    status           TEXT        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'succeeded', 'failed')),
    attempts         INT         NOT NULL DEFAULT 0,
    next_attempt_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_status_code INT,
    last_error       TEXT        NOT NULL DEFAULT '',
    delivered_at     TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (event_id, endpoint_id)
);
CREATE INDEX IF NOT EXISTS webhook_deliveries_due
    ON webhook_deliveries (next_attempt_at) WHERE status = 'pending';

CREATE TABLE IF NOT EXISTS webhook_attempts (
    id           BIGSERIAL PRIMARY KEY,
    delivery_id  BIGINT      NOT NULL REFERENCES webhook_deliveries(id) ON DELETE CASCADE,
    attempted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    status_code  INT,
    error        TEXT        NOT NULL DEFAULT '',
    duration_ms  INT         NOT NULL
);
CREATE INDEX IF NOT EXISTS webhook_attempts_delivery ON webhook_attempts (delivery_id, id);

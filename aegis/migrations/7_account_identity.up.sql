-- Additive identity: never rewrite historical rows from current config.
-- Empty environment/account_key/cohort means unscoped legacy provenance.

ALTER TABLE trades
    ADD COLUMN IF NOT EXISTS environment TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS account_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS cohort TEXT NOT NULL DEFAULT '';

ALTER TABLE positions
    ADD COLUMN IF NOT EXISTS environment TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS account_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS cohort TEXT NOT NULL DEFAULT '';

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS environment TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS account_key TEXT NOT NULL DEFAULT '';

ALTER TABLE fills
    ADD COLUMN IF NOT EXISTS environment TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS account_key TEXT NOT NULL DEFAULT '';

ALTER TABLE pnl_ledger
    ADD COLUMN IF NOT EXISTS environment TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS account_key TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS account_identity (
    id TEXT PRIMARY KEY,
    environment TEXT NOT NULL,
    account_key TEXT NOT NULL,
    rest_base TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_trades_environment_exit
    ON trades(environment, exit_time DESC);
CREATE INDEX IF NOT EXISTS idx_trades_account_key
    ON trades(account_key);

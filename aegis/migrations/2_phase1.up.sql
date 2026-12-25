-- Phase 1: locked $500 / 5x / isolated live profile + control/ledger columns.

ALTER TABLE bot_config
    ADD COLUMN IF NOT EXISTS margin_type TEXT NOT NULL DEFAULT 'ISOLATED',
    ADD COLUMN IF NOT EXISTS trading_mode TEXT NOT NULL DEFAULT 'alt_scan';

ALTER TABLE bot_config
    ALTER COLUMN account_capital_usd SET DEFAULT 500,
    ALTER COLUMN active_capital_usd SET DEFAULT 500,
    ALTER COLUMN max_leverage SET DEFAULT 5,
    ALTER COLUMN risk_per_trade_usd SET DEFAULT 5,
    ALTER COLUMN daily_hard_stop_usd SET DEFAULT 15,
    ALTER COLUMN weekly_hard_stop_usd SET DEFAULT 40;

UPDATE bot_config
SET account_capital_usd = 500,
    active_capital_usd = 500,
    max_leverage = 5,
    risk_per_trade_usd = 5,
    daily_hard_stop_usd = 15,
    weekly_hard_stop_usd = 40,
    margin_type = 'ISOLATED',
    updated_at = NOW()
WHERE id = 'default';

ALTER TABLE positions
    ADD COLUMN IF NOT EXISTS remaining_qty DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS has_stop BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS stop_order_id BIGINT,
    ADD COLUMN IF NOT EXISTS tp_order_id BIGINT,
    ADD COLUMN IF NOT EXISTS playbook TEXT,
    ADD COLUMN IF NOT EXISTS paper BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS risk_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS fees DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS unprotected BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS avg_price DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS executed_qty DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS fees DOUBLE PRECISION NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS bot_control (
    id TEXT PRIMARY KEY DEFAULT 'default',
    kill_switch BOOLEAN NOT NULL DEFAULT false,
    paused BOOLEAN NOT NULL DEFAULT false,
    daily_pnl DOUBLE PRECISION NOT NULL DEFAULT 0,
    weekly_pnl DOUBLE PRECISION NOT NULL DEFAULT 0,
    trades_today INT NOT NULL DEFAULT 0,
    consecutive_losses INT NOT NULL DEFAULT 0,
    last_daily_reset TEXT NOT NULL DEFAULT '',
    last_weekly_reset TEXT NOT NULL DEFAULT '',
    state_mismatch BOOLEAN NOT NULL DEFAULT false,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO bot_control (id) VALUES ('default') ON CONFLICT DO NOTHING;

CREATE UNIQUE INDEX IF NOT EXISTS idx_positions_open_symbol
    ON positions(symbol) WHERE status IN ('open', 'unprotected', 'flattening');

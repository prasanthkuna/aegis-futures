-- Phase 1 remaining edge cases: reconciling live closes + unique open/reconciling rows.

ALTER TABLE positions
    ADD COLUMN IF NOT EXISTS reconciliation_status TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS provisional_exit_price DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS provisional_pnl DOUBLE PRECISION;

ALTER TABLE trades
    ADD COLUMN IF NOT EXISTS reconciliation_status TEXT NOT NULL DEFAULT 'verified';

DROP INDEX IF EXISTS idx_positions_open_symbol;
CREATE UNIQUE INDEX IF NOT EXISTS idx_positions_open_symbol
    ON positions(symbol) WHERE status IN ('open', 'unprotected', 'flattening', 'reconciling');

CREATE INDEX IF NOT EXISTS idx_positions_reconciliation
    ON positions(reconciliation_status);
CREATE INDEX IF NOT EXISTS idx_trades_reconciliation
    ON trades(reconciliation_status);

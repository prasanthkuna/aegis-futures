-- Phase 1 remaining blockers: close accounting on positions + order intent state.

ALTER TABLE positions
    ADD COLUMN IF NOT EXISTS exit_price DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS realized_pnl DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS exit_fees DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS exit_reason TEXT,
    ADD COLUMN IF NOT EXISTS funding DOUBLE PRECISION NOT NULL DEFAULT 0;

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS intent_state TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS mode TEXT NOT NULL DEFAULT 'live';

CREATE INDEX IF NOT EXISTS idx_orders_client_order_id ON orders(client_order_id);
CREATE INDEX IF NOT EXISTS idx_orders_intent_state ON orders(intent_state);
CREATE INDEX IF NOT EXISTS idx_positions_paper_status ON positions(paper, status);

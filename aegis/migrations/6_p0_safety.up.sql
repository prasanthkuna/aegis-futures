-- P0 money-safety: exact order IDs on positions + idempotent verified closes.

ALTER TABLE positions
    ADD COLUMN IF NOT EXISTS entry_order_id BIGINT,
    ADD COLUMN IF NOT EXISTS entry_client_order_id TEXT,
    ADD COLUMN IF NOT EXISTS close_order_id BIGINT,
    ADD COLUMN IF NOT EXISTS close_client_order_id TEXT;

ALTER TABLE trades
    ADD COLUMN IF NOT EXISTS position_id BIGINT,
    ADD COLUMN IF NOT EXISTS entry_order_id BIGINT,
    ADD COLUMN IF NOT EXISTS close_order_id BIGINT;

CREATE UNIQUE INDEX IF NOT EXISTS idx_trades_position_id
    ON trades(position_id) WHERE position_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_orders_symbol_intent
    ON orders(symbol, intent_state);

CREATE INDEX IF NOT EXISTS idx_positions_entry_order_id
    ON positions(entry_order_id);

CREATE INDEX IF NOT EXISTS idx_positions_close_order_id
    ON positions(close_order_id);

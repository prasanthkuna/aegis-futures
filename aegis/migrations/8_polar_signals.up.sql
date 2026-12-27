-- Additive Polar Short signal store. Historical trades and positions stay intact.

CREATE TABLE IF NOT EXISTS polar_posts (
    post_id TEXT PRIMARY KEY,
    author TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    full_text TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    source TEXT NOT NULL DEFAULT 'ingest',
    status TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    signal_ref TEXT NOT NULL DEFAULT '',
    coin TEXT NOT NULL DEFAULT '',
    symbol TEXT NOT NULL DEFAULT '',
    side TEXT NOT NULL DEFAULT '',
    entry_price DOUBLE PRECISION NOT NULL DEFAULT 0,
    take_profit DOUBLE PRECISION NOT NULL DEFAULT 0,
    stop_loss DOUBLE PRECISION NOT NULL DEFAULT 0,
    format TEXT NOT NULL DEFAULT '',
    processed_at TIMESTAMPTZ,
    process_reason TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_polar_posts_signal_ref
    ON polar_posts(signal_ref) WHERE signal_ref <> '';

CREATE INDEX IF NOT EXISTS idx_polar_posts_received
    ON polar_posts(received_at DESC);

CREATE INDEX IF NOT EXISTS idx_polar_posts_status
    ON polar_posts(status, created_at);

CREATE TABLE IF NOT EXISTS polar_pending (
    id TEXT PRIMARY KEY DEFAULT 'current',
    post_id TEXT NOT NULL,
    signal_ref TEXT NOT NULL DEFAULT '',
    symbol TEXT NOT NULL,
    side TEXT NOT NULL,
    entry_price DOUBLE PRECISION NOT NULL,
    take_profit DOUBLE PRECISION NOT NULL,
    stop_loss DOUBLE PRECISION NOT NULL,
    quantity DOUBLE PRECISION NOT NULL,
    filled_qty DOUBLE PRECISION NOT NULL DEFAULT 0,
    filled_px DOUBLE PRECISION NOT NULL DEFAULT 0,
    client_order_id TEXT NOT NULL,
    exchange_order_id BIGINT NOT NULL DEFAULT 0,
    status TEXT NOT NULL,
    posted_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS polar_runtime (
    id TEXT PRIMARY KEY DEFAULT 'default',
    peak_equity DOUBLE PRECISION NOT NULL DEFAULT 500,
    last_equity DOUBLE PRECISION NOT NULL DEFAULT 500,
    last_post_id TEXT NOT NULL DEFAULT '',
    last_received_at TIMESTAMPTZ,
    last_poll_at TIMESTAMPTZ,
    last_poll_ok BOOLEAN NOT NULL DEFAULT false,
    last_error TEXT NOT NULL DEFAULT '',
    feed_source TEXT NOT NULL DEFAULT '',
    x_poll_enabled BOOLEAN NOT NULL DEFAULT false,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO polar_runtime (id) VALUES ('default') ON CONFLICT DO NOTHING;

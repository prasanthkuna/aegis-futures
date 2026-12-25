-- Re-apply the locked $500 / 5x / isolated live profile for databases that
-- already ran the earlier Phase 1 migration without raising legacy 2x rows.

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

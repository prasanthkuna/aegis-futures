package aegis

import (
	"context"

	"encore.app/config"
)

func loadBotConfig(ctx context.Context) error {
	var s config.Snapshot
	err := db.QueryRow(ctx, `
		SELECT active_capital_usd, risk_per_trade_usd, min_trade_score, max_leverage,
			max_open_positions, max_trades_per_day, daily_hard_stop_usd, weekly_hard_stop_usd,
			COALESCE(account_capital_usd, 500), COALESCE(margin_type, 'ISOLATED'), COALESCE(trading_mode, 'alt_scan')
		FROM bot_config WHERE id = 'default'
	`).Scan(
		&s.ActiveCapitalUSD, &s.RiskPerTradeUSD, &s.MinTradeScore, &s.MaxLeverage,
		&s.MaxOpenPositions, &s.MaxTradesPerDay, &s.DailyHardStopUSD, &s.WeeklyHardStopUSD,
		&s.AccountCapitalUSD, &s.MarginType, &s.TradingMode,
	)
	if err != nil {
		config.Live.ApplyDefaults()
		applyStrategyRuntimeOverlay()
		return err
	}
	s.MaxLeverage = config.CapLeverage(s.MaxLeverage)
	if s.MarginType == "" {
		s.MarginType = config.RequiredMarginType
	}
	config.Live.Apply(s)
	applyStrategyRuntimeOverlay()
	return nil
}

// applyStrategyRuntimeOverlay keeps in-memory reads identical across restart
// and later reloads. It does not write bot_config.
func applyStrategyRuntimeOverlay() {
	if config.IsPolarMode() {
		config.ApplyPolarLiveConfig()
		config.EnforcePolarSafety()
		return
	}
	if !config.IsCoreSwingMode() {
		return
	}
	config.ApplyCoreSwingLiveConfig()
	config.EnforceCoreSwingSafety()
}

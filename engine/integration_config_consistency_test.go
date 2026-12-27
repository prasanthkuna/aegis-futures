//go:build integration

package engine

import (
	"context"
	"testing"

	"encore.app/config"
)

func TestCoreSwingConfigReadsStayConsistentWithStoredSettings(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	ctx := context.Background()

	var storedScore float64
	var storedMax int
	if err := db.QueryRowContext(ctx, `SELECT min_trade_score, max_trades_per_day FROM bot_config WHERE id='default'`).Scan(&storedScore, &storedMax); err != nil {
		t.Fatalf("read bot_config: %v", err)
	}

	config.SetCoreSwingMode(true, false)
	defer config.SetCoreSwingMode(false, false)

	apply := func() config.Snapshot {
		var s config.Snapshot
		if err := db.QueryRowContext(ctx, `
			SELECT active_capital_usd, risk_per_trade_usd, min_trade_score, max_leverage,
				max_open_positions, max_trades_per_day, daily_hard_stop_usd, weekly_hard_stop_usd,
				COALESCE(account_capital_usd, 500), COALESCE(margin_type, 'ISOLATED'), COALESCE(trading_mode, 'alt_scan')
			FROM bot_config WHERE id='default'
		`).Scan(&s.ActiveCapitalUSD, &s.RiskPerTradeUSD, &s.MinTradeScore, &s.MaxLeverage,
			&s.MaxOpenPositions, &s.MaxTradesPerDay, &s.DailyHardStopUSD, &s.WeeklyHardStopUSD,
			&s.AccountCapitalUSD, &s.MarginType, &s.TradingMode); err != nil {
			t.Fatalf("reload bot_config: %v", err)
		}
		config.Live.Apply(s)
		config.ApplyCoreSwingLiveConfig()
		config.EnforceCoreSwingSafety()
		return config.Live.Get()
	}

	first := apply()
	config.Live.ApplyDefaults()
	second := apply()
	if first.MinTradeScore != second.MinTradeScore || first.MaxTradesPerDay != second.MaxTradesPerDay {
		t.Fatalf("config drifted across reload first=%+v second=%+v", first, second)
	}
	if first.MinTradeScore != 0 || first.MaxTradesPerDay != 4 {
		t.Fatalf("core swing runtime config minTradeScore=%v maxTrades=%d", first.MinTradeScore, first.MaxTradesPerDay)
	}

	var afterScore float64
	var afterMax int
	if err := db.QueryRowContext(ctx, `SELECT min_trade_score, max_trades_per_day FROM bot_config WHERE id='default'`).Scan(&afterScore, &afterMax); err != nil {
		t.Fatal(err)
	}
	if afterScore != storedScore || afterMax != storedMax {
		t.Fatalf("stored bot_config changed score %v->%v max %d->%d", storedScore, afterScore, storedMax, afterMax)
	}
}

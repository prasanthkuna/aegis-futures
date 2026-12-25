package config

// HardMaxLeverage is the account-level isolated-margin cap for live trading.
const HardMaxLeverage = 5

// RequiredMarginType is the only allowed Binance margin type.
const RequiredMarginType = "ISOLATED"

// LiveLockedProfile is the production $500 / 5x / isolated profile.
func LiveLockedProfile() Snapshot {
	return Snapshot{
		TradingMode:        TradingModeAltScan,
		AccountCapitalUSD:  500,
		ActiveCapitalUSD:   500,
		RiskPerTradeUSD:    5,
		MinTradeScore:      MinTradeScore,
		MaxLeverage:        HardMaxLeverage,
		MaxOpenPositions:   1,
		MaxTradesPerDay:    6,
		MinTradesPerDay:    MinTradesPerDay,
		TargetTradesPerDay: TargetTradesPerDay,
		DailyHardStopUSD:   15,
		WeeklyHardStopUSD:  40,
		MarginType:         RequiredMarginType,
	}
}

// CapLeverage hard-caps requested leverage at HardMaxLeverage.
func CapLeverage(lev int) int {
	if lev < 1 {
		return 1
	}
	if lev > HardMaxLeverage {
		return HardMaxLeverage
	}
	return lev
}

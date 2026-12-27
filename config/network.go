package config

import "time"

// DemoDailyCapRemovedUntil is the inclusive UTC end of the Demo soak window
// during which testnet/demo trading has no daily trade-count cap.
var DemoDailyCapRemovedUntil = time.Date(2027, 1, 2, 23, 59, 59, 0, time.UTC)

// DemoProvenFillStart is the first proven 26 Dec 2026 Demo strategy fill.
// Income before this instant is earlier test activity and stays visible.
var DemoProvenFillStart = time.Date(2026, 12, 26, 4, 14, 0, 0, time.UTC)

var demoNetwork bool

// SetDemoNetwork records whether the process is wired to Binance Demo/testnet.
func SetDemoNetwork(v bool) { demoNetwork = v }

// IsDemoNetwork reports Binance Demo/testnet (never mainnet).
func IsDemoNetwork() bool { return demoNetwork }

// DemoDailyTradeCapRemoved is true on Demo through 2027-01-02 23:59:59 UTC.
func DemoDailyTradeCapRemoved(now time.Time) bool {
	if !demoNetwork {
		return false
	}
	return !now.UTC().After(DemoDailyCapRemovedUntil)
}

// DailyTradeCapDisabled reports whether the daily trade-count cap is inactive.
// MaxTradesPerDay == 0 always means uncapped. Demo soak through 2027-01-02 is
// also uncapped. Mainnet never uses the Demo soak exemption.
func DailyTradeCapDisabled(now time.Time, maxTradesPerDay int) bool {
	if maxTradesPerDay <= 0 {
		return true
	}
	return DemoDailyTradeCapRemoved(now)
}

// EffectiveMaxTradesPerDay is the engine's active daily trade limit.
// 0 means uncapped.
func EffectiveMaxTradesPerDay(now time.Time) int {
	max := Live.Get().MaxTradesPerDay
	if DailyTradeCapDisabled(now, max) {
		return 0
	}
	return max
}

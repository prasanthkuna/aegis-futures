package config

import "time"

// Polar Signal is the only strategy allowed to open new trades.
const (
	TradingModePolarSignal = "polar_signal"
	TradingModePolarShort  = "polar_signal" // dashboard/config alias
	PolarPlaybook          = "POLAR_SIGNAL"
	PolarAuthor           = "PolarBerAI"
	PolarUserID           = "1892161402560790528"
	PolarStartEquityUSD   = 500.0
	PolarLeverage         = 5
	PolarEntryTTL         = 4 * time.Hour
	PolarMaxHold          = 24 * time.Hour
	PolarDrawdownHaltPct  = 0.35
	PolarFeedStaleAfter   = 3 * time.Hour
	PolarPollInterval     = 60 * time.Second
)

// PolarUniverse is the top-20 coin set used by the Polar Signal strategy.
var PolarUniverse = []string{
	"BTCUSDT", "ETHUSDT", "SOLUSDT", "XRPUSDT", "BNBUSDT",
	"DOGEUSDT", "ZECUSDT", "1000PEPEUSDT", "ADAUSDT", "NEARUSDT",
	"ENAUSDT", "LINKUSDT", "TAOUSDT", "LTCUSDT", "BCHUSDT",
	"FILUSDT", "INJUSDT", "XLMUSDT", "ARBUSDT", "ETCUSDT",
}

var polarEnabled bool

// SetPolarMode records that Polar Signal is the active opener.
func SetPolarMode(enabled bool) { polarEnabled = enabled }

// IsPolarMode reports whether Polar Signal is the active opener.
func IsPolarMode() bool { return polarEnabled }

// PolarSymbol maps a posted ticker onto a Binance USDT perpetual.
func PolarSymbol(coin string) (string, bool) {
	c := normalizePolarCoin(coin)
	if c == "" {
		return "", false
	}
	if c == "PEPE" || c == "1000PEPE" {
		c = "1000PEPE"
	}
	sym := c + "USDT"
	for _, allowed := range PolarUniverse {
		if allowed == sym {
			return sym, true
		}
	}
	return "", false
}

func normalizePolarCoin(coin string) string {
	out := make([]byte, 0, len(coin))
	for i := 0; i < len(coin); i++ {
		ch := coin[i]
		if ch >= 'a' && ch <= 'z' {
			ch -= 32
		}
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			out = append(out, ch)
		}
	}
	return string(out)
}

// PolarSnapshot is the locked Demo profile: $500 allocation, 5x isolated, one slot.
func PolarSnapshot() Snapshot {
	return Snapshot{
		TradingMode:        TradingModePolarSignal,
		AccountCapitalUSD:  PolarStartEquityUSD,
		ActiveCapitalUSD:   PolarStartEquityUSD,
		RiskPerTradeUSD:    PolarStartEquityUSD * PolarDrawdownHaltPct,
		MinTradeScore:      0,
		MaxLeverage:        PolarLeverage,
		MaxOpenPositions:   1,
		MaxTradesPerDay:    6,
		MinTradesPerDay:    0,
		TargetTradesPerDay: 0,
		DailyHardStopUSD:   PolarStartEquityUSD * PolarDrawdownHaltPct,
		WeeklyHardStopUSD:  PolarStartEquityUSD * PolarDrawdownHaltPct,
		MarginType:         RequiredMarginType,
	}
}

// ApplyPolarLiveConfig overlays the Polar Signal profile in memory.
func ApplyPolarLiveConfig() {
	Live.Apply(PolarSnapshot())
}

// EnforcePolarSafety re-applies locked Polar safety after a settings save.
func EnforcePolarSafety() {
	if !polarEnabled {
		return
	}
	snap := Live.Get()
	locked := PolarSnapshot()
	snap.TradingMode = locked.TradingMode
	snap.MaxOpenPositions = 1
	snap.MaxLeverage = CapLeverage(PolarLeverage)
	snap.MarginType = RequiredMarginType
	if snap.AccountCapitalUSD <= 0 || snap.AccountCapitalUSD > PolarStartEquityUSD {
		snap.AccountCapitalUSD = PolarStartEquityUSD
	}
	if snap.ActiveCapitalUSD <= 0 || snap.ActiveCapitalUSD > PolarStartEquityUSD {
		snap.ActiveCapitalUSD = PolarStartEquityUSD
	}
	Live.Apply(snap)
}

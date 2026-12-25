package config

import "time"

// Live defaults: locked $500 capital, 5x max leverage, isolated margin.
const (
	AccountCapitalUSD     = 500.0
	ActiveCapitalUSD      = 500.0
	MaxLeverage           = 5
	RiskPerTradeUSD       = 5.0
	MaxOpenPositions      = 1
	MaxTradesPerDay       = 6
	MinTradesPerDay       = 2
	TargetTradesPerDay    = 4
	DailyHardStopUSD      = 15.0
	WeeklyHardStopUSD     = 40.0
	MaxConsecutiveLosses  = 3
	CooldownAfterLossMins = 20

	MinTradeScore     = 0.78
	APlusTradeScore   = 0.88
	VolumeSurgeMult   = 1.8
	SwingLookback     = 20
	BTCBlockLongPct   = -0.40
	BTCBlockShortPct  = 0.40
	CVDWindow         = 3 * time.Minute
	UniverseTopN      = 200
	UniverseRefresh   = 15 * time.Minute
	MaxNewSymbols     = 197 // 3 core + 197 rotators = 200 max
	EntryTimeout      = 5 * time.Second
	MaxEntryAttempts  = 2
	FillPollInterval  = 200 * time.Millisecond
	UnknownOrderGrace    = 2 * time.Second
	UnknownNotFoundGrace = 15 * time.Second
	MaxTradeDuration  = 30 * time.Minute
	CoinGlassPoll     = 3 * time.Minute
	GuardianInterval  = 1 * time.Second
	EngineTick        = 2 * time.Second
	FlattenTimeout    = 20 * time.Second
)

var AlwaysInclude = []string{"BTCUSDT", "ETHUSDT", "SOLUSDT"}

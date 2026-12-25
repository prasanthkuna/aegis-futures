package config

import "sync"

// Snapshot is the trading/risk config used by engine, strategy, and risk.
type Snapshot struct {
	TradingMode        string
	AccountCapitalUSD  float64
	ActiveCapitalUSD   float64
	RiskPerTradeUSD    float64
	MinTradeScore      float64
	MaxLeverage        int
	MaxOpenPositions   int
	MaxTradesPerDay    int
	MinTradesPerDay    int
	TargetTradesPerDay int
	DailyHardStopUSD   float64
	WeeklyHardStopUSD  float64
	MarginType         string
}

// Live holds DB-backed settings; falls back to package defaults until loaded.
var Live liveSettings

type liveSettings struct {
	mu sync.RWMutex
	s  Snapshot
}

func init() {
	Live.ApplyDefaults()
}

func (l *liveSettings) ApplyDefaults() {
	l.Apply(LiveLockedProfile())
}

func (l *liveSettings) Apply(s Snapshot) {
	if s.MaxLeverage == 0 {
		s.MaxLeverage = MaxLeverage
	}
	s.MaxLeverage = CapLeverage(s.MaxLeverage)
	if s.MarginType == "" {
		s.MarginType = RequiredMarginType
	}
	if s.AccountCapitalUSD <= 0 {
		s.AccountCapitalUSD = AccountCapitalUSD
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.s = s
}

func (l *liveSettings) Get() Snapshot {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.s
}

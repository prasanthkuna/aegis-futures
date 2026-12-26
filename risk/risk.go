package risk

import (
	"context"
	"fmt"
	"sync"
	"time"

	"encore.app/config"
)

type Snapshot struct {
	TradesToday       int
	ConsecutiveLosses int
	DailyPnL          float64
	WeeklyPnL         float64
	CooldownUntil     time.Time
	KillSwitch        bool
	Paused            bool
	OpenPositions     int
	TradingEnabled    bool
	MarketDataHealthy bool
	StateMismatch     bool
	StartupReady      bool
	LastDailyReset    string
	LastWeeklyReset   string
}

type Engine struct {
	mu sync.RWMutex
	s  Snapshot
}

func NewEngine() *Engine {
	now := time.Now().UTC()
	y, w := now.ISOWeek()
	return &Engine{s: Snapshot{
		MarketDataHealthy: true,
		TradingEnabled:    false,
		StartupReady:      false,
		LastDailyReset:    now.Format("2006-01-02"),
		LastWeeklyReset:   fmt.Sprintf("%d-W%02d", y, w),
	}}
}

func (e *Engine) Get() Snapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.s
}

func (e *Engine) Load(s Snapshot) {
	e.mu.Lock()
	defer e.mu.Unlock()
	trading := e.s.TradingEnabled
	healthy := e.s.MarketDataHealthy
	e.s = s
	e.s.TradingEnabled = trading
	e.s.MarketDataHealthy = healthy
}

func (e *Engine) SetTradingEnabled(v bool) {
	e.mu.Lock()
	e.s.TradingEnabled = v
	e.mu.Unlock()
}

func (e *Engine) SetMarketHealthy(v bool) {
	e.mu.Lock()
	e.s.MarketDataHealthy = v
	e.mu.Unlock()
}

func (e *Engine) SetOpenPositions(n int) {
	e.mu.Lock()
	e.s.OpenPositions = n
	e.mu.Unlock()
}

func (e *Engine) SetStateMismatch(v bool) {
	e.mu.Lock()
	e.s.StateMismatch = v
	e.mu.Unlock()
}

func (e *Engine) SetStartupReady(v bool) {
	e.mu.Lock()
	e.s.StartupReady = v
	e.mu.Unlock()
}

func (e *Engine) Pause() {
	e.mu.Lock()
	e.s.Paused = true
	e.mu.Unlock()
}

func (e *Engine) Resume() {
	e.mu.Lock()
	if !e.s.KillSwitch {
		e.s.Paused = false
	}
	e.mu.Unlock()
}

func (e *Engine) Kill() {
	e.mu.Lock()
	e.s.KillSwitch = true
	e.s.Paused = true
	e.mu.Unlock()
}

func (e *Engine) ClearKill() {
	e.mu.Lock()
	e.s.KillSwitch = false
	e.mu.Unlock()
}

func (e *Engine) IncTradesToday() {
	e.mu.Lock()
	e.s.TradesToday++
	e.mu.Unlock()
}

func (e *Engine) RecordTradeResult(netPnL float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.s.TradesToday++
	e.s.DailyPnL += netPnL
	e.s.WeeklyPnL += netPnL
	if netPnL < 0 {
		e.s.ConsecutiveLosses++
		e.s.CooldownUntil = time.Now().Add(config.CooldownAfterLossMins * time.Minute)
	} else {
		e.s.ConsecutiveLosses = 0
	}
}

// RecordClosePnL updates realized PnL without incrementing trade count (entry already counted).
func (e *Engine) RecordClosePnL(netPnL float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.s.DailyPnL += netPnL
	e.s.WeeklyPnL += netPnL
	if netPnL < 0 {
		e.s.ConsecutiveLosses++
		e.s.CooldownUntil = time.Now().Add(config.CooldownAfterLossMins * time.Minute)
	} else {
		e.s.ConsecutiveLosses = 0
	}
}

func weeklyKey(now time.Time) string {
	y, w := now.UTC().ISOWeek()
	return fmt.Sprintf("%d-W%02d", y, w)
}

// ResetDailyIfNeeded resets daily/weekly counters when the UTC date or ISO week changes.
func (e *Engine) ResetDailyIfNeeded(now time.Time) {
	now = now.UTC()
	day := now.Format("2006-01-02")
	week := weeklyKey(now)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.s.LastDailyReset == "" {
		e.s.LastDailyReset = day
	}
	if e.s.LastWeeklyReset == "" {
		e.s.LastWeeklyReset = week
	}
	if e.s.LastDailyReset != day {
		e.s.TradesToday = 0
		e.s.DailyPnL = 0
		e.s.LastDailyReset = day
	}
	if e.s.LastWeeklyReset != week {
		e.s.WeeklyPnL = 0
		e.s.LastWeeklyReset = week
	}
}

func (e *Engine) AllowNewEntry(ctx context.Context) (bool, string) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	s := e.s
	if !s.StartupReady {
		return false, "startup_reconcile_pending"
	}
	if s.KillSwitch {
		return false, "kill_switch"
	}
	if s.Paused {
		return false, "paused"
	}
	if !s.TradingEnabled {
		return false, "trading_disabled"
	}
	if !s.MarketDataHealthy {
		return false, "market_data_unhealthy"
	}
	if s.StateMismatch {
		return false, "state_mismatch"
	}
	cfg := config.Live.Get()
	if s.OpenPositions >= cfg.MaxOpenPositions {
		return false, "in_position"
	}
	if !config.DailyTradeCapDisabled(time.Now().UTC(), cfg.MaxTradesPerDay) && s.TradesToday >= cfg.MaxTradesPerDay {
		return false, "max_trades_per_day"
	}
	if s.DailyPnL <= -cfg.DailyHardStopUSD {
		return false, "daily_hard_stop"
	}
	if s.WeeklyPnL <= -cfg.WeeklyHardStopUSD {
		return false, "weekly_hard_stop"
	}
	if s.ConsecutiveLosses >= config.MaxConsecutiveLosses {
		return false, "consecutive_losses"
	}
	if time.Now().Before(s.CooldownUntil) {
		return false, "cooldown"
	}
	return true, "ok"
}

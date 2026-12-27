package engine

import (
	"fmt"
	"time"

	"encore.app/model"
	"encore.app/signal"
)

const maxFeed = 200
const scanFeedMinInterval = 60 * time.Second

func (rt *Runtime) recordScan(out signal.RankOutput) {
	rt.feedMu.Lock()
	defer rt.feedMu.Unlock()

	key := fmt.Sprintf("%d/%d/%d/%d/%v",
		out.Heartbeat.SymbolsScanned, out.Heartbeat.Candidates,
		out.Heartbeat.WillFireCount, out.Heartbeat.MaxStrength,
		out.Heartbeat.MarketDataHealthy)
	now := nowUTC()
	if key == rt.lastScanFeedKey && !rt.lastScanFeedAt.IsZero() && now.Sub(rt.lastScanFeedAt) < scanFeedMinInterval {
		return
	}
	rt.lastScanFeedAt = now
	rt.lastScanFeedKey = key

	rt.feed = append(rt.feed, model.SignalFeedEvent{
		At: now, Kind: "scan", Level: "debug", Source: "engine",
		Message: fmt.Sprintf(
			"scanned %d · %d triggers · %d will-fire · max readiness %d · data healthy=%v",
			out.Heartbeat.SymbolsScanned, out.Heartbeat.Candidates,
			out.Heartbeat.WillFireCount, out.Heartbeat.MaxStrength,
			out.Heartbeat.MarketDataHealthy,
		),
	})

	for _, s := range out.Universe {
		if !s.WillFire {
			continue
		}
		rt.feed = append(rt.feed, model.SignalFeedEvent{
			At: now, Kind: "will_fire", Symbol: s.Symbol,
			Strength: s.Strength, Playbook: s.Playbook,
			Level: "info", Source: "strategy",
			Message: fmt.Sprintf("%s %s readiness %d — auto entry eligible", s.Symbol, s.Side, s.Readiness),
		})
	}
	rt.trimFeedLocked()
}

func (rt *Runtime) recordExecute(sym string, ok bool, msg string) {
	level := "info"
	if !ok {
		level = "warn"
	}
	kind := "execute_ok"
	if !ok {
		kind = "execute_fail"
	}
	rt.recordLifecycle(kind, sym, level, "engine", msg)
}

func (rt *Runtime) recordLifecycle(kind, sym, level, source, msg string) {
	if rt == nil {
		return
	}
	rt.feedMu.Lock()
	defer rt.feedMu.Unlock()
	rt.feed = append(rt.feed, model.SignalFeedEvent{
		At: nowUTC(), Kind: kind, Symbol: sym, Message: msg,
		Level: level, Source: source,
	})
	rt.trimFeedLocked()
}

func (rt *Runtime) trimFeedLocked() {
	if len(rt.feed) > maxFeed {
		rt.feed = rt.feed[len(rt.feed)-maxFeed:]
	}
}

func (rt *Runtime) FeedEvents() []model.SignalFeedEvent {
	rt.feedMu.RLock()
	defer rt.feedMu.RUnlock()
	out := make([]model.SignalFeedEvent, len(rt.feed))
	copy(out, rt.feed)
	return out
}

func (rt *Runtime) LastRank() signal.RankOutput {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.lastRank
}

func nowUTC() time.Time {
	return time.Now().UTC()
}

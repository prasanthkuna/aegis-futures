//go:build integration

package engine

import (
	"context"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/guardian"
	"encore.app/market"
	"encore.app/model"
	"encore.app/risk"
	"encore.app/signal"
)

func TestDemoCoreSwingUniverseUsesVerifiedTop20(t *testing.T) {
	config.SetDemoNetwork(true)
	config.SetCoreSwingMode(true, false)
	t.Cleanup(func() {
		config.SetDemoNetwork(false)
		config.SetCoreSwingMode(false, false)
	})
	syms := config.CoreSwingSymbols()
	if len(syms) != 20 {
		t.Fatalf("demo core swing universe=%d want 20: %v", len(syms), syms)
	}
	c := publicTestnet(t)
	for _, sym := range syms {
		f, err := c.SymbolFilters(sym)
		if err != nil {
			t.Fatalf("%s not listed on demo exchange: %v", sym, err)
		}
		if f.Status != "TRADING" {
			t.Fatalf("%s status=%s", sym, f.Status)
		}
		spec, ok := config.CoreSwingSpecFor(sym)
		if !ok || spec.Playbook == "" || spec.StopATR <= 0 || spec.TargetRR <= 0 {
			t.Fatalf("%s missing deliberate strategy spec: %+v", sym, spec)
		}
	}
	btc, _ := config.CoreSwingSpecFor("BTCUSDT")
	doge, _ := config.CoreSwingSpecFor("DOGEUSDT")
	if btc.Cohort != config.CohortCoreValidated {
		t.Fatal("BTCUSDT must stay core-validated")
	}
	if doge.Cohort != config.CohortDemoSoak {
		t.Fatal("DOGEUSDT must be tagged demo soak")
	}
}

func TestMainnetCoreSwingUniverseStaysThreeCoins(t *testing.T) {
	config.SetDemoNetwork(false)
	config.SetCoreSwingMode(true, false)
	t.Cleanup(func() { config.SetCoreSwingMode(false, false) })
	syms := config.CoreSwingSymbols()
	if len(syms) != 3 {
		t.Fatalf("mainnet universe=%v want BTC/ETH/SOL only", syms)
	}
}

func TestDemoDailyCapRemovedThroughSoakWindowAndMainnetKeepsCap(t *testing.T) {
	config.SetDemoNetwork(true)
	config.SetCoreSwingMode(true, false)
	config.ApplyCoreSwingLiveConfig()
	t.Cleanup(func() {
		config.SetDemoNetwork(false)
		config.SetCoreSwingMode(false, false)
	})
	e := risk.NewEngine()
	e.SetStartupReady(true)
	e.SetTradingEnabled(true)
	e.SetMarketHealthy(true)
	for i := 0; i < 12; i++ {
		e.IncTradesToday()
	}
	ok, reason := e.AllowNewEntry(context.Background())
	if !ok {
		t.Fatalf("demo soak should ignore daily trade cap, blocked: %s", reason)
	}

	config.SetDemoNetwork(false)
	ok, reason = e.AllowNewEntry(context.Background())
	if ok || reason != "max_trades_per_day" {
		t.Fatalf("mainnet must keep daily cap, ok=%v reason=%s", ok, reason)
	}

	e.SetOpenPositions(1)
	ok, reason = e.AllowNewEntry(context.Background())
	if ok || reason != "in_position" {
		t.Fatalf("open position must be reported before daily cap, ok=%v reason=%s", ok, reason)
	}
}

func TestCoreSwingRadarReadinessUsesRealDemoKlines(t *testing.T) {
	config.SetDemoNetwork(true)
	config.SetCoreSwingMode(true, false)
	t.Cleanup(func() {
		config.SetDemoNetwork(false)
		config.SetCoreSwingMode(false, false)
	})
	c := publicTestnet(t)
	hub := market.NewHub()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, sym := range []string{"BTCUSDT", "ETHUSDT", "DOGEUSDT"} {
		bars, err := c.FetchKlines5mHistory(ctx, sym, config.CoreSwing5mKeep)
		if err != nil {
			t.Fatalf("klines %s: %v", sym, err)
		}
		if len(bars) < 55*config.CoreSwing1hBars {
			t.Fatalf("%s seeded only %d 5m bars", sym, len(bars))
		}
		hub.SeedCandles5m(sym, bars)
		bt, err := c.BookTicker(ctx, sym)
		if err != nil {
			t.Fatalf("book %s: %v", sym, err)
		}
		hub.OnBookTicker(binanceex.BookTicker{
			Symbol: sym, BidPrice: binanceex.ParseFloat(bt.BidPrice), AskPrice: binanceex.ParseFloat(bt.AskPrice),
		})
		h1, _, ok := hub.Candles1h(sym)
		if !ok {
			t.Fatalf("%s missing 1h candles after real seed", sym)
		}
		score, checks, wait, next := signal.CoreSwingReadiness(sym, h1)
		if score < 0 || score > 100 {
			t.Fatalf("%s readiness %d out of range", sym, score)
		}
		if len(checks) != 3 {
			t.Fatalf("%s expected 3 live rule checks, got %d", sym, len(checks))
		}
		if next.IsZero() {
			t.Fatalf("%s missing next 1h bar check", sym)
		}
		st, _ := hub.Snapshot(sym)
		spec, _ := config.CoreSwingSpecFor(sym)
		sig := signal.BuildCoreSwingSignal(sym, "", spec.Playbook, st, false, wait)
		if !sig.PlaybookTriggered && sig.Strength == 40 {
			t.Fatalf("%s still using binary 40/100 strength", sym)
		}
		if sig.Readiness < 0 || sig.Readiness > 100 {
			t.Fatalf("%s signal readiness %d out of range", sym, sig.Readiness)
		}
	}
	if !hub.DataHealthy([]string{"BTCUSDT", "ETHUSDT", "DOGEUSDT"}, 45*time.Second) {
		t.Fatal("fresh demo quotes should mark market data healthy")
	}
}

func TestCoreSwingHeartbeatUsesRealStalenessAndFeedThrottle(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	config.SetPaperMode(true)
	config.SetDemoNetwork(true)
	config.SetCoreSwingMode(true, false)
	config.ApplyCoreSwingLiveConfig()
	t.Cleanup(func() {
		config.SetPaperMode(false)
		config.SetDemoNetwork(false)
		config.SetCoreSwingMode(false, false)
	})
	rt := newPaperRuntime(t, db, publicTestnet(t))
	rt.Universe.SetCoreOnly(true)
	if rt.marketDataHealthy() {
		t.Fatal("empty hub must not report market data healthy")
	}
	c := publicTestnet(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, sym := range config.CoreSwingSymbols() {
		bt, err := c.BookTicker(ctx, sym)
		if err != nil {
			t.Fatalf("book %s: %v", sym, err)
		}
		rt.Hub.OnBookTicker(binanceex.BookTicker{
			Symbol: sym, BidPrice: binanceex.ParseFloat(bt.BidPrice), AskPrice: binanceex.ParseFloat(bt.AskPrice),
		})
	}
	rt.scanCoreSwing(ctx)
	out := rt.LastRank()
	if out.Heartbeat.LastScanAt.IsZero() {
		t.Fatal("core swing scan did not publish a heartbeat")
	}
	if !out.Heartbeat.MarketDataHealthy {
		t.Fatal("heartbeat still hardcoded unhealthy after fresh demo quotes")
	}
	first := len(rt.FeedEvents())
	rt.scanCoreSwing(ctx)
	second := len(rt.FeedEvents())
	if second > first+2 {
		t.Fatalf("scan feed was not throttled: first=%d second=%d", first, second)
	}
	for _, ev := range rt.FeedEvents() {
		if ev.Kind == "scan" && (ev.Level == "" || ev.Source == "") {
			t.Fatalf("scan event missing level/source: %+v", ev)
		}
	}
}

func TestCoreSwingPeakRUpdatesAgainstRealDemoMark(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	config.SetPaperMode(true)
	config.SetCoreSwingMode(true, false)
	config.ApplyCoreSwingLiveConfig()
	t.Cleanup(func() {
		config.SetPaperMode(false)
		config.SetCoreSwingMode(false, false)
	})
	c := publicTestnet(t)
	rt := newPaperRuntime(t, db, c)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`); err != nil {
		t.Fatal(err)
	}
	px := seedBTC(t, rt.Hub, c)
	pos := &guardian.InternalPosition{
		Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.01, RemainingQty: 0.01,
		EntryPrice: px * 0.99, StopPrice: px * 0.97, TakeProfitPrice: px * 1.08,
		RiskUSD: 4, TargetRR: 4, MaxHoldHours: 36, PeakR: 0, Paper: true,
		HasStop: true, EntryTime: time.Now().UnixMilli(), Playbook: "S4_SQUEEZE_LIBERAL",
		Status: "open", ExitPhase: "PROTECTED",
	}
	rt.setOpenPos(pos)
	rt.manageCoreSwingPosition(ctx, pos)
	got := rt.OpenPosition()
	if got == nil {
		t.Fatal("paper position disappeared while still inside stop/target")
	}
	if got.PeakR <= 0 {
		t.Fatalf("peakR was not updated from live demo mark, peakR=%v mark=%v entry=%v", got.PeakR, px, pos.EntryPrice)
	}
}

func TestRefreshUniverseSkipsReplaceStreamsWhenUnchanged(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	config.SetCoreSwingMode(true, false)
	config.SetDemoNetwork(true)
	t.Cleanup(func() {
		config.SetCoreSwingMode(false, false)
		config.SetDemoNetwork(false)
	})
	rt := newPaperRuntime(t, db, publicTestnet(t))
	rt.Universe.SetCoreOnly(true)
	calls := 0
	rt.OnUniverseChanged = func(symbols []string) { calls++ }
	rt.refreshUniverse(context.Background())
	rt.refreshUniverse(context.Background())
	if calls != 1 {
		t.Fatalf("ReplaceStreams callback ran %d times for an unchanged symbol set", calls)
	}
}

func TestPaperCoreSwingScanReportsInPositionBeforeDailyCap(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	config.SetPaperMode(true)
	config.SetDemoNetwork(false)
	config.SetCoreSwingMode(true, false)
	config.ApplyCoreSwingLiveConfig()
	t.Cleanup(func() {
		config.SetPaperMode(false)
		config.SetCoreSwingMode(false, false)
	})
	c := publicTestnet(t)
	rt := newPaperRuntime(t, db, c)
	rt.Risk.SetStartupReady(true)
	for i := 0; i < 10; i++ {
		rt.Risk.IncTradesToday()
	}
	rt.Risk.SetOpenPositions(1)
	if _, err := db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`); err != nil {
		t.Fatal(err)
	}
	px := seedBTC(t, rt.Hub, c)
	rt.setOpenPos(&guardian.InternalPosition{
		Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.01, RemainingQty: 0.01,
		EntryPrice: px, StopPrice: px * 0.98, TakeProfitPrice: px * 1.08,
		HasStop: true, Paper: true, Status: "open", EntryTime: time.Now().UnixMilli(),
		Playbook: "S4_SQUEEZE_LIBERAL", RiskUSD: 4, TargetRR: 4, MaxHoldHours: 36,
	})
	rt.scanCoreSwing(context.Background())
	out := rt.LastRank()
	if len(out.Universe) == 0 {
		t.Fatal("core swing scan published an empty universe")
	}
	for _, sig := range out.Universe {
		if sig.BlockReason == "max_trades_day" || sig.BlockReason == "max_trades_per_day" {
			t.Fatalf("%s reported daily cap while a trade is already open: %+v", sig.Symbol, sig)
		}
		if sig.BlockReason != "in_position" && sig.BlockReason != "already_in_position" {
			t.Fatalf("%s block=%s want in_position", sig.Symbol, sig.BlockReason)
		}
	}
}

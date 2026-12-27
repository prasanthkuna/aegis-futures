package engine

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"encore.app/alerts"
	"encore.app/binanceex"
	"encore.app/coinglass"
	"encore.app/config"
	"encore.app/execution"
	"encore.app/exit"
	"encore.app/guardian"
	"encore.app/ledger"
	"encore.app/market"
	"encore.app/model"
	"encore.app/risk"
	"encore.app/signal"
	"encore.app/universe"
)

type Runtime struct {
	Hub       *market.Hub
	Universe  *universe.Manager
	Risk      *risk.Engine
	Execution *execution.Service
	Guardian  *guardian.Service
	Ledger    *ledger.Store
	Telegram  *alerts.Telegram
	CoinGlass *coinglass.Client
	Binance   *binanceex.Client

	mu              sync.RWMutex
	state           model.BotState
	runID           int64
	openPos         *guardian.InternalPosition
	entryInFlight   int
	entryEpoch      uint64
	lastWSHealthy   time.Time
	cgScores        map[string]float64
	exitMgr         *exit.Manager
	lastRank        signal.RankOutput
	feed            []model.SignalFeedEvent
	feedMu          sync.RWMutex
	last1hClose     map[string]time.Time
	paper           *PaperLedger
	lastSubscribed  []string
	lastScanFeedAt  time.Time
	lastScanFeedKey string
	autoPaused      bool
	manageBusy      bool
	scanBusy        bool
	transientFails  int
	AccountKey      string
	Environment     string

	// OnUniverseChanged is called after universe refresh (e.g. resubscribe WS).
	OnUniverseChanged func(symbols []string)
}

func NewRuntime(
	hub *market.Hub,
	uni *universe.Manager,
	r *risk.Engine,
	ex *execution.Service,
	g *guardian.Service,
	led *ledger.Store,
	tg *alerts.Telegram,
	cg *coinglass.Client,
	bc *binanceex.Client,
) *Runtime {
	return &Runtime{
		Hub: hub, Universe: uni, Risk: r, Execution: ex, Guardian: g,
		Ledger: led, Telegram: tg, CoinGlass: cg, Binance: bc,
		exitMgr: &exit.Manager{Execution: ex},
		state:   model.StateIdle, cgScores: make(map[string]float64),
		lastWSHealthy: time.Now(), last1hClose: make(map[string]time.Time),
		paper: NewPaperLedger(),
	}
}

func (rt *Runtime) PaperLedger() *PaperLedger {
	return rt.paper
}

func (rt *Runtime) State() model.BotState {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.state
}

func (rt *Runtime) OpenPosition() *guardian.InternalPosition {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.openPos
}

func (rt *Runtime) beginEntryLifecycle() func() {
	rt.mu.Lock()
	rt.entryInFlight++
	rt.entryEpoch++
	rt.mu.Unlock()
	return func() {
		rt.mu.Lock()
		if rt.entryInFlight > 0 {
			rt.entryInFlight--
		}
		rt.entryEpoch++
		rt.mu.Unlock()
	}
}

func (rt *Runtime) entryLifecycleSnapshot() (bool, uint64) {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.entryInFlight > 0, rt.entryEpoch
}

func (rt *Runtime) CoinGlassScore(symbol string) float64 {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.cgScores[symbol]
}

func (rt *Runtime) SetState(ctx context.Context, next model.BotState, reason string) {
	rt.mu.Lock()
	prev := rt.state
	rt.state = next
	runID := rt.runID
	rt.mu.Unlock()
	if rt.Ledger != nil && prev != next {
		_ = rt.Ledger.LogState(ctx, runID, string(prev), string(next), reason)
	}
	if prev != next {
		rt.recordLifecycle("state", "", "info", "engine", fmt.Sprintf("%s → %s (%s)", prev, next, reason))
	}
}

func (rt *Runtime) Start(ctx context.Context) {
	if err := rt.ReconcileStartup(ctx); err != nil {
		log.Printf("startup reconcile: %v", err)
		rt.Risk.SetStartupReady(false)
		rt.Risk.Pause()
		rt.SetState(ctx, model.StatePaused, "startup_reconcile_failed")
		go rt.loop(ctx)
		go rt.guardianLoop(ctx)
		go rt.coinGlassLoop(ctx)
		go rt.universeLoop(ctx)
		go rt.unprotectedLoop(ctx)
		go rt.reconcilingLoop(ctx)
		go rt.scanWatchdog(ctx)
		return
	}
	snap := rt.Risk.Get()
	switch {
	case snap.KillSwitch:
		rt.SetState(ctx, model.StateKillSwitch, "persisted_kill")
	case snap.Paused:
		rt.SetState(ctx, model.StatePaused, "persisted_pause")
	default:
		if rt.OpenPosition() != nil {
			rt.SetState(ctx, model.StateInPosition, "engine_start_open_position")
		} else {
			rt.SetState(ctx, model.StateScanning, "engine_start")
		}
	}
	go rt.loop(ctx)
	go rt.guardianLoop(ctx)
	go rt.coinGlassLoop(ctx)
	go rt.universeLoop(ctx)
	go rt.unprotectedLoop(ctx)
	go rt.reconcilingLoop(ctx)
	go rt.scanWatchdog(ctx)
}

func (rt *Runtime) loop(ctx context.Context) {
	tick := time.NewTicker(config.EngineTick)
	flowCut := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	defer flowCut.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-flowCut.C:
			rt.Hub.ResetFlowOlderThan(time.Now().Add(-config.CVDWindow))
		case <-tick.C:
			rt.scanSafe(ctx)
		}
	}
}

func (rt *Runtime) universeLoop(ctx context.Context) {
	t := time.NewTicker(config.UniverseRefresh)
	defer t.Stop()
	rt.refreshUniverse(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rt.refreshUniverse(ctx)
		}
	}
}

func (rt *Runtime) refreshUniverse(ctx context.Context) {
	if rt.Universe == nil || rt.Binance == nil {
		return
	}
	if config.IsPolarMode() {
		rt.Universe.SetCoreOnly(false)
		healthy := rt.marketDataHealthy()
		if healthy {
			rt.lastWSHealthy = time.Now()
		}
		rt.resubscribeIfChanged(config.PolarUniverse)
		return
	}
	if config.IsCoreSwingMode() {
		rt.Universe.SetCoreOnly(true)
		healthy := rt.marketDataHealthy()
		if healthy {
			rt.lastWSHealthy = time.Now()
		}
		rt.resubscribeIfChanged(rt.Universe.ActiveSymbols())
		return
	}
	_, err := rt.Universe.Refresh(ctx)
	if err != nil {
		log.Printf("universe refresh: %v", err)
		rt.Risk.SetMarketHealthy(false)
		return
	}
	healthy := rt.marketDataHealthy()
	if healthy {
		rt.lastWSHealthy = time.Now()
	}
	rt.resubscribeIfChanged(rt.Universe.ActiveSymbols())
}

func sameSymbolSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		if seen[s] == 0 {
			return false
		}
		seen[s]--
	}
	return true
}

func (rt *Runtime) resubscribeIfChanged(symbols []string) {
	rt.mu.Lock()
	unchanged := sameSymbolSet(rt.lastSubscribed, symbols)
	if !unchanged {
		rt.lastSubscribed = append([]string(nil), symbols...)
	}
	rt.mu.Unlock()
	if unchanged {
		return
	}
	if rt.OnUniverseChanged != nil {
		rt.OnUniverseChanged(symbols)
	}
}

func (rt *Runtime) coinGlassLoop(ctx context.Context) {
	if config.IsCoreSwingMode() {
		return
	}
	t := time.NewTicker(config.CoinGlassPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, sym := range rt.Universe.ActiveSymbols() {
				coin := trimUSDT(sym)
				sc, err := rt.CoinGlass.ScoreSymbol(ctx, coin)
				if err != nil {
					continue
				}
				rt.mu.Lock()
				rt.cgScores[sym] = sc.Score
				rt.mu.Unlock()
			}
		}
	}
}

func (rt *Runtime) guardianLoop(ctx context.Context) {
	t := time.NewTicker(config.GuardianInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if config.IsPaperMode() {
				continue
			}
			if rt.Binance != nil {
				if until := rt.Binance.RateLimitedUntil(); time.Now().Before(until) {
					continue
				}
			}
			rt.mu.RLock()
			inFlight := rt.entryInFlight > 0
			epochBefore := rt.entryEpoch
			pos := rt.openPos
			var posCopy *guardian.InternalPosition
			if pos != nil {
				cp := *pos
				posCopy = &cp
			}
			rt.mu.RUnlock()
			if inFlight {
				continue
			}
			if posCopy == nil && rt.Ledger != nil {
				dbCtx, dbCancel := context.WithTimeout(ctx, 3*time.Second)
				dbPos, err := rt.Ledger.LoadOpenPositionForMode(dbCtx, false)
				dbCancel()
				if err == nil && dbPos != nil {
					side := model.SideLong
					if dbPos.Side == string(model.SideShort) {
						side = model.SideShort
					}
					restored := &guardian.InternalPosition{
						ID: dbPos.ID, Symbol: dbPos.Symbol, Side: side, Quantity: dbPos.Quantity, RemainingQty: dbPos.RemainingQty,
						EntryPrice: dbPos.EntryPrice, StopPrice: dbPos.StopPrice, TakeProfitPrice: dbPos.TakeProfitPrice,
						HasStop: dbPos.HasStop, StopOrderID: dbPos.StopOrderID, TPOrderID: dbPos.TPOrderID,
						EntryTime: dbPos.OpenedAt.UnixMilli(), Playbook: dbPos.Playbook, Paper: dbPos.Paper,
						RiskUSD: dbPos.RiskUSD, Fees: dbPos.Fees, Status: dbPos.Status, Unprotected: dbPos.Unprotected,
						ExitPhase: "PROTECTED", EntryOrderID: dbPos.EntryOrderID, EntryClientOrderID: dbPos.EntryClientOrderID,
						CloseOrderID: dbPos.CloseOrderID, CloseClientOrderID: dbPos.CloseClientOrderID,
					}
					rt.setOpenPos(restored)
					pos = restored
					cp := *restored
					posCopy = &cp
				}
			}
			if posCopy != nil && (posCopy.Paper || posCopy.Status == "reconciling" || posCopy.Status == "stop_placing") {
				continue
			}
			if posCopy != nil {
				rt.Risk.SetOpenPositions(1)
			} else {
				rt.Risk.SetOpenPositions(0)
			}
			vctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			res := rt.Guardian.Verify(vctx, posCopy)
			cancel()
			if !res.OK {
				if nowInFlight, epochAfter := rt.entryLifecycleSnapshot(); nowInFlight || epochAfter != epochBefore {
					continue
				}
				if res.Details == "missing_exchange_stop" && posCopy != nil && posCopy.HasStop && posCopy.EntryTime > 0 && time.Since(time.UnixMilli(posCopy.EntryTime)) < 5*time.Second {
					continue
				}
				if posCopy == nil && res.Action == "emergency_close" && rt.Ledger != nil {
					if dbPos, err := rt.Ledger.LoadOpenPositionForMode(ctx, false); err == nil && dbPos != nil && (res.Symbol == "" || dbPos.Symbol == res.Symbol) {
						continue
					}
				}
				sym := res.Symbol
				if pos != nil {
					sym = pos.Symbol
				}
				if res.Transient || strings.Contains(res.Details, "unexpected_exchange_position") || res.Action == "pause" && (strings.Contains(res.Details, "position_risk_err") || strings.Contains(res.Details, "open_orders_err")) {
					rt.transientFails++
					if rt.Ledger != nil {
						_ = rt.Ledger.InsertRiskEvent(ctx, "warning", "guardian", sym, res.Details, "pause")
					}
					rt.recordLifecycle("guardian", sym, "warn", "guardian", res.Details+" / pause")
					if rt.transientFails >= 3 && !rt.Risk.Get().KillSwitch {
						rt.Risk.Pause()
						rt.autoPaused = true
						rt.persistControl(ctx)
						rt.SetState(ctx, model.StatePaused, "guardian_read_backoff")
					}
					continue
				}
				_ = rt.Ledger.InsertRiskEvent(ctx, "critical", "guardian", sym, res.Details, res.Action)
				_ = rt.Telegram.Send(ctx, "GUARDIAN_"+res.Action, res.Details)
				rt.recordLifecycle("guardian", sym, "error", "guardian", res.Details+" / "+res.Action)
				rt.Risk.SetStateMismatch(true)
				if res.Action == "reconcile_close" && pos != nil {
					rt.clearIfFlat(ctx, pos, pos.EntryPrice, 0, "exchange_flat")
					rt.Risk.SetStateMismatch(false)
					rt.persistControl(ctx)
					continue
				}
				_ = rt.Guardian.HandleFailure(ctx, pos, res)
				if pos != nil {
					if !rt.clearIfFlat(ctx, pos, pos.EntryPrice, 0, "guardian_"+res.Action) {
						rt.setOpenPos(pos) // never drop openPos while exchange position exists
					}
				}
				rt.Risk.Kill()
				rt.persistControl(ctx)
				rt.SetState(ctx, model.StateKillSwitch, res.Details)
			} else if res.OK {
				rt.transientFails = 0
				if rt.autoPaused && !rt.Risk.Get().KillSwitch {
					rt.Risk.Resume()
					rt.autoPaused = false
					rt.persistControl(ctx)
					if rt.OpenPosition() != nil {
						rt.SetState(ctx, model.StateInPosition, "guardian_read_recovered")
					} else {
						rt.SetState(ctx, model.StateScanning, "guardian_read_recovered")
					}
				}
				if rt.Ledger != nil && !rt.Risk.Get().KillSwitch {
					_ = rt.Ledger.ResolveRiskEvents(ctx, "guardian", "")
				}
			} else if rt.Risk.Get().StateMismatch && (pos == nil || res.OK) {
				// leave mismatch until operator start after flat confirm
			}
		}
	}
}

func (rt *Runtime) scanSafe(ctx context.Context) {
	rt.mu.Lock()
	if rt.scanBusy {
		rt.mu.Unlock()
		return
	}
	rt.scanBusy = true
	rt.mu.Unlock()
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("scan panic: %v", rec)
			rt.recordLifecycle("scan", "", "error", "engine", fmt.Sprintf("scan panic: %v", rec))
		}
		rt.mu.Lock()
		rt.scanBusy = false
		rt.mu.Unlock()
	}()
	rt.scan(ctx)
}

func (rt *Runtime) scanWatchdog(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			last := rt.LastRank().Heartbeat.LastScanAt
			if last.IsZero() || time.Since(last) < 12*time.Second {
				continue
			}
			rt.recordLifecycle("scan", "", "warn", "engine", "scan heartbeat stalled; restarting scan")
			if config.IsPolarMode() {
				rt.publishPolarRank(time.Now().UTC())
			} else if config.IsCoreSwingMode() {
				now := time.Now().UTC()
				rt.publishCoreSwingRank(ctx, now, false, string(rt.State()), nil)
			}
			go rt.scanSafe(ctx)
		}
	}
}

func (rt *Runtime) scan(ctx context.Context) {
	if config.IsPolarMode() {
		rt.scanPolar(ctx)
		return
	}
	if config.IsCoreSwingMode() {
		rt.scanCoreSwing(ctx)
		return
	}
	now := time.Now().UTC()
	rt.Risk.ResetDailyIfNeeded(now)
	out := rt.rankSignals(now)
	rt.mu.Lock()
	rt.lastRank = out
	rt.mu.Unlock()
	rt.recordScan(out)

	rt.mu.RLock()
	pos := rt.openPos
	rt.mu.RUnlock()
	if pos != nil {
		if pos.Status == "reconciling" {
			return
		}
		rt.managePosition(ctx, pos)
		return
	}
	if rt.State() == model.StateKillSwitch || rt.State() == model.StatePaused {
		return
	}
	ok, _ := rt.Risk.AllowNewEntry(ctx)
	if !ok {
		return
	}
	for _, sig := range out.Signals {
		if !sig.WillFire {
			continue
		}
		rt.tryEnterSignal(ctx, sig)
		return
	}
}

func (rt *Runtime) rankSignals(now time.Time) signal.RankOutput {
	return rt.RankSignalsAt(now)
}

func (rt *Runtime) RankSignalsAt(now time.Time) signal.RankOutput {
	btc := rt.Hub.BTC5mChangePct()
	snap := rt.Risk.Get()
	live := config.Live.Get()
	armed := snap.TradingEnabled && !snap.Paused && !snap.KillSwitch
	capDay := config.DailyTradeCapDisabled(now, live.MaxTradesPerDay) || snap.TradesToday < live.MaxTradesPerDay
	canTrade := armed && snap.OpenPositions < live.MaxOpenPositions && capDay
	minTrades := live.MinTradesPerDay
	if minTrades <= 0 {
		minTrades = config.MinTradesPerDay
	}
	rt.mu.RLock()
	inPos := rt.openPos != nil
	rt.mu.RUnlock()
	riskOK, _ := rt.Risk.AllowNewEntry(context.Background())

	var inputs []signal.SymbolInput
	for _, sym := range rt.Universe.ActiveSymbols() {
		st, ok := rt.Hub.Snapshot(sym)
		if !ok {
			continue
		}
		rt.mu.RLock()
		cg := rt.cgScores[sym]
		rt.mu.RUnlock()
		inputs = append(inputs, signal.SymbolInput{
			Symbol: sym, State: st, CoinGlassScore: cg,
			BTCChange5mPct: btc, IsCore: isCoreSymbol(sym),
		})
	}
	return signal.Rank(signal.RankInput{
		Now: now, Symbols: inputs, TradesToday: snap.TradesToday,
		MinTradesPerDay: minTrades, Armed: armed, CanTrade: canTrade,
		InPosition: inPos, TradingEnabled: snap.TradingEnabled,
		Paused: snap.Paused, KillSwitch: snap.KillSwitch, RiskOK: riskOK,
		BotState: string(rt.State()), MarketHealthy: snap.MarketDataHealthy,
	})
}

func (rt *Runtime) ExecuteSignal(ctx context.Context, symbol string) error {
	if config.IsPolarMode() {
		return fmt.Errorf("polar short opens trades only from accepted @PolarBerAI posts")
	}
	if config.IsCoreSwingMode() {
		return rt.executeCoreSwing(ctx, symbol)
	}
	out := rt.RankSignalsAt(time.Now().UTC())
	var target *model.ProSignal
	for i := range out.Universe {
		if out.Universe[i].Symbol == symbol {
			target = &out.Universe[i]
			break
		}
	}
	if target == nil {
		rt.recordExecute(symbol, false, "symbol not in universe")
		return fmt.Errorf("symbol not in universe")
	}
	if !target.CanExecute && !config.IsPaperMode() {
		rt.recordExecute(symbol, false, target.BlockReason)
		return fmt.Errorf("blocked: %s", target.BlockReason)
	}
	rt.mu.RLock()
	hasPos := rt.openPos != nil
	rt.mu.RUnlock()
	if hasPos {
		rt.recordExecute(symbol, false, "already in position")
		return fmt.Errorf("already in position")
	}
	if err := rt.tryEnterSignal(ctx, *target); err != nil {
		rt.recordExecute(symbol, false, err.Error())
		return err
	}
	rt.recordExecute(symbol, true, fmt.Sprintf("manual entry %s %s", target.Playbook, target.Side))
	return nil
}

func isCoreSymbol(sym string) bool {
	for _, c := range config.AlwaysInclude {
		if c == sym {
			return true
		}
	}
	return false
}

func (rt *Runtime) managePosition(ctx context.Context, pos *guardian.InternalPosition) {
	st, ok := rt.Hub.Snapshot(pos.Symbol)
	if !ok {
		return
	}
	atr := pos.ATRAtEntry
	if atr <= 0 {
		atr = market.ATR(st.Candles5m, 14)
	}
	riskUSD := pos.RiskUSD
	if riskUSD <= 0 {
		riskUSD = config.Live.Get().RiskPerTradeUSD
	}
	act, ok := rt.exitMgr.Evaluate(exit.TickInput{
		Pos: pos, Mark: st.LastPrice, ATR: atr, RiskUSD: riskUSD,
		CVDFlip: exit.CVDFlipAgainst(st, pos.Side), StaleHrs: exit.HoldHours(pos),
	})
	if !ok {
		return
	}
	if pos.Paper {
		if act.ClosePct >= 1 || act.ClosePct == 0 && act.Reason != "" {
			if rt.paper != nil {
				t, err := rt.closePaperPosition(ctx, pos, st.LastPrice, act.Reason)
				if err != nil {
					log.Printf("paper close fee rate: %v", err)
					return
				}
				rt.persistPaperClose(ctx, pos, t)
			} else {
				rt.persistPaperClose(ctx, pos, PaperTrade{
					ExitPrice: st.LastPrice, ExitReason: act.Reason, ExitTime: time.Now().UTC(),
				})
			}
			rt.setOpenPos(nil)
			rt.persistControl(ctx)
			rt.SetState(ctx, model.StateScanning, act.Reason)
			_ = rt.Telegram.Send(ctx, "PAPER_EXIT_"+act.Reason, pos.Symbol)
			return
		}
	}
	if err := rt.exitMgr.Apply(ctx, pos, act); err != nil {
		log.Printf("exit apply: %v", err)
		return
	}
	rt.persistPosition(ctx, pos)
	if act.ClosePct >= 1 || pos.RemainingQty <= 0 {
		if !rt.clearIfFlat(ctx, pos, st.LastPrice, 0, act.Reason) {
			rt.setOpenPos(pos)
			return
		}
		_ = rt.Telegram.Send(ctx, "EXIT_"+act.Reason, pos.Symbol)
	}
}

func (rt *Runtime) tryEnterSignal(ctx context.Context, sig model.ProSignal) error {
	symbol := sig.Symbol
	side := sig.Side
	rt.SetState(ctx, model.StateSetupFound, sig.Playbook)
	rt.SetState(ctx, model.StateRiskChecking, "ok")
	rt.SetState(ctx, model.StateOrderPlacing, symbol)

	st, _ := rt.Hub.Snapshot(symbol)
	entry := st.LastPrice
	if entry <= 0 {
		rt.SetState(ctx, model.StateScanning, "no_price")
		return fmt.Errorf("no_price")
	}
	sess := signal.SessionAdjustments(time.Now().UTC(), signal.CurrentSession(time.Now().UTC()))
	riskUSD := signal.RiskUSDForStrength(sig.Strength, sess)
	atr := sig.Extra.ATR
	stopDist := atr * 1.5
	if stopDist <= 0 {
		stopDist = entry * 0.005
	}
	var stop float64
	if side == model.SideLong {
		stop = entry - stopDist
	} else {
		stop = entry + stopDist
	}
	qty, err := rt.sizedQty(ctx, symbol, entry, stop, riskUSD)
	if err != nil {
		_ = rt.Ledger.InsertMissedTrade(ctx, symbol, string(side), float64(sig.Strength)/100, "invalid_qty")
		rt.SetState(ctx, model.StateScanning, "invalid_qty")
		return err
	}
	tp := execution.TakeProfitPrice(entry, side, 2.5, riskUSD, qty)

	if config.IsPaperMode() {
		rt.SetState(ctx, model.StateEntryPending, symbol)
		rt.SetState(ctx, model.StateEntryFilled, symbol)
		pos := &guardian.InternalPosition{
			Symbol: symbol, Side: side, Quantity: qty, RemainingQty: qty,
			EntryPrice: entry, StopPrice: stop, TakeProfitPrice: tp,
			HasStop: true, EntryTime: time.Now().UnixMilli(),
			Playbook: sig.Playbook, StrengthAtEntry: sig.Strength, Session: sig.Session,
			ExitPhase: "PROTECTED", ATRAtEntry: atr, RiskUSD: riskUSD, Paper: true, Status: "open",
		}
		rt.setOpenPos(pos)
		rt.persistPosition(ctx, pos)
		rt.Risk.IncTradesToday()
		rt.persistControl(ctx)
		_ = rt.Telegram.Send(ctx, "PAPER_ENTRY", symbol+" "+sig.Playbook)
		rt.SetState(ctx, model.StateInPosition, symbol)
		return nil
	}

	if ok, reason := rt.Risk.AllowNewEntry(ctx); !ok {
		rt.SetState(ctx, model.StateScanning, reason)
		return fmt.Errorf("blocked: %s", reason)
	}

	doneEntry := rt.beginEntryLifecycle()
	defer doneEntry()
	rt.SetState(ctx, model.StateEntryPending, symbol)
	result, err := rt.Execution.PlacePostOnlyEntry(ctx, execution.EntryRequest{
		Symbol: symbol, Side: side, Quantity: qty, LimitPrice: entry,
	})
	if err != nil {
		_ = rt.Ledger.InsertMissedTrade(ctx, symbol, string(side), float64(sig.Strength)/100, err.Error())
		_ = rt.Telegram.Send(ctx, "ENTRY_MISSED", symbol+": "+err.Error())
		if execution.IsUnknown(err) || strings.Contains(err.Error(), "journal") {
			rt.Risk.Pause()
			rt.persistControl(ctx)
			rt.SetState(ctx, model.StatePaused, "entry_unknown_or_journal")
			return err
		}
		rt.SetState(ctx, model.StateScanning, "entry_failed")
		return err
	}
	_ = rt.Ledger.InsertOrder(ctx, symbol, string(side), "LIMIT", result.ClientOrderID, result.OrderID, result.FilledPx, result.FilledQty, result.Status, false)
	_ = rt.Ledger.InsertFill(ctx, symbol, result.FilledPx, result.FilledQty, result.Fees)

	rt.SetState(ctx, model.StateEntryFilled, symbol)
	rt.SetState(ctx, model.StateStopPlacing, symbol)
	pos := &guardian.InternalPosition{
		Symbol: symbol, Side: side,
		Quantity: result.FilledQty, RemainingQty: result.FilledQty,
		EntryPrice: result.FilledPx, StopPrice: stop, TakeProfitPrice: tp,
		EntryTime: time.Now().UnixMilli(),
		Playbook:  sig.Playbook, StrengthAtEntry: sig.Strength, Session: sig.Session,
		ExitPhase: "PROTECTED", ATRAtEntry: atr, RiskUSD: riskUSD, Fees: result.Fees, Status: "stop_placing",
		EntryOrderID: result.OrderID, EntryClientOrderID: result.ClientOrderID,
	}
	rt.setOpenPos(pos)
	rt.persistPosition(ctx, pos)
	if err := rt.placeProtective(ctx, pos, entry, stop, tp); err != nil {
		return err
	}
	rt.Risk.IncTradesToday()
	rt.persistControl(ctx)
	_ = rt.Telegram.Send(ctx, "ENTRY_FILLED", symbol+" "+sig.Playbook)
	rt.SetState(ctx, model.StateInPosition, symbol)
	return nil
}

func (rt *Runtime) unprotectedLoop(ctx context.Context) {
	t := time.NewTicker(config.GuardianInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pos := rt.OpenPosition()
			if pos == nil || pos.Paper || !pos.Unprotected {
				continue
			}
			if err := rt.flattenUntilFlat(ctx, pos); err == nil {
				rt.clearIfFlat(ctx, pos, pos.EntryPrice, 0, "unprotected_flatten")
			}
		}
	}
}

func (rt *Runtime) reconcilingLoop(ctx context.Context) {
	t := time.NewTicker(config.GuardianInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pos := rt.OpenPosition()
			if pos == nil || pos.Paper || pos.Status != "reconciling" {
				if rt.Ledger != nil {
					if rows, err := rt.Ledger.LoadReconcilingPositions(ctx); err == nil {
						for _, p := range rows {
							if p.Paper {
								continue
							}
							side := model.SideLong
							if p.Side == string(model.SideShort) {
								side = model.SideShort
							}
							cand := &guardian.InternalPosition{
								ID: p.ID, Symbol: p.Symbol, Side: side, Quantity: p.Quantity, RemainingQty: p.RemainingQty,
								EntryPrice: p.EntryPrice, EntryTime: p.OpenedAt.UnixMilli(), Playbook: p.Playbook,
								Paper: p.Paper, RiskUSD: p.RiskUSD, Fees: p.Fees, Status: "reconciling",
								EntryOrderID: p.EntryOrderID, CloseOrderID: p.CloseOrderID,
								EntryClientOrderID: p.EntryClientOrderID, CloseClientOrderID: p.CloseClientOrderID,
							}
							if rt.RetryReconcile(ctx, cand) {
								if cur := rt.OpenPosition(); cur != nil && cur.ID == cand.ID {
									rt.setOpenPos(nil)
									rt.SetState(ctx, model.StatePaused, "close_verified")
								}
							}
						}
					}
				}
				continue
			}
			if rt.RetryReconcile(ctx, pos) {
				rt.setOpenPos(nil)
				rt.SetState(ctx, model.StatePaused, "close_verified")
			}
		}
	}
}

func trimUSDT(s string) string {
	if len(s) > 4 && s[len(s)-4:] == "USDT" {
		return s[:len(s)-4]
	}
	return s
}

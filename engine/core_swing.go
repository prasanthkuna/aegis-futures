package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"encore.app/config"
	"encore.app/execution"
	"encore.app/exit"
	"encore.app/guardian"
	"encore.app/market"
	"encore.app/model"
	"encore.app/signal"
)

func (rt *Runtime) scanCoreSwing(ctx context.Context) {
	now := time.Now().UTC()
	rt.Risk.ResetDailyIfNeeded(now)
	live := config.Live.Get()
	snap := rt.Risk.Get()
	armed := snap.TradingEnabled && !snap.Paused && !snap.KillSwitch
	capOpen := snap.OpenPositions < live.MaxOpenPositions
	capDay := config.DailyTradeCapDisabled(now, live.MaxTradesPerDay) || snap.TradesToday < live.MaxTradesPerDay
	canTrade := armed && capOpen && capDay
	block := ""
	rt.mu.RLock()
	openNow := rt.openPos != nil
	rt.mu.RUnlock()
	if openNow || snap.OpenPositions >= live.MaxOpenPositions {
		block = "in_position"
		canTrade = false
	} else if !armed {
		block = "not_armed"
	} else if !capDay {
		block = "max_trades_day"
	}
	riskOK, riskReason := rt.Risk.AllowNewEntry(ctx)
	if !riskOK {
		canTrade = false
		if block == "" {
			block = riskReason
		}
	}

	rt.mu.RLock()
	pos := rt.openPos
	rt.mu.RUnlock()
	if pos != nil {
		rt.publishCoreSwingRank(ctx, now, canTrade, block, nil)
		if pos.Status != "reconciling" {
			rt.manageCoreSwingPositionTimeout(ctx, pos)
		}
		return
	}
	if rt.State() == model.StateKillSwitch || rt.State() == model.StatePaused {
		rt.publishCoreSwingRank(ctx, now, false, string(rt.State()), nil)
		return
	}

	var fired *model.ProSignal
	for _, sym := range config.CoreSwingSymbols() {
		h1, close1h, ok := rt.Hub.Candles1h(sym)
		if !ok {
			continue
		}
		rt.mu.Lock()
		last := rt.last1hClose[sym]
		if !close1h.After(last) {
			rt.mu.Unlock()
			continue
		}
		rt.last1hClose[sym] = close1h
		rt.mu.Unlock()

		side, triggered, pb := signal.EvalCoreSwing(sym, h1)
		if !triggered || side == "" {
			continue
		}
		st, _ := rt.Hub.Snapshot(sym)
		sig := signal.BuildCoreSwingSignal(sym, side, pb, st, canTrade, block)
		if fired == nil {
			s := sig
			fired = &s
		}
		if canTrade {
			if st.SpreadBps > config.CoreSwingMaxSpreadBps {
				sig.WillFire = false
				sig.CanExecute = false
				sig.BlockReason = "wide_spread"
				fired = &sig
				continue
			}
			_ = rt.tryEnterCoreSwing(ctx, sig)
			rt.publishCoreSwingRank(ctx, now, canTrade, block, fired)
			return
		}
	}
	rt.publishCoreSwingRank(ctx, now, canTrade, block, fired)
}

func (rt *Runtime) publishCoreSwingRank(ctx context.Context, now time.Time, canTrade bool, block string, fired *model.ProSignal) {
	var universe, signals []model.ProSignal
	triggeredN := 0
	for _, sym := range config.CoreSwingSymbols() {
		st, ok := rt.Hub.Snapshot(sym)
		if !ok {
			continue
		}
		spec, ok := config.CoreSwingSpecFor(sym)
		if !ok {
			continue
		}
		var sig model.ProSignal
		if h1, _, ok := rt.Hub.Candles1h(sym); ok {
			side, triggered, pb := signal.EvalCoreSwing(sym, h1)
			if triggered {
				triggeredN++
				sig = signal.BuildCoreSwingSignal(sym, side, pb, st, canTrade, block)
			} else {
				sig = signal.BuildCoreSwingSignal(sym, "", spec.Playbook, st, false, block)
				if sig.BlockReason == "" || sig.BlockReason == "await_setup" {
					if sig.WaitReason != "" {
						sig.BlockReason = sig.WaitReason
					} else {
						sig.BlockReason = "await_setup"
					}
				}
				sig.PlaybookTriggered = false
				sig.Tier = "WAIT"
				sig.WillFire = false
				sig.CanExecute = false
			}
		} else {
			wait := "no_1h"
			if block != "" {
				wait = block
			}
			sig = signal.BuildCoreSwingSignal(sym, "", spec.Playbook, st, false, wait)
			sig.PlaybookTriggered = false
			sig.Tier = "WAIT"
		}
		if fired != nil && fired.Symbol == sym {
			sig = *fired
		}
		universe = append(universe, sig)
		if sig.WillFire && sig.Side != "" {
			signals = append(signals, sig)
		}
	}
	live := config.Live.Get()
	out := signal.RankOutput{
		Universe: universe,
		Signals:  signals,
		Floor:    0,
		Session: model.SessionCockpit{
			Session: "CORE_1H", Floor: 0,
			TradesToday:     rt.Risk.Get().TradesToday,
			MaxTradesPerDay: config.EffectiveMaxTradesPerDay(now),
			MinTradesPerDay: 0,
			TargetTrades:    live.TargetTradesPerDay,
			ActivePlaybooks: []string{"S4_SQUEEZE_LIBERAL", "S11_EMA_TREND_STRICT"},
			Armed:           canTrade, TradingEnabled: rt.Risk.Get().TradingEnabled,
			RegimeLabel: "CORE_SWING",
			SignalCount: len(signals),
		},
		Regime: model.RadarRegime{
			Label: "CORE_SWING",
			Summary: fmt.Sprintf("%d/%d playbook triggers · paper=%v",
				triggeredN, len(config.CoreSwingSymbols()), config.IsPaperMode()),
			TradeCount: len(signals),
		},
		Heartbeat: model.EngineHeartbeat{
			LastScanAt: now, SymbolsScanned: len(universe),
			Candidates: triggeredN, WillFireCount: len(signals),
			MaxStrength: maxReadiness(universe), MarketDataHealthy: rt.marketDataHealthy(),
			BotState: string(rt.State()), UniverseSize: len(universe),
			ScanStalled: false,
		},
		Narrative: fmt.Sprintf("Core swing 1h (%s) | trades %d/%s | risk $%.2f | auto-entry on 1h close",
			paperLiveLabel(), rt.Risk.Get().TradesToday, tradesCapLabel(now, live.MaxTradesPerDay), live.RiskPerTradeUSD),
	}
	rt.mu.Lock()
	rt.lastRank = out
	rt.mu.Unlock()
	rt.recordScan(out)
	_ = ctx
	_ = now
}

func paperLiveLabel() string {
	if config.IsPaperMode() {
		return "paper"
	}
	if config.IsDemoNetwork() {
		return "demo"
	}
	return "live"
}

func tradesCapLabel(now time.Time, configured int) string {
	if config.DailyTradeCapDisabled(now, configured) {
		return "uncapped"
	}
	return fmt.Sprintf("%d", configured)
}

func maxReadiness(universe []model.ProSignal) int {
	max := 0
	for _, s := range universe {
		if s.Readiness > max {
			max = s.Readiness
		}
		if s.Strength > max {
			max = s.Strength
		}
	}
	return max
}

func (rt *Runtime) marketDataHealthy() bool {
	if rt == nil || rt.Hub == nil {
		return false
	}
	symbols := config.CoreSwingSymbols()
	if config.IsPolarMode() {
		symbols = config.PolarUniverse
	} else if !config.IsCoreSwingMode() && rt.Universe != nil {
		symbols = rt.Universe.ActiveSymbols()
	}
	ok := rt.Hub.DataHealthy(symbols, 45*time.Second)
	if rt.Risk != nil {
		rt.Risk.SetMarketHealthy(ok)
	}
	return ok
}

func (rt *Runtime) executeCoreSwing(ctx context.Context, symbol string) error {
	out := rt.LastRank()
	var target *model.ProSignal
	for i := range out.Universe {
		if out.Universe[i].Symbol == symbol {
			target = &out.Universe[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf("symbol not in core swing universe")
	}
	if target.Side == "" {
		return fmt.Errorf("no core swing side for %s", symbol)
	}
	rt.mu.RLock()
	hasPos := rt.openPos != nil
	rt.mu.RUnlock()
	if hasPos {
		return fmt.Errorf("already in position")
	}
	return rt.tryEnterCoreSwing(ctx, *target)
}

func (rt *Runtime) tryEnterCoreSwing(ctx context.Context, sig model.ProSignal) error {
	spec, ok := config.CoreSwingSpecFor(sig.Symbol)
	if !ok {
		return fmt.Errorf("no core swing spec for %s", sig.Symbol)
	}
	side := sig.Side
	rt.SetState(ctx, model.StateSetupFound, sig.Playbook)
	rt.SetState(ctx, model.StateRiskChecking, "ok")
	rt.SetState(ctx, model.StateOrderPlacing, sig.Symbol)

	st, _ := rt.Hub.Snapshot(sig.Symbol)
	entry := st.LastPrice
	if entry <= 0 {
		rt.SetState(ctx, model.StateScanning, "no_price")
		return fmt.Errorf("no_price")
	}
	h1, _, ok := rt.Hub.Candles1h(sig.Symbol)
	if !ok {
		rt.SetState(ctx, model.StateScanning, "no_1h")
		return fmt.Errorf("no_1h")
	}
	atr := market.ATR(h1, 14)
	cfg := config.Live.Get()
	riskUSD := cfg.RiskPerTradeUSD
	stopDist := exit.ApplyCoreSwingStopDist(entry, atr, spec.StopATR)
	var stop float64
	if side == model.SideLong {
		stop = entry - stopDist
	} else {
		stop = entry + stopDist
	}
	qty, err := rt.sizedQty(ctx, sig.Symbol, entry, stop, riskUSD)
	if err != nil {
		rt.SetState(ctx, model.StateScanning, "invalid_qty")
		return err
	}
	tp := execution.TakeProfitPrice(entry, side, spec.TargetRR, riskUSD, qty)

	if config.IsPaperMode() {
		rt.SetState(ctx, model.StateEntryPending, sig.Symbol)
		rt.SetState(ctx, model.StateEntryFilled, sig.Symbol)
		pos := &guardian.InternalPosition{
			Symbol: sig.Symbol, Side: side,
			Quantity: qty, RemainingQty: qty,
			EntryPrice: entry, StopPrice: stop, TakeProfitPrice: tp,
			HasStop: true, EntryTime: time.Now().UnixMilli(),
			Playbook: sig.Playbook, StrengthAtEntry: 100, Session: "CORE_1H",
			ExitPhase: "PROTECTED", ATRAtEntry: atr, RiskUSD: riskUSD,
			TargetRR: spec.TargetRR, MaxHoldHours: float64(config.CoreSwingMaxHoldHrs),
			Paper: true,
		}
		rt.setOpenPos(pos)
		rt.persistPosition(ctx, pos)
		rt.Risk.IncTradesToday()
		rt.persistControl(ctx)
		_ = rt.Telegram.Send(ctx, "PAPER_ENTRY", fmt.Sprintf("%s %s rr%.1f stopATR%.1f $%.2f risk",
			sig.Symbol, sig.Playbook, spec.TargetRR, spec.StopATR, riskUSD))
		rt.recordLifecycle("entry", sig.Symbol, "info", "engine", fmt.Sprintf("paper entry %s %s", sig.Playbook, side))
		rt.SetState(ctx, model.StateInPosition, sig.Symbol)
		return nil
	}

	if ok, reason := rt.Risk.AllowNewEntry(ctx); !ok {
		rt.SetState(ctx, model.StateScanning, reason)
		return fmt.Errorf("blocked: %s", reason)
	}

	doneEntry := rt.beginEntryLifecycle()
	defer doneEntry()
	rt.SetState(ctx, model.StateEntryPending, sig.Symbol)
	result, err := rt.Execution.PlacePostOnlyEntry(ctx, execution.EntryRequest{
		Symbol: sig.Symbol, Side: side, Quantity: qty, LimitPrice: entry,
	})
	if err != nil {
		_ = rt.Telegram.Send(ctx, "ENTRY_MISSED", sig.Symbol+": "+err.Error())
		if execution.IsUnknown(err) || strings.Contains(err.Error(), "journal") {
			rt.Risk.Pause()
			rt.persistControl(ctx)
			rt.SetState(ctx, model.StatePaused, "entry_unknown_or_journal")
			return err
		}
		rt.SetState(ctx, model.StateScanning, "entry_failed")
		return err
	}

	rt.SetState(ctx, model.StateEntryFilled, sig.Symbol)
	rt.SetState(ctx, model.StateStopPlacing, sig.Symbol)
	pos := &guardian.InternalPosition{
		Symbol: sig.Symbol, Side: side,
		Quantity: result.FilledQty, RemainingQty: result.FilledQty,
		EntryPrice: result.FilledPx, StopPrice: stop, TakeProfitPrice: tp,
		EntryTime: time.Now().UnixMilli(),
		Playbook:  sig.Playbook, StrengthAtEntry: 100, Session: "CORE_1H",
		ExitPhase: "PROTECTED", ATRAtEntry: atr, RiskUSD: riskUSD, Fees: result.Fees, Status: "stop_placing",
		TargetRR: spec.TargetRR, MaxHoldHours: float64(config.CoreSwingMaxHoldHrs),
		EntryOrderID: result.OrderID, EntryClientOrderID: result.ClientOrderID,
	}
	rt.setOpenPos(pos)
	rt.persistPosition(ctx, pos)
	if err := rt.placeProtective(ctx, pos, entry, stop, tp); err != nil {
		return err
	}
	rt.Risk.IncTradesToday()
	rt.persistControl(ctx)
	_ = rt.Telegram.Send(ctx, "CORE_ENTRY", fmt.Sprintf("%s %s rr%.1f stopATR%.1f $%.2f risk",
		sig.Symbol, sig.Playbook, spec.TargetRR, spec.StopATR, riskUSD))
	rt.recordLifecycle("entry", sig.Symbol, "info", "engine",
		fmt.Sprintf("entry %s %s stop=%d tp=%d", sig.Playbook, side, pos.StopOrderID, pos.TPOrderID))
	rt.recordLifecycle("protect", sig.Symbol, "info", "execution",
		fmt.Sprintf("stop order %d target order %d", pos.StopOrderID, pos.TPOrderID))
	rt.SetState(ctx, model.StateInPosition, sig.Symbol)
	return nil
}

func (rt *Runtime) manageCoreSwingPositionTimeout(ctx context.Context, pos *guardian.InternalPosition) {
	rt.mu.Lock()
	if rt.manageBusy {
		rt.mu.Unlock()
		return
	}
	rt.manageBusy = true
	rt.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			rt.mu.Lock()
			rt.manageBusy = false
			rt.mu.Unlock()
		}()
		rt.manageCoreSwingPosition(ctx, pos)
	}()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		rt.recordLifecycle("manage", pos.Symbol, "warn", "engine", "position manage timed out; scan continues")
	case <-ctx.Done():
	}
}

func (rt *Runtime) manageCoreSwingPosition(ctx context.Context, pos *guardian.InternalPosition) {
	st, ok := rt.Hub.Snapshot(pos.Symbol)
	if !ok {
		return
	}
	atr := pos.ATRAtEntry
	if atr <= 0 {
		if h1, _, ok := rt.Hub.Candles1h(pos.Symbol); ok {
			atr = market.ATR(h1, 14)
		}
	}
	riskUSD := pos.RiskUSD
	if riskUSD <= 0 {
		riskUSD = config.Live.Get().RiskPerTradeUSD
	}
	act, ok := exit.EvaluateCoreSwing(exit.TickInput{
		Pos: pos, Mark: st.LastPrice, ATR: atr, RiskUSD: riskUSD,
		StaleHrs: exit.HoldHours(pos),
	})
	rt.setOpenPos(pos)
	rt.persistPosition(ctx, pos)
	if !ok {
		return
	}
	if pos.Paper {
		rt.closePaperCoreSwing(ctx, pos, st.LastPrice, act)
		return
	}
	if err := rt.exitMgr.Apply(ctx, pos, act); err != nil {
		return
	}
	rt.persistPosition(ctx, pos)
	if act.ClosePct >= 1 || pos.RemainingQty <= 0 {
		if !rt.clearIfFlat(ctx, pos, st.LastPrice, 0, act.Reason) {
			rt.setOpenPos(pos)
			return
		}
		rt.recordLifecycle("exit", pos.Symbol, "info", "engine", act.Reason)
		_ = rt.Telegram.Send(ctx, "CORE_EXIT_"+act.Reason, pos.Symbol)
	}
}

func (rt *Runtime) closePaperCoreSwing(ctx context.Context, pos *guardian.InternalPosition, mark float64, act exit.Action) {
	if rt.paper == nil {
		return
	}
	t, err := rt.closePaperPosition(ctx, pos, mark, act.Reason)
	if err != nil {
		return
	}
	rt.persistPaperClose(ctx, pos, t)
	rt.setOpenPos(nil)
	rt.persistControl(ctx)
	rt.SetState(ctx, model.StateScanning, act.Reason)
	rt.recordLifecycle("exit", pos.Symbol, "info", "engine", act.Reason)
	_ = rt.Telegram.Send(ctx, "PAPER_EXIT_"+act.Reason,
		fmt.Sprintf("%s net $%.2f (%.2fR) fees $%.2f", pos.Symbol, t.NetPnL, t.RMultiple, t.Fees))
}

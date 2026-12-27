package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/execution"
	"encore.app/exit"
	"encore.app/guardian"
	"encore.app/ledger"
	"encore.app/model"
	"encore.app/polar"
	"encore.app/signal"
)

func (rt *Runtime) scanPolar(ctx context.Context) {
	now := time.Now().UTC()
	rt.Risk.ResetDailyIfNeeded(now)
	rt.refreshPolarEquity(ctx)
	rt.publishPolarRank(now)

	if pending := rt.loadPolarPending(ctx); pending != nil {
		rt.managePolarPending(ctx, pending, now)
		return
	}

	rt.mu.RLock()
	pos := rt.openPos
	rt.mu.RUnlock()
	if pos != nil {
		if pos.Status == "reconciling" {
			return
		}
		if pos.Playbook == config.PolarPlaybook {
			rt.managePolarPosition(ctx, pos, now)
			return
		}
		rt.manageLegacyPosition(ctx, pos)
		return
	}

	if rt.State() == model.StateKillSwitch || rt.State() == model.StatePaused {
		return
	}
	if !config.IsDemoNetwork() && !config.IsPaperMode() {
		return
	}
	if ok, reason := rt.polarFeedHealthy(ctx, now); !ok {
		rt.recordLifecycle("feed", "", "warn", "polar", reason)
		return
	}
	if halted, _ := rt.polarDrawdownHalted(ctx); halted {
		return
	}
	ok, _ := rt.Risk.AllowNewEntry(ctx)
	if !ok {
		return
	}
	rt.tryEnterNextPolar(ctx, now)
}

func (rt *Runtime) manageLegacyPosition(ctx context.Context, pos *guardian.InternalPosition) {
	if pos.MaxHoldHours <= 0 {
		pos.MaxHoldHours = float64(config.CoreSwingMaxHoldHrs)
	}
	rt.manageCoreSwingPositionTimeout(ctx, pos)
}

func (rt *Runtime) managePolarPosition(ctx context.Context, pos *guardian.InternalPosition, now time.Time) {
	st, ok := rt.Hub.Snapshot(pos.Symbol)
	if !ok {
		return
	}
	holdHrs := exit.HoldHours(pos)
	if holdHrs >= config.PolarMaxHold.Hours() {
		act := exit.Action{ClosePct: 1, Reason: "polar_time_stop", Phase: "EXIT"}
		if pos.Paper {
			rt.closePaperCoreSwing(ctx, pos, st.LastPrice, act)
			return
		}
		if err := rt.exitMgr.Apply(ctx, pos, act); err != nil {
			return
		}
		rt.persistPosition(ctx, pos)
		if !rt.clearIfFlat(ctx, pos, st.LastPrice, 0, act.Reason) {
			rt.setOpenPos(pos)
			return
		}
		rt.recordLifecycle("exit", pos.Symbol, "info", "polar", act.Reason)
		_ = rt.Telegram.Send(ctx, "POLAR_EXIT_"+act.Reason, pos.Symbol)
		rt.refreshPolarEquity(ctx)
		return
	}
	hitStop := (pos.Side == model.SideShort && pos.StopPrice > 0 && st.LastPrice >= pos.StopPrice) ||
		(pos.Side == model.SideLong && pos.StopPrice > 0 && st.LastPrice <= pos.StopPrice)
	hitTP := (pos.Side == model.SideShort && pos.TakeProfitPrice > 0 && st.LastPrice <= pos.TakeProfitPrice) ||
		(pos.Side == model.SideLong && pos.TakeProfitPrice > 0 && st.LastPrice >= pos.TakeProfitPrice)
	if hitStop || hitTP {
		reason := "polar_stop"
		if hitTP {
			reason = "polar_tp"
		}
		act := exit.Action{ClosePct: 1, Reason: reason, Phase: "EXIT"}
		if pos.Paper {
			rt.closePaperCoreSwing(ctx, pos, st.LastPrice, act)
			return
		}
		if err := rt.exitMgr.Apply(ctx, pos, act); err != nil {
			return
		}
		rt.persistPosition(ctx, pos)
		if !rt.clearIfFlat(ctx, pos, st.LastPrice, 0, reason) {
			rt.setOpenPos(pos)
		}
		rt.refreshPolarEquity(ctx)
	}
	_ = now
}

func (rt *Runtime) tryEnterNextPolar(ctx context.Context, now time.Time) {
	if rt.Ledger == nil {
		return
	}
	sig, err := rt.Ledger.NextAcceptedPolar(ctx)
	if err != nil || sig == nil {
		return
	}
	if now.Sub(sig.CreatedAt.UTC()) > config.PolarEntryTTL {
		_ = rt.Ledger.MarkPolarProcessed(ctx, sig.PostID, "stale_signal")
		return
	}
	if err := rt.placePolarEntry(ctx, *sig, now); err != nil {
		rt.recordLifecycle("entry", sig.Symbol, "warn", "polar", err.Error())
	}
}

func (rt *Runtime) placePolarEntry(ctx context.Context, sig ledger.PolarPost, now time.Time) error {
	if !config.IsDemoNetwork() && !config.IsPaperMode() {
		_ = rt.Ledger.MarkPolarProcessed(ctx, sig.PostID, "mainnet_blocked")
		return fmt.Errorf("polar entries are Demo-only")
	}
	f, err := rt.liveFilters(ctx, sig.Symbol)
	if err != nil {
		return err
	}
	_, entry, err := binanceex.RoundStopPrice(f, sig.EntryPrice)
	if err != nil || entry <= 0 {
		_ = rt.Ledger.MarkPolarProcessed(ctx, sig.PostID, "invalid_tick")
		if err == nil {
			err = fmt.Errorf("invalid_tick")
		}
		return err
	}
	side := model.SideShort
	if strings.EqualFold(sig.Side, "LONG") {
		side = model.SideLong
	}
	if !polar.PriceOrderOK(sig.Side, entry, sig.TakeProfit, sig.StopLoss) {
		_ = rt.Ledger.MarkPolarProcessed(ctx, sig.PostID, "invalid_price_order")
		return fmt.Errorf("invalid_price_order")
	}
	if !polar.AfterFeeEdgeOK(sig.Side, entry, sig.TakeProfit, sig.StopLoss) {
		_ = rt.Ledger.MarkPolarProcessed(ctx, sig.PostID, "fee_adjusted_edge")
		return fmt.Errorf("fee_adjusted_edge")
	}
	if st, ok := rt.Hub.Snapshot(sig.Symbol); ok && polar.SetupInvalidated(sig.Side, st.LastPrice, sig.TakeProfit, sig.StopLoss) {
		reason := "setup_invalidated"
		if (side == model.SideLong && st.LastPrice >= sig.TakeProfit) || (side == model.SideShort && st.LastPrice <= sig.TakeProfit) {
			reason = "target_already_reached"
		}
		_ = rt.Ledger.MarkPolarProcessed(ctx, sig.PostID, reason)
		return fmt.Errorf("%s", reason)
	}
	qty, err := rt.polarSizedQty(ctx, sig.Symbol, entry)
	if err != nil {
		_ = rt.Ledger.MarkPolarProcessed(ctx, sig.PostID, "below_minimum")
		return err
	}

	clientID := execution.PolarClientOrderID(sig.PostID)
	expires := sig.CreatedAt.UTC().Add(config.PolarEntryTTL)
	pending := ledger.PolarPending{
		PostID: sig.PostID, SignalRef: sig.SignalRef, Symbol: sig.Symbol, Side: string(side),
		EntryPrice: entry, TakeProfit: sig.TakeProfit, StopLoss: sig.StopLoss,
		Quantity: qty, ClientOrderID: clientID, Status: "PENDING",
		PostedAt: sig.CreatedAt.UTC(), ExpiresAt: expires,
	}

	if config.IsPaperMode() {
		pending.Status = "WORKING"
		_ = rt.Ledger.SavePolarPending(ctx, pending)
		rt.SetState(ctx, model.StateEntryPending, sig.Symbol)
		return nil
	}

	if ok, reason := rt.Risk.AllowNewEntry(ctx); !ok {
		return fmt.Errorf("blocked: %s", reason)
	}

	done := rt.beginEntryLifecycle()
	defer done()
	rt.SetState(ctx, model.StateOrderPlacing, sig.Symbol)
	_ = rt.Ledger.SavePolarPending(ctx, pending)
	res, err := rt.Execution.PlaceRestingLimit(ctx, execution.EntryRequest{
		Symbol: sig.Symbol, Side: side, Quantity: qty, LimitPrice: entry,
	}, clientID)
	if err != nil {
		if execution.IsUnknown(err) || strings.Contains(err.Error(), "journal") {
			pending.Status = "UNKNOWN"
			_ = rt.Ledger.SavePolarPending(ctx, pending)
			rt.Risk.Pause()
			rt.persistControl(ctx)
			rt.SetState(ctx, model.StatePaused, "entry_unknown_or_journal")
			return err
		}
		_ = rt.Ledger.ClearPolarPending(ctx)
		_ = rt.Ledger.MarkPolarProcessed(ctx, sig.PostID, "entry_failed")
		rt.SetState(ctx, model.StateScanning, "entry_failed")
		return err
	}
	pending.ExchangeOrderID = res.OrderID
	pending.FilledQty = res.FilledQty
	pending.FilledPx = res.FilledPx
	pending.Status = strings.ToUpper(res.Status)
	_ = rt.Ledger.SavePolarPending(ctx, pending)
	rt.SetState(ctx, model.StateEntryPending, sig.Symbol)
	if res.FilledQty > 0 {
		return rt.promotePolarFill(ctx, pending, res, now)
	}
	return nil
}

func (rt *Runtime) polarSizedQty(ctx context.Context, symbol string, entry float64) (float64, error) {
	equity := rt.polarEquity(ctx)
	if equity <= 0 {
		return 0, fmt.Errorf("polar equity is 0")
	}
	capital := equity
	if !config.IsPaperMode() && rt.Execution != nil {
		avail, err := rt.Execution.AvailableCapital(ctx, equity)
		if err != nil {
			return 0, err
		}
		if avail <= 0 {
			return 0, fmt.Errorf("available balance is 0")
		}
		if avail < capital {
			capital = avail
		}
	}
	notional := capital * float64(config.PolarLeverage)
	qty := notional / entry
	f, err := rt.liveFilters(ctx, symbol)
	if err != nil {
		return 0, err
	}
	_, _, rounded, _, nerr := binanceex.NormalizeOrderQtyPrice(f, qty, entry, false)
	if nerr != nil {
		return 0, nerr
	}
	if rounded <= 0 {
		return 0, fmt.Errorf("invalid_qty")
	}
	if rounded > qty+1e-12 {
		return 0, fmt.Errorf("%s sized qty rounded up from %.8f to %.8f", symbol, qty, rounded)
	}
	return rounded, nil
}

func (rt *Runtime) managePolarPending(ctx context.Context, pending *ledger.PolarPending, now time.Time) {
	if pending == nil {
		return
	}
	mark := 0.0
	if st, ok := rt.Hub.Snapshot(pending.Symbol); ok {
		mark = st.LastPrice
	}
	expired := !pending.ExpiresAt.IsZero() && now.After(pending.ExpiresAt)
	invalid := polarSetupInvalid(pending, mark)

	if config.IsPaperMode() {
		if expired || invalid {
			reason := "entry_expired"
			if invalid {
				reason = "setup_invalidated"
			}
			_ = rt.Ledger.ClearPolarPending(ctx)
			_ = rt.Ledger.MarkPolarProcessed(ctx, pending.PostID, reason)
			rt.SetState(ctx, model.StateScanning, reason)
			return
		}
		if polar.LimitFillable(pending.Side, mark, pending.EntryPrice) {
			res := &execution.RestingResult{FilledQty: pending.Quantity, FilledPx: pending.EntryPrice, Status: "FILLED", ClientOrderID: pending.ClientOrderID}
			_ = rt.promotePolarFill(ctx, *pending, res, now)
		}
		return
	}

	if rt.Execution == nil {
		return
	}
	res, err := rt.Execution.QueryResting(ctx, pending.Symbol, pending.ClientOrderID)
	if err != nil {
		if execution.IsUnknown(err) {
			pending.Status = "UNKNOWN"
			_ = rt.Ledger.SavePolarPending(ctx, *pending)
			rt.Risk.Pause()
			rt.persistControl(ctx)
			rt.SetState(ctx, model.StatePaused, "entry_unknown")
		}
		return
	}
	pending.FilledQty = res.FilledQty
	pending.FilledPx = res.FilledPx
	pending.ExchangeOrderID = res.OrderID
	pending.Status = strings.ToUpper(res.Status)
	_ = rt.Ledger.SavePolarPending(ctx, *pending)

	working := pending.Status == "NEW" || pending.Status == "PARTIALLY_FILLED" || pending.Status == "PENDING"
	if working && (expired || invalid) {
		cres, cerr := rt.Execution.CancelResting(ctx, pending.Symbol, pending.ClientOrderID)
		if cerr != nil {
			if execution.IsUnknown(cerr) {
				rt.Risk.Pause()
				rt.persistControl(ctx)
				rt.SetState(ctx, model.StatePaused, "cancel_unknown")
			}
			return
		}
		res = cres
		pending.FilledQty = res.FilledQty
		pending.FilledPx = res.FilledPx
		pending.Status = strings.ToUpper(res.Status)
	}

	if res.FilledQty > 0 && (strings.EqualFold(res.Status, "FILLED") || strings.EqualFold(res.Status, "CANCELED") || strings.EqualFold(res.Status, "EXPIRED") || !working) {
		_ = rt.promotePolarFill(ctx, *pending, res, now)
		return
	}
	if res.FilledQty > 0 && strings.EqualFold(res.Status, "PARTIALLY_FILLED") {
		_ = rt.protectPolarPartial(ctx, *pending, res)
		return
	}
	if res.FilledQty <= 0 && (strings.EqualFold(res.Status, "CANCELED") || strings.EqualFold(res.Status, "EXPIRED") || strings.EqualFold(res.Status, "REJECTED")) {
		reason := "entry_canceled"
		if expired {
			reason = "entry_expired"
		} else if invalid {
			reason = "setup_invalidated"
		}
		_ = rt.Ledger.ClearPolarPending(ctx)
		_ = rt.Ledger.MarkPolarProcessed(ctx, pending.PostID, reason)
		rt.SetState(ctx, model.StateScanning, reason)
	}
}

func polarSetupInvalid(pending *ledger.PolarPending, mark float64) bool {
	if pending == nil {
		return false
	}
	return polar.SetupInvalidated(pending.Side, mark, pending.TakeProfit, pending.StopLoss)
}

func (rt *Runtime) protectPolarPartial(ctx context.Context, pending ledger.PolarPending, res *execution.RestingResult) error {
	if res == nil || res.FilledQty <= 0 {
		return nil
	}
	if pos := rt.OpenPosition(); pos != nil && pos.HasStop {
		if res.FilledQty > pos.RemainingQty+1e-12 {
			pos.Quantity = res.FilledQty
			pos.RemainingQty = res.FilledQty
			pos.EntryPrice = res.FilledPx
			rt.setOpenPos(pos)
			rt.persistPosition(ctx, pos)
			return rt.placeProtectivePosted(ctx, pos, pending.StopLoss, pending.TakeProfit)
		}
		return nil
	}
	return rt.promotePolarFill(ctx, pending, res, time.Now().UTC())
}

func (rt *Runtime) promotePolarFill(ctx context.Context, pending ledger.PolarPending, res *execution.RestingResult, now time.Time) error {
	if res == nil || res.FilledQty <= 0 {
		return fmt.Errorf("no fill")
	}
	px := res.FilledPx
	if px <= 0 {
		px = pending.EntryPrice
	}
	riskUSD := (pending.StopLoss - px) * res.FilledQty
	if riskUSD < 0 {
		riskUSD = -riskUSD
	}
	side := model.SideShort
	if strings.EqualFold(pending.Side, "LONG") {
		side = model.SideLong
	}
	pos := &guardian.InternalPosition{
		Symbol: pending.Symbol, Side: side,
		Quantity: res.FilledQty, RemainingQty: res.FilledQty,
		EntryPrice: px, StopPrice: pending.StopLoss, TakeProfitPrice: pending.TakeProfit,
		EntryTime: now.UnixMilli(), Playbook: config.PolarPlaybook, Session: "POLAR_1H",
		ExitPhase: "PROTECTED", RiskUSD: riskUSD, Fees: res.Fees, Status: "stop_placing",
		MaxHoldHours: config.PolarMaxHold.Hours(),
		EntryOrderID: res.OrderID, EntryClientOrderID: pending.ClientOrderID,
		Paper: config.IsPaperMode(),
	}
	if pos.Paper {
		pos.HasStop = true
		pos.Status = "open"
	}
	rt.setOpenPos(pos)
	rt.persistPosition(ctx, pos)
	if !pos.Paper {
		if err := rt.placeProtectivePosted(ctx, pos, pending.StopLoss, pending.TakeProfit); err != nil {
			return err
		}
	}
	working := strings.EqualFold(res.Status, "NEW") || strings.EqualFold(res.Status, "PARTIALLY_FILLED")
	if working {
		pending.FilledQty = res.FilledQty
		pending.FilledPx = px
		pending.Status = strings.ToUpper(res.Status)
		_ = rt.Ledger.SavePolarPending(ctx, pending)
	} else {
		_ = rt.Ledger.ClearPolarPending(ctx)
		_ = rt.Ledger.MarkPolarProcessed(ctx, pending.PostID, "filled")
	}
	rt.Risk.IncTradesToday()
	rt.persistControl(ctx)
	_ = rt.Telegram.Send(ctx, "POLAR_ENTRY", fmt.Sprintf("%s %s entry %.8f sl %.8f tp %.8f", pending.Symbol, pending.Side, px, pending.StopLoss, pending.TakeProfit))
	rt.recordLifecycle("entry", pending.Symbol, "info", "polar", "polar "+strings.ToLower(pending.Side)+" filled")
	rt.SetState(ctx, model.StateInPosition, pending.Symbol)
	return nil
}

func (rt *Runtime) placeProtectivePosted(ctx context.Context, pos *guardian.InternalPosition, stop, tp float64) error {
	if rt.Execution != nil && rt.Execution.Client != nil {
		if f, err := rt.Execution.Client.SymbolFilters(pos.Symbol); err == nil {
			if _, rounded, err := binanceex.RoundStopPrice(f, stop); err == nil {
				stop = rounded
			}
			if tp > 0 {
				if _, rounded, err := binanceex.RoundStopPrice(f, tp); err == nil {
					tp = rounded
				}
			}
		}
	}
	return rt.placeProtective(ctx, pos, pos.EntryPrice, stop, tp)
}

func (rt *Runtime) loadPolarPending(ctx context.Context) *ledger.PolarPending {
	if rt.Ledger == nil {
		return nil
	}
	p, err := rt.Ledger.LoadPolarPending(ctx)
	if err != nil {
		return nil
	}
	return p
}

func (rt *Runtime) polarEquity(ctx context.Context) float64 {
	start := config.PolarStartEquityUSD
	if rt.Ledger == nil {
		return start
	}
	net, err := rt.Ledger.PolarClosedNetPnL(ctx)
	if err != nil {
		return start
	}
	eq := start + net
	if eq < 0 {
		return 0
	}
	return eq
}

func (rt *Runtime) refreshPolarEquity(ctx context.Context) {
	if rt.Ledger == nil {
		return
	}
	rtState, err := rt.Ledger.LoadPolarRuntime(ctx)
	if err != nil {
		return
	}
	eq := rt.polarEquity(ctx)
	rtState.LastEquity = eq
	if eq > rtState.PeakEquity {
		rtState.PeakEquity = eq
	}
	_ = rt.Ledger.SavePolarRuntime(ctx, rtState)
}

func (rt *Runtime) polarDrawdownHalted(ctx context.Context) (bool, string) {
	if rt.Ledger == nil {
		return false, ""
	}
	st, err := rt.Ledger.LoadPolarRuntime(ctx)
	if err != nil {
		return true, "drawdown_state_unavailable"
	}
	eq := rt.polarEquity(ctx)
	peak := st.PeakEquity
	if peak <= 0 {
		peak = config.PolarStartEquityUSD
	}
	if peak > 0 && (peak-eq)/peak >= config.PolarDrawdownHaltPct {
		return true, "drawdown_circuit_breaker"
	}
	return false, ""
}

func (rt *Runtime) polarFeedHealthy(ctx context.Context, now time.Time) (bool, string) {
	if !rt.marketDataHealthy() {
		return false, "market_data_unhealthy"
	}
	if rt.Binance != nil {
		if until := rt.Binance.RateLimitedUntil(); now.Before(until) {
			return false, "exchange_unhealthy"
		}
	}
	if rt.Ledger == nil {
		return false, "feed_unavailable"
	}
	st, err := rt.Ledger.LoadPolarRuntime(ctx)
	if err != nil {
		return false, "feed_unavailable"
	}
	if st.XPollEnabled && !st.LastPollOK {
		return false, "x_feed_unhealthy"
	}
	if st.LastReceivedAt == nil && (st.LastPollAt == nil || !st.LastPollOK) {
		return false, "feed_waiting"
	}
	last := time.Time{}
	if st.LastReceivedAt != nil {
		last = *st.LastReceivedAt
	}
	if st.LastPollAt != nil && st.LastPollAt.After(last) {
		last = *st.LastPollAt
	}
	if last.IsZero() || now.Sub(last) > config.PolarFeedStaleAfter {
		return false, "feed_stale"
	}
	return true, ""
}

func (rt *Runtime) publishPolarRank(now time.Time) {
	var universe []model.ProSignal
	for _, sym := range config.PolarUniverse {
		st, _ := rt.Hub.Snapshot(sym)
		universe = append(universe, model.ProSignal{
			Symbol: sym, Playbook: config.PolarPlaybook, Price: st.LastPrice, SpreadBps: st.SpreadBps,
			BlockReason: "await_polar_signal", WaitReason: "await_polar_signal", UpdatedAt: now,
		})
	}
	out := signal.RankOutput{
		Universe: universe,
		Heartbeat: model.EngineHeartbeat{
			LastScanAt: now, SymbolsScanned: len(universe),
			MarketDataHealthy: rt.marketDataHealthy(), BotState: string(rt.State()),
			UniverseSize: len(universe),
		},
		Session: model.SessionCockpit{
			Session: "POLAR_1H", TradesToday: rt.Risk.Get().TradesToday,
			MaxTradesPerDay: config.EffectiveMaxTradesPerDay(now),
			Armed:           rt.Risk.Get().TradingEnabled && !rt.Risk.Get().Paused && !rt.Risk.Get().KillSwitch,
			TradingEnabled:  rt.Risk.Get().TradingEnabled, RegimeLabel: "POLAR_SIGNAL",
		},
		Narrative: "Polar Signal waits for original @PolarBerAI LONG or SHORT posts on the top 20 coins.",
	}
	rt.mu.Lock()
	rt.lastRank = out
	rt.mu.Unlock()
	rt.recordScan(out)
}

func (rt *Runtime) PolarFeedStatus(ctx context.Context) (bool, string) {
	return rt.polarFeedHealthy(ctx, time.Now().UTC())
}

func (rt *Runtime) PolarDrawdownHalted(ctx context.Context) (bool, string) {
	return rt.polarDrawdownHalted(ctx)
}

func (rt *Runtime) PolarBusy() bool {
	if rt.OpenPosition() != nil {
		return true
	}
	if rt.Ledger != nil {
		if p, err := rt.Ledger.LoadPolarPending(context.Background()); err == nil && p != nil {
			return true
		}
	}
	inFlight, _ := rt.entryLifecycleSnapshot()
	return inFlight
}

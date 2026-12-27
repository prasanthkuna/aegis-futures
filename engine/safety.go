package engine

import (
	"context"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/execution"
	"encore.app/guardian"
	"encore.app/ledger"
	"encore.app/model"
)

func (rt *Runtime) persistControl(ctx context.Context) {
	if rt.Ledger == nil || rt.Risk == nil {
		return
	}
	if err := rt.Ledger.SaveControl(ctx, rt.Risk.Get()); err != nil {
		log.Printf("persist control: %v", err)
	}
}

func (rt *Runtime) persistPosition(ctx context.Context, pos *guardian.InternalPosition) {
	if rt.Ledger == nil || pos == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	status := pos.Status
	if status == "" {
		status = "open"
	}
	id, err := rt.Ledger.SaveOpenPosition(ctx, ledger.OpenPosition{
		ID: pos.ID, Symbol: pos.Symbol, Side: string(pos.Side),
		Quantity: pos.Quantity, RemainingQty: pos.RemainingQty, EntryPrice: pos.EntryPrice,
		Leverage: config.Live.Get().MaxLeverage, StopPrice: pos.StopPrice, TakeProfitPrice: pos.TakeProfitPrice,
		Status: status, HasStop: pos.HasStop, StopOrderID: pos.StopOrderID, TPOrderID: pos.TPOrderID,
		Playbook: pos.Playbook, Paper: pos.Paper, RiskUSD: pos.RiskUSD, Fees: pos.Fees, Unprotected: pos.Unprotected,
		EntryOrderID: pos.EntryOrderID, EntryClientOrderID: pos.EntryClientOrderID,
		CloseOrderID: pos.CloseOrderID, CloseClientOrderID: pos.CloseClientOrderID,
		Environment: rt.Environment, AccountKey: rt.AccountKey, Cohort: config.CohortForSymbol(pos.Symbol),
	})
	if err != nil {
		log.Printf("persist position: %v", err)
		return
	}
	if pos.ID == 0 {
		pos.ID = id
	}
}

func (rt *Runtime) setOpenPos(pos *guardian.InternalPosition) {
	rt.mu.Lock()
	rt.openPos = pos
	rt.mu.Unlock()
	if pos != nil {
		rt.Risk.SetOpenPositions(1)
	} else {
		rt.Risk.SetOpenPositions(0)
	}
}

func signedQty(pos *guardian.InternalPosition) float64 {
	if pos == nil {
		return 0
	}
	q := pos.RemainingQty
	if q <= 0 {
		q = pos.Quantity
	}
	if pos.Side == model.SideShort {
		return -q
	}
	return q
}

func (rt *Runtime) exchangeQty(ctx context.Context, symbol string) (float64, error) {
	if rt.Binance == nil {
		return 0, fmt.Errorf("no binance client")
	}
	risks, err := rt.Binance.PositionRisk(ctx, symbol)
	if err != nil {
		return 0, err
	}
	for _, r := range risks {
		if r.Symbol == symbol {
			return binanceex.ParseFloat(r.PositionAmt), nil
		}
	}
	return 0, nil
}

func (rt *Runtime) flattenUntilFlat(ctx context.Context, pos *guardian.InternalPosition) error {
	if pos == nil || pos.Paper {
		return nil
	}
	pos.Status = "flattening"
	pos.Unprotected = true
	rt.persistPosition(ctx, pos)
	qty := pos.RemainingQty
	if qty <= 0 {
		qty = pos.Quantity
	}
	err := rt.Execution.EmergencyFlatten(ctx, pos.Symbol, pos.Side, qty)
	if cid := rt.Execution.LastCloseOrderID(pos.Symbol); cid > 0 {
		pos.CloseOrderID = cid
		pos.CloseClientOrderID = rt.Execution.LastCloseClientOrderID(pos.Symbol)
	}
	if err == nil {
		left := rt.Execution.OwnedQty(pos.Symbol)
		pos.RemainingQty = left
		if left <= 1e-12 {
			pos.RemainingQty = 0
			return nil
		}
		return fmt.Errorf("flatten incomplete: remaining %.8f", left)
	}
	live, qerr := rt.exchangeQty(ctx, pos.Symbol)
	if qerr == nil && math.Abs(live) < 1e-12 {
		pos.RemainingQty = 0
		return nil
	}
	if qerr == nil && rt.Execution != nil && !rt.Execution.Owns(pos.Symbol) {
		pos.RemainingQty = 0
		return nil
	}
	return err
}

func aegisQtyClosedOnExchange(pos *guardian.InternalPosition, live float64) bool {
	if pos == nil {
		return math.Abs(live) < 1e-12
	}
	remain := pos.RemainingQty
	if remain <= 0 {
		remain = pos.Quantity
	}
	if remain <= 1e-12 {
		return true
	}
	if pos.Side == model.SideLong {
		return live+1e-9 < remain
	}
	if pos.Side == model.SideShort {
		return live-1e-9 > -remain
	}
	return math.Abs(live) < 1e-12
}

func (rt *Runtime) recordLiveClose(ctx context.Context, pos *guardian.InternalPosition, exitPx float64, fees float64, reason string) {
	if pos == nil {
		return
	}
	qty := pos.Quantity
	if pos.RemainingQty > 0 {
		qty = pos.RemainingQty
	}
	var gross float64
	if pos.Side == model.SideLong {
		gross = (exitPx - pos.EntryPrice) * qty
	} else {
		gross = (pos.EntryPrice - exitPx) * qty
	}
	funding := 0.0
	verified := pos.Paper
	if !pos.Paper && rt.Execution != nil && rt.Execution.Client != nil {
		var fill execution.CloseFill
		var recErr error
		closeOID := pos.CloseOrderID
		if closeOID <= 0 {
			closeOID = rt.Execution.LastCloseOrderID(pos.Symbol)
			pos.CloseOrderID = closeOID
		}
		for attempt := 0; attempt < 5; attempt++ {
			fill, recErr = rt.Execution.ReconcileCloseByOrders(ctx, pos.Symbol, pos.Side, pos.EntryOrderID, closeOID, pos.EntryTime, time.Now().UnixMilli())
			if recErr == nil && fill.ExitPrice > 0 {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if recErr == nil && fill.ExitPrice > 0 {
			verified = true
			exitPx = fill.ExitPrice
			if fill.Quantity > 0 {
				qty = fill.Quantity
			}
			fees = fill.Fees
			pos.Fees = 0
			funding = fill.Funding
			if fill.CloseOrderID > 0 {
				pos.CloseOrderID = fill.CloseOrderID
			}
			if fill.Realized != 0 {
				gross = fill.Realized
			} else if pos.Side == model.SideLong {
				gross = (exitPx - pos.EntryPrice) * qty
			} else {
				gross = (pos.EntryPrice - exitPx) * qty
			}
		} else {
			log.Printf("live close reconcile incomplete for %s: %v", pos.Symbol, recErr)
			provisional := 0.0
			if pos.Side == model.SideLong {
				provisional = (exitPx - pos.EntryPrice) * qty
			} else {
				provisional = (pos.EntryPrice - exitPx) * qty
			}
			rt.markReconciling(ctx, pos, exitPx, provisional, reason)
			return
		}
	} else if !pos.Paper {
		provisional := 0.0
		if pos.Side == model.SideLong {
			provisional = (exitPx - pos.EntryPrice) * qty
		} else {
			provisional = (pos.EntryPrice - exitPx) * qty
		}
		rt.markReconciling(ctx, pos, exitPx, provisional, reason)
		return
	}
	if !verified {
		return
	}
	totalFees := pos.Fees + fees
	net := gross - totalFees + funding
	rMult := 0.0
	if pos.RiskUSD > 0 {
		rMult = net / pos.RiskUSD
	}
	mode := "live"
	if pos.Paper {
		mode = "paper"
	}
	env := "live"
	if pos.Paper {
		env = "paper"
	} else if config.IsDemoNetwork() {
		env = "demo"
	}
	credited := true
	if rt.Ledger != nil {
		trade := ledger.ClosedTrade{
			Symbol: pos.Symbol, Side: string(pos.Side),
			EntryTime: time.UnixMilli(pos.EntryTime).UTC(), ExitTime: time.Now().UTC(),
			EntryPrice: pos.EntryPrice, ExitPrice: exitPx, Quantity: qty,
			Leverage: config.Live.Get().MaxLeverage, GrossPnL: gross, Fees: totalFees, Funding: funding,
			NetPnL: net, RMultiple: rMult, ExitReason: reason, Playbook: pos.Playbook,
			Session: pos.Session, Mode: mode, ReconciliationStatus: "verified",
			PositionID: pos.ID, EntryOrderID: pos.EntryOrderID, CloseOrderID: pos.CloseOrderID,
			Environment: env, AccountKey: rt.AccountKey, Cohort: config.CohortForSymbol(pos.Symbol),
		}
		var err error
		if pos.ID > 0 {
			credited, err = rt.Ledger.PersistVerifiedClose(ctx, pos.ID, trade, exitPx, net, totalFees, funding, reason)
		} else {
			err = rt.Ledger.InsertClosedTrade(ctx, trade)
		}
		if err != nil {
			log.Printf("persist verified close %s: %v", pos.Symbol, err)
			if !pos.Paper {
				rt.markReconciling(ctx, pos, exitPx, net, reason)
			}
			return
		}
	}
	if credited {
		rt.Risk.RecordClosePnL(net)
	}
	rt.persistControl(ctx)
}

func (rt *Runtime) markReconciling(ctx context.Context, pos *guardian.InternalPosition, exitPx, provisional float64, reason string) {
	if pos == nil {
		return
	}
	pos.Status = "reconciling"
	pos.RemainingQty = 0
	if rt.Ledger != nil && pos.ID > 0 {
		var persistErr error
		for attempt := 0; attempt < 3; attempt++ {
			persistErr = rt.Ledger.MarkPositionReconciling(ctx, pos.ID, exitPx, provisional, reason)
			if persistErr == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if persistErr != nil {
			log.Printf("persist reconciling %s: %v", pos.Symbol, persistErr)
		}
	}
	if rt.Risk != nil {
		rt.Risk.Pause()
		rt.persistControl(ctx)
	}
	rt.SetState(ctx, model.StatePaused, "reconciling_close")
}

func (rt *Runtime) RetryReconcile(ctx context.Context, pos *guardian.InternalPosition) bool {
	if pos == nil || pos.Paper || rt.Execution == nil {
		return false
	}
	closeOID := pos.CloseOrderID
	if closeOID <= 0 && rt.Execution != nil {
		closeOID = rt.Execution.LastCloseOrderID(pos.Symbol)
		pos.CloseOrderID = closeOID
	}
	fill, err := rt.Execution.ReconcileCloseByOrders(ctx, pos.Symbol, pos.Side, pos.EntryOrderID, closeOID, pos.EntryTime, time.Now().UnixMilli())
	if err != nil || fill.ExitPrice <= 0 {
		return false
	}
	if fill.CloseOrderID > 0 {
		pos.CloseOrderID = fill.CloseOrderID
	}
	qty := pos.Quantity
	if fill.Quantity > 0 {
		qty = fill.Quantity
	}
	exitPx := fill.ExitPrice
	fees := fill.Fees
	funding := fill.Funding
	gross := fill.Realized
	if gross == 0 {
		if pos.Side == model.SideLong {
			gross = (exitPx - pos.EntryPrice) * qty
		} else {
			gross = (pos.EntryPrice - exitPx) * qty
		}
	}
	totalFees := pos.Fees + fees
	net := gross - totalFees + funding
	rMult := 0.0
	if pos.RiskUSD > 0 {
		rMult = net / pos.RiskUSD
	}
	reason := pos.Status
	credited := true
	if rt.Ledger != nil {
		trade := ledger.ClosedTrade{
			Symbol: pos.Symbol, Side: string(pos.Side),
			EntryTime: time.UnixMilli(pos.EntryTime).UTC(), ExitTime: time.Now().UTC(),
			EntryPrice: pos.EntryPrice, ExitPrice: exitPx, Quantity: qty,
			Leverage: config.Live.Get().MaxLeverage, GrossPnL: gross, Fees: totalFees, Funding: funding,
			NetPnL: net, RMultiple: rMult, ExitReason: reason, Playbook: pos.Playbook,
			Session: pos.Session, Mode: "live", ReconciliationStatus: "verified",
			PositionID: pos.ID, EntryOrderID: pos.EntryOrderID, CloseOrderID: pos.CloseOrderID,
			Environment: rt.Environment, AccountKey: rt.AccountKey, Cohort: config.CohortForSymbol(pos.Symbol),
		}
		var perr error
		if pos.ID > 0 {
			credited, perr = rt.Ledger.PersistVerifiedClose(ctx, pos.ID, trade, exitPx, net, totalFees, funding, reason)
		} else {
			perr = rt.Ledger.InsertClosedTrade(ctx, trade)
		}
		if perr != nil {
			log.Printf("persist verified retry %s: %v", pos.Symbol, perr)
			return false
		}
	}
	if credited {
		rt.Risk.RecordClosePnL(net)
	}
	rt.persistControl(ctx)
	return true
}

func (rt *Runtime) persistPaperClose(ctx context.Context, pos *guardian.InternalPosition, t PaperTrade) {
	if pos == nil {
		return
	}
	credited := true
	if rt.Ledger != nil {
		trade := ledger.ClosedTrade{
			Symbol: pos.Symbol, Side: string(pos.Side),
			EntryTime: t.EntryTime, ExitTime: t.ExitTime,
			EntryPrice: t.EntryPrice, ExitPrice: t.ExitPrice, Quantity: t.Quantity,
			Leverage: config.Live.Get().MaxLeverage, GrossPnL: t.GrossPnL, Fees: t.Fees,
			NetPnL: t.NetPnL, RMultiple: t.RMultiple, ExitReason: t.ExitReason, Playbook: t.Playbook,
			Session: t.Session, Mode: "paper", PositionID: pos.ID,
			Environment: "paper", AccountKey: rt.AccountKey, Cohort: config.CohortForSymbol(pos.Symbol),
		}
		if pos.ID > 0 {
			var err error
			credited, err = rt.Ledger.PersistVerifiedClose(ctx, pos.ID, trade, t.ExitPrice, t.NetPnL, t.Fees, 0, t.ExitReason)
			if err != nil {
				log.Printf("persist paper close %s: %v", pos.Symbol, err)
				return
			}
		} else if err := rt.Ledger.InsertClosedTrade(ctx, trade); err != nil {
			log.Printf("persist paper close %s: %v", pos.Symbol, err)
			return
		}
	}
	if credited {
		rt.Risk.RecordClosePnL(t.NetPnL)
	}
	rt.persistControl(ctx)
}

func (rt *Runtime) clearIfFlat(ctx context.Context, pos *guardian.InternalPosition, exitPx float64, fees float64, reason string) bool {
	if pos == nil {
		return true
	}
	if !pos.Paper {
		live, err := rt.exchangeQty(ctx, pos.Symbol)
		if err != nil {
			log.Printf("clearIfFlat query: %v", err)
			return false
		}
		stillOwned := rt.Execution != nil && rt.Execution.Owns(pos.Symbol)
		if stillOwned && math.Abs(live) > 1e-12 && !aegisQtyClosedOnExchange(pos, live) {
			return false
		}
		if stillOwned && math.Abs(live) > 1e-12 && pos.RemainingQty > 1e-12 {
			return false
		}
		_ = rt.Execution.CancelProtectiveOrders(ctx, pos.Symbol)
	}
	rt.recordLiveClose(ctx, pos, exitPx, fees, reason)
	if pos.Status == "reconciling" {
		rt.setOpenPos(pos)
		return true
	}
	rt.setOpenPos(nil)
	rt.SetState(ctx, model.StateScanning, reason)
	return true
}

func (rt *Runtime) placeProtective(ctx context.Context, pos *guardian.InternalPosition, plannedEntry, plannedStop, plannedTP float64) error {
	stop := execution.StopFromFill(pos.EntryPrice, plannedEntry, plannedStop, pos.Side)
	tp := plannedTP
	if plannedTP > 0 && plannedEntry > 0 {
		tpDist := math.Abs(plannedTP - plannedEntry)
		if pos.Side == model.SideLong {
			tp = pos.EntryPrice + tpDist
		} else {
			tp = pos.EntryPrice - tpDist
		}
	}
	if rt.Execution.Client != nil {
		if f, err := rt.Execution.Client.SymbolFilters(pos.Symbol); err == nil {
			if _, rounded, err := binanceex.RoundStopPrice(f, stop); err == nil {
				stop = rounded
			}
			if tp > 0 {
				if _, rounded, err := binanceex.RoundStopPrice(f, tp); err == nil {
					tp = rounded
				}
			}
			if _, q, err := binanceex.RoundDownToStep(pos.RemainingQty, f.StepSize); err == nil && q > 0 {
				pos.RemainingQty = q
				pos.Quantity = q
			}
		}
	}
	sl, err := rt.Execution.PlaceStopMarket(ctx, pos.Symbol, pos.Side, pos.RemainingQty, stop)
	if err != nil {
		pos.HasStop = false
		pos.Unprotected = true
		pos.Status = "unprotected"
		rt.setOpenPos(pos)
		rt.persistPosition(ctx, pos)
		_ = rt.Telegram.Send(ctx, "STOP_PLACEMENT_FAILED", pos.Symbol)
		_ = rt.Ledger.InsertRiskEvent(ctx, "critical", "stop_failed", pos.Symbol, err.Error(), "emergency_flatten")
		rt.Risk.Pause()
		rt.persistControl(ctx)
		if ferr := rt.flattenUntilFlat(ctx, pos); ferr != nil {
			rt.Risk.SetStateMismatch(true)
			rt.persistControl(ctx)
			rt.SetState(ctx, model.StatePaused, "unprotected_flattening")
			return fmt.Errorf("stop failed and flatten incomplete: %v / %v", err, ferr)
		}
		rt.clearIfFlat(ctx, pos, pos.EntryPrice, 0, "stop_failed_flatten")
		rt.SetState(ctx, model.StatePaused, "stop_failed")
		return fmt.Errorf("stop placement failed: %w", err)
	}
	pos.HasStop = sl > 0
	pos.StopOrderID = sl
	pos.StopPrice = stop
	pos.TakeProfitPrice = tp
	pos.Status = "open"
	pos.Unprotected = false
	if tp > 0 {
		tpID, tpErr := rt.Execution.PlaceTakeProfit(ctx, pos.Symbol, pos.Side, pos.RemainingQty, tp)
		if tpErr != nil {
			_ = rt.Ledger.InsertRiskEvent(ctx, "warning", "tp_failed", pos.Symbol, tpErr.Error(), "keep_stop")
			_ = rt.Telegram.Send(ctx, "TP_PLACEMENT_FAILED", pos.Symbol+": "+tpErr.Error())
		} else {
			pos.TPOrderID = tpID
		}
	}
	rt.setOpenPos(pos)
	rt.persistPosition(ctx, pos)
	return nil
}

func (rt *Runtime) sizedQty(ctx context.Context, symbol string, entry, stop float64, riskUSD float64) (float64, error) {
	cfg := config.Live.Get()
	capital := cfg.ActiveCapitalUSD
	if !config.IsPaperMode() && rt.Execution != nil {
		avail, err := rt.Execution.AvailableCapital(ctx, cfg.ActiveCapitalUSD)
		if err != nil {
			return 0, fmt.Errorf("available balance unavailable: %w", err)
		}
		if avail <= 0 {
			return 0, fmt.Errorf("available balance is 0")
		}
		capital = avail
	}
	qty := execution.RiskQuantity(capital, riskUSD, entry, stop, cfg.MaxLeverage)
	if qty <= 0 {
		return 0, fmt.Errorf("invalid_qty")
	}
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

func (rt *Runtime) liveFilters(ctx context.Context, symbol string) (binanceex.SymbolFilters, error) {
	var client *binanceex.Client
	if rt.Execution != nil && rt.Execution.Client != nil {
		client = rt.Execution.Client
	} else if rt.Binance != nil {
		client = rt.Binance
	}
	if client == nil {
		return binanceex.SymbolFilters{}, fmt.Errorf("exchange filters unavailable")
	}
	if client.Filters == nil {
		if err := client.LoadExchangeFilters(ctx); err != nil {
			return binanceex.SymbolFilters{}, err
		}
	}
	f, err := client.SymbolFilters(symbol)
	if err != nil {
		if loadErr := client.LoadExchangeFilters(ctx); loadErr != nil {
			return binanceex.SymbolFilters{}, loadErr
		}
		return client.SymbolFilters(symbol)
	}
	return f, nil
}

func (rt *Runtime) liveTakerFeeRate(ctx context.Context, symbol string) (float64, error) {
	var client *binanceex.Client
	if rt.Execution != nil && rt.Execution.Client != nil && rt.Execution.Client.HasCredentials() {
		client = rt.Execution.Client
	} else if rt.Binance != nil && rt.Binance.HasCredentials() {
		client = rt.Binance
	}
	if client == nil {
		if config.IsPaperMode() {
			return 0.0005, nil
		}
		return 0, fmt.Errorf("live commission rate unavailable")
	}
	cr, err := client.CommissionRate(ctx, symbol)
	if err != nil {
		if config.IsPaperMode() {
			return 0.0005, nil
		}
		return 0, err
	}
	rate := binanceex.ParseFloat(cr.TakerCommissionRate)
	if rate <= 0 {
		return 0, fmt.Errorf("live taker commission rate is 0 for %s", symbol)
	}
	return rate, nil
}

// ReconcileStartup loads persisted control/position state and compares it with Binance.
func (rt *Runtime) ReconcileStartup(ctx context.Context) error {
	rt.Risk.SetStartupReady(false)
	if rt.Ledger != nil {
		snap, err := rt.Ledger.LoadControl(ctx)
		if err != nil {
			return fmt.Errorf("startup control-state read failed: %w", err)
		}
		rt.Risk.Load(snap)
		rt.Risk.SetStartupReady(false)
		rt.Risk.ResetDailyIfNeeded(time.Now().UTC())
		paper := config.IsPaperMode()
		p, err := rt.Ledger.LoadOpenPositionForMode(ctx, paper)
		if err != nil {
			return fmt.Errorf("startup position read failed: %w", err)
		}
		if p != nil {
			side := model.SideLong
			if p.Side == string(model.SideShort) {
				side = model.SideShort
			}
			rt.setOpenPos(&guardian.InternalPosition{
				ID: p.ID, Symbol: p.Symbol, Side: side, Quantity: p.Quantity, RemainingQty: p.RemainingQty,
				EntryPrice: p.EntryPrice, StopPrice: p.StopPrice, TakeProfitPrice: p.TakeProfitPrice,
				HasStop: p.HasStop, StopOrderID: p.StopOrderID, TPOrderID: p.TPOrderID,
				EntryTime: p.OpenedAt.UnixMilli(), Playbook: p.Playbook, Paper: p.Paper,
				RiskUSD: p.RiskUSD, Fees: p.Fees, Status: p.Status, Unprotected: p.Unprotected,
				ExitPhase: "PROTECTED", EntryOrderID: p.EntryOrderID, EntryClientOrderID: p.EntryClientOrderID,
				CloseOrderID: p.CloseOrderID, CloseClientOrderID: p.CloseClientOrderID,
			})
			if !paper && rt.Execution != nil && p.Status != "reconciling" {
				qty := p.RemainingQty
				if qty <= 0 {
					qty = p.Quantity
				}
				rt.Execution.RestoreOwned(p.Symbol, side, qty)
			}
			if p.Status == "reconciling" {
				rt.Risk.Pause()
			}
		}
		unresolved, uerr := rt.Ledger.ListUnresolvedOrders(ctx)
		if uerr != nil {
			return fmt.Errorf("startup order-journal read failed: %w", uerr)
		}
		if len(unresolved) > 0 {
			keepWorking := false
			if pending, perr := rt.Ledger.LoadPolarPending(ctx); perr == nil && pending != nil {
				keepWorking = true
				for _, o := range unresolved {
					if o.ClientOrderID != pending.ClientOrderID && strings.EqualFold(o.IntentState, "UNKNOWN") {
						keepWorking = false
						break
					}
					if o.ClientOrderID != pending.ClientOrderID {
						keepWorking = false
						break
					}
				}
			}
			if !keepWorking {
				rt.Risk.Pause()
			}
		}
		if paper && rt.paper != nil {
			closed, err := rt.Ledger.LoadClosedTrades(ctx, "paper")
			if err != nil {
				return fmt.Errorf("startup paper trade read failed: %w", err)
			}
			loaded := make([]PaperTrade, 0, len(closed))
			for i, t := range closed {
				side := model.SideLong
				if t.Side == string(model.SideShort) {
					side = model.SideShort
				}
				loaded = append(loaded, PaperTrade{
					ID: int64(i + 1), Symbol: t.Symbol, Side: side,
					EntryTime: t.EntryTime, ExitTime: t.ExitTime,
					EntryPrice: t.EntryPrice, ExitPrice: t.ExitPrice, Quantity: t.Quantity,
					GrossPnL: t.GrossPnL, Fees: t.Fees, NetPnL: t.NetPnL, RMultiple: t.RMultiple,
					ExitReason: t.ExitReason, Playbook: t.Playbook, Session: t.Session,
				})
			}
			rt.paper.LoadClosed(loaded)
		}
	}

	if config.IsPaperMode() || rt.Binance == nil {
		rt.Risk.SetStartupReady(true)
		rt.persistControl(ctx)
		return nil
	}

	if rt.Binance.HasCredentials() {
		bctx, bcancel := context.WithTimeout(ctx, 12*time.Second)
		if _, err := rt.Binance.LoadAccountBuckets(bctx, time.Now().Add(-30*24*time.Hour).UnixMilli()); err != nil {
			// Income totals are not required to resume a previously running bot.
			// Position and protection are verified below. A failed bucket read
			// must not invent a pause when the operator did not pause or kill.
			log.Printf("startup account-bucket read failed: %v", err)
		}
		bcancel()
		actx, acancel := context.WithTimeout(ctx, 12*time.Second)
		if err := rt.attributeProvenDemoTrades(actx); err != nil {
			log.Printf("demo trade attribution: %v", err)
		}
		acancel()
	}

	vctx, vcancel := context.WithTimeout(ctx, 12*time.Second)
	res := rt.Guardian.Verify(vctx, rt.OpenPosition())
	vcancel()
	if !res.OK {
		rt.Risk.SetStateMismatch(true)
		_ = rt.Ledger.InsertRiskEvent(ctx, "critical", "state_mismatch", res.Symbol, res.Details, res.Action)
		if res.Action == "emergency_close" {
			_ = rt.Guardian.HandleFailure(ctx, rt.OpenPosition(), res)
		}
		if res.Action == "reconcile_close" {
			if pos := rt.OpenPosition(); pos != nil {
				rt.clearIfFlat(ctx, pos, pos.EntryPrice, 0, "startup_exchange_flat")
			}
		}
		rt.persistControl(ctx)
		// Still mark ready so guardian can keep reconciling, but entries stay blocked by mismatch/kill/pause.
	}
	rt.Risk.SetStartupReady(true)
	rt.persistControl(ctx)
	return nil
}

// Kill flattens the account and persists the kill switch.
func (rt *Runtime) Kill(ctx context.Context, reason string) error {
	rt.Risk.Kill()
	rt.persistControl(ctx)
	rt.SetState(ctx, model.StateKillSwitch, reason)
	_ = rt.Telegram.Send(ctx, "KILL_SWITCH", reason)
	if config.IsPaperMode() {
		if pos := rt.OpenPosition(); pos != nil {
			mark := pos.EntryPrice
			if rt.Hub != nil {
				if st, ok := rt.Hub.Snapshot(pos.Symbol); ok && st.LastPrice > 0 {
					mark = st.LastPrice
				}
			}
			if rt.paper != nil {
				t, err := rt.closePaperPosition(ctx, pos, mark, "killed")
				if err != nil {
					return err
				}
				rt.persistPaperClose(ctx, pos, t)
			} else if rt.Ledger != nil && pos.ID > 0 {
				_ = rt.Ledger.ClosePositionDetailed(ctx, pos.ID, "killed", mark, 0, 0, 0, "killed")
			}
			rt.setOpenPos(nil)
		}
		rt.persistControl(ctx)
		return nil
	}
	if rt.Execution == nil {
		return fmt.Errorf("execution unavailable")
	}
	if err := rt.Execution.FlattenOwned(ctx); err != nil {
		rt.Risk.SetStateMismatch(true)
		rt.persistControl(ctx)
		return err
	}
	if pos := rt.OpenPosition(); pos != nil {
		if !rt.clearIfFlat(ctx, pos, pos.EntryPrice, 0, "manual_kill") {
			rt.Risk.SetStateMismatch(true)
			rt.persistControl(ctx)
			return fmt.Errorf("kill flatten incomplete")
		}
	}
	rt.persistControl(ctx)
	return nil
}

func (rt *Runtime) Pause(ctx context.Context) {
	rt.Risk.Pause()
	rt.persistControl(ctx)
	rt.SetState(ctx, model.StatePaused, "manual_pause")
}

const startVerifyTimeout = 12 * time.Second

func (rt *Runtime) verifyExchangeState(ctx context.Context, pos *guardian.InternalPosition) guardian.CheckResult {
	if config.IsPaperMode() {
		return guardian.CheckResult{OK: true, Details: "paper_simulated"}
	}
	if rt.Guardian == nil {
		return guardian.CheckResult{OK: false, Details: "guardian unavailable", Action: "pause"}
	}
	vctx, cancel := context.WithTimeout(ctx, startVerifyTimeout)
	defer cancel()
	return rt.Guardian.Verify(vctx, pos)
}

func (rt *Runtime) StartBot(ctx context.Context) error {
	if !rt.Risk.Get().StartupReady {
		if err := rt.ReconcileStartup(ctx); err != nil {
			return err
		}
	}
	snap := rt.Risk.Get()
	pos := rt.OpenPosition()
	if snap.StateMismatch {
		// Persisted mismatch is cleared only after the exchange confirms the
		// current book: a matching protected position, or a verified flat account.
		res := rt.verifyExchangeState(ctx, pos)
		if !res.OK {
			return fmt.Errorf("cannot start: state mismatch (%s)", res.Details)
		}
		rt.Risk.SetStateMismatch(false)
		rt.persistControl(ctx)
	}
	if snap.KillSwitch {
		if !config.IsPaperMode() {
			res := rt.verifyExchangeState(ctx, pos)
			if !res.OK {
				return fmt.Errorf("cannot clear kill switch until the exchange position is verified: %s", res.Details)
			}
			if pos != nil && !pos.Paper {
				rt.recordLifecycle("resume", pos.Symbol, "info", "engine", "kill switch cleared; open position left in place")
			}
		}
		rt.Risk.ClearKill()
	}
	rt.Risk.Resume()
	rt.persistControl(ctx)
	if rt.OpenPosition() != nil {
		rt.SetState(ctx, model.StateInPosition, "manual_start_open_position")
	} else {
		rt.SetState(ctx, model.StateScanning, "manual_start")
	}
	return nil
}

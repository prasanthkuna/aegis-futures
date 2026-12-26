package backtest

import (
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"time"

	"encore.app/model"
)

// Execution model assumptions (P0 realistic replay), mirrored from live:
//
//   - Signals are evaluated on CLOSED bars only; the market entry fills at the
//     NEXT bar's open (last price) plus slippage and half-spread, never at the
//     signal bar's close.
//   - Protective stops are STOP_MARKET with workingType=MARK_PRICE (see
//     execution.go), so stops, take-profits and liquidation trigger on the
//     MARK price candle range, while the fill is a market order on LAST price:
//     trigger level -/+ slippage, clamped into the last-price candle range. A
//     mark candle that OPENS beyond the stop fills at the last-price open (gap).
//   - If a stop and a take-profit are both touched inside the same candle, the
//     stop is assumed to fill first (no optimistic intrabar ordering).
//   - Isolated-margin liquidation price uses the maintenance margin rate of the
//     first notional bracket; liquidation is checked on the mark candle before
//     the stop whenever the mark opens beyond it.
//   - Funding is charged from actual Binance funding events at their real
//     timestamps, priced at that timestamp's mark price; no 8h/constant-rate
//     assumption is made. A position pays an event if it is open at that
//     instant (entry fill time < event time <= exit time).
//   - Fees are taker commission on each side's real fill notional.
//   - Quantity is rounded DOWN to the lot step; a setup whose minimum
//     tradable notional would exceed its risk budget (or leverage cap) is
//     skipped, never rounded up to satisfy minNotional.
//   - Intrabar exits are timestamped at the candle close (the earliest time the
//     replay can know the exit happened); funding events inside that candle
//     before the exit are still charged.

// ExecRegime is one execution-cost regime.
type ExecRegime struct {
	Name              string  `json:"name"`
	TakerFeeRate      float64 `json:"taker_fee_rate"`
	SlippageBps       float64 `json:"slippage_bps_per_side"`
	HalfSpreadBps     float64 `json:"half_spread_bps_per_side"`
	ThinLiquidityMult float64 `json:"thin_liquidity_mult"`
	SkipPct           float64 `json:"skipped_fill_pct"`
	PartialPct        float64 `json:"partial_fill_pct"`
	PartialFillFrac   float64 `json:"partial_fill_frac"`
}

// BaselineRegime uses Binance USD-M VIP0 taker commission (0.05%) unless a live
// commissionRate overrides it.
func BaselineRegime(takerFee float64) ExecRegime {
	if takerFee <= 0 {
		takerFee = 0.0005
	}
	return ExecRegime{Name: "baseline", TakerFeeRate: takerFee, SlippageBps: 1.0, HalfSpreadBps: 0.5, ThinLiquidityMult: 2.0}
}

// StressedRegime: 1.5x fees, 5bp slippage, 2bp half-spread, 10% skipped and 20% partial fills.
func StressedRegime(takerFee float64) ExecRegime {
	if takerFee <= 0 {
		takerFee = 0.0005
	}
	return ExecRegime{
		Name: "stressed", TakerFeeRate: takerFee * 1.5, SlippageBps: 5.0, HalfSpreadBps: 2.0,
		ThinLiquidityMult: 3.0, SkipPct: 0.10, PartialPct: 0.20, PartialFillFrac: 0.6,
	}
}

// InstrumentSpec carries exchange filters; defaults are Binance BTCUSDT perpetual.
type InstrumentSpec struct {
	Symbol             string  `json:"symbol"`
	StepSize           float64 `json:"step_size"`
	MinQty             float64 `json:"min_qty"`
	MinNotional        float64 `json:"min_notional"`
	MaintMarginRate    float64 `json:"maint_margin_rate"`
	LiquidationFeeRate float64 `json:"liquidation_fee_rate"`
	Source             string  `json:"source"`
}

func DefaultBTCSpec() InstrumentSpec {
	return InstrumentSpec{
		Symbol: "BTCUSDT", StepSize: 0.001, MinQty: 0.001, MinNotional: 100,
		MaintMarginRate: 0.004, LiquidationFeeRate: 0.0125, Source: "default BTCUSDT filters",
	}
}

// SizingParams: fixed-fractional risk on current ledger equity.
type SizingParams struct {
	StartBalance float64 `json:"start_balance"`
	RiskFrac     float64 `json:"risk_frac"`
	MaxLeverage  int     `json:"max_leverage"`
}

func DefaultSizing() SizingParams {
	return SizingParams{StartBalance: 500, RiskFrac: 0.01, MaxLeverage: 5}
}

// Cashflow kinds in the event-time ledger.
const (
	CFEntryFee    = "ENTRY_FEE"
	CFExitFee     = "EXIT_FEE"
	CFFunding     = "FUNDING"
	CFRealizedPnL = "REALIZED_PNL"
	CFLiqFee      = "LIQUIDATION_FEE"
)

// CashflowEvent is one signed balance change at its real event time.
type CashflowEvent struct {
	Time    time.Time `json:"time"`
	TradeID int       `json:"trade_id"`
	Kind    string    `json:"kind"`
	Amount  float64   `json:"amount"`
	Rate    float64   `json:"rate,omitempty"`
	Price   float64   `json:"price,omitempty"`
}

// ReplayAudit is the deterministic signal-vs-replay parity record of one trade.
type ReplayAudit struct {
	TradeID       int        `json:"trade_id"`
	Strategy      string     `json:"strategy"`
	ParamsHash    string     `json:"params_hash"`
	ExecRegime    string     `json:"exec_regime"`
	Side          model.Side `json:"side"`
	SignalTime    time.Time  `json:"signal_time"`
	SignalPrice   float64    `json:"signal_price"`
	EntryTime     time.Time  `json:"entry_time"`
	EntryTrigger  float64    `json:"entry_trigger_price"`
	EntryFill     float64    `json:"entry_fill_price"`
	StopPrice     float64    `json:"initial_stop"`
	TargetPrice   float64    `json:"target_price,omitempty"`
	Qty           float64    `json:"qty"`
	Notional      float64    `json:"entry_notional"`
	PartialFill   bool       `json:"partial_fill,omitempty"`
	ExitTime      time.Time  `json:"exit_time"`
	ExitReason    string     `json:"exit_reason"`
	ExitTrigger   float64    `json:"exit_trigger_price"`
	ExitFill      float64    `json:"exit_fill_price"`
	EntryFee      float64    `json:"entry_fee"`
	ExitFee       float64    `json:"exit_fee"`
	Funding       float64    `json:"funding_paid"`
	FundingEvents int        `json:"funding_events"`
	SlippageCost  float64    `json:"slippage_spread_cost"`
	GrossPnL      float64    `json:"gross_pnl"`
	NetPnL        float64    `json:"net_pnl"`
	EquityAtEntry float64    `json:"equity_at_entry"`
	ReturnFrac    float64    `json:"return_frac"`
	MarketRegime  string     `json:"market_regime"`
	Liquidated    bool       `json:"liquidated,omitempty"`
}

// SkippedSignal records a signal that produced no trade, with its reason.
type SkippedSignal struct {
	SignalTime time.Time `json:"signal_time"`
	Reason     string    `json:"reason"`
}

// ReplayResult is the full output of one deterministic replay.
type ReplayResult struct {
	Strategy     string          `json:"strategy"`
	ParamsHash   string          `json:"params_hash"`
	ExecRegime   string          `json:"exec_regime"`
	SignalFrom   time.Time       `json:"signal_from"`
	SignalTo     time.Time       `json:"signal_to"`
	LastBarSeen  time.Time       `json:"last_bar_seen"`
	Trades       []ReplayAudit   `json:"trades"`
	Ledger       []CashflowEvent `json:"-"`
	Skipped      []SkippedSignal `json:"skipped,omitempty"`
	StartBalance float64         `json:"start_balance"`
	EndBalance   float64         `json:"end_balance"`
	Liquidations int             `json:"liquidations"`
	SignalsSeen  int             `json:"signals_seen"`
}

// ReplayInput is everything one replay may read.
type ReplayInput struct {
	Spec       CandidateSpec
	Feat       *Features
	Mark       []Bar
	Funding    []FundingEvent
	SignalFrom time.Time
	SignalTo   time.Time
	HardEnd    time.Time
	Instrument InstrumentSpec
	Sizing     SizingParams
	Exec       ExecRegime
}

type replayPos struct {
	id          int
	side        model.Side
	entryIdx    int
	entryTime   time.Time
	entryFill   float64
	trigger     float64
	qty         float64
	stop        float64
	initStop    float64
	target      float64
	liq         float64
	extreme     float64
	audit       ReplayAudit
	fundingNext int
}

// Replay runs one candidate over its features with the realistic execution model.
func Replay(in ReplayInput) (*ReplayResult, error) {
	f := in.Feat
	bars := f.Bars
	if len(in.Mark) != len(bars) {
		return nil, fmt.Errorf("mark series length %d != bars %d", len(in.Mark), len(bars))
	}
	res := &ReplayResult{
		Strategy: in.Spec.ID, ParamsHash: in.Spec.Hash(), ExecRegime: in.Exec.Name,
		SignalFrom: in.SignalFrom, SignalTo: in.SignalTo, StartBalance: in.Sizing.StartBalance,
	}
	equity := in.Sizing.StartBalance
	if in.Spec.Entry == EntryNoTrade {
		res.EndBalance = equity
		return res, nil
	}
	var pos *replayPos
	type pendingSig struct {
		side model.Side
		idx  int
	}
	var pending *pendingSig
	nextID := 1

	post := func(ev CashflowEvent) {
		res.Ledger = append(res.Ledger, ev)
		equity += ev.Amount
	}
	costBps := func(i int) float64 {
		bps := in.Exec.SlippageBps + in.Exec.HalfSpreadBps
		if med := f.QuoteVolMed[i]; med > 0 && bars[i].QuoteVol < 0.5*med && in.Exec.ThinLiquidityMult > 0 {
			bps *= in.Exec.ThinLiquidityMult
		}
		return bps / 10000
	}
	closePos := func(i int, at time.Time, trigger, fill float64, reason string) {
		p := pos
		var gross float64
		if p.side == model.SideLong {
			gross = (fill - p.entryFill) * p.qty
		} else {
			gross = (p.entryFill - fill) * p.qty
		}
		exitFee := fill * p.qty * in.Exec.TakerFeeRate
		post(CashflowEvent{Time: at, TradeID: p.id, Kind: CFRealizedPnL, Amount: gross, Price: fill})
		post(CashflowEvent{Time: at, TradeID: p.id, Kind: CFExitFee, Amount: -exitFee, Price: fill})
		a := p.audit
		a.ExitTime, a.ExitReason, a.ExitTrigger, a.ExitFill = at, reason, trigger, fill
		a.ExitFee = exitFee
		a.SlippageCost += math.Abs(trigger-fill) * p.qty
		a.GrossPnL = gross
		a.NetPnL = gross - a.EntryFee - exitFee - a.Funding
		if a.EquityAtEntry > 0 {
			a.ReturnFrac = a.NetPnL / a.EquityAtEntry
		}
		res.Trades = append(res.Trades, a)
		pos = nil
	}
	liquidate := func(i int) {
		p := pos
		b := bars[i]
		margin := p.entryFill * p.qty / float64(maxInt(in.Sizing.MaxLeverage, 1))
		fill := p.liq
		var gross float64
		if p.side == model.SideLong {
			gross = (fill - p.entryFill) * p.qty
		} else {
			gross = (p.entryFill - fill) * p.qty
		}
		if gross < -margin {
			gross = -margin
		}
		liqFee := fill * p.qty * in.Instrument.LiquidationFeeRate
		remaining := margin + gross
		if liqFee > remaining {
			liqFee = math.Max(remaining, 0)
		}
		post(CashflowEvent{Time: b.CloseTime, TradeID: p.id, Kind: CFRealizedPnL, Amount: gross, Price: fill})
		post(CashflowEvent{Time: b.CloseTime, TradeID: p.id, Kind: CFLiqFee, Amount: -liqFee, Price: fill})
		a := p.audit
		a.ExitTime, a.ExitReason, a.ExitTrigger, a.ExitFill = b.CloseTime, "liquidation", p.liq, fill
		a.ExitFee = liqFee
		a.GrossPnL = gross
		a.NetPnL = gross - a.EntryFee - liqFee - a.Funding
		a.Liquidated = true
		if a.EquityAtEntry > 0 {
			a.ReturnFrac = a.NetPnL / a.EquityAtEntry
		}
		res.Trades = append(res.Trades, a)
		res.Liquidations++
		pos = nil
	}

	for i := range bars {
		b, m := bars[i], in.Mark[i]
		if !in.HardEnd.IsZero() && !b.CloseTime.Before(in.HardEnd) {
			return nil, fmt.Errorf("replay read bar %s at/after hard end %s", b.OpenTime, in.HardEnd)
		}
		res.LastBarSeen = b.CloseTime

		if pending != nil && pos == nil {
			sig := *pending
			pending = nil
			opened, reason := openPosition(&pos, in, f, sig.side, sig.idx, i, equity, costBps(i), nextID)
			if opened {
				nextID++
				post(CashflowEvent{Time: pos.entryTime, TradeID: pos.id, Kind: CFEntryFee, Amount: -pos.audit.EntryFee, Price: pos.entryFill})
				pos.fundingNext = sort.Search(len(in.Funding), func(k int) bool { return in.Funding[k].Time.After(pos.entryTime) })
			} else {
				res.Skipped = append(res.Skipped, SkippedSignal{SignalTime: bars[sig.idx].CloseTime, Reason: reason})
			}
		}

		if pos != nil {
			for pos.fundingNext < len(in.Funding) && !in.Funding[pos.fundingNext].Time.After(b.CloseTime) {
				ev := in.Funding[pos.fundingNext]
				pos.fundingNext++
				mark := ev.MarkPrice
				if mark <= 0 {
					return nil, fmt.Errorf("funding event %s has no mark price", ev.Time)
				}
				pay := pos.qty * mark * ev.Rate
				amt := -pay
				if pos.side == model.SideShort {
					amt = pay
				}
				post(CashflowEvent{Time: ev.Time, TradeID: pos.id, Kind: CFFunding, Amount: amt, Rate: ev.Rate, Price: mark})
				pos.audit.Funding -= amt
				pos.audit.FundingEvents++
			}
			slip := costBps(i)
			long := pos.side == model.SideLong
			gapLiq := (long && m.Open <= pos.liq) || (!long && m.Open >= pos.liq)
			if gapLiq {
				liquidate(i)
			} else {
				stopHit := (long && m.Low <= pos.stop) || (!long && m.High >= pos.stop)
				tpHit := in.Spec.Exit.Kind == ExitFixedTP && pos.target > 0 &&
					((long && m.High >= pos.target) || (!long && m.Low <= pos.target))
				switch {
				case stopHit:
					gap := (long && m.Open <= pos.stop) || (!long && m.Open >= pos.stop)
					trigger := pos.stop
					base := pos.stop
					if gap {
						base = b.Open
					}
					fill := exitFill(long, base, slip, b)
					reason := "stop"
					if pos.stop != pos.initStop {
						reason = "trail_stop"
					}
					if gap {
						reason += "_gap"
					}
					closePos(i, b.CloseTime, trigger, fill, reason)
				case tpHit:
					gap := (long && m.Open >= pos.target) || (!long && m.Open <= pos.target)
					base := pos.target
					if gap {
						base = b.Open
					}
					closePos(i, b.CloseTime, pos.target, exitFill(long, base, slip, b), "take_profit")
				case in.Spec.Exit.MaxHoldBars > 0 && i-pos.entryIdx+1 >= in.Spec.Exit.MaxHoldBars:
					closePos(i, b.CloseTime, b.Close, exitFill(long, b.Close, slip, b), "time")
				default:
					updateTrail(pos, in.Spec.Exit, f, i)
				}
			}
		}

		inWindow := !b.OpenTime.Before(in.SignalFrom) && b.OpenTime.Before(in.SignalTo)
		if pos == nil && pending == nil && inWindow && i+1 < len(bars) {
			side, ok := EntrySignal(in.Spec.Entry, f, i)
			if ok {
				res.SignalsSeen++
				allowed, avail := FilterAllows(in.Spec.Filter, f, i, side)
				switch {
				case !avail:
					res.Skipped = append(res.Skipped, SkippedSignal{SignalTime: b.CloseTime, Reason: "filter_data_unavailable"})
				case !allowed:
					res.Skipped = append(res.Skipped, SkippedSignal{SignalTime: b.CloseTime, Reason: "filtered_" + in.Spec.Filter})
				default:
					pending = &pendingSig{side: side, idx: i}
				}
			}
		}
	}
	if pos != nil {
		last := len(bars) - 1
		b := bars[last]
		closePos(last, b.CloseTime, b.Close, exitFill(pos.side == model.SideLong, b.Close, costBps(last), b), "segment_end")
	}
	res.EndBalance = equity
	return res, nil
}

func exitFill(long bool, base, slip float64, b Bar) float64 {
	var px float64
	if long {
		px = base * (1 - slip)
	} else {
		px = base * (1 + slip)
	}
	return clampF(px, b.Low, b.High)
}

// openPosition sizes and fills a pending signal at bar i's open.
func openPosition(dst **replayPos, in ReplayInput, f *Features, side model.Side, sigIdx, i int, equity, slip float64, id int) (bool, string) {
	b := f.Bars[i]
	sb := f.Bars[sigIdx]
	if h := hashFrac(sb.CloseTime.UnixMilli(), 1); in.Exec.SkipPct > 0 && h < in.Exec.SkipPct {
		return false, "stress_skipped_fill"
	}
	atr := f.ATR14[sigIdx]
	if atr <= 0 {
		return false, "no_atr"
	}
	trigger := b.Open
	var fill float64
	if side == model.SideLong {
		fill = clampF(trigger*(1+slip), b.Low, b.High)
	} else {
		fill = clampF(trigger*(1-slip), b.Low, b.High)
	}
	stopDist := clampF(atr*in.Spec.StopATR, fill*in.Spec.StopMinPct, fill*in.Spec.StopMaxPct)
	lev := float64(maxInt(in.Sizing.MaxLeverage, 1))
	minMargin := in.Instrument.MinNotional / lev
	if equity <= minMargin {
		return false, "bankroll_below_min_margin"
	}
	riskUSD := equity * in.Sizing.RiskFrac
	qty := floorStep(riskUSD/stopDist, in.Instrument.StepSize)
	if maxQty := floorStep(equity*lev/fill, in.Instrument.StepSize); qty > maxQty {
		qty = maxQty
	}
	partial := false
	if in.Exec.PartialPct > 0 && hashFrac(sb.CloseTime.UnixMilli(), 2) < in.Exec.PartialPct {
		qty = floorStep(qty*in.Exec.PartialFillFrac, in.Instrument.StepSize)
		partial = true
	}
	if qty < in.Instrument.MinQty || qty*fill < in.Instrument.MinNotional {
		return false, "min_notional_exceeds_risk_budget"
	}
	var stop, target, liq float64
	mmr := in.Instrument.MaintMarginRate
	if side == model.SideLong {
		stop = fill - stopDist
		if in.Spec.Exit.Kind == ExitFixedTP {
			target = fill + stopDist*in.Spec.Exit.RR
		}
		liq = fill * (1 - 1/lev + mmr)
	} else {
		stop = fill + stopDist
		if in.Spec.Exit.Kind == ExitFixedTP {
			target = fill - stopDist*in.Spec.Exit.RR
		}
		liq = fill * (1 + 1/lev - mmr)
	}
	entryFee := fill * qty * in.Exec.TakerFeeRate
	p := &replayPos{
		id: id, side: side, entryIdx: i, entryTime: b.OpenTime, entryFill: fill, trigger: trigger,
		qty: qty, stop: stop, initStop: stop, target: target, liq: liq, extreme: fill,
	}
	p.audit = ReplayAudit{
		TradeID: id, Strategy: in.Spec.ID, ParamsHash: in.Spec.Hash(), ExecRegime: in.Exec.Name,
		Side: side, SignalTime: sb.CloseTime, SignalPrice: sb.Close,
		EntryTime: b.OpenTime, EntryTrigger: trigger, EntryFill: fill,
		StopPrice: stop, TargetPrice: target, Qty: qty, Notional: fill * qty, PartialFill: partial,
		EntryFee: entryFee, SlippageCost: math.Abs(fill-trigger) * qty,
		EquityAtEntry: equity, MarketRegime: f.Regime[sigIdx],
	}
	*dst = p
	return true, ""
}

// updateTrail moves a trend-following stop using information up to bar i (applied from bar i+1).
func updateTrail(p *replayPos, e ExitRule, f *Features, i int) {
	b := f.Bars[i]
	long := p.side == model.SideLong
	if long && b.High > p.extreme {
		p.extreme = b.High
	}
	if !long && b.Low < p.extreme {
		p.extreme = b.Low
	}
	var cand float64
	switch e.Kind {
	case ExitTrendChannel:
		n := e.ChannelBars
		if n <= 0 || i+1 < n {
			return
		}
		hi, lo := channel(f.Bars, i+1-n, i+1)
		if long {
			cand = lo
		} else {
			cand = hi
		}
	case ExitChandelier:
		atr := f.ATR14[i]
		if atr <= 0 {
			return
		}
		if long {
			cand = p.extreme - e.TrailATR*atr
		} else {
			cand = p.extreme + e.TrailATR*atr
		}
	default:
		return
	}
	if long && cand > p.stop {
		p.stop = cand
	}
	if !long && cand < p.stop {
		p.stop = cand
	}
}

func floorStep(v, step float64) float64 {
	if step <= 0 || v <= 0 {
		return math.Max(v, 0)
	}
	return math.Floor(v/step+1e-9) * step
}

// hashFrac is a deterministic [0,1) value per signal for stress skip/partial modelling.
func hashFrac(ms int64, salt byte) float64 {
	h := fnv.New64a()
	var buf [9]byte
	for k := 0; k < 8; k++ {
		buf[k] = byte(ms >> (8 * k))
	}
	buf[8] = salt
	_, _ = h.Write(buf[:])
	return float64(h.Sum64()%1_000_000) / 1_000_000
}

// LedgerTotals sums the cashflow ledger by kind.
func LedgerTotals(ev []CashflowEvent) map[string]float64 {
	out := map[string]float64{}
	for _, e := range ev {
		out[e.Kind] += e.Amount
	}
	return out
}

// LedgerEquityCurve returns equity after each event, in time order.
func LedgerEquityCurve(start float64, ev []CashflowEvent) ([]time.Time, []float64) {
	cp := append([]CashflowEvent(nil), ev...)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].Time.Before(cp[j].Time) })
	ts := make([]time.Time, 0, len(cp))
	eq := make([]float64, 0, len(cp))
	cur := start
	for _, e := range cp {
		cur += e.Amount
		ts = append(ts, e.Time)
		eq = append(eq, cur)
	}
	return ts, eq
}

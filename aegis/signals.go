package aegis

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"encore.app/config"
	"encore.app/model"
	"encore.app/signal"
	"encore.dev/beta/errs"
)

func (s *Service) rankSignals(ctx context.Context) signal.RankOutput {
	_ = ctx
	if config.IsPolarMode() || config.IsCoreSwingMode() {
		return s.rt.LastRank()
	}
	return s.rt.RankSignalsAt(time.Now().UTC())
}

func (s *Service) applySessionFlags(sess *model.SessionCockpit, regime model.RadarRegime) {
	if sess == nil {
		return
	}
	sess.Armed = s.botArmed()
	sess.TradingEnabled = tradingEnabled() || paperModeEnabled()
	sess.BtcChange5mPct = regime.BtcChange5mPct
}

func proSignalToSnapshot(sig model.ProSignal, floor int, openN, maxOpen int, inPosSym string) model.SymbolSnapshot {
	score := float64(sig.Strength) / 100
	floorF := float64(floor) / 100
	gap := floorF - score
	if gap < 0 {
		gap = 0
	}
	dec := "signal"
	if sig.WillFire {
		dec = "trade"
	} else if score >= floorF*0.9 {
		dec = "watch"
	}
	tier := sig.Tier
	if tier == "" {
		tier = "signal"
	}
	reason := sig.Playbook
	if sig.Extra.CVDState != "" {
		reason += " · " + sig.Extra.TakerFlow + "/" + sig.Extra.CVDState
	}
	hasSlot := openN < maxOpen && sig.Symbol != inPosSym
	return model.SymbolSnapshot{
		Symbol: sig.Symbol, Rank: sig.Rank, QuoteVolume24h: sig.QuoteVol24,
		Price: sig.Price, SpreadBps: sig.SpreadBps, VolumeSurge: sig.Components.Volume,
		CVDState: sig.Extra.CVDState, TakerFlow: sig.Extra.TakerFlow,
		OIFundingContext: oiFundingContext(sig.Extra.FaTilt / 100),
		CoinGlassScore:   sig.Extra.FaTilt / 100, SessionScore: sig.Components.Session,
		TradeScore: score, Decision: dec, Reason: reason, UpdatedAt: sig.UpdatedAt,
		GapToTrade: gap, WeakestLink: sig.WeakestLink,
		Tier: tier, SideHint: string(sig.Side),
		Components: sig.Components,
		Gates: model.GateFlags{
			MinScore:  sig.Strength >= floor,
			Structure: sig.Components.Structure >= 0.5,
			Flow:      sig.Components.CVD >= 0.35,
			Btc:       true,
			Spread:    sig.SpreadBps <= 10,
		},
		BtcRegime: sig.Extra.BtcRegime, IsCore: sig.IsCore, WillFire: sig.WillFire,
		HasOpenSlot: hasSlot,
	}
}

func weakestFromComponents(c model.ScoreComponents) string {
	type kv struct {
		k string
		v float64
	}
	parts := []kv{
		{"volume", c.Volume}, {"cvd", c.CVD}, {"structure", c.Structure},
		{"context", c.Context}, {"depth", c.Depth}, {"session", c.Session},
	}
	w := parts[0]
	for _, p := range parts[1:] {
		if p.v < w.v {
			w = p
		}
	}
	return w.k
}

type SignalsResponse struct {
	Universe  []model.ProSignal     `json:"universe"`
	Signals   []model.ProSignal     `json:"signals"`
	NearMiss  []model.ProSignal     `json:"nearMiss"`
	Session   model.SessionCockpit  `json:"session"`
	Floor     int                   `json:"floor"`
	Regime    model.RadarRegime     `json:"regime"`
	Heartbeat model.EngineHeartbeat `json:"heartbeat"`
	Narrative string                `json:"narrative"`
}

//encore:api public method=GET path=/signals
func (s *Service) Signals(ctx context.Context, h *AdminAuth) (*SignalsResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	out := s.rankSignals(ctx)
	hb := out.Heartbeat
	hb.BotState = string(s.rt.State())
	hb.MarketDataHealthy = s.rt.LastRank().Heartbeat.MarketDataHealthy
	if !hb.LastScanAt.IsZero() && time.Since(hb.LastScanAt) > 15*time.Second {
		hb.ScanStalled = true
	}
	if snap := s.rt.Risk.Get(); snap.KillSwitch {
		hb.BotState = "KILL_SWITCH"
	} else if snap.Paused && hb.BotState == "SCANNING" {
		hb.BotState = "PAUSED"
	}
	resp := &SignalsResponse{
		Universe:  out.Universe,
		Signals:   out.Signals,
		NearMiss:  out.NearMiss,
		Session:   out.Session,
		Floor:     out.Floor,
		Regime:    out.Regime,
		Heartbeat: hb,
		Narrative: out.Narrative,
	}
	if resp.Universe == nil {
		resp.Universe = []model.ProSignal{}
	}
	if resp.Signals == nil {
		resp.Signals = []model.ProSignal{}
	}
	if resp.NearMiss == nil {
		resp.NearMiss = []model.ProSignal{}
	}
	s.applySessionFlags(&resp.Session, out.Regime)
	return resp, nil
}

//encore:api public method=GET path=/signals/session
func (s *Service) SignalsSession(ctx context.Context, h *AdminAuth) (*model.SessionCockpit, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	out := s.rankSignals(ctx)
	sess := out.Session
	s.applySessionFlags(&sess, out.Regime)
	return &sess, nil
}

type FeedResponse struct {
	Events []model.SignalFeedEvent `json:"events"`
}

//encore:api public method=GET path=/signals/feed
func (s *Service) SignalsFeed(ctx context.Context, h *AdminAuth) (*FeedResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	events := s.rt.FeedEvents()
	if events == nil {
		events = []model.SignalFeedEvent{}
	}
	return &FeedResponse{Events: events}, nil
}

type PlaybookStatsResponse struct {
	Stats []model.PlaybookStat `json:"stats"`
}

//encore:api public method=GET path=/analytics/playbooks
func (s *Service) PlaybookStats(ctx context.Context, h *AdminAuth) (*PlaybookStatsResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	rows, err := db.Query(ctx, `
		SELECT COALESCE(NULLIF(entry_reason,''), 'UNKNOWN') AS pb,
		       COUNT(*)::int,
		       COALESCE(AVG(CASE WHEN net_pnl > 0 THEN 1.0 ELSE 0.0 END), 0),
		       COALESCE(AVG(r_multiple), 0),
		       COALESCE(SUM(net_pnl), 0)
		FROM trades WHERE exit_time IS NOT NULL
		GROUP BY 1 ORDER BY COUNT(*) DESC
	`)
	if err != nil {
		return &PlaybookStatsResponse{Stats: []model.PlaybookStat{}}, nil
	}
	defer rows.Close()
	var stats []model.PlaybookStat
	for rows.Next() {
		var st model.PlaybookStat
		if err := rows.Scan(&st.Playbook, &st.Trades, &st.WinRate, &st.AvgR, &st.NetPnL); err != nil {
			continue
		}
		stats = append(stats, st)
	}
	if stats == nil {
		stats = []model.PlaybookStat{}
	}
	return &PlaybookStatsResponse{Stats: stats}, nil
}

type ExecuteRequest struct {
	Symbol           string `json:"symbol"`
	Authorization    string `header:"Authorization"`
	XAegisAdminToken string `header:"X-Aegis-Admin-Token"`
}

type ExecuteResponse struct {
	OK      bool   `json:"ok"`
	Symbol  string `json:"symbol"`
	Message string `json:"message"`
}

//encore:api public method=POST path=/execute
func (s *Service) Execute(ctx context.Context, req *ExecuteRequest) (*ExecuteResponse, error) {
	if err := requireAdmin(req.Authorization, req.XAegisAdminToken); err != nil {
		return nil, err
	}
	if req == nil || req.Symbol == "" {
		return nil, &errs.Error{Code: errs.InvalidArgument, Message: "symbol required"}
	}
	if err := s.rt.ExecuteSignal(ctx, req.Symbol); err != nil {
		return nil, &errs.Error{Code: errs.FailedPrecondition, Message: err.Error()}
	}
	mode := "live"
	if paperModeEnabled() {
		mode = "paper"
	}
	return &ExecuteResponse{
		OK: true, Symbol: req.Symbol,
		Message: fmt.Sprintf("%s entry placed for %s", mode, req.Symbol),
	}, nil
}

type PositionLiveResponse struct {
	Verified    bool               `json:"verified"`
	HasPosition bool               `json:"hasPosition"`
	Position    model.PositionLive `json:"position"`
}

//encore:api public method=GET path=/position/live
func (s *Service) PositionLive(ctx context.Context, h *AdminAuth) (*PositionLiveResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	pos := s.rt.OpenPosition()
	// A local nil pointer is not proof that the account is flat.
	if pos == nil {
		if paperModeEnabled() {
			return &PositionLiveResponse{Verified: true, HasPosition: false}, nil
		}
		if s.rt.Execution == nil || s.rt.Execution.Client == nil || !s.rt.Execution.Client.HasCredentials() {
			return &PositionLiveResponse{Verified: false, HasPosition: false}, nil
		}
		risks, err := s.rt.Execution.Client.PositionRisk(ctx, "")
		if err != nil {
			return &PositionLiveResponse{Verified: false, HasPosition: false}, nil
		}
		for _, r := range risks {
			amount, e := strconv.ParseFloat(r.PositionAmt, 64)
			if e != nil || math.IsNaN(amount) || math.IsInf(amount, 0) {
				return nil, &errs.Error{Code: errs.Unavailable, Message: "Invalid exchange position amount"}
			}
			if amount != 0 {
				return nil, &errs.Error{Code: errs.FailedPrecondition, Message: "Exchange has a position not tracked locally"}
			}
		}
		return &PositionLiveResponse{Verified: true, HasPosition: false}, nil
	}
	live := config.Live.Get()
	st, _ := s.rt.Hub.Snapshot(pos.Symbol)
	mark := st.LastPrice
	qty := pos.Quantity
	if pos.RemainingQty > 0 {
		qty = pos.RemainingQty
	}
	upnl := s.consistentUnrealized(ctx)
	riskUSD := pos.RiskUSD
	if riskUSD <= 0 {
		riskUSD = live.RiskPerTradeUSD
	}
	rMult := 0.0
	if riskUSD > 0 {
		rMult = upnl / riskUSD
	}
	hold := int64(0)
	if pos.EntryTime > 0 {
		hold = (time.Now().UnixMilli() - pos.EntryTime) / 1000
	}
	guard := "active"
	if pos.Paper {
		guard = "paper"
	} else if !pos.HasStop {
		guard = "stop_missing"
	}
	liq := 0.0
	adlQ := 0
	adlVerified := false
	exchangeVerified := false
	protectionVerified := false
	leverage := 0
	marginType := ""
	if !pos.Paper && s.rt.Execution != nil && s.rt.Execution.Client != nil && s.rt.Execution.Client.HasCredentials() {
		if risks, err := s.rt.Execution.Client.PositionRisk(ctx, pos.Symbol); err == nil {
			nonzero := 0
			for _, r := range risks {
				amount, e := strconv.ParseFloat(r.PositionAmt, 64)
				if e != nil || math.IsNaN(amount) || math.IsInf(amount, 0) {
					return nil, &errs.Error{Code: errs.Unavailable, Message: "Invalid exchange position amount"}
				}
				if r.Symbol == pos.Symbol && amount != 0 {
					nonzero++
				}
			}
			if nonzero != 1 {
				return nil, &errs.Error{Code: errs.FailedPrecondition, Message: "Unexpected exchange position count"}
			}
			for _, r := range risks {
				if r.Symbol == pos.Symbol && ((pos.Side == model.SideLong && parseFloat(r.PositionAmt) > 0) || (pos.Side == model.SideShort && parseFloat(r.PositionAmt) < 0)) && math.Abs(math.Abs(parseFloat(r.PositionAmt))-qty) <= math.Max(qty*1e-8, 1e-10) {
					actualUPnL, e := strconv.ParseFloat(r.UnRealizedProfit, 64)
					actualMark, me := strconv.ParseFloat(r.MarkPrice, 64)
					if e != nil || me != nil || math.IsNaN(actualUPnL) || math.IsInf(actualUPnL, 0) || actualMark <= 0 || math.IsNaN(actualMark) || math.IsInf(actualMark, 0) {
						return nil, &errs.Error{Code: errs.Unavailable, Message: "Invalid exchange position metrics"}
					}
					exchangeVerified = true
					leverage = int(parseFloat(r.Leverage))
					marginType = strings.ToUpper(r.MarginType)
					upnl = actualUPnL
					liq = parseFloat(r.LiquidationPrice)
					if mp := parseFloat(r.MarkPrice); mp > 0 {
						mark = mp
					}
				}
			}
		}
	}
	if exchangeVerified && pos.HasStop && pos.StopOrderID > 0 {
		if orders, err := s.rt.Execution.Client.OpenOrdersAndAlgo(ctx, pos.Symbol); err == nil {
			for _, o := range orders {
				correctSide := (pos.Side == model.SideLong && o.Side == "SELL") || (pos.Side == model.SideShort && o.Side == "BUY")
				if o.OrderID == pos.StopOrderID && o.Symbol == pos.Symbol && o.Type == "STOP_MARKET" && correctSide && (o.ClosePosition || (o.ReduceOnly && parseFloat(o.OrigQty) >= qty)) && parseFloat(o.StopPrice) > 0 && math.Abs(parseFloat(o.StopPrice)-pos.StopPrice) <= math.Max(pos.StopPrice*1e-8, 1e-10) {
					protectionVerified = true
				}
			}
			if !protectionVerified {
				guard = "stop_missing"
			}
		}
	}
	if riskUSD > 0 {
		rMult = upnl / riskUSD
	}
	adl := s.adlStatus(ctx)
	if adl.Available {
		sideKey := "LONG"
		if pos.Side == model.SideShort {
			sideKey = "SHORT"
		}
		if q, ok := adl.Quantiles[pos.Symbol]; ok {
			if v, ok := q[sideKey]; ok {
				adlQ = v
				adlVerified = true
			} else if v, ok := q["BOTH"]; ok {
				adlQ = v
				adlVerified = true
			}
		}
	}
	maxHold := int64(config.CoreSwingMaxHoldHrs * 3600)
	if pos.MaxHoldHours > 0 {
		maxHold = int64(pos.MaxHoldHours * 3600)
	}
	thesis := pos.Playbook
	var rules []string
	if config.IsCoreSwingMode() {
		rules = []string{"hard_stop", "core_rr_tp", "core_time_stop"}
	} else {
		rules = []string{"hard_stop"}
		switch pos.ExitPhase {
		case "BREAKEVEN":
			rules = append(rules, "be_0.5r")
		case "PARTIAL_1":
			rules = append(rules, "partial_1r", "trail_armed")
		case "TRAILING":
			rules = append(rules, "atr_trail")
		default:
			if rMult >= 0.5 {
				rules = append(rules, "be_pending")
			}
		}
	}
	return &PositionLiveResponse{
		Verified: pos.Paper || exchangeVerified, HasPosition: true,
		Position: model.PositionLive{ExchangeVerified: exchangeVerified, ProtectionVerified: protectionVerified, ADLVerified: adlVerified, RiskUSD: pos.RiskUSD, MarginType: marginType,
			Symbol: pos.Symbol, Side: pos.Side, EntryPrice: pos.EntryPrice, MarkPrice: mark,
			Quantity: pos.Quantity, RemainingQty: qty, Leverage: leverage,
			StopPrice: pos.StopPrice, TakeProfitPrice: pos.TakeProfitPrice,
			UnrealizedPnL: upnl, RMultiple: rMult, HoldSec: hold,
			Playbook: pos.Playbook, StrengthAtEntry: pos.StrengthAtEntry,
			ExitPhase: pos.ExitPhase, PeakR: pos.PeakR, RulesArmed: rules,
			PartialPct: pos.PartialPct, GuardianStatus: guard, Paper: pos.Paper,
			LiquidationPrice: liq, ClientOrderID: pos.EntryClientOrderID,
			StopOrderID: pos.StopOrderID, TargetOrderID: pos.TPOrderID, TPOrderID: pos.TPOrderID,
			CurrentR: rMult, HeldSeconds: hold, MaxHoldSeconds: maxHold,
			ADLQuantile: adlQ, Thesis: thesis,
		},
	}, nil
}

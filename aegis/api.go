package aegis

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/guardian"
	"encore.app/model"
	"encore.app/strategy"
	"encore.dev/beta/errs"
)

func binanceParse(s string) float64 {
	return binanceex.ParseFloat(s)
}

func polarUniverseSize(s *Service) int {
	if config.IsPolarMode() {
		return len(config.PolarUniverse)
	}
	if s != nil && s.rt != nil && s.rt.Universe != nil {
		return len(s.rt.Universe.ActiveSymbols())
	}
	return 0
}

type AdminAuth struct {
	Authorization    string `header:"Authorization"`
	XAegisAdminToken string `header:"X-Aegis-Admin-Token"`
}

func (h *AdminAuth) readCheck() error {
	if h == nil {
		return CheckAdminToken(adminToken(), "", aegisEnv())
	}
	return CheckAdminToken(adminToken(), extractBearer(h.Authorization, h.XAegisAdminToken), aegisEnv())
}

func (h *AdminAuth) check() error {
	if h == nil {
		return requireAdmin("", "")
	}
	return requireAdmin(h.Authorization, h.XAegisAdminToken)
}

type StatusResponse struct {
	Status             string    `json:"status"`
	State              string    `json:"state"`
	TradingMode        string    `json:"tradingMode"`
	TradingEnabled     bool      `json:"tradingEnabled"`
	PaperMode          bool      `json:"paperMode"`
	Paused             bool      `json:"paused"`
	Armed              bool      `json:"armed"`
	UniverseSize       int       `json:"universeSize"`
	Testnet            bool      `json:"testnet"`
	Env                string    `json:"env"`
	Aggressive         bool      `json:"aggressive"`
	LiveExecutionWired bool      `json:"liveExecutionWired"`
	LiveOrderAttempts  uint64    `json:"liveOrderAttempts"`
	ADL                ADLStatus `json:"adl"`
}

type AccountHealthResponse struct {
	OK                    bool    `json:"ok"`
	TotalWalletBalance    float64 `json:"totalWalletBalance"`
	AvailableBalance      float64 `json:"availableBalance"`
	TotalUnrealizedProfit float64 `json:"totalUnrealizedProfit"`
	TotalMarginBalance    float64 `json:"totalMarginBalance"`
	RealizedPnL           float64 `json:"realizedPnl"`
	Commission            float64 `json:"commission"`
	Funding               float64 `json:"funding"`
	Transfers             float64 `json:"transfers"`
	Testnet               bool    `json:"testnet"`
	TradingEnabled        bool    `json:"tradingEnabled"`
	HasAPIKeys            bool    `json:"hasApiKeys"`
	Error                 string  `json:"error,omitempty"`
}

//encore:api public method=GET path=/account/health
func (s *Service) AccountHealth(ctx context.Context, h *AdminAuth) (*AccountHealthResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	out := &AccountHealthResponse{
		Testnet:        useTestnet(),
		TradingEnabled: tradingEnabled(),
		HasAPIKeys:     hasBinanceKeys(),
	}
	if paperModeEnabled() {
		live := config.Live.Get()
		net, _, _, _ := s.rt.Ledger.CumulativeNetPnL(ctx, "paper")
		out.OK = true
		out.HasAPIKeys = false
		out.TotalWalletBalance = live.ActiveCapitalUSD + net
		out.AvailableBalance = out.TotalWalletBalance
		return out, nil
	}
	if !out.HasAPIKeys {
		out.Error = "missing keys: set BinanceAPIKey and BinanceAPISecret in Encore Cloud secrets"
		return out, nil
	}
	if s.rt.Execution == nil || s.rt.Execution.Client == nil {
		out.Error = "binance execution client not initialized"
		return out, nil
	}
	buckets, err := s.rt.Execution.Client.LoadAccountBuckets(ctx, time.Now().Add(-30*24*time.Hour).UnixMilli())
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	out.OK = true
	out.TotalWalletBalance = buckets.WalletBalance
	out.AvailableBalance = buckets.AvailableMargin
	out.TotalUnrealizedProfit = buckets.UnrealizedPnL
	out.TotalMarginBalance = buckets.MarginBalance
	out.RealizedPnL = buckets.RealizedPnL
	out.Commission = buckets.Commission
	out.Funding = buckets.Funding
	out.Transfers = buckets.Transfers
	return out, nil
}

func (s *Service) botArmed() bool {
	snap := s.rt.Risk.Get()
	return (tradingEnabled() || paperModeEnabled()) && !snap.Paused && !snap.KillSwitch
}

//encore:api public method=GET path=/status
func (s *Service) Status(ctx context.Context, h *AdminAuth) (*StatusResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	snap := s.rt.Risk.Get()
	env := aegisEnv()
	if useTestnet() {
		env = "demo"
	}
	return &StatusResponse{
		Status: "ok", State: string(s.rt.State()),
		TradingMode:    polarTradingMode(),
		TradingEnabled: tradingEnabled(), PaperMode: paperModeEnabled(),
		Paused: snap.Paused, Armed: s.botArmed(),
		UniverseSize: polarUniverseSize(s),
		Testnet:      useTestnet(), Env: env,
		Aggressive:         config.IsCoreSwingAggressive(),
		LiveExecutionWired: s.rt.Execution != nil && s.rt.Execution.Client != nil,
		LiveOrderAttempts: func() uint64 {
			if s.rt.Execution == nil {
				return 0
			}
			return s.rt.Execution.LiveOrderAttempts()
		}(),
		ADL: s.adlStatus(ctx),
	}, nil
}

//encore:api public method=GET path=/dashboard/summary
func (s *Service) DashboardSummary(ctx context.Context, h *AdminAuth) (*model.DashboardSummary, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	live := config.Live.Get()
	now := time.Now().UTC()
	sum := &model.DashboardSummary{
		BotStatus:                string(s.rt.State()),
		ActiveCapitalUsd:         live.ActiveCapitalUSD,
		AllocatedStrategyCapital: live.ActiveCapitalUSD,
		KillSwitchActive:         s.rt.Risk.Get().KillSwitch,
		TradingEnabled:           tradingEnabled() || paperModeEnabled(),
		Testnet:                  useTestnet(),
		Env:                      aegisEnv(),
	}
	if useTestnet() {
		sum.Env = "demo"
	}

	if err := db.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM orders WHERE intent_state IN ('UNKNOWN','PENDING')), (SELECT COUNT(*) FROM positions WHERE UPPER(COALESCE(reconciliation_status,'')) = 'RECONCILING')`).Scan(&sum.UnresolvedOrders, &sum.ReconcilingPositions); err == nil {
		sum.SafetyVerified = true
	}
	ledgerMode := "live"
	if paperModeEnabled() && s.rt.PaperLedger() != nil {
		pl := s.rt.PaperLedger()
		today, week, _ := pl.RealizedSummary(now)
		cum, cumFees := pl.Cumulative()
		if dbNet, dbFees, dbFund, err := s.rt.Ledger.CumulativeNetPnL(ctx, "paper"); err == nil {
			cum = dbNet
			cumFees = dbFees
			sum.Ledger.FundingPaid = dbFund
		}
		sum.Mode = "paper"
		sum.AccountVerified = true
		sum.LedgerVerified = true
		sum.Ledger = model.PnLBucket{
			RealizedPnL: cum + cumFees, FeesPaid: cumFees, FundingPaid: sum.Ledger.FundingPaid,
			NetPnLAfterFees: cum, TodayPnL: today, WeeklyPnL: week,
		}
		sum.TodayPnL = today
		sum.WeeklyPnL = week
		sum.RealizedPnL = cum + cumFees
		sum.NetPnLAfterFees = cum
		sum.FeesPaid = cumFees
		sum.AccountBalance = live.ActiveCapitalUSD + cum
		sum.AvailableMargin = sum.AccountBalance
		sum.WalletBalance = sum.AccountBalance
		sum.Equity = &sum.AccountBalance
		sum.CurrentDrawdown = pl.MaxDrawdown()
		ledgerMode = "paper"
	} else {
		today, week, _, _ := s.rt.Ledger.RealizedPnLSummaryMode(ctx, "live")
		cum, cumFees, funding, _ := s.rt.Ledger.CumulativeNetPnL(ctx, "live")
		sum.Mode = "live"
		if useTestnet() {
			sum.Mode = "demo"
		}
		sum.Ledger = model.PnLBucket{
			RealizedPnL: cum + cumFees - funding, FeesPaid: cumFees, FundingPaid: funding,
			NetPnLAfterFees: cum, TodayPnL: today, WeeklyPnL: week,
		}
		sum.RealizedPnL = cum + cumFees - funding
		sum.NetPnLAfterFees = cum
		sum.TodayPnL = today
		sum.WeeklyPnL = week
		sum.FeesPaid = cumFees
		sum.FundingPaid = funding
		if s.rt.Execution != nil && s.rt.Execution.Client != nil {
			bctx, bcancel := context.WithTimeout(ctx, 4*time.Second)
			buckets, err := s.rt.Execution.Client.LoadAccountBuckets(bctx, time.Now().Add(-30*24*time.Hour).UnixMilli())
			bcancel()
			if err == nil {
				sum.Exchange = model.PnLBucket{
					RealizedPnL:     buckets.RealizedPnL,
					FeesPaid:        -buckets.Commission,
					FundingPaid:     buckets.Funding,
					NetPnLAfterFees: buckets.RealizedPnL + buckets.Commission + buckets.Funding,
					UnrealizedPnL:   buckets.UnrealizedPnL,
					WalletBalance:   buckets.WalletBalance,
				}
				sum.AccountVerified = true
				sum.IncomeVerified = true
				sum.Equity = &buckets.MarginBalance
				sum.OpenPnL = buckets.UnrealizedPnL
				sum.ExchangeWalletBalance = buckets.WalletBalance
				sum.WalletBalance = buckets.WalletBalance
				sum.AccountBalance = buckets.WalletBalance
				sum.AvailableMargin = buckets.AvailableMargin
				sum.DepositsTransfers = buckets.Transfers
			}
		}
		s.applyReconciliation(ctx, sum, ledgerMode)

		sum.CurrentDrawdown = s.maxDrawdown(ctx)
	}

	if sum.Mode == "paper" {
		sum.OpenPnL = s.consistentUnrealized(ctx)
	}
	sum.UnrealizedPnL = sum.OpenPnL

	if pos := s.rt.OpenPosition(); pos != nil {
		sum.HasOpenPosition = true
		sum.LastTradeSymbol = pos.Symbol
	} else {
		var lastSym sql.NullString
		q := `SELECT symbol FROM trades WHERE mode = $1 ORDER BY COALESCE(exit_time, entry_time) DESC LIMIT 1`
		if err := db.QueryRow(ctx, q, ledgerMode).Scan(&lastSym); err == nil && lastSym.Valid {
			sum.LastTradeSymbol = lastSym.String
		}
	}
	return sum, nil
}

func (s *Service) consistentUnrealized(ctx context.Context) float64 {
	if ctx == nil {
		ctx = context.Background()
	}
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	pos := s.rt.OpenPosition()
	if pos == nil {
		return 0
	}
	qty := pos.Quantity
	if pos.RemainingQty > 0 {
		qty = pos.RemainingQty
	}
	if !pos.Paper && s.rt.Execution != nil && s.rt.Execution.Client != nil && s.rt.Execution.Client.HasCredentials() {
		if risks, err := s.rt.Execution.Client.PositionRisk(ctx, pos.Symbol); err == nil {
			for _, r := range risks {
				if r.Symbol != pos.Symbol {
					continue
				}
				if v := parseFloat(r.UnRealizedProfit); v != 0 || parseFloat(r.PositionAmt) != 0 {
					return parseFloat(r.UnRealizedProfit)
				}
			}
		}
	}
	st, ok := s.rt.Hub.Snapshot(pos.Symbol)
	if ok && pos.EntryPrice > 0 {
		return unrealizedPnL(pos.Side, pos.EntryPrice, st.LastPrice, qty)
	}
	return 0
}

func parseFloat(s string) float64 {
	return binanceParse(s)
}

func unrealizedPnL(side model.Side, entry, current, qty float64) float64 {
	if qty <= 0 || current <= 0 {
		return 0
	}
	if side == model.SideLong {
		return (current - entry) * qty
	}
	return (entry - current) * qty
}

func (s *Service) maxDrawdown(ctx context.Context) float64 {
	rows, err := db.Query(ctx, `
		SELECT net_pnl FROM trades
		WHERE exit_time IS NOT NULL
		ORDER BY exit_time ASC
	`)
	if err != nil {
		return 0
	}
	defer rows.Close()
	var peak, maxDD float64
	var cum float64
	for rows.Next() {
		var pnl float64
		if err := rows.Scan(&pnl); err != nil {
			return 0
		}
		cum += pnl
		if cum > peak {
			peak = cum
		}
		dd := peak - cum
		if dd > maxDD {
			maxDD = dd
		}
	}
	return maxDD
}

type RadarResponse struct {
	Items  []model.SymbolSnapshot `json:"items"`
	Meta   model.RadarMeta        `json:"meta"`
	Regime model.RadarRegime      `json:"regime"`
}

//encore:api public method=GET path=/radar
func (s *Service) Radar(ctx context.Context, h *AdminAuth) (*RadarResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	live := config.Live.Get()
	out := s.rankSignals(ctx)
	floor := float64(out.Floor) / 100
	minScore := floor
	if minScore <= 0 {
		minScore = live.MinTradeScore
	}
	watchMin := minScore * 0.85
	aplus := minScore + 0.12
	if aplus > 1 {
		aplus = 0.92
	}

	riskSnap := s.rt.Risk.Get()
	armed := tradingEnabled() && !riskSnap.Paused && !riskSnap.KillSwitch
	openN := riskSnap.OpenPositions
	if openN == 0 && s.rt.OpenPosition() != nil {
		openN = 1
	}
	inPosSym := ""
	if p := s.rt.OpenPosition(); p != nil {
		inPosSym = p.Symbol
	}

	var items []model.SymbolSnapshot
	for _, sig := range out.Universe {
		items = append(items, proSignalToSnapshot(sig, out.Floor, openN, live.MaxOpenPositions, inPosSym))
	}
	s.radar.applyDeltas(items)
	if items == nil {
		items = []model.SymbolSnapshot{}
	}
	regime := out.Regime
	regime.WatchCount = 0
	regime.SkipCount = 0
	meta := model.RadarMeta{
		MinTradeScore: minScore, WatchMinScore: watchMin, APlusTradeScore: aplus,
		Armed: armed, TradingEnabled: tradingEnabled(), Paused: riskSnap.Paused,
		KillSwitch: riskSnap.KillSwitch, TradesToday: riskSnap.TradesToday,
		MaxTradesPerDay: config.EffectiveMaxTradesPerDay(time.Now().UTC()), OpenPositions: openN,
		MaxOpenPositions: live.MaxOpenPositions, TodayPnL: riskSnap.DailyPnL,
		DailyHardStopUsd: live.DailyHardStopUSD,
	}
	return &RadarResponse{Items: items, Meta: meta, Regime: regime}, nil
}

func isCoreSymbol(sym string) bool {
	for _, c := range config.AlwaysInclude {
		if c == sym {
			return true
		}
	}
	return false
}

func sortRadarActionability(items []model.SymbolSnapshot) {
	priority := map[string]int{"trade": 0, "watch": 1, "skip": 2}
	sort.Slice(items, func(i, j int) bool {
		pi, pj := priority[items[i].Decision], priority[items[j].Decision]
		if pi != pj {
			return pi < pj
		}
		if items[i].GapToTrade != items[j].GapToTrade {
			return items[i].GapToTrade < items[j].GapToTrade
		}
		return items[i].TradeScore > items[j].TradeScore
	})
}

func radarDecision(res strategy.Result, minScore float64) string {
	if res.Decision == "trade" {
		return "trade"
	}
	if res.TradeScore >= minScore*0.85 {
		return "watch"
	}
	return "skip"
}

func oiFundingContext(cgScore float64) string {
	if cgScore > 0.3 {
		return "supportive"
	}
	if cgScore < -0.3 {
		return "crowded"
	}
	return "neutral"
}

type OpenPositionsResponse struct {
	Positions []model.OpenPositionView `json:"positions"`
	Verified  bool                     `json:"verified"`
}

//encore:api public method=GET path=/positions/open
func (s *Service) OpenPositions(ctx context.Context, h *AdminAuth) (*OpenPositionsResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	pos := s.rt.OpenPosition()
	if pos == nil {
		if paperModeEnabled() {
			return &OpenPositionsResponse{Positions: []model.OpenPositionView{}, Verified: true}, nil
		}
		if s.rt.Execution == nil || s.rt.Execution.Client == nil || !s.rt.Execution.Client.HasCredentials() {
			return &OpenPositionsResponse{Positions: []model.OpenPositionView{}, Verified: false}, nil
		}
		risks, err := s.rt.Execution.Client.PositionRisk(ctx, "")
		if err != nil {
			return &OpenPositionsResponse{Positions: []model.OpenPositionView{}, Verified: false}, nil
		}
		out := make([]model.OpenPositionView, 0)
		for _, r := range risks {
			amt := parseFloat(r.PositionAmt)
			if amt == 0 {
				continue
			}
			side := model.SideLong
			if amt < 0 {
				side = model.SideShort
			}
			out = append(out, model.OpenPositionView{
				Symbol: r.Symbol, Side: side, EntryPrice: parseFloat(r.EntryPrice),
				CurrentPrice: parseFloat(r.MarkPrice), Quantity: math.Abs(amt),
				UnrealizedPnL: parseFloat(r.UnRealizedProfit), GuardianStatus: "untracked",
				Verified: true, ExchangeVerified: true,
			})
		}
		return &OpenPositionsResponse{Positions: out, Verified: true}, nil
	}
	live := config.Live.Get()
	st, _ := s.rt.Hub.Snapshot(pos.Symbol)
	upnl := s.consistentUnrealized(ctx)
	rMult := 0.0
	riskUSD := pos.RiskUSD
	if riskUSD <= 0 {
		riskUSD = live.RiskPerTradeUSD
	}
	if riskUSD > 0 {
		rMult = upnl / riskUSD
	}
	secs := int64(0)
	if pos.EntryTime > 0 {
		secs = (time.Now().UnixMilli() - pos.EntryTime) / 1000
	}
	guard := "active"
	if !pos.HasStop {
		guard = "stop_missing"
	}
	verified := pos.Paper
	exchangeVerified := pos.Paper
	protectionVerified := pos.Paper
	fees := pos.Fees
	qty := pos.Quantity
	if pos.RemainingQty > 0 {
		qty = pos.RemainingQty
	}
	if !pos.Paper && s.rt.Execution != nil && s.rt.Execution.Client != nil && s.rt.Execution.Client.HasCredentials() {
		client := s.rt.Execution.Client
		if risks, err := client.PositionRisk(ctx, pos.Symbol); err == nil {
			for _, r := range risks {
				if r.Symbol == pos.Symbol && parseFloat(r.PositionAmt) != 0 {
					exchangeVerified = true
					verified = true
					if mp := parseFloat(r.MarkPrice); mp > 0 {
						st.LastPrice = mp
					}
					upnl = parseFloat(r.UnRealizedProfit)
				}
			}
		} else {
			guard = "unverified"
		}
		if exchangeVerified {
			if orders, err := client.OpenOrdersAndAlgo(ctx, pos.Symbol); err == nil {
				protectionVerified = openPositionProtected(orders, pos, qty)
				if !protectionVerified {
					guard = "stop_missing"
				}
			}
		}
		if fees <= 0 && pos.EntryOrderID > 0 {
			if fee, ok := entryFeesFromExchange(ctx, client, pos.Symbol, pos.EntryOrderID); ok {
				fees = fee
			}
		}
	}
	if riskUSD > 0 {
		rMult = upnl / riskUSD
	}
	return &OpenPositionsResponse{Verified: verified, Positions: []model.OpenPositionView{{
		Symbol: pos.Symbol, Side: pos.Side, EntryPrice: pos.EntryPrice,
		CurrentPrice: st.LastPrice, Quantity: pos.Quantity, Leverage: live.MaxLeverage,
		StopPrice: pos.StopPrice, TakeProfitPrice: pos.TakeProfitPrice,
		UnrealizedPnL: upnl, FeesSoFar: fees, RMultiple: rMult, TimeInTradeSec: secs, GuardianStatus: guard,
		Verified: verified, ExchangeVerified: exchangeVerified, ProtectionVerified: protectionVerified,
	}}}, nil
}

func openPositionProtected(orders []binanceex.OrderResponse, pos *guardian.InternalPosition, qty float64) bool {
	if pos == nil || !pos.HasStop || pos.StopOrderID <= 0 {
		return false
	}
	for _, o := range orders {
		correctSide := (pos.Side == model.SideLong && o.Side == "SELL") || (pos.Side == model.SideShort && o.Side == "BUY")
		if o.OrderID == pos.StopOrderID && o.Symbol == pos.Symbol && (o.Type == "STOP_MARKET" || o.Type == "STOP") && correctSide && (o.ClosePosition || (o.ReduceOnly && parseFloat(o.OrigQty) >= qty)) && parseFloat(o.StopPrice) > 0 && math.Abs(parseFloat(o.StopPrice)-pos.StopPrice) <= math.Max(pos.StopPrice*1e-8, 1e-10) {
			return true
		}
	}
	return false
}

func entryFeesFromExchange(ctx context.Context, client *binanceex.Client, symbol string, orderID int64) (float64, bool) {
	if client == nil || symbol == "" || orderID <= 0 {
		return 0, false
	}
	rows, err := client.UserTrades(ctx, symbol, orderID)
	if err != nil || len(rows) == 0 {
		return 0, false
	}
	fees := 0.0
	for _, tr := range rows {
		fees += math.Abs(binanceParse(tr.Commission))
	}
	return fees, true
}

type ClosedTrade struct {
	ID          int64      `json:"id"`
	Symbol      string     `json:"symbol"`
	Side        string     `json:"side"`
	EntryTime   time.Time  `json:"entryTime"`
	ExitTime    *time.Time `json:"exitTime"`
	EntryPrice  float64    `json:"entryPrice"`
	ExitPrice   *float64   `json:"exitPrice"`
	Quantity    float64    `json:"quantity"`
	GrossPnL    float64    `json:"grossPnl"`
	Fees        float64    `json:"fees"`
	Funding     float64    `json:"funding"`
	NetPnL      float64    `json:"netPnl"`
	RMultiple   float64    `json:"rMultiple"`
	ExitReason  string     `json:"exitReason"`
	TradeScore  float64    `json:"tradeScore"`
	Session     *string    `json:"session"`
	MistakeTag  *string    `json:"mistakeTag"`
	Playbook    string     `json:"playbook"`
	Mode        string     `json:"mode"`
	HoldSeconds int64      `json:"holdSeconds"`
	Slippage    *float64   `json:"slippage,omitempty"`
	Cohort      string     `json:"cohort"`
	Environment string     `json:"environment"`
}

type ClosedTradesQuery struct {
	Authorization    string `header:"Authorization"`
	XAegisAdminToken string `header:"X-Aegis-Admin-Token"`
	Mode             string `query:"mode"`
	Limit            int    `query:"limit"`
	Offset           int    `query:"offset"`
}

type TradesResponse struct {
	Trades []ClosedTrade `json:"trades"`
	Total  int           `json:"total"`
	Limit  int           `json:"limit"`
	Offset int           `json:"offset"`
}

//encore:api public method=GET path=/trades/closed
func (s *Service) ClosedTrades(ctx context.Context, q *ClosedTradesQuery) (*TradesResponse, error) {
	if q == nil {
		return nil, &errs.Error{Code: errs.Unauthenticated, Message: "operator auth required"}
	}
	if err := CheckAdminToken(adminToken(), extractBearer(q.Authorization, q.XAegisAdminToken), aegisEnv()); err != nil {
		return nil, err
	}
	mode := "live"
	if paperModeEnabled() {
		mode = "paper"
	}
	if q != nil && strings.TrimSpace(q.Mode) != "" {
		mode = strings.ToLower(strings.TrimSpace(q.Mode))
	}
	limit := 100
	offset := 0
	if q != nil && q.Limit > 0 && q.Limit <= 500 {
		limit = q.Limit
	}
	if q != nil && q.Offset > 0 {
		offset = q.Offset
	}
	if paperModeEnabled() && s.rt.PaperLedger() != nil && mode == "paper" {
		raw := s.rt.PaperLedger().ClosedTrades()
		trades := make([]ClosedTrade, 0, len(raw))
		for _, t := range raw {
			exitPx := t.ExitPrice
			hold := int64(0)
			if !t.ExitTime.IsZero() && !t.EntryTime.IsZero() {
				hold = int64(t.ExitTime.Sub(t.EntryTime).Seconds())
			}
			trades = append(trades, ClosedTrade{
				ID: t.ID, Symbol: t.Symbol, Side: string(t.Side),
				EntryTime: t.EntryTime, ExitTime: &t.ExitTime,
				EntryPrice: t.EntryPrice, ExitPrice: &exitPx,
				Quantity: t.Quantity, GrossPnL: t.GrossPnL, Fees: t.Fees,
				NetPnL: t.NetPnL, RMultiple: t.RMultiple, ExitReason: t.ExitReason,
				TradeScore: 1, Session: &t.Session, Playbook: t.Playbook,
				Mode: "paper", HoldSeconds: hold, Cohort: config.CohortForSymbol(t.Symbol),
			})
		}
		return &TradesResponse{Trades: trades, Total: len(trades), Limit: limit, Offset: offset}, nil
	}
	envFilter := ""
	if mode == "demo" {
		envFilter = "demo"
		mode = "live"
	} else if mode == "live" || mode == "real" {
		envFilter = "live"
		mode = "live"
	}
	var total int
	_ = db.QueryRow(ctx, `
		SELECT COUNT(*) FROM trades t
		WHERE t.exit_time IS NOT NULL AND t.mode = $1 AND COALESCE(t.reconciliation_status, '') IN ('verified','VERIFIED')
			AND ($2 = '' OR COALESCE(t.environment,'') = $2 OR ($2 = 'demo' AND COALESCE(t.environment,'') = '') OR ($2 = 'unscoped' AND COALESCE(t.environment,'') = ''))
	`, mode, envFilter).Scan(&total)
	rows, err := db.Query(ctx, `
		SELECT t.id, t.symbol, t.side, t.entry_time, t.exit_time, t.entry_price, t.exit_price,
			t.quantity, t.gross_pnl, t.fees, t.funding, t.net_pnl, t.r_multiple,
			t.exit_reason, t.trade_score, t.session, COALESCE(t.entry_reason,''), t.mode,
			o.price, COALESCE(o.avg_price, t.entry_price), COALESCE(t.environment,''), COALESCE(t.cohort,'')
		FROM trades t
		LEFT JOIN orders o ON o.id = t.entry_order_id
		WHERE t.exit_time IS NOT NULL AND t.mode = $1 AND COALESCE(t.reconciliation_status, '') IN ('verified','VERIFIED')
			AND ($2 = '' OR COALESCE(t.environment,'') = $2 OR ($2 = 'demo' AND COALESCE(t.environment,'') = '') OR ($2 = 'unscoped' AND COALESCE(t.environment,'') = ''))
		ORDER BY t.exit_time DESC LIMIT $3 OFFSET $4
	`, mode, envFilter, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	trades := make([]ClosedTrade, 0)
	for rows.Next() {
		var t ClosedTrade
		var planned, filled sql.NullFloat64
		var storedCohort string
		if err := rows.Scan(&t.ID, &t.Symbol, &t.Side, &t.EntryTime, &t.ExitTime,
			&t.EntryPrice, &t.ExitPrice, &t.Quantity, &t.GrossPnL, &t.Fees, &t.Funding,
			&t.NetPnL, &t.RMultiple, &t.ExitReason, &t.TradeScore, &t.Session, &t.Playbook, &t.Mode,
			&planned, &filled, &t.Environment, &storedCohort); err != nil {
			return nil, err
		}
		if t.ExitTime != nil && !t.EntryTime.IsZero() {
			t.HoldSeconds = int64(t.ExitTime.Sub(t.EntryTime).Seconds())
		}
		if planned.Valid && planned.Float64 > 0 && filled.Valid && filled.Float64 > 0 && t.Quantity > 0 {
			slip := math.Abs(filled.Float64-planned.Float64) * t.Quantity
			t.Slippage = &slip
		}
		if storedCohort != "" {
			t.Cohort = storedCohort
		} else {
			t.Cohort = ""
		}
		if t.Environment == "demo" {
			t.Mode = "demo"
		} else if t.Environment == "" && t.Mode == "live" {
			t.Mode = "unscoped"
		}
		trades = append(trades, t)
	}
	return &TradesResponse{Trades: trades, Total: total, Limit: limit, Offset: offset}, nil
}

type PnLPoint struct {
	Period string  `json:"period"`
	NetPnL float64 `json:"netPnl"`
}

type PnLPointResponse struct {
	Points []PnLPoint `json:"points"`
}

//encore:api public method=GET path=/pnl/daily
func (s *Service) PnLDaily(ctx context.Context, h *AdminAuth) (*PnLPointResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	return s.pnlSeries(ctx, "day")
}

//encore:api public method=GET path=/pnl/weekly
func (s *Service) PnLWeekly(ctx context.Context, h *AdminAuth) (*PnLPointResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	return s.pnlSeries(ctx, "week")
}

func (s *Service) pnlSeries(ctx context.Context, grain string) (*PnLPointResponse, error) {
	rows, err := db.Query(ctx, `
		SELECT date_trunc($1, exit_time AT TIME ZONE 'UTC')::text, COALESCE(SUM(net_pnl),0)
		FROM trades WHERE exit_time IS NOT NULL
		GROUP BY 1 ORDER BY 1 DESC LIMIT 30
	`, grain)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := make([]PnLPoint, 0)
	for rows.Next() {
		var p PnLPoint
		if err := rows.Scan(&p.Period, &p.NetPnL); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return &PnLPointResponse{Points: points}, nil
}

type RiskEvent struct {
	ID          int64     `json:"id"`
	Timestamp   time.Time `json:"timestamp"`
	Severity    string    `json:"severity"`
	Type        string    `json:"type"`
	Symbol      *string   `json:"symbol"`
	Message     string    `json:"message"`
	ActionTaken *string   `json:"actionTaken"`
	Resolved    bool      `json:"resolved"`
	Count       int       `json:"count"`
	Title       string    `json:"title"`
}

type RiskEventsQuery struct {
	Authorization    string `header:"Authorization"`
	XAegisAdminToken string `header:"X-Aegis-Admin-Token"`
	Limit            int    `query:"limit"`
	Offset           int    `query:"offset"`
}

type RiskEventsResponse struct {
	Events []RiskEvent `json:"events"`
	Total  int         `json:"total"`
	Limit  int         `json:"limit"`
	Offset int         `json:"offset"`
}

//encore:api public method=GET path=/risk-events
func (s *Service) RiskEvents(ctx context.Context, q *RiskEventsQuery) (*RiskEventsResponse, error) {
	if q == nil {
		return nil, &errs.Error{Code: errs.Unauthenticated, Message: "operator auth required"}
	}
	if err := CheckAdminToken(adminToken(), extractBearer(q.Authorization, q.XAegisAdminToken), aegisEnv()); err != nil {
		return nil, err
	}
	limit := 100
	offset := 0
	if q.Limit > 0 && q.Limit <= 500 {
		limit = q.Limit
	}
	if q.Offset > 0 {
		offset = q.Offset
	}
	var total int
	_ = db.QueryRow(ctx, `SELECT COUNT(*) FROM risk_events`).Scan(&total)
	rows, err := db.Query(ctx, `
		SELECT id, timestamp, severity, type, symbol, message, action_taken, resolved
		FROM risk_events ORDER BY resolved ASC NULLS FIRST, created_at DESC LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	raw := make([]RiskEvent, 0)
	for rows.Next() {
		var e RiskEvent
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.Severity, &e.Type, &e.Symbol,
			&e.Message, &e.ActionTaken, &e.Resolved); err != nil {
			return nil, err
		}
		e.Message = binanceex.RedactSecrets(e.Message)
		e.Title = alertTitle(e)
		e.Count = 1
		raw = append(raw, e)
	}
	return &RiskEventsResponse{Events: groupRiskEvents(raw), Total: total, Limit: limit, Offset: offset}, nil
}

func alertTitle(e RiskEvent) string {
	action := ""
	if e.ActionTaken != nil {
		action = *e.ActionTaken
	}
	switch {
	case e.Type == "guardian" && action == "emergency_close":
		return "Guardian emergency close"
	case e.Type == "guardian" && action == "reconcile_close":
		return "Guardian reconciled a flat exchange position"
	case e.Type == "guardian" && strings.Contains(e.Message, "missing_exchange_stop"):
		return "Guardian found a missing exchange stop"
	case e.Type == "guardian":
		return "Guardian safety check failed: " + e.Message
	case e.Type == "stop_failed":
		return "Protective stop could not be placed"
	case e.Type == "tp_failed":
		return "Profit-target order could not be placed"
	case e.Type == "state_mismatch":
		return "Saved position and exchange position disagree"
	default:
		if e.Type != "" {
			return e.Type
		}
		return e.Message
	}
}

func groupRiskEvents(in []RiskEvent) []RiskEvent {
	type key struct {
		typ, msg, action, sym string
		resolved              bool
	}
	order := make([]key, 0)
	grouped := map[key]RiskEvent{}
	for _, e := range in {
		sym := ""
		if e.Symbol != nil {
			sym = *e.Symbol
		}
		act := ""
		if e.ActionTaken != nil {
			act = *e.ActionTaken
		}
		k := key{typ: e.Type, msg: e.Message, action: act, sym: sym, resolved: e.Resolved}
		if prev, ok := grouped[k]; ok {
			prev.Count++
			if e.Timestamp.After(prev.Timestamp) {
				prev.Timestamp = e.Timestamp
				prev.ID = e.ID
			}
			grouped[k] = prev
			continue
		}
		grouped[k] = e
		order = append(order, k)
	}
	out := make([]RiskEvent, 0, len(order))
	for _, k := range order {
		out = append(out, grouped[k])
	}
	return out
}

type StrategyTruthResponse struct {
	WinRate              float64 `json:"winRate"`
	AvgWin               float64 `json:"avgWin"`
	AvgLoss              float64 `json:"avgLoss"`
	ProfitFactor         float64 `json:"profitFactor"`
	ExpectancyPerTrade   float64 `json:"expectancyPerTrade"`
	ExpectancyAfterFees  float64 `json:"expectancyAfterFees"`
	MaxDrawdown          float64 `json:"maxDrawdown"`
	FeesPctOfGrossProfit float64 `json:"feesPctOfGrossProfit"`
	BestSymbol           string  `json:"bestSymbol"`
	WorstSymbol          string  `json:"worstSymbol"`
	BestSession          string  `json:"bestSession"`
	WorstSession         string  `json:"worstSession"`
	LongPnL              float64 `json:"longPnl"`
	ShortPnL             float64 `json:"shortPnl"`
	PostOnlyFillRate     float64 `json:"postOnlyFillRate"`
	MissedTradeCount     int     `json:"missedTradeCount"`
	StopMissingIncidents int     `json:"stopMissingIncidents"`
	StateMismatchCount   int     `json:"stateMismatchCount"`
	ClosedTradeCount     int     `json:"closedTradeCount"`
}

//encore:api public method=GET path=/dashboard/strategy-truth
func (s *Service) GetStrategyTruth(ctx context.Context, h *AdminAuth) (*StrategyTruthResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	out := &StrategyTruthResponse{}
	if paperModeEnabled() && s.rt.PaperLedger() != nil {
		wins, total, avgWin, avgLoss, sumWin, sumLossAbs, expectancy, maxDD := s.rt.PaperLedger().StrategyTruth()
		out.ClosedTradeCount = total
		out.MaxDrawdown = maxDD
		if total > 0 {
			out.WinRate = float64(wins) / float64(total)
		}
		out.AvgWin = avgWin
		out.AvgLoss = avgLoss
		if sumLossAbs > 0 {
			out.ProfitFactor = sumWin / sumLossAbs
		}
		out.ExpectancyPerTrade = expectancy
		out.ExpectancyAfterFees = expectancy
		return out, nil
	}
	_ = db.QueryRow(ctx, `SELECT COUNT(*) FROM missed_trades`).Scan(&out.MissedTradeCount)
	_ = db.QueryRow(ctx, `
		SELECT COUNT(*) FROM risk_events
		WHERE type ILIKE '%stop%' OR message ILIKE '%stop%'
	`).Scan(&out.StopMissingIncidents)
	_ = db.QueryRow(ctx, `
		SELECT COUNT(*) FROM risk_events WHERE type = 'state_mismatch'
	`).Scan(&out.StateMismatchCount)

	var wins, total int
	var avgWin, avgLoss, sumWin, sumLossAbs, grossProfit, totalFees, expectancy float64
	_ = db.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE net_pnl > 0),
			COUNT(*),
			COALESCE(AVG(net_pnl) FILTER (WHERE net_pnl > 0), 0),
			COALESCE(AVG(net_pnl) FILTER (WHERE net_pnl <= 0), 0),
			COALESCE(SUM(net_pnl) FILTER (WHERE net_pnl > 0), 0),
			COALESCE(SUM(ABS(net_pnl)) FILTER (WHERE net_pnl < 0), 0),
			COALESCE(SUM(gross_pnl) FILTER (WHERE gross_pnl > 0), 0),
			COALESCE(SUM(fees), 0),
			COALESCE(AVG(net_pnl), 0)
		FROM trades WHERE exit_time IS NOT NULL
	`).Scan(&wins, &total, &avgWin, &avgLoss, &sumWin, &sumLossAbs, &grossProfit, &totalFees, &expectancy)

	out.ClosedTradeCount = total
	if total > 0 {
		out.WinRate = float64(wins) / float64(total)
	}
	out.AvgWin = avgWin
	out.AvgLoss = avgLoss
	if sumLossAbs > 0 {
		out.ProfitFactor = sumWin / sumLossAbs
	}
	out.ExpectancyPerTrade = expectancy
	out.ExpectancyAfterFees = expectancy
	out.MaxDrawdown = s.maxDrawdown(ctx)
	if grossProfit > 0 {
		out.FeesPctOfGrossProfit = totalFees / grossProfit * 100
	}

	_ = db.QueryRow(ctx, `
		SELECT symbol FROM trades WHERE exit_time IS NOT NULL
		GROUP BY symbol ORDER BY SUM(net_pnl) DESC LIMIT 1
	`).Scan(&out.BestSymbol)
	_ = db.QueryRow(ctx, `
		SELECT symbol FROM trades WHERE exit_time IS NOT NULL
		GROUP BY symbol ORDER BY SUM(net_pnl) ASC LIMIT 1
	`).Scan(&out.WorstSymbol)
	_ = db.QueryRow(ctx, `
		SELECT session FROM trades WHERE exit_time IS NOT NULL AND session IS NOT NULL
		GROUP BY session ORDER BY SUM(net_pnl) DESC LIMIT 1
	`).Scan(&out.BestSession)
	_ = db.QueryRow(ctx, `
		SELECT session FROM trades WHERE exit_time IS NOT NULL AND session IS NOT NULL
		GROUP BY session ORDER BY SUM(net_pnl) ASC LIMIT 1
	`).Scan(&out.WorstSession)
	_ = db.QueryRow(ctx, `
		SELECT COALESCE(SUM(net_pnl), 0) FROM trades
		WHERE exit_time IS NOT NULL AND side = 'LONG'
	`).Scan(&out.LongPnL)
	_ = db.QueryRow(ctx, `
		SELECT COALESCE(SUM(net_pnl), 0) FROM trades
		WHERE exit_time IS NOT NULL AND side = 'SHORT'
	`).Scan(&out.ShortPnL)

	var postOnly, allOrders int
	_ = db.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE order_type ILIKE '%limit%'`).Scan(&allOrders)
	_ = db.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE status = 'FILLED' AND order_type ILIKE '%limit%'`).Scan(&postOnly)
	if allOrders > 0 {
		out.PostOnlyFillRate = float64(postOnly) / float64(allOrders)
	}
	if math.IsNaN(out.ProfitFactor) {
		out.ProfitFactor = 0
	}
	return out, nil
}

type ConfigResponse struct {
	AccountCapitalUsd   float64 `json:"accountCapitalUsd"`
	ActiveCapitalUsd    float64 `json:"activeCapitalUsd"`
	MaxLeverage         int     `json:"maxLeverage"`
	RiskPerTradeUsd     float64 `json:"riskPerTradeUsd"`
	MaxOpenPositions    int     `json:"maxOpenPositions"`
	MaxTradesPerDay     int     `json:"maxTradesPerDay"`
	DailyHardStopUsd    float64 `json:"dailyHardStopUsd"`
	WeeklyHardStopUsd   float64 `json:"weeklyHardStopUsd"`
	MinTradeScore       float64 `json:"minTradeScore"`
	DailyTradeCapActive bool    `json:"dailyTradeCapActive"`
	DemoSoakUntil       string  `json:"demoSoakUntil,omitempty"`
	TradingMode         string  `json:"tradingMode"`
	Testnet             bool    `json:"testnet"`
	ConfiguredMaxTrades int     `json:"configuredMaxTradesPerDay"`
}

//encore:api public method=GET path=/config/current
func (s *Service) CurrentConfig(ctx context.Context, h *AdminAuth) (*ConfigResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	_ = ctx
	live := config.Live.Get()
	now := time.Now().UTC()
	effective := config.EffectiveMaxTradesPerDay(now)
	c := ConfigResponse{
		AccountCapitalUsd:   live.AccountCapitalUSD,
		ActiveCapitalUsd:    live.ActiveCapitalUSD,
		MaxLeverage:         live.MaxLeverage,
		RiskPerTradeUsd:     live.RiskPerTradeUSD,
		MaxOpenPositions:    live.MaxOpenPositions,
		MaxTradesPerDay:     effective,
		DailyHardStopUsd:    live.DailyHardStopUSD,
		WeeklyHardStopUsd:   live.WeeklyHardStopUSD,
		MinTradeScore:       live.MinTradeScore,
		DailyTradeCapActive: effective > 0,
		TradingMode:         polarTradingMode(),
		Testnet:             useTestnet(),
		ConfiguredMaxTrades: live.MaxTradesPerDay,
	}
	if useTestnet() {
		c.DemoSoakUntil = config.DemoDailyCapRemovedUntil.Format(time.RFC3339)
	}
	return &c, nil
}

type configAuditPayload struct {
	ActiveCapitalUsd  *float64 `json:"activeCapitalUsd,omitempty"`
	RiskPerTradeUsd   *float64 `json:"riskPerTradeUsd,omitempty"`
	MinTradeScore     *float64 `json:"minTradeScore,omitempty"`
	MaxTradesPerDay   *int     `json:"maxTradesPerDay,omitempty"`
	DailyHardStopUsd  *float64 `json:"dailyHardStopUsd,omitempty"`
	WeeklyHardStopUsd *float64 `json:"weeklyHardStopUsd,omitempty"`
	MaxLeverage       *int     `json:"maxLeverage,omitempty"`
	MarginType        *string  `json:"marginType,omitempty"`
}

func redactConfigAudit(req *UpdateConfigRequest) configAuditPayload {
	if req == nil {
		return configAuditPayload{}
	}
	return configAuditPayload{
		ActiveCapitalUsd:  req.ActiveCapitalUsd,
		RiskPerTradeUsd:   req.RiskPerTradeUsd,
		MinTradeScore:     req.MinTradeScore,
		MaxTradesPerDay:   req.MaxTradesPerDay,
		DailyHardStopUsd:  req.DailyHardStopUsd,
		WeeklyHardStopUsd: req.WeeklyHardStopUsd,
		MaxLeverage:       req.MaxLeverage,
		MarginType:        req.MarginType,
	}
}

type ConfigAuditResponse struct {
	Payload json.RawMessage `json:"payload"`
}

//encore:api public method=GET path=/config/audit
func (s *Service) ConfigAudit(ctx context.Context, h *AdminAuth) (*ConfigAuditResponse, error) {
	if err := h.readCheck(); err != nil {
		return nil, err
	}
	var raw []byte
	err := db.QueryRow(ctx, `SELECT payload FROM config_versions ORDER BY id DESC LIMIT 1`).Scan(&raw)
	if err != nil {
		return nil, err
	}
	return &ConfigAuditResponse{Payload: raw}, nil
}

type UpdateConfigRequest struct {
	ActiveCapitalUsd  *float64 `json:"activeCapitalUsd,omitempty"`
	RiskPerTradeUsd   *float64 `json:"riskPerTradeUsd,omitempty"`
	MinTradeScore     *float64 `json:"minTradeScore,omitempty"`
	MaxTradesPerDay   *int     `json:"maxTradesPerDay,omitempty"`
	DailyHardStopUsd  *float64 `json:"dailyHardStopUsd,omitempty"`
	WeeklyHardStopUsd *float64 `json:"weeklyHardStopUsd,omitempty"`
	MaxLeverage       *int     `json:"maxLeverage,omitempty"`
	MarginType        *string  `json:"marginType,omitempty"`
	Authorization     string   `header:"Authorization"`
	XAegisAdminToken  string   `header:"X-Aegis-Admin-Token"`
}

//encore:api public method=POST path=/config/update
func (s *Service) UpdateConfig(ctx context.Context, req *UpdateConfigRequest) (*ConfigResponse, error) {
	if req == nil {
		return nil, &errs.Error{Code: errs.InvalidArgument, Message: "config required"}
	}
	if err := requireAdmin(req.Authorization, req.XAegisAdminToken); err != nil {
		return nil, err
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if req.ActiveCapitalUsd != nil {
		if *req.ActiveCapitalUsd <= 0 {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "activeCapitalUsd must be > 0"}
		}
		if _, err := tx.Exec(ctx, `UPDATE bot_config SET active_capital_usd = $1, updated_at = NOW() WHERE id = 'default'`, *req.ActiveCapitalUsd); err != nil {
			return nil, err
		}
	}
	if req.RiskPerTradeUsd != nil {
		if *req.RiskPerTradeUsd <= 0 {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "riskPerTradeUsd must be > 0"}
		}
		if _, err := tx.Exec(ctx, `UPDATE bot_config SET risk_per_trade_usd = $1, updated_at = NOW() WHERE id = 'default'`, *req.RiskPerTradeUsd); err != nil {
			return nil, err
		}
	}
	if req.MinTradeScore != nil {
		v := *req.MinTradeScore
		if v > 1 {
			v = v / 100 // allow UI to send 78 meaning 0.78
		}
		if v < 0 {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "minTradeScore must be >= 0"}
		}
		if _, err := tx.Exec(ctx, `UPDATE bot_config SET min_trade_score = $1, updated_at = NOW() WHERE id = 'default'`, v); err != nil {
			return nil, err
		}
	}
	if req.MaxTradesPerDay != nil {
		if *req.MaxTradesPerDay < 0 {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "maxTradesPerDay must be >= 0"}
		}
		if *req.MaxTradesPerDay == 0 && !useTestnet() {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "maxTradesPerDay must be > 0 on mainnet"}
		}
		if _, err := tx.Exec(ctx, `UPDATE bot_config SET max_trades_per_day = $1, updated_at = NOW() WHERE id = 'default'`, *req.MaxTradesPerDay); err != nil {
			return nil, err
		}
	}
	if req.DailyHardStopUsd != nil {
		if *req.DailyHardStopUsd <= 0 {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "dailyHardStopUsd must be > 0"}
		}
		if _, err := tx.Exec(ctx, `UPDATE bot_config SET daily_hard_stop_usd = $1, updated_at = NOW() WHERE id = 'default'`, *req.DailyHardStopUsd); err != nil {
			return nil, err
		}
	}
	if req.WeeklyHardStopUsd != nil {
		if *req.WeeklyHardStopUsd <= 0 {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "weeklyHardStopUsd must be > 0"}
		}
		if _, err := tx.Exec(ctx, `UPDATE bot_config SET weekly_hard_stop_usd = $1, updated_at = NOW() WHERE id = 'default'`, *req.WeeklyHardStopUsd); err != nil {
			return nil, err
		}
	}
	if req.MaxLeverage != nil {
		if *req.MaxLeverage < 1 || *req.MaxLeverage > config.HardMaxLeverage {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "maxLeverage must be between 1 and 5"}
		}
		if _, err := tx.Exec(ctx, `UPDATE bot_config SET max_leverage = $1, updated_at = NOW() WHERE id = 'default'`, *req.MaxLeverage); err != nil {
			return nil, err
		}
	}
	if req.MarginType != nil {
		mt := strings.ToUpper(strings.TrimSpace(*req.MarginType))
		if mt != config.RequiredMarginType {
			return nil, &errs.Error{Code: errs.InvalidArgument, Message: "marginType must be ISOLATED"}
		}
		if _, err := tx.Exec(ctx, `UPDATE bot_config SET margin_type = $1, updated_at = NOW() WHERE id = 'default'`, mt); err != nil {
			return nil, err
		}
	}
	var capital, risk, daily, weekly float64
	if err := tx.QueryRow(ctx, `SELECT active_capital_usd,risk_per_trade_usd,daily_hard_stop_usd,weekly_hard_stop_usd FROM bot_config WHERE id='default'`).Scan(&capital, &risk, &daily, &weekly); err != nil {
		return nil, err
	}
	if risk <= 0 || risk > daily || daily > weekly || weekly > capital || math.IsNaN(capital) || math.IsNaN(risk) || math.IsNaN(daily) || math.IsNaN(weekly) || math.IsInf(capital, 0) || math.IsInf(risk, 0) || math.IsInf(daily, 0) || math.IsInf(weekly, 0) {
		return nil, &errs.Error{Code: errs.InvalidArgument, Message: "Risk limits must satisfy per-trade <= daily <= weekly <= capital"}
	}
	payload, err := json.Marshal(redactConfigAudit(req))
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO config_versions (payload) VALUES ($1)`, payload); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := loadBotConfig(ctx); err != nil {
		return nil, err
	}
	return s.CurrentConfig(ctx, &AdminAuth{Authorization: req.Authorization, XAegisAdminToken: req.XAegisAdminToken})
}

//encore:api public method=POST path=/bot/start
func (s *Service) BotStart(ctx context.Context, h *AdminAuth) (*StatusResponse, error) {
	if err := h.check(); err != nil {
		return nil, err
	}
	s.rt.Risk.SetTradingEnabled(tradingEnabled() || paperModeEnabled())
	if err := s.rt.StartBot(ctx); err != nil {
		return nil, &errs.Error{Code: errs.FailedPrecondition, Message: err.Error()}
	}
	if !tradingEnabled() && !paperModeEnabled() {
		log.Printf("bot/start: scanning resumed; set AegisTradingEnabled=true to allow orders")
	}
	return s.Status(ctx, h)
}

//encore:api public method=POST path=/bot/pause
func (s *Service) BotPause(ctx context.Context, h *AdminAuth) (*StatusResponse, error) {
	if err := h.check(); err != nil {
		return nil, err
	}
	s.rt.Pause(ctx)
	_ = s.rt.Telegram.Send(ctx, "BOT_PAUSED", "operator pause")
	return s.Status(ctx, h)
}

//encore:api public method=POST path=/bot/kill
func (s *Service) BotKill(ctx context.Context, h *AdminAuth) (*StatusResponse, error) {
	if err := h.check(); err != nil {
		return nil, err
	}
	if err := s.rt.Kill(ctx, "manual_kill"); err != nil {
		return nil, &errs.Error{Code: errs.Internal, Message: err.Error()}
	}
	return s.Status(ctx, h)
}

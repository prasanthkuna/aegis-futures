package execution

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/model"
)

type Service struct {
	Client *binanceex.Client
	seq    atomic.Uint64
}

func New(client *binanceex.Client) *Service {
	return &Service{Client: client}
}

type EntryRequest struct {
	Symbol     string
	Side       model.Side
	Quantity   float64
	LimitPrice float64
}

type EntryResult struct {
	OrderID       int64
	ClientOrderID string
	FilledQty     float64
	FilledPx      float64
	Status        string
	Fees          float64
}

func (s *Service) nextClientOrderID(prefix, symbol string) string {
	n := s.seq.Add(1)
	id := fmt.Sprintf("%s_%s_%d_%d", prefix, strings.ToLower(symbol), time.Now().UnixMilli(), n)
	if len(id) > 36 {
		id = id[:36]
	}
	return id
}

func closeSide(side model.Side) string {
	if side == model.SideShort {
		return "BUY"
	}
	return "SELL"
}

func openSide(side model.Side) string {
	if side == model.SideShort {
		return "SELL"
	}
	return "BUY"
}

func (s *Service) filters(symbol string) (binanceex.SymbolFilters, error) {
	if s.Client == nil {
		return binanceex.SymbolFilters{}, fmt.Errorf("binance client not configured")
	}
	if s.Client.Filters == nil || len(s.Client.Filters.TradableSymbols()) == 0 {
		if err := s.Client.LoadExchangeFilters(context.Background()); err != nil {
			return binanceex.SymbolFilters{}, err
		}
	}
	return s.Client.SymbolFilters(symbol)
}

func (s *Service) EnsureReady(ctx context.Context, symbol string) error {
	if s.Client == nil {
		return fmt.Errorf("binance client not configured")
	}
	if err := s.Client.LoadExchangeFilters(ctx); err != nil {
		return fmt.Errorf("exchangeInfo: %w", err)
	}
	if _, err := s.Client.SymbolFilters(symbol); err != nil {
		return err
	}
	lev := config.CapLeverage(config.Live.Get().MaxLeverage)
	return s.Client.EnsureIsolatedAndLeverage(ctx, symbol, lev)
}

func (s *Service) AvailableCapital(ctx context.Context, configCapital float64) (float64, error) {
	if s.Client == nil {
		return configCapital, nil
	}
	acct, err := s.Client.Account(ctx)
	if err != nil {
		return 0, err
	}
	avail := binanceex.ParseFloat(acct.AvailableBalance)
	if avail <= 0 {
		avail = binanceex.ParseFloat(acct.TotalWalletBalance)
	}
	if configCapital <= 0 {
		return avail, nil
	}
	if avail > 0 && avail < configCapital {
		return avail, nil
	}
	return configCapital, nil
}

func marketablePrice(side model.Side, bid, ask, last float64) float64 {
	if side == model.SideLong {
		if ask > 0 {
			return ask
		}
		if last > 0 {
			return last * 1.0005
		}
	}
	if bid > 0 {
		return bid
	}
	if last > 0 {
		return last * 0.9995
	}
	return last
}

// PlaceEntry places a marketable LIMIT IOC order, waits for fill, and reconciles
// unknown/timeout outcomes via GET /fapi/v1/order. Never retries the same client ID
// without querying first.
func (s *Service) PlaceEntry(ctx context.Context, req EntryRequest) (*EntryResult, error) {
	if err := s.EnsureReady(ctx, req.Symbol); err != nil {
		return nil, err
	}
	f, err := s.filters(req.Symbol)
	if err != nil {
		return nil, err
	}
	px := req.LimitPrice
	if bt, err := s.Client.BookTicker(ctx, req.Symbol); err == nil {
		px = marketablePrice(req.Side, binanceex.ParseFloat(bt.BidPrice), binanceex.ParseFloat(bt.AskPrice), req.LimitPrice)
	}
	qtyStr, pxStr, qty, price, err := binanceex.NormalizeOrderQtyPrice(f, req.Quantity, px, false)
	if err != nil {
		return nil, err
	}

	var lastErr error
	for attempt := 0; attempt < config.MaxEntryAttempts; attempt++ {
		clientID := s.nextClientOrderID("ae", req.Symbol)
		res, err := s.placeAndReconcile(ctx, req.Symbol, openSide(req.Side), "LIMIT", "IOC", qtyStr, pxStr, clientID, false)
		if err != nil {
			lastErr = err
			continue
		}
		if res.FilledQty > 0 {
			res.FilledQty = qtyMin(res.FilledQty, qty)
			if res.FilledPx <= 0 {
				res.FilledPx = price
			}
			return res, nil
		}
		lastErr = fmt.Errorf("entry not filled: %s", res.Status)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("entry failed")
	}
	return nil, lastErr
}

// PlacePostOnlyEntry is retained as the engine entrypoint and routes to the
// reconciled marketable-limit path so Testnet/live smoke trades fill.
func (s *Service) PlacePostOnlyEntry(ctx context.Context, req EntryRequest) (*EntryResult, error) {
	return s.PlaceEntry(ctx, req)
}

func qtyMin(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func (s *Service) placeAndReconcile(ctx context.Context, symbol, side, typ, tif, qty, price, clientID string, reduceOnly bool) (*EntryResult, error) {
	p := url.Values{}
	p.Set("symbol", symbol)
	p.Set("side", side)
	p.Set("type", typ)
	p.Set("quantity", qty)
	p.Set("newClientOrderId", clientID)
	if typ == "LIMIT" {
		p.Set("timeInForce", tif)
		p.Set("price", price)
	}
	if reduceOnly {
		p.Set("reduceOnly", "true")
	}

	placeCtx, cancel := context.WithTimeout(ctx, config.EntryTimeout)
	resp, err := s.Client.PlaceOrder(placeCtx, p)
	cancel()

	if err != nil {
		// Timeout, network, or HTTP 503 unknown execution: query before any retry.
		q, qerr := s.queryOrder(ctx, symbol, clientID, 0)
		if qerr != nil {
			if binanceex.IsUnknownExecution(err) {
				return nil, fmt.Errorf("unknown execution status for %s: %v (query: %v)", clientID, err, qerr)
			}
			return nil, err
		}
		resp = q
	}

	return s.waitAndFinalize(ctx, symbol, clientID, resp)
}

func (s *Service) queryOrder(ctx context.Context, symbol, clientID string, orderID int64) (*binanceex.OrderResponse, error) {
	var last error
	for i := 0; i < 5; i++ {
		ord, err := s.Client.GetOrder(ctx, symbol, clientID, orderID)
		if err == nil {
			return ord, nil
		}
		last = err
		time.Sleep(config.FillPollInterval)
	}
	return nil, last
}

func (s *Service) waitAndFinalize(ctx context.Context, symbol, clientID string, resp *binanceex.OrderResponse) (*EntryResult, error) {
	deadline := time.Now().Add(config.EntryTimeout)
	cur := resp
	for {
		if cur != nil {
			st := strings.ToUpper(cur.Status)
			filled := binanceex.ParseFloat(cur.ExecutedQty)
			if st == "FILLED" || (filled > 0 && (st == "EXPIRED" || st == "CANCELED" || st == "IOC")) {
				return s.resultFromOrder(ctx, symbol, cur), nil
			}
			if st == "CANCELED" || st == "REJECTED" || st == "EXPIRED" {
				if filled > 0 {
					return s.resultFromOrder(ctx, symbol, cur), nil
				}
				return &EntryResult{OrderID: cur.OrderID, ClientOrderID: clientID, Status: cur.Status}, nil
			}
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			deadline = time.Now()
		case <-time.After(config.FillPollInterval):
		}
		q, err := s.queryOrder(ctx, symbol, clientID, 0)
		if err == nil {
			cur = q
		}
	}

	// Deadline: cancel remainder if still open/partial, then re-query final fill.
	if cur != nil {
		st := strings.ToUpper(cur.Status)
		if st == "NEW" || st == "PARTIALLY_FILLED" {
			_ = s.Client.CancelOrderByClientID(ctx, symbol, clientID)
		}
	} else {
		_ = s.Client.CancelOrderByClientID(ctx, symbol, clientID)
	}
	final, err := s.queryOrder(ctx, symbol, clientID, 0)
	if err != nil {
		return nil, fmt.Errorf("reconcile %s: %w", clientID, err)
	}
	filled := binanceex.ParseFloat(final.ExecutedQty)
	if filled <= 0 {
		return &EntryResult{OrderID: final.OrderID, ClientOrderID: clientID, Status: final.Status}, fmt.Errorf("entry not filled: %s", final.Status)
	}
	return s.resultFromOrder(ctx, symbol, final), nil
}

func (s *Service) resultFromOrder(ctx context.Context, symbol string, ord *binanceex.OrderResponse) *EntryResult {
	res := &EntryResult{
		OrderID:       ord.OrderID,
		ClientOrderID: ord.ClientOrderID,
		FilledQty:     binanceex.ParseFloat(ord.ExecutedQty),
		FilledPx:      binanceex.ParseFloat(ord.AvgPrice),
		Status:        ord.Status,
	}
	if trades, err := s.Client.UserTrades(ctx, symbol, ord.OrderID); err == nil {
		var fee float64
		for _, t := range trades {
			fee += binanceex.ParseFloat(t.Commission)
		}
		res.Fees = fee
	}
	return res
}

func (s *Service) PlaceStopMarket(ctx context.Context, symbol string, side model.Side, qty, stopPrice float64) (int64, error) {
	f, err := s.filters(symbol)
	if err != nil {
		return 0, err
	}
	qtyStr, _, _, _, err := binanceex.NormalizeOrderQtyPrice(f, qty, stopPrice, true)
	if err != nil {
		return 0, err
	}
	pxStr, _, err := binanceex.RoundStopPrice(f, stopPrice)
	if err != nil {
		return 0, err
	}
	p := url.Values{}
	p.Set("symbol", symbol)
	p.Set("side", closeSide(side))
	p.Set("type", "STOP_MARKET")
	p.Set("stopPrice", pxStr)
	p.Set("closePosition", "false")
	p.Set("quantity", qtyStr)
	p.Set("reduceOnly", "true")
	p.Set("workingType", "MARK_PRICE")
	p.Set("newClientOrderId", s.nextClientOrderID("sl", symbol))
	resp, err := s.Client.PlaceOrder(ctx, p)
	if err != nil {
		if binanceex.IsUnknownExecution(err) {
			q, qerr := s.queryOrder(ctx, symbol, p.Get("newClientOrderId"), 0)
			if qerr == nil && q.OrderID > 0 {
				return q.OrderID, nil
			}
		}
		return 0, err
	}
	return resp.OrderID, nil
}

func (s *Service) PlaceTakeProfit(ctx context.Context, symbol string, side model.Side, qty, tpPrice float64) (int64, error) {
	f, err := s.filters(symbol)
	if err != nil {
		return 0, err
	}
	qtyStr, _, _, _, err := binanceex.NormalizeOrderQtyPrice(f, qty, tpPrice, true)
	if err != nil {
		return 0, err
	}
	pxStr, _, err := binanceex.RoundStopPrice(f, tpPrice)
	if err != nil {
		return 0, err
	}
	p := url.Values{}
	p.Set("symbol", symbol)
	p.Set("side", closeSide(side))
	p.Set("type", "TAKE_PROFIT_MARKET")
	p.Set("stopPrice", pxStr)
	p.Set("quantity", qtyStr)
	p.Set("reduceOnly", "true")
	p.Set("workingType", "MARK_PRICE")
	p.Set("newClientOrderId", s.nextClientOrderID("tp", symbol))
	resp, err := s.Client.PlaceOrder(ctx, p)
	if err != nil {
		if binanceex.IsUnknownExecution(err) {
			q, qerr := s.queryOrder(ctx, symbol, p.Get("newClientOrderId"), 0)
			if qerr == nil && q.OrderID > 0 {
				return q.OrderID, nil
			}
		}
		return 0, err
	}
	return resp.OrderID, nil
}

func (s *Service) CancelProtectiveOrders(ctx context.Context, symbol string) error {
	if s.Client == nil {
		return fmt.Errorf("binance client not configured")
	}
	orders, err := s.Client.OpenOrders(ctx, symbol)
	if err != nil {
		return err
	}
	var first error
	for _, o := range orders {
		typ := strings.ToUpper(o.Type)
		if typ == "STOP_MARKET" || typ == "TAKE_PROFIT_MARKET" || typ == "STOP" || typ == "TAKE_PROFIT" || o.ReduceOnly {
			if err := s.Client.CancelOrder(ctx, symbol, o.OrderID); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

func (s *Service) EmergencyClose(ctx context.Context, symbol string, side model.Side, qty float64) error {
	return s.EmergencyFlatten(ctx, symbol, side, qty)
}

// EmergencyFlatten sends a reduce-only market order for the exact remaining qty
// and reconciles until the exchange position is flat or the timeout expires.
func (s *Service) EmergencyFlatten(ctx context.Context, symbol string, side model.Side, qty float64) error {
	if s.Client == nil {
		return fmt.Errorf("binance client not configured")
	}
	_ = s.CancelProtectiveOrders(ctx, symbol)
	deadline := time.Now().Add(config.FlattenTimeout)
	var lastErr error
	for time.Now().Before(deadline) {
		liveQty, liveSide, err := s.exchangePosition(ctx, symbol)
		if err != nil {
			lastErr = err
			time.Sleep(300 * time.Millisecond)
			continue
		}
		if math.Abs(liveQty) < 1e-12 {
			return nil
		}
		useSide := liveSide
		useQty := math.Abs(liveQty)
		if useQty <= 0 {
			useQty = qty
			useSide = side
		}
		f, ferr := s.filters(symbol)
		if ferr != nil {
			return ferr
		}
		qtyStr, _, _, _, nerr := binanceex.NormalizeOrderQtyPrice(f, useQty, 0, true)
		if nerr != nil {
			// Fall back to closePosition if qty cannot be normalized.
			p := url.Values{}
			p.Set("symbol", symbol)
			p.Set("side", closeSide(useSide))
			p.Set("type", "MARKET")
			p.Set("closePosition", "true")
			p.Set("newClientOrderId", s.nextClientOrderID("fl", symbol))
			if _, err := s.Client.PlaceOrder(ctx, p); err != nil {
				lastErr = err
			}
		} else {
			p := url.Values{}
			p.Set("symbol", symbol)
			p.Set("side", closeSide(useSide))
			p.Set("type", "MARKET")
			p.Set("quantity", qtyStr)
			p.Set("reduceOnly", "true")
			p.Set("newClientOrderId", s.nextClientOrderID("fl", symbol))
			if _, err := s.Client.PlaceOrder(ctx, p); err != nil {
				lastErr = err
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	liveQty, _, err := s.exchangePosition(ctx, symbol)
	if err == nil && math.Abs(liveQty) < 1e-12 {
		return nil
	}
	if lastErr != nil {
		return fmt.Errorf("flatten incomplete: %w", lastErr)
	}
	return fmt.Errorf("flatten incomplete: exchange qty %.8f", liveQty)
}

func (s *Service) exchangePosition(ctx context.Context, symbol string) (float64, model.Side, error) {
	risks, err := s.Client.PositionRisk(ctx, symbol)
	if err != nil {
		return 0, "", err
	}
	for _, r := range risks {
		if r.Symbol != symbol {
			continue
		}
		amt := binanceex.ParseFloat(r.PositionAmt)
		if amt < 0 {
			return amt, model.SideShort, nil
		}
		return amt, model.SideLong, nil
	}
	return 0, model.SideLong, nil
}

// FlattenAll cancels every open order and market-closes every non-zero position.
func (s *Service) FlattenAll(ctx context.Context) error {
	if s.Client == nil {
		return fmt.Errorf("binance client not configured")
	}
	orders, err := s.Client.OpenOrders(ctx, "")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, o := range orders {
		if !seen[o.Symbol] {
			_ = s.Client.CancelAllOpenOrders(ctx, o.Symbol)
			seen[o.Symbol] = true
		}
	}
	deadline := time.Now().Add(config.FlattenTimeout)
	for time.Now().Before(deadline) {
		risks, err := s.Client.PositionRisk(ctx, "")
		if err != nil {
			time.Sleep(300 * time.Millisecond)
			continue
		}
		open := 0
		for _, r := range risks {
			amt := binanceex.ParseFloat(r.PositionAmt)
			if math.Abs(amt) < 1e-12 {
				continue
			}
			open++
			side := model.SideLong
			if amt < 0 {
				side = model.SideShort
			}
			_ = s.EmergencyFlatten(ctx, r.Symbol, side, math.Abs(amt))
		}
		if open == 0 {
			left, _ := s.Client.OpenOrders(ctx, "")
			if len(left) == 0 {
				return nil
			}
			for _, o := range left {
				_ = s.Client.CancelAllOpenOrders(ctx, o.Symbol)
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("kill flatten did not confirm flat")
}

func (s *Service) ReplaceStop(ctx context.Context, symbol string, side model.Side, qty, stopPrice float64) (int64, error) {
	if err := s.CancelProtectiveOrders(ctx, symbol); err != nil {
		return 0, err
	}
	return s.PlaceStopMarket(ctx, symbol, side, qty, stopPrice)
}

func RiskQuantity(activeCapital, riskUSD, entry, stop float64, leverage int) float64 {
	stopDist := math.Abs(entry - stop)
	if stopDist <= 0 || entry <= 0 {
		return 0
	}
	leverage = config.CapLeverage(leverage)
	notional := riskUSD / (stopDist / entry)
	maxNotional := activeCapital * float64(leverage)
	if notional > maxNotional {
		notional = maxNotional
	}
	return notional / entry
}

func StopPrice(entry float64, side model.Side, riskUSD, qty float64) float64 {
	if qty <= 0 {
		return 0
	}
	dist := riskUSD / qty
	if side == model.SideLong {
		return entry - dist
	}
	return entry + dist
}

func TakeProfitPrice(entry float64, side model.Side, rMultiple float64, riskUSD, qty float64) float64 {
	if qty <= 0 {
		return 0
	}
	dist := riskUSD / qty * rMultiple
	if side == model.SideLong {
		return entry + dist
	}
	return entry - dist
}

// StopFromFill recomputes SL/TP from the actual fill using the original stop distance.
func StopFromFill(fillPx, plannedEntry, plannedStop float64, side model.Side) float64 {
	dist := math.Abs(plannedEntry - plannedStop)
	if dist <= 0 {
		dist = fillPx * 0.005
	}
	if side == model.SideLong {
		return fillPx - dist
	}
	return fillPx + dist
}

func ParseBoolSecret(v string) bool {
	b, _ := strconv.ParseBool(v)
	return b
}

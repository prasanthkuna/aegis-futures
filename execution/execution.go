package execution

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/model"
)

type Service struct {
	Client  *binanceex.Client
	Journal OrderJournal
	seq     atomic.Uint64
	liveN   atomic.Uint64

	mu      sync.Mutex
	owned   map[string]ownedPos
	pending map[string]string // symbol -> unresolved client order id
}

type ownedPos struct {
	Symbol string
	Side   model.Side
	Qty    float64
}

func New(client *binanceex.Client) *Service {
	return &Service{
		Client:  client,
		owned:   make(map[string]ownedPos),
		pending: make(map[string]string),
	}
}

func (s *Service) SetJournal(j OrderJournal) {
	if s == nil {
		return
	}
	s.Journal = j
}

func (s *Service) LiveOrderAttempts() uint64 {
	if s == nil {
		return 0
	}
	return s.liveN.Load()
}

func (s *Service) LiveClientWired() bool {
	return s != nil && s.Client != nil && s.Client.Network().RESTBase != ""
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

type CloseFill struct {
	ExitPrice float64
	Quantity  float64
	Fees      float64
	Funding   float64
	Realized  float64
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
	if !s.Client.HasCredentials() {
		return nil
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

func (s *Service) markOwned(symbol string, side model.Side, qty float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owned == nil {
		s.owned = make(map[string]ownedPos)
	}
	s.owned[symbol] = ownedPos{Symbol: symbol, Side: side, Qty: qty}
}

func (s *Service) clearOwned(symbol string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.owned, symbol)
	delete(s.pending, symbol)
}

func (s *Service) ownedQty(symbol string) (float64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.owned[symbol]
	if !ok {
		return 0, false
	}
	return p.Qty, true
}

func (s *Service) ownedSnapshot(symbol string) (ownedPos, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.owned[symbol]
	return p, ok
}

func (s *Service) reduceOwned(symbol string, closed float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.owned[symbol]
	if !ok {
		return
	}
	p.Qty -= closed
	if p.Qty <= 1e-12 {
		delete(s.owned, symbol)
		delete(s.pending, symbol)
		return
	}
	s.owned[symbol] = p
}

func (s *Service) RestoreOwned(symbol string, side model.Side, qty float64) {
	if symbol == "" || qty <= 0 {
		return
	}
	s.markOwned(symbol, side, qty)
}

func (s *Service) Owns(symbol string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.owned[symbol]; ok {
		return true
	}
	if _, ok := s.pending[symbol]; ok {
		return true
	}
	return false
}

func (s *Service) OwnedQty(symbol string) float64 {
	if s == nil {
		return 0
	}
	qty, ok := s.ownedQty(symbol)
	if !ok {
		return 0
	}
	return qty
}

func (s *Service) OwnedSymbols() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.owned)+len(s.pending))
	seen := map[string]bool{}
	for sym := range s.owned {
		out = append(out, sym)
		seen[sym] = true
	}
	for sym := range s.pending {
		if !seen[sym] {
			out = append(out, sym)
		}
	}
	return out
}

func (s *Service) setPending(symbol, clientID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = make(map[string]string)
	}
	s.pending[symbol] = clientID
}

func (s *Service) pendingID(symbol string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending[symbol]
}

func (s *Service) placeOrder(ctx context.Context, p url.Values) (*binanceex.OrderResponse, error) {
	if s.Client == nil {
		return nil, fmt.Errorf("binance execution client not configured")
	}
	s.liveN.Add(1)
	return s.Client.PlaceOrder(ctx, p)
}

func (s *Service) placeAlgoOrder(ctx context.Context, p url.Values) (*binanceex.AlgoOrderResponse, error) {
	if s.Client == nil {
		return nil, fmt.Errorf("binance execution client not configured")
	}
	s.liveN.Add(1)
	return s.Client.PlaceAlgoOrder(ctx, p)
}

// metadataContext lets pre-submission work (exchangeInfo, filters, book ticker)
// finish even when the caller applied a tight deadline meant for order POST.
func metadataContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	needDetached := ctx.Err() != nil
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 3*time.Second {
		needDetached = true
	}
	if !needDetached {
		return ctx, func() {}
	}
	return context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
}

func (s *Service) journalIntent(symbol, side, typ, clientID string, px, qty float64, reduceOnly bool) error {
	if s.Journal == nil {
		return fmt.Errorf("order journal unavailable")
	}
	if err := s.Journal.RecordIntent(symbol, side, typ, clientID, px, qty, reduceOnly); err != nil {
		return fmt.Errorf("order journal intent write failed: %w", err)
	}
	return nil
}

func (s *Service) journalOutcome(clientID, status, intent string, exchID int64, avg, filled, fees float64) error {
	if s.Journal == nil {
		return fmt.Errorf("order journal unavailable")
	}
	if err := s.Journal.RecordOutcome(clientID, status, intent, exchID, avg, filled, fees); err != nil {
		return fmt.Errorf("order journal outcome write failed: %w", err)
	}
	return nil
}

func journalUnknownError(clientID, symbol string, cause, journalErr error) error {
	unk := &UnknownError{ClientOrderID: clientID, Symbol: symbol, Cause: cause}
	if journalErr == nil {
		return unk
	}
	return fmt.Errorf("%w; persist UNKNOWN failed: %v", unk, journalErr)
}

// PlaceEntry places a marketable LIMIT IOC order, waits for fill, and reconciles
// unknown/timeout outcomes via GET /fapi/v1/order. Once submission may have
// occurred the state is UNKNOWN: never mint a new client order ID or retry.
func (s *Service) PlaceEntry(ctx context.Context, req EntryRequest) (*EntryResult, error) {
	metaCtx, cancelMeta := metadataContext(ctx)
	defer cancelMeta()
	if err := s.EnsureReady(metaCtx, req.Symbol); err != nil {
		return nil, err
	}
	f, err := s.filters(req.Symbol)
	if err != nil {
		return nil, err
	}
	px := req.LimitPrice
	if bt, err := s.Client.BookTicker(metaCtx, req.Symbol); err == nil {
		px = marketablePrice(req.Side, binanceex.ParseFloat(bt.BidPrice), binanceex.ParseFloat(bt.AskPrice), req.LimitPrice)
	}
	qtyStr, pxStr, qty, price, err := binanceex.NormalizeOrderQtyPrice(f, req.Quantity, px, false)
	if err != nil {
		return nil, err
	}

	unresolved, uerr := s.unresolvedClientID(req.Symbol)
	if uerr != nil {
		return nil, uerr
	}
	if unresolved != "" {
		return s.reconcileExisting(ctx, req, unresolved, qty, price)
	}

	var lastErr error
	for attempt := 0; attempt < config.MaxEntryAttempts; attempt++ {
		clientID := s.nextClientOrderID(PrefixEntry, req.Symbol)
		s.setPending(req.Symbol, clientID)
		if jerr := s.journalIntent(req.Symbol, openSide(req.Side), "LIMIT", clientID, price, qty, false); jerr != nil {
			s.mu.Lock()
			delete(s.pending, req.Symbol)
			s.mu.Unlock()
			return nil, jerr
		}

		res, state, err := s.placeAndReconcile(ctx, req.Symbol, openSide(req.Side), "LIMIT", "IOC", qtyStr, pxStr, clientID, false)
		if state == StateUnknown {
			jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
			return nil, journalUnknownError(clientID, req.Symbol, err, jerr)
		}
		if err != nil {
			lastErr = err
			if jerr := s.journalOutcome(clientID, StateFailed, StateFailed, 0, 0, 0, 0); jerr != nil {
				return nil, jerr
			}
			s.mu.Lock()
			delete(s.pending, req.Symbol)
			s.mu.Unlock()
			if state == StateFailed {
				continue
			}
			return nil, err
		}
		if res != nil && res.FilledQty > 0 {
			res.FilledQty = qtyMin(res.FilledQty, qty)
			if res.FilledPx <= 0 {
				res.FilledPx = price
			}
			if jerr := s.journalOutcome(clientID, res.Status, StateFilled, res.OrderID, res.FilledPx, res.FilledQty, res.Fees); jerr != nil {
				s.markOwned(req.Symbol, req.Side, res.FilledQty)
				return res, jerr
			}
			s.markOwned(req.Symbol, req.Side, res.FilledQty)
			s.mu.Lock()
			delete(s.pending, req.Symbol)
			s.mu.Unlock()
			return res, nil
		}
		status := ""
		if res != nil {
			status = res.Status
		}
		if jerr := s.journalOutcome(clientID, status, StateFailed, 0, 0, 0, 0); jerr != nil {
			return nil, jerr
		}
		s.mu.Lock()
		delete(s.pending, req.Symbol)
		s.mu.Unlock()
		lastErr = fmt.Errorf("entry not filled: %s", status)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("entry failed")
	}
	return nil, lastErr
}

func (s *Service) unresolvedClientID(symbol string) (string, error) {
	if id := s.pendingID(symbol); id != "" {
		return id, nil
	}
	if s.Journal == nil {
		return "", fmt.Errorf("order journal unavailable")
	}
	id, err := s.Journal.LookupUnresolved(symbol)
	if err != nil {
		return "", fmt.Errorf("order journal unresolved lookup failed: %w", err)
	}
	if id != "" {
		s.setPending(symbol, id)
	}
	return id, nil
}

func (s *Service) reconcileExisting(ctx context.Context, req EntryRequest, clientID string, qty, price float64) (*EntryResult, error) {
	q, err := s.queryOrder(ctx, req.Symbol, clientID, 0)
	if err != nil {
		jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
		return nil, journalUnknownError(clientID, req.Symbol, err, jerr)
	}
	res, ferr := s.waitAndFinalize(ctx, req.Symbol, clientID, q)
	if ferr != nil && IsUnknown(ferr) {
		return nil, ferr
	}
	if res != nil && res.FilledQty > 0 {
		res.FilledQty = qtyMin(res.FilledQty, qty)
		if res.FilledPx <= 0 {
			res.FilledPx = price
		}
		if jerr := s.journalOutcome(clientID, res.Status, StateFilled, res.OrderID, res.FilledPx, res.FilledQty, res.Fees); jerr != nil {
			s.markOwned(req.Symbol, req.Side, res.FilledQty)
			return res, jerr
		}
		s.markOwned(req.Symbol, req.Side, res.FilledQty)
		s.mu.Lock()
		delete(s.pending, req.Symbol)
		s.mu.Unlock()
		return res, nil
	}
	if ferr != nil && IsUnknown(ferr) {
		jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
		return res, journalUnknownError(clientID, req.Symbol, ferr, jerr)
	}
	status := ""
	if res != nil {
		status = res.Status
	}
	if jerr := s.journalOutcome(clientID, status, StateFailed, 0, 0, 0, 0); jerr != nil {
		return res, jerr
	}
	s.mu.Lock()
	delete(s.pending, req.Symbol)
	s.mu.Unlock()
	if ferr != nil {
		return res, ferr
	}
	return res, fmt.Errorf("entry not filled: %s", status)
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

func (s *Service) placeAndReconcile(ctx context.Context, symbol, side, typ, tif, qty, price, clientID string, reduceOnly bool) (*EntryResult, string, error) {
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
	resp, err := s.placeOrder(placeCtx, p)
	cancel()

	if err != nil {
		q, qerr := s.queryOrder(ctx, symbol, clientID, 0)
		if qerr != nil {
			if binanceex.IsDefiniteReject(err) && binanceex.IsOrderNotFound(qerr) {
				return nil, StateFailed, err
			}
			return nil, StateUnknown, &UnknownError{ClientOrderID: clientID, Symbol: symbol, Cause: fmt.Errorf("%v (query: %v)", err, qerr)}
		}
		resp = q
	}

	res, ferr := s.waitAndFinalize(ctx, symbol, clientID, resp)
	if ferr != nil && IsUnknown(ferr) {
		return res, StateUnknown, ferr
	}
	if ferr != nil {
		return res, StateFailed, ferr
	}
	if res != nil && res.FilledQty > 0 {
		return res, StateFilled, nil
	}
	return res, StateFailed, nil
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
		return nil, &UnknownError{ClientOrderID: clientID, Symbol: symbol, Cause: err}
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
		var fee, notional, qty float64
		for _, t := range trades {
			fee += binanceex.ParseFloat(t.Commission)
			q := binanceex.ParseFloat(t.Qty)
			qty += q
			notional += binanceex.ParseFloat(t.Price) * q
		}
		res.Fees = fee
		if qty > 0 {
			res.FilledQty = qty
			res.FilledPx = notional / qty
		}
	}
	return res
}

func (s *Service) queryAlgoOrder(ctx context.Context, clientID string, algoID int64) (*binanceex.AlgoOrderResponse, error) {
	var last error
	for i := 0; i < 5; i++ {
		ord, err := s.Client.GetAlgoOrder(ctx, clientID, algoID)
		if err == nil {
			return ord, nil
		}
		last = err
		time.Sleep(config.FillPollInterval)
	}
	return nil, last
}

func (s *Service) placeProtective(ctx context.Context, symbol string, side model.Side, qty, stopPrice float64, typ, prefix string) (int64, error) {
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
	clientID := s.nextClientOrderID(prefix, symbol)
	if jerr := s.journalIntent(symbol, closeSide(side), typ, clientID, stopPrice, qty, true); jerr != nil {
		return 0, jerr
	}
	p := url.Values{}
	p.Set("algoType", "CONDITIONAL")
	p.Set("symbol", symbol)
	p.Set("side", closeSide(side))
	p.Set("type", typ)
	p.Set("triggerPrice", pxStr)
	p.Set("closePosition", "false")
	p.Set("quantity", qtyStr)
	p.Set("reduceOnly", "true")
	p.Set("workingType", "MARK_PRICE")
	p.Set("clientAlgoId", clientID)
	p.Set("newOrderRespType", "RESULT")
	resp, err := s.placeAlgoOrder(ctx, p)
	if err != nil {
		q, qerr := s.queryAlgoOrder(ctx, clientID, 0)
		if qerr == nil && q.AlgoID > 0 {
			if jerr := s.journalOutcome(clientID, q.AlgoStatus, StateOpen, q.AlgoID, stopPrice, 0, 0); jerr != nil {
				return q.AlgoID, jerr
			}
			return q.AlgoID, nil
		}
		if binanceex.IsDefiniteReject(err) {
			if jerr := s.journalOutcome(clientID, StateFailed, StateFailed, 0, 0, 0, 0); jerr != nil {
				return 0, jerr
			}
			return 0, err
		}
		jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
		return 0, journalUnknownError(clientID, symbol, err, jerr)
	}
	if resp == nil || resp.AlgoID <= 0 {
		jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
		return 0, journalUnknownError(clientID, symbol, fmt.Errorf("algo order response missing algoId"), jerr)
	}
	status := resp.AlgoStatus
	if status == "" {
		status = StateOpen
	}
	if jerr := s.journalOutcome(clientID, status, StateOpen, resp.AlgoID, stopPrice, 0, 0); jerr != nil {
		return resp.AlgoID, jerr
	}
	return resp.AlgoID, nil
}

func (s *Service) PlaceStopMarket(ctx context.Context, symbol string, side model.Side, qty, stopPrice float64) (int64, error) {
	return s.placeProtective(ctx, symbol, side, qty, stopPrice, "STOP_MARKET", PrefixStop)
}

func (s *Service) PlaceTakeProfit(ctx context.Context, symbol string, side model.Side, qty, tpPrice float64) (int64, error) {
	return s.placeProtective(ctx, symbol, side, qty, tpPrice, "TAKE_PROFIT_MARKET", PrefixTP)
}

func isProtectiveType(typ string, reduceOnly, closePosition bool) bool {
	t := strings.ToUpper(typ)
	return t == "STOP_MARKET" || t == "TAKE_PROFIT_MARKET" || t == "STOP" || t == "TAKE_PROFIT" || t == "TRAILING_STOP_MARKET" || reduceOnly || closePosition
}

func (s *Service) cancelOwnedAlgoOrders(ctx context.Context, symbol string, protectiveOnly bool) error {
	algos, err := s.Client.OpenAlgoOrders(ctx, symbol)
	if err != nil {
		return err
	}
	var first error
	for _, o := range algos {
		if symbol != "" && o.Symbol != symbol {
			continue
		}
		if !IsAegisClientOrderID(o.ClientAlgoID) {
			continue
		}
		if protectiveOnly && !isProtectiveType(o.EffectiveType(), o.ReduceOnly, o.ClosePosition) {
			continue
		}
		if err := s.Client.CancelAlgoOrder(ctx, o.AlgoID); err != nil && first == nil {
			if !binanceex.IsOrderNotFound(err) && !binanceex.IsCancelRejected(err) {
				first = err
			}
		}
	}
	return first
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
		if !IsAegisClientOrderID(o.ClientOrderID) {
			continue
		}
		if isProtectiveType(o.Type, o.ReduceOnly, o.ClosePosition) {
			if err := s.Client.CancelOrder(ctx, symbol, o.OrderID); err != nil && first == nil {
				first = err
			}
		}
	}
	if err := s.cancelOwnedAlgoOrders(ctx, symbol, true); err != nil && first == nil {
		first = err
	}
	return first
}

func (s *Service) CancelOwnedOrders(ctx context.Context, symbol string) error {
	if s.Client == nil {
		return fmt.Errorf("binance client not configured")
	}
	orders, err := s.Client.OpenOrders(ctx, symbol)
	if err != nil {
		return err
	}
	var first error
	for _, o := range orders {
		if symbol != "" && o.Symbol != symbol {
			continue
		}
		if !IsAegisClientOrderID(o.ClientOrderID) {
			continue
		}
		if err := s.Client.CancelOrder(ctx, o.Symbol, o.OrderID); err != nil && first == nil {
			first = err
		}
	}
	if err := s.cancelOwnedAlgoOrders(ctx, symbol, false); err != nil && first == nil {
		first = err
	}
	return first
}

func (s *Service) EmergencyClose(ctx context.Context, symbol string, side model.Side, qty float64) error {
	return s.EmergencyFlatten(ctx, symbol, side, qty)
}

func (s *Service) aegisCloseQty(symbol string, liveQty float64, liveSide, wantSide model.Side, wantQty float64) (float64, model.Side, bool) {
	owned, hasOwned := s.ownedSnapshot(symbol)
	if !hasOwned || owned.Qty <= 0 {
		return 0, "", false
	}
	tracked := owned.Qty
	if wantQty > 0 && wantQty < tracked {
		tracked = wantQty
	}
	side := owned.Side
	if wantSide != "" && wantSide != owned.Side {
		return 0, "", false
	}
	if tracked <= 0 {
		return 0, "", false
	}
	if math.Abs(liveQty) < 1e-12 {
		return 0, "", false
	}
	if side == "" {
		side = liveSide
	}
	if side == model.SideLong && liveQty <= 0 {
		return 0, "", false
	}
	if side == model.SideShort && liveQty >= 0 {
		return 0, "", false
	}
	closeQty := tracked
	if math.Abs(liveQty) < closeQty {
		closeQty = math.Abs(liveQty)
	}
	if closeQty <= 0 {
		return 0, "", false
	}
	return closeQty, side, true
}

// EmergencyFlatten sends a reduce-only market order for the Aegis-owned remaining qty.
// Close size is capped to min(|aegisTrackedQty|, |exchangePosAmt|) in Aegis's tracked
// direction and never flattens unrelated quantity on the same symbol.
func (s *Service) EmergencyFlatten(ctx context.Context, symbol string, side model.Side, qty float64) error {
	if s.Client == nil {
		return fmt.Errorf("binance client not configured")
	}
	owned, hasOwned := s.ownedSnapshot(symbol)
	if !hasOwned || owned.Qty <= 0 {
		return nil
	}
	_ = s.CancelProtectiveOrders(ctx, symbol)
	deadline := time.Now().Add(config.FlattenTimeout)
	var lastErr error
	remain := owned.Qty
	if qty > 0 && qty < remain {
		remain = qty
	}
	startRemain := remain
	for time.Now().Before(deadline) {
		liveQty, liveSide, err := s.exchangePosition(ctx, symbol)
		if err != nil {
			lastErr = err
			time.Sleep(300 * time.Millisecond)
			continue
		}
		if math.Abs(liveQty) < 1e-12 {
			s.clearOwned(symbol)
			return nil
		}
		if remain <= 1e-12 {
			s.clearOwned(symbol)
			return nil
		}
		useQty, useSide, ok := s.aegisCloseQty(symbol, liveQty, liveSide, side, remain)
		if !ok {
			if remain < startRemain || remain <= 1e-12 {
				s.clearOwned(symbol)
				return nil
			}
			return fmt.Errorf("refusing to flatten %s: exchange position is not in Aegis tracked direction", symbol)
		}
		f, ferr := s.filters(symbol)
		if ferr != nil {
			return ferr
		}
		qtyStr, _, rounded, _, nerr := binanceex.NormalizeOrderQtyPrice(f, useQty, 0, true)
		if nerr != nil {
			lastErr = nerr
			time.Sleep(300 * time.Millisecond)
			continue
		}
		clientID := s.nextClientOrderID(PrefixFlatten, symbol)
		if jerr := s.journalIntent(symbol, closeSide(useSide), "MARKET", clientID, 0, rounded, true); jerr != nil {
			return jerr
		}
		p := url.Values{}
		p.Set("symbol", symbol)
		p.Set("side", closeSide(useSide))
		p.Set("type", "MARKET")
		p.Set("reduceOnly", "true")
		p.Set("newClientOrderId", clientID)
		p.Set("quantity", qtyStr)
		if _, err := s.placeOrder(ctx, p); err != nil {
			lastErr = err
			if jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0); jerr != nil {
				return journalUnknownError(clientID, symbol, err, jerr)
			}
		} else {
			if jerr := s.journalOutcome(clientID, StateFilled, StateFilled, 0, 0, rounded, 0); jerr != nil {
				remain -= rounded
				s.reduceOwned(symbol, rounded)
				return jerr
			}
			remain -= rounded
			s.reduceOwned(symbol, rounded)
		}
		time.Sleep(300 * time.Millisecond)
	}
	liveQty, liveSide, err := s.exchangePosition(ctx, symbol)
	if err == nil && math.Abs(liveQty) < 1e-12 {
		s.clearOwned(symbol)
		return nil
	}
	if remain <= 1e-12 {
		s.clearOwned(symbol)
		return nil
	}
	if _, _, ok := s.aegisCloseQty(symbol, liveQty, liveSide, side, remain); err == nil && !ok && math.Abs(liveQty) > 1e-12 {
		// Exchange leftover is unrelated or opposite; Aegis tracked qty is gone.
		if ownedLeft, still := s.ownedQty(symbol); !still || ownedLeft <= 1e-12 {
			return nil
		}
	}
	if lastErr != nil {
		return fmt.Errorf("flatten incomplete: %w", lastErr)
	}
	return fmt.Errorf("flatten incomplete: aegis remaining %.8f exchange qty %.8f", remain, liveQty)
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

// FlattenAll flattens only Aegis-owned positions and cancels only Aegis orders.
func (s *Service) FlattenAll(ctx context.Context) error {
	return s.FlattenOwned(ctx)
}

// FlattenOwned cancels Aegis-prefixed open orders and reduce-only closes
// Aegis-tracked positions. Unrelated account activity is left untouched.
func (s *Service) FlattenOwned(ctx context.Context) error {
	if s.Client == nil {
		return fmt.Errorf("binance client not configured")
	}
	orders, err := s.Client.OpenOrders(ctx, "")
	if err != nil {
		return err
	}
	algos, err := s.Client.OpenAlgoOrders(ctx, "")
	if err != nil {
		return err
	}
	owned := map[string]bool{}
	for _, sym := range s.OwnedSymbols() {
		owned[sym] = true
	}
	for _, o := range orders {
		if IsAegisClientOrderID(o.ClientOrderID) {
			_ = s.Client.CancelOrder(ctx, o.Symbol, o.OrderID)
		}
	}
	for _, o := range algos {
		if IsAegisClientOrderID(o.ClientAlgoID) {
			_ = s.Client.CancelAlgoOrder(ctx, o.AlgoID)
		}
	}
	deadline := time.Now().Add(config.FlattenTimeout)
	for time.Now().Before(deadline) {
		left := 0
		for sym := range owned {
			oq, has := s.ownedQty(sym)
			if !has || oq <= 0 {
				continue
			}
			liveQty, liveSide, err := s.exchangePosition(ctx, sym)
			if err != nil {
				left++
				continue
			}
			if math.Abs(liveQty) < 1e-12 {
				s.clearOwned(sym)
				continue
			}
			qty, side, ok := s.aegisCloseQty(sym, liveQty, liveSide, "", oq)
			if !ok {
				s.clearOwned(sym)
				continue
			}
			left++
			_ = s.EmergencyFlatten(ctx, sym, side, qty)
		}
		open, _ := s.Client.OpenOrders(ctx, "")
		openAlgo, _ := s.Client.OpenAlgoOrders(ctx, "")
		aegisLeft := 0
		for _, o := range open {
			if IsAegisClientOrderID(o.ClientOrderID) {
				aegisLeft++
				_ = s.Client.CancelOrder(ctx, o.Symbol, o.OrderID)
			}
		}
		for _, o := range openAlgo {
			if IsAegisClientOrderID(o.ClientAlgoID) {
				aegisLeft++
				_ = s.Client.CancelAlgoOrder(ctx, o.AlgoID)
			}
		}
		if left == 0 && aegisLeft == 0 {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("kill flatten did not confirm Aegis-owned positions flat")
}

func (s *Service) ReplaceStop(ctx context.Context, symbol string, side model.Side, qty, stopPrice float64) (int64, error) {
	if err := s.CancelProtectiveOrders(ctx, symbol); err != nil {
		return 0, err
	}
	return s.PlaceStopMarket(ctx, symbol, side, qty, stopPrice)
}

// ReconcileClose loads exact closing fills, commissions, realized PnL, and funding
// from exchange userTrades + income for an Aegis-owned symbol.
func (s *Service) ReconcileClose(ctx context.Context, symbol string, side model.Side, entryTimeMs int64) (CloseFill, error) {
	var out CloseFill
	if s.Client == nil {
		return out, fmt.Errorf("binance client not configured")
	}
	trades, err := s.Client.UserTradesSince(ctx, symbol, 0, entryTimeMs)
	if err != nil {
		return out, err
	}
	wantClose := closeSide(side)
	var closeNotional, closeQty, fees, realized float64
	for _, t := range trades {
		q := binanceex.ParseFloat(t.Qty)
		fees += binanceex.ParseFloat(t.Commission)
		realized += binanceex.ParseFloat(t.RealizedPnl)
		if wantClose != "" && !strings.EqualFold(t.Side, wantClose) {
			continue
		}
		closeQty += q
		closeNotional += binanceex.ParseFloat(t.Price) * q
	}
	if closeQty <= 0 {
		return out, fmt.Errorf("no closing fills for %s since %d", symbol, entryTimeMs)
	}
	out.ExitPrice = closeNotional / closeQty
	out.Quantity = closeQty
	out.Fees = fees
	out.Realized = realized

	income, ierr := s.Client.Income(ctx, symbol, "FUNDING_FEE", entryTimeMs)
	if ierr != nil {
		return out, fmt.Errorf("funding income query failed: %w", ierr)
	}
	for _, rec := range income {
		out.Funding += binanceex.ParseFloat(rec.Income)
	}
	comm, cerr := s.Client.Income(ctx, symbol, "COMMISSION", entryTimeMs)
	if cerr != nil {
		return out, fmt.Errorf("commission income query failed: %w", cerr)
	}
	var cfee float64
	for _, rec := range comm {
		cfee += math.Abs(binanceex.ParseFloat(rec.Income))
	}
	if cfee > 0 {
		out.Fees = cfee
	}
	return out, nil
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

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

	mu           sync.Mutex
	owned        map[string]ownedPos
	pending      map[string]string // symbol -> unresolved client order id
	pendingClose map[string]string // symbol -> unresolved close client order id
	lastCloseOID map[string]int64
	lastCloseCID map[string]string
}

type ownedPos struct {
	Symbol string
	Side   model.Side
	Qty    float64
}

func New(client *binanceex.Client) *Service {
	return &Service{
		Client:       client,
		owned:        make(map[string]ownedPos),
		pending:      make(map[string]string),
		pendingClose: make(map[string]string),
		lastCloseOID: make(map[string]int64),
		lastCloseCID: make(map[string]string),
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
	Symbol      string
	Side        model.Side
	Quantity    float64
	LimitPrice  float64
	SlippageBps float64 // optional extra slippage through the book; 0 keeps ask/bid pricing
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
	ExitPrice    float64
	Quantity     float64
	Fees         float64
	Funding      float64
	Realized     float64
	CloseOrderID int64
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
	if s == nil || s.Client == nil {
		return 0, fmt.Errorf("binance client unavailable")
	}
	if !s.Client.HasCredentials() {
		return 0, fmt.Errorf("binance credentials unavailable")
	}
	acct, err := s.Client.Account(ctx)
	if err != nil {
		return 0, err
	}
	avail := binanceex.ParseFloat(acct.AvailableBalance)
	if avail <= 0 {
		return 0, nil
	}
	if configCapital > 0 && configCapital < avail {
		return configCapital, nil
	}
	return avail, nil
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

func applyEntrySlippage(side model.Side, px, slippageBps float64) float64 {
	if px <= 0 || slippageBps <= 0 {
		return px
	}
	if side == model.SideLong {
		return px * (1 + slippageBps/10000)
	}
	return px * (1 - slippageBps/10000)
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

func (s *Service) setPendingClose(symbol, clientID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingClose == nil {
		s.pendingClose = make(map[string]string)
	}
	s.pendingClose[symbol] = clientID
}

func (s *Service) pendingCloseID(symbol string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingClose[symbol]
}

func (s *Service) clearPendingClose(symbol string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pendingClose, symbol)
}

func (s *Service) recordCloseOrder(symbol, clientID string, orderID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastCloseOID == nil {
		s.lastCloseOID = make(map[string]int64)
	}
	if s.lastCloseCID == nil {
		s.lastCloseCID = make(map[string]string)
	}
	if orderID > 0 {
		s.lastCloseOID[symbol] = orderID
	}
	if clientID != "" {
		s.lastCloseCID[symbol] = clientID
	}
}

func (s *Service) LastCloseOrderID(symbol string) int64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastCloseOID[symbol]
}

func (s *Service) LastCloseClientOrderID(symbol string) string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastCloseCID[symbol]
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
	px = applyEntrySlippage(req.Side, px, req.SlippageBps)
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
		if binanceex.IsOrderDoesNotExist(err) {
			if !s.unknownGraceElapsed(clientID) {
				jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
				return nil, journalUnknownError(clientID, req.Symbol, err, jerr)
			}
			resolved, rerr := s.resolveUnknownIfAbsent(ctx, req.Symbol, clientID, false)
			if rerr != nil {
				jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
				return nil, journalUnknownError(clientID, req.Symbol, rerr, jerr)
			}
			if resolved {
				s.mu.Lock()
				delete(s.pending, req.Symbol)
				s.mu.Unlock()
				return nil, fmt.Errorf("%s", UnknownNotFoundReason)
			}
			if q2, qerr := s.queryOrder(ctx, req.Symbol, clientID, 0); qerr == nil {
				q = q2
				err = nil
			}
		}
		if err != nil {
			jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
			return nil, journalUnknownError(clientID, req.Symbol, err, jerr)
		}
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
			if binanceex.IsDefiniteReject(err) && binanceex.IsOrderDoesNotExist(qerr) {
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

func (s *Service) intentCreatedAt(clientID string) time.Time {
	if s.Journal == nil {
		return time.Time{}
	}
	ms, _, _, err := s.Journal.LookupIntent(clientID)
	if err != nil || ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// unknownSince is when the intent entered UNKNOWN (the timeout/ambiguous
// response), not when the INTENT row was written before the HTTP call.
func (s *Service) unknownSince(clientID string) time.Time {
	if s.Journal == nil {
		return time.Time{}
	}
	ms, err := s.Journal.LookupIntentUpdatedAt(clientID)
	if err != nil || ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

func (s *Service) unknownGraceElapsed(clientID string) bool {
	since := s.unknownSince(clientID)
	if since.IsZero() {
		return true
	}
	return time.Since(since) >= config.UnknownNotFoundGrace
}

// resolveUnknownIfAbsent transitions an UNKNOWN intent to NOT_FOUND only when
// Binance confirms -2013 and open orders, recent fills, and position vs tracked
// size all show the order never executed. Ambiguity keeps UNKNOWN.
// While the grace window is still open, -2013 is not treated as absence.
func (s *Service) resolveUnknownIfAbsent(ctx context.Context, symbol, clientID string, reduceOnly bool) (bool, error) {
	if !s.unknownGraceElapsed(clientID) {
		return false, nil
	}
	q, err := s.Client.GetOrder(ctx, symbol, clientID, 0)
	if err == nil && q != nil {
		return false, nil
	}
	if err != nil && !binanceex.IsOrderDoesNotExist(err) {
		return false, err
	}

	opens, oerr := s.Client.OpenOrders(ctx, symbol)
	if oerr != nil {
		return false, oerr
	}
	for _, o := range opens {
		if o.ClientOrderID == clientID {
			return false, nil
		}
	}
	algos, aerr := s.Client.OpenAlgoOrders(ctx, symbol)
	if aerr != nil {
		return false, aerr
	}
	for _, o := range algos {
		if o.ClientAlgoID == clientID {
			return false, nil
		}
	}

	since := s.intentCreatedAt(clientID)
	startMs := since.Add(-2 * time.Second).UnixMilli()
	if since.IsZero() || startMs <= 0 {
		startMs = time.Now().Add(-2 * config.UnknownNotFoundGrace).UnixMilli()
	}
	hist, herr := s.Client.AllOrdersSince(ctx, symbol, startMs)
	if herr != nil {
		return false, herr
	}
	for _, o := range hist {
		if o.ClientOrderID == clientID {
			// The client ID exists on the exchange book or history, so -2013 is
			// not proof of absence. A fill is especially conclusive.
			return false, nil
		}
	}
	trades, terr := s.Client.UserTradesSince(ctx, symbol, 0, startMs)
	if terr != nil {
		return false, terr
	}
	for _, tr := range trades {
		if tr.OrderID <= 0 {
			continue
		}
		ord, oerr := s.Client.GetOrder(ctx, symbol, "", tr.OrderID)
		if oerr != nil {
			if binanceex.IsOrderDoesNotExist(oerr) {
				continue
			}
			return false, oerr
		}
		if ord != nil && ord.ClientOrderID == clientID {
			return false, nil
		}
	}

	liveQty, _, perr := s.exchangePosition(ctx, symbol)
	if perr != nil {
		return false, perr
	}
	tracked, _ := s.ownedQty(symbol)
	if reduceOnly {
		if math.Abs(math.Abs(liveQty)-tracked) > 1e-8 {
			return false, nil
		}
	} else if math.Abs(liveQty) > 1e-8 || tracked > 1e-8 {
		return false, nil
	}

	if jerr := s.journalOutcome(clientID, UnknownNotFoundReason, StateNotFound, 0, 0, 0, 0); jerr != nil {
		return false, jerr
	}
	return true, nil
}

func (s *Service) queryOrder(ctx context.Context, symbol, clientID string, orderID int64) (*binanceex.OrderResponse, error) {
	var last error
	for i := 0; i < 5; i++ {
		ord, err := s.Client.GetOrder(ctx, symbol, clientID, orderID)
		if err == nil {
			return ord, nil
		}
		last = err
		if binanceex.IsOrderDoesNotExist(err) && i == 4 {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, err
		}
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

func (s *Service) unresolvedCloseID(symbol string) (string, error) {
	if id := s.pendingCloseID(symbol); id != "" {
		return id, nil
	}
	if s.Journal == nil {
		return "", fmt.Errorf("order journal unavailable")
	}
	id, err := s.Journal.LookupUnresolvedClose(symbol)
	if err != nil {
		return "", fmt.Errorf("order journal unresolved close lookup failed: %w", err)
	}
	if id != "" {
		s.setPendingClose(symbol, id)
	}
	return id, nil
}

func (s *Service) reconcileCloseOrder(ctx context.Context, symbol, clientID string) (*binanceex.OrderResponse, error) {
	q, err := s.Client.GetOrder(ctx, symbol, clientID, 0)
	if err == nil {
		return q, nil
	}
	if !binanceex.IsOrderDoesNotExist(err) {
		q, err = s.queryOrder(ctx, symbol, clientID, 0)
		if err == nil {
			return q, nil
		}
		if !binanceex.IsOrderDoesNotExist(err) {
			jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
			return nil, journalUnknownError(clientID, symbol, err, jerr)
		}
	}
	if !s.unknownGraceElapsed(clientID) {
		jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
		return nil, journalUnknownError(clientID, symbol, err, jerr)
	}
	q, err = s.queryOrder(ctx, symbol, clientID, 0)
	if err == nil {
		return q, nil
	}
	if !binanceex.IsOrderDoesNotExist(err) {
		jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
		return nil, journalUnknownError(clientID, symbol, err, jerr)
	}
	resolved, rerr := s.resolveUnknownIfAbsent(ctx, symbol, clientID, true)
	if rerr != nil {
		jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
		return nil, journalUnknownError(clientID, symbol, rerr, jerr)
	}
	if resolved {
		s.clearPendingClose(symbol)
		return nil, fmt.Errorf("%s", UnknownNotFoundReason)
	}
	jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
	return nil, journalUnknownError(clientID, symbol, err, jerr)
}

func (s *Service) verifiedCloseFill(ctx context.Context, symbol, clientID string, resp *binanceex.OrderResponse) (float64, int64, string, error) {
	ord := resp
	if ord == nil || binanceex.ParseFloat(ord.ExecutedQty) <= 0 || ord.OrderID == 0 {
		q, err := s.queryOrder(ctx, symbol, clientID, 0)
		if err != nil {
			return 0, 0, "", err
		}
		ord = q
	}
	filled := binanceex.ParseFloat(ord.ExecutedQty)
	if trades, err := s.Client.UserTrades(ctx, symbol, ord.OrderID); err == nil && len(trades) > 0 {
		var qty float64
		for _, t := range trades {
			qty += binanceex.ParseFloat(t.Qty)
		}
		if qty > 0 {
			filled = qty
		}
	}
	return filled, ord.OrderID, ord.Status, nil
}

func (s *Service) rearmProtectiveIfNeeded(ctx context.Context, symbol string, side model.Side) error {
	remain, ok := s.ownedQty(symbol)
	if !ok || remain <= 1e-12 {
		return s.CancelProtectiveOrders(ctx, symbol)
	}
	algos, err := s.Client.OpenAlgoOrders(ctx, symbol)
	if err != nil {
		return err
	}
	for _, o := range algos {
		if IsAegisClientOrderID(o.ClientAlgoID) && isProtectiveType(o.EffectiveType(), o.ReduceOnly, o.ClosePosition) {
			return nil
		}
	}
	return fmt.Errorf("protective stop missing after incomplete close on %s remaining %.8f", symbol, remain)
}

// EmergencyFlatten sends a reduce-only market order for the Aegis-owned remaining qty.
// Close size is capped to min(|aegisTrackedQty|, |exchangePosAmt|) in Aegis's tracked
// direction and never flattens unrelated quantity on the same symbol.
// Protective SL/TP stay armed until the close fill is verified and the position is reduced/flat.
func (s *Service) EmergencyFlatten(ctx context.Context, symbol string, side model.Side, qty float64) error {
	if s.Client == nil {
		return fmt.Errorf("binance client not configured")
	}
	owned, hasOwned := s.ownedSnapshot(symbol)
	if !hasOwned || owned.Qty <= 0 {
		return nil
	}
	deadline := time.Now().Add(config.FlattenTimeout)
	var lastErr error
	remain := owned.Qty
	if qty > 0 && qty < remain {
		remain = qty
	}
	startRemain := remain
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		if unresolved, uerr := s.unresolvedCloseID(symbol); uerr != nil {
			return uerr
		} else if unresolved != "" {
			ord, rerr := s.reconcileCloseOrder(ctx, symbol, unresolved)
			if rerr != nil {
				if IsUnknown(rerr) {
					_ = s.rearmProtectiveIfNeeded(ctx, symbol, side)
					return rerr
				}
				lastErr = rerr
				continue
			}
			filled, orderID, status, verr := s.verifiedCloseFill(ctx, symbol, unresolved, ord)
			if verr != nil {
				jerr := s.journalOutcome(unresolved, StateUnknown, StateUnknown, 0, 0, 0, 0)
				_ = s.rearmProtectiveIfNeeded(ctx, symbol, side)
				return journalUnknownError(unresolved, symbol, verr, jerr)
			}
			s.recordCloseOrder(symbol, unresolved, orderID)
			if filled > 0 {
				s.reduceOwned(symbol, filled)
				remain -= filled
			}
			intent := StateFailed
			if filled > 0 {
				intent = StateFilled
			}
			if jerr := s.journalOutcome(unresolved, status, intent, orderID, 0, filled, 0); jerr != nil {
				return jerr
			}
			s.clearPendingClose(symbol)
			liveQty, _, perr := s.exchangePosition(ctx, symbol)
			if filled > 0 && remain <= 1e-12 {
				liveQty, perr = s.waitExchangeFlat(ctx, symbol)
			} else if filled > 0 {
				liveQty, perr = s.confirmClosePosition(ctx, symbol, liveQty+filled, filled)
			}
			if perr != nil {
				return perr
			}
			if math.Abs(liveQty) < 1e-12 || remain <= 1e-12 {
				s.clearOwned(symbol)
				_ = s.CancelProtectiveOrders(ctx, symbol)
				return nil
			}
			if err := s.rearmProtectiveIfNeeded(ctx, symbol, side); err != nil {
				return err
			}
			continue
		}

		liveQty, liveSide, err := s.exchangePosition(ctx, symbol)
		if err != nil {
			lastErr = err
			time.Sleep(300 * time.Millisecond)
			continue
		}
		if math.Abs(liveQty) < 1e-12 {
			s.clearOwned(symbol)
			_ = s.CancelProtectiveOrders(ctx, symbol)
			return nil
		}
		if remain <= 1e-12 {
			s.clearOwned(symbol)
			_ = s.CancelProtectiveOrders(ctx, symbol)
			return nil
		}
		useQty, useSide, ok := s.aegisCloseQty(symbol, liveQty, liveSide, side, remain)
		if !ok {
			if remain < startRemain || remain <= 1e-12 {
				s.clearOwned(symbol)
				_ = s.CancelProtectiveOrders(ctx, symbol)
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
		s.setPendingClose(symbol, clientID)
		if jerr := s.journalIntent(symbol, closeSide(useSide), "MARKET", clientID, 0, rounded, true); jerr != nil {
			s.clearPendingClose(symbol)
			return jerr
		}
		p := url.Values{}
		p.Set("symbol", symbol)
		p.Set("side", closeSide(useSide))
		p.Set("type", "MARKET")
		p.Set("reduceOnly", "true")
		p.Set("newClientOrderId", clientID)
		p.Set("quantity", qtyStr)
		resp, perr := s.placeOrder(ctx, p)
		if perr != nil {
			q, qerr := s.queryOrder(ctx, symbol, clientID, 0)
			if qerr != nil {
				jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
				_ = s.rearmProtectiveIfNeeded(ctx, symbol, useSide)
				return journalUnknownError(clientID, symbol, fmt.Errorf("%v (query: %v)", perr, qerr), jerr)
			}
			resp = q
		}
		filled, orderID, status, verr := s.verifiedCloseFill(ctx, symbol, clientID, resp)
		if verr != nil {
			jerr := s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
			_ = s.rearmProtectiveIfNeeded(ctx, symbol, useSide)
			return journalUnknownError(clientID, symbol, verr, jerr)
		}
		s.recordCloseOrder(symbol, clientID, orderID)
		if filled <= 0 {
			if jerr := s.journalOutcome(clientID, status, StateFailed, orderID, 0, 0, 0); jerr != nil {
				return jerr
			}
			s.clearPendingClose(symbol)
			lastErr = fmt.Errorf("close not filled: %s", status)
			if err := s.rearmProtectiveIfNeeded(ctx, symbol, useSide); err != nil {
				return err
			}
			time.Sleep(300 * time.Millisecond)
			continue
		}
		intent := StateFilled
		if jerr := s.journalOutcome(clientID, status, intent, orderID, 0, filled, 0); jerr != nil {
			s.reduceOwned(symbol, filled)
			return jerr
		}
		s.clearPendingClose(symbol)
		s.reduceOwned(symbol, filled)
		remain -= filled
		liveAfter, aerr := s.confirmClosePosition(ctx, symbol, liveQty, filled)
		if aerr != nil {
			return aerr
		}
		ownedLeft, still := s.ownedQty(symbol)
		if math.Abs(liveAfter) < 1e-12 || !still || ownedLeft <= 1e-12 || remain <= 1e-12 {
			s.clearOwned(symbol)
			_ = s.CancelProtectiveOrders(ctx, symbol)
			return nil
		}
		if err := s.rearmProtectiveIfNeeded(ctx, symbol, useSide); err != nil {
			return err
		}
		time.Sleep(300 * time.Millisecond)
	}
	liveQty, liveSide, err := s.exchangePosition(ctx, symbol)
	if err == nil && math.Abs(liveQty) >= 1e-12 {
		liveQty, err = s.waitExchangeFlat(ctx, symbol)
		if err == nil && math.Abs(liveQty) < 1e-12 {
			s.clearOwned(symbol)
			_ = s.CancelProtectiveOrders(ctx, symbol)
			return nil
		}
		liveQty, liveSide, err = s.exchangePosition(ctx, symbol)
	}
	if err == nil && math.Abs(liveQty) < 1e-12 {
		s.clearOwned(symbol)
		_ = s.CancelProtectiveOrders(ctx, symbol)
		return nil
	}
	if remain <= 1e-12 {
		s.clearOwned(symbol)
		_ = s.CancelProtectiveOrders(ctx, symbol)
		return nil
	}
	if _, _, ok := s.aegisCloseQty(symbol, liveQty, liveSide, side, remain); err == nil && !ok && math.Abs(liveQty) > 1e-12 {
		if ownedLeft, still := s.ownedQty(symbol); !still || ownedLeft <= 1e-12 {
			_ = s.CancelProtectiveOrders(ctx, symbol)
			return nil
		}
	}
	_ = s.rearmProtectiveIfNeeded(ctx, symbol, side)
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

// WaitExchangePosition polls Demo/live positionRisk until the predicate holds
// or the bounded retry window expires. Binance positionRisk can lag briefly
// after a market fill.
func (s *Service) WaitExchangePosition(ctx context.Context, symbol string, done func(qty float64) bool) (float64, model.Side, error) {
	var lastQty float64
	var lastSide model.Side
	var lastErr error
	for i := 0; i < 5; i++ {
		qty, side, err := s.exchangePosition(ctx, symbol)
		if err == nil {
			lastQty, lastSide, lastErr = qty, side, nil
			if done == nil || done(qty) {
				return qty, side, nil
			}
		} else {
			lastErr = err
		}
		if i == 4 {
			break
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return lastQty, lastSide, lastErr
			}
			return lastQty, lastSide, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	if lastErr != nil {
		return lastQty, lastSide, lastErr
	}
	return lastQty, lastSide, nil
}

func (s *Service) waitExchangeFlat(ctx context.Context, symbol string) (float64, error) {
	qty, _, err := s.WaitExchangePosition(ctx, symbol, func(q float64) bool {
		return math.Abs(q) < 1e-8
	})
	return qty, err
}

func (s *Service) confirmClosePosition(ctx context.Context, symbol string, beforeQty, filled float64) (float64, error) {
	wantMax := math.Abs(beforeQty) - filled
	if wantMax < 0 {
		wantMax = 0
	}
	qty, _, err := s.WaitExchangePosition(ctx, symbol, func(q float64) bool {
		return math.Abs(q) <= wantMax+1e-8
	})
	return qty, err
}


func (s *Service) openOwnedOrderBook(ctx context.Context) ([]binanceex.OrderResponse, []binanceex.AlgoOrderResponse, error) {
	if s == nil || s.Client == nil {
		return nil, nil, fmt.Errorf("binance client not configured")
	}
	syms := s.OwnedSymbols()
	if len(syms) == 0 {
		orders, err := s.Client.OpenOrders(ctx, "")
		if err != nil {
			return nil, nil, err
		}
		algos, err := s.Client.OpenAlgoOrders(ctx, "")
		return orders, algos, err
	}
	var orders []binanceex.OrderResponse
	var algos []binanceex.AlgoOrderResponse
	for _, sym := range syms {
		part, err := s.Client.OpenOrders(ctx, sym)
		if err != nil {
			return nil, nil, err
		}
		orders = append(orders, part...)
		apart, err := s.Client.OpenAlgoOrders(ctx, sym)
		if err != nil {
			return nil, nil, err
		}
		algos = append(algos, apart...)
	}
	return orders, algos, nil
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
	orders, algos, err := s.openOwnedOrderBook(ctx)
	if err != nil {
		return err
	}
	owned := map[string]bool{}
	for _, sym := range s.OwnedSymbols() {
		owned[sym] = true
	}
	for _, o := range orders {
		if !IsAegisClientOrderID(o.ClientOrderID) {
			continue
		}
		if isProtectiveType(o.Type, o.ReduceOnly, o.ClosePosition) {
			continue
		}
		_ = s.Client.CancelOrder(ctx, o.Symbol, o.OrderID)
	}
	for _, o := range algos {
		if !IsAegisClientOrderID(o.ClientAlgoID) {
			continue
		}
		if isProtectiveType(o.EffectiveType(), o.ReduceOnly, o.ClosePosition) {
			continue
		}
		_ = s.Client.CancelAlgoOrder(ctx, o.AlgoID)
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
		open, openAlgo, _ := s.openOwnedOrderBook(ctx)
		aegisLeft := 0
		for _, o := range open {
			if !IsAegisClientOrderID(o.ClientOrderID) {
				continue
			}
			if left > 0 && isProtectiveType(o.Type, o.ReduceOnly, o.ClosePosition) {
				aegisLeft++
				continue
			}
			aegisLeft++
			_ = s.Client.CancelOrder(ctx, o.Symbol, o.OrderID)
		}
		for _, o := range openAlgo {
			if !IsAegisClientOrderID(o.ClientAlgoID) {
				continue
			}
			if left > 0 && isProtectiveType(o.EffectiveType(), o.ReduceOnly, o.ClosePosition) {
				aegisLeft++
				continue
			}
			aegisLeft++
			_ = s.Client.CancelAlgoOrder(ctx, o.AlgoID)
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
	return s.ReconcileCloseByOrders(ctx, symbol, side, 0, s.LastCloseOrderID(symbol), entryTimeMs, time.Now().UnixMilli())
}

// ReconcileCloseByOrders matches fills and commissions strictly by entry and close order IDs.
// Funding is scoped to the position open-to-close window.
func (s *Service) ReconcileCloseByOrders(ctx context.Context, symbol string, side model.Side, entryOrderID, closeOrderID, entryTimeMs, closeTimeMs int64) (CloseFill, error) {
	var out CloseFill
	if s.Client == nil {
		return out, fmt.Errorf("binance client not configured")
	}
	if closeOrderID <= 0 {
		closeOrderID = s.LastCloseOrderID(symbol)
	}
	if closeOrderID <= 0 {
		return out, fmt.Errorf("close order id required for exact fill accounting")
	}
	closeTrades, err := s.Client.UserTrades(ctx, symbol, closeOrderID)
	if err != nil {
		return out, err
	}
	var closeNotional, closeQty, fees, realized float64
	for _, t := range closeTrades {
		if t.OrderID != 0 && t.OrderID != closeOrderID {
			continue
		}
		q := binanceex.ParseFloat(t.Qty)
		fees += binanceex.ParseFloat(t.Commission)
		realized += binanceex.ParseFloat(t.RealizedPnl)
		closeQty += q
		closeNotional += binanceex.ParseFloat(t.Price) * q
	}
	if closeQty <= 0 {
		return out, fmt.Errorf("no closing fills for %s orderId %d", symbol, closeOrderID)
	}
	if entryOrderID > 0 {
		entryTrades, eerr := s.Client.UserTrades(ctx, symbol, entryOrderID)
		if eerr != nil {
			return out, eerr
		}
		for _, t := range entryTrades {
			if t.OrderID != 0 && t.OrderID != entryOrderID {
				continue
			}
			fees += binanceex.ParseFloat(t.Commission)
		}
	}
	out.ExitPrice = closeNotional / closeQty
	out.Quantity = closeQty
	out.Fees = fees
	out.Realized = realized
	out.CloseOrderID = closeOrderID

	if entryTimeMs <= 0 {
		return out, fmt.Errorf("entry time required to scope funding")
	}
	if closeTimeMs <= 0 {
		closeTimeMs = time.Now().UnixMilli()
	}
	income, ierr := s.Client.Income(ctx, symbol, "FUNDING_FEE", entryTimeMs)
	if ierr != nil {
		return out, fmt.Errorf("funding income query failed: %w", ierr)
	}
	for _, rec := range income {
		if rec.Time > 0 && (rec.Time < entryTimeMs || rec.Time > closeTimeMs) {
			continue
		}
		out.Funding += binanceex.ParseFloat(rec.Income)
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

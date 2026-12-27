package execution

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/model"
)

// RestingResult is a GTC limit that may still be working.
type RestingResult struct {
	OrderID       int64
	ClientOrderID string
	FilledQty     float64
	FilledPx      float64
	OrigQty       float64
	Status        string
	Fees          float64
}

func PolarClientOrderID(postID string) string {
	id := "ae_p_" + strings.TrimSpace(postID)
	if len(id) > 36 {
		id = id[:36]
	}
	return id
}

// PlaceRestingLimit submits a GTC LIMIT at the posted price and returns without
// waiting for a fill. Ambiguous submission stays UNKNOWN.
func (s *Service) PlaceRestingLimit(ctx context.Context, req EntryRequest, clientID string) (*RestingResult, error) {
	metaCtx, cancelMeta := metadataContext(ctx)
	defer cancelMeta()
	if err := s.EnsureReady(metaCtx, req.Symbol); err != nil {
		return nil, err
	}
	f, err := s.filters(req.Symbol)
	if err != nil {
		return nil, err
	}
	qtyStr, pxStr, qty, price, err := binanceex.NormalizeOrderQtyPrice(f, req.Quantity, req.LimitPrice, false)
	if err != nil {
		return nil, err
	}
	if clientID == "" {
		clientID = s.nextClientOrderID(PrefixEntry, req.Symbol)
	}

	unresolved, uerr := s.unresolvedClientID(req.Symbol)
	if uerr != nil {
		return nil, uerr
	}
	if unresolved != "" && unresolved != clientID {
		return nil, fmt.Errorf("unresolved order %s still open for %s", unresolved, req.Symbol)
	}
	if unresolved == clientID {
		return s.QueryResting(ctx, req.Symbol, clientID)
	}

	s.setPending(req.Symbol, clientID)
	if jerr := s.journalIntent(req.Symbol, openSide(req.Side), "LIMIT", clientID, price, qty, false); jerr != nil {
		s.mu.Lock()
		delete(s.pending, req.Symbol)
		s.mu.Unlock()
		return nil, jerr
	}

	p := url.Values{}
	p.Set("symbol", req.Symbol)
	p.Set("side", openSide(req.Side))
	p.Set("type", "LIMIT")
	p.Set("timeInForce", "GTC")
	p.Set("quantity", qtyStr)
	p.Set("price", pxStr)
	p.Set("newClientOrderId", clientID)

	placeCtx, cancel := context.WithTimeout(ctx, config.EntryTimeout)
	resp, err := s.placeOrder(placeCtx, p)
	cancel()
	if err != nil {
		q, qerr := s.queryOrder(ctx, req.Symbol, clientID, 0)
		if qerr != nil {
			if binanceex.IsDefiniteReject(err) && binanceex.IsOrderDoesNotExist(qerr) {
				_ = s.journalOutcome(clientID, StateFailed, StateFailed, 0, 0, 0, 0)
				s.mu.Lock()
				delete(s.pending, req.Symbol)
				s.mu.Unlock()
				return nil, err
			}
			_ = s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
			return nil, journalUnknownError(clientID, req.Symbol, err, qerr)
		}
		resp = q
	}
	return s.finalizeRestingSnapshot(ctx, req.Symbol, req.Side, clientID, resp)
}

// QueryResting reads the current exchange state of a resting entry.
func (s *Service) QueryResting(ctx context.Context, symbol, clientID string) (*RestingResult, error) {
	q, err := s.queryOrder(ctx, symbol, clientID, 0)
	if err != nil {
		if binanceex.IsOrderDoesNotExist(err) {
			if !s.unknownGraceElapsed(clientID) {
				_ = s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
				return nil, journalUnknownError(clientID, symbol, err, nil)
			}
		}
		_ = s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
		return nil, &UnknownError{ClientOrderID: clientID, Symbol: symbol, Cause: err}
	}
	side := model.SideShort
	if strings.EqualFold(q.Side, "BUY") {
		side = model.SideLong
	}
	return s.finalizeRestingSnapshot(ctx, symbol, side, clientID, q)
}

// CancelResting cancels a working entry and returns the final fill snapshot.
func (s *Service) CancelResting(ctx context.Context, symbol, clientID string) (*RestingResult, error) {
	if s.Client == nil {
		return nil, fmt.Errorf("binance execution client not configured")
	}
	if err := s.Client.CancelOrderByClientID(ctx, symbol, clientID); err != nil && !binanceex.IsOrderDoesNotExist(err) {
		q, qerr := s.queryOrder(ctx, symbol, clientID, 0)
		if qerr != nil {
			_ = s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
			return nil, journalUnknownError(clientID, symbol, err, qerr)
		}
		side := model.SideShort
		if strings.EqualFold(q.Side, "BUY") {
			side = model.SideLong
		}
		return s.finalizeRestingSnapshot(ctx, symbol, side, clientID, q)
	}
	return s.QueryResting(ctx, symbol, clientID)
}

func (s *Service) finalizeRestingSnapshot(ctx context.Context, symbol string, side model.Side, clientID string, ord *binanceex.OrderResponse) (*RestingResult, error) {
	if ord == nil {
		_ = s.journalOutcome(clientID, StateUnknown, StateUnknown, 0, 0, 0, 0)
		return nil, &UnknownError{ClientOrderID: clientID, Symbol: symbol, Cause: fmt.Errorf("empty order snapshot")}
	}
	res := &RestingResult{
		OrderID: ord.OrderID, ClientOrderID: clientID,
		FilledQty: binanceex.ParseFloat(ord.ExecutedQty),
		FilledPx:  binanceex.ParseFloat(ord.AvgPrice),
		OrigQty:   binanceex.ParseFloat(ord.OrigQty),
		Status:    ord.Status,
	}
	if fill := s.resultFromOrder(ctx, symbol, ord); fill != nil && fill.FilledQty > 0 {
		res.FilledQty = fill.FilledQty
		res.FilledPx = fill.FilledPx
		res.Fees = fill.Fees
	}
	st := strings.ToUpper(ord.Status)
	switch st {
	case "NEW", "PARTIALLY_FILLED":
		if err := s.journalOutcome(clientID, ord.Status, StatePending, ord.OrderID, res.FilledPx, res.FilledQty, res.Fees); err != nil {
			return res, err
		}
		s.setPending(symbol, clientID)
		if res.FilledQty > 0 {
			s.markOwned(symbol, side, res.FilledQty)
		}
		return res, nil
	case "FILLED":
		if err := s.journalOutcome(clientID, ord.Status, StateFilled, ord.OrderID, res.FilledPx, res.FilledQty, res.Fees); err != nil {
			s.markOwned(symbol, side, res.FilledQty)
			return res, err
		}
		s.markOwned(symbol, side, res.FilledQty)
		s.mu.Lock()
		delete(s.pending, symbol)
		s.mu.Unlock()
		return res, nil
	case "CANCELED", "EXPIRED", "REJECTED":
		intent := StateFailed
		if res.FilledQty > 0 {
			intent = StateFilled
			s.markOwned(symbol, side, res.FilledQty)
		}
		if err := s.journalOutcome(clientID, ord.Status, intent, ord.OrderID, res.FilledPx, res.FilledQty, res.Fees); err != nil {
			return res, err
		}
		s.mu.Lock()
		delete(s.pending, symbol)
		s.mu.Unlock()
		return res, nil
	default:
		_ = s.journalOutcome(clientID, StateUnknown, StateUnknown, ord.OrderID, res.FilledPx, res.FilledQty, res.Fees)
		return res, &UnknownError{ClientOrderID: clientID, Symbol: symbol, Cause: fmt.Errorf("unexpected status %s", ord.Status)}
	}
}

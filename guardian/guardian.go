package guardian

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"encore.app/binanceex"
	"encore.app/execution"
	"encore.app/model"
)

type CheckResult struct {
	OK        bool
	Details   string
	Action    string
	Symbol    string
	Transient bool
}

type Service struct {
	Client    *binanceex.Client
	Execution *execution.Service

	unexpectedMu   sync.Mutex
	lastUnexpected time.Time
}

func New(client *binanceex.Client, exec *execution.Service) *Service {
	return &Service{Client: client, Execution: exec}
}

type InternalPosition struct {
	ID                 int64
	Symbol             string
	Side               model.Side
	Quantity           float64
	RemainingQty       float64
	EntryPrice         float64
	StopPrice          float64
	TakeProfitPrice    float64
	EntryTime          int64 // unix ms
	HasStop            bool
	StopOrderID        int64
	TPOrderID          int64
	Playbook           string
	StrengthAtEntry    int
	Session            string
	ExitPhase          string
	PeakR              float64
	PartialPct         float64
	ATRAtEntry         float64
	RiskUSD            float64
	TargetRR           float64
	MaxHoldHours       float64
	Paper              bool
	Status             string
	Fees               float64
	Unprotected        bool
	EntryOrderID       int64
	EntryClientOrderID string
	CloseOrderID       int64
	CloseClientOrderID string
}

func remaining(pos *InternalPosition) float64 {
	if pos == nil {
		return 0
	}
	if pos.RemainingQty > 0 {
		return pos.RemainingQty
	}
	return pos.Quantity
}

func isStopOrder(o binanceex.OrderResponse) bool {
	t := strings.ToUpper(o.Type)
	return t == "STOP_MARKET" || t == "STOP"
}

func matchingStop(orders []binanceex.OrderResponse, pos *InternalPosition) (binanceex.OrderResponse, bool) {
	want := remaining(pos)
	close := "SELL"
	if pos.Side == model.SideShort {
		close = "BUY"
	}
	for _, o := range orders {
		if o.Symbol != pos.Symbol || !isStopOrder(o) {
			continue
		}
		if !o.ReduceOnly && !o.ClosePosition {
			continue
		}
		if o.Side != "" && !strings.EqualFold(o.Side, close) {
			continue
		}
		qty := binanceex.ParseFloat(o.OrigQty)
		if qty <= 0 {
			qty = binanceex.ParseFloat(o.ExecutedQty)
		}
		if o.ClosePosition || math.Abs(qty-want) <= 1e-6 || qty+1e-9 >= want {
			return o, true
		}
	}
	return binanceex.OrderResponse{}, false
}

func (g *Service) exchangePositions(ctx context.Context, symbol string) ([]binanceex.PositionRisk, error) {
	if g.Client == nil {
		return nil, fmt.Errorf("no_binance_client")
	}
	return g.Client.PositionRisk(ctx, symbol)
}

func nonZeroPositions(risks []binanceex.PositionRisk) []binanceex.PositionRisk {
	var out []binanceex.PositionRisk
	for _, r := range risks {
		if math.Abs(binanceex.ParseFloat(r.PositionAmt)) > 1e-12 {
			out = append(out, r)
		}
	}
	return out
}

// Verify polls Binance positions and open orders. It must run even when pos is nil.
func (g *Service) Verify(ctx context.Context, pos *InternalPosition) CheckResult {
	if pos != nil && pos.Paper {
		return CheckResult{OK: true, Details: "paper_simulated"}
	}
	if g.Client == nil {
		if pos == nil {
			return CheckResult{OK: true, Details: "flat_no_client"}
		}
		return CheckResult{OK: false, Details: "no_binance_client", Action: "pause"}
	}
	// When a position is already known, keep every signed read on that symbol.
	// Account-wide positionRisk / openOrders / openAlgoOrders are reserved for
	// the flat check, where a naked owned position could hide on another symbol.
	riskSymbol := ""
	orderSymbol := ""
	if pos != nil {
		riskSymbol = pos.Symbol
		orderSymbol = pos.Symbol
	}
	var (
		risks    []binanceex.PositionRisk
		orders   []binanceex.OrderResponse
		riskErr  error
		orderErr error
		wg       sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		risks, riskErr = g.exchangePositions(ctx, riskSymbol)
	}()
	go func() {
		defer wg.Done()
		orders, orderErr = g.Client.OpenOrdersAndAlgo(ctx, orderSymbol)
	}()
	wg.Wait()
	if riskErr != nil {
		return CheckResult{OK: false, Details: fmt.Sprintf("position_risk_err: %v", riskErr), Action: "pause", Transient: binanceex.IsTransientReadError(riskErr)}
	}
	if orderErr != nil {
		return CheckResult{OK: false, Details: fmt.Sprintf("open_orders_err: %v", orderErr), Action: "pause", Transient: binanceex.IsTransientReadError(orderErr)}
	}
	live := nonZeroPositions(risks)

	if pos == nil {
		ownedLive := g.ownedLivePositions(live, orders)
		if len(ownedLive) == 0 {
			return CheckResult{OK: true, Details: "flat"}
		}
		return CheckResult{
			OK: false, Details: fmt.Sprintf("naked_exchange_position %s amt=%s", ownedLive[0].Symbol, ownedLive[0].PositionAmt),
			Action: "emergency_close", Symbol: ownedLive[0].Symbol,
		}
	}

	var exchQty float64
	for _, r := range live {
		if r.Symbol == pos.Symbol {
			exchQty = binanceex.ParseFloat(r.PositionAmt)
			break
		}
	}
	if math.Abs(exchQty) < 1e-12 {
		return CheckResult{OK: false, Details: "exchange_flat_internal_open", Action: "reconcile_close", Symbol: pos.Symbol}
	}
	want := remaining(pos)
	signed := want
	if pos.Side == model.SideShort {
		signed = -want
	}
	sameDirection := (signed > 0 && exchQty > 0) || (signed < 0 && exchQty < 0)
	if sameDirection && math.Abs(exchQty)+1e-9 >= math.Abs(signed) {
		// Extra same-direction exchange qty is unrelated/manual size on the shared One-Way position.
	} else if math.Abs(exchQty-signed) > 1e-6 {
		return CheckResult{OK: false, Details: fmt.Sprintf("qty_mismatch internal=%.6f exchange=%.6f", signed, exchQty), Action: "emergency_close", Symbol: pos.Symbol}
	}
	if !pos.HasStop || pos.StopPrice <= 0 {
		return CheckResult{OK: false, Details: "missing_stop", Action: "emergency_close", Symbol: pos.Symbol}
	}
	if _, ok := matchingStop(orders, pos); !ok {
		return CheckResult{OK: false, Details: "missing_exchange_stop", Action: "emergency_close", Symbol: pos.Symbol}
	}
	if unexpected := g.unexpectedOtherPosition(ctx, pos.Symbol); unexpected != "" {
		return CheckResult{OK: false, Details: unexpected, Action: "pause", Symbol: pos.Symbol, Transient: true}
	}
	return CheckResult{OK: true, Details: "ok", Symbol: pos.Symbol}
}

func (g *Service) unexpectedOtherPosition(ctx context.Context, knownSymbol string) string {
	if g == nil || g.Client == nil || knownSymbol == "" {
		return ""
	}
	g.unexpectedMu.Lock()
	if !g.lastUnexpected.IsZero() && time.Since(g.lastUnexpected) < 15*time.Second {
		g.unexpectedMu.Unlock()
		return ""
	}
	g.lastUnexpected = time.Now()
	g.unexpectedMu.Unlock()

	uctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	risks, err := g.Client.PositionRisk(uctx, "")
	if err != nil {
		// Known-symbol protection was already verified. A failed account-wide
		// scan is reported by dashboard reads as unverified; retry next window.
		return ""
	}
	for _, r := range nonZeroPositions(risks) {
		if r.Symbol != knownSymbol {
			return fmt.Sprintf("unexpected_exchange_position %s amt=%s", r.Symbol, r.PositionAmt)
		}
	}
	return ""
}

func (g *Service) ownedLivePositions(live []binanceex.PositionRisk, orders []binanceex.OrderResponse) []binanceex.PositionRisk {
	owned := map[string]bool{}
	if g.Execution != nil {
		for _, sym := range g.Execution.OwnedSymbols() {
			owned[sym] = true
		}
	}
	for _, o := range orders {
		if execution.IsAegisClientOrderID(o.ClientOrderID) {
			owned[o.Symbol] = true
		}
	}
	var out []binanceex.PositionRisk
	for _, r := range live {
		if owned[r.Symbol] {
			out = append(out, r)
		}
	}
	return out
}

func (g *Service) HandleFailure(ctx context.Context, pos *InternalPosition, res CheckResult) error {
	if g.Execution == nil {
		return nil
	}
	if res.Action == "emergency_close" {
		if pos != nil {
			return g.Execution.EmergencyFlatten(ctx, pos.Symbol, pos.Side, remaining(pos))
		}
		if res.Symbol != "" {
			ownedQty := g.Execution.OwnedQty(res.Symbol)
			if ownedQty <= 0 {
				return g.Execution.FlattenOwned(ctx)
			}
			return g.Execution.EmergencyFlatten(ctx, res.Symbol, "", ownedQty)
		}
		return g.Execution.FlattenOwned(ctx)
	}
	return nil
}

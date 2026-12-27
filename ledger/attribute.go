package ledger

import (
	"math"
	"strings"
	"time"
)

// ExchangeFill is one Demo userTrade row used as attribution evidence.
type ExchangeFill struct {
	Symbol  string
	Side    string
	Qty     float64
	Price   float64
	OrderID int64
	Time    time.Time
}

// ClosedRoundTrip is a reconstructed Demo position that opened and later flattened.
type ClosedRoundTrip struct {
	Symbol       string
	Side         string
	Quantity     float64
	EntryPrice   float64
	ExitPrice    float64
	EntryTime    time.Time
	ExitTime     time.Time
	EntryOrderID int64
	CloseOrderID int64
}

// UnscopedClosedTrade is a historical closed trade that still lacks account provenance.
type UnscopedClosedTrade struct {
	ID           int64
	Symbol       string
	Side         string
	Quantity     float64
	EntryPrice   float64
	ExitPrice    float64
	EntryTime    time.Time
	ExitTime     time.Time
	EntryOrderID int64
	CloseOrderID int64
}

const (
	qtyTol   = 1e-6
	priceTol = 0.02
	timeTol  = 3 * time.Minute
)

// ReconstructClosedRoundTrips rebuilds flattened Demo positions from fills.
// An open remainder, including the current SOL short, is not a closed trip.
func ReconstructClosedRoundTrips(fills []ExchangeFill) []ClosedRoundTrip {
	bySym := map[string][]ExchangeFill{}
	order := make([]string, 0)
	for _, f := range fills {
		sym := strings.ToUpper(strings.TrimSpace(f.Symbol))
		if sym == "" || f.Qty <= 0 {
			continue
		}
		if _, ok := bySym[sym]; !ok {
			order = append(order, sym)
		}
		f.Symbol = sym
		bySym[sym] = append(bySym[sym], f)
	}
	var out []ClosedRoundTrip
	for _, sym := range order {
		out = append(out, reconstructSymbol(sym, bySym[sym])...)
	}
	return out
}

func reconstructSymbol(symbol string, fills []ExchangeFill) []ClosedRoundTrip {
	var out []ClosedRoundTrip
	var pos float64
	var cur ClosedRoundTrip
	var entryNotional, exitNotional, entryQty, exitQty float64
	open := false
	for _, f := range fills {
		signed := f.Qty
		if strings.EqualFold(f.Side, "SELL") {
			signed = -f.Qty
		} else if !strings.EqualFold(f.Side, "BUY") {
			continue
		}
		if !open {
			if math.Abs(signed) <= qtyTol {
				continue
			}
			open = true
			cur = ClosedRoundTrip{
				Symbol:       symbol,
				EntryTime:    f.Time,
				EntryOrderID: f.OrderID,
			}
			if signed < 0 {
				cur.Side = "SHORT"
			} else {
				cur.Side = "LONG"
			}
			entryNotional, exitNotional, entryQty, exitQty = 0, 0, 0, 0
		}
		sameDirection := (pos >= 0 && signed > 0) || (pos <= 0 && signed < 0) || math.Abs(pos) <= qtyTol
		if sameDirection {
			entryNotional += f.Price * f.Qty
			entryQty += f.Qty
			if cur.EntryOrderID == 0 {
				cur.EntryOrderID = f.OrderID
			}
		} else {
			exitNotional += f.Price * f.Qty
			exitQty += f.Qty
			cur.CloseOrderID = f.OrderID
			cur.ExitTime = f.Time
		}
		pos += signed
		if open && math.Abs(pos) <= qtyTol {
			if entryQty > 0 {
				cur.Quantity = entryQty
				cur.EntryPrice = entryNotional / entryQty
			}
			if exitQty > 0 {
				cur.ExitPrice = exitNotional / exitQty
			}
			out = append(out, cur)
			open = false
			pos = 0
		}
	}
	return out
}

func normalizeSide(side string) string {
	s := strings.ToUpper(strings.TrimSpace(side))
	switch s {
	case "BUY", "LONG":
		return "LONG"
	case "SELL", "SHORT":
		return "SHORT"
	default:
		return s
	}
}

func closePrice(t UnscopedClosedTrade) float64 {
	return t.ExitPrice
}

// MatchRoundTrip returns the unique Demo round trip that proves this ledger row.
// Ambiguous or incomplete evidence returns ok=false.
func MatchRoundTrip(t UnscopedClosedTrade, trips []ClosedRoundTrip) (ClosedRoundTrip, bool) {
	var hits []ClosedRoundTrip
	wantSide := normalizeSide(t.Side)
	for _, trip := range trips {
		if !strings.EqualFold(trip.Symbol, t.Symbol) {
			continue
		}
		if normalizeSide(trip.Side) != wantSide {
			continue
		}
		if t.EntryOrderID > 0 && trip.EntryOrderID > 0 && t.EntryOrderID != trip.EntryOrderID {
			continue
		}
		// Order IDs are stronger evidence than reconstructed quantity. Demo fill
		// rounding can leave the ledger qty one lot away from the fill sum, and a
		// leftover dust close can move the reconstructed exit without changing
		// which Demo order opened the trade.
		if t.EntryOrderID > 0 && trip.EntryOrderID == t.EntryOrderID {
			hits = append(hits, trip)
			continue
		}
		if math.Abs(trip.Quantity-t.Quantity) > math.Max(qtyTol, t.Quantity*1e-6) {
			continue
		}
		if t.CloseOrderID > 0 && trip.CloseOrderID == t.CloseOrderID {
			hits = append(hits, trip)
			continue
		}
		if math.Abs(trip.EntryPrice-t.EntryPrice) > math.Max(priceTol, t.EntryPrice*1e-4) {
			continue
		}
		if t.ExitPrice > 0 && math.Abs(trip.ExitPrice-closePrice(t)) > math.Max(priceTol, t.ExitPrice*1e-4) {
			continue
		}
		if !t.EntryTime.IsZero() && trip.EntryTime.Sub(t.EntryTime).Abs() > timeTol {
			continue
		}
		if !t.ExitTime.IsZero() && !trip.ExitTime.IsZero() && trip.ExitTime.Sub(t.ExitTime).Abs() > timeTol {
			continue
		}
		hits = append(hits, trip)
	}
	if len(hits) != 1 {
		return ClosedRoundTrip{}, false
	}
	return hits[0], true
}

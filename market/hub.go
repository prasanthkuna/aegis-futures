package market

import (
	"sync"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
)

type Candle struct {
	Open, High, Low, Close, Volume float64
	OpenTime                       time.Time
	CloseTime                      time.Time
}

// SymbolState is a copyable market snapshot. Locks live on the Hub, not here,
// so returning/passing SymbolState by value does not copy a mutex.
type SymbolState struct {
	Symbol         string
	LastPrice      float64
	Bid            float64
	Ask            float64
	QuoteVolume24h float64
	SpreadBps      float64
	Candles5m      []Candle
	TakerBuyVol    float64
	TakerSellVol   float64
	FlowUpdated    time.Time
	// Binance context (OI/funding/positioning) — zero when unavailable.
	OpenInterest      float64
	OIDeltaPct        float64 // vs ~15m ago
	FundingRate       float64
	TakerBuySellRatio float64
	LongShortRatio    float64
	LastQuoteAt       time.Time
	LastKlineAt       time.Time
}

type lockedSymbol struct {
	mu sync.RWMutex
	st SymbolState
}

type Hub struct {
	mu      sync.RWMutex
	symbols map[string]*lockedSymbol
	btc5m   []float64
}

func NewHub() *Hub {
	return &Hub{symbols: make(map[string]*lockedSymbol)}
}

func (h *Hub) ensureLocked(symbol string) *lockedSymbol {
	h.mu.Lock()
	defer h.mu.Unlock()
	if st, ok := h.symbols[symbol]; ok {
		return st
	}
	st := &lockedSymbol{st: SymbolState{Symbol: symbol, Candles5m: make([]Candle, 0, config.SwingLookback+2)}}
	h.symbols[symbol] = st
	return st
}

// Ensure returns a pointer to live state. Callers must not retain it across Hub writes
// without the Hub's snapshot API; it exists for internal/bootstrap use.
func (h *Hub) Ensure(symbol string) *SymbolState {
	ls := h.ensureLocked(symbol)
	return &ls.st
}

func (h *Hub) OnAggTrade(t binanceex.AggTrade) {
	ls := h.ensureLocked(t.Symbol)
	ls.mu.Lock()
	ls.st.LastPrice = t.Price
	if t.IsBuyer {
		ls.st.TakerBuyVol += t.Quantity * t.Price
	} else {
		ls.st.TakerSellVol += t.Quantity * t.Price
	}
	ls.st.FlowUpdated = t.EventTime
	if !t.EventTime.IsZero() {
		ls.st.LastQuoteAt = t.EventTime
	} else {
		ls.st.LastQuoteAt = time.Now().UTC()
	}
	btc := t.Symbol == "BTCUSDT"
	price := t.Price
	ls.mu.Unlock()
	if btc {
		h.appendBTC(price)
	}
}

func (h *Hub) appendBTC(price float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.btc5m = append(h.btc5m, price)
	if len(h.btc5m) > 120 {
		h.btc5m = h.btc5m[len(h.btc5m)-120:]
	}
}

func (h *Hub) OnBookTicker(b binanceex.BookTicker) {
	ls := h.ensureLocked(b.Symbol)
	ls.mu.Lock()
	defer ls.mu.Unlock()
	ls.st.Bid, ls.st.Ask = b.BidPrice, b.AskPrice
	if b.BidPrice > 0 && b.AskPrice > 0 {
		mid := (b.BidPrice + b.AskPrice) / 2
		ls.st.SpreadBps = (b.AskPrice - b.BidPrice) / mid * 10000
		ls.st.LastPrice = mid
	}
	ls.st.LastQuoteAt = time.Now().UTC()
}

func (h *Hub) OnKline(k binanceex.Kline) {
	if !k.Closed {
		return
	}
	ls := h.ensureLocked(k.Symbol)
	ls.mu.Lock()
	defer ls.mu.Unlock()
	next := Candle{
		Open: k.Open, High: k.High, Low: k.Low, Close: k.Close,
		Volume: k.Volume, OpenTime: k.OpenTime, CloseTime: k.CloseTime,
	}
	replaced := false
	if n := len(ls.st.Candles5m); n > 0 {
		last := ls.st.Candles5m[n-1]
		if (!next.CloseTime.IsZero() && last.CloseTime.Equal(next.CloseTime)) ||
			(!next.OpenTime.IsZero() && last.OpenTime.Equal(next.OpenTime)) {
			ls.st.Candles5m[n-1] = next
			replaced = true
		}
	}
	if !replaced {
		ls.st.Candles5m = append(ls.st.Candles5m, next)
	}
	max := config.SwingLookback + 2
	if config.IsCoreSwingMode() || isCoreSymbol(k.Symbol) {
		max = config.CoreSwing5mKeep
	}
	if len(ls.st.Candles5m) > max {
		ls.st.Candles5m = ls.st.Candles5m[len(ls.st.Candles5m)-max:]
	}
	if !k.CloseTime.IsZero() {
		ls.st.LastKlineAt = k.CloseTime
	} else {
		ls.st.LastKlineAt = time.Now().UTC()
	}
	if ls.st.LastQuoteAt.IsZero() {
		ls.st.LastQuoteAt = ls.st.LastKlineAt
	}
}

func isCoreSymbol(symbol string) bool {
	_, ok := config.CoreSwingSpecFor(symbol)
	return ok
}

// SeedCandles5m replaces 5m history (REST bootstrap).
func (h *Hub) SeedCandles5m(symbol string, bars []binanceex.KlineBar) {
	if len(bars) == 0 {
		return
	}
	ls := h.ensureLocked(symbol)
	ls.mu.Lock()
	defer ls.mu.Unlock()
	out := make([]Candle, len(bars))
	for i, b := range bars {
		out[i] = Candle{
			Open: b.Open, High: b.High, Low: b.Low, Close: b.Close,
			Volume: b.Volume, OpenTime: b.OpenTime, CloseTime: b.CloseTime,
		}
	}
	max := config.CoreSwing5mKeep
	if len(out) > max {
		out = out[len(out)-max:]
	}
	ls.st.Candles5m = out
	if n := len(out); n > 0 && !out[n-1].CloseTime.IsZero() {
		ls.st.LastKlineAt = out[n-1].CloseTime
	}
}

// Candles1h returns resampled 1h bars and the latest 1h close time.
func (h *Hub) Candles1h(symbol string) ([]Candle, time.Time, bool) {
	st, ok := h.Snapshot(symbol)
	if !ok || len(st.Candles5m) < config.CoreSwing1hBars*55 {
		return nil, time.Time{}, false
	}
	h1 := Resample5mTo1h(st.Candles5m, config.CoreSwing1hBars)
	if len(h1) < 55 {
		return nil, time.Time{}, false
	}
	last := h1[len(h1)-1].CloseTime
	return h1, last, true
}

func (h *Hub) SetQuoteVolume(symbol string, vol float64) {
	ls := h.ensureLocked(symbol)
	ls.mu.Lock()
	ls.st.QuoteVolume24h = vol
	ls.mu.Unlock()
}

// SetMarketSnapshot seeds price/volume from REST (e.g. on universe refresh).
func (h *Hub) SetMarketSnapshot(symbol string, price, quoteVol float64) {
	ls := h.ensureLocked(symbol)
	ls.mu.Lock()
	if quoteVol > 0 {
		ls.st.QuoteVolume24h = quoteVol
	}
	if price > 0 {
		ls.st.LastPrice = price
		if ls.st.Bid <= 0 || ls.st.Ask <= 0 {
			ls.st.Bid, ls.st.Ask = price, price
		}
		ls.st.LastQuoteAt = time.Now().UTC()
	}
	ls.mu.Unlock()
}

func (h *Hub) Snapshot(symbol string) (SymbolState, bool) {
	h.mu.RLock()
	ls, ok := h.symbols[symbol]
	h.mu.RUnlock()
	if !ok {
		return SymbolState{}, false
	}
	ls.mu.RLock()
	defer ls.mu.RUnlock()
	cp := ls.st
	cp.Candles5m = append([]Candle(nil), ls.st.Candles5m...)
	return cp, true
}

func (h *Hub) BTC5mChangePct() float64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.btc5m) < 2 {
		return 0
	}
	start := h.btc5m[0]
	end := h.btc5m[len(h.btc5m)-1]
	if start == 0 {
		return 0
	}
	return (end - start) / start * 100
}

func (h *Hub) ResetFlowOlderThan(cutoff time.Time) {
	h.mu.RLock()
	locked := make([]*lockedSymbol, 0, len(h.symbols))
	for _, ls := range h.symbols {
		locked = append(locked, ls)
	}
	h.mu.RUnlock()
	for _, ls := range locked {
		ls.mu.Lock()
		if ls.st.FlowUpdated.Before(cutoff) {
			ls.st.TakerBuyVol, ls.st.TakerSellVol = 0, 0
		}
		ls.mu.Unlock()
	}
}

const defaultQuoteStaleAfter = 45 * time.Second

// DataHealthy reports whether incoming quotes for the active symbols are fresh.
// A symbol is healthy when it has a last price and a quote newer than maxAge.
func (h *Hub) DataHealthy(symbols []string, maxAge time.Duration) bool {
	if h == nil || len(symbols) == 0 {
		return false
	}
	if maxAge <= 0 {
		maxAge = defaultQuoteStaleAfter
	}
	now := time.Now().UTC()
	fresh := 0
	for _, sym := range symbols {
		st, ok := h.Snapshot(sym)
		if !ok || st.LastPrice <= 0 {
			continue
		}
		ts := st.LastQuoteAt
		if ts.IsZero() {
			ts = st.LastKlineAt
		}
		if ts.IsZero() || now.Sub(ts) > maxAge {
			continue
		}
		fresh++
	}
	need := len(symbols)
	if need > 3 {
		need = (len(symbols) + 1) / 2
	}
	return fresh >= need
}

func (h *Hub) ListTracked() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.symbols))
	for s := range h.symbols {
		out = append(out, s)
	}
	return out
}

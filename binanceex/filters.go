package binanceex

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// SymbolFilters holds the exchangeInfo trading rules for one perpetual.
type SymbolFilters struct {
	Symbol       string
	Status       string
	ContractType string
	StepSize     string
	MinQty       string
	MaxQty       string
	TickSize     string
	MinNotional  string
	MarketStep   string
	MarketMinQty string
	MarketMaxQty string
}

// FilterCache caches exchangeInfo filters for traded symbols.
type FilterCache struct {
	mu   sync.RWMutex
	bySy map[string]SymbolFilters
	all  []SymbolFilters
}

func NewFilterCache() *FilterCache {
	return &FilterCache{bySy: make(map[string]SymbolFilters)}
}

func filterValue(filters []ExchangeFilter, kind, field string) string {
	for _, f := range filters {
		if f.FilterType != kind {
			continue
		}
		switch field {
		case "stepSize":
			return f.StepSize
		case "minQty":
			return f.MinQty
		case "maxQty":
			return f.MaxQty
		case "tickSize":
			return f.TickSize
		case "notional":
			if f.Notional != "" {
				return f.Notional
			}
			return f.MinNotional
		case "minNotional":
			if f.MinNotional != "" {
				return f.MinNotional
			}
			return f.Notional
		}
	}
	return ""
}

// ParseSymbolFilters extracts LOT_SIZE / PRICE_FILTER / MIN_NOTIONAL from exchangeInfo.
func ParseSymbolFilters(info *ExchangeInfo) []SymbolFilters {
	if info == nil {
		return nil
	}
	out := make([]SymbolFilters, 0, len(info.Symbols))
	for _, s := range info.Symbols {
		sf := SymbolFilters{
			Symbol:       s.Symbol,
			Status:       s.Status,
			ContractType: s.ContractType,
			StepSize:     filterValue(s.Filters, "LOT_SIZE", "stepSize"),
			MinQty:       filterValue(s.Filters, "LOT_SIZE", "minQty"),
			MaxQty:       filterValue(s.Filters, "LOT_SIZE", "maxQty"),
			TickSize:     filterValue(s.Filters, "PRICE_FILTER", "tickSize"),
			MinNotional:  filterValue(s.Filters, "MIN_NOTIONAL", "notional"),
			MarketStep:   filterValue(s.Filters, "MARKET_LOT_SIZE", "stepSize"),
			MarketMinQty: filterValue(s.Filters, "MARKET_LOT_SIZE", "minQty"),
			MarketMaxQty: filterValue(s.Filters, "MARKET_LOT_SIZE", "maxQty"),
		}
		if sf.MinNotional == "" {
			sf.MinNotional = filterValue(s.Filters, "NOTIONAL", "minNotional")
		}
		if sf.MarketStep == "" {
			sf.MarketStep = sf.StepSize
		}
		out = append(out, sf)
	}
	return out
}

// TradablePerpetual reports USDT perpetual contracts that are TRADING.
func TradablePerpetual(sf SymbolFilters) bool {
	return sf.Status == "TRADING" && sf.ContractType == "PERPETUAL" && strings.HasSuffix(sf.Symbol, "USDT")
}

func (c *FilterCache) Replace(filters []SymbolFilters) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bySy = make(map[string]SymbolFilters, len(filters))
	c.all = append([]SymbolFilters(nil), filters...)
	for _, f := range filters {
		c.bySy[f.Symbol] = f
	}
}

func (c *FilterCache) Get(symbol string) (SymbolFilters, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	f, ok := c.bySy[symbol]
	return f, ok
}

func (c *FilterCache) TradableSymbols() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []string
	for _, f := range c.all {
		if TradablePerpetual(f) {
			out = append(out, f.Symbol)
		}
	}
	return out
}

// LoadExchangeFilters fetches exchangeInfo and caches tradable perpetual filters.
func (c *Client) LoadExchangeFilters(ctx context.Context) error {
	info, err := c.ExchangeInfo(ctx)
	if err != nil {
		return err
	}
	parsed := ParseSymbolFilters(info)
	if c.Filters == nil {
		c.Filters = NewFilterCache()
	}
	c.Filters.Replace(parsed)
	return nil
}

func (c *Client) SymbolFilters(symbol string) (SymbolFilters, error) {
	if c == nil || c.Filters == nil {
		return SymbolFilters{}, fmt.Errorf("exchange filters not loaded")
	}
	f, ok := c.Filters.Get(symbol)
	if !ok {
		return SymbolFilters{}, fmt.Errorf("no exchange filters for %s", symbol)
	}
	if !TradablePerpetual(f) {
		return f, fmt.Errorf("%s not tradable perpetual (status=%s contract=%s)", symbol, f.Status, f.ContractType)
	}
	return f, nil
}

// NormalizeOrderQtyPrice rounds qty down to stepSize and price to tickSize,
// then rejects minQty / maxQty / minNotional violations.
func NormalizeOrderQtyPrice(f SymbolFilters, qty, price float64, market bool) (qtyStr, pxStr string, qtyOut, pxOut float64, err error) {
	step := f.StepSize
	minQty := f.MinQty
	maxQty := f.MaxQty
	if market {
		if f.MarketStep != "" {
			step = f.MarketStep
		}
		if f.MarketMinQty != "" {
			minQty = f.MarketMinQty
		}
		if f.MarketMaxQty != "" {
			maxQty = f.MarketMaxQty
		}
	}
	if step == "" {
		return "", "", 0, 0, fmt.Errorf("%s missing LOT_SIZE stepSize", f.Symbol)
	}
	qtyStr, qtyOut, err = RoundDownToStep(qty, step)
	if err != nil {
		return "", "", 0, 0, err
	}
	if minQty != "" {
		cmp, err := CmpDecimal(qtyStr, minQty)
		if err != nil {
			return "", "", 0, 0, err
		}
		if cmp < 0 {
			return "", "", 0, 0, fmt.Errorf("%s qty %s below minQty %s", f.Symbol, qtyStr, minQty)
		}
	}
	if maxQty != "" {
		cmp, err := CmpDecimal(qtyStr, maxQty)
		if err != nil {
			return "", "", 0, 0, err
		}
		if cmp > 0 {
			return "", "", 0, 0, fmt.Errorf("%s qty %s above maxQty %s", f.Symbol, qtyStr, maxQty)
		}
	}
	if !market {
		if f.TickSize == "" {
			return "", "", 0, 0, fmt.Errorf("%s missing PRICE_FILTER tickSize", f.Symbol)
		}
		pxStr, pxOut, err = RoundToTick(price, f.TickSize)
		if err != nil {
			return "", "", 0, 0, err
		}
	} else {
		pxOut = price
		pxStr = ""
	}
	checkPx := pxOut
	if checkPx <= 0 {
		checkPx = price
	}
	if f.MinNotional != "" && checkPx > 0 {
		notional, err := MulDecimal(qtyStr, fmt.Sprintf("%.16f", checkPx))
		if err != nil {
			return "", "", 0, 0, err
		}
		cmp, err := CmpDecimal(notional, f.MinNotional)
		if err != nil {
			return "", "", 0, 0, err
		}
		if cmp < 0 {
			return "", "", 0, 0, fmt.Errorf("%s notional %s below minNotional %s; refusing to round quantity up", f.Symbol, notional, f.MinNotional)
		}
	}
	return qtyStr, pxStr, qtyOut, pxOut, nil
}

// RoundStopPrice rounds a stop/TP trigger to tickSize.
func RoundStopPrice(f SymbolFilters, price float64) (string, float64, error) {
	if f.TickSize == "" {
		return "", 0, fmt.Errorf("%s missing tickSize", f.Symbol)
	}
	return RoundToTick(price, f.TickSize)
}

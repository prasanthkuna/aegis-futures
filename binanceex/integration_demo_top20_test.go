//go:build integration

package binanceex

import (
	"context"
	"testing"
	"time"
)

var demoTop20 = []string{
	"BTCUSDT", "ETHUSDT", "SOLUSDT", "XRPUSDT", "BNBUSDT",
	"DOGEUSDT", "ZECUSDT", "1000PEPEUSDT", "ADAUSDT", "NEARUSDT",
	"ENAUSDT", "LINKUSDT", "TAOUSDT", "LTCUSDT", "BCHUSDT",
	"FILUSDT", "INJUSDT", "XLMUSDT", "ARBUSDT", "ETCUSDT",
}

func TestDemoTop20PerpetualsAreListedAndQuoted(t *testing.T) {
	c := testnetClient(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.LoadExchangeFilters(ctx); err != nil {
		t.Fatalf("exchangeInfo: %v", err)
	}
	tickers, err := c.Ticker24hrAll(ctx)
	if err != nil {
		t.Fatalf("ticker/24hr: %v", err)
	}
	vol := map[string]float64{}
	for _, row := range tickers {
		vol[row.Symbol] = ParseFloat(row.QuoteVolume)
	}
	for _, sym := range demoTop20 {
		f, err := c.SymbolFilters(sym)
		if err != nil {
			t.Fatalf("%s filters: %v", sym, err)
		}
		if f.Status != "TRADING" || f.ContractType != "PERPETUAL" {
			t.Fatalf("%s status=%s contract=%s", sym, f.Status, f.ContractType)
		}
		bt, err := c.BookTicker(ctx, sym)
		if err != nil {
			t.Fatalf("%s bookTicker: %v", sym, err)
		}
		bid, ask := ParseFloat(bt.BidPrice), ParseFloat(bt.AskPrice)
		if bid <= 0 || ask <= 0 || ask < bid {
			t.Fatalf("%s invalid book bid=%v ask=%v", sym, bid, ask)
		}
		if vol[sym] <= 0 {
			t.Fatalf("%s missing 24h quote volume", sym)
		}
	}
}

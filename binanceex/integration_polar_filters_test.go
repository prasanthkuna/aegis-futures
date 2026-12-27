//go:build integration

package binanceex

import (
	"context"
	"testing"
	"time"

	"encore.app/config"
)

func TestPolarPostedPricesRespectDemoTickAndMinNotional(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := NewClientWithNetwork("", "", ResolveNetwork(ctx, true))
	if err := c.LoadExchangeFilters(ctx); err != nil {
		t.Fatal(err)
	}
	f, err := c.SymbolFilters("BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	_, px, err := RoundStopPrice(f, 49200.9)
	if err != nil || px <= 0 {
		t.Fatalf("tick round failed: %v px=%v", err, px)
	}
	_, _, qty, _, err := NormalizeOrderQtyPrice(f, (config.PolarStartEquityUSD*float64(config.PolarLeverage))/px, px, false)
	if err != nil {
		t.Fatalf("5x $500 BTC size should clear demo filters: %v", err)
	}
	if qty <= 0 {
		t.Fatal("qty")
	}
	_, _, _, _, err = NormalizeOrderQtyPrice(f, 0.0000001, px, false)
	if err == nil {
		t.Fatal("below-minimum quantity must be skipped rather than rounded up")
	}
}

//go:build integration

package backtest

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"encore.app/binanceex"
)

func TestLiveBacktestCostsUseCommissionRateAndFundingEvents(t *testing.T) {
	if os.Getenv("AEGIS_TESTNET_INTEGRATION") != "1" {
		t.Skip("set AEGIS_TESTNET_INTEGRATION=1")
	}
	key := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_KEY"))
	secret := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_SECRET"))
	if key == "" || secret == "" {
		t.Skip("set BINANCE_TESTNET_API_KEY and BINANCE_TESTNET_API_SECRET")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	end := time.Now().UTC()
	start := end.Add(-7 * 24 * time.Hour)
	if err := LoadLiveCosts(ctx, []string{"BTCUSDT"}, start, end); err != nil {
		t.Fatalf("LoadLiveCosts: %v", err)
	}
	rate, err := liveTakerRate()
	if err != nil || rate <= 0 {
		t.Fatalf("live taker rate=%v err=%v", rate, err)
	}
	c := binanceex.NewClientWithNetwork(key, secret, binanceex.ResolveNetwork(ctx, true))
	cr, err := c.CommissionRate(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if rate != binanceex.ParseFloat(cr.TakerCommissionRate) {
		t.Fatalf("backtest taker rate %v != live commissionRate %s", rate, cr.TakerCommissionRate)
	}
	rows, err := c.FundingRates(ctx, "BTCUSDT", start.UnixMilli(), end.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 2 {
		t.Fatalf("expected live funding events, got %d", len(rows))
	}
	costs, err := currentLiveCosts()
	if err != nil {
		t.Fatal(err)
	}
	if len(costs.funding["BTCUSDT"]) != len(rows) {
		t.Fatalf("loaded funding events %d != exchange fundingRate rows %d", len(costs.funding["BTCUSDT"]), len(rows))
	}
	for i, ev := range costs.funding["BTCUSDT"] {
		if ev.FundingTime != rows[i].FundingTime {
			t.Fatalf("funding event %d time %d != exchange fundingTime %d", i, ev.FundingTime, rows[i].FundingTime)
		}
	}
}

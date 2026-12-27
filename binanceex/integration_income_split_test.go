//go:build integration

package binanceex

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"encore.app/config"
)

func TestDemoIncomeSplitKeepsEarlierTestActivitySeparate(t *testing.T) {
	cutoff := config.DemoProvenFillStart.UnixMilli()
	income := []IncomeRecord{
		{Symbol: "BTCUSDT", IncomeType: "COMMISSION", Income: "-3.3400374", Time: cutoff - 60_000},
		{Symbol: "BTCUSDT", IncomeType: "REALIZED_PNL", Income: "-0.49896973", Time: cutoff - 60_000},
		{Symbol: "BTCUSDT", IncomeType: "COMMISSION", Income: "-0.76306513", Time: cutoff + 60_000},
		{Symbol: "BTCUSDT", IncomeType: "REALIZED_PNL", Income: "0.71785999", Time: cutoff + 60_000},
		{Symbol: "SOLUSDT", IncomeType: "COMMISSION", Income: "-0.42092663", Time: cutoff + 120_000},
		{Symbol: "SOLUSDT", IncomeType: "REALIZED_PNL", Income: "0.05869999", Time: cutoff + 120_000},
		{Symbol: "SOLUSDT", IncomeType: "FUNDING_FEE", Income: "0.06248863", Time: cutoff + 180_000},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/fapi/v2/account"):
			_ = json.NewEncoder(w).Encode(map[string]string{
				"totalWalletBalance": "1000", "availableBalance": "900",
				"totalUnrealizedProfit": "-4.02040021", "totalMarginBalance": "995.98",
			})
		case strings.Contains(r.URL.Path, "/fapi/v1/income"):
			_ = json.NewEncoder(w).Encode(income)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClientWithNetwork("integration-dummy-key", "integration-dummy-secret", Network{RESTBase: srv.URL, Testnet: true})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC).UnixMilli()
	got, err := c.LoadAccountBuckets(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(got.RealizedPnL-0.27759025) > 1e-8 {
		t.Fatalf("realized=%v", got.RealizedPnL)
	}
	if math.Abs(got.Commission+4.52402916) > 1e-8 {
		t.Fatalf("commission=%v", got.Commission)
	}
	if math.Abs(got.EarlierRealizedPnL+0.49896973) > 1e-8 {
		t.Fatalf("earlier realized=%v", got.EarlierRealizedPnL)
	}
	if math.Abs(got.EarlierCommission+3.3400374) > 1e-8 {
		t.Fatalf("earlier commission=%v", got.EarlierCommission)
	}
	if math.Abs(got.StrategyRealizedPnL-0.77655998) > 1e-8 {
		t.Fatalf("strategy realized=%v", got.StrategyRealizedPnL)
	}
	if math.Abs(got.StrategyCommission+1.18399176) > 1e-8 {
		t.Fatalf("strategy commission=%v", got.StrategyCommission)
	}
	if math.Abs(got.StrategyFundingBySymbol["SOLUSDT"]-0.06248863) > 1e-8 {
		t.Fatalf("SOL funding=%v", got.StrategyFundingBySymbol["SOLUSDT"])
	}
}

func TestDemoOpenSOLEntryFeesComeFromUserTrades(t *testing.T) {
	rows := []UserTrade{
		{Symbol: "SOLUSDT", ID: 1, OrderID: 4272566275, Side: "SELL", Price: "59.75", Qty: "5.87", RealizedPnl: "0", Commission: "0.14029300", Time: 1798258479225},
		{Symbol: "SOLUSDT", ID: 2, OrderID: 4272566751, Side: "BUY", Price: "59.74", Qty: "5.87", RealizedPnl: "0.05869999", Commission: "0.14026952", Time: 1798258524424},
		{Symbol: "SOLUSDT", ID: 3, OrderID: 4272576643, Side: "SELL", Price: "59.79", Qty: "0.17", RealizedPnl: "0", Commission: "0.00406572", Time: 1798262085703},
		{Symbol: "SOLUSDT", ID: 4, OrderID: 4272576643, Side: "SELL", Price: "59.78", Qty: "5.70", RealizedPnl: "0", Commission: "0.13629839", Time: 1798262085703},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/fapi/v1/userTrades") {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	defer srv.Close()

	c := NewClientWithNetwork("integration-dummy-key", "integration-dummy-secret", Network{RESTBase: srv.URL, Testnet: true})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := c.UserTrades(ctx, "SOLUSDT", 4272576643)
	if err != nil {
		t.Fatal(err)
	}
	fees := 0.0
	for _, tr := range got {
		if tr.OrderID == 4272576643 {
			fees += ParseFloat(tr.Commission)
		}
	}
	if math.Abs(fees-0.14036411) > 1e-8 {
		t.Fatalf("open SOL entry fees=%v want 0.14036411", fees)
	}
}

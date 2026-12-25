//go:build integration

package guardian

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/execution"
	"encore.app/model"
)

func TestScopedKillLeavesUnrelatedSharedSymbolQuantity(t *testing.T) {
	c := requireSignedTestnet(t)
	svc := execution.New(c)
	attachJournal(t, svc)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_ = svc.FlattenOwned(ctx)
	if err := svc.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}

	bt, err := c.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	last := (binanceex.ParseFloat(bt.BidPrice) + binanceex.ParseFloat(bt.AskPrice)) / 2
	unrelatedQty := microQty(t, c, last)
	aegisQty := microQty(t, c, last)

	f, err := c.SymbolFilters("BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	qtyStr, _, roundedUnrelated, _, err := binanceex.NormalizeOrderQtyPrice(f, unrelatedQty, last, true)
	if err != nil {
		t.Fatal(err)
	}
	manualID := fmt.Sprintf("manual_%d", time.Now().UnixMilli())
	p := url.Values{}
	p.Set("symbol", "BTCUSDT")
	p.Set("side", "BUY")
	p.Set("type", "MARKET")
	p.Set("quantity", qtyStr)
	p.Set("newClientOrderId", manualID)
	if _, err := c.PlaceOrder(ctx, p); err != nil {
		t.Fatalf("unrelated manual entry: %v", err)
	}

	res, err := svc.PlaceEntry(ctx, execution.EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: aegisQty, LimitPrice: last})
	if err != nil {
		flattenManual(ctx, c, "BTCUSDT")
		t.Fatalf("aegis entry: %v", err)
	}
	if res.FilledQty <= 0 {
		flattenManual(ctx, c, "BTCUSDT")
		t.Fatal("aegis entry did not fill")
	}

	if err := svc.FlattenOwned(ctx); err != nil {
		flattenManual(ctx, c, "BTCUSDT")
		t.Fatalf("scoped kill: %v", err)
	}

	risks, err := c.PositionRisk(ctx, "BTCUSDT")
	if err != nil {
		flattenManual(ctx, c, "BTCUSDT")
		t.Fatal(err)
	}
	var left float64
	for _, r := range risks {
		if r.Symbol == "BTCUSDT" {
			left = binanceex.ParseFloat(r.PositionAmt)
		}
	}
	if left+1e-8 < roundedUnrelated*0.9 {
		flattenManual(ctx, c, "BTCUSDT")
		t.Fatalf("scoped kill closed unrelated shared-symbol quantity: leftover=%v want~%v aegis=%v", left, roundedUnrelated, res.FilledQty)
	}
	if math.Abs(left) > roundedUnrelated+res.FilledQty*0.5 {
		flattenManual(ctx, c, "BTCUSDT")
		t.Fatalf("scoped kill left too much size leftover=%v unrelated=%v aegis=%v", left, roundedUnrelated, res.FilledQty)
	}
	flattenManual(ctx, c, "BTCUSDT")
}

func flattenManual(ctx context.Context, c *binanceex.Client, symbol string) {
	risks, err := c.PositionRisk(ctx, symbol)
	if err != nil {
		return
	}
	for _, r := range risks {
		amt := binanceex.ParseFloat(r.PositionAmt)
		if math.Abs(amt) < 1e-12 {
			continue
		}
		side := "SELL"
		if amt < 0 {
			side = "BUY"
		}
		p := url.Values{}
		p.Set("symbol", symbol)
		p.Set("side", side)
		p.Set("type", "MARKET")
		p.Set("reduceOnly", "true")
		p.Set("quantity", binanceex.FormatQty(math.Abs(amt), 8))
		p.Set("newClientOrderId", fmt.Sprintf("manualx_%d", time.Now().UnixMilli()))
		_, _ = c.PlaceOrder(ctx, p)
	}
}

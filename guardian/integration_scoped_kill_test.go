//go:build integration

package guardian

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/execution"
	"encore.app/model"
)

func TestScopedKillLeavesUnrelatedOrdersAndPositions(t *testing.T) {
	c := requireSignedTestnet(t)
	svc := execution.New(c)
	attachJournal(t, svc)
	g := New(c, svc)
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
	bid := binanceex.ParseFloat(bt.BidPrice)
	f, err := c.SymbolFilters("BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	farPx := bid * 0.5
	unrelatedQty := microQty(t, c, farPx)
	qtyStr, pxStr, _, pxOut, err := binanceex.NormalizeOrderQtyPrice(f, unrelatedQty, farPx, false)
	if err != nil {
		t.Fatal(err)
	}
	if pxOut*binanceex.ParseFloat(qtyStr) < binanceex.ParseFloat(f.MinNotional) {
		t.Fatalf("unrelated resting order notional %.8f below minNotional %s at limit %s qty %s",
			pxOut*binanceex.ParseFloat(qtyStr), f.MinNotional, pxStr, qtyStr)
	}
	unrelatedID := fmt.Sprintf("manual_%d", time.Now().UnixMilli())
	p := url.Values{}
	p.Set("symbol", "BTCUSDT")
	p.Set("side", "BUY")
	p.Set("type", "LIMIT")
	p.Set("timeInForce", "GTC")
	p.Set("quantity", qtyStr)
	p.Set("price", pxStr)
	p.Set("newClientOrderId", unrelatedID)
	unrelated, err := c.PlaceOrder(ctx, p)
	if err != nil {
		t.Fatalf("place unrelated order: %v", err)
	}

	last := (binanceex.ParseFloat(bt.BidPrice) + binanceex.ParseFloat(bt.AskPrice)) / 2
	qty := microQty(t, c, last)
	res, err := svc.PlaceEntry(ctx, execution.EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: qty, LimitPrice: last})
	if err != nil {
		_, _ = c.GetOrder(ctx, "BTCUSDT", unrelatedID, unrelated.OrderID)
		_ = c.CancelOrder(ctx, "BTCUSDT", unrelated.OrderID)
		t.Fatalf("aegis entry: %v", err)
	}
	if res.FilledQty <= 0 {
		_ = c.CancelOrder(ctx, "BTCUSDT", unrelated.OrderID)
		t.Fatal("aegis entry did not fill")
	}

	chk := g.Verify(ctx, nil)
	if chk.OK {
		t.Log("guardian flat check with unrelated resting order")
	}

	if err := svc.FlattenOwned(ctx); err != nil {
		_ = c.CancelOrder(ctx, "BTCUSDT", unrelated.OrderID)
		t.Fatalf("scoped kill: %v", err)
	}

	still, err := c.GetOrder(ctx, "BTCUSDT", unrelatedID, unrelated.OrderID)
	if err != nil {
		t.Fatalf("unrelated order disappeared: %v", err)
	}
	if still.Status == "CANCELED" {
		t.Fatal("scoped kill canceled an unrelated order")
	}
	_ = c.CancelOrder(ctx, "BTCUSDT", unrelated.OrderID)
}

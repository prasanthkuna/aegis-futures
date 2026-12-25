//go:build integration

package execution

import (
	"context"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/model"
)

func TestPlaceEntryRejectsBelowLiveMinNotionalWithoutRoundingUp(t *testing.T) {
	c := signedClient(t)
	svc := New(c)
	_, db := openJournal(t)
	defer db.Close()
	lockDemoAccount(t, db)
	prepareSignedDemoSymbol(t, c, svc, db, "BTCUSDT")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := svc.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	f, err := c.SymbolFilters("BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	bt, err := c.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	px := binanceex.ParseFloat(bt.AskPrice)
	minN := binanceex.ParseFloat(f.MinNotional)
	step := binanceex.ParseFloat(f.StepSize)
	if px <= 0 || minN <= 0 || step <= 0 {
		t.Fatalf("live filters incomplete px=%v minNotional=%v step=%v", px, minN, step)
	}
	qty := (minN / px) * 0.5
	if qty < step {
		qty = step
	}
	_, _, rounded, _, nerr := binanceex.NormalizeOrderQtyPrice(f, qty, px, false)
	if nerr == nil {
		t.Fatalf("setup qty %v still meets live minNotional after normalize (%v)", qty, rounded)
	}
	if rounded > qty {
		t.Fatalf("normalize rounded up from %v to %v", qty, rounded)
	}
	before := svc.LiveOrderAttempts()
	_, err = svc.PlaceEntry(ctx, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: qty, LimitPrice: px})
	if err == nil {
		t.Fatal("PlaceEntry accepted quantity below live minNotional")
	}
	if svc.LiveOrderAttempts() != before {
		t.Fatalf("below-minNotional entry sent %d live orders", svc.LiveOrderAttempts()-before)
	}
}

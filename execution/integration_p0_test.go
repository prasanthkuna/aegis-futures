//go:build integration

package execution

import (
	"context"
	"math"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/ledger"
	"encore.app/model"
)

func TestAvailableCapitalUnreadableFailsClosed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	net := binanceex.ResolveNetwork(ctx, true)

	missing := New(binanceex.NewClientWithNetwork("", "", net))
	if _, err := missing.AvailableCapital(ctx, 500); err == nil {
		t.Fatal("missing credentials must fail closed instead of returning hardcoded 500")
	}

	bad := New(binanceex.NewClientWithNetwork("invalid-key", "invalid-secret", net))
	if got, err := bad.AvailableCapital(ctx, 500); err == nil {
		t.Fatalf("unreadable live balance returned %v, want fail closed", got)
	}
}

func TestAvailableCapitalZeroOrUnreadableFailsClosed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := signedClient(t)
	store, db := openJournal(t)
	defer db.Close()
	lockDemoAccount(t, db)
	_ = store

	acct, err := c.Account(ctx)
	if err != nil {
		t.Fatalf("signed account: %v", err)
	}
	liveAvail := binanceex.ParseFloat(acct.AvailableBalance)
	svc := New(c)
	got, err := svc.AvailableCapital(ctx, 500)
	if err != nil {
		t.Fatalf("AvailableCapital: %v", err)
	}
	if liveAvail <= 0 {
		if got != 0 {
			t.Fatalf("zero spendable balance returned %v, want 0 (never fallback to 500)", got)
		}
	} else {
		want := liveAvail
		if want > 500 {
			want = 500
		}
		if math.Abs(got-want) > 1e-8 {
			t.Fatalf("AvailableCapital=%v want live available capped at config (%v), live=%v", got, want, liveAvail)
		}
		if liveAvail != 500 && math.Abs(got-500) < 1e-9 && liveAvail < 500 {
			t.Fatalf("AvailableCapital fell back to hardcoded 500 while live available=%v", liveAvail)
		}
	}
}

func TestUnknownCloseDoesNotMintSecondCloseID(t *testing.T) {
	c := signedClient(t)
	store, db := openJournal(t)
	defer db.Close()
	lockDemoAccount(t, db)
	svc := New(c)
	svc.SetJournal(ledger.Journal{Store: store})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_ = svc.FlattenOwned(ctx)
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_ = svc.FlattenOwned(cctx)
		_ = svc.CancelOwnedOrders(cctx, "BTCUSDT")
		_, _ = db.Exec(`DELETE FROM orders WHERE symbol='BTCUSDT' AND client_order_id LIKE 'fl_%' AND created_at > NOW() - INTERVAL '10 minutes'`)
	})
	if err := svc.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	bt, err := c.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	last := (binanceex.ParseFloat(bt.BidPrice) + binanceex.ParseFloat(bt.AskPrice)) / 2
	res, err := svc.PlaceEntry(ctx, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, LimitPrice: last})
	if err != nil {
		t.Fatalf("entry: %v", err)
	}
	if res.FilledQty <= 0 {
		t.Fatal("entry did not fill")
	}

	started := time.Now().UTC()
	timeoutCtx, cancelNow := context.WithTimeout(ctx, time.Nanosecond)
	defer cancelNow()
	flatErr := svc.EmergencyFlatten(timeoutCtx, "BTCUSDT", model.SideLong, res.FilledQty)
	if flatErr == nil {
		t.Fatal("expected UNKNOWN/timeout on close")
	}

	var first, state string
	if err := db.QueryRow(`
		SELECT client_order_id, intent_state FROM orders
		WHERE symbol='BTCUSDT' AND client_order_id LIKE 'fl_%' AND created_at >= $1
		ORDER BY id DESC LIMIT 1
	`, started.Add(-time.Second)).Scan(&first, &state); err != nil {
		t.Fatalf("close timeout persisted no flatten client id: %v (flatten err=%v)", err, flatErr)
	}
	if state != StateUnknown && state != StatePending && state != StateFilled && state != StateNotFound && state != StateFailed {
		t.Fatalf("close intent state=%s", state)
	}

	_ = svc.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty)
	var n int
	if err := db.QueryRow(`
		SELECT COUNT(DISTINCT client_order_id) FROM orders
		WHERE symbol='BTCUSDT' AND client_order_id LIKE 'fl_%' AND created_at >= $1
	`, started.Add(-time.Second)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	var after string
	_ = db.QueryRow(`SELECT intent_state FROM orders WHERE client_order_id=$1`, first).Scan(&after)
	if (state == StateUnknown || after == StateUnknown) && n != 1 {
		t.Fatalf("retry while close UNKNOWN minted extra flatten ids count=%d first=%s state=%s", n, first, after)
	}
}

func TestCloseVerifiesExecutedQtyAndKeepsStopsUntilFlat(t *testing.T) {
	c := signedClient(t)
	store, db := openJournal(t)
	defer db.Close()
	lockDemoAccount(t, db)
	svc := New(c)
	svc.SetJournal(ledger.Journal{Store: store})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_ = svc.FlattenOwned(ctx)
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_ = svc.FlattenOwned(cctx)
		_ = svc.CancelOwnedOrders(cctx, "BTCUSDT")
	})
	if err := svc.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	bt, err := c.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	last := (binanceex.ParseFloat(bt.BidPrice) + binanceex.ParseFloat(bt.AskPrice)) / 2
	res, err := svc.PlaceEntry(ctx, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, LimitPrice: last})
	if err != nil {
		t.Fatalf("entry: %v", err)
	}
	stop := res.FilledPx * 0.985
	slID, err := svc.PlaceStopMarket(ctx, "BTCUSDT", model.SideLong, res.FilledQty, stop)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}

	timeoutCtx, cancelNow := context.WithTimeout(ctx, time.Nanosecond)
	defer cancelNow()
	_ = svc.EmergencyFlatten(timeoutCtx, "BTCUSDT", model.SideLong, res.FilledQty)

	liveQty, _, err := svc.exchangePosition(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(liveQty) > 1e-8 {
		algos, err := c.OpenAlgoOrders(ctx, "BTCUSDT")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, o := range algos {
			if o.AlgoID == slID {
				found = true
			}
		}
		if !found {
			t.Fatal("failed/unknown close cancelled protective stop while position still open")
		}
	}

	if err := svc.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty); err != nil {
		t.Fatalf("flatten: %v", err)
	}
	closeID := svc.LastCloseOrderID("BTCUSDT")
	if closeID <= 0 {
		t.Fatal("successful flatten did not record close order id")
	}
	ord, err := c.GetOrder(ctx, "BTCUSDT", svc.LastCloseClientOrderID("BTCUSDT"), closeID)
	if err != nil {
		t.Fatalf("query close order: %v", err)
	}
	filled := binanceex.ParseFloat(ord.ExecutedQty)
	if filled <= 0 {
		t.Fatalf("close 200/response treated without executedQty: %+v", ord)
	}
	liveQty, _, err = svc.exchangePosition(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(liveQty) > 1e-8 {
		t.Fatalf("position not flat after verified close executedQty=%v exchange=%v", filled, liveQty)
	}
	if filled+1e-8 < res.FilledQty*0.9 {
		t.Fatalf("close executedQty=%v entry filled=%v", filled, res.FilledQty)
	}
}

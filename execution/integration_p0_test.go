//go:build integration

package execution

import (
	"context"
	"math"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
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
	prepareSignedDemoSymbol(t, c, nil, db, "BTCUSDT")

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
	prepareSignedDemoSymbol(t, c, svc, db, "BTCUSDT")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_ = svc.FlattenOwned(ctx)
	if err := svc.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	res := placeDemoEntry(t, ctx, svc, c, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002})

	started := time.Now().UTC()
	restoreHTTP := wrapTimeoutPOSTOrder(c)
	flatErr := svc.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty)
	restoreHTTP()
	if flatErr == nil {
		t.Fatal("expected UNKNOWN/timeout on close")
	}

	var first, state string
	var createdAt, unknownAt time.Time
	if err := db.QueryRow(`
		SELECT client_order_id, intent_state, created_at, updated_at FROM orders
		WHERE symbol='BTCUSDT' AND client_order_id LIKE 'fl_%' AND created_at >= $1
		ORDER BY id DESC LIMIT 1
	`, started.Add(-time.Second)).Scan(&first, &state, &createdAt, &unknownAt); err != nil {
		t.Fatalf("close timeout persisted no flatten client id: %v (flatten err=%v)", err, flatErr)
	}
	if state != StateUnknown {
		t.Fatalf("close intent state=%s, want UNKNOWN while the first close is unresolved", state)
	}
	if !unknownAt.After(createdAt) {
		t.Fatalf("UNKNOWN transition did not stamp updated_at after the HTTP timeout: created=%s updated=%s", createdAt, unknownAt)
	}

	retryErr := svc.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty)
	if since := time.Since(unknownAt); since >= config.UnknownNotFoundGrace {
		t.Fatalf("retry ran %s after UNKNOWN, outside the %s grace window; test did not exercise the invariant", since, config.UnknownNotFoundGrace)
	}
	var n int
	if err := db.QueryRow(`
		SELECT COUNT(DISTINCT client_order_id) FROM orders
		WHERE symbol='BTCUSDT' AND client_order_id LIKE 'fl_%' AND created_at >= $1
	`, started.Add(-time.Second)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	var after string
	var unknownAfterRetry time.Time
	_ = db.QueryRow(`SELECT intent_state, updated_at FROM orders WHERE client_order_id=$1`, first).Scan(&after, &unknownAfterRetry)
	if n != 1 {
		t.Fatalf("retry while close UNKNOWN minted extra flatten ids count=%d first=%s state=%s retryErr=%v", n, first, after, retryErr)
	}
	if after != StateUnknown {
		t.Fatalf("retry while close UNKNOWN resolved first close to %s, want UNKNOWN retryErr=%v", after, retryErr)
	}
	if retryErr == nil || !IsUnknown(retryErr) {
		t.Fatalf("retry while close UNKNOWN err=%v, want UNKNOWN", retryErr)
	}
	if !unknownAfterRetry.Equal(unknownAt) {
		t.Fatalf("UNKNOWN retry moved the grace anchor: updated_at %s -> %s", unknownAt, unknownAfterRetry)
	}

	time.Sleep(time.Until(unknownAt.Add(config.UnknownNotFoundGrace + 500*time.Millisecond)))
	if err := svc.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty); err != nil {
		t.Fatalf("flatten after -2013 grace: %v", err)
	}
	_ = db.QueryRow(`SELECT intent_state FROM orders WHERE client_order_id=$1`, first).Scan(&after)
	if after != StateNotFound && after != StateFilled {
		t.Fatalf("first close after grace state=%s, want NOT_FOUND or FILLED", after)
	}
	liveQty, err := svc.waitExchangeFlat(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(liveQty) > 1e-8 {
		t.Fatalf("position still open after post-grace flatten retry: exchange=%v first=%s state=%s", liveQty, first, after)
	}
}

func TestCloseVerifiesExecutedQtyAndKeepsStopsUntilFlat(t *testing.T) {
	c := signedClient(t)
	store, db := openJournal(t)
	defer db.Close()
	lockDemoAccount(t, db)
	svc := New(c)
	svc.SetJournal(ledger.Journal{Store: store})
	prepareSignedDemoSymbol(t, c, svc, db, "BTCUSDT")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_ = svc.FlattenOwned(ctx)
	if err := svc.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	res := placeDemoEntry(t, ctx, svc, c, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002})
	stop := res.FilledPx * 0.985
	slID, err := svc.PlaceStopMarket(ctx, "BTCUSDT", model.SideLong, res.FilledQty, stop)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}

	restoreHTTP := wrapTimeoutPOSTOrder(c)
	_ = svc.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty)
	restoreHTTP()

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

	deadline := time.Now().Add(config.UnknownNotFoundGrace + 15*time.Second)
	var flattenErr error
	for time.Now().Before(deadline) {
		flattenErr = svc.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty)
		if flattenErr == nil {
			break
		}
		if !IsUnknown(flattenErr) {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if flattenErr != nil {
		t.Fatalf("flatten: %v", flattenErr)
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
	liveQty, err = svc.waitExchangeFlat(ctx, "BTCUSDT")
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

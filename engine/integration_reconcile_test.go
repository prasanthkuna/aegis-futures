//go:build integration

package engine

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/execution"
	"encore.app/guardian"
	"encore.app/ledger"
	"encore.app/model"
)

func TestPostgresIncompleteLiveCloseStaysReconcilingThenVerified(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	mc := publicTestnet(t)
	rt := newLiveRuntime(t, db, mc, mc)
	ctx := context.Background()

	id, err := rt.Ledger.SaveOpenPosition(ctx, ledgerOpen("BTCUSDT"))
	if err != nil {
		t.Fatal(err)
	}
	pos := &guardian.InternalPosition{
		ID: id, Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, RemainingQty: 0.002,
		EntryPrice: 90000, EntryTime: time.Now().Add(-time.Minute).UnixMilli(),
		Playbook: "reconcile", RiskUSD: 5, Status: "open",
	}
	rt.setOpenPos(pos)
	rt.recordLiveClose(ctx, pos, 90100, 0, "incomplete_close")

	var status, recon string
	var realized *float64
	if err := db.QueryRow(`SELECT status, COALESCE(reconciliation_status,''), realized_pnl FROM positions WHERE id=$1`, id).
		Scan(&status, &recon, &realized); err != nil {
		t.Fatal(err)
	}
	if status != "reconciling" || recon != "reconciling" {
		t.Fatalf("incomplete live close status=%s reconciliation_status=%s", status, recon)
	}
	var verifiedTrades int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM trades
		WHERE mode='live' AND symbol='BTCUSDT' AND COALESCE(reconciliation_status,'verified') IN ('verified','VERIFIED')
			AND exit_reason='incomplete_close'
	`).Scan(&verifiedTrades); err != nil {
		t.Fatal(err)
	}
	if verifiedTrades != 0 {
		t.Fatal("incomplete live close credited a verified trade with estimated PnL")
	}
	if rt.RetryReconcile(ctx, pos) {
		t.Fatal("retry reconciled without exact exchange fills")
	}

	key := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_KEY"))
	secret := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_SECRET"))
	if os.Getenv("AEGIS_TESTNET_INTEGRATION") != "1" || key == "" || secret == "" {
		return
	}

	signed := binanceex.NewClientWithNetwork(key, secret, binanceex.ResolveNetwork(ctx, true))
	if err := signed.LoadExchangeFilters(ctx); err != nil {
		t.Fatal(err)
	}
	lockCtx, lockCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer lockCancel()
	demoConn, lerr := ledger.HoldAdvisoryLock(lockCtx, db, ledger.DemoAccountLockKey)
	if lerr != nil {
		t.Fatalf("demo account lock: %v", lerr)
	}
	t.Cleanup(func() { ledger.ReleaseAdvisoryLock(demoConn, ledger.DemoAccountLockKey) })
	live := newLiveRuntime(t, db, signed, signed)
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_ = live.Execution.FlattenOwned(cctx)
		_ = live.Execution.CancelOwnedOrders(cctx, "BTCUSDT")
	})
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)
	_ = live.Execution.FlattenOwned(ctx)
	if err := live.Execution.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	bt, err := signed.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	last := (binanceex.ParseFloat(bt.BidPrice) + binanceex.ParseFloat(bt.AskPrice)) / 2
	res, err := live.Execution.PlaceEntry(ctx, execution.EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, LimitPrice: last})
	if err != nil {
		t.Fatalf("signed entry: %v", err)
	}
	liveID, err := live.Ledger.SaveOpenPosition(ctx, ledgerOpen("BTCUSDT"))
	if err != nil {
		t.Fatal(err)
	}
	livePos := &guardian.InternalPosition{
		ID: liveID, Symbol: "BTCUSDT", Side: model.SideLong, Quantity: res.FilledQty, RemainingQty: res.FilledQty,
		EntryPrice: res.FilledPx, EntryTime: time.Now().Add(-time.Second).UnixMilli(),
		Playbook: "reconcile_live", RiskUSD: 5, Status: "open", Fees: res.Fees,
		EntryOrderID: res.OrderID, EntryClientOrderID: res.ClientOrderID,
	}
	if err := live.Execution.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty); err != nil {
		t.Fatalf("flatten: %v", err)
	}
	livePos.CloseOrderID = live.Execution.LastCloseOrderID("BTCUSDT")
	livePos.CloseClientOrderID = live.Execution.LastCloseClientOrderID("BTCUSDT")
	if livePos.CloseOrderID <= 0 {
		t.Fatal("flatten did not record close order id")
	}

	deadline := time.Now().Add(20 * time.Second)
	verified := false
	for time.Now().Before(deadline) {
		if live.RetryReconcile(ctx, livePos) {
			verified = true
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !verified {
		live.recordLiveClose(ctx, livePos, res.FilledPx, 0, "signed_close")
		if livePos.Status == "reconciling" {
			for time.Now().Before(deadline) {
				if live.RetryReconcile(ctx, livePos) {
					verified = true
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
		} else {
			verified = true
		}
	}
	if !verified {
		t.Fatal("live close did not reach VERIFIED after exact fills/fees/funding arrived")
	}
	var finalStatus, finalRecon string
	if err := db.QueryRow(`SELECT status, COALESCE(reconciliation_status,'') FROM positions WHERE id=$1`, liveID).
		Scan(&finalStatus, &finalRecon); err != nil {
		t.Fatal(err)
	}
	if finalStatus != "closed" || (finalRecon != "verified" && finalRecon != "VERIFIED") {
		t.Fatalf("verified close status=%s reconciliation_status=%s", finalStatus, finalRecon)
	}
}

func ledgerOpen(symbol string) ledger.OpenPosition {
	return ledger.OpenPosition{
		Symbol: symbol, Side: "LONG", Quantity: 0.002, RemainingQty: 0.002,
		EntryPrice: 90000, Leverage: 5, StopPrice: 89000, TakeProfitPrice: 92000,
		Status: "open", HasStop: true, Playbook: "reconcile", RiskUSD: 5, Paper: false,
	}
}

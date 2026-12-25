//go:build integration

package engine

import (
	"context"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/execution"
	"encore.app/guardian"
	"encore.app/ledger"
	"encore.app/model"
	"os"
	"strings"
)

func TestUnreadableBalanceBlocksLiveSizing(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	rt := newLiveRuntime(t, db, publicTestnet(t), publicTestnet(t))
	qty, err := rt.sizedQty(context.Background(), "BTCUSDT", 90000, 89000, 5)
	if err == nil {
		t.Fatalf("unreadable live balance sized qty=%v from fallback capital", qty)
	}
	if qty != 0 {
		t.Fatalf("unreadable live balance returned qty=%v, want 0", qty)
	}
}

func TestRiskSizedQtyBelowLiveMinNotionalIsRejected(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	mc := publicTestnet(t)
	rt := newPaperRuntime(t, db, mc)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	bt, err := mc.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	px := (binanceex.ParseFloat(bt.BidPrice) + binanceex.ParseFloat(bt.AskPrice)) / 2
	if px <= 0 {
		t.Fatal("no BTCUSDT mark")
	}
	f, err := mc.SymbolFilters("BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	minNotional := binanceex.ParseFloat(f.MinNotional)
	if minNotional <= 0 {
		t.Fatalf("live minNotional missing: %+v", f)
	}
	stop := px * 0.99
	raw := execution.RiskQuantity(config.ActiveCapitalUSD, 0.01, px, stop, 5)
	if raw*px >= minNotional {
		t.Fatalf("test setup produced notional %.8f above live minNotional %.8f", raw*px, minNotional)
	}
	qty, err := rt.sizedQty(ctx, "BTCUSDT", px, stop, 0.01)
	if err == nil {
		t.Fatalf("below-minNotional risk size accepted qty=%v raw=%v minNotional=%v", qty, raw, minNotional)
	}
	if qty != 0 {
		t.Fatalf("rejected size returned qty=%v, want 0", qty)
	}
	if qty > raw {
		t.Fatalf("rejected size rounded up from %v to %v", raw, qty)
	}
}

func TestStartupDBReadFailureKeepsReadyFalse(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	rt := newPaperRuntime(t, db, publicTestnet(t))
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	err := rt.ReconcileStartup(context.Background())
	if err == nil {
		t.Fatal("startup must fail closed when control/position/journal reads fail")
	}
	if rt.Risk.Get().StartupReady {
		t.Fatal("startup DB read failure marked engine ready")
	}
}

func TestAtomicIdempotentVerifiedCloseDoesNotDoubleCredit(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)
	store := newPaperRuntime(t, db, publicTestnet(t)).Ledger
	ctx := context.Background()

	id, err := store.SaveOpenPosition(ctx, ledger.OpenPosition{
		Symbol: "BTCUSDT", Side: "LONG", Quantity: 0.002, RemainingQty: 0.002,
		EntryPrice: 90000, Leverage: 5, StopPrice: 89000, TakeProfitPrice: 92000,
		Status: "open", HasStop: true, Playbook: "p0_atomic", RiskUSD: 5, Paper: false,
		EntryOrderID: 101, CloseOrderID: 202,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM pnl_ledger WHERE trade_id IN (SELECT id FROM trades WHERE position_id=$1)`, id)
		_, _ = db.Exec(`DELETE FROM trades WHERE position_id=$1`, id)
		_, _ = db.Exec(`DELETE FROM positions WHERE id=$1`, id)
	})

	now := time.Now().UTC()
	trade := ledger.ClosedTrade{
		Symbol: "BTCUSDT", Side: "LONG", EntryTime: now.Add(-time.Minute), ExitTime: now,
		EntryPrice: 90000, ExitPrice: 90100, Quantity: 0.002, Leverage: 5,
		GrossPnL: 0.2, Fees: 0.08, NetPnL: 0.12, ExitReason: "p0_atomic", Mode: "live",
		PositionID: id, EntryOrderID: 101, CloseOrderID: 202,
	}
	credited, err := store.PersistVerifiedClose(ctx, id, trade, 90100, 0.12, 0.08, 0, "p0_atomic")
	if err != nil {
		t.Fatal(err)
	}
	if !credited {
		t.Fatal("first verified close did not credit")
	}
	credited, err = store.PersistVerifiedClose(ctx, id, trade, 90100, 0.12, 0.08, 0, "p0_atomic")
	if err != nil {
		t.Fatal(err)
	}
	if credited {
		t.Fatal("restart/retry double-credited verified close")
	}

	var trades, ledgerRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM trades WHERE position_id=$1`, id).Scan(&trades); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM pnl_ledger WHERE trade_id IN (SELECT id FROM trades WHERE position_id=$1)`, id).Scan(&ledgerRows); err != nil {
		t.Fatal(err)
	}
	if trades != 1 || ledgerRows != 1 {
		t.Fatalf("idempotent close trades=%d pnl_ledger=%d", trades, ledgerRows)
	}
	var status, recon string
	if err := db.QueryRow(`SELECT status, COALESCE(reconciliation_status,'') FROM positions WHERE id=$1`, id).Scan(&status, &recon); err != nil {
		t.Fatal(err)
	}
	if status != "closed" || (recon != "verified" && recon != "VERIFIED") {
		t.Fatalf("position status=%s recon=%s", status, recon)
	}
}

func TestExactOrderIDReconcileAndIdempotentRestartCredit(t *testing.T) {
	if os.Getenv("AEGIS_TESTNET_INTEGRATION") != "1" {
		t.Skip("set AEGIS_TESTNET_INTEGRATION=1")
	}
	key := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_KEY"))
	secret := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_SECRET"))
	if key == "" || secret == "" {
		t.Skip("set BINANCE_TESTNET_API_KEY and BINANCE_TESTNET_API_SECRET")
	}
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	signed := binanceex.NewClientWithNetwork(key, secret, binanceex.ResolveNetwork(ctx, true))
	if err := signed.LoadExchangeFilters(ctx); err != nil {
		t.Fatal(err)
	}
	demoConn, err := ledger.HoldAdvisoryLock(ctx, db, ledger.DemoAccountLockKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ledger.ReleaseAdvisoryLock(demoConn, ledger.DemoAccountLockKey) })

	live := newLiveRuntime(t, db, signed, signed)
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_ = live.Execution.FlattenOwned(cctx)
		_ = live.Execution.CancelOwnedOrders(cctx, "BTCUSDT")
	})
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
		t.Fatalf("entry: %v", err)
	}
	id, err := live.Ledger.SaveOpenPosition(ctx, ledger.OpenPosition{
		Symbol: "BTCUSDT", Side: "LONG", Quantity: res.FilledQty, RemainingQty: res.FilledQty,
		EntryPrice: res.FilledPx, Leverage: 5, Status: "open", Paper: false, RiskUSD: 5,
		EntryOrderID: res.OrderID, EntryClientOrderID: res.ClientOrderID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := live.Execution.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty); err != nil {
		t.Fatalf("flatten: %v", err)
	}
	closeOID := live.Execution.LastCloseOrderID("BTCUSDT")
	if res.OrderID <= 0 || closeOID <= 0 {
		t.Fatalf("missing exact order ids entry=%d close=%d", res.OrderID, closeOID)
	}
	fill, err := live.Execution.ReconcileCloseByOrders(ctx, "BTCUSDT", model.SideLong, res.OrderID, closeOID, time.Now().Add(-time.Minute).UnixMilli(), time.Now().UnixMilli())
	if err != nil || fill.ExitPrice <= 0 || fill.Quantity <= 0 {
		t.Fatalf("exact order-id reconcile: %v %+v", err, fill)
	}
	pos := &guardian.InternalPosition{
		ID: id, Symbol: "BTCUSDT", Side: model.SideLong, Quantity: res.FilledQty, RemainingQty: res.FilledQty,
		EntryPrice: res.FilledPx, EntryTime: time.Now().Add(-time.Second).UnixMilli(),
		Playbook: "p0_orderid", RiskUSD: 5, Status: "reconciling", Fees: res.Fees,
		EntryOrderID: res.OrderID, CloseOrderID: closeOID,
	}
	if !live.RetryReconcile(ctx, pos) {
		t.Fatal("first exact-order reconcile did not verify")
	}
	var tradesAfterFirst int
	if err := db.QueryRow(`SELECT COUNT(*) FROM trades WHERE position_id=$1`, id).Scan(&tradesAfterFirst); err != nil {
		t.Fatal(err)
	}
	restarted := newLiveRuntime(t, db, signed, signed)
	if restarted.RetryReconcile(ctx, pos) {
		// second credit must be a no-op even if retry reports success
	}
	var tradesAfterRestart, pnlRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM trades WHERE position_id=$1`, id).Scan(&tradesAfterRestart); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM pnl_ledger WHERE trade_id IN (SELECT id FROM trades WHERE position_id=$1)`, id).Scan(&pnlRows); err != nil {
		t.Fatal(err)
	}
	if tradesAfterFirst != 1 || tradesAfterRestart != 1 || pnlRows != 1 {
		t.Fatalf("restart double-credit trades first=%d restart=%d pnl=%d", tradesAfterFirst, tradesAfterRestart, pnlRows)
	}
}

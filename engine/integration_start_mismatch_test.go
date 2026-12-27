//go:build integration

package engine

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/execution"
	"encore.app/ledger"
	"encore.app/model"
	"encore.app/risk"
)

func persistPausedMismatch(t *testing.T, store *ledger.Store, kill bool) {
	t.Helper()
	now := time.Now().UTC()
	y, w := now.ISOWeek()
	snap := risk.Snapshot{
		KillSwitch:      kill,
		Paused:          true,
		StateMismatch:   true,
		LastDailyReset:  now.Format("2006-01-02"),
		LastWeeklyReset: fmt.Sprintf("%d-W%02d", y, w),
	}
	if err := store.SaveControl(context.Background(), snap); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresPaperStartClearsPersistedMismatchWithOpenPosition(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	config.SetPaperMode(true)
	config.SetDemoNetwork(true)
	t.Cleanup(func() {
		config.SetPaperMode(false)
		config.SetDemoNetwork(false)
	})

	c := publicTestnet(t)
	rt := newPaperRuntime(t, db, c)
	persistPausedMismatch(t, rt.Ledger, true)
	px := seedBTC(t, rt.Hub, c)
	id, err := rt.Ledger.SaveOpenPosition(context.Background(), ledger.OpenPosition{
		Symbol: "BTCUSDT", Side: "LONG", Quantity: 0.01, RemainingQty: 0.01,
		EntryPrice: px, Leverage: 5, StopPrice: px * 0.98, TakeProfitPrice: px * 1.08,
		Status: "open", HasStop: true, StopOrderID: 11, TPOrderID: 12,
		Playbook: "S4_SQUEEZE_LIBERAL", Paper: true, RiskUSD: 4,
	})
	if err != nil {
		t.Fatal(err)
	}

	restarted := newPaperRuntime(t, db, c)
	if err := restarted.ReconcileStartup(context.Background()); err != nil {
		t.Fatalf("startup: %v", err)
	}
	if !restarted.Risk.Get().StateMismatch {
		t.Fatal("persisted state_mismatch was cleared before StartBot verification")
	}
	if restarted.OpenPosition() == nil || restarted.OpenPosition().ID != id {
		t.Fatalf("startup did not restore paper position: %+v", restarted.OpenPosition())
	}
	if err := restarted.StartBot(context.Background()); err != nil {
		t.Fatalf("paper start after persisted mismatch: %v", err)
	}
	snap := restarted.Risk.Get()
	if snap.StateMismatch || snap.KillSwitch || snap.Paused {
		t.Fatalf("start left safety flags mismatch=%v kill=%v paused=%v", snap.StateMismatch, snap.KillSwitch, snap.Paused)
	}
	if restarted.OpenPosition() == nil {
		t.Fatal("paper start dropped the restored open position")
	}
	loaded, err := restarted.Ledger.LoadControl(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if loaded.StateMismatch || loaded.KillSwitch {
		t.Fatalf("persisted control still blocked after verified paper start: %+v", loaded)
	}
}

func TestPostgresLiveStartKeepsMismatchWhenExchangeVerifyFails(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	config.SetPaperMode(false)
	config.SetDemoNetwork(true)
	t.Cleanup(func() {
		config.SetPaperMode(false)
		config.SetDemoNetwork(false)
	})

	mc := publicTestnet(t)
	rt := newLiveRuntime(t, db, mc, mc)
	persistPausedMismatch(t, rt.Ledger, true)
	if _, err := rt.Ledger.SaveOpenPosition(context.Background(), ledger.OpenPosition{
		Symbol: "SOLUSDT", Side: "SHORT", Quantity: 5.87, RemainingQty: 5.87,
		EntryPrice: 59.7803, Leverage: 5, StopPrice: 60.63, TakeProfitPrice: 56.37,
		Status: "open", HasStop: true, StopOrderID: 1, TPOrderID: 2,
		Playbook: "S4_SQUEEZE_LIBERAL", Paper: false, RiskUSD: 5,
	}); err != nil {
		t.Fatal(err)
	}

	restarted := newLiveRuntime(t, db, mc, mc)
	if err := restarted.ReconcileStartup(context.Background()); err != nil {
		t.Fatalf("startup: %v", err)
	}
	if restarted.OpenPosition() == nil {
		t.Fatal("unsigned live startup dropped the persisted SOL position")
	}
	err := restarted.StartBot(context.Background())
	if err == nil {
		t.Fatal("start succeeded without signed exchange verification")
	}
	if !strings.Contains(err.Error(), "state mismatch") && !strings.Contains(err.Error(), "kill switch") {
		t.Fatalf("unexpected start error: %v", err)
	}
	if !restarted.Risk.Get().StateMismatch {
		t.Fatal("failed verification cleared persisted state_mismatch")
	}
	if restarted.OpenPosition() == nil {
		t.Fatal("failed start dropped the persisted position")
	}
}

func TestSignedDemoStartResumesVerifiedProtectedPositionAfterPersistedMismatch(t *testing.T) {
	if os.Getenv("AEGIS_TESTNET_INTEGRATION") != "1" {
		t.Skip("set AEGIS_TESTNET_INTEGRATION=1")
	}
	key, secret := signedTestnetKeys()
	if key == "" || secret == "" {
		t.Skip("set BINANCE_TESTNET_API_KEY and BINANCE_TESTNET_API_SECRET")
	}

	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	config.SetPaperMode(false)
	config.SetDemoNetwork(true)
	t.Cleanup(func() {
		config.SetPaperMode(false)
		config.SetDemoNetwork(false)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	signed := binanceex.NewClientWithNetwork(key, secret, binanceex.ResolveNetwork(ctx, true))
	if err := signed.LoadExchangeFilters(ctx); err != nil {
		t.Fatal(err)
	}
	lockConn, err := ledger.HoldAdvisoryLock(ctx, db, ledger.DemoAccountLockKey)
	if err != nil {
		t.Fatalf("demo account lock: %v", err)
	}
	t.Cleanup(func() { ledger.ReleaseAdvisoryLock(lockConn, ledger.DemoAccountLockKey) })

	rt := newLiveRuntime(t, db, signed, signed)
	prepareSignedDemoSymbol(t, signed, rt.Execution, db, "BTCUSDT")
	if err := rt.Execution.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	res := placeDemoEntry(t, ctx, rt.Execution, signed, execution.EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002})
	stop := res.FilledPx * 0.985
	tp := res.FilledPx * 1.02
	slID, err := rt.Execution.PlaceStopMarket(ctx, "BTCUSDT", model.SideLong, res.FilledQty, stop)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	tpID, err := rt.Execution.PlaceTakeProfit(ctx, "BTCUSDT", model.SideLong, res.FilledQty, tp)
	if err != nil {
		t.Fatalf("tp: %v", err)
	}

	persistPausedMismatch(t, rt.Ledger, true)
	id, err := rt.Ledger.SaveOpenPosition(ctx, ledger.OpenPosition{
		Symbol: "BTCUSDT", Side: "LONG", Quantity: res.FilledQty, RemainingQty: res.FilledQty,
		EntryPrice: res.FilledPx, Leverage: 5, StopPrice: stop, TakeProfitPrice: tp,
		Status: "open", HasStop: true, StopOrderID: slID, TPOrderID: tpID,
		Playbook: "start_mismatch", Paper: false, RiskUSD: 5,
		EntryOrderID: res.OrderID, EntryClientOrderID: res.ClientOrderID,
	})
	if err != nil {
		t.Fatal(err)
	}

	restarted := newLiveRuntime(t, db, signed, signed)
	if err := restarted.ReconcileStartup(ctx); err != nil {
		t.Fatalf("startup: %v", err)
	}
	if !restarted.Risk.Get().StateMismatch {
		t.Fatal("startup cleared persisted mismatch before operator start")
	}
	pos := restarted.OpenPosition()
	if pos == nil || pos.ID != id {
		t.Fatalf("startup position: %+v", pos)
	}
	if err := restarted.StartBot(ctx); err != nil {
		t.Fatalf("verified start: %v", err)
	}
	snap := restarted.Risk.Get()
	if snap.StateMismatch || snap.KillSwitch || snap.Paused {
		t.Fatalf("verified start left mismatch=%v kill=%v paused=%v", snap.StateMismatch, snap.KillSwitch, snap.Paused)
	}
	if restarted.OpenPosition() == nil {
		t.Fatal("verified start dropped the open Demo position")
	}

	chk := restarted.Guardian.Verify(ctx, restarted.OpenPosition())
	if !chk.OK {
		t.Fatalf("position/protection missing after start: %s", chk.Details)
	}
	risks, err := signed.PositionRisk(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	live := 0.0
	for _, r := range risks {
		if r.Symbol == "BTCUSDT" {
			live = binanceex.ParseFloat(r.PositionAmt)
		}
	}
	if live <= 0 {
		t.Fatalf("exchange position gone after start, amt=%v", live)
	}
	algos, err := signed.OpenAlgoOrders(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	var sawSL bool
	for _, o := range algos {
		if o.AlgoID == slID {
			sawSL = true
		}
	}
	if !sawSL {
		t.Fatalf("stop %d missing after start: %+v", slID, algos)
	}
}

func TestSignedDemoStartRefusesMismatchWhenStopMissing(t *testing.T) {
	if os.Getenv("AEGIS_TESTNET_INTEGRATION") != "1" {
		t.Skip("set AEGIS_TESTNET_INTEGRATION=1")
	}
	key, secret := signedTestnetKeys()
	if key == "" || secret == "" {
		t.Skip("set BINANCE_TESTNET_API_KEY and BINANCE_TESTNET_API_SECRET")
	}

	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	config.SetPaperMode(false)
	config.SetDemoNetwork(true)
	t.Cleanup(func() {
		config.SetPaperMode(false)
		config.SetDemoNetwork(false)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	signed := binanceex.NewClientWithNetwork(key, secret, binanceex.ResolveNetwork(ctx, true))
	if err := signed.LoadExchangeFilters(ctx); err != nil {
		t.Fatal(err)
	}
	lockConn, err := ledger.HoldAdvisoryLock(ctx, db, ledger.DemoAccountLockKey)
	if err != nil {
		t.Fatalf("demo account lock: %v", err)
	}
	t.Cleanup(func() { ledger.ReleaseAdvisoryLock(lockConn, ledger.DemoAccountLockKey) })

	rt := newLiveRuntime(t, db, signed, signed)
	prepareSignedDemoSymbol(t, signed, rt.Execution, db, "BTCUSDT")
	if err := rt.Execution.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	res := placeDemoEntry(t, ctx, rt.Execution, signed, execution.EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002})
	persistPausedMismatch(t, rt.Ledger, true)
	if _, err := rt.Ledger.SaveOpenPosition(ctx, ledger.OpenPosition{
		Symbol: "BTCUSDT", Side: "LONG", Quantity: res.FilledQty, RemainingQty: res.FilledQty,
		EntryPrice: res.FilledPx, Leverage: 5, StopPrice: res.FilledPx * 0.985, TakeProfitPrice: res.FilledPx * 1.02,
		Status: "open", HasStop: false, Playbook: "start_mismatch_naked", Paper: false, RiskUSD: 5,
		EntryOrderID: res.OrderID, EntryClientOrderID: res.ClientOrderID, Unprotected: true,
	}); err != nil {
		t.Fatal(err)
	}

	restarted := newLiveRuntime(t, db, signed, signed)
	if err := restarted.ReconcileStartup(ctx); err != nil {
		t.Fatalf("startup: %v", err)
	}
	err = restarted.StartBot(ctx)
	if err == nil {
		t.Fatal("start succeeded with a missing protective stop")
	}
	if !restarted.Risk.Get().StateMismatch {
		t.Fatal("missing-stop start cleared state_mismatch")
	}
	risks, qerr := signed.PositionRisk(ctx, "BTCUSDT")
	if qerr != nil {
		t.Fatal(qerr)
	}
	live := 0.0
	for _, r := range risks {
		if r.Symbol == "BTCUSDT" {
			live = binanceex.ParseFloat(r.PositionAmt)
		}
	}
	if live <= 0 {
		t.Fatal("refused start flattened the Demo position")
	}
}

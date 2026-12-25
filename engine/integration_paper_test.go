//go:build integration

package engine

import (
	"context"
	"testing"
	"time"

	"os"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/ledger"
	"encore.app/model"
)

func TestPaperTradePersistsExitAndDoesNotResurrect(t *testing.T) {
	if os.Getenv("AEGIS_TESTNET_INTEGRATION") != "1" {
		t.Skip("set AEGIS_TESTNET_INTEGRATION=1")
	}
	if key, secret := signedTestnetKeys(); key == "" || secret == "" {
		t.Skip("set BINANCE_TESTNET_API_KEY and BINANCE_TESTNET_API_SECRET")
	}
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	mc := publicTestnet(t)
	rt := newPaperRuntime(t, db, mc)
	if rt.Execution == nil || rt.Execution.Client != nil {
		t.Fatal("paper runtime must not wire a live execution client")
	}
	px := seedBTC(t, rt.Hub, mc)
	ctx := context.Background()
	if err := rt.ReconcileStartup(ctx); err != nil {
		t.Fatal(err)
	}

	sig := model.ProSignal{
		Symbol: "BTCUSDT", Side: model.SideLong, Playbook: "paper_e2e",
		Strength: 90, Session: "TEST", Extra: model.SignalExtra{ATR: px * 0.004},
	}
	if err := rt.tryEnterSignal(ctx, sig); err != nil {
		t.Fatalf("paper entry: %v", err)
	}
	pos := rt.OpenPosition()
	if pos == nil || !pos.Paper || pos.ID <= 0 {
		t.Fatalf("expected persisted paper position, got %+v", pos)
	}
	if rt.Execution.LiveOrderAttempts() != 0 {
		t.Fatalf("paper entry sent %d live order requests", rt.Execution.LiveOrderAttempts())
	}

	var status string
	var paper bool
	var entry float64
	if err := db.QueryRow(`SELECT status, paper, entry_price FROM positions WHERE id=$1`, pos.ID).Scan(&status, &paper, &entry); err != nil {
		t.Fatal(err)
	}
	if status != "open" || !paper || entry <= 0 {
		t.Fatalf("postgres open paper row status=%s paper=%v entry=%v", status, paper, entry)
	}

	stopMark := pos.StopPrice - 1
	rt.Hub.SetMarketSnapshot("BTCUSDT", stopMark, 1)
	rt.Hub.OnBookTicker(binanceex.BookTicker{Symbol: "BTCUSDT", BidPrice: stopMark, AskPrice: stopMark})
	rt.manageCoreSwingPosition(ctx, pos)

	if rt.OpenPosition() != nil {
		t.Fatal("paper exit left in-memory position")
	}
	var closedStatus, reason string
	var exitPx, realized float64
	var closedAt time.Time
	if err := db.QueryRow(`
		SELECT status, COALESCE(exit_price,0), COALESCE(realized_pnl,0), COALESCE(exit_reason,''), closed_at
		FROM positions WHERE id=$1
	`, pos.ID).Scan(&closedStatus, &exitPx, &realized, &reason, &closedAt); err != nil {
		t.Fatal(err)
	}
	if closedStatus != "closed" || exitPx <= 0 || closedAt.IsZero() {
		t.Fatalf("paper exit not persisted status=%s exit=%v realized=%v reason=%s closed=%v",
			closedStatus, exitPx, realized, reason, closedAt)
	}
	var tradeCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM trades WHERE mode='paper' AND symbol='BTCUSDT' AND exit_time IS NOT NULL`).Scan(&tradeCount); err != nil {
		t.Fatal(err)
	}
	if tradeCount < 1 {
		t.Fatal("paper exit did not insert a closed paper trade")
	}

	restarted := newPaperRuntime(t, db, mc)
	seedBTC(t, restarted.Hub, mc)
	if err := restarted.ReconcileStartup(ctx); err != nil {
		t.Fatal(err)
	}
	if restarted.OpenPosition() != nil {
		t.Fatalf("restart resurrected closed paper position: %+v", restarted.OpenPosition())
	}
	if restarted.Execution.LiveOrderAttempts() != 0 {
		t.Fatal("restart attempted live orders")
	}
}

func TestPaperStartupIgnoresPersistedLivePosition(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	var liveID int64
	if err := db.QueryRow(`
		INSERT INTO positions (symbol, side, quantity, remaining_qty, entry_price, leverage, stop_price, take_profit_price, status, has_stop, paper)
		VALUES ('BTCUSDT','LONG',0.002,0.002,90000,5,89000,92000,'open',true,false)
		RETURNING id
	`).Scan(&liveID); err != nil {
		t.Fatal(err)
	}

	mc := publicTestnet(t)
	rt := newPaperRuntime(t, db, mc)
	if err := rt.ReconcileStartup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rt.OpenPosition() != nil {
		t.Fatalf("paper startup loaded live position: %+v", rt.OpenPosition())
	}

	config.SetPaperMode(false)
	live := newPaperRuntime(t, db, mc)
	config.SetPaperMode(false)
	if err := live.ReconcileStartup(context.Background()); err != nil {
		t.Fatal(err)
	}
	pos := live.OpenPosition()
	if pos == nil || pos.Paper || pos.ID != liveID {
		t.Fatalf("live startup should reload live position, got %+v", pos)
	}
	config.SetPaperMode(true)
}

func ledgerTrade(mode string, exit time.Time, net float64) ledger.ClosedTrade {
	return ledger.ClosedTrade{
		Symbol: "BTCUSDT", Side: "LONG", EntryTime: exit.Add(-time.Hour), ExitTime: exit,
		EntryPrice: 90000, ExitPrice: 89900, Quantity: 0.002, Leverage: 5,
		GrossPnL: net + 0.08, Fees: 0.08, NetPnL: net, ExitReason: "equity", Mode: mode,
	}
}

func TestPaperBalanceUsesCumulativeEquity(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`DELETE FROM trades WHERE mode='paper' AND exit_reason='equity'`)
	store := newPaperRuntime(t, db, publicTestnet(t)).Ledger
	ctx := context.Background()
	now := time.Now().UTC()
	before, beforeFees, _, err := store.CumulativeNetPnL(ctx, "paper")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InsertClosedTrade(ctx, ledgerTrade("paper", now.Add(-10*24*time.Hour), -7.5)); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertClosedTrade(ctx, ledgerTrade("paper", now, 2.5)); err != nil {
		t.Fatal(err)
	}
	net, fees, _, err := store.CumulativeNetPnL(ctx, "paper")
	if err != nil {
		t.Fatal(err)
	}
	delta := net - before
	if delta > -4.9 || delta < -5.1 {
		t.Fatalf("cumulative paper net delta=%v want -5 (not weekly-only)", delta)
	}
	if fees-beforeFees < 0.15 {
		t.Fatalf("fee delta=%v", fees-beforeFees)
	}
	capital := config.Live.Get().ActiveCapitalUSD
	if capital+delta >= capital {
		t.Fatalf("paper equity %v should reflect cumulative loss from %v", capital+delta, capital)
	}
	var weekOnly float64
	if err := db.QueryRow(`
		SELECT COALESCE(SUM(net_pnl),0) FROM trades
		WHERE mode='paper' AND exit_reason='equity' AND exit_time >= date_trunc('week', NOW() AT TIME ZONE 'UTC')
	`).Scan(&weekOnly); err != nil {
		t.Fatal(err)
	}
	if mathAbs(weekOnly-delta) < 1e-9 {
		t.Fatalf("weekly paper pnl %v equals cumulative delta %v; old trade was excluded from the equity check window incorrectly or weekly is being used as balance", weekOnly, delta)
	}
}

func mathAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

//go:build integration

package ledger

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"encore.app/risk"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func postgresDSN() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	if v := os.Getenv("AEGIS_TEST_DATABASE_URL"); v != "" {
		return v
	}
	return "postgres://aegis:aegis@127.0.0.1:5432/aegis?sslmode=disable"
}

func openPG(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", postgresDSN())
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("postgres not reachable at %s: %v", postgresDSN(), err)
	}
	return db
}

func applyMigrations(t *testing.T, db *sql.DB) {
	t.Helper()
	root := filepath.Join("..", "aegis", "migrations")
	for _, name := range []string{"1_schema.up.sql", "2_phase1.up.sql", "3_lock_live_profile.up.sql", "4_phase1_blockers.up.sql", "5_phase1_edge.up.sql"} {
		body, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
}

func TestPostgresLedgerControlPositionTradeAndRestart(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	store := NewSQL(SQLFromStdlib(db))
	ctx := context.Background()
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	eng := risk.NewEngine()
	eng.Kill()
	eng.RecordClosePnL(-12.5)
	if err := store.SaveControl(ctx, eng.Get()); err != nil {
		t.Fatalf("save control: %v", err)
	}
	loaded, err := store.LoadControl(ctx)
	if err != nil {
		t.Fatalf("load control: %v", err)
	}
	if !loaded.KillSwitch || !loaded.Paused {
		t.Fatalf("kill/pause not persisted: %+v", loaded)
	}
	if loaded.DailyPnL > -12.4 || loaded.DailyPnL < -12.6 {
		t.Fatalf("daily pnl=%v", loaded.DailyPnL)
	}

	id, err := store.SaveOpenPosition(ctx, OpenPosition{
		Symbol: "BTCUSDT", Side: "LONG", Quantity: 0.002, RemainingQty: 0.002,
		EntryPrice: 90000, Leverage: 5, StopPrice: 89000, TakeProfitPrice: 92000,
		Status: "open", HasStop: true, StopOrderID: 11, Playbook: "smoke", RiskUSD: 5,
	})
	if err != nil {
		t.Fatalf("save position: %v", err)
	}
	open, err := store.LoadOpenPosition(ctx)
	if err != nil || open == nil {
		t.Fatalf("load open: %v %+v", err, open)
	}
	if open.ID != id || open.Symbol != "BTCUSDT" {
		t.Fatalf("open mismatch %+v", open)
	}

	if err := store.InsertOrder(ctx, "BTCUSDT", "BUY", "LIMIT", "ae_btcusdt_1", 99, 90000, 0.002, "FILLED", false); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertFill(ctx, "BTCUSDT", 90000, 0.002, 0.04); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.InsertClosedTrade(ctx, ClosedTrade{
		Symbol: "BTCUSDT", Side: "LONG", EntryTime: now.Add(-time.Minute), ExitTime: now,
		EntryPrice: 90000, ExitPrice: 90100, Quantity: 0.002, Leverage: 5,
		GrossPnL: 0.2, Fees: 0.08, NetPnL: 0.12, ExitReason: "smoke", Mode: "live",
	}); err != nil {
		t.Fatal(err)
	}
	today, week, fees, err := store.RealizedPnLSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fees < 0.08 || today == 0 && week == 0 {
		t.Fatalf("pnl summary today=%v week=%v fees=%v", today, week, fees)
	}

	if err := store.ClosePosition(ctx, id, "closed"); err != nil {
		t.Fatal(err)
	}
	open, err = store.LoadOpenPosition(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if open != nil {
		t.Fatalf("expected no open position after close, got %+v", open)
	}

	// Restart simulation: reload control and confirm kill survives.
	again, err := store.LoadControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !again.KillSwitch {
		t.Fatal("kill_switch did not persist across reload")
	}

	var lev int
	var cap float64
	var mt string
	if err := db.QueryRow(`SELECT max_leverage, active_capital_usd, margin_type FROM bot_config WHERE id='default'`).Scan(&lev, &cap, &mt); err != nil {
		t.Fatal(err)
	}
	if lev != 5 || cap != 500 || mt != "ISOLATED" {
		t.Fatalf("live profile lev=%d cap=%v margin=%s", lev, cap, mt)
	}
}

func TestPostgresStartupReconciliationLoadsKillAndOpenPosition(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	store := NewSQL(SQLFromStdlib(db))
	ctx := context.Background()
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	eng := risk.NewEngine()
	eng.Kill()
	eng.Pause()
	if err := store.SaveControl(ctx, eng.Get()); err != nil {
		t.Fatal(err)
	}
	id, err := store.SaveOpenPosition(ctx, OpenPosition{
		Symbol: "BTCUSDT", Side: "LONG", Quantity: 0.002, RemainingQty: 0.002,
		EntryPrice: 90000, Leverage: 5, StopPrice: 89000, TakeProfitPrice: 92000,
		Status: "open", HasStop: true, StopOrderID: 42, TPOrderID: 43, Playbook: "reconcile", RiskUSD: 5,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate process restart: new store handle, reload persisted control + open position.
	restarted := NewSQL(SQLFromStdlib(db))
	ctrl, err := restarted.LoadControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !ctrl.KillSwitch || !ctrl.Paused {
		t.Fatalf("startup control not restored: %+v", ctrl)
	}
	open, err := restarted.LoadOpenPosition(ctx)
	if err != nil || open == nil {
		t.Fatalf("startup position not restored: %v %+v", err, open)
	}
	if open.ID != id || open.StopOrderID != 42 || open.TPOrderID != 43 || !open.HasStop {
		t.Fatalf("startup position mismatch: %+v", open)
	}
	if err := restarted.ClosePosition(ctx, id, "closed"); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresDailyWeeklyResetMarkers(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	store := NewSQL(SQLFromStdlib(db))
	ctx := context.Background()

	eng := risk.NewEngine()
	eng.ClearKill()
	eng.Resume()
	eng.RecordClosePnL(-3)
	snap := eng.Get()
	snap.LastDailyReset = "2026-01-01"
	snap.LastWeeklyReset = "2026-W01"
	snap.DailyPnL = -3
	snap.WeeklyPnL = -3
	if err := store.SaveControl(ctx, snap); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	eng.Load(loaded)
	eng.ResetDailyIfNeeded(time.Date(2026, 1, 2, 0, 5, 0, 0, time.UTC))
	after := eng.Get()
	if after.DailyPnL != 0 {
		t.Fatalf("daily pnl not reset: %v", after.DailyPnL)
	}
	if after.LastDailyReset != "2026-01-02" {
		t.Fatalf("daily marker %s", after.LastDailyReset)
	}
	if err := store.SaveControl(ctx, after); err != nil {
		t.Fatal(err)
	}
}

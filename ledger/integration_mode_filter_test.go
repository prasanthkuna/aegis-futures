//go:build integration

package ledger

import (
	"context"
	"testing"
	"time"
)

func TestClosedTradesStaySeparatedByMode(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	store := NewSQL(SQLFromStdlib(db))
	ctx := context.Background()
	now := time.Now().UTC()
	if err := store.InsertClosedTrade(ctx, ClosedTrade{
		Symbol: "BTCUSDT", Side: "LONG", EntryTime: now.Add(-2 * time.Hour), ExitTime: now.Add(-time.Hour),
		EntryPrice: 100, ExitPrice: 101, Quantity: 0.01, Leverage: 5,
		GrossPnL: 1, Fees: 0.1, NetPnL: 0.9, RMultiple: 0.2, ExitReason: "core_tp_rr",
		Playbook: "S4_SQUEEZE_LIBERAL", Session: "CORE_1H", Mode: "paper",
	}); err != nil {
		t.Fatalf("insert paper trade: %v", err)
	}
	if err := store.InsertClosedTrade(ctx, ClosedTrade{
		Symbol: "ETHUSDT", Side: "SHORT", EntryTime: now.Add(-3 * time.Hour), ExitTime: now.Add(-90 * time.Minute),
		EntryPrice: 200, ExitPrice: 198, Quantity: 0.02, Leverage: 5,
		GrossPnL: 2, Fees: 0.2, NetPnL: 1.8, RMultiple: 0.4, ExitReason: "guardian_emergency_close",
		Playbook: "S11_EMA_TREND_STRICT", Session: "CORE_1H", Mode: "live",
	}); err != nil {
		t.Fatalf("insert live trade: %v", err)
	}
	paper, err := store.LoadClosedTrades(ctx, "paper")
	if err != nil {
		t.Fatal(err)
	}
	live, err := store.LoadClosedTrades(ctx, "live")
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range paper {
		if tr.Mode != "paper" {
			t.Fatalf("paper query returned mode=%s symbol=%s", tr.Mode, tr.Symbol)
		}
	}
	for _, tr := range live {
		if tr.Mode != "live" {
			t.Fatalf("live query returned mode=%s symbol=%s", tr.Mode, tr.Symbol)
		}
	}
	foundPaper, foundLive := false, false
	for _, tr := range paper {
		if tr.Symbol == "BTCUSDT" && tr.ExitReason == "core_tp_rr" {
			foundPaper = true
		}
		if tr.Symbol == "ETHUSDT" {
			t.Fatal("paper history mixed in a live trade")
		}
	}
	for _, tr := range live {
		if tr.Symbol == "ETHUSDT" && tr.ExitReason == "guardian_emergency_close" {
			foundLive = true
		}
		if tr.Symbol == "BTCUSDT" && tr.Mode == "paper" {
			t.Fatal("live history mixed in a paper trade")
		}
	}
	if !foundPaper || !foundLive {
		t.Fatalf("mode-filtered history missing inserted rows paper=%v live=%v", foundPaper, foundLive)
	}
}

func TestResolveGuardianAlertsMarksHistoricalRowsResolved(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	store := NewSQL(SQLFromStdlib(db))
	ctx := context.Background()
	if err := store.InsertRiskEvent(ctx, "critical", "guardian", "BTCUSDT", "missing_exchange_stop", "emergency_close"); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolveRiskEvents(ctx, "guardian", ""); err != nil {
		t.Fatal(err)
	}
	var unresolved int
	if err := db.QueryRow(`SELECT COUNT(*) FROM risk_events WHERE type='guardian' AND resolved=false AND message='missing_exchange_stop'`).Scan(&unresolved); err != nil {
		t.Fatal(err)
	}
	if unresolved != 0 {
		t.Fatalf("guardian alerts stayed unresolved: %d", unresolved)
	}
}

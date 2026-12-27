//go:build integration

package ledger

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDemoAttributionUsesExchangeFillsAndSeparatesEarlierUnscopedTrades(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	store := NewSQL(SQLFromStdlib(db))
	ctx := context.Background()

	_, _ = db.Exec(`DELETE FROM pnl_ledger`)
	_, _ = db.Exec(`DELETE FROM trades WHERE COALESCE(environment,'') = '' OR entry_time >= '2026-12-25'`)

	solEntry := time.Date(2026, 12, 26, 4, 14, 39, 0, time.UTC)
	solExit := time.Date(2026, 12, 26, 4, 15, 24, 0, time.UTC)
	btc1Entry := time.Date(2026, 12, 26, 4, 26, 24, 0, time.UTC)
	btc1Exit := time.Date(2026, 12, 26, 4, 26, 43, 0, time.UTC)
	btc2Entry := time.Date(2026, 12, 26, 4, 31, 17, 0, time.UTC)
	btc2Exit := time.Date(2026, 12, 26, 4, 31, 48, 0, time.UTC)
	btc2Dust := time.Date(2026, 12, 26, 4, 34, 6, 0, time.UTC)
	legacyExit := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)

	insert := func(tr ClosedTrade) {
		t.Helper()
		if err := store.InsertClosedTrade(ctx, tr); err != nil {
			t.Fatalf("insert %s: %v", tr.Symbol, err)
		}
	}
	insert(ClosedTrade{
		Symbol: "SOLUSDT", Side: "SHORT", EntryTime: solEntry, ExitTime: solExit,
		EntryPrice: 59.75, ExitPrice: 59.74, Quantity: 5.87, Leverage: 5,
		GrossPnL: 0.0587, Fees: 0.28, NetPnL: -0.2213, Mode: "live",
		EntryOrderID: 4272566275, CloseOrderID: 4272566751,
	})
	insert(ClosedTrade{
		Symbol: "BTCUSDT", Side: "SHORT", EntryTime: btc1Entry, ExitTime: btc1Exit,
		EntryPrice: 48828.40, ExitPrice: 48841.17, Quantity: 0.0123, Leverage: 5,
		GrossPnL: -0.157, Fees: 0.48, NetPnL: -0.637, Mode: "live",
		EntryOrderID: 28751659770, CloseOrderID: 28751660119,
	})
	insert(ClosedTrade{
		Symbol: "BTCUSDT", Side: "SHORT", EntryTime: btc2Entry, ExitTime: btc2Exit,
		EntryPrice: 49111.261111, ExitPrice: 48989.75, Quantity: 0.0071, Leverage: 5,
		GrossPnL: 0.87, Fees: 0.28, NetPnL: 0.59, Mode: "live",
		EntryOrderID: 28751666511, CloseOrderID: 28751667452,
	})
	insert(ClosedTrade{
		Symbol: "BTCUSDT", Side: "SHORT", EntryTime: legacyExit.Add(-time.Hour), ExitTime: legacyExit,
		EntryPrice: 49000, ExitPrice: 48900, Quantity: 0.01, Leverage: 5,
		GrossPnL: 1, Fees: 0.2, NetPnL: 0.8, Mode: "live",
	})

	fills := []ExchangeFill{
		{Symbol: "SOLUSDT", Side: "SELL", Qty: 5.87, Price: 59.75, OrderID: 4272566275, Time: solEntry},
		{Symbol: "SOLUSDT", Side: "BUY", Qty: 5.87, Price: 59.74, OrderID: 4272566751, Time: solExit},
		{Symbol: "SOLUSDT", Side: "SELL", Qty: 0.17, Price: 59.79, OrderID: 4272576643, Time: time.Date(2026, 12, 26, 4, 34, 45, 0, time.UTC)},
		{Symbol: "SOLUSDT", Side: "SELL", Qty: 5.70, Price: 59.78, OrderID: 4272576643, Time: time.Date(2026, 12, 26, 4, 34, 45, 0, time.UTC)},
		{Symbol: "BTCUSDT", Side: "SELL", Qty: 0.0123, Price: 48828.40, OrderID: 28751659770, Time: btc1Entry},
		{Symbol: "BTCUSDT", Side: "BUY", Qty: 0.0020, Price: 48837.90, OrderID: 28751660119, Time: btc1Exit},
		{Symbol: "BTCUSDT", Side: "BUY", Qty: 0.0103, Price: 48841.80, OrderID: 28751660119, Time: btc1Exit},
		{Symbol: "BTCUSDT", Side: "SELL", Qty: 0.0011, Price: 49166.20, OrderID: 28751666511, Time: btc2Entry},
		{Symbol: "BTCUSDT", Side: "SELL", Qty: 0.0021, Price: 49150.60, OrderID: 28751666511, Time: btc2Entry},
		{Symbol: "BTCUSDT", Side: "SELL", Qty: 0.0020, Price: 49092.60, OrderID: 28751666511, Time: btc2Entry},
		{Symbol: "BTCUSDT", Side: "SELL", Qty: 0.0020, Price: 49058.40, OrderID: 28751666511, Time: btc2Entry},
		{Symbol: "BTCUSDT", Side: "BUY", Qty: 0.0012, Price: 48989.60, OrderID: 28751667452, Time: time.Date(2026, 12, 26, 4, 31, 41, 0, time.UTC)},
		{Symbol: "BTCUSDT", Side: "BUY", Qty: 0.0059, Price: 48989.60, OrderID: 28751667452, Time: time.Date(2026, 12, 26, 4, 31, 41, 0, time.UTC)},
		{Symbol: "BTCUSDT", Side: "BUY", Qty: 0.0001, Price: 49000.40, OrderID: 28751673837, Time: btc2Dust},
	}
	trips := ReconstructClosedRoundTrips(fills)
	if len(trips) != 3 {
		t.Fatalf("closed demo round trips=%d want 3 (open SOL short must stay open)", len(trips))
	}

	rows, err := store.ListUnscopedClosedTrades(ctx, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"SOLUSDT": 1, "BTCUSDT": 3}
	got := map[string]int{}
	filtered := rows[:0]
	for _, row := range rows {
		if row.EntryTime.Before(time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)) || !row.EntryTime.Before(time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)) {
			continue
		}
		filtered = append(filtered, row)
		got[row.Symbol]++
	}
	rows = filtered
	if got["SOLUSDT"] != want["SOLUSDT"] || got["BTCUSDT"] != want["BTCUSDT"] || len(rows) != 4 {
		t.Fatalf("unscoped fixture rows=%d counts=%v want 4", len(rows), got)
	}
	provenStart := time.Date(2026, 12, 26, 4, 14, 0, 0, time.UTC)
	accountKey := "demo-test-key"
	attributed := 0
	for _, row := range rows {
		if row.ExitTime.Before(provenStart) {
			continue
		}
		if _, ok := MatchRoundTrip(row, trips); !ok {
			t.Fatalf("proven demo trade was not uniquely matched: %+v", row)
		}
		if err := store.AttributeClosedTrade(ctx, row.ID, "demo", accountKey); err != nil {
			t.Fatal(err)
		}
		attributed++
	}
	if attributed != 3 {
		t.Fatalf("attributed=%d want 3", attributed)
	}
	if err := store.MarkUnmatchedUnscopedLegacy(ctx, provenStart); err != nil {
		t.Fatal(err)
	}

	demo, err := store.ListClosedTradesForEnvironment(ctx, "live", "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(demo) != 3 {
		t.Fatalf("demo trades=%d want 3", len(demo))
	}
	foundTrade3 := false
	for _, tr := range demo {
		if tr.Environment != "demo" || tr.AccountKey != accountKey {
			t.Fatalf("demo trade missing provenance: %+v", tr)
		}
		if tr.ExitTime.Before(provenStart) {
			t.Fatalf("legacy trade leaked into demo list: %+v", tr)
		}
		if tr.Symbol == "BTCUSDT" && tr.Quantity == 0.0071 {
			foundTrade3 = true
		}
	}
	if !foundTrade3 {
		t.Fatal("trade 3 BTCUSDT 0.0071 was not restored to Demo history")
	}

	_, _, _, _, unscoped, err := store.WindowedLedger(ctx, "demo", accountKey, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if unscoped != 0 {
		t.Fatalf("reconciliation still blocked by unscoped=%d", unscoped)
	}

	var legacyCohort, legacyEnv string
	if err := db.QueryRow(`SELECT COALESCE(cohort,''), COALESCE(environment,'') FROM trades WHERE exit_time < $1`, provenStart).Scan(&legacyCohort, &legacyEnv); err != nil {
		t.Fatal(err)
	}
	if legacyEnv != "" {
		t.Fatalf("legacy trade was relabeled environment=%s", legacyEnv)
	}
	if legacyCohort != "legacy_test" {
		t.Fatalf("legacy trade cohort=%s want legacy_test", legacyCohort)
	}

	if err := store.InsertRiskEvent(ctx, "warning", "guardian", "SOLUSDT", `open_orders_err: Get "https://demo-fapi.binance.com/fapi/v1/openOrders?recvWindow=5000&timestamp=1&signature=abcdef123456": context deadline exceeded`, "pause"); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := db.QueryRow(`SELECT message FROM risk_events WHERE type='guardian' AND symbol='SOLUSDT' ORDER BY id DESC LIMIT 1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == "" || strings.Contains(stored, "signature=abcdef") || !strings.Contains(stored, "signature=REDACTED") {
		t.Fatalf("stored risk event still contains signature: %s", stored)
	}
}

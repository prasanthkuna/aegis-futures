//go:build integration

package ledger

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"
)

func TestDemoReconciliationExplainsEarlierActivityOpenFeesAndDust(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	store := NewSQL(SQLFromStdlib(db))
	store.Environment = "demo"
	store.AccountKey = "recon-demo"
	ctx := context.Background()
	_, _ = db.Exec(`DELETE FROM pnl_ledger`)
	_, _ = db.Exec(`DELETE FROM trades WHERE account_key = 'recon-demo' OR COALESCE(environment,'') = ''`)

	insert := func(tr ClosedTrade) {
		t.Helper()
		tr.Environment = "demo"
		tr.AccountKey = "recon-demo"
		tr.Mode = "live"
		if err := store.InsertClosedTrade(ctx, tr); err != nil {
			t.Fatalf("insert %s: %v", tr.Symbol, err)
		}
	}
	insert(ClosedTrade{
		Symbol: "SOLUSDT", Side: "SHORT", EntryTime: time.Date(2026, 12, 26, 4, 14, 39, 0, time.UTC),
		ExitTime: time.Date(2026, 12, 26, 4, 15, 24, 0, time.UTC), EntryPrice: 59.75, ExitPrice: 59.74,
		Quantity: 5.87, Leverage: 5, GrossPnL: 0.05869999, Fees: 0.28056252, NetPnL: -0.22186253,
		EntryOrderID: 4272566275, CloseOrderID: 4272566751,
	})
	insert(ClosedTrade{
		Symbol: "BTCUSDT", Side: "SHORT", EntryTime: time.Date(2026, 12, 26, 4, 26, 24, 0, time.UTC),
		ExitTime: time.Date(2026, 12, 26, 4, 26, 43, 0, time.UTC), EntryPrice: 48828.40, ExitPrice: 48841.17,
		Quantity: 0.0123, Leverage: 5, GrossPnL: -0.15702, Fees: 0.48053425, NetPnL: -0.63755425,
		EntryOrderID: 28751659770, CloseOrderID: 28751660119,
	})
	insert(ClosedTrade{
		Symbol: "BTCUSDT", Side: "SHORT", EntryTime: time.Date(2026, 12, 26, 4, 31, 17, 0, time.UTC),
		ExitTime: time.Date(2026, 12, 26, 4, 31, 41, 0, time.UTC), EntryPrice: 49111.261111, ExitPrice: 48989.75,
		Quantity: 0.0071, Leverage: 5, GrossPnL: 0.86379388, Fees: 0.28057087, NetPnL: 0.58322301,
		EntryOrderID: 28751666511, CloseOrderID: 28751667452,
	})

	since := time.Now().UTC().Add(-30 * 24 * time.Hour)
	realized, fees, funding, net, unscoped, err := store.WindowedLedger(ctx, "demo", "recon-demo", since)
	if err != nil {
		t.Fatal(err)
	}
	if unscoped != 0 {
		t.Fatalf("unscoped=%d", unscoped)
	}
	if math.Abs(realized-0.76547387) > 1e-8 || math.Abs(fees-1.04166764) > 1e-8 {
		t.Fatalf("ledger realized=%v fees=%v", realized, fees)
	}
	bound, err := store.ListBoundClosedTrades(ctx, "demo", "recon-demo", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(bound) != 3 {
		t.Fatalf("bound trades=%d", len(bound))
	}

	explained := ExplainDemoReconciliation(DemoReconInput{
		IncomeVerified: true, LedgerVerified: true,
		ExchangeRealized: 0.27759025, ExchangeFees: 4.52402916, ExchangeFunding: 0.09784364,
		ExchangeNet: -4.14859527, ExchangeUnrealized: -4.02040021,
		EarlierRealized: -0.49896973, EarlierFees: 3.3400374, EarlierFunding: 0,
		StrategyRealized: 0.77655998, StrategyFees: 1.18399176, StrategyFunding: 0.09784364,
		LedgerRealized: realized, LedgerFees: fees, LedgerFunding: funding, LedgerNet: net,
		OpenSymbol: "SOLUSDT", HasOpenPosition: true, OpenFees: 0.14036411, OpenFeesKnown: true, OpenFunding: 0.09784364,
		LeftoverRealized: 0.01108611, LeftoverFees: 0.00196001, LeftoverKnown: true, LeftoverOrders: []int64{28751673837},
	})
	if !explained.Verified {
		t.Fatalf("evidenced Demo books should reconcile: %s", explained.Note)
	}
	if !strings.Contains(explained.Note, "Earlier test activity") {
		t.Fatalf("note hid earlier activity: %s", explained.Note)
	}
	if !strings.Contains(explained.Note, "open SOLUSDT") {
		t.Fatalf("note hid the open position: %s", explained.Note)
	}
	if !strings.Contains(explained.Note, "28751673837") {
		t.Fatalf("note hid the leftover fill: %s", explained.Note)
	}

	unverified := ExplainDemoReconciliation(DemoReconInput{
		IncomeVerified: true, LedgerVerified: true,
		ExchangeRealized: 0.27759025, ExchangeFees: 4.52402916, ExchangeFunding: 0.09784364,
		ExchangeNet:     -4.14859527,
		EarlierRealized: -0.49896973, EarlierFees: 3.3400374,
		StrategyRealized: 0.77655998, StrategyFees: 1.18399176, StrategyFunding: 0.09784364,
		LedgerRealized: realized, LedgerFees: fees, LedgerFunding: funding, LedgerNet: net,
		HasOpenPosition: true, OpenSymbol: "SOLUSDT", LeftoverKnown: false,
	})
	if unverified.Verified {
		t.Fatal("reconciliation was marked verified without leftover-fill evidence")
	}
}

//go:build integration

package binanceex

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"encore.app/ledger"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestSignedTestnetAccountAndIsolatedLeverage(t *testing.T) {
	c := testnetClient(t, true)
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://aegis:aegis@127.0.0.1:5432/aegis?sslmode=disable"
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	lockCtx, lockCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer lockCancel()
	if err := db.PingContext(lockCtx); err != nil {
		t.Fatalf("postgres: %v", err)
	}
	demoConn, err := ledger.HoldAdvisoryLock(lockCtx, db, ledger.DemoAccountLockKey)
	if err != nil {
		t.Fatalf("demo account lock: %v", err)
	}
	t.Cleanup(func() { ledger.ReleaseAdvisoryLock(demoConn, ledger.DemoAccountLockKey) })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	acct, err := c.Account(ctx)
	if err != nil {
		t.Fatalf("signed account (HMAC): %v", err)
	}
	if ParseFloat(acct.TotalWalletBalance) < 0 {
		t.Fatalf("unexpected wallet %s", acct.TotalWalletBalance)
	}
	if acct.AvailableBalance == "" || acct.TotalUnrealizedProfit == "" {
		t.Fatalf("account buckets missing available/unrealized: %+v", acct)
	}

	cr, err := c.CommissionRate(ctx, "BTCUSDT")
	if err != nil {
		t.Fatalf("commissionRate: %v", err)
	}
	if ParseFloat(cr.TakerCommissionRate) <= 0 || ParseFloat(cr.MakerCommissionRate) < 0 {
		t.Fatalf("live commission rates maker=%s taker=%s", cr.MakerCommissionRate, cr.TakerCommissionRate)
	}

	buckets, err := c.LoadAccountBuckets(ctx, time.Now().Add(-30*24*time.Hour).UnixMilli())
	if err != nil {
		t.Fatalf("account buckets: %v", err)
	}
	if buckets.WalletBalance != ParseFloat(acct.TotalWalletBalance) {
		t.Fatalf("wallet bucket %v != account wallet %s", buckets.WalletBalance, acct.TotalWalletBalance)
	}
	if buckets.AvailableMargin != ParseFloat(acct.AvailableBalance) {
		t.Fatalf("available margin bucket %v != account available %s", buckets.AvailableMargin, acct.AvailableBalance)
	}

	if err := c.LoadExchangeFilters(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.SetMarginType(ctx, "BTCUSDT", "ISOLATED"); err != nil {
		t.Fatalf("SetMarginType(ISOLATED): %v", err)
	}
	if err := c.SetLeverage(ctx, "BTCUSDT", 5); err != nil {
		t.Fatalf("SetLeverage(5): %v", err)
	}
	if err := c.EnsureIsolatedAndLeverage(ctx, "BTCUSDT", 5); err != nil {
		t.Fatalf("ensure isolated 5x: %v", err)
	}
	if err := c.EnsureIsolatedAndLeverage(ctx, "BTCUSDT", 6); err == nil {
		t.Fatal("expected refusal for leverage > 5")
	}
	risks, err := c.PositionRisk(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if len(risks) == 0 {
		t.Fatal("empty positionRisk")
	}
	found := false
	for _, r := range risks {
		if r.Symbol != "BTCUSDT" {
			continue
		}
		found = true
		if r.MarginType != "" && r.MarginType != "isolated" && r.MarginType != "ISOLATED" {
			t.Fatalf("marginType=%s", r.MarginType)
		}
		if ParseFloat(r.Leverage) != 5 {
			t.Fatalf("leverage=%s want 5", r.Leverage)
		}
	}
	if !found {
		t.Fatal("BTCUSDT missing from positionRisk")
	}
}

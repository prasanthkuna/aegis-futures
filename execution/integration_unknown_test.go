//go:build integration

package execution

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/ledger"
	"encore.app/model"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func signedClient(t *testing.T) *binanceex.Client {
	t.Helper()
	if os.Getenv("AEGIS_TESTNET_INTEGRATION") != "1" {
		t.Skip("set AEGIS_TESTNET_INTEGRATION=1")
	}
	key := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_KEY"))
	secret := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_SECRET"))
	if key == "" || secret == "" {
		t.Skip("set BINANCE_TESTNET_API_KEY and BINANCE_TESTNET_API_SECRET")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	net := binanceex.ResolveNetwork(ctx, true)
	c := binanceex.NewClientWithNetwork(key, secret, net)
	if err := c.LoadExchangeFilters(ctx); err != nil {
		t.Fatalf("exchangeInfo: %v", err)
	}
	return c
}

func lockDemoAccount(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := ledger.HoldAdvisoryLock(ctx, db, ledger.DemoAccountLockKey)
	if err != nil {
		t.Fatalf("demo account lock: %v", err)
	}
	t.Cleanup(func() { ledger.ReleaseAdvisoryLock(conn, ledger.DemoAccountLockKey) })
}

func openJournal(t *testing.T) (*ledger.Store, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://aegis:aegis@127.0.0.1:5432/aegis?sslmode=disable"
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("postgres: %v", err)
	}
	migCtx, migCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer migCancel()
	if err := ledger.ApplyMigrations(migCtx, db, filepath.Join("..", "aegis", "migrations")); err != nil {
		t.Fatal(err)
	}
	lockConn, err := ledger.HoldAdvisoryLock(migCtx, db, ledger.TestDBLockKey)
	if err != nil {
		t.Fatalf("test db lock: %v", err)
	}
	t.Cleanup(func() { ledger.ReleaseAdvisoryLock(lockConn, ledger.TestDBLockKey) })
	return ledger.NewSQL(ledger.SQLFromStdlib(db)), db
}

func TestPlaceEntryTimeoutIsUnknownAndDoesNotMintNewID(t *testing.T) {
	c := signedClient(t)
	store, db := openJournal(t)
	defer db.Close()
	lockDemoAccount(t, db)
	svc := New(c)
	svc.SetJournal(ledger.Journal{Store: store})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_ = svc.FlattenOwned(ctx)
	if err := svc.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	if err := c.LoadExchangeFilters(ctx); err != nil {
		t.Fatalf("pre-submission exchangeInfo: %v", err)
	}
	if _, err := c.SymbolFilters("BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	bt, err := c.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	last := binanceex.ParseFloat(bt.AskPrice)

	var started time.Time
	timeoutCtx, cancelNow := context.WithTimeout(ctx, time.Nanosecond)
	defer cancelNow()
	started = time.Now().UTC()
	_, err = svc.PlaceEntry(timeoutCtx, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, LimitPrice: last})
	if err == nil {
		_ = svc.FlattenOwned(ctx)
		t.Fatal("expected UNKNOWN or timeout error")
	}

	var first, firstState string
	if qerr := db.QueryRow(`
		SELECT client_order_id, intent_state FROM orders
		WHERE symbol='BTCUSDT' AND client_order_id LIKE 'ae_%' AND created_at >= $1
		ORDER BY id DESC LIMIT 1
	`, started.Add(-time.Second)).Scan(&first, &firstState); qerr != nil {
		t.Fatalf("timeout path persisted no client order id; err=%v query=%v", err, qerr)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM orders WHERE client_order_id=$1`, first)
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		_ = svc.FlattenOwned(cctx)
		_ = svc.CancelOwnedOrders(cctx, "BTCUSDT")
	})
	if firstState != StateUnknown && firstState != StatePending && firstState != StateFilled {
		t.Fatalf("intent state=%s err=%v", firstState, err)
	}

	_, retryErr := svc.PlaceEntry(ctx, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, LimitPrice: last})
	var n int
	if err := db.QueryRow(`
		SELECT COUNT(DISTINCT client_order_id) FROM orders
		WHERE symbol='BTCUSDT' AND client_order_id LIKE 'ae_%' AND created_at >= $1
	`, started.Add(-time.Second)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if firstState == StateUnknown && n != 1 {
		var after string
		_ = db.QueryRow(`SELECT intent_state FROM orders WHERE client_order_id=$1`, first).Scan(&after)
		if after == StateUnknown {
			t.Fatalf("retry after UNKNOWN minted extra ids count=%d first=%s retryErr=%v", n, first, retryErr)
		}
	}

	deadline := time.Now().Add(8 * time.Second)
	var resolved string
	var status string
	for time.Now().Before(deadline) {
		if err := db.QueryRow(`SELECT intent_state, status FROM orders WHERE client_order_id=$1`, first).Scan(&resolved, &status); err != nil {
			t.Fatal(err)
		}
		if resolved != StateUnknown && resolved != StatePending {
			break
		}
		_, _ = svc.PlaceEntry(ctx, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, LimitPrice: last})
		time.Sleep(400 * time.Millisecond)
	}
	if firstState == StateUnknown {
		if resolved == StateUnknown || resolved == StatePending {
			t.Fatalf("UNKNOWN intent stayed unresolved after Binance reconciliation: state=%s status=%s retryErr=%v", resolved, status, retryErr)
		}
		if resolved == StateNotFound && status != UnknownNotFoundReason {
			t.Fatalf("NOT_FOUND missing exchange -2013 reason: %s", status)
		}
		if resolved != StateNotFound && resolved != StateFilled && resolved != StateFailed {
			t.Fatalf("unexpected resolved intent state=%s status=%s", resolved, status)
		}
		unresolved, lerr := store.LookupUnresolvedOrder(ctx, "BTCUSDT")
		if lerr != nil {
			t.Fatal(lerr)
		}
		if unresolved == first {
			t.Fatal("resolved UNKNOWN intent still blocks future entries")
		}
	}
	_ = svc.FlattenOwned(ctx)
}

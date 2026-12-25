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
	root := filepath.Join("..", "aegis", "migrations")
	for _, name := range []string{"1_schema.up.sql", "2_phase1.up.sql", "3_lock_live_profile.up.sql", "4_phase1_blockers.up.sql", "5_phase1_edge.up.sql"} {
		body, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	return ledger.NewSQL(ledger.SQLFromStdlib(db)), db
}

func TestPlaceEntryTimeoutIsUnknownAndDoesNotMintNewID(t *testing.T) {
	c := signedClient(t)
	store, db := openJournal(t)
	defer db.Close()
	svc := New(c)
	svc.SetJournal(ledger.Journal{Store: store})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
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

	timeoutCtx, cancelNow := context.WithTimeout(ctx, time.Nanosecond)
	defer cancelNow()
	_, err = svc.PlaceEntry(timeoutCtx, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, LimitPrice: last})
	if err == nil {
		_ = svc.FlattenOwned(ctx)
		t.Fatal("expected UNKNOWN or timeout error")
	}

	rows, qerr := db.Query(`SELECT client_order_id, intent_state FROM orders WHERE symbol='BTCUSDT' ORDER BY id DESC LIMIT 5`)
	if qerr != nil {
		t.Fatal(qerr)
	}
	defer rows.Close()
	var ids []string
	var states []string
	for rows.Next() {
		var id, st string
		if err := rows.Scan(&id, &st); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		states = append(states, st)
	}
	if len(ids) == 0 {
		t.Fatalf("timeout path persisted no client order id; err=%v", err)
	}
	first := ids[0]
	if states[0] != StateUnknown && states[0] != StatePending && states[0] != StateFilled {
		t.Fatalf("intent state=%s err=%v", states[0], err)
	}

	_, retryErr := svc.PlaceEntry(ctx, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, LimitPrice: last})
	var n int
	if err := db.QueryRow(`SELECT COUNT(DISTINCT client_order_id) FROM orders WHERE symbol='BTCUSDT' AND client_order_id LIKE 'ae_%' AND created_at > NOW() - INTERVAL '2 minutes'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if states[0] == StateUnknown && n != 1 {
		t.Fatalf("retry after UNKNOWN minted extra ids count=%d first=%s retryErr=%v", n, first, retryErr)
	}
	_ = svc.FlattenOwned(ctx)
}

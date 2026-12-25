//go:build integration

package engine

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"encore.app/alerts"
	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/execution"
	"encore.app/guardian"
	"encore.app/ledger"
	"encore.app/market"
	"encore.app/risk"
	"encore.app/universe"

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

func publicTestnet(t *testing.T) *binanceex.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	net := binanceex.ResolveNetwork(ctx, true)
	c := binanceex.NewClientWithNetwork("", "", net)
	if err := c.LoadExchangeFilters(ctx); err != nil {
		t.Fatalf("exchangeInfo: %v", err)
	}
	return c
}

func seedBTC(t *testing.T, hub *market.Hub, c *binanceex.Client) float64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	bt, err := c.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatalf("bookTicker: %v", err)
	}
	px := (binanceex.ParseFloat(bt.BidPrice) + binanceex.ParseFloat(bt.AskPrice)) / 2
	if px <= 0 {
		t.Fatal("no BTCUSDT mark")
	}
	hub.SetMarketSnapshot("BTCUSDT", px, 1)
	hub.OnBookTicker(binanceex.BookTicker{Symbol: "BTCUSDT", BidPrice: binanceex.ParseFloat(bt.BidPrice), AskPrice: binanceex.ParseFloat(bt.AskPrice)})
	return px
}

func newPaperRuntime(t *testing.T, db *sql.DB, marketClient *binanceex.Client) *Runtime {
	t.Helper()
	config.SetPaperMode(true)
	hub := market.NewHub()
	uni := universe.NewManager(hub, marketClient)
	r := risk.NewEngine()
	r.SetTradingEnabled(true)
	r.SetMarketHealthy(true)
	ex := execution.New(nil)
	g := guardian.New(nil, ex)
	store := ledger.NewSQL(ledger.SQLFromStdlib(db))
	rt := NewRuntime(hub, uni, r, ex, g, store, alerts.NewTelegram("", ""), nil, marketClient)
	return rt
}

func newLiveRuntime(t *testing.T, db *sql.DB, execClient, marketClient *binanceex.Client) *Runtime {
	t.Helper()
	config.SetPaperMode(false)
	hub := market.NewHub()
	uni := universe.NewManager(hub, marketClient)
	r := risk.NewEngine()
	r.SetTradingEnabled(true)
	r.SetMarketHealthy(true)
	ex := execution.New(execClient)
	store := ledger.NewSQL(ledger.SQLFromStdlib(db))
	ex.SetJournal(ledger.Journal{Store: store})
	g := guardian.New(execClient, ex)
	return NewRuntime(hub, uni, r, ex, g, store, alerts.NewTelegram("", ""), nil, marketClient)
}

//go:build integration

package engine

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := ledger.ApplyMigrations(ctx, db, filepath.Join("..", "aegis", "migrations")); err != nil {
		t.Fatal(err)
	}
	conn, err := ledger.HoldAdvisoryLock(ctx, db, ledger.TestDBLockKey)
	if err != nil {
		t.Fatalf("test db lock: %v", err)
	}
	t.Cleanup(func() { ledger.ReleaseAdvisoryLock(conn, ledger.TestDBLockKey) })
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
	feeClient := marketClient
	if key, secret := signedTestnetKeys(); key != "" && secret != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		feeClient = binanceex.NewClientWithNetwork(key, secret, binanceex.ResolveNetwork(ctx, true))
		if err := feeClient.LoadExchangeFilters(ctx); err != nil {
			t.Fatalf("exchangeInfo: %v", err)
		}
	}
	rt := NewRuntime(hub, uni, r, ex, g, store, alerts.NewTelegram("", ""), nil, feeClient)
	return rt
}

func signedTestnetKeys() (string, string) {
	return strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_KEY")), strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_SECRET"))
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

func flattenLeftoverDemoPosition(t *testing.T, c *binanceex.Client, symbol string) {
	t.Helper()
	if c == nil || !c.HasCredentials() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = c.LoadExchangeFilters(ctx)
	risks, err := c.PositionRisk(ctx, symbol)
	if err != nil {
		t.Logf("flatten leftover positionRisk: %v", err)
		return
	}
	f, ferr := c.SymbolFilters(symbol)
	for _, r := range risks {
		if r.Symbol != symbol {
			continue
		}
		amt := binanceex.ParseFloat(r.PositionAmt)
		if math.Abs(amt) < 1e-12 {
			continue
		}
		side := "SELL"
		if amt < 0 {
			side = "BUY"
		}
		qtyStr := binanceex.FormatQty(math.Abs(amt), 8)
		if ferr == nil {
			if q, _, _, _, nerr := binanceex.NormalizeOrderQtyPrice(f, math.Abs(amt), 0, true); nerr == nil {
				qtyStr = q
			}
		}
		p := url.Values{}
		p.Set("symbol", symbol)
		p.Set("side", side)
		p.Set("type", "MARKET")
		p.Set("reduceOnly", "true")
		p.Set("quantity", qtyStr)
		p.Set("newClientOrderId", fmt.Sprintf("manualx_%d", time.Now().UnixMilli()))
		if _, err := c.PlaceOrder(ctx, p); err != nil {
			t.Logf("flatten leftover %s qty=%s: %v", symbol, qtyStr, err)
		}
	}
}

const (
	demoEntrySlippageBps = 50.0
	demoEntryAttempts    = 6
)

func placeDemoEntry(t *testing.T, ctx context.Context, svc *execution.Service, c *binanceex.Client, req execution.EntryRequest) *execution.EntryResult {
	t.Helper()
	if req.SlippageBps <= 0 {
		req.SlippageBps = demoEntrySlippageBps
	}
	var lastErr error
	for attempt := 0; attempt < demoEntryAttempts; attempt++ {
		if bt, err := c.BookTicker(ctx, req.Symbol); err == nil {
			req.LimitPrice = (binanceex.ParseFloat(bt.BidPrice) + binanceex.ParseFloat(bt.AskPrice)) / 2
		}
		res, err := svc.PlaceEntry(ctx, req)
		if err == nil && res != nil && res.FilledQty > 0 {
			return res
		}
		lastErr = err
		if err != nil && execution.IsUnknown(err) {
			t.Fatalf("demo entry UNKNOWN: %v", err)
		}
		if err != nil && !strings.Contains(strings.ToUpper(err.Error()), "EXPIRED") && !strings.Contains(err.Error(), "entry not filled") {
			t.Fatalf("demo entry: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("entry did not fill")
	}
	t.Fatalf("demo entry: %v", lastErr)
	return nil
}

func prepareSignedDemoSymbol(t *testing.T, c *binanceex.Client, svc *execution.Service, db *sql.DB, symbol string) {
	t.Helper()
	flattenLeftoverDemoPosition(t, c, symbol)
	if db != nil {
		_, _ = db.Exec(`DELETE FROM orders WHERE symbol=$1 AND intent_state IN ('PENDING','UNKNOWN')`, symbol)
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		if svc != nil {
			_ = svc.FlattenOwned(cctx)
			_ = svc.CancelOwnedOrders(cctx, symbol)
		}
		flattenLeftoverDemoPosition(t, c, symbol)
		if db != nil {
			_, _ = db.Exec(`DELETE FROM orders WHERE symbol=$1 AND created_at > NOW() - INTERVAL '15 minutes' AND (client_order_id LIKE 'ae_%' OR client_order_id LIKE 'fl_%' OR client_order_id LIKE 'sl_%' OR client_order_id LIKE 'tp_%')`, symbol)
		}
	})
}

//go:build integration

package execution

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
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

func flattenLeftoverDemoPosition(t *testing.T, c *binanceex.Client, symbol string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.LoadExchangeFilters(ctx); err != nil {
		t.Logf("flatten leftover exchangeInfo: %v", err)
	}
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

func cancelDemoOpenOrders(t *testing.T, c *binanceex.Client, symbol string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	orders, err := c.OpenOrders(ctx, symbol)
	if err == nil {
		for _, o := range orders {
			_ = c.CancelOrder(ctx, o.Symbol, o.OrderID)
		}
	}
	algos, err := c.OpenAlgoOrders(ctx, symbol)
	if err == nil {
		for _, o := range algos {
			_ = c.CancelAlgoOrder(ctx, o.AlgoID)
		}
	}
}

func prepareSignedDemoSymbol(t *testing.T, c *binanceex.Client, svc *Service, db *sql.DB, symbol string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	flattenLeftoverDemoPosition(t, c, symbol)
	cancelDemoOpenOrders(t, c, symbol)
	if svc != nil {
		_ = svc.CancelOwnedOrders(ctx, symbol)
	}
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
		cancelDemoOpenOrders(t, c, symbol)
		if db != nil {
			_, _ = db.Exec(`DELETE FROM orders WHERE symbol=$1 AND created_at > NOW() - INTERVAL '15 minutes' AND (client_order_id LIKE 'ae_%' OR client_order_id LIKE 'fl_%' OR client_order_id LIKE 'sl_%' OR client_order_id LIKE 'tp_%')`, symbol)
		}
	})
}

type timeoutPOSTOrderTransport struct {
	base http.RoundTripper
}

func (t timeoutPOSTOrderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPost && req.URL.Path == "/fapi/v1/order" {
		ctx, cancel := context.WithTimeout(req.Context(), time.Nanosecond)
		defer cancel()
		clone := req.Clone(ctx)
		base := t.base
		if base == nil {
			base = http.DefaultTransport
		}
		return base.RoundTrip(clone)
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(req)
}

const (
	demoEntrySlippageBps = 50.0
	demoEntryAttempts    = 6
)

func placeDemoEntry(t *testing.T, ctx context.Context, svc *Service, c *binanceex.Client, req EntryRequest) *EntryResult {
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
		if err != nil && IsUnknown(err) {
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

func wrapTimeoutPOSTOrder(c *binanceex.Client) func() {
	orig := c.HTTPClient()
	var base http.RoundTripper
	timeout := 15 * time.Second
	if orig != nil {
		base = orig.Transport
		if orig.Timeout > 0 {
			timeout = orig.Timeout
		}
	}
	c.SetHTTPClient(&http.Client{Timeout: timeout, Transport: timeoutPOSTOrderTransport{base: base}})
	return func() {
		if orig != nil {
			c.SetHTTPClient(orig)
		}
	}
}

func TestPlaceEntryTimeoutIsUnknownAndDoesNotMintNewID(t *testing.T) {
	c := signedClient(t)
	store, db := openJournal(t)
	defer db.Close()
	lockDemoAccount(t, db)
	svc := New(c)
	svc.SetJournal(ledger.Journal{Store: store})
	prepareSignedDemoSymbol(t, c, svc, db, "BTCUSDT")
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

	started := time.Now().UTC()
	t.Cleanup(func() {
		_, _ = db.Exec(`
			DELETE FROM orders
			WHERE symbol='BTCUSDT' AND created_at >= $1
			  AND (client_order_id LIKE 'ae_%' OR client_order_id LIKE 'fl_%' OR client_order_id LIKE 'sl_%' OR client_order_id LIKE 'tp_%')
		`, started.Add(-time.Second))
	})
	timeoutCtx, cancelNow := context.WithTimeout(ctx, time.Nanosecond)
	defer cancelNow()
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

	deadline := time.Now().Add(config.UnknownNotFoundGrace + 12*time.Second)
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

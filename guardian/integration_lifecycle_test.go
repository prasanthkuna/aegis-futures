//go:build integration

package guardian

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

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/execution"
	"encore.app/ledger"
	"encore.app/model"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func requireSignedTestnet(t *testing.T) *binanceex.Client {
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

func attachJournal(t *testing.T, svc *execution.Service) *sql.DB {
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
	demoConn, err := ledger.HoldAdvisoryLock(migCtx, db, ledger.DemoAccountLockKey)
	if err != nil {
		ledger.ReleaseAdvisoryLock(lockConn, ledger.TestDBLockKey)
		t.Fatalf("demo account lock: %v", err)
	}
	svc.SetJournal(ledger.Journal{Store: ledger.NewSQL(ledger.SQLFromStdlib(db))})
	flattenLeftoverDemoPosition(t, svc.Client, "BTCUSDT")
	_, _ = db.Exec(`DELETE FROM orders WHERE symbol='BTCUSDT' AND intent_state IN ('PENDING','UNKNOWN')`)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = svc.FlattenOwned(ctx)
		_ = svc.CancelOwnedOrders(ctx, "")
		flattenLeftoverDemoPosition(t, svc.Client, "BTCUSDT")
		_, _ = db.Exec(`DELETE FROM orders WHERE symbol='BTCUSDT' AND created_at > NOW() - INTERVAL '15 minutes' AND (client_order_id LIKE 'ae_%' OR client_order_id LIKE 'fl_%' OR client_order_id LIKE 'sl_%' OR client_order_id LIKE 'tp_%')`)
		ledger.ReleaseAdvisoryLock(demoConn, ledger.DemoAccountLockKey)
		ledger.ReleaseAdvisoryLock(lockConn, ledger.TestDBLockKey)
		_ = db.Close()
	})
	return db
}

func flattenLeftoverDemoPosition(t *testing.T, c *binanceex.Client, symbol string) {
	t.Helper()
	if c == nil {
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

func microQty(t *testing.T, c *binanceex.Client, price float64) float64 {
	t.Helper()
	f, err := c.SymbolFilters("BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	minN := binanceex.ParseFloat(f.MinNotional)
	step := binanceex.ParseFloat(f.StepSize)
	if step <= 0 {
		step = 0.0001
	}
	qty := math.Ceil((minN*1.05)/price/step) * step
	if qty < binanceex.ParseFloat(f.MinQty) {
		qty = binanceex.ParseFloat(f.MinQty)
	}
	return qty
}

func TestTestnetMicroLifecycleFillStopsGuardianKill(t *testing.T) {
	c := requireSignedTestnet(t)
	svc := execution.New(c)
	attachJournal(t, svc)
	g := New(c, svc)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	_ = svc.FlattenOwned(ctx)
	if err := svc.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatalf("isolated 5x ready: %v", err)
	}

	bt, err := c.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	last := (binanceex.ParseFloat(bt.BidPrice) + binanceex.ParseFloat(bt.AskPrice)) / 2
	qty := microQty(t, c, last)

	res := placeDemoEntry(t, ctx, svc, c, execution.EntryRequest{
		Symbol: "BTCUSDT", Side: model.SideLong, Quantity: qty, LimitPrice: last,
	})
	if res.FilledQty <= 0 || res.FilledPx <= 0 {
		t.Fatalf("no fill: %+v", res)
	}
	if res.ClientOrderID == "" {
		t.Fatal("missing client order id")
	}
	q, err := c.GetOrder(ctx, "BTCUSDT", res.ClientOrderID, res.OrderID)
	if err != nil {
		t.Fatalf("reconcile query: %v", err)
	}
	if binanceex.ParseFloat(q.ExecutedQty) <= 0 {
		t.Fatalf("query executedQty=%s", q.ExecutedQty)
	}

	stop := res.FilledPx * 0.985
	tp := res.FilledPx * 1.02
	slID, err := svc.PlaceStopMarket(ctx, "BTCUSDT", model.SideLong, res.FilledQty, stop)
	if err != nil {
		_ = svc.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty)
		t.Fatalf("stop: %v", err)
	}
	tpID, err := svc.PlaceTakeProfit(ctx, "BTCUSDT", model.SideLong, res.FilledQty, tp)
	if err != nil {
		_ = svc.EmergencyFlatten(ctx, "BTCUSDT", model.SideLong, res.FilledQty)
		t.Fatalf("tp: %v", err)
	}
	if slID == 0 || tpID == 0 {
		t.Fatal("missing protective order ids")
	}

	orders, err := c.OpenAlgoOrders(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	var sawSL, sawTP bool
	for _, o := range orders {
		if o.AlgoID == slID && strings.EqualFold(o.EffectiveType(), "STOP_MARKET") && o.ReduceOnly {
			sawSL = true
		}
		if o.AlgoID == tpID && strings.EqualFold(o.EffectiveType(), "TAKE_PROFIT_MARKET") && o.ReduceOnly {
			sawTP = true
		}
	}
	if !sawSL || !sawTP {
		t.Fatalf("openAlgoOrders missing SL/TP sl=%v tp=%v orders=%+v", sawSL, sawTP, orders)
	}

	pos := &InternalPosition{
		Symbol: "BTCUSDT", Side: model.SideLong, Quantity: res.FilledQty, RemainingQty: res.FilledQty,
		EntryPrice: res.FilledPx, StopPrice: stop, HasStop: true, StopOrderID: slID,
	}
	chk := g.Verify(ctx, pos)
	if !chk.OK {
		_ = svc.FlattenOwned(ctx)
		t.Fatalf("guardian: %s", chk.Details)
	}

	if err := svc.FlattenOwned(ctx); err != nil {
		t.Fatalf("kill flatten: %v", err)
	}
	risks, err := c.PositionRisk(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range risks {
		if math.Abs(binanceex.ParseFloat(r.PositionAmt)) > 1e-8 {
			t.Fatalf("not flat: %s", r.PositionAmt)
		}
	}
	left, err := c.OpenOrders(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("leftover orders: %+v", left)
	}
	leftAlgo, err := c.OpenAlgoOrders(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if len(leftAlgo) != 0 {
		t.Fatalf("leftover algo orders: %+v", leftAlgo)
	}
	_ = config.HardMaxLeverage
}

func TestTestnetGuardianNakedPositionWhenInternalNil(t *testing.T) {
	c := requireSignedTestnet(t)
	svc := execution.New(c)
	attachJournal(t, svc)
	g := New(c, svc)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_ = svc.FlattenOwned(ctx)

	bt, err := c.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	last := binanceex.ParseFloat(bt.AskPrice)
	qty := microQty(t, c, last)
	res := placeDemoEntry(t, ctx, svc, c, execution.EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: qty, LimitPrice: last})
	chk := g.Verify(ctx, nil)
	if chk.OK {
		_ = svc.FlattenOwned(ctx)
		t.Fatal("guardian should detect naked Aegis-owned exchange position when internal openPos is nil")
	}
	if err := g.HandleFailure(ctx, nil, chk); err != nil {
		t.Fatalf("auto flatten: %v", err)
	}
	_ = res
	if err := svc.FlattenOwned(ctx); err != nil {
		t.Fatal(err)
	}
}

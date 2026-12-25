//go:build integration

package binanceex

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func testnetClient(t *testing.T, signed bool) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	net := ResolveNetwork(ctx, true)
	key := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_KEY"))
	secret := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_SECRET"))
	if signed && (key == "" || secret == "") {
		t.Skip("set BINANCE_TESTNET_API_KEY and BINANCE_TESTNET_API_SECRET for signed Testnet integration tests")
	}
	if signed && os.Getenv("AEGIS_TESTNET_INTEGRATION") != "1" {
		t.Skip("set AEGIS_TESTNET_INTEGRATION=1 to run signed Testnet integration tests")
	}
	c := NewClientWithNetwork(key, secret, net)
	if signed {
		flattenLeftoverDemoPosition(t, c, "BTCUSDT")
		t.Cleanup(func() { flattenLeftoverDemoPosition(t, c, "BTCUSDT") })
	}
	return c
}

func flattenLeftoverDemoPosition(t *testing.T, c *Client, symbol string) {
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
		amt := ParseFloat(r.PositionAmt)
		if math.Abs(amt) < 1e-12 {
			continue
		}
		side := "SELL"
		if amt < 0 {
			side = "BUY"
		}
		qtyStr := FormatQty(math.Abs(amt), 8)
		if ferr == nil {
			if q, _, _, _, nerr := NormalizeOrderQtyPrice(f, math.Abs(amt), 0, true); nerr == nil {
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

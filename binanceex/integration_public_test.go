//go:build integration

package binanceex

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestPublicTestnetExchangeInfoBTCUSDT(t *testing.T) {
	c := testnetClient(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	info, err := c.ExchangeInfo(ctx)
	if err != nil {
		t.Fatalf("exchangeInfo: %v", err)
	}
	if err := c.LoadExchangeFilters(ctx); err != nil {
		t.Fatalf("load filters: %v", err)
	}
	f, err := c.SymbolFilters("BTCUSDT")
	if err != nil {
		t.Fatalf("BTCUSDT filters: %v", err)
	}
	if f.Status != "TRADING" || f.ContractType != "PERPETUAL" {
		t.Fatalf("BTCUSDT status=%s contract=%s", f.Status, f.ContractType)
	}
	if f.StepSize == "" || f.TickSize == "" || f.MinNotional == "" || f.MinQty == "" {
		t.Fatalf("incomplete filters: %+v", f)
	}

	qtyStr, pxStr, qty, px, err := NormalizeOrderQtyPrice(f, 0.00234, 90123.456, false)
	if err != nil {
		t.Fatalf("normalize valid order: %v", err)
	}
	if qty <= 0 || px <= 0 || qtyStr == "" || pxStr == "" {
		t.Fatalf("normalize produced empty values qty=%s px=%s", qtyStr, pxStr)
	}

	if _, _, _, _, err := NormalizeOrderQtyPrice(f, ParseFloat(f.MinQty)/10, px, false); err == nil {
		t.Fatal("expected minQty rejection")
	}
	if _, _, _, _, err := NormalizeOrderQtyPrice(f, ParseFloat(f.MinQty), 1, false); err == nil {
		t.Fatal("expected minNotional rejection")
	}

	tradable := 0
	for _, s := range ParseSymbolFilters(info) {
		if TradablePerpetual(s) {
			tradable++
		}
	}
	if tradable < 3 {
		t.Fatalf("expected tradable perpetuals, got %d", tradable)
	}
	t.Logf("testnet REST %s BTCUSDT step=%s tick=%s minNotional=%s minQty=%s",
		c.Network().RESTBase, f.StepSize, f.TickSize, f.MinNotional, f.MinQty)
}

func TestPublicTestnetWebSocketConnectivity(t *testing.T) {
	c := testnetClient(t, false)
	net := c.Network()
	urls := []string{
		net.MarketStreamURL([]string{"btcusdt@aggTrade"}),
		net.PublicStreamURL([]string{"btcusdt@bookTicker"}),
	}
	for _, u := range urls {
		conn, _, err := websocket.DefaultDialer.Dial(u, nil)
		if err != nil {
			t.Fatalf("dial %s: %v", u, err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(12 * time.Second))
		_, msg, err := conn.ReadMessage()
		_ = conn.Close()
		if err != nil {
			t.Fatalf("read %s: %v", u, err)
		}
		var envelope map[string]any
		if err := json.Unmarshal(msg, &envelope); err != nil {
			t.Fatalf("decode %s: %v body=%s", u, err, string(msg))
		}
		t.Logf("ws ok %s bytes=%d", u, len(msg))
	}
}

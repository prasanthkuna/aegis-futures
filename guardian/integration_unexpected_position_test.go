//go:build integration

package guardian

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/execution"
	"encore.app/model"
)

func TestGuardianDetectsUnexpectedDemoPositionWhileSOLIsOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	live := binanceex.ResolveNetwork(ctx, true)
	pub := binanceex.NewClientWithNetwork("", "", live)
	if _, err := pub.BookTicker(ctx, "SOLUSDT"); err != nil {
		t.Fatalf("demo bookTicker: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/fapi/v2/positionRisk"):
			_ = json.NewEncoder(w).Encode([]map[string]string{
				{"symbol": "SOLUSDT", "positionAmt": "-5.87", "entryPrice": "59.78", "markPrice": "59.80", "unRealizedProfit": "0.1", "leverage": "5", "marginType": "isolated"},
				{"symbol": "BTCUSDT", "positionAmt": "-0.010", "entryPrice": "49000", "markPrice": "49010", "unRealizedProfit": "0.1", "leverage": "5", "marginType": "isolated"},
			})
		case strings.Contains(r.URL.Path, "/fapi/v1/openOrders"):
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case strings.Contains(r.URL.Path, "/fapi/v1/openAlgoOrders"):
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"algoId": 11, "symbol": "SOLUSDT", "side": "BUY", "orderType": "STOP_MARKET", "algoStatus": "NEW", "quantity": "5.87", "triggerPrice": "60.63", "reduceOnly": true},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := binanceex.NewClientWithNetwork("integration-dummy-key", "integration-dummy-secret", binanceex.Network{RESTBase: srv.URL, Testnet: true})
	g := New(c, execution.New(c))
	pos := &InternalPosition{
		Symbol: "SOLUSDT", Side: model.SideShort, Quantity: 5.87, RemainingQty: 5.87,
		EntryPrice: 59.78, StopPrice: 60.63, HasStop: true, StopOrderID: 11,
	}
	res := g.Verify(ctx, pos)
	if res.OK {
		t.Fatal("guardian missed an unexpected BTCUSDT position while SOLUSDT was open")
	}
	if !strings.Contains(res.Details, "unexpected_exchange_position") || !strings.Contains(res.Details, "BTCUSDT") {
		t.Fatalf("unexpected details=%s", res.Details)
	}
	if res.Action == "emergency_close" {
		t.Fatal("unexpected-position detection must not flatten the protected SOLUSDT position")
	}
}

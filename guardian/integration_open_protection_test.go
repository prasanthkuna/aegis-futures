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

func TestGuardianVerifiesProtectedDemoSOLShort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/fapi/v2/positionRisk"):
			_ = json.NewEncoder(w).Encode([]map[string]string{
				{"symbol": "SOLUSDT", "positionAmt": "-5.87", "entryPrice": "59.78", "markPrice": "60.46", "unRealizedProfit": "-4.02", "leverage": "5", "marginType": "isolated"},
			})
		case strings.Contains(r.URL.Path, "/fapi/v1/openOrders"):
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case strings.Contains(r.URL.Path, "/fapi/v1/openAlgoOrders"):
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"algoId": 11, "symbol": "SOLUSDT", "side": "BUY", "orderType": "STOP_MARKET", "algoStatus": "NEW", "quantity": "5.87", "triggerPrice": "60.63", "reduceOnly": true},
				{"algoId": 12, "symbol": "SOLUSDT", "side": "BUY", "orderType": "TAKE_PROFIT_MARKET", "algoStatus": "NEW", "quantity": "5.87", "triggerPrice": "56.37", "reduceOnly": true},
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
		EntryPrice: 59.78, StopPrice: 60.63, TakeProfitPrice: 56.37, HasStop: true, StopOrderID: 11, TPOrderID: 12,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res := g.Verify(ctx, pos)
	if !res.OK {
		t.Fatalf("protected SOL short was not verified: %s", res.Details)
	}
	orders, err := c.OpenOrdersAndAlgo(ctx, "SOLUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := matchingStop(orders, pos); !ok {
		t.Fatalf("reduce-only stop 60.63 was not found: %+v", orders)
	}
}

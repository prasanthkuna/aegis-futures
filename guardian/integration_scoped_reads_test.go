//go:build integration

package guardian

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/execution"
	"encore.app/model"
)

type captureTransport struct {
	mu   sync.Mutex
	urls []string
}

func (c *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.urls = append(c.urls, req.URL.String())
	c.mu.Unlock()
	return nil, http.ErrHandlerTimeout
}

func TestGuardianVerifyWithOpenPositionUsesSymbolScopedDemoReads(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	net := binanceex.ResolveNetwork(ctx, true)
	c := binanceex.NewClientWithNetwork("integration-dummy-key", "integration-dummy-secret", net)
	cap := &captureTransport{}
	c.SetHTTPClient(&http.Client{Timeout: 8 * time.Second, Transport: cap})
	g := New(c, execution.New(c))
	pos := &InternalPosition{
		Symbol: "SOLUSDT", Side: model.SideShort, Quantity: 5.87, RemainingQty: 5.87,
		EntryPrice: 59.7803, StopPrice: 60.63, HasStop: true,
	}
	_ = g.Verify(ctx, pos)

	cap.mu.Lock()
	urls := append([]string(nil), cap.urls...)
	cap.mu.Unlock()
	if len(urls) == 0 {
		t.Fatal("guardian verify issued no Demo reads")
	}
	for _, u := range urls {
		redacted := binanceex.RedactSecrets(u)
		if strings.Contains(u, "/fapi/v1/openOrders") || strings.Contains(u, "/fapi/v1/openAlgoOrders") {
			if !strings.Contains(u, "symbol=SOLUSDT") {
				t.Fatalf("open-position protective-order read was not symbol-scoped: %s", redacted)
			}
		}
		if strings.Contains(u, "/fapi/v2/positionRisk") && !strings.Contains(u, "symbol=SOLUSDT") && strings.Contains(u, "symbol=") {
			t.Fatalf("unexpected positionRisk symbol: %s", redacted)
		}
		if strings.Contains(strings.ToLower(u), "signature=") && strings.Contains(redacted, "signature=") && !strings.Contains(redacted, "signature=REDACTED") {
			t.Fatalf("captured guardian url was not redacted: %s", redacted)
		}
	}
}

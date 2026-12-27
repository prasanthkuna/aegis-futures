//go:build integration

package binanceex

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type captureTransport struct {
	mu   sync.Mutex
	urls []string
	base http.RoundTripper
}

func (c *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.urls = append(c.urls, req.URL.String())
	c.mu.Unlock()
	if c.base == nil {
		c.base = http.DefaultTransport
	}
	return nil, fmt.Errorf("forced demo transport failure")
}

func (c *captureTransport) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.urls))
	copy(out, c.urls)
	return out
}

func TestSignedDemoErrorsRedactSignaturesAndScopedReadsStayOffAccountWideBook(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	net := ResolveNetwork(ctx, true)
	c := NewClientWithNetwork("integration-dummy-key", "integration-dummy-secret", net)
	cap := &captureTransport{base: http.DefaultTransport}
	c.SetHTTPClient(&http.Client{Timeout: 8 * time.Second, Transport: cap})

	_, err := c.OpenOrders(ctx, "SOLUSDT")
	if err == nil {
		t.Fatal("dummy signed openOrders unexpectedly succeeded")
	}
	if strings.Contains(err.Error(), "integration-dummy-secret") {
		t.Fatalf("error leaked secret: %v", err)
	}
	if !strings.Contains(err.Error(), "signature=REDACTED") {
		t.Fatalf("signed error did not redact signature: %v", err)
	}

	_, err = c.PositionRisk(ctx, "SOLUSDT")
	if err == nil {
		t.Fatal("dummy signed positionRisk unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "signature=REDACTED") {
		t.Fatalf("positionRisk error did not redact signature: %v", err)
	}

	var scopedOrders, scopedRisk, accountWide int
	for _, u := range cap.snapshot() {
		low := strings.ToLower(u)
		if strings.Contains(low, "signature=") && !strings.Contains(u, "signature=") {
			t.Fatalf("captured url missing signature parameter: %s", RedactSecrets(u))
		}
		switch {
		case strings.Contains(u, "/fapi/v1/openOrders"):
			if strings.Contains(u, "symbol=SOLUSDT") {
				scopedOrders++
			} else {
				accountWide++
			}
		case strings.Contains(u, "/fapi/v2/positionRisk"):
			if strings.Contains(u, "symbol=SOLUSDT") {
				scopedRisk++
			} else {
				accountWide++
			}
		}
	}
	if scopedOrders == 0 || scopedRisk == 0 {
		t.Fatalf("symbol-scoped reads missing orders=%d risk=%d urls=%v", scopedOrders, scopedRisk, redactAll(cap.snapshot()))
	}
	if accountWide != 0 {
		t.Fatalf("symbol-scoped caller issued account-wide reads: %v", redactAll(cap.snapshot()))
	}
}

func TestPublicDemoReadsDoNotStarveUnderSharedLimiter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	net := ResolveNetwork(ctx, true)
	c := NewClientWithNetwork("", "", net)

	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			short, stop := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer stop()
			_, _ = c.BookTicker(short, "BTCUSDT")
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		long, stop := context.WithTimeout(context.Background(), 12*time.Second)
		defer stop()
		start := time.Now()
		if _, err := c.Ticker24hrAll(long); err != nil {
			errCh <- err
			return
		}
		if time.Since(start) > 12*time.Second {
			errCh <- fmt.Errorf("limiter starved public read for %s", time.Since(start))
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("shared limiter starved a public Demo read: %v", err)
		}
	}
}

func redactAll(urls []string) []string {
	out := make([]string, len(urls))
	for i, u := range urls {
		out[i] = RedactSecrets(u)
	}
	return out
}

//go:build integration

package binanceex

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestSignedDemoOpenOrdersAndAlgoCompleteUnderGuardianBudget(t *testing.T) {
	c := testnetClient(t, true)

	var wg sync.WaitGroup
	errCh := make(chan error, 24)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			short, stop := context.WithTimeout(context.Background(), 2*time.Second)
			defer stop()
			_, _ = c.PositionRisk(short, "")
			_, _ = c.OpenOrders(short, "BTCUSDT")
			_, _ = c.OpenAlgoOrders(short, "BTCUSDT")
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			vctx, stop := context.WithTimeout(context.Background(), 12*time.Second)
			defer stop()
			start := time.Now()
			if _, err := c.PositionRisk(vctx, ""); err != nil {
				errCh <- err
				return
			}
			if _, err := c.OpenOrdersAndAlgo(vctx, "BTCUSDT"); err != nil {
				errCh <- err
				return
			}
			if time.Since(start) > 12*time.Second {
				errCh <- context.DeadlineExceeded
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("signed demo open-order read failed under concurrent load: %v", err)
		}
	}

	allCtx, allCancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer allCancel()
	if _, err := c.OpenOrdersAndAlgo(allCtx, ""); err != nil {
		t.Fatalf("account-wide open orders: %v", err)
	}
}

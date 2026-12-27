//go:build integration

package guardian

import (
	"context"
	"sync"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/execution"
	"encore.app/model"
)

func TestSignedDemoGuardianOpenOrdersSurviveConcurrentShortDeadlines(t *testing.T) {
	c := requireSignedTestnet(t)
	svc := execution.New(c)
	attachJournal(t, svc)
	g := New(c, svc)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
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
	stop := res.FilledPx * 0.985
	tp := res.FilledPx * 1.02
	slID, err := svc.PlaceStopMarket(ctx, "BTCUSDT", model.SideLong, res.FilledQty, stop)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, err := svc.PlaceTakeProfit(ctx, "BTCUSDT", model.SideLong, res.FilledQty, tp); err != nil {
		t.Fatalf("tp: %v", err)
	}
	pos := &InternalPosition{
		Symbol: "BTCUSDT", Side: model.SideLong, Quantity: res.FilledQty, RemainingQty: res.FilledQty,
		EntryPrice: res.FilledPx, StopPrice: stop, HasStop: true, StopOrderID: slID,
	}

	deadline := time.Now().Add(8 * time.Second)
	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for time.Now().Before(deadline) {
		wg.Add(2)
		go func() {
			defer wg.Done()
			short, stopShort := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer stopShort()
			_, _ = c.OpenOrdersAndAlgo(short, "BTCUSDT")
			_, _ = c.PositionRisk(short, "")
		}()
		go func() {
			defer wg.Done()
			vctx, stopVerify := context.WithTimeout(context.Background(), 12*time.Second)
			defer stopVerify()
			chk := g.Verify(vctx, pos)
			if !chk.OK {
				errCh <- errString(chk.Details)
			}
		}()
		wg.Wait()
		time.Sleep(200 * time.Millisecond)
	}
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("guardian verify under concurrent short deadlines: %v", err)
		}
	}

	orders, err := c.OpenOrdersAndAlgo(ctx, "BTCUSDT")
	if err != nil {
		t.Fatalf("symbol open orders: %v", err)
	}
	found := false
	for _, o := range orders {
		if o.OrderID == slID {
			found = true
		}
	}
	if !found {
		t.Fatalf("protective stop %d missing after concurrent reads: %+v", slID, orders)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestPublicDemoClientReadsDoNotDeadlineUnderSharedLimiter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	net := binanceex.ResolveNetwork(ctx, true)
	c := binanceex.NewClientWithNetwork("", "", net)

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			short, stop := context.WithTimeout(context.Background(), 2*time.Second)
			defer stop()
			_, _ = c.BookTicker(short, "BTCUSDT")
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		long, stop := context.WithTimeout(context.Background(), 12*time.Second)
		defer stop()
		if _, err := c.Ticker24hrAll(long); err != nil {
			errCh <- err
		}
		if _, err := c.BookTicker(long, "SOLUSDT"); err != nil {
			errCh <- err
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("public demo read timed out under shared limiter: %v", err)
		}
	}
}

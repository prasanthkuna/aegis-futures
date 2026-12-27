//go:build integration

package market

import (
	"context"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
)

func TestHubSnapshotsStayLiveDuringDemoBookAndFlowReset(t *testing.T) {
	config.SetCoreSwingMode(true, false)
	config.SetDemoNetwork(true)
	t.Cleanup(func() {
		config.SetCoreSwingMode(false, false)
		config.SetDemoNetwork(false)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	net := binanceex.ResolveNetwork(ctx, true)
	c := binanceex.NewClientWithNetwork("", "", net)
	hub := NewHub()
	for _, sym := range []string{"BTCUSDT", "SOLUSDT"} {
		bt, err := c.BookTicker(ctx, sym)
		if err != nil {
			t.Fatalf("demo bookTicker %s: %v", sym, err)
		}
		hub.OnBookTicker(binanceex.BookTicker{
			Symbol: sym, BidPrice: binanceex.ParseFloat(bt.BidPrice), AskPrice: binanceex.ParseFloat(bt.AskPrice),
		})
	}

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				hub.OnAggTrade(binanceex.AggTrade{Symbol: "BTCUSDT", Price: 100, Quantity: 0.01, EventTime: time.Now().UTC()})
			}
		}
	}()
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				hub.ResetFlowOlderThan(time.Now().Add(-time.Minute))
			}
		}
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		done := make(chan struct{})
		go func() {
			if _, ok := hub.Snapshot("BTCUSDT"); !ok {
				t.Error("BTCUSDT snapshot missing")
			}
			if _, ok := hub.Snapshot("SOLUSDT"); !ok {
				t.Error("SOLUSDT snapshot missing")
			}
			if !hub.DataHealthy([]string{"BTCUSDT", "SOLUSDT"}, 45*time.Second) {
				t.Error("seeded demo quotes should be healthy")
			}
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("hub snapshot blocked while demo quotes and flow reset were concurrent")
		}
	}
}

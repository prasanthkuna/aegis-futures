//go:build integration

package market

import (
	"context"
	"math"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
)

func TestHourlyResampleMatchesTestnet1hCandles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	net := binanceex.ResolveNetwork(ctx, true)
	c := binanceex.NewClientWithNetwork("", "", net)

	bars5m, err := c.FetchKlines(ctx, "BTCUSDT", "5m", 800)
	if err != nil {
		t.Fatalf("fetch 5m klines: %v", err)
	}
	bars1h, err := c.FetchKlines(ctx, "BTCUSDT", "1h", 80)
	if err != nil {
		t.Fatalf("fetch 1h klines: %v", err)
	}
	if len(bars5m) < config.CoreSwing1hBars*55 {
		t.Fatalf("need >= %d 5m bars, got %d", config.CoreSwing1hBars*55, len(bars5m))
	}

	now := time.Now().UTC()
	closed5 := make([]Candle, 0, len(bars5m))
	for _, b := range bars5m {
		if !b.CloseTime.Before(now) {
			continue
		}
		closed5 = append(closed5, Candle{
			Open: b.Open, High: b.High, Low: b.Low, Close: b.Close,
			Volume: b.Volume, OpenTime: b.OpenTime, CloseTime: b.CloseTime,
		})
	}

	got := Resample5mTo1h(closed5, config.CoreSwing1hBars)
	if len(got) < 55 {
		t.Fatalf("resampled 1h bars=%d want >=55", len(got))
	}

	exch := map[int64]binanceex.KlineBar{}
	for _, b := range bars1h {
		if !b.CloseTime.Before(now) {
			continue
		}
		exch[b.OpenTime.Unix()] = b
	}

	matched := 0
	for _, h := range got {
		want, ok := exch[h.OpenTime.Unix()]
		if !ok {
			continue
		}
		if math.Abs(h.Open-want.Open) > 1e-8 || math.Abs(h.High-want.High) > 1e-8 ||
			math.Abs(h.Low-want.Low) > 1e-8 || math.Abs(h.Close-want.Close) > 1e-8 {
			t.Fatalf("1h mismatch openTime=%s got ohlc=%.8f/%.8f/%.8f/%.8f exchange=%.8f/%.8f/%.8f/%.8f",
				h.OpenTime.Format(time.RFC3339), h.Open, h.High, h.Low, h.Close,
				want.Open, want.High, want.Low, want.Close)
		}
		if h.OpenTime.Minute() != 0 || h.OpenTime.Second() != 0 {
			t.Fatalf("1h bar not hour-aligned: %s", h.OpenTime)
		}
		matched++
	}
	if matched < 50 {
		t.Fatalf("matched only %d hour-aligned 1h bars against exchange klines", matched)
	}

	hub := NewHub()
	hub.SeedCandles5m("BTCUSDT", bars5m)
	h1, last, ok := hub.Candles1h("BTCUSDT")
	if !ok || len(h1) < 55 {
		t.Fatalf("hub Candles1h failed ok=%v n=%d", ok, len(h1))
	}
	if last.IsZero() {
		t.Fatal("missing last 1h close")
	}
	t.Logf("matched %d real BTCUSDT 1h bars from %d closed 5m candles via %s", matched, len(closed5), net.RESTBase)
}

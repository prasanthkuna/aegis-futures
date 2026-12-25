package market

import (
	"time"

	"encore.app/config"
)

// hourBucket returns the UTC hour that owns a 5m candle.
// Prefer OpenTime; otherwise derive it from Binance closeTime (open+5m-1ms).
func hourBucket(c Candle) time.Time {
	if !c.OpenTime.IsZero() {
		return c.OpenTime.UTC().Truncate(time.Hour)
	}
	if c.CloseTime.IsZero() {
		return time.Time{}
	}
	return c.CloseTime.UTC().Add(-time.Millisecond).Truncate(time.Hour)
}

func candleOpenTime(c Candle) time.Time {
	if !c.OpenTime.IsZero() {
		return c.OpenTime.UTC()
	}
	if c.CloseTime.IsZero() {
		return time.Time{}
	}
	return c.CloseTime.UTC().Add(-5*time.Minute + time.Millisecond)
}

// Resample5mTo1h aggregates closed 5m candles into UTC hour-aligned 1h bars.
// Incomplete hours (missing 5m bars, or a series that starts/ends mid-hour)
// are omitted so live 1h OHLC matches the exchange.
func Resample5mTo1h(candles []Candle, n int) []Candle {
	if n <= 0 {
		n = config.CoreSwing1hBars
	}
	if len(candles) == 0 || n <= 0 {
		return nil
	}

	type bucket struct {
		hour  time.Time
		bars  []Candle
		opens map[int64]struct{}
	}
	var order []time.Time
	byHour := map[int64]*bucket{}

	for _, c := range candles {
		h := hourBucket(c)
		if h.IsZero() {
			continue
		}
		key := h.Unix()
		b, ok := byHour[key]
		if !ok {
			b = &bucket{hour: h, opens: make(map[int64]struct{})}
			byHour[key] = b
			order = append(order, h)
		}
		ot := candleOpenTime(c)
		if ot.IsZero() {
			continue
		}
		okey := ot.UnixMilli()
		if _, dup := b.opens[okey]; dup {
			continue
		}
		b.opens[okey] = struct{}{}
		b.bars = append(b.bars, c)
	}

	var out []Candle
	for _, h := range order {
		b := byHour[h.Unix()]
		if len(b.bars) != n {
			continue
		}
		first := b.bars[0]
		last := b.bars[len(b.bars)-1]
		bar := Candle{
			OpenTime:  h,
			CloseTime: last.CloseTime,
			Open:      first.Open,
			Close:     last.Close,
			High:      first.High,
			Low:       first.Low,
			Volume:    first.Volume,
		}
		if bar.CloseTime.IsZero() {
			bar.CloseTime = h.Add(time.Hour - time.Millisecond)
		}
		for _, c := range b.bars[1:] {
			if c.High > bar.High {
				bar.High = c.High
			}
			if c.Low < bar.Low {
				bar.Low = c.Low
			}
			bar.Volume += c.Volume
		}
		out = append(out, bar)
	}
	return out
}

package backtest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"sort"
	"time"

	"encore.app/model"
)

// Timeframes used by the tournament. 1h data is the base series.
const (
	TF1h = "1h"
	TF4h = "4h"
)

// Entry rule ids (frozen, a-priori parameters; nothing here is grid-fitted).
const (
	EntryS4Squeeze    = "s4_squeeze_liberal"
	EntrySqueezeFlow  = "squeeze_oi_volume_flow"
	EntryDonchian20   = "donchian_20_breakout"
	EntryEMA200RSI    = "ema200_rsi_pullback"
	EntryNoTrade      = "no_trade"
	FilterSession     = "session_london_ny"
	FilterFundingExt  = "funding_extremes"
	FilterSpotDemand  = "spot_demand_vs_oi"
	ExitFixedTP       = "fixed_tp"
	ExitTrendChannel  = "trend_channel"
	ExitChandelier    = "chandelier_trail"
	regimeBull        = "bull"
	regimeBear        = "bear"
	regimeSideways    = "sideways"
	regimeUnknown     = "unknown"
	regimeLookback    = 30 * 24 * time.Hour
	regimeThreshold   = 0.10
	fundingPctWindow  = 90
	sessionStartHour  = 7
	sessionEndHour    = 21
	spotFlowLookbackH = 6
)

// ExitRule describes how a position is closed.
type ExitRule struct {
	Kind        string  `json:"kind"`
	RR          float64 `json:"rr,omitempty"`
	MaxHoldBars int     `json:"max_hold_bars,omitempty"`
	ChannelBars int     `json:"channel_bars,omitempty"`
	TrailATR    float64 `json:"trail_atr,omitempty"`
}

// CandidateSpec is one fully frozen strategy variant.
type CandidateSpec struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Role       string   `json:"role"`
	Timeframe  string   `json:"timeframe"`
	Entry      string   `json:"entry"`
	StopATR    float64  `json:"stop_atr"`
	StopMinPct float64  `json:"stop_min_pct"`
	StopMaxPct float64  `json:"stop_max_pct"`
	Exit       ExitRule `json:"exit"`
	Filter     string   `json:"filter,omitempty"`
}

// Hash fingerprints every parameter; holdout replay must reuse the same hash.
func (c CandidateSpec) Hash() string {
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16]
}

func (c CandidateSpec) WithExit(e ExitRule, suffix string) CandidateSpec {
	c.Exit = e
	c.ID += "+" + suffix
	c.Name += " [" + suffix + "]"
	return c
}

func (c CandidateSpec) WithFilter(f string) CandidateSpec {
	c.Filter = f
	c.ID += "+" + f
	c.Name += " +" + f
	return c
}

// Squeeze exits compared for candidates 1 and 2: fixed take-profit vs trend-following.
var (
	squeezeFixedExit = ExitRule{Kind: ExitFixedTP, RR: 4.0, MaxHoldBars: 36}
	squeezeTrendExit = ExitRule{Kind: ExitTrendChannel, ChannelBars: 10}
)

// BaseCandidates returns the four disciplined candidates (before exit choice).
// S4 parameters come from config.BTCProd* (stop 1.4 ATR, RR 4.0, 36 bar hold).
func BaseCandidates() []CandidateSpec {
	return []CandidateSpec{
		{ID: "c1_btc_s4_squeeze", Name: "BTC S4 squeeze (Aegis baseline)", Role: "challenger", Timeframe: TF1h,
			Entry: EntryS4Squeeze, StopATR: 1.4, StopMinPct: 0.0015, StopMaxPct: 0.025},
		{ID: "c2_btc_squeeze_flow", Name: "BTC squeeze + OI/volume flow", Role: "challenger", Timeframe: TF1h,
			Entry: EntrySqueezeFlow, StopATR: 1.4, StopMinPct: 0.0015, StopMaxPct: 0.025},
		{ID: "c3_donchian_4h", Name: "4h Donchian 20/10 breakout", Role: "benchmark", Timeframe: TF4h,
			Entry: EntryDonchian20, StopATR: 2.0, StopMinPct: 0.003, StopMaxPct: 0.10,
			Exit: ExitRule{Kind: ExitTrendChannel, ChannelBars: 10}},
		{ID: "c4_ema200_rsi", Name: "EMA200 + RSI pullback", Role: "benchmark", Timeframe: TF1h,
			Entry: EntryEMA200RSI, StopATR: 2.0, StopMinPct: 0.003, StopMaxPct: 0.10,
			Exit: ExitRule{Kind: ExitChandelier, TrailATR: 3.0}},
	}
}

// NoTradeCandidate is the zero-risk benchmark.
func NoTradeCandidate() CandidateSpec {
	return CandidateSpec{ID: "c5_no_trade", Name: "No trade", Role: "zero_risk", Timeframe: TF1h, Entry: EntryNoTrade}
}

// Features are causal indicator series: value at i uses bars[0..i] only.
type Features struct {
	TF          string
	Bars        []Bar
	ATR14       []float64
	MinATR20    []float64
	EMA21       []float64
	EMA200      []float64
	RSI14       []float64
	VolAvg20    []float64
	QuoteVolMed []float64
	TakerFlow3  []float64
	OIChange4h  []float64
	SpotFlow    []float64
	FundingPct  []float64
	Regime      []string
	HasOI       bool
	HasSpot     bool
}

// BuildFeatures computes every indicator from the given (possibly truncated) history.
func BuildFeatures(tf string, bars []Bar, hist *MarketHistory) *Features {
	n := len(bars)
	f := &Features{
		TF: tf, Bars: bars,
		ATR14: make([]float64, n), MinATR20: make([]float64, n), EMA21: make([]float64, n),
		EMA200: make([]float64, n), RSI14: make([]float64, n), VolAvg20: make([]float64, n),
		QuoteVolMed: make([]float64, n), TakerFlow3: make([]float64, n), OIChange4h: nanSlice(n),
		SpotFlow: nanSlice(n), FundingPct: nanSlice(n), Regime: make([]string, n),
	}
	tr := make([]float64, n)
	for i, b := range bars {
		tr[i] = b.High - b.Low
		if i > 0 {
			pc := bars[i-1].Close
			tr[i] = math.Max(tr[i], math.Abs(b.High-pc))
			tr[i] = math.Max(tr[i], math.Abs(b.Low-pc))
		}
	}
	for i := range bars {
		// market.ATR(c[0..i], 14): needs i+1 >= 15.
		if i >= 14 {
			var s float64
			for k := i - 13; k <= i; k++ {
				s += tr[k]
			}
			f.ATR14[i] = s / 14
		}
		f.EMA21[i] = windowEMA(bars, i, 21)
		f.EMA200[i] = windowEMA(bars, i, 200)
		f.RSI14[i] = windowRSI(bars, i, 14)
		if i >= 20 {
			var v float64
			for k := i - 20; k < i; k++ {
				v += bars[k].Volume
			}
			f.VolAvg20[i] = v / 20
		}
		if i >= 24 {
			q := make([]float64, 0, 24)
			for k := i - 24; k < i; k++ {
				q = append(q, bars[k].QuoteVol)
			}
			sort.Float64s(q)
			f.QuoteVolMed[i] = (q[11] + q[12]) / 2
		}
		if i >= 2 {
			var fl float64
			for k := i - 2; k <= i; k++ {
				fl += 2*bars[k].TakerBuyQuote() - bars[k].QuoteVol
			}
			f.TakerFlow3[i] = fl
		}
	}
	for i := range bars {
		if i < 19 {
			continue
		}
		minA := 0.0
		cnt := 0
		for j := i - 19; j <= i; j++ {
			if a := f.ATR14[j]; a > 0 {
				if cnt == 0 || a < minA {
					minA = a
				}
				cnt++
			}
		}
		if cnt >= 8 {
			f.MinATR20[i] = minA
		}
	}
	if hist != nil {
		f.fillOI(hist.OI)
		f.fillSpot(hist.Spot1h)
		f.fillFunding(hist.Funding)
		f.fillRegime(hist.Futures1h)
	}
	return f
}

// TakerBuyQuote is the taker-buy quote volume (Bar.TakerBuyVol stores quote units).
func (b Bar) TakerBuyQuote() float64 { return b.TakerBuyVol }

func nanSlice(n int) []float64 {
	s := make([]float64, n)
	for i := range s {
		s[i] = math.NaN()
	}
	return s
}

// windowEMA replicates market.EMA over candles[0..i]: seeded at i-period+1.
func windowEMA(bars []Bar, i, period int) float64 {
	if i+1 < period {
		return 0
	}
	k := 2.0 / float64(period+1)
	ema := bars[i-period+1].Close
	for j := i - period + 2; j <= i; j++ {
		ema = bars[j].Close*k + ema*(1-k)
	}
	return ema
}

// windowRSI replicates market.RSI over candles[0..i].
func windowRSI(bars []Bar, i, period int) float64 {
	if i+1 < period+1 {
		return 50
	}
	var gain, loss float64
	for j := i - period + 1; j <= i; j++ {
		d := bars[j].Close - bars[j-1].Close
		if d > 0 {
			gain += d
		} else {
			loss -= d
		}
	}
	if loss <= 0 {
		return 100
	}
	rs := (gain / float64(period)) / (loss / float64(period))
	return 100 - 100/(1+rs)
}

// fillOI uses only snapshots strictly before each bar's close boundary.
func (f *Features) fillOI(pts []OIPoint) {
	if len(pts) == 0 {
		return
	}
	f.HasOI = true
	lookup := func(t time.Time) float64 {
		k := sort.Search(len(pts), func(i int) bool { return !pts[i].Time.Before(t) }) - 1
		if k < 0 || t.Sub(pts[k].Time) > 30*time.Minute {
			return math.NaN()
		}
		return pts[k].OpenInterest
	}
	for i, b := range f.Bars {
		boundary := b.CloseTime.Add(time.Millisecond)
		now := lookup(boundary)
		prev := lookup(boundary.Add(-4 * time.Hour))
		if !math.IsNaN(now) && !math.IsNaN(prev) && prev > 0 {
			f.OIChange4h[i] = now/prev - 1
		}
	}
}

func (f *Features) fillSpot(spot []Bar) {
	if len(spot) == 0 {
		return
	}
	f.HasSpot = true
	for i, b := range f.Bars {
		k := sort.Search(len(spot), func(j int) bool { return spot[j].CloseTime.After(b.CloseTime) }) - 1
		if k < spotFlowLookbackH-1 || b.CloseTime.Sub(spot[k].CloseTime) > time.Hour {
			continue
		}
		var fl float64
		for j := k - spotFlowLookbackH + 1; j <= k; j++ {
			fl += 2*spot[j].TakerBuyQuote() - spot[j].QuoteVol
		}
		f.SpotFlow[i] = fl
	}
}

// fillFunding: percentile of the last settled rate within the coin's own trailing distribution.
func (f *Features) fillFunding(ev []FundingEvent) {
	if len(ev) == 0 {
		return
	}
	for i, b := range f.Bars {
		k := sort.Search(len(ev), func(j int) bool { return ev[j].Time.After(b.CloseTime) }) - 1
		if k < fundingPctWindow-1 {
			continue
		}
		cur := ev[k].Rate
		below := 0
		for j := k - fundingPctWindow + 1; j <= k; j++ {
			if ev[j].Rate <= cur {
				below++
			}
		}
		f.FundingPct[i] = float64(below) / float64(fundingPctWindow)
	}
}

func (f *Features) fillRegime(base []Bar) {
	for i, b := range f.Bars {
		f.Regime[i] = regimeAt(base, b.CloseTime)
	}
}

// regimeAt classifies the trailing 30-day BTC return known at time t.
func regimeAt(base []Bar, t time.Time) string {
	k := sort.Search(len(base), func(j int) bool { return base[j].CloseTime.After(t) }) - 1
	if k < 0 {
		return regimeUnknown
	}
	past := base[k].CloseTime.Add(-regimeLookback)
	p := sort.Search(len(base), func(j int) bool { return base[j].CloseTime.After(past) }) - 1
	if p < 0 || base[k].CloseTime.Sub(base[p].CloseTime) < regimeLookback-2*time.Hour {
		return regimeUnknown
	}
	ret := base[k].Close/base[p].Close - 1
	switch {
	case ret > regimeThreshold:
		return regimeBull
	case ret < -regimeThreshold:
		return regimeBear
	default:
		return regimeSideways
	}
}

// EntrySignal evaluates a frozen entry rule on closed bar i.
func EntrySignal(entry string, f *Features, i int) (model.Side, bool) {
	switch entry {
	case EntryS4Squeeze:
		return s4SqueezeSignal(f, i)
	case EntrySqueezeFlow:
		side, ok := s4SqueezeSignal(f, i)
		if !ok || !f.HasOI {
			return "", false
		}
		oi := f.OIChange4h[i]
		if math.IsNaN(oi) || oi <= 0 {
			return "", false
		}
		if f.VolAvg20[i] <= 0 || f.Bars[i].Volume < 1.2*f.VolAvg20[i] {
			return "", false
		}
		if side == model.SideLong && f.TakerFlow3[i] <= 0 {
			return "", false
		}
		if side == model.SideShort && f.TakerFlow3[i] >= 0 {
			return "", false
		}
		return side, true
	case EntryDonchian20:
		const look = 20
		if i < look || f.ATR14[i] <= 0 {
			return "", false
		}
		hi, lo := channel(f.Bars, i-look, i)
		px := f.Bars[i].Close
		if px > hi {
			return model.SideLong, true
		}
		if px < lo {
			return model.SideShort, true
		}
	case EntryEMA200RSI:
		if i < 200 || f.EMA200[i] <= 0 || f.ATR14[i] <= 0 {
			return "", false
		}
		px := f.Bars[i].Close
		prev, cur := f.RSI14[i-1], f.RSI14[i]
		if px > f.EMA200[i] && prev < 40 && cur >= 40 {
			return model.SideLong, true
		}
		if px < f.EMA200[i] && prev > 60 && cur <= 60 {
			return model.SideShort, true
		}
	}
	return "", false
}

// s4SqueezeSignal is S4_SQUEEZE_LIBERAL computed from precomputed causal series.
func s4SqueezeSignal(f *Features, i int) (model.Side, bool) {
	if i < 35 {
		return "", false
	}
	atrNow := f.ATR14[i]
	if atrNow <= 0 || f.MinATR20[i] <= 0 {
		return "", false
	}
	if atrNow > f.MinATR20[i]*1.18 {
		return "", false
	}
	hi, lo := channel(f.Bars, i-10, i)
	px := f.Bars[i].Close
	ema21 := f.EMA21[i]
	if px > hi && ema21 > 0 && px >= ema21*0.998 {
		return model.SideLong, true
	}
	if px < lo && ema21 > 0 && px <= ema21*1.002 {
		return model.SideShort, true
	}
	return "", false
}

// channel returns max high / min low over bars[from, to).
func channel(bars []Bar, from, to int) (hi, lo float64) {
	hi, lo = bars[from].High, bars[from].Low
	for j := from + 1; j < to; j++ {
		if bars[j].High > hi {
			hi = bars[j].High
		}
		if bars[j].Low < lo {
			lo = bars[j].Low
		}
	}
	return hi, lo
}

// FilterAllows applies one single-factor ablation filter. ok=false with
// available=false means the filter's data does not exist for this bar.
func FilterAllows(filter string, f *Features, i int, side model.Side) (ok bool, available bool) {
	switch filter {
	case "":
		return true, true
	case FilterSession:
		h := f.Bars[i].CloseTime.Add(time.Millisecond).UTC().Hour()
		return h >= sessionStartHour && h < sessionEndHour, true
	case FilterFundingExt:
		p := f.FundingPct[i]
		if math.IsNaN(p) {
			return false, false
		}
		if side == model.SideLong {
			return p < 0.90, true
		}
		return p > 0.10, true
	case FilterSpotDemand:
		s := f.SpotFlow[i]
		if math.IsNaN(s) {
			return false, false
		}
		if side == model.SideLong {
			return s > 0, true
		}
		return s < 0, true
	}
	return false, false
}

// resampleAligned buckets 1h bars into tf-aligned UTC bars and drops incomplete buckets.
func resampleAligned(bars []Bar, tf time.Duration) []Bar {
	if tf <= time.Hour {
		return bars
	}
	need := int(tf / time.Hour)
	var out []Bar
	var cur Bar
	count := 0
	var bucket time.Time
	flush := func() {
		if count == need {
			out = append(out, cur)
		}
		count = 0
	}
	for _, b := range bars {
		bt := b.OpenTime.Truncate(tf)
		if count > 0 && !bt.Equal(bucket) {
			flush()
		}
		if count == 0 {
			bucket = bt
			cur = Bar{OpenTime: bt, Open: b.Open, High: b.High, Low: b.Low}
		}
		if b.High > cur.High {
			cur.High = b.High
		}
		if b.Low < cur.Low {
			cur.Low = b.Low
		}
		cur.Close = b.Close
		cur.CloseTime = b.CloseTime
		cur.Volume += b.Volume
		cur.QuoteVol += b.QuoteVol
		cur.TakerBuyVol += b.TakerBuyVol
		count++
	}
	if count > 0 {
		flush()
	}
	return out
}

func tfDuration(tf string) time.Duration {
	if tf == TF4h {
		return 4 * time.Hour
	}
	return time.Hour
}

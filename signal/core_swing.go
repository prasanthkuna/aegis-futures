package signal

import (
	"time"

	"encore.app/config"
	"encore.app/market"
	"encore.app/model"
)

// EvalCoreSwing runs the symbol's validated playbook on 1h candles at the last bar.
func EvalCoreSwing(symbol string, h1 []market.Candle) (side model.Side, triggered bool, playbook string) {
	spec, ok := config.CoreSwingSpecFor(symbol)
	if !ok || len(h1) < 55 {
		return "", false, ""
	}
	i := len(h1) - 1
	switch spec.Playbook {
	case "S4_SQUEEZE_LIBERAL":
		side, triggered = evalS4SqueezeLiberal(h1, i)
	case "S11_EMA_TREND_STRICT":
		side, triggered = evalS11EMATrendStrict(h1, i)
	default:
		return "", false, ""
	}
	return side, triggered, spec.Playbook
}

func evalS4SqueezeLiberal(c []market.Candle, i int) (model.Side, bool) {
	if i < 35 {
		return "", false
	}
	atrNow := market.ATR(c[:i+1], 14)
	if atrNow <= 0 {
		return "", false
	}
	var atrs []float64
	for j := i - 19; j <= i; j++ {
		if j < 14 {
			continue
		}
		if a := market.ATR(c[:j+1], 14); a > 0 {
			atrs = append(atrs, a)
		}
	}
	if len(atrs) < 8 {
		return "", false
	}
	minATR := atrs[0]
	for _, a := range atrs {
		if a < minATR {
			minATR = a
		}
	}
	if atrNow > minATR*1.18 {
		return "", false
	}
	look := 10
	hi, lo := c[i-look].High, c[i-look].Low
	for j := i - look + 1; j < i; j++ {
		if c[j].High > hi {
			hi = c[j].High
		}
		if c[j].Low < lo {
			lo = c[j].Low
		}
	}
	px := c[i].Close
	e21 := market.EMA(c[:i+1], 21)
	if px > hi && e21 > 0 && px >= e21*0.998 {
		return model.SideLong, true
	}
	if px < lo && e21 > 0 && px <= e21*1.002 {
		return model.SideShort, true
	}
	return "", false
}

func evalS11EMATrendStrict(c []market.Candle, i int) (model.Side, bool) {
	if i < 55 {
		return "", false
	}
	slice := c[:i+1]
	px := c[i].Close
	e12 := market.EMA(slice, 12)
	e48 := market.EMA(slice, 48)
	rsi := market.RSI(slice, 14)
	if e12 <= 0 || e48 <= 0 {
		return "", false
	}
	if e12 > e48 && px >= e12*0.997 && rsi >= 40 && rsi <= 55 {
		return model.SideLong, true
	}
	if e12 < e48 && px <= e12*1.003 && rsi <= 60 && rsi >= 45 {
		return model.SideShort, true
	}
	return "", false
}

// CoreSwingReadiness scores how close a coin is to its assigned playbook (0-100)
// and returns the live rule checks used by the strategy radar.
func CoreSwingReadiness(symbol string, h1 []market.Candle) (score int, checks []model.RuleCheck, wait string, next time.Time) {
	spec, ok := config.CoreSwingSpecFor(symbol)
	if !ok || len(h1) < 55 {
		return 0, nil, "no_1h", nextHourClose(time.Now().UTC())
	}
	i := len(h1) - 1
	next = nextHourClose(h1[i].CloseTime)
	switch spec.Playbook {
	case "S4_SQUEEZE_LIBERAL":
		return scoreS4(h1, i, next)
	case "S11_EMA_TREND_STRICT":
		return scoreS11(h1, i, next)
	default:
		return 0, nil, "await_setup", next
	}
}

func nextHourClose(from time.Time) time.Time {
	if from.IsZero() {
		from = time.Now().UTC()
	}
	from = from.UTC()
	// Hourly bars close 1ms before the next hour. Treat that as the hour boundary
	// so the next check is the following bar close, not one hour early.
	if boundary := from.Truncate(time.Hour).Add(time.Hour); !boundary.Before(from) && boundary.Sub(from) <= time.Second {
		from = boundary
	}
	t := from.Truncate(time.Hour).Add(time.Hour)
	if !t.After(from) {
		t = t.Add(time.Hour)
	}
	return t
}

func clampScore(v float64) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return int(v + 0.5)
}

func scoreS4(c []market.Candle, i int, next time.Time) (int, []model.RuleCheck, string, time.Time) {
	if i < 35 {
		return 0, nil, "no_1h", next
	}
	atrNow := market.ATR(c[:i+1], 14)
	var atrs []float64
	for j := i - 19; j <= i; j++ {
		if j < 14 {
			continue
		}
		if a := market.ATR(c[:j+1], 14); a > 0 {
			atrs = append(atrs, a)
		}
	}
	minATR := 0.0
	if len(atrs) > 0 {
		minATR = atrs[0]
		for _, a := range atrs {
			if a < minATR {
				minATR = a
			}
		}
	}
	squeezeCap := minATR * 1.18
	squeezePass := atrNow > 0 && minATR > 0 && atrNow <= squeezeCap
	squeezeScore := 0.0
	if atrNow > 0 && squeezeCap > 0 {
		ratio := atrNow / squeezeCap
		if ratio <= 1 {
			squeezeScore = 100
		} else {
			squeezeScore = 100 / ratio
		}
	}

	look := 10
	hi, lo := c[i-look].High, c[i-look].Low
	for j := i - look + 1; j < i; j++ {
		if c[j].High > hi {
			hi = c[j].High
		}
		if c[j].Low < lo {
			lo = c[j].Low
		}
	}
	px := c[i].Close
	e21 := market.EMA(c[:i+1], 21)
	longBreak := px > hi
	shortBreak := px < lo
	rangeScore := 0.0
	if hi > lo && px > 0 {
		distHi := (hi - px) / px
		distLo := (px - lo) / px
		nearest := distHi
		if distLo < nearest {
			nearest = distLo
		}
		if longBreak || shortBreak {
			rangeScore = 100
		} else if nearest <= 0 {
			rangeScore = 100
		} else {
			rangeScore = 100 * (1 - nearest/0.02)
			if rangeScore < 0 {
				rangeScore = 0
			}
		}
	}
	emaPass := false
	emaScore := 0.0
	if e21 > 0 && px > 0 {
		if longBreak {
			emaPass = px >= e21*0.998
		} else if shortBreak {
			emaPass = px <= e21*1.002
		} else {
			emaPass = px >= e21*0.998 || px <= e21*1.002
		}
		dev := (px - e21) / e21
		if dev < 0 {
			dev = -dev
		}
		emaScore = 100 * (1 - dev/0.03)
		if emaScore < 0 {
			emaScore = 0
		}
		if emaPass {
			emaScore = 70 + 0.3*emaScore
		}
	}

	checks := []model.RuleCheck{
		{Name: "atr_squeeze", Pass: squeezePass, Value: atrNow, Target: squeezeCap, Detail: "ATR vs 20-bar min × 1.18"},
		{Name: "range_break", Pass: longBreak || shortBreak, Value: px, Target: hi, Detail: "close vs 10-bar high/low"},
		{Name: "ema21_side", Pass: emaPass, Value: px, Target: e21, Detail: "close vs EMA21"},
	}
	score := clampScore(0.40*squeezeScore + 0.40*rangeScore + 0.20*emaScore)
	wait := "await_setup"
	if squeezePass && (longBreak || shortBreak) && emaPass {
		wait = ""
		score = 100
	} else if !squeezePass {
		wait = "waiting_squeeze"
	} else if !(longBreak || shortBreak) {
		wait = "waiting_range_break"
	} else {
		wait = "waiting_ema21"
	}
	return score, checks, wait, next
}

func scoreS11(c []market.Candle, i int, next time.Time) (int, []model.RuleCheck, string, time.Time) {
	if i < 55 {
		return 0, nil, "no_1h", next
	}
	slice := c[:i+1]
	px := c[i].Close
	e12 := market.EMA(slice, 12)
	e48 := market.EMA(slice, 48)
	rsi := market.RSI(slice, 14)
	trendLong := e12 > e48 && e12 > 0 && e48 > 0
	trendShort := e12 < e48 && e12 > 0 && e48 > 0
	trendScore := 0.0
	if e48 > 0 {
		sep := (e12 - e48) / e48
		if sep < 0 {
			sep = -sep
		}
		trendScore = 40 + 60*(sep/0.01)
		if trendScore > 100 {
			trendScore = 100
		}
		if !(trendLong || trendShort) {
			trendScore = 20
		}
	}
	pullLong := e12 > 0 && px >= e12*0.997
	pullShort := e12 > 0 && px <= e12*1.003
	pullPass := (trendLong && pullLong) || (trendShort && pullShort)
	pullScore := 0.0
	if e12 > 0 && px > 0 {
		dev := (px - e12) / e12
		if dev < 0 {
			dev = -dev
		}
		pullScore = 100 * (1 - dev/0.02)
		if pullScore < 0 {
			pullScore = 0
		}
		if pullPass {
			pullScore = 70 + 0.3*pullScore
		}
	}
	rsiLong := rsi >= 40 && rsi <= 55
	rsiShort := rsi <= 60 && rsi >= 45
	rsiPass := (trendLong && rsiLong) || (trendShort && rsiShort)
	rsiScore := 0.0
	if trendLong {
		if rsiLong {
			rsiScore = 100
		} else if rsi < 40 {
			rsiScore = 100 * (rsi / 40)
		} else {
			rsiScore = 100 * (1 - (rsi-55)/45)
		}
	} else if trendShort {
		if rsiShort {
			rsiScore = 100
		} else if rsi > 60 {
			rsiScore = 100 * (1 - (rsi-60)/40)
		} else {
			rsiScore = 100 * (rsi / 45)
		}
	}
	if rsiScore < 0 {
		rsiScore = 0
	}

	checks := []model.RuleCheck{
		{Name: "ema_trend", Pass: trendLong || trendShort, Value: e12, Target: e48, Detail: "EMA12 vs EMA48"},
		{Name: "pullback_band", Pass: pullPass, Value: px, Target: e12, Detail: "close vs EMA12 pullback band"},
		{Name: "rsi_band", Pass: rsiPass, Value: rsi, Target: 50, Detail: "RSI pullback band"},
	}
	score := clampScore(0.35*trendScore + 0.35*pullScore + 0.30*rsiScore)
	wait := "await_setup"
	if (trendLong && pullLong && rsiLong) || (trendShort && pullShort && rsiShort) {
		wait = ""
		score = 100
	} else if !(trendLong || trendShort) {
		wait = "waiting_ema_trend"
	} else if !pullPass {
		wait = "waiting_pullback"
	} else {
		wait = "waiting_rsi"
	}
	return score, checks, wait, next
}

// BuildCoreSwingSignal builds a ProSignal for dashboard / entry.
func BuildCoreSwingSignal(symbol string, side model.Side, playbook string, st market.SymbolState, canTrade bool, block string) model.ProSignal {
	spec, _ := config.CoreSwingSpecFor(symbol)
	atr := market.ATR(st.Candles5m, 14)
	h1, _, hok := marketResample1h(st.Candles5m)
	if hok && len(h1) >= 14 {
		atr = market.ATR(h1, 14)
	}
	readiness, checks, wait, next := 0, []model.RuleCheck(nil), "no_1h", nextHourClose(time.Now().UTC())
	if hok {
		readiness, checks, wait, next = CoreSwingReadiness(symbol, h1)
	}
	triggered := side != ""
	strength := readiness
	if triggered {
		strength = 100
		readiness = 100
	}
	cohort := spec.Cohort
	if cohort == "" {
		cohort = config.CohortForSymbol(symbol)
	}
	sig := model.ProSignal{
		Symbol: symbol, Side: side, Playbook: playbook,
		Strength: strength, Session: "CORE_1H", Price: st.LastPrice,
		SpreadBps: st.SpreadBps, QuoteVol24: st.QuoteVolume24h,
		IsCore: config.IsCoreValidatedSymbol(symbol), PlaybookTriggered: triggered,
		Tier: "CORE", WillFire: canTrade && triggered,
		CanExecute: canTrade && triggered, BlockReason: block,
		Cohort: cohort, Readiness: readiness, RuleChecks: checks,
		NextBarCheck: next, WaitReason: wait, UpdatedAt: time.Now().UTC(),
		Components: coreSwingComponents(readiness, checks, st.SpreadBps),
		Extra: model.SignalExtra{
			ATR: atr, BtcRegime: "core_swing",
		},
	}
	if st.SpreadBps > config.CoreSwingMaxSpreadBps {
		sig.WillFire = false
		sig.CanExecute = false
		if sig.BlockReason == "" || sig.BlockReason == "await_setup" {
			sig.BlockReason = "wide_spread"
		}
	}
	if !triggered && sig.BlockReason == "" {
		sig.BlockReason = wait
	}
	return sig
}

func coreSwingComponents(readiness int, checks []model.RuleCheck, spreadBps float64) model.ScoreComponents {
	pass := 0.0
	if len(checks) > 0 {
		ok := 0
		for _, c := range checks {
			if c.Pass {
				ok++
			}
		}
		pass = float64(ok) / float64(len(checks))
	}
	depth := 1.0
	if spreadBps >= config.CoreSwingMaxSpreadBps {
		depth = 0
	} else if spreadBps > 3 {
		depth = 1 - (spreadBps-3)/(config.CoreSwingMaxSpreadBps-3)
	}
	score := float64(readiness) / 100
	return model.ScoreComponents{
		Volume: score, CVD: pass, Structure: pass, Context: score, Depth: depth, Session: 1,
	}
}

func marketResample1h(c5 []market.Candle) ([]market.Candle, time.Time, bool) {
	h1 := market.Resample5mTo1h(c5, config.CoreSwing1hBars)
	if len(h1) == 0 {
		return nil, time.Time{}, false
	}
	return h1, h1[len(h1)-1].CloseTime, true
}

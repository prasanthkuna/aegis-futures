package backtest

import (
	"math"
	"math/rand"
	"sort"
	"time"
)

// ScorecardDisclaimer is published verbatim with every scorecard.
const ScorecardDisclaimer = "Historical frequencies are empirical sample estimates from one realised BTC price path, " +
	"not guaranteed future probabilities. Overlapping 30-day windows (one per start day) are NOT independent " +
	"observations, so frequencies overstate effective sample size. First-passage frequencies use paths from each " +
	"start day to the end of the evaluated window. Balances are trade-level (closed-trade) equity, not intra-trade mark-to-market."

// Scorecard is the $500 survival-adjusted scorecard of one candidate.
type Scorecard struct {
	StartBalance             float64 `json:"start_balance"`
	EvalDays                 float64 `json:"eval_days"`
	Windows30d               int     `json:"windows_30d"`
	Median30dBalance         float64 `json:"median_30d_balance"`
	P05EndingBalance         float64 `json:"p05_ending_balance"`
	Worst30dBalance          float64 `json:"worst_rolling_30d_balance"`
	FreqReach1000Before250   float64 `json:"freq_reach_1000_before_250"`
	FreqLoseHalfBankroll     float64 `json:"freq_lose_half_bankroll"`
	WorstDrawdownPct         float64 `json:"worst_drawdown_pct"`
	WorstLosingStreak        int     `json:"worst_losing_streak"`
	Liquidations             int     `json:"liquidations"`
	TradeCount               int     `json:"trade_count"`
	NetProfit                float64 `json:"net_profit"`
	NetProfitPerTrade        float64 `json:"net_profit_per_trade"`
	AvgWinner                float64 `json:"avg_winner"`
	AvgLoser                 float64 `json:"avg_loser"`
	WinRate                  float64 `json:"win_rate"`
	ExpectancyCILow          float64 `json:"expectancy_ci_low"`
	ExpectancyCIHigh         float64 `json:"expectancy_ci_high"`
	Sharpe                   float64 `json:"per_trade_sharpe"`
	DeflatedSharpe           float64 `json:"deflated_sharpe"`
	VariantsTestedN          int     `json:"variants_tested_n"`
	TotalFees                float64 `json:"total_fees"`
	TotalFunding             float64 `json:"total_funding_paid"`
	FundingEvents            int     `json:"funding_events"`
	EndingBalance            float64 `json:"ending_balance"`
	ConservativeGrowth30dPct float64 `json:"conservative_growth_30d_pct"`
	Disclaimer               string  `json:"disclaimer"`
}

// BlockBootstrapMeanCI returns the (alpha/2, 1-alpha/2) percentile CI of the
// mean using a moving-block bootstrap (block length ~ n^(1/3)) so serially
// correlated trade outcomes are resampled in contiguous blocks.
func BlockBootstrapMeanCI(x []float64, b int, alpha float64, seed int64) (lo, hi float64) {
	n := len(x)
	if n == 0 {
		return 0, 0
	}
	if n == 1 {
		return x[0], x[0]
	}
	if b <= 0 {
		b = 5000
	}
	L := int(math.Max(1, math.Round(math.Cbrt(float64(n)))))
	if L > n {
		L = n
	}
	rng := rand.New(rand.NewSource(seed))
	means := make([]float64, b)
	starts := n - L + 1
	for r := 0; r < b; r++ {
		var sum float64
		cnt := 0
		for cnt < n {
			s := rng.Intn(starts)
			for k := 0; k < L && cnt < n; k++ {
				sum += x[s+k]
				cnt++
			}
		}
		means[r] = sum / float64(n)
	}
	sort.Float64s(means)
	return quantileSorted(means, alpha/2), quantileSorted(means, 1-alpha/2)
}

func quantileSorted(s []float64, q float64) float64 {
	if len(s) == 0 {
		return 0
	}
	pos := q * float64(len(s)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return s[lo]
	}
	return s[lo] + (s[hi]-s[lo])*(pos-float64(lo))
}

func normCDF(z float64) float64 { return 0.5 * math.Erfc(-z/math.Sqrt2) }

func normInv(p float64) float64 {
	p = clampF(p, 1e-12, 1-1e-12)
	return math.Sqrt2 * math.Erfinv(2*p-1)
}

// moments returns mean, stdev (population), skewness and (non-excess) kurtosis.
func moments(x []float64) (mean, sd, skew, kurt float64) {
	n := float64(len(x))
	if n == 0 {
		return 0, 0, 0, 3
	}
	for _, v := range x {
		mean += v
	}
	mean /= n
	var m2, m3, m4 float64
	for _, v := range x {
		d := v - mean
		m2 += d * d
		m3 += d * d * d
		m4 += d * d * d * d
	}
	m2 /= n
	m3 /= n
	m4 /= n
	if m2 <= 0 {
		return mean, 0, 0, 3
	}
	sd = math.Sqrt(m2)
	return mean, sd, m3 / (sd * sd * sd), m4 / (m2 * m2)
}

// PerTradeSharpe is mean/stdev of per-trade net returns (not annualised).
func PerTradeSharpe(r []float64) float64 {
	mean, sd, _, _ := moments(r)
	if sd <= 0 || len(r) < 3 {
		return 0
	}
	return mean / sd
}

// DeflatedSharpeProbability is the Bailey & Lopez de Prado (2014) Deflated
// Sharpe Ratio: P(true SR > SR0) where SR0 is the expected maximum Sharpe of N
// independent trials with cross-trial Sharpe variance trialVar. Returns a
// probability in [0,1]; >= 0.95 is the conventional pass level.
func DeflatedSharpeProbability(returns []float64, nTrials int, trialVar float64) float64 {
	T := len(returns)
	if T < 3 {
		return 0
	}
	_, sd, skew, kurt := moments(returns)
	if sd <= 0 {
		return 0
	}
	sr := PerTradeSharpe(returns)
	if nTrials < 1 {
		nTrials = 1
	}
	if trialVar <= 0 {
		trialVar = (1 + 0.5*sr*sr) / float64(T-1)
	}
	sr0 := 0.0
	if nTrials > 1 {
		const euler = 0.5772156649015329
		N := float64(nTrials)
		sr0 = math.Sqrt(trialVar) * ((1-euler)*normInv(1-1/N) + euler*normInv(1-1/(N*math.E)))
	}
	den := 1 - skew*sr + (kurt-1)/4*sr*sr
	if den <= 0 {
		den = 1e-9
	}
	return normCDF((sr - sr0) * math.Sqrt(float64(T-1)) / math.Sqrt(den))
}

// BuildScorecard computes the $500 survival-adjusted scorecard from one replay.
func BuildScorecard(res *ReplayResult, evalFrom, evalTo time.Time, nTrials int, trialVar float64, bootB int, seed int64) Scorecard {
	start := res.StartBalance
	sc := Scorecard{StartBalance: start, EvalDays: evalTo.Sub(evalFrom).Hours() / 24, VariantsTestedN: nTrials,
		Disclaimer: ScorecardDisclaimer, Liquidations: res.Liquidations, EndingBalance: res.EndBalance}
	trades := res.Trades
	sc.TradeCount = len(trades)
	rets := make([]float64, len(trades))
	pnls := make([]float64, len(trades))
	var wins, losses []float64
	streak := 0
	for i, t := range trades {
		rets[i] = t.ReturnFrac
		pnls[i] = t.NetPnL
		sc.NetProfit += t.NetPnL
		sc.TotalFees += t.EntryFee + t.ExitFee
		sc.TotalFunding += t.Funding
		sc.FundingEvents += t.FundingEvents
		if t.NetPnL > 0 {
			wins = append(wins, t.NetPnL)
			streak = 0
		} else {
			losses = append(losses, t.NetPnL)
			streak++
			if streak > sc.WorstLosingStreak {
				sc.WorstLosingStreak = streak
			}
		}
	}
	if len(trades) > 0 {
		sc.NetProfitPerTrade = sc.NetProfit / float64(len(trades))
		sc.WinRate = float64(len(wins)) / float64(len(trades))
	}
	sc.AvgWinner = meanOf(wins)
	sc.AvgLoser = meanOf(losses)
	sc.ExpectancyCILow, sc.ExpectancyCIHigh = BlockBootstrapMeanCI(pnls, bootB, 0.05, seed)
	sc.Sharpe = PerTradeSharpe(rets)
	sc.DeflatedSharpe = DeflatedSharpeProbability(rets, nTrials, trialVar)

	_, eq := LedgerEquityCurve(start, res.Ledger)
	peak := start
	for _, v := range eq {
		if v > peak {
			peak = v
		}
		if peak > 0 {
			if dd := (peak - v) / peak * 100; dd > sc.WorstDrawdownPct {
				sc.WorstDrawdownPct = dd
			}
		}
	}

	var ends []float64
	var reach, loseHalf, paths int
	for d := evalFrom; !d.After(evalTo.Add(-24 * time.Hour)); d = d.Add(24 * time.Hour) {
		paths++
		bal := start
		hit1000, hit250 := false, false
		for _, t := range trades {
			if t.EntryTime.Before(d) {
				continue
			}
			bal *= 1 + t.ReturnFrac
			if !hit1000 && !hit250 {
				if bal >= 2*start {
					hit1000 = true
				} else if bal <= start/2 {
					hit250 = true
				}
			}
		}
		if hit1000 {
			reach++
		}
		if hit250 {
			loseHalf++
		}
		if d.Add(30 * 24 * time.Hour).After(evalTo) {
			continue
		}
		wEnd := d.Add(30 * 24 * time.Hour)
		wb := start
		for _, t := range trades {
			if t.EntryTime.Before(d) || !t.EntryTime.Before(wEnd) {
				continue
			}
			wb *= 1 + t.ReturnFrac
		}
		ends = append(ends, wb)
	}
	if paths > 0 {
		sc.FreqReach1000Before250 = float64(reach) / float64(paths)
		sc.FreqLoseHalfBankroll = float64(loseHalf) / float64(paths)
	}
	sc.Windows30d = len(ends)
	if len(ends) > 0 {
		sort.Float64s(ends)
		sc.Median30dBalance = quantileSorted(ends, 0.5)
		sc.P05EndingBalance = quantileSorted(ends, 0.05)
		sc.Worst30dBalance = ends[0]
	} else {
		sc.Median30dBalance, sc.P05EndingBalance, sc.Worst30dBalance = start, start, start
	}

	// Conservative expected compound growth: one-sided 5% lower bound of the
	// block-bootstrapped mean per-trade log growth, scaled to 30 days of the
	// observed trade frequency.
	if len(trades) == 0 || res.Strategy == NoTradeCandidate().ID {
		sc.ConservativeGrowth30dPct = 0
		return sc
	}
	if len(trades) < 10 {
		sc.ConservativeGrowth30dPct = -100
		return sc
	}
	logs := make([]float64, len(rets))
	for i, r := range rets {
		logs[i] = math.Log(math.Max(1+r, 1e-9))
	}
	lo, _ := BlockBootstrapMeanCI(logs, bootB, 0.10, seed+1)
	perDay := float64(len(trades)) / math.Max(sc.EvalDays, 1)
	sc.ConservativeGrowth30dPct = (math.Exp(lo*perDay*30) - 1) * 100
	return sc
}

func meanOf(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	var s float64
	for _, v := range x {
		s += v
	}
	return s / float64(len(x))
}

func variance(x []float64) float64 {
	if len(x) < 2 {
		return 0
	}
	m := meanOf(x)
	var s float64
	for _, v := range x {
		s += (v - m) * (v - m)
	}
	return s / float64(len(x)-1)
}

package backtest

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// FormatTournamentMarkdown renders the tournament report as Markdown.
func FormatTournamentMarkdown(r *TournamentReport) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	w := func(format string, args ...any) { b.WriteString(fmt.Sprintf(format, args...)) }
	day := func(t time.Time) string { return t.UTC().Format("2006-01-02") }

	w("# Aegis strategy tournament: %s\n\n", r.Symbol)
	w("Generated %s. Real Binance USD-M history %s → %s.\n\n", r.GeneratedAt.Format(time.RFC3339), day(r.Period.Start), day(r.Period.End))
	w("## Decision\n\n")
	w("- **Winner:** `%s`\n", r.Decision.Winner)
	w("- **Funding recommendation:** `%s`\n", r.Decision.FundingRecommendation)
	w("- Frozen challenger: `%s` | frozen benchmark: `%s`\n", r.Decision.Challenger, r.Decision.Benchmark)
	w("- %s\n\n", r.Decision.Rationale)

	w("## $500 survival-adjusted scorecard (in-sample walk-forward, ranked by conservative growth)\n\n")
	w("| # | Candidate | Cons. growth 30d | Median 30d | P05 30d | Worst 30d | Reach $1000 before $250 | Lose half | Worst DD | Trades | Net/trade | Avg win | Avg loss | CI low | CI high | DSR | R1 | R2 | R3 | R4 | R5 |\n")
	w("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for i, c := range r.Candidates {
		s := c.Scorecard
		w("| %d | `%s` | %.2f%% | $%.2f | $%.2f | $%.2f | %.1f%% | %.1f%% | %.1f%% | %d | $%.2f | $%.2f | $%.2f | $%.2f | $%.2f | %.3f | %s |\n",
			i+1, c.Spec.ID, s.ConservativeGrowth30dPct, s.Median30dBalance, s.P05EndingBalance, s.Worst30dBalance,
			s.FreqReach1000Before250*100, s.FreqLoseHalfBankroll*100, s.WorstDrawdownPct, s.TradeCount,
			s.NetProfitPerTrade, s.AvgWinner, s.AvgLoser, s.ExpectancyCILow, s.ExpectancyCIHigh, s.DeflatedSharpe,
			roundCells(c.Rounds))
	}
	w("\n> %s\n\n", r.Disclaimer)

	w("## Untouched holdout (%s → %s, evaluated %d time(s), frozen selections only)\n\n", day(r.Holdout.Start), day(r.Holdout.End), r.Integrity.HoldoutEvaluations)
	any := false
	for _, c := range r.Candidates {
		if c.Holdout == nil {
			continue
		}
		any = true
		s := c.Holdout.Scorecard
		w("- `%s` [%s] hash %s (matches frozen: %v): %d trades, net $%.2f, net/trade $%.2f, CI [%.2f, %.2f], worst DD %.1f%%, ending $%.2f\n",
			c.Spec.ID, c.Holdout.Status, c.Holdout.ParamsHash, c.Holdout.HashMatches, s.TradeCount, s.NetProfit,
			s.NetProfitPerTrade, s.ExpectancyCILow, s.ExpectancyCIHigh, s.WorstDrawdownPct, s.EndingBalance)
	}
	if !any {
		w("- Not evaluated: no candidate was frozen, so the holdout stays untouched.\n")
	}
	w("\n")

	w("## Knockout detail\n\n")
	for _, c := range r.Candidates {
		w("### `%s`: %s\n\n", c.Spec.ID, c.Spec.Name)
		w("Params hash `%s` | timeframe %s | entry `%s` | exit `%s`", c.ParamsHash, c.Spec.Timeframe, c.Spec.Entry, c.Spec.Exit.Kind)
		if c.Spec.Filter != "" {
			w(" | filter `%s`", c.Spec.Filter)
		}
		w("\n\n")
		for _, rd := range c.Rounds {
			w("- **Round %d %s: %s**", rd.Round, rd.Name, rd.Status)
			if rd.Note != "" {
				w(" (%s)", rd.Note)
			}
			w("\n")
			for _, ch := range rd.Checks {
				mark := "pass"
				if !ch.Pass {
					mark = "FAIL"
				}
				w("  - %s: %s (need %s) [%s]\n", ch.Name, ch.Value, ch.Threshold, mark)
			}
		}
		if c.Spec.Entry != EntryNoTrade {
			w("- Ledger totals: %s\n", fmtTotals(c.LedgerTotals))
			w("- Stressed: %d trades, net $%.2f, net/trade $%.2f, skipped %v\n", c.Stressed.Trades, c.Stressed.NetPnL, c.Stressed.NetExpectancy, c.Stressed.SkippedByReason)
			if len(c.SkippedSignals) > 0 {
				w("- Baseline skipped signals: %v\n", c.SkippedSignals)
			}
		}
		w("\n")
	}

	w("## Fixed take-profit vs trend-following exit (folds %s)\n\n", selectionFolds(r.Folds, "exit_selection"))
	w("| Candidate | Fixed TP trades | Fixed TP mean ret | Trend trades | Trend mean ret | Chosen |\n|---|---|---|---|---|---|\n")
	for _, e := range r.ExitTests {
		w("| `%s` | %d | %.4f%% | %d | %.4f%% | %s |\n", e.Candidate, e.FixedTrades, e.FixedMeanRet*100, e.TrendTrades, e.TrendMeanRet*100, e.Chosen)
	}
	w("\n## Single-factor ablations (one at a time, folds %s)\n\n", selectionFolds(r.Folds, "ablation"))
	w("| Candidate | Filter | Base trades | Base mean ret | Filtered trades | Filtered mean ret | Improves | Kept | Note |\n|---|---|---|---|---|---|---|---|---|\n")
	for _, a := range r.Ablations {
		w("| `%s` | %s | %d | %.4f%% | %d | %.4f%% | %v | %v | %s |\n", a.Candidate, a.Filter, a.BaseTrades, a.BaseMeanRet*100, a.FilteredTrades, a.FilteredMean*100, a.Improves, a.Kept, a.Note)
	}

	w("\n## Multiple testing\n\nVariants tested N = **%d** (cross-trial Sharpe variance %.5f).\n\n", r.VariantsTested, r.TrialSharpeVar)
	w("| Hash | Variant | Stage | Full in-sample trades | Full mean ret | Full Sharpe |\n|---|---|---|---|---|---|\n")
	for _, v := range r.Variants {
		w("| %s | `%s` | %s | %d | %.4f%% | %.3f |\n", v.Hash, v.ID, v.Stage, v.FullTrades, v.FullMeanRet*100, v.FullSharpe)
	}

	w("\n## Research integrity\n\n")
	w("- In-sample max data time %s < holdout start %s: %v\n", r.Integrity.InSampleMaxDataTime.Format(time.RFC3339), r.Integrity.HoldoutStart.Format(time.RFC3339), r.Integrity.InSampleIsolated)
	w("- Lookahead recomputation: %d signals checked, %d mismatches\n", r.Integrity.LookaheadChecked, r.Integrity.LookaheadMismatches)
	w("- Holdout evaluations: %d\n\n", r.Integrity.HoldoutEvaluations)

	w("## Protocol\n\n")
	for _, p := range r.Protocol {
		w("- %s\n", p)
	}
	w("\n## Execution assumptions\n\n")
	for _, a := range r.Assumptions {
		w("- %s\n", a)
	}
	w("\nBaseline: fee %.4f%%/side, slip %.1fbp, half-spread %.1fbp. Stressed: fee %.4f%%/side, slip %.1fbp, half-spread %.1fbp, skip %.0f%%, partial %.0f%% @ %.0f%%.\n",
		r.Baseline.TakerFeeRate*100, r.Baseline.SlippageBps, r.Baseline.HalfSpreadBps,
		r.Stressed.TakerFeeRate*100, r.Stressed.SlippageBps, r.Stressed.HalfSpreadBps,
		r.Stressed.SkipPct*100, r.Stressed.PartialPct*100, r.Stressed.PartialFillFrac*100)
	w("Instrument: %s step %.4f minNotional $%.0f (%s). Sizing: $%.0f start, %.1f%% risk/trade, max %dx.\n\n",
		r.Instrument.Symbol, r.Instrument.StepSize, r.Instrument.MinNotional, r.Instrument.Source,
		r.Sizing.StartBalance, r.Sizing.RiskFrac*100, r.Sizing.MaxLeverage)

	w("## Data\n\n")
	keys := make([]string, 0, len(r.DataSources))
	for k := range r.DataSources {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w("- %s: %s\n", k, r.DataSources[k])
	}
	q := r.DataQuality
	w("- Bars: futures %d, mark %d (missing %d), spot %d | funding events %d (mark from last-price fallback: %d) | OI points %d | missing archive days %d\n",
		q.FuturesBars, q.MarkBars, q.MarkBarsMissing, q.SpotBars, q.FundingEvents, q.FundingMarkFallbacks, q.OIPoints, len(q.MissingDays))
	if q.TruncatedEndNote != "" {
		w("- %s\n", q.TruncatedEndNote)
	}
	w("- In-sample %s → %s; walk-forward folds:", day(r.InSample.Start), day(r.InSample.End))
	for _, f := range r.Folds {
		w(" #%d %s→%s (%s);", f.Index, day(f.Start), day(f.End), f.Stage)
	}
	w("\n- ADL: available=%v %s\n", r.ADL.Available, r.ADL.Note)
	return b.String()
}

func roundCells(rs []RoundResult) string {
	cells := make([]string, 5)
	for i := range cells {
		cells[i] = "-"
	}
	for _, r := range rs {
		if r.Round >= 1 && r.Round <= 5 {
			s := r.Status
			if s == StatusPendingShadow {
				s = "PENDING"
			}
			cells[r.Round-1] = s
		}
	}
	return strings.Join(cells, " | ")
}

func fmtTotals(m map[string]float64) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s $%.2f", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func selectionFolds(f []FoldWindow, stage string) string {
	var idx []string
	for _, x := range f {
		if x.Stage == stage {
			idx = append(idx, fmt.Sprintf("%d", x.Index))
		}
	}
	return strings.Join(idx, ",")
}

package backtest

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	proWFAFolds        = 4
	proWFAMinPasses    = 3
	proCoarseTopN      = 8
	proStressSlipMult  = 2.0
	proHoldoutFrac     = 0.85
	proHoldoutMinPnL   = 10.0
	proHoldoutMinPF    = 1.05
	proHoldoutMinTrades = 5
)

// ProRankedStrategy extends RankedStrategy with funnel-stage evidence.
type ProRankedStrategy struct {
	RankedStrategy
	WFAPasses         int
	WFATotal          int
	WFAFoldPnL        []float64
	StressNetPnL      float64
	HoldoutPnL        float64
	HoldoutPF         float64
	HoldoutTrades     int
	HoldoutBySession  map[string]float64
	DSR               float64
	Verdict           string
	DedupedFrom       int
	FrozenHash        string
}

// ProVariantSummary is the in-sample outcome of one grid variant (audit trail for N).
type ProVariantSummary struct {
	Name        string
	Trades      int
	NetPnL      float64
	OOSNetPnL   float64
	Fingerprint string
	Err         string
}

// ProFactoryReport is the full funnel output.
type ProFactoryReport struct {
	DatasetDays    int
	DatasetSymbols int
	DatasetBars    int
	InSampleBars   int
	CoarseTotal    int
	VariantsTested int
	SmokePassed    int
	DedupedCount   int
	WFASurvivors   int
	StressPassed   int
	HoldoutPassed  int
	Promotable     int
	HoldoutEvaluations int
	Folds          []WFAFold
	HoldoutStart   time.Time
	Variants       []ProVariantSummary
	Candidates     []ProRankedStrategy
	Elapsed        time.Duration
}

// RunProFactory executes lean grid → smoke → dedupe → WFA → stress → strict holdout.
func RunProFactory(ctx context.Context, r *Runner, days int, topN int) (*ProFactoryReport, error) {
	if r == nil {
		r = NewRunner(nil)
	}
	days = r.Store.BestCacheDays(days)
	ds, err := r.LoadDataset(ctx, days, true)
	if err != nil {
		return nil, err
	}
	return RunProFactoryOnDataset(ctx, r, ds, topN)
}

// RunProFactoryOnDataset runs the funnel on a preloaded dataset.
//
// Holdout discipline: the dataset is split chronologically into inSample (first
// 85%) and untouchedHoldout (final 15%). Every grid run, smoke gate, dedupe,
// ranking, walk-forward fold, stress test and the top-N freeze run on a copy of
// the data truncated strictly before the holdout start, so no holdout bar can
// influence selection. Only the frozen candidates are then replayed once on the
// full series and scored on holdout trades; that result gates the verdict but is
// never used to re-rank, replace or re-tune candidates.
func RunProFactoryOnDataset(ctx context.Context, r *Runner, ds *Dataset, topN int) (*ProFactoryReport, error) {
	if r == nil {
		r = NewRunner(nil)
	}
	start := time.Now()
	holdStart, holdEnd := HoldoutWindow(ds.Timeline, proHoldoutFrac)
	inSample, err := TruncateDataset(ds, holdStart)
	if err != nil {
		return nil, fmt.Errorf("in-sample split: %w", err)
	}
	folds := BuildWFAFolds(inSample.Timeline, proWFAFolds, 0.55, 1.0, 0.02)
	days := ds.Days

	grid := GenerateLeanGrid(days)
	sort.Slice(grid, func(i, j int) bool { return grid[i].Name < grid[j].Name })
	fmt.Printf("Pro factory v2: %d lean configs on %dd / %d symbols / %d bars (in-sample %d bars)\n",
		len(grid), days, len(ds.All), len(ds.Timeline), len(inSample.Timeline))
	fmt.Printf("  deleted: aggressive exit, ALL/MOMENTUM combos, u50, extra floors\n")
	fmt.Printf("  WFA: %d in-sample folds need %d/4 (min $%.0f/fold) | untouched holdout: tail %.0f%% need $%.0f PF>=%.2f\n",
		len(folds), proWFAMinPasses, proWFAMinFoldPnL, (1-proHoldoutFrac)*100, proHoldoutMinPnL, proHoldoutMinPF)

	report := &ProFactoryReport{
		DatasetDays:    days,
		DatasetSymbols: len(ds.All),
		DatasetBars:    len(ds.Timeline),
		InSampleBars:   len(inSample.Timeline),
		CoarseTotal:    len(grid),
		Folds:          folds,
		HoldoutStart:   holdStart,
	}

	var smokeResults []Result
	for i, cfg := range grid {
		report.VariantsTested++
		res, err := r.RunDataset(inSample, cfg)
		if err != nil {
			report.Variants = append(report.Variants, ProVariantSummary{Name: cfg.Name, Err: err.Error()})
			continue
		}
		report.Variants = append(report.Variants, ProVariantSummary{
			Name: cfg.Name, Trades: res.TradeCount, NetPnL: res.NetPnL, OOSNetPnL: res.OOSNetPnL,
			Fingerprint: TradeFingerprint(*res),
		})
		if SmokeGate(*res) {
			smokeResults = append(smokeResults, *res)
		}
		if (i+1)%6 == 0 || i+1 == len(grid) {
			fmt.Printf("  lean %d/%d smoke passed: %d\n", i+1, len(grid), len(smokeResults))
		}
	}
	report.SmokePassed = len(smokeResults)
	if len(smokeResults) == 0 {
		report.Elapsed = time.Since(start)
		return report, nil
	}

	deduped := DedupeResults(smokeResults)
	report.DedupedCount = len(deduped)
	fmt.Printf("  deduped: %d → %d unique trade paths\n", len(smokeResults), len(deduped))

	ranked := RankStrategies(deduped)
	if len(ranked) > proCoarseTopN {
		ranked = ranked[:proCoarseTopN]
	}

	var candidates []ProRankedStrategy
	for _, rs := range ranked {
		passes, metrics := EvaluateWFA(&rs.Result, folds, proWFAMinPasses)
		if !wfaPassed(passes, len(folds), proWFAMinPasses) {
			continue
		}
		report.WFASurvivors++

		foldPnL := make([]float64, len(metrics))
		for i, m := range metrics {
			foldPnL[i] = m.OOSNetPnL
		}

		stressCfg := rs.Config
		stressCfg.SlippageMult = proStressSlipMult
		stressRes, err := r.RunDataset(inSample, stressCfg)
		if err != nil || stressRes.NetPnL <= 0 {
			continue
		}
		report.StressPassed++

		sharpe := TradeSharpe(&rs.Result)
		candidates = append(candidates, ProRankedStrategy{
			RankedStrategy: rs,
			WFAPasses:      passes,
			WFATotal:       len(folds),
			WFAFoldPnL:     foldPnL,
			StressNetPnL:   stressRes.NetPnL,
			DSR:            DeflatedSharpeRatio(sharpe, rs.Result.TradeCount, report.VariantsTested),
			DedupedFrom:    len(smokeResults) - len(deduped) + 1,
		})
	}

	// Freeze order and membership from in-sample evidence only.
	sortProCandidates(candidates)
	if topN > 0 && len(candidates) > topN {
		candidates = candidates[:topN]
	}
	for i := range candidates {
		candidates[i].FrozenHash = TradeFingerprint(candidates[i].Result)
	}

	for i := range candidates {
		pr := &candidates[i]
		full, err := r.RunDataset(ds, pr.Config)
		report.HoldoutEvaluations++
		if err != nil {
			pr.Verdict = "REJECT"
			continue
		}
		hold := full.OOSMetricsBetween(holdStart, holdEnd)
		pr.HoldoutPnL = hold.OOSNetPnL
		pr.HoldoutPF = hold.OOSPF
		pr.HoldoutTrades = hold.OOSTrades
		pr.HoldoutBySession = full.SessionPnLBetween(holdStart, holdEnd)
		if HoldoutGate(hold, proHoldoutMinPnL, proHoldoutMinPF, proHoldoutMinTrades) {
			report.HoldoutPassed++
		}
		pr.Verdict = proVerdict(*pr)
		if pr.Verdict == "PROMOTE" {
			report.Promotable++
		}
	}
	report.Candidates = candidates
	report.Elapsed = time.Since(start)
	return report, nil
}

func proVerdict(pr ProRankedStrategy) string {
	r := pr.Result
	oosPF := oosProfitFactor(r)
	holdOK := HoldoutGate(FoldMetrics{
		OOSNetPnL: pr.HoldoutPnL, OOSPF: pr.HoldoutPF, OOSTrades: pr.HoldoutTrades,
	}, proHoldoutMinPnL, proHoldoutMinPF, proHoldoutMinTrades)

	if holdOK && pr.WFAPasses >= proWFAMinPasses && pr.DSR > 0 &&
		r.OOSNetPnL > 0 && oosPF >= 1.05 && r.OOSTrades >= 8 &&
		r.MaxDrawdown < 80 && pr.StressNetPnL > 0 {
		return "PROMOTE"
	}
	if pr.WFAPasses >= proWFAMinPasses && pr.HoldoutPnL > 0 && pr.StressNetPnL > 0 && pr.DSR > -0.3 {
		return "SHADOW"
	}
	if pr.WFAPasses >= 2 {
		return "WATCH"
	}
	return "REJECT"
}

func sortProCandidates(c []ProRankedStrategy) {
	for i := 0; i < len(c); i++ {
		for j := i + 1; j < len(c); j++ {
			if proRankKey(c[j]) > proRankKey(c[i]) {
				c[i], c[j] = c[j], c[i]
			}
		}
	}
}

// proRankKey orders candidates from in-sample evidence only (never holdout).
func proRankKey(p ProRankedStrategy) float64 {
	v := float64(p.WFAPasses) * 100
	v += p.DSR * 50
	v += p.Score
	return v
}

func FormatProFactoryReport(rep *ProFactoryReport) string {
	if rep == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n=== PRO FACTORY v2 ===\n")
	b.WriteString(fmt.Sprintf("Dataset: %dd | %d symbols | %d bars | %s\n",
		rep.DatasetDays, rep.DatasetSymbols, rep.DatasetBars, rep.Elapsed.Round(time.Second)))
	b.WriteString(fmt.Sprintf("Funnel: %d lean → %d smoke → %d deduped → %d WFA → %d stress → %d holdout → %d PROMOTE\n",
		rep.CoarseTotal, rep.SmokePassed, rep.DedupedCount,
		rep.WFASurvivors, rep.StressPassed, rep.HoldoutPassed, rep.Promotable))
	b.WriteString(fmt.Sprintf("Holdout discipline: selection on %d in-sample bars only | holdout from %s evaluated %d time(s) for frozen candidates | DSR N=%d variants\n",
		rep.InSampleBars, rep.HoldoutStart.Format("2006-01-02 15:04"), rep.HoldoutEvaluations, rep.VariantsTested))

	if len(rep.Candidates) == 0 {
		b.WriteString("\nVERDICT: NO LIVE. Capital stays off.\n")
		b.WriteString("Holdout or DSR blocked everyone. Shadow nothing until holdout clears $10.\n")
		return b.String()
	}

	b.WriteString(fmt.Sprintf("\n%-4s %-8s %-40s %7s %7s %6s %5s %7s\n",
		"#", "Verdict", "Strategy", "OOSPnL", "Hold", "DSR", "WFA", "Stress"))
	for i, c := range rep.Candidates {
		wfa := fmt.Sprintf("%d/%d", c.WFAPasses, c.WFATotal)
		b.WriteString(fmt.Sprintf("%-4d %-8s %-40s %7.1f %7.1f %6.2f %5s %7.1f\n",
			i+1, c.Verdict, trunc(c.Config.Name, 40),
			c.Result.OOSNetPnL, c.HoldoutPnL, c.DSR, wfa, c.StressNetPnL))
	}

	b.WriteString("\n=== HOLDOUT BY SESSION (top candidates) ===\n")
	for i, c := range rep.Candidates {
		if i >= 3 {
			break
		}
		b.WriteString(fmt.Sprintf("  %s: %s\n", trunc(c.Config.Name, 36), FormatSessionPnL(c.HoldoutBySession)))
	}

	b.WriteString("\n=== ACTION ===\n")
	shown := 0
	for _, c := range rep.Candidates {
		if c.Verdict != "PROMOTE" && c.Verdict != "SHADOW" {
			continue
		}
		shown++
		cfg := c.Config
		b.WriteString(fmt.Sprintf("\n#%d [%s] %s\n", shown, c.Verdict, cfg.Name))
		b.WriteString(fmt.Sprintf("  %s | floor %s | u%d | t%d | %s\n",
			pbLabel(cfg.PlaybooksOnly), floorLabel(cfg.FloorOverride),
			cfg.UniverseTopN, cfg.maxTradesDay(), sessLabel(cfg.SessionsOnly)))
		b.WriteString(fmt.Sprintf("  WFA: %v | holdout: $%.1f PF %.2f (%d tr) | stress: $%.1f | DSR: %.2f\n",
			fmtFoldPnL(c.WFAFoldPnL), c.HoldoutPnL, c.HoldoutPF, c.HoldoutTrades, c.StressNetPnL, c.DSR))
		if c.Verdict == "PROMOTE" {
			b.WriteString("  → Paper at 25% size. Funds SAFU until 2 weeks match.\n")
		} else {
			b.WriteString("  → Shadow only. No capital.\n")
		}
		if shown >= 2 {
			break
		}
	}
	if shown == 0 {
		b.WriteString("  All rejected for live. Wait.\n")
	}
	return b.String()
}

func fmtFoldPnL(v []float64) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = fmt.Sprintf("%.0f", x)
	}
	return strings.Join(parts, ", ")
}

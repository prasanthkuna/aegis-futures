package backtest

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Knockout thresholds (frozen before any data is seen).
const (
	r2MinTrades        = 30
	r2MinDSR           = 0.95
	r3MinRegimeTrades  = 5
	r4MaxDrawdownPct   = 30.0
	r4MaxLosingStreak  = 12
	r4MinWorst30dBal   = 375.0
	r4MaxFreqLoseHalf  = 0.05
	holdoutMinTrades   = 5
	ablationMinTrades  = 5
	forwardMinTrades   = 30
	tournamentWarmDays = 31
)

// Gate / round statuses.
const (
	StatusPass          = "PASS"
	StatusFail          = "FAIL"
	StatusPendingShadow = "PENDING_SHADOW"
	FundDoNotFund       = "DO_NOT_FUND"
	FundShadowOnly      = "SHADOW_ONLY"
	FundSmallLive       = "ELIGIBLE_FOR_SMALL_LIVE_REVIEW"
)

// ForwardEvidence is live Demo/shadow evidence for round 5 (optional input).
type ForwardEvidence struct {
	CandidateHash       string  `json:"candidate_hash"`
	SoakHours           float64 `json:"soak_hours"`
	ShadowTrades        int     `json:"shadow_trades"`
	ShadowNetExpectancy float64 `json:"shadow_net_expectancy"`
	ParityMismatches    int     `json:"parity_mismatches"`
}

// TournamentConfig controls one tournament run.
type TournamentConfig struct {
	HoldoutFrac      float64
	Folds            int
	SelectionFolds   int
	Sizing           SizingParams
	Instrument       InstrumentSpec
	Baseline         ExecRegime
	Stressed         ExecRegime
	BootstrapB       int
	Seed             int64
	LookaheadSamples int
	Forward          map[string]ForwardEvidence
	Logf             func(format string, args ...any)
}

func DefaultTournamentConfig() TournamentConfig {
	return TournamentConfig{
		HoldoutFrac: 0.15, Folds: 5, SelectionFolds: 3,
		Sizing: DefaultSizing(), Instrument: DefaultBTCSpec(),
		Baseline: BaselineRegime(0), Stressed: StressedRegime(0),
		BootstrapB: 5000, Seed: 20260101, LookaheadSamples: 25,
	}
}

type FoldWindow struct {
	Index int       `json:"index"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Stage string    `json:"stage"`
}

type Window struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type VariantRecord struct {
	Hash        string  `json:"hash"`
	ID          string  `json:"id"`
	Stage       string  `json:"stage"`
	Trades      int     `json:"trades"`
	MeanReturn  float64 `json:"mean_return_per_trade"`
	NetPnL      float64 `json:"net_pnl"`
	FullSharpe  float64 `json:"full_in_sample_sharpe"`
	FullTrades  int     `json:"full_in_sample_trades"`
	FullMeanRet float64 `json:"full_in_sample_mean_return"`
}

type ExitComparison struct {
	Candidate     string  `json:"candidate"`
	FixedTrades   int     `json:"fixed_tp_trades"`
	FixedMeanRet  float64 `json:"fixed_tp_mean_return"`
	FixedNetPnL   float64 `json:"fixed_tp_net_pnl"`
	TrendTrades   int     `json:"trend_trades"`
	TrendMeanRet  float64 `json:"trend_mean_return"`
	TrendNetPnL   float64 `json:"trend_net_pnl"`
	Chosen        string  `json:"chosen"`
	DecisionBasis string  `json:"decision_basis"`
}

type AblationRecord struct {
	Candidate      string  `json:"candidate"`
	Filter         string  `json:"filter"`
	BaseTrades     int     `json:"base_trades"`
	BaseMeanRet    float64 `json:"base_mean_return"`
	FilteredTrades int     `json:"filtered_trades"`
	FilteredMean   float64 `json:"filtered_mean_return"`
	Improves       bool    `json:"improves"`
	Kept           bool    `json:"kept"`
	Note           string  `json:"note,omitempty"`
}

type Check struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Threshold string `json:"threshold"`
	Pass      bool   `json:"pass"`
}

type RoundResult struct {
	Round  int     `json:"round"`
	Name   string  `json:"name"`
	Status string  `json:"status"`
	Checks []Check `json:"checks"`
	Note   string  `json:"note,omitempty"`
}

type RegimeStat struct {
	Trades     int     `json:"trades"`
	NetPnL     float64 `json:"net_pnl"`
	MeanReturn float64 `json:"mean_return"`
}

type StressSummary struct {
	Trades          int            `json:"trades"`
	NetPnL          float64        `json:"net_pnl"`
	MeanReturn      float64        `json:"mean_return"`
	NetExpectancy   float64        `json:"net_expectancy"`
	EndingBalance   float64        `json:"ending_balance"`
	SkippedByReason map[string]int `json:"skipped_by_reason"`
}

type HoldoutResult struct {
	Window        Window    `json:"window"`
	ParamsHash    string    `json:"params_hash"`
	HashMatches   bool      `json:"hash_matches_frozen"`
	Scorecard     Scorecard `json:"scorecard"`
	Status        string    `json:"status"`
	EvaluatedOnce bool      `json:"evaluated_once"`
}

type CandidateResult struct {
	Spec           CandidateSpec         `json:"spec"`
	ParamsHash     string                `json:"params_hash"`
	Scorecard      Scorecard             `json:"scorecard"`
	Stressed       StressSummary         `json:"stressed"`
	Regimes        map[string]RegimeStat `json:"regimes"`
	LedgerTotals   map[string]float64    `json:"ledger_totals"`
	SkippedSignals map[string]int        `json:"skipped_signals"`
	Rounds         []RoundResult         `json:"rounds"`
	PassedR1to4    bool                  `json:"passed_rounds_1_to_4"`
	ForwardGate    string                `json:"forward_gate"`
	Holdout        *HoldoutResult        `json:"holdout,omitempty"`
	Selected       bool                  `json:"frozen_for_shadow"`
}

type Decision struct {
	Challenger            string `json:"frozen_challenger"`
	Benchmark             string `json:"frozen_benchmark"`
	Winner                string `json:"winner"`
	FundingRecommendation string `json:"funding_recommendation"`
	Rationale             string `json:"rationale"`
}

type TournamentReport struct {
	GeneratedAt    time.Time         `json:"generated_at"`
	Symbol         string            `json:"symbol"`
	DataSources    map[string]string `json:"data_sources"`
	DataQuality    DataQuality       `json:"data_quality"`
	Period         Window            `json:"period"`
	InSample       Window            `json:"in_sample"`
	Holdout        Window            `json:"untouched_holdout"`
	Folds          []FoldWindow      `json:"walk_forward_folds"`
	Baseline       ExecRegime        `json:"baseline_regime"`
	Stressed       ExecRegime        `json:"stressed_regime"`
	Instrument     InstrumentSpec    `json:"instrument"`
	Sizing         SizingParams      `json:"sizing"`
	VariantsTested int               `json:"variants_tested_n"`
	TrialSharpeVar float64           `json:"trial_sharpe_variance"`
	Variants       []VariantRecord   `json:"variants"`
	ExitTests      []ExitComparison  `json:"exit_comparisons"`
	Ablations      []AblationRecord  `json:"ablations"`
	Candidates     []CandidateResult `json:"candidates"`
	Ranking        []string          `json:"ranking_by_conservative_growth"`
	Decision       Decision          `json:"decision"`
	Integrity      IntegrityLog      `json:"integrity"`
	ADL            ADLInfo           `json:"adl"`
	Protocol       []string          `json:"protocol"`
	Assumptions    []string          `json:"execution_assumptions"`
	Disclaimer     string            `json:"disclaimer"`
}

type IntegrityLog struct {
	InSampleMaxDataTime time.Time `json:"in_sample_max_data_time"`
	HoldoutStart        time.Time `json:"holdout_start"`
	InSampleIsolated    bool      `json:"in_sample_isolated"`
	HoldoutEvaluations  int       `json:"holdout_evaluations"`
	LookaheadChecked    int       `json:"lookahead_signals_checked"`
	LookaheadMismatches int       `json:"lookahead_mismatches"`
}

// ADLInfo surfaces Binance auto-deleveraging metadata when credentials allow.
type ADLInfo struct {
	Available bool           `json:"available"`
	Quantiles map[string]int `json:"quantiles,omitempty"`
	Warning   string         `json:"warning,omitempty"`
	Note      string         `json:"note"`
}

// TournamentAudit holds deterministic per-trade audit records and ledgers.
type TournamentAudit struct {
	InSample map[string][]ReplayAudit   `json:"in_sample"`
	Holdout  map[string][]ReplayAudit   `json:"holdout"`
	Ledgers  map[string][]CashflowEvent `json:"ledgers"`
}

type tfData struct {
	feat *Features
	mark []Bar
}

type tournamentData struct {
	hist    *MarketHistory
	tf      map[string]tfData
	hardEnd time.Time
}

func prepareTournamentData(h *MarketHistory, hardEnd time.Time) *tournamentData {
	mark1h := alignMark(h.Futures1h, h.Mark1h)
	d := &tournamentData{hist: h, tf: map[string]tfData{}, hardEnd: hardEnd}
	for _, tf := range []string{TF1h, TF4h} {
		bars := resampleAligned(h.Futures1h, tfDuration(tf))
		mark := resampleAligned(mark1h, tfDuration(tf))
		d.tf[tf] = tfData{feat: BuildFeatures(tf, bars, h), mark: mark}
	}
	return d
}

// alignMark returns one mark bar per futures bar; a missing mark candle falls
// back to the last-price candle (counted in DataQuality.MarkBarsMissing).
func alignMark(fut, mark []Bar) []Bar {
	idx := make(map[int64]Bar, len(mark))
	for _, m := range mark {
		idx[m.OpenTime.UnixMilli()] = m
	}
	out := make([]Bar, len(fut))
	for i, b := range fut {
		if m, ok := idx[b.OpenTime.UnixMilli()]; ok {
			m.CloseTime = b.CloseTime
			out[i] = m
		} else {
			out[i] = b
		}
	}
	return out
}

func countMissingMarks(fut, mark []Bar) int {
	idx := make(map[int64]bool, len(mark))
	for _, m := range mark {
		idx[m.OpenTime.UnixMilli()] = true
	}
	n := 0
	for _, b := range fut {
		if !idx[b.OpenTime.UnixMilli()] {
			n++
		}
	}
	return n
}

type tournament struct {
	cfg      TournamentConfig
	in       *tournamentData
	full     *tournamentData
	hold     time.Time
	windows  map[string]Window
	cache    map[string]*ReplayResult
	variants map[string]*VariantRecord
	order    []string
	holdRuns int
}

func (t *tournament) logf(format string, args ...any) {
	if t.cfg.Logf != nil {
		t.cfg.Logf(format, args...)
	}
}

func (t *tournament) replay(d *tournamentData, spec CandidateSpec, w Window, ex ExecRegime) (*ReplayResult, error) {
	key := fmt.Sprintf("%p|%s|%s|%s|%s", d, spec.Hash(), w.Start, w.End, ex.Name)
	if r, ok := t.cache[key]; ok {
		return r, nil
	}
	td := d.tf[spec.Timeframe]
	res, err := Replay(ReplayInput{
		Spec: spec, Feat: td.feat, Mark: td.mark, Funding: d.hist.Funding,
		SignalFrom: w.Start, SignalTo: w.End, HardEnd: d.hardEnd,
		Instrument: t.cfg.Instrument, Sizing: t.cfg.Sizing, Exec: ex,
	})
	if err != nil {
		return nil, err
	}
	t.cache[key] = res
	return res, nil
}

// evalVariant runs an in-sample baseline evaluation and counts the variant toward N.
func (t *tournament) evalVariant(spec CandidateSpec, stage string, w Window) (*ReplayResult, error) {
	res, err := t.replay(t.in, spec, w, t.cfg.Baseline)
	if err != nil {
		return nil, err
	}
	h := spec.Hash()
	if _, ok := t.variants[h]; !ok {
		t.variants[h] = &VariantRecord{Hash: h, ID: spec.ID, Stage: stage, Trades: len(res.Trades),
			MeanReturn: meanReturn(res.Trades), NetPnL: res.EndBalance - res.StartBalance}
		t.order = append(t.order, h)
	}
	return res, nil
}

func meanReturn(tr []ReplayAudit) float64 {
	if len(tr) == 0 {
		return 0
	}
	var s float64
	for _, x := range tr {
		s += x.ReturnFrac
	}
	return s / float64(len(tr))
}

// RunTournament executes the holdout-clean selection protocol on real history.
func RunTournament(ctx context.Context, hist *MarketHistory, cfg TournamentConfig) (*TournamentReport, *TournamentAudit, error) {
	if hist == nil || len(hist.Futures1h) < 24*90 {
		return nil, nil, fmt.Errorf("tournament needs at least 90 days of 1h history")
	}
	if cfg.HoldoutFrac <= 0 || cfg.HoldoutFrac >= 0.5 {
		cfg.HoldoutFrac = 0.15
	}
	if cfg.Folds < 2 {
		cfg.Folds = 5
	}
	if cfg.SelectionFolds < 1 || cfg.SelectionFolds >= cfg.Folds {
		cfg.SelectionFolds = cfg.Folds - 2
	}
	if cfg.BootstrapB <= 0 {
		cfg.BootstrapB = 5000
	}
	if cfg.Sizing.StartBalance <= 0 {
		cfg.Sizing = DefaultSizing()
	}
	if cfg.Instrument.StepSize <= 0 {
		cfg.Instrument = DefaultBTCSpec()
	}
	if cfg.Baseline.Name == "" {
		cfg.Baseline = BaselineRegime(0)
	}
	if cfg.Stressed.Name == "" {
		cfg.Stressed = StressedRegime(cfg.Baseline.TakerFeeRate)
	}

	n := len(hist.Futures1h)
	holdStart := hist.Futures1h[int(float64(n)*(1-cfg.HoldoutFrac))].OpenTime.Truncate(24 * time.Hour)
	inHist := hist.TruncateBefore(holdStart)
	if !inHist.MaxDataTime().Before(holdStart) {
		return nil, nil, fmt.Errorf("in-sample view leaks data at %s >= holdout %s", inHist.MaxDataTime(), holdStart)
	}
	t := &tournament{
		cfg: cfg, hold: holdStart, cache: map[string]*ReplayResult{}, variants: map[string]*VariantRecord{},
		in: prepareTournamentData(inHist, holdStart), windows: map[string]Window{},
	}
	warmEnd := inHist.Start.Add(tournamentWarmDays * 24 * time.Hour)
	span := holdStart.Sub(warmEnd)
	if span < time.Duration(cfg.Folds)*14*24*time.Hour {
		return nil, nil, fmt.Errorf("in-sample walk-forward span %s too short for %d folds", span, cfg.Folds)
	}
	foldLen := (span / time.Duration(cfg.Folds)).Truncate(24 * time.Hour)
	var folds []FoldWindow
	for k := 0; k < cfg.Folds; k++ {
		s := warmEnd.Add(time.Duration(k) * foldLen)
		e := s.Add(foldLen)
		if k == cfg.Folds-1 {
			e = holdStart
		}
		stage := "exit_selection"
		if k >= cfg.SelectionFolds {
			stage = "ablation"
		}
		folds = append(folds, FoldWindow{Index: k + 1, Start: s, End: e, Stage: stage})
	}
	wA := Window{folds[0].Start, folds[cfg.SelectionFolds-1].End}
	wB := Window{folds[cfg.SelectionFolds].Start, holdStart}
	wFull := Window{folds[0].Start, holdStart}

	rep := &TournamentReport{
		GeneratedAt: time.Now().UTC(), Symbol: hist.Symbol, DataSources: hist.Sources, DataQuality: hist.Quality,
		Period: Window{hist.Start, hist.End}, InSample: Window{inHist.Start, holdStart},
		Holdout: Window{holdStart, hist.End}, Folds: folds,
		Baseline: cfg.Baseline, Stressed: cfg.Stressed, Instrument: cfg.Instrument, Sizing: cfg.Sizing,
		Disclaimer: ScorecardDisclaimer, Assumptions: executionAssumptions(), Protocol: protocolText(cfg),
		ADL: ADLInfo{Note: "ADL quantile requires signed Binance credentials (/fapi/v1/adlQuantile); not part of historical replay"},
	}
	rep.DataQuality.MarkBarsMissing = countMissingMarks(hist.Futures1h, hist.Mark1h)
	rep.Integrity = IntegrityLog{InSampleMaxDataTime: inHist.MaxDataTime(), HoldoutStart: holdStart, InSampleIsolated: true}
	t.logf("in-sample %s..%s | holdout %s..%s | %d folds", inHist.Start.Format("2006-01-02"),
		holdStart.Format("2006-01-02"), holdStart.Format("2006-01-02"), hist.End.Format("2006-01-02"), len(folds))

	// Stage A: fixed take-profit vs trend-following exit for the squeeze candidates.
	bases := BaseCandidates()
	for i, b := range bases {
		if b.Entry != EntryS4Squeeze && b.Entry != EntrySqueezeFlow {
			continue
		}
		fixed := b.WithExit(squeezeFixedExit, ExitFixedTP)
		trend := b.WithExit(squeezeTrendExit, ExitTrendChannel)
		rf, err := t.evalVariant(fixed, "A_exit", wA)
		if err != nil {
			return nil, nil, err
		}
		rt, err := t.evalVariant(trend, "A_exit", wA)
		if err != nil {
			return nil, nil, err
		}
		cmp := ExitComparison{Candidate: b.ID,
			FixedTrades: len(rf.Trades), FixedMeanRet: meanReturn(rf.Trades), FixedNetPnL: rf.EndBalance - rf.StartBalance,
			TrendTrades: len(rt.Trades), TrendMeanRet: meanReturn(rt.Trades), TrendNetPnL: rt.EndBalance - rt.StartBalance,
			DecisionBasis: "higher mean post-cost return per trade on selection folds " + foldRange(1, cfg.SelectionFolds)}
		if cmp.TrendTrades >= ablationMinTrades && cmp.TrendMeanRet > cmp.FixedMeanRet {
			bases[i] = trend
			cmp.Chosen = ExitTrendChannel
		} else {
			bases[i] = fixed
			cmp.Chosen = ExitFixedTP
		}
		rep.ExitTests = append(rep.ExitTests, cmp)
	}

	// Stage B: single-factor ablations, one at a time, on later (fresh) folds.
	filters := []string{FilterSession, FilterFundingExt}
	if t.in.tf[TF1h].feat.HasSpot {
		filters = append(filters, FilterSpotDemand)
	}
	frozen := make([]CandidateSpec, len(bases))
	for i, b := range bases {
		rb, err := t.evalVariant(b, "B_base", wB)
		if err != nil {
			return nil, nil, err
		}
		baseMean := meanReturn(rb.Trades)
		best := -1
		bestMean := baseMean
		var recs []AblationRecord
		for _, flt := range filters {
			v := b.WithFilter(flt)
			rv, err := t.evalVariant(v, "B_ablation", wB)
			if err != nil {
				return nil, nil, err
			}
			rec := AblationRecord{Candidate: b.ID, Filter: flt, BaseTrades: len(rb.Trades), BaseMeanRet: baseMean,
				FilteredTrades: len(rv.Trades), FilteredMean: meanReturn(rv.Trades)}
			rec.Improves = rec.FilteredTrades >= ablationMinTrades && rec.FilteredMean > baseMean
			if unavailable := countSkips(rv.Skipped, "filter_data_unavailable"); unavailable > 0 {
				rec.Note = fmt.Sprintf("%d signals had no filter data", unavailable)
			}
			if rec.Improves && rec.FilteredMean > bestMean {
				best, bestMean = len(recs), rec.FilteredMean
			}
			recs = append(recs, rec)
		}
		frozen[i] = b
		if best >= 0 {
			recs[best].Kept = true
			frozen[i] = b.WithFilter(recs[best].Filter)
		}
		rep.Ablations = append(rep.Ablations, recs...)
	}

	// Full in-sample evaluation of every distinct variant: trial Sharpe distribution for DSR.
	allSpecs := map[string]CandidateSpec{}
	for _, b := range BaseCandidates() {
		if b.Entry == EntryS4Squeeze || b.Entry == EntrySqueezeFlow {
			for _, v := range []CandidateSpec{b.WithExit(squeezeFixedExit, ExitFixedTP), b.WithExit(squeezeTrendExit, ExitTrendChannel)} {
				allSpecs[v.Hash()] = v
			}
		}
	}
	for _, b := range bases {
		allSpecs[b.Hash()] = b
		for _, flt := range filters {
			v := b.WithFilter(flt)
			allSpecs[v.Hash()] = v
		}
	}
	var sharpes []float64
	for _, h := range t.order {
		spec, ok := allSpecs[h]
		if !ok {
			continue
		}
		r, err := t.replay(t.in, spec, wFull, t.cfg.Baseline)
		if err != nil {
			return nil, nil, err
		}
		rets := tradeReturns(r.Trades)
		vr := t.variants[h]
		vr.FullSharpe, vr.FullTrades, vr.FullMeanRet = PerTradeSharpe(rets), len(r.Trades), meanReturn(r.Trades)
		if len(r.Trades) >= 3 {
			sharpes = append(sharpes, vr.FullSharpe)
		}
	}
	N := len(t.variants)
	trialVar := variance(sharpes)
	rep.VariantsTested = N
	rep.TrialSharpeVar = trialVar
	for _, h := range t.order {
		rep.Variants = append(rep.Variants, *t.variants[h])
	}

	audit := &TournamentAudit{InSample: map[string][]ReplayAudit{}, Holdout: map[string][]ReplayAudit{}, Ledgers: map[string][]CashflowEvent{}}

	// Knockout rounds 1-4 on in-sample walk-forward folds only.
	var results []CandidateResult
	for i, spec := range frozen {
		cr, err := t.knockout(spec, wFull, folds, N, trialVar, int64(i), rep)
		if err != nil {
			return nil, nil, err
		}
		r, _ := t.replay(t.in, spec, wFull, t.cfg.Baseline)
		audit.InSample[spec.ID] = r.Trades
		audit.Ledgers["in_sample/"+spec.ID] = r.Ledger
		results = append(results, *cr)
	}
	results = append(results, noTradeResult(cfg, wFull))

	// Freeze at most one challenger and one benchmark using in-sample evidence only.
	var chal, bench = -1, -1
	for i, c := range results {
		if !c.PassedR1to4 || c.Spec.Entry == EntryNoTrade {
			continue
		}
		g := c.Scorecard.ConservativeGrowth30dPct
		if c.Spec.Role == "challenger" && (chal < 0 || g > results[chal].Scorecard.ConservativeGrowth30dPct) {
			chal = i
		}
		if c.Spec.Role == "benchmark" && (bench < 0 || g > results[bench].Scorecard.ConservativeGrowth30dPct) {
			bench = i
		}
	}

	// Untouched holdout: evaluated exactly once, only for frozen selections.
	if chal >= 0 || bench >= 0 {
		t.full = prepareTournamentData(hist, time.Time{})
	}
	wHold := Window{holdStart, hist.End}
	for _, idx := range []int{chal, bench} {
		if idx < 0 {
			continue
		}
		c := &results[idx]
		c.Selected = true
		r, err := t.replay(t.full, c.Spec, wHold, t.cfg.Baseline)
		if err != nil {
			return nil, nil, err
		}
		t.holdRuns++
		sc := BuildScorecard(r, wHold.Start, wHold.End, N, trialVar, cfg.BootstrapB, cfg.Seed+100+int64(idx))
		hr := &HoldoutResult{Window: wHold, ParamsHash: r.ParamsHash, HashMatches: r.ParamsHash == c.ParamsHash,
			Scorecard: sc, EvaluatedOnce: true}
		if hr.HashMatches && sc.TradeCount >= holdoutMinTrades && sc.NetProfit > 0 {
			hr.Status = StatusPass
		} else {
			hr.Status = StatusFail
		}
		c.Holdout = hr
		audit.Holdout[c.Spec.ID] = r.Trades
		audit.Ledgers["holdout/"+c.Spec.ID] = r.Ledger
	}
	rep.Integrity.HoldoutEvaluations = t.holdRuns

	// Round 5: forward validation gate.
	for i := range results {
		c := &results[i]
		c.Rounds = append(c.Rounds, t.forwardRound(c))
		c.ForwardGate = c.Rounds[len(c.Rounds)-1].Status
	}

	rep.Decision = decide(results, chal, bench)
	sort.SliceStable(results, func(i, j int) bool {
		return results[i].Scorecard.ConservativeGrowth30dPct > results[j].Scorecard.ConservativeGrowth30dPct
	})
	for _, c := range results {
		rep.Ranking = append(rep.Ranking, c.Spec.ID)
	}
	rep.Candidates = results
	return rep, audit, ctx.Err()
}

func foldRange(a, b int) string {
	if a == b {
		return fmt.Sprintf("%d", a)
	}
	return fmt.Sprintf("%d-%d", a, b)
}

func countSkips(s []SkippedSignal, reason string) int {
	n := 0
	for _, x := range s {
		if x.Reason == reason {
			n++
		}
	}
	return n
}

func tradeReturns(tr []ReplayAudit) []float64 {
	out := make([]float64, len(tr))
	for i, x := range tr {
		out[i] = x.ReturnFrac
	}
	return out
}

func (t *tournament) knockout(spec CandidateSpec, w Window, folds []FoldWindow, N int, trialVar float64, seedOff int64, rep *TournamentReport) (*CandidateResult, error) {
	cfg := t.cfg
	base, err := t.replay(t.in, spec, w, cfg.Baseline)
	if err != nil {
		return nil, err
	}
	stress, err := t.replay(t.in, spec, w, cfg.Stressed)
	if err != nil {
		return nil, err
	}
	sc := BuildScorecard(base, w.Start, w.End, N, trialVar, cfg.BootstrapB, cfg.Seed+seedOff*7)
	cr := &CandidateResult{
		Spec: spec, ParamsHash: spec.Hash(), Scorecard: sc, Regimes: map[string]RegimeStat{},
		LedgerTotals: LedgerTotals(base.Ledger), SkippedSignals: map[string]int{},
	}
	for _, s := range base.Skipped {
		cr.SkippedSignals[s.Reason]++
	}
	for _, tr := range base.Trades {
		rs := cr.Regimes[tr.MarketRegime]
		rs.Trades++
		rs.NetPnL += tr.NetPnL
		rs.MeanReturn += tr.ReturnFrac
		cr.Regimes[tr.MarketRegime] = rs
	}
	for k, rs := range cr.Regimes {
		if rs.Trades > 0 {
			rs.MeanReturn /= float64(rs.Trades)
		}
		cr.Regimes[k] = rs
	}
	ss := StressSummary{Trades: len(stress.Trades), NetPnL: stress.EndBalance - stress.StartBalance,
		MeanReturn: meanReturn(stress.Trades), EndingBalance: stress.EndBalance, SkippedByReason: map[string]int{}}
	if ss.Trades > 0 {
		ss.NetExpectancy = ss.NetPnL / float64(ss.Trades)
	}
	for _, s := range stress.Skipped {
		ss.SkippedByReason[s.Reason]++
	}
	cr.Stressed = ss

	// Round 1: research integrity.
	maxExit := time.Time{}
	for _, tr := range base.Trades {
		if tr.ExitTime.After(maxExit) {
			maxExit = tr.ExitTime
		}
	}
	checked, mismatches := t.verifyNoLookahead(spec, base)
	rep.Integrity.LookaheadChecked += checked
	rep.Integrity.LookaheadMismatches += mismatches
	isolated := base.LastBarSeen.Before(t.hold) && !maxExit.After(t.hold) && t.in.hist.MaxDataTime().Before(t.hold)
	if !isolated {
		rep.Integrity.InSampleIsolated = false
	}
	r1 := RoundResult{Round: 1, Name: "Research integrity", Checks: []Check{
		{Name: "zero holdout leakage (last in-sample bar < holdout start)", Value: base.LastBarSeen.Format(time.RFC3339), Threshold: "< " + t.hold.Format(time.RFC3339), Pass: isolated},
		{Name: "no lookahead (signal recomputed on truncated history)", Value: fmt.Sprintf("%d/%d match", checked-mismatches, checked), Threshold: "all match", Pass: mismatches == 0 && checked > 0},
		{Name: "frozen parameters", Value: spec.Hash(), Threshold: "hash fixed before scoring", Pass: base.ParamsHash == spec.Hash()},
	}}
	r1.Status = roundStatus(r1.Checks)

	// Round 2: profitability after fees, actual funding and realistic fills.
	r2 := RoundResult{Round: 2, Name: "Profitability", Checks: []Check{
		{Name: "trade count", Value: fmt.Sprintf("%d", sc.TradeCount), Threshold: fmt.Sprintf(">= %d", r2MinTrades), Pass: sc.TradeCount >= r2MinTrades},
		{Name: "net expectancy per trade (USD)", Value: f2(sc.NetProfitPerTrade), Threshold: "> 0", Pass: sc.NetProfitPerTrade > 0},
		{Name: "block-bootstrap 95% CI lower bound", Value: f2(sc.ExpectancyCILow), Threshold: "> 0", Pass: sc.ExpectancyCILow > 0},
		{Name: fmt.Sprintf("deflated Sharpe (N=%d)", N), Value: f3(sc.DeflatedSharpe), Threshold: fmt.Sprintf(">= %.2f", r2MinDSR), Pass: sc.DeflatedSharpe >= r2MinDSR},
	}}
	r2.Status = roundStatus(r2.Checks)

	// Round 3: robustness across regimes and stressed costs.
	withData, profitable, losing := 0, 0, 0
	var regParts []string
	for _, k := range []string{regimeBull, regimeBear, regimeSideways} {
		rs := cr.Regimes[k]
		regParts = append(regParts, fmt.Sprintf("%s %d tr $%.2f", k, rs.Trades, rs.NetPnL))
		if rs.Trades >= r3MinRegimeTrades {
			withData++
			if rs.NetPnL > 0 {
				profitable++
			} else {
				losing++
			}
		}
	}
	r3 := RoundResult{Round: 3, Name: "Robustness", Checks: []Check{
		{Name: "regimes with data (>=5 trades)", Value: fmt.Sprintf("%d", withData), Threshold: ">= 2", Pass: withData >= 2},
		{Name: "profitable regimes", Value: strings.Join(regParts, "; "), Threshold: ">= 2 profitable, <= 1 losing", Pass: profitable >= 2 && losing <= 1},
		{Name: "stressed-cost net expectancy", Value: f2(ss.NetExpectancy), Threshold: "> 0", Pass: ss.Trades > 0 && ss.NetExpectancy > 0},
	}}
	r3.Status = roundStatus(r3.Checks)

	// Round 4: capital protection on $500.
	r4 := RoundResult{Round: 4, Name: "Capital protection ($500)", Checks: []Check{
		{Name: "max drawdown %", Value: f2(sc.WorstDrawdownPct), Threshold: fmt.Sprintf("<= %.0f", r4MaxDrawdownPct), Pass: sc.WorstDrawdownPct <= r4MaxDrawdownPct},
		{Name: "worst losing streak", Value: fmt.Sprintf("%d", sc.WorstLosingStreak), Threshold: fmt.Sprintf("<= %d", r4MaxLosingStreak), Pass: sc.WorstLosingStreak <= r4MaxLosingStreak},
		{Name: "liquidations", Value: fmt.Sprintf("%d", sc.Liquidations), Threshold: "0", Pass: sc.Liquidations == 0},
		{Name: "worst rolling 30-day balance", Value: f2(sc.Worst30dBalance), Threshold: fmt.Sprintf(">= %.0f", r4MinWorst30dBal), Pass: sc.Worst30dBalance >= r4MinWorst30dBal},
		{Name: "freq lose half bankroll", Value: f3(sc.FreqLoseHalfBankroll), Threshold: fmt.Sprintf("<= %.2f", r4MaxFreqLoseHalf), Pass: sc.FreqLoseHalfBankroll <= r4MaxFreqLoseHalf},
	}}
	r4.Status = roundStatus(r4.Checks)

	cr.Rounds = []RoundResult{r1, r2, r3, r4}
	cr.PassedR1to4 = r1.Status == StatusPass && r2.Status == StatusPass && r3.Status == StatusPass && r4.Status == StatusPass
	return cr, nil
}

// verifyNoLookahead recomputes signals on history truncated at each signal
// bar's close and requires identical decisions (plus non-signal controls).
func (t *tournament) verifyNoLookahead(spec CandidateSpec, res *ReplayResult) (checked, mismatches int) {
	td := t.in.tf[spec.Timeframe]
	bars := td.feat.Bars
	idxByClose := make(map[int64]int, len(bars))
	for i, b := range bars {
		idxByClose[b.CloseTime.UnixMilli()] = i
	}
	var targets []int
	for _, tr := range res.Trades {
		if i, ok := idxByClose[tr.SignalTime.UnixMilli()]; ok {
			targets = append(targets, i)
		}
	}
	limit := t.cfg.LookaheadSamples
	if limit <= 0 {
		limit = 25
	}
	if len(targets) > limit {
		step := float64(len(targets)) / float64(limit)
		var s []int
		for k := 0; k < limit; k++ {
			s = append(s, targets[int(float64(k)*step)])
		}
		targets = s
	}
	// Non-signal control bars spread over the window.
	for k := 1; k <= 5; k++ {
		i := len(bars) * k / 6
		if i > 250 {
			targets = append(targets, i)
		}
	}
	for _, i := range targets {
		cut := bars[i].CloseTime.Add(time.Millisecond)
		trunc := t.in.hist.TruncateBefore(cut)
		tb := resampleAligned(trunc.Futures1h, tfDuration(spec.Timeframe))
		if len(tb) != i+1 {
			checked++
			mismatches++
			continue
		}
		tf := BuildFeatures(spec.Timeframe, tb, trunc)
		s1, ok1 := EntrySignal(spec.Entry, td.feat, i)
		s2, ok2 := EntrySignal(spec.Entry, tf, i)
		a1, v1 := FilterAllows(spec.Filter, td.feat, i, s1)
		a2, v2 := FilterAllows(spec.Filter, tf, i, s2)
		checked++
		if s1 != s2 || ok1 != ok2 || (ok1 && (a1 != a2 || v1 != v2)) {
			mismatches++
		}
	}
	return checked, mismatches
}

func (t *tournament) forwardRound(c *CandidateResult) RoundResult {
	r := RoundResult{Round: 5, Name: "Forward validation gate",
		Note: "Historical research edge and live Demo execution soak are separate. A 72h Demo execution soak validates plumbing (orders, stops, reconciliation) only, NOT profitable edge; edge needs >= 30 shadow trades with positive net expectancy and zero signal/replay parity mismatches."}
	switch {
	case c.Spec.Entry == EntryNoTrade:
		r.Status = StatusPass
		r.Note = "No trade needs no forward validation."
		return r
	case !c.PassedR1to4:
		r.Status = StatusFail
		r.Checks = []Check{{Name: "passed rounds 1-4", Value: "no", Threshold: "yes", Pass: false}}
		return r
	case !c.Selected:
		r.Status = StatusFail
		r.Checks = []Check{{Name: "frozen for shadow", Value: "no (outranked in its role)", Threshold: "top conservative growth per role", Pass: false}}
		return r
	case c.Holdout == nil || c.Holdout.Status != StatusPass:
		r.Status = StatusFail
		r.Checks = []Check{{Name: "untouched holdout confirmation", Value: "failed", Threshold: fmt.Sprintf(">= %d trades and net > 0", holdoutMinTrades), Pass: false}}
		return r
	}
	ev, ok := t.cfg.Forward[c.Spec.ID]
	if !ok || ev.CandidateHash != c.ParamsHash {
		r.Status = StatusPendingShadow
		r.Checks = []Check{{Name: "shadow evidence", Value: "none for frozen hash " + c.ParamsHash, Threshold: fmt.Sprintf(">= %d shadow trades", forwardMinTrades), Pass: false}}
		return r
	}
	r.Checks = []Check{
		{Name: "shadow trades", Value: fmt.Sprintf("%d", ev.ShadowTrades), Threshold: fmt.Sprintf(">= %d", forwardMinTrades), Pass: ev.ShadowTrades >= forwardMinTrades},
		{Name: "shadow net expectancy", Value: f2(ev.ShadowNetExpectancy), Threshold: "> 0", Pass: ev.ShadowNetExpectancy > 0},
		{Name: "signal/replay parity mismatches", Value: fmt.Sprintf("%d", ev.ParityMismatches), Threshold: "0", Pass: ev.ParityMismatches == 0},
	}
	if ev.ShadowTrades < forwardMinTrades {
		r.Status = StatusPendingShadow
		return r
	}
	r.Status = roundStatus(r.Checks)
	return r
}

func roundStatus(c []Check) string {
	for _, x := range c {
		if !x.Pass {
			return StatusFail
		}
	}
	return StatusPass
}

func noTradeResult(cfg TournamentConfig, w Window) CandidateResult {
	spec := NoTradeCandidate()
	start := cfg.Sizing.StartBalance
	sc := Scorecard{StartBalance: start, EvalDays: w.End.Sub(w.Start).Hours() / 24, Median30dBalance: start,
		P05EndingBalance: start, Worst30dBalance: start, EndingBalance: start, Disclaimer: ScorecardDisclaimer}
	trivial := func(n int, name string) RoundResult {
		return RoundResult{Round: n, Name: name, Status: StatusPass, Note: "zero-risk benchmark: no trades, no costs, balance stays $500"}
	}
	return CandidateResult{
		Spec: spec, ParamsHash: spec.Hash(), Scorecard: sc, Regimes: map[string]RegimeStat{},
		LedgerTotals: map[string]float64{}, SkippedSignals: map[string]int{}, PassedR1to4: true,
		Rounds: []RoundResult{trivial(1, "Research integrity"), trivial(2, "Profitability"), trivial(3, "Robustness"), trivial(4, "Capital protection ($500)")},
	}
}

func decide(results []CandidateResult, chal, bench int) Decision {
	d := Decision{Challenger: "none", Benchmark: "none"}
	if chal >= 0 {
		d.Challenger = results[chal].Spec.ID
	}
	if bench >= 0 {
		d.Benchmark = results[bench].Spec.ID
	}
	best := -1
	for _, i := range []int{chal, bench} {
		if i < 0 {
			continue
		}
		c := results[i]
		if c.Holdout == nil || c.Holdout.Status != StatusPass || c.ForwardGate == StatusFail {
			continue
		}
		if best < 0 || c.Scorecard.ConservativeGrowth30dPct > results[best].Scorecard.ConservativeGrowth30dPct {
			best = i
		}
	}
	if best < 0 || results[best].Scorecard.ConservativeGrowth30dPct <= 0 {
		d.Winner = NoTradeCandidate().ID
		d.FundingRecommendation = FundDoNotFund
		switch {
		case chal < 0 && bench < 0:
			d.Rationale = "No candidate passed knockout rounds 1-4 on in-sample walk-forward data; No trade wins by default."
		default:
			d.Rationale = "Frozen candidate(s) did not confirm on the untouched holdout (evaluated once, no re-selection) or had no positive conservative growth; No trade wins."
		}
		return d
	}
	d.Winner = results[best].Spec.ID
	if results[best].ForwardGate == StatusPass {
		d.FundingRecommendation = FundSmallLive
		d.Rationale = "Passed rounds 1-4, holdout confirmation and forward shadow gate. Mainnet trading stays disabled; any funding requires an explicit operator decision."
	} else {
		d.FundingRecommendation = FundShadowOnly
		d.Rationale = "Passed rounds 1-4 and holdout confirmation; forward gate is PENDING_SHADOW. Run Demo/shadow only, no capital."
	}
	return d
}

func f2(v float64) string { return fmt.Sprintf("%.2f", v) }
func f3(v float64) string { return fmt.Sprintf("%.3f", v) }

func executionAssumptions() []string {
	return []string{
		"Signals use closed bars only; entries fill at the next bar's open (last price) with slippage + half-spread.",
		"Stops/take-profits/liquidations trigger on the MARK price candle range (live stops use workingType=MARK_PRICE); fills are market orders on last price, clamped to the last-price candle; gaps fill at the open.",
		"If stop and take-profit are both touched in one candle, the stop fills first.",
		"Isolated-margin liquidation price uses the first-bracket maintenance margin rate.",
		"Funding is charged from actual Binance funding events at their real timestamps (variable interval), priced at the funding-time mark price.",
		"Taker commission on both sides at actual fill notional; slippage/spread embedded in fill prices and reported separately.",
		"Quantity is rounded down to the lot step; setups whose minimum notional exceeds the risk budget or leverage cap are skipped, never rounded up.",
		"Thin-liquidity penalty multiplies slippage+spread when bar quote volume < 50% of its trailing 24-bar median.",
		"Stressed regime: 1.5x fees, 5bp slippage, 2bp half-spread, deterministic 10% skipped and 20% partial (60%) fills.",
	}
}

func protocolText(cfg TournamentConfig) []string {
	return []string{
		fmt.Sprintf("Chronological split: in-sample first %.0f%%, untouched holdout final %.0f%% (day-aligned).", (1-cfg.HoldoutFrac)*100, cfg.HoldoutFrac*100),
		"In-sample research sees a truncated copy of every series (klines, mark, spot, funding, OI) ending strictly before the holdout start.",
		fmt.Sprintf("Walk-forward: %d chronological folds after a %d-day warm-up; folds %s choose fixed-TP vs trend exit for the squeeze candidates.", cfg.Folds, tournamentWarmDays, foldRange(1, cfg.SelectionFolds)),
		fmt.Sprintf("Folds %s (fresh relative to exit selection) test single-factor ablations one at a time; at most one filter is kept and only if mean post-cost return per trade improves.", foldRange(cfg.SelectionFolds+1, cfg.Folds)),
		"Every distinct variant evaluated counts toward N for the Deflated Sharpe Ratio.",
		"Knockout rounds 1-4 and the $500 scorecard use in-sample walk-forward trades; ranking is by conservative expected compound growth.",
		"At most one challenger and one benchmark are frozen; only they are evaluated once on the untouched holdout, with no feedback into selection or parameters. A holdout failure is not replaced by the next candidate.",
		"If nothing survives, No trade wins and the recommendation is DO_NOT_FUND.",
	}
}

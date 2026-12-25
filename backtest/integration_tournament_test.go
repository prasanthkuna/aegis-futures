//go:build integration

package backtest

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"encore.app/model"
)

// These tests replay REAL Binance USD-M history (data.binance.vision archive,
// cached on disk after the first run). Nothing is mocked or synthesised.

const integrationHistoryDays = 420

var (
	realHistOnce sync.Once
	realHist     *MarketHistory
	realHistErr  error
)

func integrationArchive(t *testing.T) *ArchiveStore {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodHead, archiveBase+"/futures/um/monthly/fundingRate/BTCUSDT/BTCUSDT-fundingRate-2025-01.zip", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Skipf("data.binance.vision unreachable: %v", err)
	}
	resp.Body.Close()
	dir := os.Getenv("AEGIS_ARCHIVE_CACHE")
	if dir == "" {
		dir = filepath.Join("cache", "archive")
	}
	return NewArchiveStore(dir)
}

func realBTCHistory(t *testing.T) *MarketHistory {
	t.Helper()
	store := integrationArchive(t)
	realHistOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		end := time.Now().UTC().Truncate(24 * time.Hour)
		realHist, realHistErr = store.FetchMarketHistory(ctx, HistoryOptions{
			Symbol: "BTCUSDT", Start: end.Add(-integrationHistoryDays * 24 * time.Hour), End: end,
			IncludeSpot: true, IncludeOI: true,
		})
	})
	if realHistErr != nil {
		t.Fatalf("real BTCUSDT history: %v", realHistErr)
	}
	return realHist
}

func fastTournamentConfig() TournamentConfig {
	cfg := DefaultTournamentConfig()
	cfg.BootstrapB = 1000
	cfg.LookaheadSamples = 12
	return cfg
}

// TestTournamentHoldoutIsolationRealData proves holdout bars cannot influence
// selection: the holdout segment of real history is replaced with a
// time-reversed, re-scaled copy (and funding flipped) and every in-sample
// selection artefact must be bit-for-bit identical.
func TestTournamentHoldoutIsolationRealData(t *testing.T) {
	hist := realBTCHistory(t)
	ctx := context.Background()
	rep, audit, err := RunTournament(ctx, hist, fastTournamentConfig())
	if err != nil {
		t.Fatal(err)
	}
	hs := rep.Holdout.Start
	if !rep.Integrity.InSampleMaxDataTime.Before(hs) || !rep.Integrity.InSampleIsolated {
		t.Fatalf("in-sample data reaches %s, holdout starts %s", rep.Integrity.InSampleMaxDataTime, hs)
	}
	if rep.Integrity.LookaheadChecked == 0 || rep.Integrity.LookaheadMismatches != 0 {
		t.Fatalf("lookahead recomputation: %d checked, %d mismatches", rep.Integrity.LookaheadChecked, rep.Integrity.LookaheadMismatches)
	}
	for id, trades := range audit.InSample {
		for _, tr := range trades {
			if !tr.ExitTime.Before(hs) || !tr.SignalTime.Before(hs) {
				t.Fatalf("%s in-sample trade touches holdout: signal %s exit %s", id, tr.SignalTime, tr.ExitTime)
			}
		}
	}
	selected := 0
	for _, c := range rep.Candidates {
		if c.Holdout != nil {
			if !c.Selected || !c.Holdout.HashMatches || !c.Holdout.EvaluatedOnce {
				t.Fatalf("holdout evaluated for non-frozen or re-parameterised candidate %s", c.Spec.ID)
			}
			selected++
		}
	}
	if rep.Integrity.HoldoutEvaluations != selected || selected > 2 {
		t.Fatalf("holdout evaluations %d, frozen selections %d", rep.Integrity.HoldoutEvaluations, selected)
	}
	for id, trades := range audit.Holdout {
		for _, tr := range trades {
			if tr.SignalTime.Before(hs) {
				t.Fatalf("%s holdout trade signalled before holdout: %s", id, tr.SignalTime)
			}
		}
	}

	poisoned := poisonHoldout(hist, hs)
	rep2, _, err := RunTournament(ctx, poisoned, fastTournamentConfig())
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Holdout.Start != hs {
		t.Fatalf("holdout start moved: %s vs %s", rep2.Holdout.Start, hs)
	}
	if !reflect.DeepEqual(rep.Variants, rep2.Variants) {
		t.Fatalf("variant evaluations changed when only holdout data changed")
	}
	if !reflect.DeepEqual(rep.ExitTests, rep2.ExitTests) || !reflect.DeepEqual(rep.Ablations, rep2.Ablations) {
		t.Fatalf("exit/ablation selection changed when only holdout data changed")
	}
	if rep.VariantsTested != rep2.VariantsTested || rep.VariantsTested != len(rep.Variants) {
		t.Fatalf("N mismatch: %d vs %d (variants %d)", rep.VariantsTested, rep2.VariantsTested, len(rep.Variants))
	}
	if rep.Decision.Challenger != rep2.Decision.Challenger || rep.Decision.Benchmark != rep2.Decision.Benchmark {
		t.Fatalf("frozen selection changed: %+v vs %+v", rep.Decision, rep2.Decision)
	}
	byID := map[string]CandidateResult{}
	for _, c := range rep2.Candidates {
		byID[c.Spec.ID] = c
	}
	for _, c := range rep.Candidates {
		c2, ok := byID[c.Spec.ID]
		if !ok {
			t.Fatalf("candidate %s missing after holdout poisoning", c.Spec.ID)
		}
		if c.ParamsHash != c2.ParamsHash || !reflect.DeepEqual(c.Scorecard, c2.Scorecard) {
			t.Fatalf("%s in-sample scorecard changed when only holdout data changed", c.Spec.ID)
		}
		for r := 0; r < 4; r++ {
			if !reflect.DeepEqual(c.Rounds[r], c2.Rounds[r]) {
				t.Fatalf("%s round %d changed when only holdout data changed", c.Spec.ID, r+1)
			}
		}
	}
	t.Logf("decision=%s funding=%s N=%d lookahead=%d/%d", rep.Decision.Winner, rep.Decision.FundingRecommendation,
		rep.VariantsTested, rep.Integrity.LookaheadChecked-rep.Integrity.LookaheadMismatches, rep.Integrity.LookaheadChecked)
}

// poisonHoldout reverses and rescales every holdout series so any leak would show.
func poisonHoldout(h *MarketHistory, hs time.Time) *MarketHistory {
	p := *h
	poisonBars := func(src []Bar) []Bar {
		out := append([]Bar(nil), src...)
		k := sort.Search(len(out), func(i int) bool { return !out[i].OpenTime.Before(hs) })
		seg := out[k:]
		rev := make([]Bar, len(seg))
		for i := range seg {
			r := seg[len(seg)-1-i]
			r.OpenTime, r.CloseTime = seg[i].OpenTime, seg[i].CloseTime
			r.Open, r.High, r.Low, r.Close = r.Open*1.37, r.High*1.37, r.Low*1.37, r.Close*1.37
			r.Volume, r.QuoteVol, r.TakerBuyVol = r.Volume*3, r.QuoteVol*3, r.QuoteVol*3-r.TakerBuyVol*3
			rev[i] = r
		}
		copy(seg, rev)
		return out
	}
	p.Futures1h = poisonBars(h.Futures1h)
	p.Mark1h = poisonBars(h.Mark1h)
	p.Spot1h = poisonBars(h.Spot1h)
	p.Funding = append([]FundingEvent(nil), h.Funding...)
	for i := range p.Funding {
		if !p.Funding[i].Time.Before(hs) {
			p.Funding[i].Rate = -p.Funding[i].Rate * 5
		}
	}
	p.OI = append([]OIPoint(nil), h.OI...)
	for i := range p.OI {
		if !p.OI[i].Time.Before(hs) {
			p.OI[i].OpenInterest *= 0.5
		}
	}
	return &p
}

// TestReplayEventTimeLedgerRealData checks the cashflow ledger against the
// real archive: every funding cashflow sits at an actual Binance funding
// timestamp inside the holding window, fees match fill notional, and the
// ledger reconciles to each trade's net PnL and the ending balance.
func TestReplayEventTimeLedgerRealData(t *testing.T) {
	hist := realBTCHistory(t)
	data := prepareTournamentData(hist, time.Time{})
	fundingAt := map[int64]FundingEvent{}
	for _, ev := range hist.Funding {
		fundingAt[ev.Time.UnixMilli()] = ev
	}
	offGrid := 0
	for _, ev := range hist.Funding {
		if ev.Time.UnixMilli()%(8*3600*1000) != 0 {
			offGrid++
		}
	}
	t.Logf("%d real funding events, %d not on an exact 8h millisecond grid", len(hist.Funding), offGrid)

	spec := DefaultBTCSpec()
	sizing := DefaultSizing()
	from := hist.Start.Add(tournamentWarmDays * 24 * time.Hour)
	specs := []CandidateSpec{}
	for _, b := range BaseCandidates() {
		if b.Exit.Kind == "" {
			specs = append(specs, b.WithExit(squeezeFixedExit, ExitFixedTP), b.WithExit(squeezeTrendExit, ExitTrendChannel))
		} else {
			specs = append(specs, b)
		}
	}
	totalFunding := 0
	for _, regime := range []ExecRegime{BaselineRegime(0), StressedRegime(0)} {
		for _, cs := range specs {
			td := data.tf[cs.Timeframe]
			in := ReplayInput{Spec: cs, Feat: td.feat, Mark: td.mark, Funding: hist.Funding,
				SignalFrom: from, SignalTo: hist.End, Instrument: spec, Sizing: sizing, Exec: regime}
			res, err := Replay(in)
			if err != nil {
				t.Fatal(err)
			}
			again, err := Replay(in)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(res.Trades, again.Trades) || !reflect.DeepEqual(res.Ledger, again.Ledger) {
				t.Fatalf("%s/%s replay is not deterministic", cs.ID, regime.Name)
			}
			if len(res.Trades) == 0 {
				t.Fatalf("%s/%s produced no trades on real data", cs.ID, regime.Name)
			}
			byTrade := map[int][]CashflowEvent{}
			var ledgerSum float64
			for _, ev := range res.Ledger {
				byTrade[ev.TradeID] = append(byTrade[ev.TradeID], ev)
				ledgerSum += ev.Amount
			}
			if d := math.Abs(res.StartBalance + ledgerSum - res.EndBalance); d > 1e-6 {
				t.Fatalf("%s ledger does not reconcile to ending balance (diff %.9f)", cs.ID, d)
			}
			markIdx := map[int64]int{}
			for i, b := range td.feat.Bars {
				markIdx[b.CloseTime.UnixMilli()] = i
			}
			for _, tr := range res.Trades {
				evs := byTrade[tr.TradeID]
				var sum float64
				funding := 0
				for _, ev := range evs {
					sum += ev.Amount
					switch ev.Kind {
					case CFEntryFee:
						if !ev.Time.Equal(tr.EntryTime) || math.Abs(-ev.Amount-tr.EntryFill*tr.Qty*regime.TakerFeeRate) > 1e-9 {
							t.Fatalf("%s trade %d entry fee event wrong: %+v", cs.ID, tr.TradeID, ev)
						}
					case CFExitFee, CFRealizedPnL, CFLiqFee:
						if !ev.Time.Equal(tr.ExitTime) {
							t.Fatalf("%s trade %d exit event at %s, exit %s", cs.ID, tr.TradeID, ev.Time, tr.ExitTime)
						}
					case CFFunding:
						funding++
						real, ok := fundingAt[ev.Time.UnixMilli()]
						if !ok {
							t.Fatalf("%s funding cashflow at %s is not a real Binance funding timestamp", cs.ID, ev.Time)
						}
						if !ev.Time.After(tr.EntryTime) || ev.Time.After(tr.ExitTime) {
							t.Fatalf("%s funding %s outside holding window %s..%s", cs.ID, ev.Time, tr.EntryTime, tr.ExitTime)
						}
						want := tr.Qty * real.MarkPrice * real.Rate
						if tr.Side == model.SideLong {
							want = -want
						}
						if real.MarkPrice <= 0 || math.Abs(ev.Amount-want) > 1e-9 || ev.Rate != real.Rate {
							t.Fatalf("%s funding amount %.8f != qty*mark*rate %.8f", cs.ID, ev.Amount, want)
						}
					}
				}
				expectEvents := 0
				for _, ev := range hist.Funding {
					if ev.Time.After(tr.EntryTime) && !ev.Time.After(tr.ExitTime) {
						expectEvents++
					}
				}
				if funding != expectEvents || tr.FundingEvents != expectEvents {
					t.Fatalf("%s trade %d charged %d funding events, archive has %d in window", cs.ID, tr.TradeID, funding, expectEvents)
				}
				totalFunding += funding
				if math.Abs(sum-tr.NetPnL) > 1e-6 {
					t.Fatalf("%s trade %d ledger sum %.6f != net %.6f", cs.ID, tr.TradeID, sum, tr.NetPnL)
				}
				if tr.Notional < spec.MinNotional-1e-9 || math.Abs(tr.Qty/spec.StepSize-math.Round(tr.Qty/spec.StepSize)) > 1e-6 {
					t.Fatalf("%s trade %d qty %.6f notional %.2f violates filters", cs.ID, tr.TradeID, tr.Qty, tr.Notional)
				}
				if risk := tr.Qty * math.Abs(tr.EntryFill-tr.StopPrice); risk > tr.EquityAtEntry*sizing.RiskFrac+1e-6 {
					t.Fatalf("%s trade %d risk %.4f exceeds budget %.4f (rounded up)", cs.ID, tr.TradeID, risk, tr.EquityAtEntry*sizing.RiskFrac)
				}
				if !tr.EntryTime.After(tr.SignalTime) {
					t.Fatalf("%s trade %d filled at %s before signal close %s", cs.ID, tr.TradeID, tr.EntryTime, tr.SignalTime)
				}
				if i, ok := markIdx[tr.ExitTime.UnixMilli()]; ok && (tr.ExitReason == "stop" || tr.ExitReason == "trail_stop") {
					m := td.mark[i]
					if (tr.Side == model.SideLong && m.Low > tr.ExitTrigger) || (tr.Side == model.SideShort && m.High < tr.ExitTrigger) {
						t.Fatalf("%s trade %d stop at %.2f but mark candle %.2f-%.2f never reached it", cs.ID, tr.TradeID, tr.ExitTrigger, m.Low, m.High)
					}
				}
			}
			if regime.Name == "stressed" && countSkips(res.Skipped, "stress_skipped_fill") == 0 {
				t.Fatalf("%s stressed regime skipped no fills", cs.ID)
			}
		}
	}
	if totalFunding == 0 {
		t.Fatal("no funding events were charged across all real replays")
	}
}

// TestS4SignalParityRealData: the tournament's precomputed S4 squeeze signal
// equals the production S4_SQUEEZE_LIBERAL function bar-for-bar on real data.
func TestS4SignalParityRealData(t *testing.T) {
	hist := realBTCHistory(t)
	bars := hist.Futures1h
	if len(bars) > 2000 {
		bars = bars[len(bars)-2000:]
	}
	f := BuildFeatures(TF1h, bars, nil)
	signals := 0
	for i := range bars {
		s1, ok1 := S4_SQUEEZE_LIBERAL(bars, i)
		s2, ok2 := EntrySignal(EntryS4Squeeze, f, i)
		if s1 != s2 || ok1 != ok2 {
			t.Fatalf("bar %s: production S4 (%v,%v) != replay S4 (%v,%v)", bars[i].OpenTime, s1, ok1, s2, ok2)
		}
		if ok1 {
			signals++
		}
	}
	if signals == 0 {
		t.Fatal("no S4 signals on 2000 real 1h bars")
	}
	t.Logf("%d/%d bars matched, %d S4 signals", len(bars), len(bars), signals)
}

// TestTournamentScorecardContractRealData checks the published scorecard
// fields and the decision rule on a real run.
func TestTournamentScorecardContractRealData(t *testing.T) {
	hist := realBTCHistory(t)
	rep, _, err := RunTournament(context.Background(), hist, fastTournamentConfig())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var generic struct {
		Candidates []struct {
			Scorecard map[string]any `json:"scorecard"`
			Rounds    []RoundResult  `json:"rounds"`
			Gate      string         `json:"forward_gate"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatal(err)
	}
	fields := []string{"median_30d_balance", "freq_reach_1000_before_250", "freq_lose_half_bankroll", "worst_drawdown_pct",
		"p05_ending_balance", "trade_count", "net_profit_per_trade", "avg_winner", "avg_loser", "expectancy_ci_low",
		"expectancy_ci_high", "deflated_sharpe", "disclaimer", "conservative_growth_30d_pct"}
	if len(generic.Candidates) != 5 {
		t.Fatalf("want 4 candidates + No trade, got %d", len(generic.Candidates))
	}
	for _, c := range generic.Candidates {
		for _, f := range fields {
			if _, ok := c.Scorecard[f]; !ok {
				t.Fatalf("scorecard missing %s", f)
			}
		}
		if len(c.Rounds) != 5 {
			t.Fatalf("want 5 knockout rounds, got %d", len(c.Rounds))
		}
		switch c.Gate {
		case StatusPass, StatusFail, StatusPendingShadow:
		default:
			t.Fatalf("bad forward gate %q", c.Gate)
		}
	}
	for i := 1; i < len(rep.Candidates); i++ {
		if rep.Candidates[i].Scorecard.ConservativeGrowth30dPct > rep.Candidates[i-1].Scorecard.ConservativeGrowth30dPct {
			t.Fatal("candidates not ranked by conservative growth")
		}
	}
	anyPassed := false
	for _, c := range rep.Candidates {
		if c.PassedR1to4 && c.Spec.Entry != EntryNoTrade {
			anyPassed = true
		}
	}
	if !anyPassed && (rep.Decision.Winner != NoTradeCandidate().ID || rep.Decision.FundingRecommendation != FundDoNotFund) {
		t.Fatalf("nothing passed rounds 1-4 but decision is %+v", rep.Decision)
	}
	if rep.Decision.FundingRecommendation == FundSmallLive {
		t.Fatal("historical run without forward evidence must never recommend funding")
	}
}

//go:build integration

package backtest

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// TestProFactoryHoldoutIsolationRealData replays the pro factory on real
// Binance 5m klines with real funding events, then replaces every holdout bar
// with poisoned prices. Selection (smoke, dedupe, WFA, stress, frozen top-N)
// must be identical, proving no holdout bar reaches ranking.
func TestProFactoryHoldoutIsolationRealData(t *testing.T) {
	store := integrationArchive(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	const days = 90
	end := time.Now().UTC().Truncate(24 * time.Hour).AddDate(0, 0, -2)
	start := end.Add(-days * 24 * time.Hour)
	symbols := []string{"BTCUSDT", "ETHUSDT", "SOLUSDT", "BNBUSDT", "XRPUSDT"}
	all := map[string][]Bar{}
	funding := map[string][]FundingEvent{}
	for _, sym := range symbols {
		bars, err := store.LoadKlines(ctx, "futures/um", "klines", sym, "5m", start, end)
		if err != nil {
			t.Fatalf("%s 5m klines: %v", sym, err)
		}
		all[sym] = bars
		ev, err := store.LoadFunding(ctx, sym, start, end)
		if err != nil {
			t.Fatalf("%s funding: %v", sym, err)
		}
		mark, err := store.LoadKlines(ctx, "futures/um", "markPriceKlines", sym, "1h", start, end)
		if err != nil {
			t.Fatalf("%s mark klines: %v", sym, err)
		}
		h := &MarketHistory{Funding: ev, Mark1h: mark}
		h.fillFundingMarks()
		funding[sym] = h.Funding
	}
	if err := LoadPublicCosts(BaselineRegime(0).TakerFeeRate, funding); err != nil {
		t.Fatal(err)
	}
	ds, err := DatasetFromBars(all, nil, days)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(NewDataStore(t.TempDir()))
	rep, err := RunProFactoryOnDataset(ctx, r, ds, 5)
	if err != nil {
		t.Fatal(err)
	}
	holdStart, _ := HoldoutWindow(ds.Timeline, proHoldoutFrac)
	if rep.HoldoutStart != holdStart || rep.InSampleBars >= rep.DatasetBars {
		t.Fatalf("holdout split wrong: start %s in-sample %d of %d bars", rep.HoldoutStart, rep.InSampleBars, rep.DatasetBars)
	}
	if rep.VariantsTested != len(GenerateLeanGrid(days)) {
		t.Fatalf("DSR N=%d, want every grid variant %d", rep.VariantsTested, len(GenerateLeanGrid(days)))
	}
	if rep.HoldoutEvaluations != len(rep.Candidates) {
		t.Fatalf("holdout evaluated %d times for %d frozen candidates", rep.HoldoutEvaluations, len(rep.Candidates))
	}
	for _, f := range rep.Folds {
		if f.TestEnd.After(holdStart) {
			t.Fatalf("WFA fold %d ends %s inside holdout %s", f.Index, f.TestEnd, holdStart)
		}
	}
	traded := 0
	for _, v := range rep.Variants {
		if v.Err != "" {
			t.Fatalf("variant %s failed: %s", v.Name, v.Err)
		}
		traded += v.Trades
	}
	if len(rep.Variants) != rep.VariantsTested || traded == 0 {
		t.Fatalf("variants %d (N=%d) with %d in-sample trades on real data", len(rep.Variants), rep.VariantsTested, traded)
	}
	for _, c := range rep.Candidates {
		for _, tr := range c.Result.Trades {
			if !tr.EntryTime.Before(holdStart) || tr.ExitTime.After(holdStart) {
				t.Fatalf("selection trade %s %s..%s touches holdout %s", c.Config.Name, tr.EntryTime, tr.ExitTime, holdStart)
			}
		}
	}

	poisoned := map[string][]Bar{}
	for sym, bars := range all {
		cp := append([]Bar(nil), bars...)
		for i := range cp {
			if !cp[i].CloseTime.Before(holdStart) {
				k := len(cp) - 1 - (i - len(cp)/2)
				if k < 0 || k >= len(cp) {
					k = i
				}
				src := bars[k]
				cp[i].Open, cp[i].High, cp[i].Low, cp[i].Close = src.Open*0.61, src.High*0.61, src.Low*0.61, src.Close*0.61
				cp[i].QuoteVol, cp[i].TakerBuyVol = src.QuoteVol*4, src.TakerBuyVol
			}
		}
		poisoned[sym] = cp
	}
	ds2, err := DatasetFromBars(poisoned, nil, days)
	if err != nil {
		t.Fatal(err)
	}
	rep2, err := RunProFactoryOnDataset(ctx, r, ds2, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rep.Variants, rep2.Variants) {
		t.Fatalf("in-sample grid results changed with holdout-only poisoning")
	}
	if rep.SmokePassed != rep2.SmokePassed || rep.DedupedCount != rep2.DedupedCount ||
		rep.WFASurvivors != rep2.WFASurvivors || rep.StressPassed != rep2.StressPassed ||
		len(rep.Candidates) != len(rep2.Candidates) {
		t.Fatalf("selection funnel changed with holdout-only poisoning: %+v vs %+v", funnel(rep), funnel(rep2))
	}
	for i := range rep.Candidates {
		a, b := rep.Candidates[i], rep2.Candidates[i]
		if a.Config.Name != b.Config.Name || a.FrozenHash != b.FrozenHash || a.DSR != b.DSR ||
			a.StressNetPnL != b.StressNetPnL || !reflect.DeepEqual(a.WFAFoldPnL, b.WFAFoldPnL) {
			t.Fatalf("frozen candidate %d changed with holdout-only poisoning: %s vs %s", i, a.Config.Name, b.Config.Name)
		}
	}
	t.Logf("%d variants, %d in-sample trades identical under holdout poisoning", len(rep.Variants), traded)
	t.Log(FormatProFactoryReport(rep))
}

func funnel(r *ProFactoryReport) []int {
	return []int{r.SmokePassed, r.DedupedCount, r.WFASurvivors, r.StressPassed, len(r.Candidates)}
}

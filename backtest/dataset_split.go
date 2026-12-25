package backtest

import (
	"fmt"
	"time"
)

// TruncateDataset returns a copy holding only bars (and context points) that
// closed strictly before cut. Selection code must only ever see this view.
func TruncateDataset(ds *Dataset, cut time.Time) (*Dataset, error) {
	if ds == nil {
		return nil, fmt.Errorf("nil dataset")
	}
	all := make(map[string][]Bar, len(ds.All))
	for sym, bars := range ds.All {
		kept := append([]Bar(nil), barsBefore(bars, cut)...)
		if len(kept) > warmupBars {
			all[sym] = kept
		}
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("no bars before %s", cut)
	}
	cutMs := cut.UnixMilli()
	ctx := make(map[string]ContextSeries, len(ds.Context))
	for sym, series := range ds.Context {
		if _, ok := all[sym]; !ok {
			continue
		}
		cs := make(ContextSeries, len(series))
		for ts, p := range series {
			if ts < cutMs {
				cs[ts] = p
			}
		}
		ctx[sym] = cs
	}
	return DatasetFromBars(all, ctx, ds.Days)
}

// DatasetFromBars builds a Dataset (timeline, index maps, 70% OOS marker) from bars.
func DatasetFromBars(all map[string][]Bar, ctx map[string]ContextSeries, days int) (*Dataset, error) {
	timeline := BuildTimeline(all)
	if len(timeline) <= warmupBars+10 {
		return nil, fmt.Errorf("timeline too short (%d bars)", len(timeline))
	}
	if ctx == nil {
		ctx = map[string]ContextSeries{}
	}
	return &Dataset{
		All: all, Context: ctx, Timeline: timeline, IdxMaps: IndexMap(all),
		OOSStart: timeline[int(float64(len(timeline))*0.7)],
		Days:     days,
	}, nil
}

// MaxBarTime is the latest bar close time in the dataset.
func (ds *Dataset) MaxBarTime() time.Time {
	var m time.Time
	for _, bars := range ds.All {
		if n := len(bars); n > 0 && bars[n-1].CloseTime.After(m) {
			m = bars[n-1].CloseTime
		}
	}
	return m
}

package backtest

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"encore.app/binanceex"
)

// Public, unauthenticated Binance historical data sources.
//
// data.binance.vision is Binance's official bulk archive (monthly/daily zips of
// klines, mark-price klines, funding rates and OI metrics). The REST bases are
// only used for the still-open month that the archive has not published yet.
const (
	archiveBase = "https://data.binance.vision/data"
)

var defaultPublicRESTBases = []string{"https://fapi.binance.com", "https://www.binance.com"}

var errArchiveMissing = errors.New("archive file not published")

// FundingEvent is one settled Binance funding payment at its real timestamp.
type FundingEvent struct {
	Time          time.Time `json:"time"`
	Rate          float64   `json:"rate"`
	IntervalHours int       `json:"interval_hours,omitempty"`
	MarkPrice     float64   `json:"mark_price,omitempty"`
}

// OIPoint is one 5m open-interest snapshot from the futures metrics archive.
type OIPoint struct {
	Time         time.Time `json:"time"`
	OpenInterest float64   `json:"open_interest"`
	OIValue      float64   `json:"oi_value"`
}

// DataQuality records coverage so a report can never silently run on holes.
type DataQuality struct {
	FuturesBars          int      `json:"futures_bars"`
	MarkBars             int      `json:"mark_bars"`
	MarkBarsMissing      int      `json:"mark_bars_missing"`
	SpotBars             int      `json:"spot_bars"`
	FundingEvents        int      `json:"funding_events"`
	FundingMarkFallbacks int      `json:"funding_mark_fallbacks"`
	OIPoints             int      `json:"oi_points"`
	MissingDays          []string `json:"missing_days,omitempty"`
	TruncatedEndNote     string   `json:"truncated_end_note,omitempty"`
}

// MarketHistory is the full real-data bundle a replay needs for one symbol.
type MarketHistory struct {
	Symbol    string            `json:"symbol"`
	Start     time.Time         `json:"start"`
	End       time.Time         `json:"end"`
	Futures1h []Bar             `json:"-"`
	Mark1h    []Bar             `json:"-"`
	Spot1h    []Bar             `json:"-"`
	Funding   []FundingEvent    `json:"-"`
	OI        []OIPoint         `json:"-"`
	Sources   map[string]string `json:"sources"`
	Quality   DataQuality       `json:"quality"`
}

// HistoryOptions selects what FetchMarketHistory downloads.
type HistoryOptions struct {
	Symbol      string
	Start, End  time.Time
	IncludeSpot bool
	IncludeOI   bool
	RESTBases   []string
}

// ArchiveStore downloads and caches Binance public archive files on disk.
type ArchiveStore struct {
	CacheDir string
	Client   *http.Client
	Logf     func(format string, args ...any)
}

func NewArchiveStore(cacheDir string) *ArchiveStore {
	if cacheDir == "" {
		cacheDir = filepath.Join(ResolveCacheDir(), "archive")
	}
	return &ArchiveStore{CacheDir: cacheDir, Client: &http.Client{Timeout: 90 * time.Second}}
}

func (a *ArchiveStore) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

// FetchMarketHistory loads 1h futures/mark/spot klines, actual funding events
// and 5m OI for [Start, End). End is clamped to the last fully closed UTC day.
func (a *ArchiveStore) FetchMarketHistory(ctx context.Context, opt HistoryOptions) (*MarketHistory, error) {
	if opt.Symbol == "" {
		opt.Symbol = "BTCUSDT"
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	if opt.End.IsZero() || opt.End.After(today) {
		opt.End = today
	}
	opt.Start = opt.Start.UTC().Truncate(24 * time.Hour)
	if !opt.Start.Before(opt.End) {
		return nil, fmt.Errorf("empty history window %s..%s", opt.Start, opt.End)
	}
	if len(opt.RESTBases) == 0 {
		opt.RESTBases = defaultPublicRESTBases
	}
	h := &MarketHistory{Symbol: opt.Symbol, Start: opt.Start, End: opt.End, Sources: map[string]string{}}

	var err error
	if h.Futures1h, err = a.loadKlines(ctx, "futures/um", "klines", opt.Symbol, opt.Start, opt.End, &h.Quality); err != nil {
		return nil, fmt.Errorf("futures klines: %w", err)
	}
	h.Sources["futures_klines_1h"] = archiveBase + "/futures/um/{monthly,daily}/klines/" + opt.Symbol + "/1h"
	if h.Mark1h, err = a.loadKlines(ctx, "futures/um", "markPriceKlines", opt.Symbol, opt.Start, opt.End, &h.Quality); err != nil {
		return nil, fmt.Errorf("mark price klines: %w", err)
	}
	h.Sources["mark_price_klines_1h"] = archiveBase + "/futures/um/{monthly,daily}/markPriceKlines/" + opt.Symbol + "/1h"
	funding, src, err := a.loadFunding(ctx, opt)
	if err != nil {
		return nil, fmt.Errorf("funding: %w", err)
	}
	h.Funding = funding
	h.Sources["funding_events"] = src
	if opt.IncludeSpot {
		spot, serr := a.loadKlines(ctx, "spot", "klines", opt.Symbol, opt.Start, opt.End, &h.Quality)
		if serr == nil && len(spot) > 0 {
			h.Spot1h = spot
			h.Sources["spot_klines_1h"] = archiveBase + "/spot/{monthly,daily}/klines/" + opt.Symbol + "/1h"
		} else {
			h.Sources["spot_klines_1h"] = fmt.Sprintf("unavailable: %v", serr)
		}
	}
	if opt.IncludeOI {
		oi, oerr := a.loadOIMetrics(ctx, opt.Symbol, opt.Start, opt.End, &h.Quality)
		if oerr == nil && len(oi) > 0 {
			h.OI = oi
			h.Sources["open_interest_5m"] = archiveBase + "/futures/um/daily/metrics/" + opt.Symbol
		} else {
			h.Sources["open_interest_5m"] = fmt.Sprintf("unavailable: %v", oerr)
		}
	}

	// Never replay past the last real funding settlement: missing funding would
	// silently understate holding costs.
	if len(h.Funding) > 0 {
		last := h.Funding[len(h.Funding)-1].Time
		interval := time.Duration(maxInt(h.Funding[len(h.Funding)-1].IntervalHours, 1)) * time.Hour
		limit := last.Add(interval).Truncate(time.Hour)
		if limit.Before(h.End) {
			h.Quality.TruncatedEndNote = fmt.Sprintf("end truncated from %s to %s (last published funding event %s)",
				h.End.Format(time.RFC3339), limit.Format(time.RFC3339), last.Format(time.RFC3339))
			h.End = limit
		}
	}
	h.applyEnd()
	h.fillFundingMarks()
	h.Quality.FuturesBars = len(h.Futures1h)
	h.Quality.MarkBars = len(h.Mark1h)
	h.Quality.SpotBars = len(h.Spot1h)
	h.Quality.FundingEvents = len(h.Funding)
	h.Quality.OIPoints = len(h.OI)
	if len(h.Futures1h) < 24*60 {
		return nil, fmt.Errorf("only %d 1h futures bars loaded; need at least 60 days", len(h.Futures1h))
	}
	return h, nil
}

func (h *MarketHistory) applyEnd() {
	h.Futures1h = barsBefore(h.Futures1h, h.End)
	h.Mark1h = barsBefore(h.Mark1h, h.End)
	h.Spot1h = barsBefore(h.Spot1h, h.End)
	h.Funding = fundingBefore(h.Funding, h.End)
	h.OI = oiBefore(h.OI, h.End)
}

// fillFundingMarks prices each funding event at the mark price of its own
// timestamp (open of the 1h mark candle containing it) when the archive row
// does not carry one. If that mark candle is missing from the archive, the
// last-price candle open of the same hour is used and counted.
func (h *MarketHistory) fillFundingMarks() {
	markIdx := make(map[int64]int, len(h.Mark1h))
	for i, b := range h.Mark1h {
		markIdx[b.OpenTime.UnixMilli()] = i
	}
	lastIdx := make(map[int64]int, len(h.Futures1h))
	for i, b := range h.Futures1h {
		lastIdx[b.OpenTime.UnixMilli()] = i
	}
	for i := range h.Funding {
		if h.Funding[i].MarkPrice > 0 {
			continue
		}
		hour := h.Funding[i].Time.Truncate(time.Hour).UnixMilli()
		if j, ok := markIdx[hour]; ok {
			h.Funding[i].MarkPrice = h.Mark1h[j].Open
		} else if j, ok := lastIdx[hour]; ok {
			h.Funding[i].MarkPrice = h.Futures1h[j].Open
			h.Quality.FundingMarkFallbacks++
		}
	}
}

// TruncateBefore returns a deep-enough copy containing only data strictly
// before cut. In-sample research only ever sees this view.
func (h *MarketHistory) TruncateBefore(cut time.Time) *MarketHistory {
	out := &MarketHistory{
		Symbol: h.Symbol, Start: h.Start, End: cut, Sources: h.Sources, Quality: h.Quality,
		Futures1h: append([]Bar(nil), barsBefore(h.Futures1h, cut)...),
		Mark1h:    append([]Bar(nil), barsBefore(h.Mark1h, cut)...),
		Spot1h:    append([]Bar(nil), barsBefore(h.Spot1h, cut)...),
		Funding:   append([]FundingEvent(nil), fundingBefore(h.Funding, cut)...),
		OI:        append([]OIPoint(nil), oiBefore(h.OI, cut)...),
	}
	return out
}

// MaxDataTime is the latest timestamp of any series in the bundle.
func (h *MarketHistory) MaxDataTime() time.Time {
	var m time.Time
	upd := func(t time.Time) {
		if t.After(m) {
			m = t
		}
	}
	if n := len(h.Futures1h); n > 0 {
		upd(h.Futures1h[n-1].CloseTime)
	}
	if n := len(h.Mark1h); n > 0 {
		upd(h.Mark1h[n-1].CloseTime)
	}
	if n := len(h.Spot1h); n > 0 {
		upd(h.Spot1h[n-1].CloseTime)
	}
	if n := len(h.Funding); n > 0 {
		upd(h.Funding[n-1].Time)
	}
	if n := len(h.OI); n > 0 {
		upd(h.OI[n-1].Time)
	}
	return m
}

func barsBefore(bars []Bar, cut time.Time) []Bar {
	n := sort.Search(len(bars), func(i int) bool { return !bars[i].CloseTime.Before(cut) })
	return bars[:n]
}

func fundingBefore(ev []FundingEvent, cut time.Time) []FundingEvent {
	n := sort.Search(len(ev), func(i int) bool { return !ev[i].Time.Before(cut) })
	return ev[:n]
}

func oiBefore(p []OIPoint, cut time.Time) []OIPoint {
	n := sort.Search(len(p), func(i int) bool { return !p[i].Time.Before(cut) })
	return p[:n]
}

// periods splits [start,end) into whole archive months and trailing days.
func archivePeriods(start, end time.Time) (months []time.Time, days []time.Time) {
	curMonth := time.Date(end.Year(), end.Month(), 1, 0, 0, 0, 0, time.UTC)
	m := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	for m.Before(curMonth) {
		months = append(months, m)
		m = m.AddDate(0, 1, 0)
	}
	for d := curMonth; d.Before(end); d = d.AddDate(0, 0, 1) {
		if !d.Before(start) {
			days = append(days, d)
		}
	}
	return months, days
}

// LoadKlines loads archived klines of any interval ("5m", "1h", ...) for
// market "futures/um" or "spot"; kind is "klines" or "markPriceKlines".
func (a *ArchiveStore) LoadKlines(ctx context.Context, market, kind, symbol, interval string, start, end time.Time) ([]Bar, error) {
	return a.loadKlinesInterval(ctx, market, kind, symbol, interval, start, end, nil)
}

// LoadFunding loads actual funding events for [start, end).
func (a *ArchiveStore) LoadFunding(ctx context.Context, symbol string, start, end time.Time) ([]FundingEvent, error) {
	ev, _, err := a.loadFunding(ctx, HistoryOptions{Symbol: symbol, Start: start, End: end, RESTBases: defaultPublicRESTBases})
	return ev, err
}

func (a *ArchiveStore) loadKlines(ctx context.Context, market, kind, symbol string, start, end time.Time, q *DataQuality) ([]Bar, error) {
	return a.loadKlinesInterval(ctx, market, kind, symbol, "1h", start, end, q)
}

func (a *ArchiveStore) loadKlinesInterval(ctx context.Context, market, kind, symbol, interval string, start, end time.Time, q *DataQuality) ([]Bar, error) {
	months, days := archivePeriods(start, end)
	var paths []string
	for _, m := range months {
		paths = append(paths, fmt.Sprintf("%s/monthly/%s/%s/%s/%s-%s-%s.zip", market, kind, symbol, interval, symbol, interval, m.Format("2006-01")))
	}
	for _, d := range days {
		paths = append(paths, fmt.Sprintf("%s/daily/%s/%s/%s/%s-%s-%s.zip", market, kind, symbol, interval, symbol, interval, d.Format("2006-01-02")))
	}
	rowsByPath, err := a.fetchMany(ctx, paths, 6)
	if err != nil {
		return nil, err
	}
	var bars []Bar
	for i, p := range paths {
		rows := rowsByPath[i]
		if rows == nil {
			if q != nil && strings.Contains(p, "/daily/") {
				q.MissingDays = append(q.MissingDays, market+"/"+kind+":"+filepath.Base(p))
			}
			continue
		}
		for _, r := range rows {
			if b, ok := parseArchiveKline(r); ok {
				bars = append(bars, b)
			}
		}
	}
	bars = dedupeSortBars(bars)
	out := bars[:0]
	for _, b := range bars {
		if !b.OpenTime.Before(start) && b.CloseTime.Before(end) {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no %s %s bars for %s", market, kind, symbol)
	}
	return out, nil
}

func (a *ArchiveStore) loadFunding(ctx context.Context, opt HistoryOptions) ([]FundingEvent, string, error) {
	months, _ := archivePeriods(opt.Start, opt.End)
	var paths []string
	for _, m := range months {
		paths = append(paths, fmt.Sprintf("futures/um/monthly/fundingRate/%s/%s-fundingRate-%s.zip", opt.Symbol, opt.Symbol, m.Format("2006-01")))
	}
	rowsByPath, err := a.fetchMany(ctx, paths, 6)
	if err != nil {
		return nil, "", err
	}
	var events []FundingEvent
	for _, rows := range rowsByPath {
		for _, r := range rows {
			if len(r) < 3 {
				continue
			}
			ms, err := strconv.ParseInt(strings.TrimSpace(r[0]), 10, 64)
			if err != nil {
				continue
			}
			hours, _ := strconv.Atoi(strings.TrimSpace(r[1]))
			rate, err := strconv.ParseFloat(strings.TrimSpace(r[2]), 64)
			if err != nil {
				continue
			}
			events = append(events, FundingEvent{Time: time.UnixMilli(ms).UTC(), Rate: rate, IntervalHours: hours})
		}
	}
	src := archiveBase + "/futures/um/monthly/fundingRate/" + opt.Symbol
	var restFrom time.Time
	if len(events) > 0 {
		restFrom = events[len(events)-1].Time.Add(time.Millisecond)
	} else {
		restFrom = opt.Start
	}
	if restFrom.Before(opt.End) {
		rest, base, rerr := a.fetchFundingREST(ctx, opt.RESTBases, opt.Symbol, restFrom, opt.End)
		if rerr == nil {
			events = append(events, rest...)
			src += " + " + base + "/fapi/v1/fundingRate (current month)"
		} else {
			a.logf("funding REST unavailable (%v); report end will be truncated to last archived funding event", rerr)
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].Time.Before(events[j].Time) })
	dedup := events[:0]
	for _, e := range events {
		if n := len(dedup); n > 0 && dedup[n-1].Time.Sub(e.Time).Abs() < time.Minute {
			continue
		}
		if e.Time.Before(opt.Start) || !e.Time.Before(opt.End) {
			continue
		}
		dedup = append(dedup, e)
	}
	if len(dedup) == 0 {
		return nil, src, fmt.Errorf("no funding events for %s", opt.Symbol)
	}
	// Infer the interval from real timestamps where the REST rows lack it.
	for i := range dedup {
		if dedup[i].IntervalHours == 0 && i > 0 {
			dedup[i].IntervalHours = int(dedup[i].Time.Sub(dedup[i-1].Time).Round(time.Hour).Hours())
		}
	}
	return dedup, src, nil
}

func (a *ArchiveStore) fetchFundingREST(ctx context.Context, bases []string, symbol string, start, end time.Time) ([]FundingEvent, string, error) {
	var lastErr error
	for _, base := range bases {
		var out []FundingEvent
		cursor := start.UnixMilli()
		ok := true
		for cursor < end.UnixMilli() {
			u := fmt.Sprintf("%s/fapi/v1/fundingRate?symbol=%s&startTime=%d&endTime=%d&limit=1000", base, symbol, cursor, end.UnixMilli())
			body, err := a.get(ctx, u)
			if err != nil {
				lastErr = err
				ok = false
				break
			}
			var rows []binanceex.FundingRate
			if err := json.Unmarshal(body, &rows); err != nil {
				lastErr = err
				ok = false
				break
			}
			if len(rows) == 0 {
				break
			}
			for _, r := range rows {
				out = append(out, FundingEvent{
					Time: time.UnixMilli(r.FundingTime).UTC(), Rate: binanceex.ParseFloat(r.FundingRate),
					MarkPrice: binanceex.ParseFloat(r.MarkPrice),
				})
			}
			next := rows[len(rows)-1].FundingTime + 1
			if next <= cursor || len(rows) < 1000 {
				break
			}
			cursor = next
		}
		if ok {
			return out, base, nil
		}
	}
	return nil, "", lastErr
}

func (a *ArchiveStore) loadOIMetrics(ctx context.Context, symbol string, start, end time.Time, q *DataQuality) ([]OIPoint, error) {
	var paths []string
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		paths = append(paths, fmt.Sprintf("futures/um/daily/metrics/%s/%s-metrics-%s.zip", symbol, symbol, d.Format("2006-01-02")))
	}
	rowsByPath, err := a.fetchMany(ctx, paths, 12)
	if err != nil {
		return nil, err
	}
	var pts []OIPoint
	for i, rows := range rowsByPath {
		if rows == nil {
			if q != nil {
				q.MissingDays = append(q.MissingDays, "metrics:"+filepath.Base(paths[i]))
			}
			continue
		}
		for _, r := range rows {
			if len(r) < 4 {
				continue
			}
			ts, err := time.Parse("2006-01-02 15:04:05", strings.TrimSpace(r[0]))
			if err != nil {
				continue
			}
			oi, err1 := strconv.ParseFloat(strings.TrimSpace(r[2]), 64)
			val, _ := strconv.ParseFloat(strings.TrimSpace(r[3]), 64)
			if err1 != nil || oi <= 0 {
				continue
			}
			pts = append(pts, OIPoint{Time: ts.UTC(), OpenInterest: oi, OIValue: val})
		}
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].Time.Before(pts[j].Time) })
	return pts, nil
}

// fetchMany downloads archive paths with bounded concurrency. A nil entry
// means the file is not published (404); any other error aborts.
func (a *ArchiveStore) fetchMany(ctx context.Context, paths []string, workers int) ([][][]string, error) {
	out := make([][][]string, len(paths))
	errs := make([]error, len(paths))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, p := range paths {
		wg.Add(1)
		go func(i int, p string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			rows, err := a.fetchCSV(ctx, p)
			if errors.Is(err, errArchiveMissing) {
				return
			}
			out[i], errs[i] = rows, err
		}(i, p)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (a *ArchiveStore) fetchCSV(ctx context.Context, path string) ([][]string, error) {
	cachePath := filepath.Join(a.CacheDir, strings.TrimSuffix(path, ".zip")+".csv")
	if raw, err := os.ReadFile(cachePath); err == nil {
		return parseCSV(raw)
	}
	body, err := a.get(ctx, archiveBase+"/"+path)
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(zr.File) == 0 {
		return nil, fmt.Errorf("%s: empty zip", path)
	}
	f, err := zr.File[0].Open()
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err == nil {
		_ = os.WriteFile(cachePath, raw, 0o644)
	}
	return parseCSV(raw)
}

func (a *ArchiveStore) get(ctx context.Context, u string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		resp, err := a.Client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		switch {
		case resp.StatusCode == http.StatusOK:
			return body, nil
		case resp.StatusCode == http.StatusNotFound:
			return nil, errArchiveMissing
		case resp.StatusCode == 451 || resp.StatusCode == 403:
			return nil, fmt.Errorf("GET %s: HTTP %d (restricted location)", u, resp.StatusCode)
		default:
			lastErr = fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
		}
	}
	return nil, lastErr
}

func parseCSV(raw []byte) ([][]string, error) {
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 && len(rows[0]) > 0 {
		if _, err := strconv.ParseFloat(strings.TrimSpace(rows[0][0]), 64); err != nil {
			if _, terr := time.Parse("2006-01-02 15:04:05", strings.TrimSpace(rows[0][0])); terr != nil {
				rows = rows[1:]
			}
		}
	}
	return rows, nil
}

// parseArchiveKline handles both millisecond and (spot, 2025+) microsecond timestamps.
func parseArchiveKline(r []string) (Bar, bool) {
	if len(r) < 11 {
		return Bar{}, false
	}
	openT, err1 := strconv.ParseInt(strings.TrimSpace(r[0]), 10, 64)
	closeT, err2 := strconv.ParseInt(strings.TrimSpace(r[6]), 10, 64)
	if err1 != nil || err2 != nil {
		return Bar{}, false
	}
	if openT > 1e14 {
		openT /= 1000
		closeT /= 1000
	}
	f := func(s string) float64 { v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64); return v }
	b := Bar{
		OpenTime: time.UnixMilli(openT).UTC(), CloseTime: time.UnixMilli(closeT).UTC(),
		Open: f(r[1]), High: f(r[2]), Low: f(r[3]), Close: f(r[4]),
		Volume: f(r[5]), QuoteVol: f(r[7]), TakerBuyVol: f(r[10]),
	}
	if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 {
		return Bar{}, false
	}
	return b, true
}

func dedupeSortBars(bars []Bar) []Bar {
	sort.Slice(bars, func(i, j int) bool { return bars[i].OpenTime.Before(bars[j].OpenTime) })
	out := bars[:0]
	for _, b := range bars {
		if n := len(out); n > 0 && out[n-1].OpenTime.Equal(b.OpenTime) {
			continue
		}
		out = append(out, b)
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Command tournament runs the holdout-clean Aegis strategy tournament on real
// public Binance USD-M history and writes JSON + Markdown scorecards.
//
//	go run ./cmd/tournament -symbol BTCUSDT -days 730 -out backtest/reports
//
// It never places orders. ADL metadata is read only from the Demo/testnet
// account when BINANCE_TESTNET_API_KEY/SECRET are set.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"encore.app/backtest"
	"encore.app/binanceex"
)

func main() {
	symbol := flag.String("symbol", "BTCUSDT", "USD-M perpetual symbol")
	days := flag.Int("days", 730, "history length in days (ending at the last closed UTC day)")
	out := flag.String("out", "backtest/reports", "output directory for JSON/Markdown reports")
	cache := flag.String("cache", "", "archive cache directory (default backtest/cache/archive)")
	takerFee := flag.Float64("taker-fee", 0.0005, "baseline taker commission per side (Binance VIP0 USD-M = 0.0005)")
	holdout := flag.Float64("holdout", 0.15, "untouched holdout fraction (final share of history)")
	folds := flag.Int("folds", 5, "in-sample walk-forward folds")
	selFolds := flag.Int("selection-folds", 3, "folds used for exit selection; the rest test ablations")
	boot := flag.Int("bootstrap", 5000, "block-bootstrap resamples")
	noSpot := flag.Bool("no-spot", false, "skip spot klines (disables spot-demand ablation)")
	noOI := flag.Bool("no-oi", false, "skip OI metrics (squeeze+flow candidate then never trades)")
	forward := flag.String("forward", "", "optional JSON file: map candidate id -> forward shadow evidence")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()

	store := backtest.NewArchiveStore(*cache)
	store.Logf = log.Printf
	end := time.Now().UTC().Truncate(24 * time.Hour)
	start := end.Add(-time.Duration(*days) * 24 * time.Hour)
	log.Printf("fetching %s %s → %s from data.binance.vision (+ public REST for the open month)",
		*symbol, start.Format("2006-01-02"), end.Format("2006-01-02"))
	hist, err := store.FetchMarketHistory(ctx, backtest.HistoryOptions{
		Symbol: *symbol, Start: start, End: end, IncludeSpot: !*noSpot, IncludeOI: !*noOI,
	})
	if err != nil {
		log.Fatalf("history: %v", err)
	}
	log.Printf("loaded %d futures bars, %d mark bars, %d spot bars, %d funding events, %d OI points",
		len(hist.Futures1h), len(hist.Mark1h), len(hist.Spot1h), len(hist.Funding), len(hist.OI))

	cfg := backtest.DefaultTournamentConfig()
	cfg.HoldoutFrac, cfg.Folds, cfg.SelectionFolds, cfg.BootstrapB = *holdout, *folds, *selFolds, *boot
	cfg.Baseline = backtest.BaselineRegime(*takerFee)
	cfg.Stressed = backtest.StressedRegime(*takerFee)
	cfg.Instrument = instrumentSpec(ctx, *symbol)
	cfg.Logf = log.Printf
	if *forward != "" {
		raw, err := os.ReadFile(*forward)
		if err != nil {
			log.Fatalf("forward evidence: %v", err)
		}
		if err := json.Unmarshal(raw, &cfg.Forward); err != nil {
			log.Fatalf("forward evidence: %v", err)
		}
	}

	rep, audit, err := backtest.RunTournament(ctx, hist, cfg)
	if err != nil {
		log.Fatalf("tournament: %v", err)
	}
	rep.ADL = adlInfo(ctx, *symbol)

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	base := filepath.Join(*out, fmt.Sprintf("tournament_%s", strings.ToLower(*symbol)))
	writeJSON(base+".json", rep)
	writeJSON(base+"_audit.json", audit)
	md := backtest.FormatTournamentMarkdown(rep)
	if err := os.WriteFile(base+".md", []byte(md), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Println(md)
	log.Printf("wrote %s.json, %s.md, %s_audit.json", base, base, base)
}

func writeJSON(path string, v any) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		log.Fatal(err)
	}
}

// instrumentSpec reads live public exchangeInfo filters, falling back to defaults.
func instrumentSpec(ctx context.Context, symbol string) backtest.InstrumentSpec {
	spec := backtest.DefaultBTCSpec()
	spec.Symbol = symbol
	client := &http.Client{Timeout: 20 * time.Second}
	for _, base := range []string{"https://fapi.binance.com", "https://www.binance.com"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/fapi/v1/exchangeInfo", nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		var info binanceex.ExchangeInfo
		if json.Unmarshal(body, &info) != nil {
			continue
		}
		for _, f := range binanceex.ParseSymbolFilters(&info) {
			if f.Symbol != symbol {
				continue
			}
			if v := binanceex.ParseFloat(f.MarketStep); v > 0 {
				spec.StepSize = v
			}
			if v := binanceex.ParseFloat(f.MarketMinQty); v > 0 {
				spec.MinQty = v
			}
			if v := binanceex.ParseFloat(f.MinNotional); v > 0 {
				spec.MinNotional = v
			}
			spec.Source = base + "/fapi/v1/exchangeInfo (live public filters)"
			return spec
		}
	}
	return spec
}

func adlInfo(ctx context.Context, symbol string) backtest.ADLInfo {
	key := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_KEY"))
	secret := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_SECRET"))
	info := backtest.ADLInfo{Note: "ADL quantile (/fapi/v1/adlQuantile) needs signed Demo credentials; unavailable in this run"}
	if key == "" || secret == "" {
		return info
	}
	c := binanceex.NewClientWithNetwork(key, secret, binanceex.ResolveNetwork(ctx, true))
	rows, err := c.ADLQuantile(ctx, symbol)
	if err != nil {
		info.Note = "adlQuantile unavailable: " + err.Error()
		return info
	}
	info.Available = true
	info.Note = "Demo account ADL quantiles (0 lowest .. 4 highest)"
	info.Quantiles = map[string]int{}
	for _, r := range rows {
		for side, q := range r.ADLQuantile {
			info.Quantiles[r.Symbol+":"+side] = q
			if q >= 3 {
				info.Warning = "high auto-deleveraging queue position"
			}
		}
	}
	return info
}

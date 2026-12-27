package engine

import (
	"context"
	"fmt"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/ledger"
)

// Proven Demo userTrade window from the attached 26 Dec 2026 exchange fills.
// Earlier income on 25 Dec is treated as separate test activity.
var demoProvenFillStart = time.Date(2026, 12, 26, 4, 14, 0, 0, time.UTC)

func (rt *Runtime) attributeProvenDemoTrades(ctx context.Context) error {
	if rt == nil || rt.Ledger == nil || rt.Binance == nil || !rt.Binance.HasCredentials() {
		return nil
	}
	if rt.Environment != "" && rt.Environment != "demo" {
		return nil
	}
	if rt.AccountKey == "" {
		return nil
	}
	rows, err := rt.Ledger.ListUnscopedClosedTrades(ctx, time.Now().UTC().Add(-30*24*time.Hour))
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return rt.Ledger.MarkUnmatchedUnscopedLegacy(ctx, demoProvenFillStart)
	}
	symbols := map[string]bool{}
	for _, row := range rows {
		if row.Symbol != "" {
			symbols[row.Symbol] = true
		}
	}
	startMs := demoProvenFillStart.Add(-time.Hour).UnixMilli()
	var fills []ledger.ExchangeFill
	for sym := range symbols {
		trades, err := rt.Binance.UserTradesSince(ctx, sym, 0, startMs)
		if err != nil {
			return fmt.Errorf("demo userTrades %s: %w", sym, err)
		}
		for _, tr := range trades {
			fills = append(fills, ledger.ExchangeFill{
				Symbol:  tr.Symbol,
				Side:    tr.Side,
				Qty:     binanceex.ParseFloat(tr.Qty),
				Price:   binanceex.ParseFloat(tr.Price),
				OrderID: tr.OrderID,
				Time:    time.UnixMilli(tr.Time).UTC(),
			})
		}
	}
	trips := ledger.ReconstructClosedRoundTrips(fills)
	for _, row := range rows {
		if row.ExitTime.Before(demoProvenFillStart) {
			continue
		}
		trip, ok := ledger.MatchRoundTrip(row, trips)
		if !ok {
			continue
		}
		if trip.EntryTime.Before(demoProvenFillStart) {
			continue
		}
		if err := rt.Ledger.AttributeClosedTrade(ctx, row.ID, "demo", rt.AccountKey); err != nil {
			return err
		}
		if err := rt.Ledger.SetClosedTradeCohortIfEmpty(ctx, row.ID, config.CohortForSymbol(row.Symbol)); err != nil {
			return err
		}
	}
	return rt.Ledger.MarkUnmatchedUnscopedLegacy(ctx, demoProvenFillStart)
}

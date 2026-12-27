//go:build integration

package engine

import (
	"context"
	"testing"
	"time"

	"encore.app/config"
	"encore.app/ledger"
	"encore.app/polar"
)

func TestPolarUniverseIsTradableOnDemoIncludingPEPE(t *testing.T) {
	c := publicTestnet(t)
	if len(config.PolarUniverse) != 20 {
		t.Fatalf("polar universe=%d", len(config.PolarUniverse))
	}
	for _, sym := range config.PolarUniverse {
		f, err := c.SymbolFilters(sym)
		if err != nil {
			t.Fatalf("%s not listed on demo: %v", sym, err)
		}
		if f.Status != "TRADING" {
			t.Fatalf("%s status=%s", sym, f.Status)
		}
	}
	if _, ok := config.PolarSymbol("PEPE"); !ok {
		t.Fatal("PEPE must map into the Polar universe")
	}
}

func TestPolarIngestPersistsDedupeAndSurvivesReload(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	store := ledger.NewSQL(ledger.SQLFromStdlib(db))
	ctx := context.Background()
	now := time.Now().UTC()
	post := polar.Post{
		ID: "engine-polar-" + now.Format("150405.000"), Author: "PolarBerAI", CreatedAt: now.Add(-10 * time.Minute),
		Text: "$SOL · 1H trade setup\n\nACTION STRATEGY: SHORT. ENTRY: $120.5. TAKE PROFIT: $110.0. STOP LOSS: $124.0.\n\nRef: POL-engine-" + now.Format("150405"),
	}
	first, err := polar.IngestBatch(ctx, store, []polar.Post{post}, "ingest", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].Status != "accepted" || first[0].Symbol != "SOLUSDT" {
		t.Fatalf("first ingest=%+v", first)
	}
	second, err := polar.IngestBatch(ctx, store, []polar.Post{post}, "ingest", now)
	if err != nil {
		t.Fatal(err)
	}
	if second[0].Reason != "duplicate_post" {
		t.Fatalf("reload dedupe failed: %+v", second)
	}
	next, err := store.NextAcceptedPolar(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if next == nil || next.Symbol != "SOLUSDT" || next.Side != "SHORT" {
		t.Fatalf("accepted signal missing after reload: %+v", next)
	}
	rt, err := store.LoadPolarRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rt.LastPostID != post.ID {
		t.Fatalf("last post=%s", rt.LastPostID)
	}
}

func TestPolarMainnetGateAndDemoDailyCapStayIntact(t *testing.T) {
	config.SetDemoNetwork(true)
	config.SetPolarMode(true)
	config.ApplyPolarLiveConfig()
	t.Cleanup(func() {
		config.SetDemoNetwork(false)
		config.SetPolarMode(false)
	})
	if !config.DemoDailyTradeCapRemoved(time.Date(2027, 1, 2, 23, 59, 59, 0, time.UTC)) {
		t.Fatal("demo daily cap exemption must remain through 2027-01-02 23:59:59 UTC")
	}
	if config.DemoDailyTradeCapRemoved(time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("demo daily cap exemption must end after the soak window")
	}
	config.SetDemoNetwork(false)
	if config.IsDemoNetwork() {
		t.Fatal("mainnet gate must stay closed unless demo network is set")
	}
}

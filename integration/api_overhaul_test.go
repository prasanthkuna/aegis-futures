//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestEncoreSummaryReportsDemoModeAndReconciliationBuckets(t *testing.T) {
	requireAPI(t)
	token := adminToken()
	resp, b := doJSON(t, http.MethodGet, "/dashboard/summary", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("summary %d %s", resp.StatusCode, string(b))
	}
	var sum struct {
		Mode                     string `json:"mode"`
		Testnet                  bool   `json:"testnet"`
		Env                      string `json:"env"`
		AllocatedStrategyCapital float64 `json:"allocatedStrategyCapital"`
		ExchangeWalletBalance    float64 `json:"exchangeWalletBalance"`
		Ledger                   struct {
			NetPnLAfterFees float64 `json:"netPnlAfterFees"`
			FeesPaid        float64 `json:"feesPaid"`
		} `json:"ledger"`
		Exchange struct {
			RealizedPnl float64 `json:"realizedPnl"`
		} `json:"exchange"`
		Reconciliation struct {
			NetPnl float64 `json:"netPnl"`
		} `json:"reconciliation"`
		OpenPnl       float64 `json:"openPnl"`
		UnrealizedPnl float64 `json:"unrealizedPnl"`
	}
	if err := json.Unmarshal(b, &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Testnet && sum.Mode != "demo" && sum.Mode != "paper" {
		t.Fatalf("testnet summary mode=%s want demo or paper: %s", sum.Mode, string(b))
	}
	if sum.Testnet && sum.Env != "demo" {
		t.Fatalf("testnet env=%s want demo", sum.Env)
	}
	if sum.AllocatedStrategyCapital <= 0 {
		t.Fatalf("allocated strategy capital missing: %s", string(b))
	}
	if sum.OpenPnl != sum.UnrealizedPnl {
		t.Fatalf("summary openPnl=%v unrealizedPnl=%v", sum.OpenPnl, sum.UnrealizedPnl)
	}

	resp, b = doJSON(t, http.MethodGet, "/position/live", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("position/live %d %s", resp.StatusCode, string(b))
	}
	var live struct {
		HasPosition bool `json:"hasPosition"`
		Position    struct {
			UnrealizedPnl float64 `json:"unrealizedPnl"`
		} `json:"position"`
	}
	if err := json.Unmarshal(b, &live); err != nil {
		t.Fatal(err)
	}
	if live.HasPosition && live.Position.UnrealizedPnl != sum.UnrealizedPnl {
		t.Fatalf("account and position unrealized disagree summary=%v position=%v", sum.UnrealizedPnl, live.Position.UnrealizedPnl)
	}
}

func TestEncoreConfigCurrentShowsActiveEngineLimits(t *testing.T) {
	requireAPI(t)
	token := adminToken()
	resp, b := doJSON(t, http.MethodGet, "/config/current", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("config/current %d %s", resp.StatusCode, string(b))
	}
	var cfg struct {
		MaxOpenPositions    int  `json:"maxOpenPositions"`
		MaxTradesPerDay     int  `json:"maxTradesPerDay"`
		DailyTradeCapActive bool `json:"dailyTradeCapActive"`
		Testnet             bool `json:"testnet"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.MaxOpenPositions != 1 {
		t.Fatalf("maxOpenPositions=%d want 1", cfg.MaxOpenPositions)
	}
	if cfg.Testnet && cfg.DailyTradeCapActive {
		t.Fatalf("demo soak window should report daily cap inactive: %s", string(b))
	}
	if cfg.Testnet && cfg.MaxTradesPerDay != 0 {
		t.Fatalf("demo effective maxTradesPerDay=%d want 0/uncapped", cfg.MaxTradesPerDay)
	}
}

func TestEncoreStrategyRadarTournamentAndAttribution(t *testing.T) {
	requireAPI(t)
	token := adminToken()
	resp, b := doJSON(t, http.MethodGet, "/strategy/radar", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("strategy/radar %d %s", resp.StatusCode, string(b))
	}
	var radar struct {
		Items []struct {
			Symbol    string `json:"symbol"`
			Playbook  string `json:"playbook"`
			Cohort    string `json:"cohort"`
			Readiness int    `json:"readiness"`
		} `json:"items"`
		UniverseSize int `json:"universeSize"`
	}
	if err := json.Unmarshal(b, &radar); err != nil {
		t.Fatal(err)
	}
	if radar.UniverseSize == 0 && len(radar.Items) == 0 {
		t.Fatalf("radar returned no rows: %s", string(b))
	}

	resp, b = doJSON(t, http.MethodGet, "/research/tournament", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("research/tournament %d %s", resp.StatusCode, string(b))
	}
	var tourney struct {
		Available  bool     `json:"available"`
		Candidates []string `json:"candidates"`
		Reason     string   `json:"reason"`
	}
	if err := json.Unmarshal(b, &tourney); err != nil {
		t.Fatal(err)
	}
	if len(tourney.Candidates) != 5 {
		t.Fatalf("tournament candidates=%v", tourney.Candidates)
	}
	if !tourney.Available && tourney.Reason == "" {
		t.Fatal("empty tournament response must explain the missing report")
	}

	resp, b = doJSON(t, http.MethodGet, "/dashboard/attribution", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("attribution %d %s", resp.StatusCode, string(b))
	}
	resp, b = doJSON(t, http.MethodGet, "/trades/closed?mode=paper", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("trades/closed paper %d %s", resp.StatusCode, string(b))
	}
	var trades struct {
		Trades []struct {
			Mode string `json:"mode"`
		} `json:"trades"`
	}
	if err := json.Unmarshal(b, &trades); err != nil {
		t.Fatal(err)
	}
	for _, tr := range trades.Trades {
		if tr.Mode != "" && tr.Mode != "paper" {
			t.Fatalf("paper trade history mixed mode=%s", tr.Mode)
		}
	}
}

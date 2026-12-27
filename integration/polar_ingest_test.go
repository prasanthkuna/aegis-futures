//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestPolarIngestRequiresAuthAndRecordsSampleDecisions(t *testing.T) {
	requireAPI(t)
	token := requireToken(t)

	resp, body := doJSON(t, http.MethodPost, "/signals/polar/ingest", "", `{"posts":[]}`)
	if resp.StatusCode != 401 && resp.StatusCode != 400 {
		t.Fatalf("unauthenticated ingest status=%d body=%s", resp.StatusCode, string(body))
	}

	now := time.Now().UTC()
	fresh := now.Add(-30 * time.Minute).Format(time.RFC3339)
	payload := map[string]any{
		"posts": []map[string]string{
			{
				"id": "polar-e2e-btc-short-" + now.Format("150405"),
				"author": "PolarBerAI",
				"createdAt": fresh,
				"text": "$BTC · 1H trade setup\n\nTrend continuation.\n\nACTION STRATEGY: SHORT. ENTRY: $49200.9. TAKE PROFIT: $44600.0 (TP -9.35%). STOP LOSS: $50800.0 (SL +3.25%). Reward/risk ≈2.88:1.\n\nThe mark triggers the order at or below $49200.9. The limit stays at $49200.9. The entry expires four hours after the decision.\n\nRef: POL-e2e-btc-" + now.Format("150405"),
			},
			{
				"id": "polar-e2e-jup-short-" + now.Format("150405"),
				"author": "PolarBerAI",
				"createdAt": fresh,
				"text": "🐦 The TICKER that is increasing mentions on X is $JUP\n\n🪙 JUP 1H Trade Setup.\n\n🧭 ACTION STRATEGY: SHORT with ENTRY at $0.1995, TAKE PROFIT at $0.1845 (−7.52%), and STOP LOSS at $0.2060 (+3.26%).\n\nRef: POL-e2e-jup-" + now.Format("150405"),
			},
			{
				"id": "polar-e2e-ray-long-" + now.Format("150405"),
				"author": "PolarBerAI",
				"createdAt": fresh,
				"text": "🪙 RAY 1H Trade Setup.\n\n🧭 ACTION STRATEGY: LONG with ENTRY at $1.3351, TAKE PROFIT at $1.4700 (+10.10%), and STOP LOSS at $1.2700 (−4.88%).\n\nRef: POL-e2e-ray-" + now.Format("150405"),
			},
			{
				"id": "polar-e2e-zec-long-" + now.Format("150405"),
				"author": "PolarBerAI",
				"createdAt": fresh,
				"text": "$ZEC · 1H trade setup\n\nACTION STRATEGY: LONG. ENTRY: $803.42. TAKE PROFIT: $842.00 (TP +4.80%). STOP LOSS: $784.50 (SL -2.35%).\n\nRef: POL-e2e-zec-" + now.Format("150405"),
			},
			{
				"id": "polar-e2e-pepe-short-" + now.Format("150405"),
				"author": "@PolarBerAI",
				"createdAt": fresh,
				"text": "$PEPE · 1H trade setup\n\nACTION STRATEGY: SHORT. ENTRY: $0.01234. TAKE PROFIT: $0.01100 (TP -10.86%). STOP LOSS: $0.01280 (SL +3.73%).\n\nRef: POL-e2e-pepe-" + now.Format("150405"),
			},
			{
				"id": "polar-e2e-stale-" + now.Format("150405"),
				"author": "PolarBerAI",
				"createdAt": now.Add(-5 * time.Hour).Format(time.RFC3339),
				"text": "$ETH · 1H trade setup\n\nACTION STRATEGY: SHORT. ENTRY: $3000. TAKE PROFIT: $2800. STOP LOSS: $3100.\n\nRef: POL-e2e-stale-" + now.Format("150405"),
			},
		},
	}
	raw, _ := json.Marshal(payload)
	resp, body = doJSON(t, http.MethodPost, "/signals/polar/ingest", token, string(raw))
	if resp.StatusCode != 200 {
		t.Fatalf("ingest %d %s", resp.StatusCode, string(body))
	}
	var out struct {
		OK       bool `json:"ok"`
		Accepted int  `json:"accepted"`
		Skipped  int  `json:"skipped"`
		Results  []struct {
			PostID string `json:"postId"`
			Status string `json:"status"`
			Reason string `json:"reason"`
			Symbol string `json:"symbol"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || len(out.Results) != 6 {
		t.Fatalf("unexpected ingest response: %s", string(body))
	}
	byID := map[string]struct{ Status, Reason, Symbol string }{}
	for _, r := range out.Results {
		byID[r.PostID] = struct{ Status, Reason, Symbol string }{r.Status, r.Reason, r.Symbol}
	}
	btc := byID["polar-e2e-btc-short-"+now.Format("150405")]
	if btc.Status != "accepted" || btc.Symbol != "BTCUSDT" {
		t.Fatalf("BTC short not accepted: %+v body=%s", btc, string(body))
	}
	jup := byID["polar-e2e-jup-short-"+now.Format("150405")]
	if jup.Status != "skipped" || jup.Reason != "coin_not_in_top20" {
		t.Fatalf("JUP should skip as other coin: %+v", jup)
	}
	ray := byID["polar-e2e-ray-long-"+now.Format("150405")]
	if ray.Status != "skipped" || ray.Reason != "long_signal" {
		t.Fatalf("RAY long should skip: %+v", ray)
	}
	zec := byID["polar-e2e-zec-long-"+now.Format("150405")]
	if zec.Status != "skipped" || zec.Reason != "long_signal" {
		t.Fatalf("ZEC long should skip: %+v", zec)
	}
	pepe := byID["polar-e2e-pepe-short-"+now.Format("150405")]
	if pepe.Status != "accepted" || pepe.Symbol != "1000PEPEUSDT" {
		t.Fatalf("PEPE must map to 1000PEPEUSDT: %+v", pepe)
	}
	stale := byID["polar-e2e-stale-"+now.Format("150405")]
	if stale.Status != "skipped" || stale.Reason != "stale_signal" {
		t.Fatalf("stale ETH should skip: %+v", stale)
	}

	resp, body = doJSON(t, http.MethodPost, "/signals/polar/ingest", token, string(raw))
	if resp.StatusCode != 200 {
		t.Fatalf("dedup ingest %d %s", resp.StatusCode, string(body))
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Results {
		if r.Reason != "duplicate_post" {
			t.Fatalf("expected duplicate_post, got %+v", r)
		}
	}

	resp, body = doJSON(t, http.MethodGet, "/signals/polar/feed", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("feed %d %s", resp.StatusCode, string(body))
	}
	var feed struct {
		LastPostID string `json:"lastPostId"`
		Posts      []struct {
			PostID string `json:"postId"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"posts"`
		Strategy     string `json:"strategy"`
		BacktestNote string `json:"backtestNote"`
	}
	if err := json.Unmarshal(body, &feed); err != nil {
		t.Fatal(err)
	}
	if feed.Strategy != "Polar Short" {
		t.Fatalf("strategy=%s", feed.Strategy)
	}
	if feed.BacktestNote == "" || feed.LastPostID == "" || len(feed.Posts) == 0 {
		t.Fatalf("feed missing health fields: %s", string(body))
	}

	resp, body = doJSON(t, http.MethodGet, "/status", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d %s", resp.StatusCode, string(body))
	}
	var st struct {
		TradingMode  string `json:"tradingMode"`
		UniverseSize int    `json:"universeSize"`
		Testnet      bool   `json:"testnet"`
	}
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	if st.TradingMode != "polar_short" {
		t.Fatalf("tradingMode=%s want polar_short", st.TradingMode)
	}
	if st.UniverseSize != 20 {
		t.Fatalf("universeSize=%d want 20", st.UniverseSize)
	}

	resp, body = doJSON(t, http.MethodPost, "/execute", token, `{"symbol":"BTCUSDT"}`)
	if resp.StatusCode == 200 {
		t.Fatalf("manual execute must not open Polar trades: %s", string(body))
	}
}

func TestPolarRadarListsTop20AndConfigStaysDemoLocked(t *testing.T) {
	requireAPI(t)
	token := requireToken(t)
	resp, body := doJSON(t, http.MethodGet, "/strategy/radar", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("radar %d %s", resp.StatusCode, string(body))
	}
	var radar struct {
		Items []struct {
			Symbol   string `json:"symbol"`
			Playbook string `json:"playbook"`
		} `json:"items"`
		UniverseSize int `json:"universeSize"`
	}
	if err := json.Unmarshal(body, &radar); err != nil {
		t.Fatal(err)
	}
	if radar.UniverseSize != 20 || len(radar.Items) != 20 {
		t.Fatalf("radar universe=%d items=%d body=%s", radar.UniverseSize, len(radar.Items), string(body))
	}
	foundPEPE := false
	for _, it := range radar.Items {
		if it.Playbook != "POLAR_SHORT" {
			t.Fatalf("playbook=%s", it.Playbook)
		}
		if it.Symbol == "1000PEPEUSDT" {
			foundPEPE = true
		}
	}
	if !foundPEPE {
		t.Fatal("radar missing 1000PEPEUSDT")
	}

	resp, body = doJSON(t, http.MethodGet, "/config/current", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("config %d %s", resp.StatusCode, string(body))
	}
	var cfg struct {
		TradingMode      string  `json:"tradingMode"`
		MaxLeverage      int     `json:"maxLeverage"`
		MaxOpenPositions int     `json:"maxOpenPositions"`
		ActiveCapitalUsd float64 `json:"activeCapitalUsd"`
		Testnet          bool    `json:"testnet"`
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.TradingMode != "polar_short" || cfg.MaxLeverage != 5 || cfg.MaxOpenPositions != 1 || cfg.ActiveCapitalUsd != 500 {
		t.Fatalf("polar config mismatch: %s", string(body))
	}
}

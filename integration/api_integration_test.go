//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func apiBase() string {
	if v := strings.TrimSpace(os.Getenv("AEGIS_API_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://127.0.0.1:4000"
}

func adminToken() string {
	if v := strings.TrimSpace(os.Getenv("AEGIS_ADMIN_TOKEN")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("AegisAdminToken"))
}

func apiUp() bool {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(apiBase() + "/status")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 500
}

func requireAPI(t *testing.T) {
	t.Helper()
	if apiUp() {
		return
	}
	if os.Getenv("AEGIS_REQUIRE_API") == "1" {
		t.Fatalf("Encore API not running at %s (start with encore run)", apiBase())
	}
	t.Skip("Encore API not running at " + apiBase() + " (start with encore run)")
}

func requireToken(t *testing.T) string {
	t.Helper()
	token := adminToken()
	if token == "" {
		t.Skip("set AEGIS_ADMIN_TOKEN to the same value as Encore secret AegisAdminToken")
	}
	return token
}

func doJSON(t *testing.T, method, path, token, body string) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = bytes.NewBufferString(body)
	}
	req, err := http.NewRequest(method, apiBase()+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Aegis-Admin-Token", token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, b
}

func TestEncoreAPIRejectsUnauthenticatedMutations(t *testing.T) {
	requireAPI(t)
	token := requireToken(t)

	paths := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/bot/pause", ""},
		{http.MethodPost, "/bot/start", ""},
		{http.MethodPost, "/bot/kill", ""},
		{http.MethodPost, "/execute", `{"symbol":"BTCUSDT"}`},
		{http.MethodPost, "/config/update", `{"maxLeverage":5}`},
		{http.MethodGet, "/account/health", ""},
	}
	for _, p := range paths {
		resp, b := doJSON(t, p.method, p.path, "", p.body)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s unauthenticated status=%d body=%s", p.method, p.path, resp.StatusCode, string(b))
		}
	}

	resp, b := doJSON(t, http.MethodPost, "/bot/pause", token, "")
	if resp.StatusCode >= 400 {
		t.Fatalf("authenticated pause failed: %d %s", resp.StatusCode, string(b))
	}
}

func TestEncoreExecutePaperModeIsolation(t *testing.T) {
	requireAPI(t)
	if os.Getenv("AEGIS_EXPECT_PAPER") != "1" {
		t.Skip("set AEGIS_EXPECT_PAPER=1 when the running API has AegisPaperMode=true")
	}
	token := requireToken(t)

	resp, b := doJSON(t, http.MethodGet, "/status", "", "")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d %s", resp.StatusCode, string(b))
	}
	var st struct {
		PaperMode      bool `json:"paperMode"`
		TradingEnabled bool `json:"tradingEnabled"`
	}
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	if !st.PaperMode {
		t.Fatalf("expected paperMode=true, status=%s", string(b))
	}

	// Flatten any leftover paper/live position before the isolated execute.
	_, _ = doJSON(t, http.MethodPost, "/bot/kill", token, "")
	_, _ = doJSON(t, http.MethodPost, "/bot/start", token, "")

	resp, b = doJSON(t, http.MethodPost, "/execute", token, `{"symbol":"BTCUSDT"}`)
	if resp.StatusCode >= 500 {
		t.Fatalf("paper execute server error %d %s", resp.StatusCode, string(b))
	}
	var out struct {
		OK      bool   `json:"ok"`
		Symbol  string `json:"symbol"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(b, &out)
	if resp.StatusCode == 200 {
		if !strings.Contains(strings.ToLower(out.Message), "paper") {
			t.Fatalf("paper execute must not report a live fill: %s", string(b))
		}
		resp, b = doJSON(t, http.MethodGet, "/position/live", "", "")
		if resp.StatusCode != 200 {
			t.Fatalf("position/live %d %s", resp.StatusCode, string(b))
		}
		var live struct {
			HasPosition bool `json:"hasPosition"`
			Position    struct {
				Paper    bool `json:"paper"`
				Leverage int  `json:"leverage"`
			} `json:"position"`
		}
		if err := json.Unmarshal(b, &live); err != nil {
			t.Fatal(err)
		}
		if !live.HasPosition || !live.Position.Paper {
			t.Fatalf("paper execute must open a paper position, got %s", string(b))
		}
		if live.Position.Leverage > 5 {
			t.Fatalf("paper leverage %d exceeds 5", live.Position.Leverage)
		}
	} else {
		t.Logf("paper execute status=%d body=%s", resp.StatusCode, string(b))
	}

	resp, b = doJSON(t, http.MethodPost, "/bot/kill", token, "")
	if resp.StatusCode >= 400 {
		t.Fatalf("paper kill failed: %d %s", resp.StatusCode, string(b))
	}
	resp, b = doJSON(t, http.MethodGet, "/position/live", "", "")
	var after struct {
		HasPosition bool `json:"hasPosition"`
	}
	_ = json.Unmarshal(b, &after)
	if after.HasPosition {
		t.Fatalf("paper kill left a position: %s", string(b))
	}
}

func TestEncoreConfigLockedProfile(t *testing.T) {
	requireAPI(t)
	resp, b := doJSON(t, http.MethodGet, "/config/current", "", "")
	if resp.StatusCode != 200 {
		t.Fatalf("config/current %d %s", resp.StatusCode, string(b))
	}
	var cfg struct {
		AccountCapitalUsd float64 `json:"accountCapitalUsd"`
		ActiveCapitalUsd  float64 `json:"activeCapitalUsd"`
		MaxLeverage       int     `json:"maxLeverage"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.MaxLeverage > 5 || cfg.MaxLeverage < 1 {
		t.Fatalf("maxLeverage=%d", cfg.MaxLeverage)
	}
	if cfg.ActiveCapitalUsd > 500 || cfg.AccountCapitalUsd > 500 {
		t.Fatalf("capital account=%v active=%v", cfg.AccountCapitalUsd, cfg.ActiveCapitalUsd)
	}
}

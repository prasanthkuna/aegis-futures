//go:build integration

package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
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

func postgresDSN() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	return "postgres://aegis:aegis@127.0.0.1:5432/aegis?sslmode=disable"
}

func apiUp() bool {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(apiBase() + "/status")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 500 || resp.StatusCode == 401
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
		{http.MethodGet, "/config/audit", ""},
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

func TestEncoreConfigAuditRedactsAuthHeaders(t *testing.T) {
	requireAPI(t)
	token := requireToken(t)
	resp, b := doJSON(t, http.MethodPost, "/config/update", token, `{"maxLeverage":5}`)
	if resp.StatusCode >= 400 {
		t.Fatalf("config update: %d %s", resp.StatusCode, string(b))
	}
	resp, b = doJSON(t, http.MethodGet, "/config/audit", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("config audit: %d %s", resp.StatusCode, string(b))
	}
	low := strings.ToLower(string(b))
	for _, leak := range []string{strings.ToLower(token), "authorization", "x-aegis-admin-token", "xaegisadmintoken", "bearer "} {
		if strings.Contains(low, leak) {
			t.Fatalf("audit payload leaked %q: %s", leak, string(b))
		}
	}
}

func TestEncoreExecutePaperModeIsolation(t *testing.T) {
	requireAPI(t)
	if os.Getenv("AEGIS_EXPECT_PAPER") != "1" {
		t.Skip("set AEGIS_EXPECT_PAPER=1 when the running API has AegisPaperMode=true")
	}
	token := requireToken(t)

	resp, b := doJSON(t, http.MethodGet, "/status", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d %s", resp.StatusCode, string(b))
	}
	var st struct {
		PaperMode            bool   `json:"paperMode"`
		TradingEnabled       bool   `json:"tradingEnabled"`
		LiveExecutionWired   bool   `json:"liveExecutionWired"`
		LiveOrderAttempts    uint64 `json:"liveOrderAttempts"`
		ADL                  struct {
			Available bool   `json:"available"`
			Reason    string `json:"reason"`
		} `json:"adl"`
	}
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	if !st.PaperMode {
		t.Fatalf("expected paperMode=true, status=%s", string(b))
	}
	if st.LiveExecutionWired {
		t.Fatal("paper mode wired a live execution client")
	}
	if st.ADL.Available || st.ADL.Reason == "" {
		t.Fatalf("paper mode must report ADL unavailable with a reason, status=%s", string(b))
	}

	_, _ = doJSON(t, http.MethodPost, "/bot/kill", token, "")
	_, _ = doJSON(t, http.MethodPost, "/bot/start", token, "")

	deadline := time.Now().Add(25 * time.Second)
	var lastBody []byte
	var lastCode int
	for time.Now().Before(deadline) {
		resp, b = doJSON(t, http.MethodPost, "/execute", token, `{"symbol":"BTCUSDT"}`)
		lastBody, lastCode = b, resp.StatusCode
		if resp.StatusCode == 200 {
			break
		}
		time.Sleep(1 * time.Second)
	}
	if lastCode != 200 {
		t.Fatalf("paper execute never succeeded: %d %s", lastCode, string(lastBody))
	}
	var out struct {
		OK      bool   `json:"ok"`
		Symbol  string `json:"symbol"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(lastBody, &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || !strings.Contains(strings.ToLower(out.Message), "paper") {
		t.Fatalf("paper execute must report a paper fill: %s", string(lastBody))
	}

	resp, b = doJSON(t, http.MethodGet, "/position/live", token, "")
	if resp.StatusCode != 200 {
		t.Fatalf("position/live %d %s", resp.StatusCode, string(b))
	}
	var live struct {
		HasPosition bool `json:"hasPosition"`
		Position    struct {
			Paper    bool    `json:"paper"`
			Leverage int     `json:"leverage"`
			Quantity float64 `json:"quantity"`
			Entry    float64 `json:"entryPrice"`
		} `json:"position"`
	}
	if err := json.Unmarshal(b, &live); err != nil {
		t.Fatal(err)
	}
	if !live.HasPosition || !live.Position.Paper || live.Position.Quantity <= 0 || live.Position.Entry <= 0 {
		t.Fatalf("paper execute must open a real simulated paper position, got %s", string(b))
	}

	db, err := sql.Open("pgx", postgresDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var openN int
	if err := db.QueryRow(`SELECT COUNT(*) FROM positions WHERE paper=true AND status IN ('open','unprotected','flattening')`).Scan(&openN); err != nil {
		t.Fatal(err)
	}
	if openN < 1 {
		t.Fatal("paper execute did not persist an open paper position in Postgres")
	}

	resp, b = doJSON(t, http.MethodGet, "/status", token, "")
	_ = json.Unmarshal(b, &st)
	if st.LiveOrderAttempts != 0 {
		t.Fatalf("paper execute attempted %d live order requests", st.LiveOrderAttempts)
	}

	resp, b = doJSON(t, http.MethodPost, "/bot/kill", token, "")
	if resp.StatusCode >= 400 {
		t.Fatalf("paper kill failed: %d %s", resp.StatusCode, string(b))
	}
	resp, b = doJSON(t, http.MethodGet, "/position/live", token, "")
	var after struct {
		HasPosition bool `json:"hasPosition"`
	}
	_ = json.Unmarshal(b, &after)
	if after.HasPosition {
		t.Fatalf("paper kill left a position: %s", string(b))
	}
	var stillOpen int
	if err := db.QueryRow(`SELECT COUNT(*) FROM positions WHERE paper=true AND status IN ('open','unprotected','flattening')`).Scan(&stillOpen); err != nil {
		t.Fatal(err)
	}
	if stillOpen != 0 {
		t.Fatal("paper close left an open Postgres position")
	}

	var closedStatus, reason string
	var exitPx, realized float64
	var closedAt time.Time
	if err := db.QueryRow(`
		SELECT status, COALESCE(exit_price,0), COALESCE(realized_pnl,0), COALESCE(exit_reason,''), closed_at
		FROM positions WHERE paper=true ORDER BY id DESC LIMIT 1
	`).Scan(&closedStatus, &exitPx, &realized, &reason, &closedAt); err != nil {
		t.Fatal(err)
	}
	if closedStatus != "closed" || exitPx <= 0 || closedAt.IsZero() {
		t.Fatalf("paper close not persisted status=%s exit=%v realized=%v reason=%s closed=%v",
			closedStatus, exitPx, realized, reason, closedAt)
	}

	restarted, err := sql.Open("pgx", postgresDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	var resurrected int
	if err := restarted.QueryRow(`SELECT COUNT(*) FROM positions WHERE paper=true AND status IN ('open','unprotected','flattening')`).Scan(&resurrected); err != nil {
		t.Fatal(err)
	}
	if resurrected != 0 {
		t.Fatal("restart query resurrected a closed paper position")
	}
}

func TestEncoreConfigLockedProfile(t *testing.T) {
	requireAPI(t)
	token := adminToken()
	resp, b := doJSON(t, http.MethodGet, "/config/current", token, "")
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

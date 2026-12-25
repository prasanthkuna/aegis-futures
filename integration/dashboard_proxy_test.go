//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dashboardBase() string {
	if v := strings.TrimSpace(os.Getenv("AEGIS_DASHBOARD_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://127.0.0.1:3456"
}

func dashboardUp() bool {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(dashboardBase() + "/api/auth/session")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return true
}

func startDashboard(t *testing.T) {
	t.Helper()
	if dashboardUp() {
		return
	}
	root, err := filepath.Abs(filepath.Join("..", "dashboard"))
	if err != nil {
		t.Fatal(err)
	}
	token := adminToken()
	if token == "" {
		token = "integration-admin-token"
	}
	password := strings.TrimSpace(os.Getenv("AEGIS_DASHBOARD_PASSWORD"))
	if password == "" {
		password = token
	}
	logFile, err := os.CreateTemp("", "aegis-dashboard-*.log")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("pnpm", "exec", "next", "dev", "-p", "3456")
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"AEGIS_API_BASE_URL="+apiBase(),
		"AEGIS_ADMIN_TOKEN="+token,
		"AEGIS_DASHBOARD_PASSWORD="+password,
		"AEGIS_OPERATOR_SECRET="+password,
		"NEXT_PUBLIC_API_BASE_URL="+apiBase(),
	)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("start next: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = logFile.Close()
		_ = os.Remove(logFile.Name())
	})
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if dashboardUp() {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("dashboard did not become ready")
}

func TestDashboardProxyRejectsUnauthenticatedMutations(t *testing.T) {
	startDashboard(t)
	origin := dashboardBase()

	req, err := http.NewRequest(http.MethodPost, origin+"/api/aegis/bot/pause", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated mutation status=%d body=%s", resp.StatusCode, string(body))
	}

	req, _ = http.NewRequest(http.MethodPost, origin+"/api/aegis/bot/kill", bytes.NewBufferString(`{}`))
	req.Header.Set("Origin", origin)
	req.Header.Set("Authorization", "Bearer stolen-browser-token")
	req.Header.Set("X-Aegis-Admin-Token", "stolen-browser-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("browser-supplied token mutation status=%d body=%s", resp.StatusCode, string(body))
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 15 * time.Second}
	password := strings.TrimSpace(os.Getenv("AEGIS_DASHBOARD_PASSWORD"))
	if password == "" {
		password = adminToken()
	}
	if password == "" {
		password = "integration-admin-token"
	}
	loginBody, _ := json.Marshal(map[string]string{"password": password})
	loginReq, _ := http.NewRequest(http.MethodPost, origin+"/api/auth/login", bytes.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("Origin", origin)
	loginResp, err := client.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	loginBytes, _ := io.ReadAll(loginResp.Body)
	loginResp.Body.Close()
	if loginResp.StatusCode != 200 {
		t.Fatalf("operator login failed: %d %s", loginResp.StatusCode, string(loginBytes))
	}

	mutReq, _ := http.NewRequest(http.MethodPost, origin+"/api/aegis/bot/pause", nil)
	mutReq.Header.Set("Origin", origin)
	mutResp, err := client.Do(mutReq)
	if err != nil {
		t.Fatal(err)
	}
	mutBytes, _ := io.ReadAll(mutResp.Body)
	mutResp.Body.Close()
	if mutResp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("authenticated operator mutation was rejected: %s", string(mutBytes))
	}
	requireAPI(t)
	if mutResp.StatusCode >= 400 {
		t.Fatalf("authenticated operator mutation failed: %d %s", mutResp.StatusCode, string(mutBytes))
	}
}

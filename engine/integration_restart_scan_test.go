//go:build integration

package engine

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/ledger"
	"encore.app/model"
)

type delayFailTransport struct {
	base  http.RoundTripper
	delay time.Duration
}

func (d delayFailTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	timer := time.NewTimer(d.delay)
	defer timer.Stop()
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-timer.C:
	}
	if d.base == nil {
		d.base = http.DefaultTransport
	}
	return d.base.RoundTrip(req)
}

func seedCoreSwingMarket(t *testing.T, rt *Runtime, c *binanceex.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, sym := range config.CoreSwingSymbols() {
		bt, err := c.BookTicker(ctx, sym)
		if err != nil {
			t.Fatalf("demo bookTicker %s: %v", sym, err)
		}
		rt.Hub.OnBookTicker(binanceex.BookTicker{
			Symbol: sym, BidPrice: binanceex.ParseFloat(bt.BidPrice), AskPrice: binanceex.ParseFloat(bt.AskPrice),
		})
		bars, err := c.FetchKlines5mHistory(ctx, sym, config.CoreSwing5mKeep)
		if err != nil {
			t.Fatalf("demo klines %s: %v", sym, err)
		}
		rt.Hub.SeedCandles5m(sym, bars)
	}
}

func TestRestartWithOpenDemoPositionKeepsScanningDuringSlowReads(t *testing.T) {
	db := openPG(t)
	defer db.Close()
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	config.SetPaperMode(false)
	config.SetDemoNetwork(true)
	config.SetCoreSwingMode(true, false)
	config.ApplyCoreSwingLiveConfig()
	t.Cleanup(func() {
		config.SetPaperMode(false)
		config.SetDemoNetwork(false)
		config.SetCoreSwingMode(false, false)
	})

	marketClient := publicTestnet(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	net := binanceex.ResolveNetwork(ctx, true)
	cancel()
	execClient := binanceex.NewClientWithNetwork("integration-dummy-key", "integration-dummy-secret", net)
	execClient.SetHTTPClient(&http.Client{Timeout: 8 * time.Second, Transport: delayFailTransport{base: http.DefaultTransport, delay: 6 * time.Second}})

	rt := newLiveRuntime(t, db, execClient, marketClient)
	rt.Environment = "demo"
	rt.AccountKey = "restart-scan"
	persistControlFlags(t, rt.Ledger, false, false)
	rt.Universe.SetCoreOnly(true)
	seedCoreSwingMarket(t, rt, marketClient)

	if _, err := rt.Ledger.SaveOpenPosition(context.Background(), ledger.OpenPosition{
		Symbol: "SOLUSDT", Side: "SHORT", Quantity: 5.87, RemainingQty: 5.87,
		EntryPrice: 59.78, Leverage: 5, StopPrice: 60.63, TakeProfitPrice: 56.37,
		Status: "open", HasStop: true, StopOrderID: 11, TPOrderID: 12,
		Playbook: "S4_SQUEEZE_LIBERAL", Paper: false, RiskUSD: 5,
	}); err != nil {
		t.Fatal(err)
	}

	restarted := newLiveRuntime(t, db, execClient, marketClient)
	restarted.Environment = "demo"
	restarted.AccountKey = "restart-scan"
	restarted.Universe.SetCoreOnly(true)
	restarted.Hub = rt.Hub
	restarted.Binance = execClient

	runCtx, runCancel := context.WithCancel(context.Background())
	defer runCancel()
	restarted.Start(runCtx)

	if restarted.OpenPosition() == nil || restarted.OpenPosition().Symbol != "SOLUSDT" {
		t.Fatalf("restart did not restore the open SOLUSDT position: %+v", restarted.OpenPosition())
	}
	if restarted.State() != model.StateInPosition && restarted.State() != model.StatePaused {
		t.Fatalf("restart state=%s want IN_POSITION or PAUSED after failed dummy verify", restarted.State())
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	deadline := time.Now().Add(18 * time.Second)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				start := time.Now()
				if _, ok := restarted.Hub.Snapshot("SOLUSDT"); !ok {
					errCh <- errString("dashboard snapshot missing SOLUSDT")
					return
				}
				_ = restarted.LastRank()
				_ = restarted.OpenPosition()
				pctx, pcancel := context.WithTimeout(context.Background(), 4*time.Second)
				_, err := execClient.PositionRisk(pctx, "SOLUSDT")
				pcancel()
				if time.Since(start) > 5*time.Second {
					errCh <- errString("dashboard-style position read exceeded bounded wait")
					return
				}
				if err == nil {
					errCh <- errString("slow/failing dummy exchange unexpectedly verified a position")
					return
				}
				time.Sleep(200 * time.Millisecond)
			}
		}()
	}

	var last time.Time
	scans := 0
	maxSymbols := 0
	for time.Now().Before(deadline) {
		hb := restarted.LastRank().Heartbeat
		if !hb.LastScanAt.IsZero() && hb.LastScanAt.After(last) {
			scans++
			last = hb.LastScanAt
			if hb.SymbolsScanned > maxSymbols {
				maxSymbols = hb.SymbolsScanned
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	if scans < 3 {
		t.Fatalf("scan cycles=%d want at least 3 while a position was open", scans)
	}
	if maxSymbols != 20 {
		t.Fatalf("symbols scanned=%d want 20", maxSymbols)
	}
	if time.Since(last) > 15*time.Second {
		t.Fatalf("scan stalled after restart: last=%s", last)
	}
	if restarted.OpenPosition() == nil {
		t.Fatal("open position disappeared during restart scan test")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

//go:build integration

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/ledger"
	"encore.app/model"
	"encore.app/risk"
)

func persistControlFlags(t *testing.T, store *ledger.Store, paused, kill bool) {
	t.Helper()
	now := time.Now().UTC()
	y, w := now.ISOWeek()
	if err := store.SaveControl(context.Background(), risk.Snapshot{
		KillSwitch:      kill,
		Paused:          paused,
		LastDailyReset:  now.Format("2006-01-02"),
		LastWeeklyReset: fmt.Sprintf("%d-W%02d", y, w),
	}); err != nil {
		t.Fatal(err)
	}
}

func startLocalDemoExchange(t *testing.T, incomeFail bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/fapi/v2/account"):
			if incomeFail {
				http.Error(w, `{"code":-1001,"msg":"income unavailable"}`, http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"totalWalletBalance": "1000", "availableBalance": "900",
				"totalUnrealizedProfit": "-4.02", "totalMarginBalance": "995.98",
			})
		case strings.Contains(r.URL.Path, "/fapi/v1/income"):
			if incomeFail {
				http.Error(w, `{"code":-1001,"msg":"income unavailable"}`, http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case strings.Contains(r.URL.Path, "/fapi/v2/positionRisk"):
			_ = json.NewEncoder(w).Encode([]map[string]string{
				{"symbol": "SOLUSDT", "positionAmt": "-5.87", "entryPrice": "59.78", "markPrice": "60.46", "unRealizedProfit": "-4.02", "leverage": "5", "marginType": "isolated"},
			})
		case strings.Contains(r.URL.Path, "/fapi/v1/openOrders"):
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case strings.Contains(r.URL.Path, "/fapi/v1/openAlgoOrders"):
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"algoId": 11, "symbol": "SOLUSDT", "side": "BUY", "orderType": "STOP_MARKET", "algoStatus": "NEW", "quantity": "5.87", "triggerPrice": "60.63", "reduceOnly": true},
				{"algoId": 12, "symbol": "SOLUSDT", "side": "BUY", "orderType": "TAKE_PROFIT_MARKET", "algoStatus": "NEW", "quantity": "5.87", "triggerPrice": "56.37", "reduceOnly": true},
			})
		case strings.Contains(r.URL.Path, "/fapi/v1/userTrades"):
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"symbol": "SOLUSDT", "id": 1, "orderId": 4272576643, "side": "SELL", "price": "59.79", "qty": "0.17", "realizedPnl": "0", "commission": "0.00406572", "time": 1798262085703},
				{"symbol": "SOLUSDT", "id": 2, "orderId": 4272576643, "side": "SELL", "price": "59.78", "qty": "5.70", "realizedPnl": "0", "commission": "0.13629839", "time": 1798262085703},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

func seedProtectedSOL(t *testing.T, store *ledger.Store) {
	t.Helper()
	if _, err := store.SaveOpenPosition(context.Background(), ledger.OpenPosition{
		Symbol: "SOLUSDT", Side: "SHORT", Quantity: 5.87, RemainingQty: 5.87,
		EntryPrice: 59.78, Leverage: 5, StopPrice: 60.63, TakeProfitPrice: 56.37,
		Status: "open", HasStop: true, StopOrderID: 11, TPOrderID: 12,
		Playbook: "S4_SQUEEZE_LIBERAL", Paper: false, RiskUSD: 5,
		Fees: 0.14036411, EntryOrderID: 4272576643,
	}); err != nil {
		t.Fatal(err)
	}
}

func restartAgainstLocalDemo(t *testing.T, incomeFail, paused, kill bool) *Runtime {
	t.Helper()
	db := openPG(t)
	t.Cleanup(func() {
		persistControlFlags(t, ledger.NewSQL(ledger.SQLFromStdlib(db)), false, false)
		db.Close()
	})
	applyMigrations(t, db)
	_, _ = db.Exec(`UPDATE positions SET status='closed', closed_at=NOW() WHERE status IN ('open','unprotected','flattening','reconciling')`)

	config.SetPaperMode(false)
	config.SetDemoNetwork(true)
	t.Cleanup(func() {
		config.SetPaperMode(false)
		config.SetDemoNetwork(false)
	})

	srv := startLocalDemoExchange(t, incomeFail)
	t.Cleanup(srv.Close)
	client := binanceex.NewClientWithNetwork("integration-dummy-key", "integration-dummy-secret", binanceex.Network{RESTBase: srv.URL, Testnet: true})
	market := publicTestnet(t)
	rt := newLiveRuntime(t, db, client, market)
	rt.Environment = "demo"
	rt.AccountKey = "restart-resume"
	rt.Binance = client
	persistControlFlags(t, rt.Ledger, paused, kill)
	seedProtectedSOL(t, rt.Ledger)

	restarted := newLiveRuntime(t, db, client, market)
	restarted.Environment = "demo"
	restarted.AccountKey = "restart-resume"
	restarted.Binance = client
	runCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	restarted.Start(runCtx)
	return restarted
}

func TestDemoRestartPreservesRunningBotAfterIncomeReadFails(t *testing.T) {
	restarted := restartAgainstLocalDemo(t, true, false, false)
	if restarted.OpenPosition() == nil || restarted.OpenPosition().Symbol != "SOLUSDT" {
		t.Fatalf("restart dropped the open SOL position: %+v", restarted.OpenPosition())
	}
	if restarted.OpenPosition().Fees < 0.14 {
		t.Fatalf("restored fees=%v want about 0.14036411", restarted.OpenPosition().Fees)
	}
	snap := restarted.Risk.Get()
	if snap.Paused || snap.KillSwitch {
		t.Fatalf("income-bucket failure paused a previously running bot: paused=%v kill=%v", snap.Paused, snap.KillSwitch)
	}
	if restarted.State() != model.StateInPosition {
		t.Fatalf("restart state=%s want IN_POSITION", restarted.State())
	}
	chk := restarted.Guardian.Verify(context.Background(), restarted.OpenPosition())
	if !chk.OK {
		t.Fatalf("protection was not verified after restart: %s", chk.Details)
	}
}

func TestDemoRestartPreservesRunningBotWhenIncomeSucceeds(t *testing.T) {
	restarted := restartAgainstLocalDemo(t, false, false, false)
	if restarted.State() != model.StateInPosition {
		t.Fatalf("restart state=%s want IN_POSITION", restarted.State())
	}
	if restarted.Risk.Get().Paused {
		t.Fatal("verified deploy restart paused a previously running bot")
	}
}

func TestDemoRestartRespectsManualPause(t *testing.T) {
	restarted := restartAgainstLocalDemo(t, false, true, false)
	if restarted.State() != model.StatePaused {
		t.Fatalf("manual pause was not preserved: state=%s", restarted.State())
	}
	if !restarted.Risk.Get().Paused {
		t.Fatal("persisted manual pause was cleared on restart")
	}
	if restarted.OpenPosition() == nil {
		t.Fatal("manual pause restart dropped the open position")
	}
}

func TestDemoRestartRespectsKillSwitch(t *testing.T) {
	restarted := restartAgainstLocalDemo(t, false, false, true)
	if restarted.State() != model.StateKillSwitch {
		t.Fatalf("kill switch was not preserved: state=%s", restarted.State())
	}
	if !restarted.Risk.Get().KillSwitch {
		t.Fatal("persisted kill switch was cleared on restart")
	}
}

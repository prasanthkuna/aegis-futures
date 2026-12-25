//go:build integration

package binanceex

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func testnetClient(t *testing.T, signed bool) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	net := ResolveNetwork(ctx, true)
	key := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_KEY"))
	secret := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_SECRET"))
	if signed && (key == "" || secret == "") {
		t.Skip("set BINANCE_TESTNET_API_KEY and BINANCE_TESTNET_API_SECRET for signed Testnet integration tests")
	}
	if signed && os.Getenv("AEGIS_TESTNET_INTEGRATION") != "1" {
		t.Skip("set AEGIS_TESTNET_INTEGRATION=1 to run signed Testnet integration tests")
	}
	return NewClientWithNetwork(key, secret, net)
}

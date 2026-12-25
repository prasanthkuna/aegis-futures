package binanceex

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

// Official Binance USDⓈ-M Futures endpoints (USD-M General Info, Dec 2026):
//
//	Mainnet REST:     https://fapi.binance.com
//	Mainnet WS root:  wss://fstream.binance.com
//	  public streams: wss://fstream.binance.com/public/stream?streams=...
//	  market streams: wss://fstream.binance.com/market/stream?streams=...
//
//	Testnet/Demo REST:    https://demo-fapi.binance.com
//	Testnet/Demo WS root: wss://demo-fstream.binance.com
//	  public streams:     wss://demo-fstream.binance.com/public/stream?streams=...
//	  market streams:     wss://demo-fstream.binance.com/market/stream?streams=...
//
// Legacy testnet REST https://testnet.binancefuture.com still serves the same
// demo market and is used only as a reachability fallback when demo-fapi is
// geo-blocked (HTTP 451) or overridden via env.
//
// Optional overrides:
//
//	BINANCE_FUTURES_REST_BASE
//	BINANCE_FUTURES_WS_BASE
const (
	MainnetREST = "https://fapi.binance.com"
	MainnetWS   = "wss://fstream.binance.com"

	TestnetREST       = "https://demo-fapi.binance.com"
	TestnetWS         = "wss://demo-fstream.binance.com"
	TestnetRESTLegacy = "https://testnet.binancefuture.com"
	TestnetWSLegacy   = "wss://fstream.binancefuture.com"
)

// Network is the REST + WebSocket root for one Binance USDⓈ-M environment.
type Network struct {
	RESTBase string
	WSBase   string
	Testnet  bool
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return strings.TrimRight(v, "/")
	}
	return fallback
}

// NetworkForTestnet returns official mainnet or testnet/demo endpoints,
// honoring BINANCE_FUTURES_REST_BASE / BINANCE_FUTURES_WS_BASE overrides.
func NetworkForTestnet(testnet bool) Network {
	if testnet {
		return Network{
			RESTBase: envOr("BINANCE_FUTURES_REST_BASE", TestnetREST),
			WSBase:   envOr("BINANCE_FUTURES_WS_BASE", TestnetWS),
			Testnet:  true,
		}
	}
	return Network{
		RESTBase: envOr("BINANCE_FUTURES_REST_BASE", MainnetREST),
		WSBase:   envOr("BINANCE_FUTURES_WS_BASE", MainnetWS),
		Testnet:  false,
	}
}

func pingREST(ctx context.Context, base string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/fapi/v1/ping", nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ping %s: %s %s", base, resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

// ResolveNetwork returns NetworkForTestnet, and for testnet falls back to the
// legacy REST host when the official demo REST endpoint is unreachable.
func ResolveNetwork(ctx context.Context, testnet bool) Network {
	n := NetworkForTestnet(testnet)
	if !testnet {
		return n
	}
	if os.Getenv("BINANCE_FUTURES_REST_BASE") != "" {
		return n
	}
	pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := pingREST(pctx, n.RESTBase); err == nil {
		return n
	} else {
		log.Printf("binance testnet REST %s unreachable (%v); trying legacy %s", n.RESTBase, err, TestnetRESTLegacy)
	}
	pctx2, cancel2 := context.WithTimeout(ctx, 8*time.Second)
	defer cancel2()
	if err := pingREST(pctx2, TestnetRESTLegacy); err == nil {
		n.RESTBase = TestnetRESTLegacy
		log.Printf("binance testnet REST fallback active: %s (WS %s)", n.RESTBase, n.WSBase)
		return n
	}
	return n
}

// PublicStreamURL is the combined bookTicker endpoint.
func (n Network) PublicStreamURL(streams []string) string {
	return n.WSBase + "/public/stream?streams=" + strings.Join(streams, "/")
}

// MarketStreamURL is the combined aggTrade/kline endpoint.
func (n Network) MarketStreamURL(streams []string) string {
	return n.WSBase + "/market/stream?streams=" + strings.Join(streams, "/")
}

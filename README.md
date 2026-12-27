# Aegis Futures V1

Binance USDⓈ-M order-flow momentum bot — Encore Go backend + Next.js dashboard.

## Prerequisites

- Go 1.22+ (`C:\Program Files\Go\bin` on PATH)
- Encore CLI
- Node 22+ / pnpm

## Secrets

```powershell
$env:PATH = "C:\Program Files\Go\bin;$env:PATH"
cd c:\Users\PrashanthKuna\binance
encore secret set --type prod,dev BinanceAPIKey
encore secret set --type prod,dev BinanceAPISecret
echo false | encore secret set --type prod,dev BinanceUseTestnet
echo false | encore secret set --type prod,dev AegisTradingEnabled
echo production | encore secret set --type prod,dev AegisEnv
encore secret set --type prod,dev AegisAdminToken
```

Use `false` for `BinanceUseTestnet` and `AegisTradingEnabled` until ready for live orders.

## Run backend

```powershell
encore run
```

API: http://localhost:4000

## Run dashboard

```powershell
cd dashboard
pnpm install
pnpm dev
```

Open http://localhost:3000

## Deploy backend (Encore Cloud)

Push to `main` on GitHub auto-deploys the backend via [GitHub Actions](.github/workflows/encore-deploy.yml). One-time setup: add an `ENCORE_AUTH_KEY` secret (see [DEPLOY.md](DEPLOY.md)).

## Testnet / demo endpoints

Official Binance USDⓈ-M demo (Dec 2026):

- REST: `https://demo-fapi.binance.com`
- WS: `wss://demo-fstream.binance.com` (`/public/stream` for bookTicker, `/market/stream` for aggTrade/kline)

Optional overrides: `BINANCE_FUTURES_REST_BASE`, `BINANCE_FUTURES_WS_BASE`.
If demo REST is geo-blocked, the client falls back to `https://testnet.binancefuture.com`.

## Polar Short signals

The only strategy that opens new trades is Polar Short: original `@PolarBerAI` SHORT posts on the top 20 coins. Posts can be forwarded to `POST /signals/polar/ingest` with the admin token, or polled from the official X API when `XBearerToken` is set.

## Integration tests

These are real end-to-end tests. There are no mocked exchange or HTTP unit tests.

Public Testnet + local Postgres (no keys):

```powershell
$env:DATABASE_URL = "postgres://aegis:aegis@127.0.0.1:5432/aegis?sslmode=disable"
go test -tags=integration ./binanceex ./ledger -count=1 -timeout 3m
```

Signed Testnet lifecycle (real orders):

```powershell
$env:AEGIS_TESTNET_INTEGRATION = "1"
$env:BINANCE_TESTNET_API_KEY = "<demo key>"
$env:BINANCE_TESTNET_API_SECRET = "<demo secret>"
go test -tags=integration ./binanceex ./guardian -count=1 -timeout 5m
```

Encore API auth / paper isolation (API must be running):

```powershell
encore run
$env:AEGIS_API_BASE_URL = "http://127.0.0.1:4000"
$env:AEGIS_ADMIN_TOKEN = "<same as AegisAdminToken>"
$env:AEGIS_EXPECT_PAPER = "1"
$env:AEGIS_REQUIRE_API = "1"
go test -tags=integration ./integration -count=1
```

Full live suite after credentials and Postgres are available:

```powershell
$env:DATABASE_URL = "postgres://aegis:aegis@127.0.0.1:5432/aegis?sslmode=disable"
$env:AEGIS_TESTNET_INTEGRATION = "1"
$env:BINANCE_TESTNET_API_KEY = "<demo key>"
$env:BINANCE_TESTNET_API_SECRET = "<demo secret>"
$env:AEGIS_API_BASE_URL = "http://127.0.0.1:4000"
$env:AEGIS_ADMIN_TOKEN = "<same as AegisAdminToken>"
$env:AEGIS_EXPECT_PAPER = "1"
$env:AEGIS_REQUIRE_API = "1"
go test -tags=integration ./binanceex ./ledger ./guardian ./integration -count=1 -timeout 8m
```

## Strategy tournament (research only, never trades)

Holdout-clean selection on real public Binance USD-M history (data.binance.vision archive; no API keys needed):

```powershell
go run ./cmd/tournament -symbol BTCUSDT -days 730 -out backtest/reports
```

Writes `tournament_btcusdt.json`, `.md` (the $500 survival-adjusted scorecard and the 5 knockout rounds) and `_audit.json` (per-trade signal/replay audit records and event-time cashflow ledgers). In-sample selection only ever sees data before the final 15% holdout, which is evaluated once and only for frozen candidates. If nothing passes rounds 1-4, `No trade` wins and the recommendation is `DO_NOT_FUND`.

Real-data integration tests (holdout isolation, ledger accounting, signal parity):

```powershell
go test -tags=integration ./backtest -count=1 -timeout 30m
```

## Smoke test (once)

1. Set `BinanceUseTestnet=true`, `AegisTradingEnabled=true`, `AegisAdminToken=<token>`, isolated 5x / $500 profile
2. Place one micro BTCUSDT trade; confirm STOP_MARKET + TAKE_PROFIT_MARKET, guardian, ledger, then Kill
3. Revert to mainnet: `BinanceUseTestnet=false`

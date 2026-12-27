package aegis

// deploy-smoke: GitHub → Encore auto-deploy test (2026-06-01)

import (
	"context"
	"log"

	"encore.app/alerts"
	"encore.app/binanceex"
	"encore.app/coinglass"
	"encore.app/config"
	"encore.app/engine"
	"encore.app/execution"
	"encore.app/guardian"
	"encore.app/ledger"
	"encore.app/market"
	"encore.app/risk"
	"encore.app/universe"
)

//encore:service
type Service struct {
	rt     *engine.Runtime
	hub    *market.Hub
	ws     *binanceex.WSManager
	cancel context.CancelFunc
	radar  radarCache
}

func initService() (*Service, error) {
	hub := market.NewHub()
	net := binanceex.ResolveNetwork(context.Background(), useTestnet())
	config.SetPaperMode(paperModeEnabled())
	config.SetDemoNetwork(useTestnet())

	// Public market-data client is always unauthenticated. Paper mode must never
	// instantiate or wire a signed live execution client.
	marketClient := binanceex.NewClientWithNetwork("", "", net)
	if err := marketClient.LoadExchangeFilters(context.Background()); err != nil {
		log.Printf("exchangeInfo load: %v", err)
	}

	var execClient *binanceex.Client
	if !paperModeEnabled() && hasBinanceKeys() {
		execClient = binanceex.NewClientWithNetwork(binanceAPIKey(), binanceAPISecret(), net)
		if err := execClient.LoadExchangeFilters(context.Background()); err != nil {
			log.Printf("signed exchangeInfo load: %v", err)
		}
	}
	bc := marketClient
	if execClient != nil {
		bc = execClient
	}
	uni := universe.NewManager(hub, marketClient)
	r := risk.NewEngine()
	r.SetTradingEnabled(tradingEnabled() || paperModeEnabled())
	ex := execution.New(execClient)
	g := guardian.New(execClient, ex)
	led := ledger.New(db)
	ex.SetJournal(ledger.Journal{Store: led})
	tg := alerts.NewTelegram("", "")
	cg := coinglass.NewClient("")

	rt := engine.NewRuntime(hub, uni, r, ex, g, led, tg, cg, bc)
	rt.AccountKey = accountFingerprint()
	rt.Environment = currentEnvironment()
	led.Environment = rt.Environment
	led.AccountKey = rt.AccountKey
	if err := led.EnsureAccountIdentity(context.Background(), rt.Environment, rt.AccountKey, net.RESTBase); err != nil {
		log.Printf("account identity mismatch: stored identity does not match this process; historical rows stay unscoped")
	}
	if paperModeEnabled() {
		rt.Binance = marketClient
		rt.Execution = ex
		rt.Guardian = guardian.New(nil, ex)
	}
	svc := &Service{rt: rt, hub: hub}

	ctx, cancel := context.WithCancel(context.Background())
	svc.cancel = cancel

	if err := loadBotConfig(ctx); err != nil {
		log.Printf("bot_config load (defaults): %v", err)
	}

	config.SetCoreSwingMode(coreSwingEnabled(), aggressiveMode())
	if config.IsCoreSwingMode() {
		config.ApplyCoreSwingLiveConfig()
		config.EnforceCoreSwingSafety()
		uni.SetCoreOnly(true)
		log.Printf("core swing mode ON (conservative=%v demo=%v symbols=%d)", !config.IsCoreSwingAggressive(), useTestnet(), len(config.CoreSwingSymbols()))
	}

	cb := binanceex.WSCallbacks{
		OnAggTrade:   hub.OnAggTrade,
		OnBookTicker: hub.OnBookTicker,
		OnKline:      hub.OnKline,
	}
	ws := binanceex.NewWSManager(net, cb)
	svc.ws = ws

	rt.OnUniverseChanged = func(symbols []string) {
		ws.ReplaceStreams(ctx, symbols)
	}

	// Initial universe + WS before engine loops.
	if bc != nil {
		if _, err := uni.Refresh(ctx); err != nil {
			log.Printf("initial universe refresh: %v", err)
		}
	}
	ws.ReplaceStreams(ctx, uni.ActiveSymbols())

	if config.IsCoreSwingMode() && bc != nil {
		for _, sym := range config.CoreSwingSymbols() {
			bars, err := bc.FetchKlines5mHistory(ctx, sym, config.CoreSwing5mKeep)
			if err != nil {
				log.Printf("seed klines %s: %v", sym, err)
				continue
			}
			hub.SeedCandles5m(sym, bars)
			log.Printf("seeded %s: %d 5m bars", sym, len(bars))
		}
	}

	rt.Start(ctx)
	mode := "alt_scan"
	if config.IsCoreSwingMode() {
		mode = "core_swing"
	}
	log.Printf("aegis engine started mode=%s testnet=%v trading=%v paper=%v symbols=%d",
		mode, useTestnet(), tradingEnabled(), paperModeEnabled(), len(uni.ActiveSymbols()))
	return svc, nil
}

func (s *Service) Shutdown(force context.Context) {
	if s.cancel != nil {
		s.cancel()
	}
	if s.ws != nil {
		s.ws.Close()
	}
}

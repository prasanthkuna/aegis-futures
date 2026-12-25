package backtest

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"encore.app/binanceex"
	"encore.app/model"
)

type liveCosts struct {
	takerRate float64
	funding   map[string][]binanceex.FundingRate
}

var (
	costMu     sync.RWMutex
	loadedCost *liveCosts
)

func liveCostClient(ctx context.Context) (*binanceex.Client, error) {
	key := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_KEY"))
	secret := strings.TrimSpace(os.Getenv("BINANCE_TESTNET_API_SECRET"))
	if key == "" || secret == "" {
		key = strings.TrimSpace(os.Getenv("BINANCE_API_KEY"))
		secret = strings.TrimSpace(os.Getenv("BINANCE_API_SECRET"))
	}
	if key == "" || secret == "" {
		return nil, fmt.Errorf("live commissionRate requires Binance API credentials")
	}
	useTestnet := os.Getenv("BINANCE_USE_TESTNET") != "0"
	c := binanceex.NewClientWithNetwork(key, secret, binanceex.ResolveNetwork(ctx, useTestnet))
	return c, nil
}

// LoadLiveCosts fetches the account taker commission and actual funding events.
func LoadLiveCosts(ctx context.Context, symbols []string, start, end time.Time) error {
	c, err := liveCostClient(ctx)
	if err != nil {
		return err
	}
	if len(symbols) == 0 {
		symbols = []string{"BTCUSDT"}
	}
	cr, err := c.CommissionRate(ctx, symbols[0])
	if err != nil {
		return fmt.Errorf("commissionRate: %w", err)
	}
	rate := binanceex.ParseFloat(cr.TakerCommissionRate)
	if rate <= 0 {
		return fmt.Errorf("live taker commission rate is 0")
	}
	funding := make(map[string][]binanceex.FundingRate, len(symbols))
	startMs, endMs := start.UnixMilli(), end.UnixMilli()
	for _, sym := range symbols {
		rows, ferr := c.FundingRates(ctx, sym, startMs, endMs)
		if ferr != nil {
			return fmt.Errorf("%s fundingRate: %w", sym, ferr)
		}
		funding[sym] = rows
	}
	costMu.Lock()
	loadedCost = &liveCosts{takerRate: rate, funding: funding}
	costMu.Unlock()
	return nil
}

// LoadPublicCosts installs a documented public taker rate and actual funding
// events from Binance public history, for replays run without API credentials.
func LoadPublicCosts(takerRate float64, funding map[string][]FundingEvent) error {
	if takerRate <= 0 {
		return fmt.Errorf("public taker rate must be > 0")
	}
	rows := make(map[string][]binanceex.FundingRate, len(funding))
	for sym, evs := range funding {
		for _, ev := range evs {
			rows[sym] = append(rows[sym], binanceex.FundingRate{
				Symbol: sym, FundingTime: ev.Time.UnixMilli(),
				FundingRate: strconv.FormatFloat(ev.Rate, 'f', -1, 64),
				MarkPrice:   strconv.FormatFloat(ev.MarkPrice, 'f', -1, 64),
			})
		}
	}
	costMu.Lock()
	loadedCost = &liveCosts{takerRate: takerRate, funding: rows}
	costMu.Unlock()
	return nil
}

func currentLiveCosts() (*liveCosts, error) {
	costMu.RLock()
	defer costMu.RUnlock()
	if loadedCost == nil || loadedCost.takerRate <= 0 {
		return nil, fmt.Errorf("live Binance commission/funding costs are not loaded")
	}
	return loadedCost, nil
}

func liveTakerRate() (float64, error) {
	c, err := currentLiveCosts()
	if err != nil {
		return 0, err
	}
	return c.takerRate, nil
}

func tradeFeeUSD(entry, exit, qty float64) (float64, error) {
	rate, err := liveTakerRate()
	if err != nil {
		return 0, err
	}
	return (entry*qty + exit*qty) * rate, nil
}

func fundingCostUSD(symbol string, side model.Side, qty float64, entry, exit time.Time) (float64, error) {
	c, err := currentLiveCosts()
	if err != nil {
		return 0, err
	}
	var cost float64
	for _, ev := range c.funding[symbol] {
		ts := time.UnixMilli(ev.FundingTime).UTC()
		if ts.Before(entry) || ts.After(exit) {
			continue
		}
		mark := binanceex.ParseFloat(ev.MarkPrice)
		rate := binanceex.ParseFloat(ev.FundingRate)
		if mark <= 0 || qty <= 0 {
			continue
		}
		payment := qty * mark * rate
		if side == model.SideLong {
			cost += payment
		} else {
			cost -= payment
		}
	}
	return cost, nil
}

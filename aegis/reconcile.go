package aegis

import (
	"context"
	"time"

	"encore.app/binanceex"
	"encore.app/config"
	"encore.app/ledger"
	"encore.app/model"
)

func (s *Service) applyReconciliation(ctx context.Context, sum *model.DashboardSummary, ledgerMode string) {
	if sum == nil {
		return
	}
	sum.ReconciliationVerified = false
	if s.rt == nil || s.rt.Ledger == nil {
		return
	}
	since := time.Now().UTC().Add(-30 * 24 * time.Hour)
	env := currentEnvironment()
	key := accountFingerprint()
	realized, fees, funding, net, unscoped, err := s.rt.Ledger.WindowedLedger(ctx, env, key, since)
	if err != nil {
		return
	}
	today, week := sum.Ledger.TodayPnL, sum.Ledger.WeeklyPnL
	sum.Ledger = model.PnLBucket{
		RealizedPnL: realized, FeesPaid: fees, FundingPaid: funding,
		NetPnLAfterFees: net, TodayPnL: today, WeeklyPnL: week,
		UnrealizedPnL: sum.Exchange.UnrealizedPnL,
	}
	sum.RealizedPnL = realized
	sum.FeesPaid = fees
	sum.FundingPaid = funding
	sum.NetPnLAfterFees = net
	sum.LedgerVerified = unscoped == 0 && key != ""
	sum.Reconciliation = model.ReconciliationDelta{
		RealizedPnL: sum.Exchange.RealizedPnL - realized,
		FeesPaid:    sum.Exchange.FeesPaid - fees,
		FundingPaid: sum.Exchange.FundingPaid - funding,
		NetPnL:      sum.Exchange.NetPnLAfterFees - net,
	}

	in := ledger.DemoReconInput{
		IncomeVerified:     sum.IncomeVerified,
		LedgerVerified:     sum.LedgerVerified,
		UnscopedTrades:     unscoped,
		ExchangeRealized:   sum.Exchange.RealizedPnL,
		ExchangeFees:       sum.Exchange.FeesPaid,
		ExchangeFunding:    sum.Exchange.FundingPaid,
		ExchangeNet:        sum.Exchange.NetPnLAfterFees,
		ExchangeUnrealized: sum.Exchange.UnrealizedPnL,
		LedgerRealized:     realized,
		LedgerFees:         fees,
		LedgerFunding:      funding,
		LedgerNet:          net,
	}

	var buckets binanceex.AccountBuckets
	client := s.exchangeClient()
	if sum.IncomeVerified && client != nil {
		bctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		loaded, berr := client.LoadAccountBuckets(bctx, since.UnixMilli())
		cancel()
		if berr == nil {
			buckets = loaded
			in.EarlierRealized = buckets.EarlierRealizedPnL
			in.EarlierFees = -buckets.EarlierCommission
			in.EarlierFunding = buckets.EarlierFunding
			in.StrategyRealized = buckets.StrategyRealizedPnL
			in.StrategyFees = -buckets.StrategyCommission
			in.StrategyFunding = buckets.StrategyFunding
			sum.EarlierActivity = model.PnLBucket{
				RealizedPnL: in.EarlierRealized, FeesPaid: in.EarlierFees, FundingPaid: in.EarlierFunding,
				NetPnLAfterFees: in.EarlierRealized - in.EarlierFees + in.EarlierFunding,
			}
			sum.StrategyExchange = model.PnLBucket{
				RealizedPnL: in.StrategyRealized, FeesPaid: in.StrategyFees, FundingPaid: in.StrategyFunding,
				NetPnLAfterFees: in.StrategyRealized - in.StrategyFees + in.StrategyFunding,
				UnrealizedPnL:   sum.Exchange.UnrealizedPnL,
			}
		}
	}

	if pos := s.rt.OpenPosition(); pos != nil && !pos.Paper {
		in.HasOpenPosition = true
		in.OpenSymbol = pos.Symbol
		in.OpenFees = pos.Fees
		in.OpenFeesKnown = pos.Fees > 0
		if buckets.StrategyFundingBySymbol != nil {
			in.OpenFunding = buckets.StrategyFundingBySymbol[pos.Symbol]
		}
		if !in.OpenFeesKnown && client != nil && pos.EntryOrderID > 0 {
			fctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if fee, ok := entryFeesFromExchange(fctx, client, pos.Symbol, pos.EntryOrderID); ok {
				in.OpenFees = fee
				in.OpenFeesKnown = true
			}
			cancel()
		}
		sum.OpenPositionFees = in.OpenFees
		sum.OpenPositionFunding = in.OpenFunding
	}

	if client != nil && sum.IncomeVerified {
		trades, terr := s.rt.Ledger.ListBoundClosedTrades(ctx, env, key, since)
		if terr == nil {
			known := map[int64]bool{}
			symbols := map[string]bool{}
			for _, tr := range trades {
				if tr.EntryOrderID > 0 {
					known[tr.EntryOrderID] = true
				}
				if tr.CloseOrderID > 0 {
					known[tr.CloseOrderID] = true
				}
				if tr.Symbol != "" {
					symbols[tr.Symbol] = true
				}
			}
			if pos := s.rt.OpenPosition(); pos != nil {
				if pos.EntryOrderID > 0 {
					known[pos.EntryOrderID] = true
				}
				if pos.Symbol != "" {
					symbols[pos.Symbol] = true
				}
			}
			for _, sym := range buckets.StrategySymbols {
				symbols[sym] = true
			}
			fctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			leftoverRealized, leftoverFees, leftoverOrders, ok := leftoverStrategyFills(fctx, client, symbols, known)
			cancel()
			if ok {
				in.LeftoverKnown = true
				in.LeftoverRealized = leftoverRealized
				in.LeftoverFees = leftoverFees
				in.LeftoverOrders = leftoverOrders
				sum.LeftoverFillRealized = leftoverRealized
				sum.LeftoverFillFees = leftoverFees
			}
		}
	}

	explained := ledger.ExplainDemoReconciliation(in)
	sum.ReconciliationNote = explained.Note
	sum.StrategyReconciliation = model.ReconciliationDelta{
		RealizedPnL: explained.StrategyRealizedDelta,
		FeesPaid:    explained.StrategyFeesDelta,
		FundingPaid: explained.StrategyFundingDelta,
		NetPnL:      explained.StrategyNetDelta,
	}
	sum.ReconciliationVerified = explained.Verified
	_ = ledgerMode
}

func (s *Service) exchangeClient() *binanceex.Client {
	if s == nil || s.rt == nil {
		return nil
	}
	if s.rt.Execution != nil && s.rt.Execution.Client != nil {
		return s.rt.Execution.Client
	}
	return s.rt.Binance
}

func leftoverStrategyFills(ctx context.Context, client *binanceex.Client, symbols map[string]bool, knownOrders map[int64]bool) (realized, fees float64, orders []int64, ok bool) {
	if client == nil || !client.HasCredentials() {
		return 0, 0, nil, false
	}
	startMs := config.DemoProvenFillStart.UnixMilli()
	seen := map[int64]bool{}
	for sym := range symbols {
		rows, err := client.UserTradesSince(ctx, sym, 0, startMs)
		if err != nil {
			return 0, 0, nil, false
		}
		for _, tr := range rows {
			if knownOrders[tr.OrderID] {
				continue
			}
			realized += binanceParse(tr.RealizedPnl)
			fees += binanceParse(tr.Commission)
			if tr.OrderID > 0 && !seen[tr.OrderID] {
				seen[tr.OrderID] = true
				orders = append(orders, tr.OrderID)
			}
		}
	}
	return realized, fees, orders, true
}

package aegis

import (
	"context"
	"math"
	"time"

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
	sum.Ledger = model.PnLBucket{
		RealizedPnL: realized, FeesPaid: fees, FundingPaid: funding,
		NetPnLAfterFees: net, TodayPnL: sum.Ledger.TodayPnL, WeeklyPnL: sum.Ledger.WeeklyPnL,
	}
	sum.RealizedPnL = realized
	sum.FeesPaid = fees
	sum.FundingPaid = funding
	sum.NetPnLAfterFees = net
	sum.LedgerVerified = unscoped == 0 && key != ""
	if !sum.IncomeVerified || !sum.LedgerVerified {
		sum.Reconciliation = model.ReconciliationDelta{
			RealizedPnL: sum.Exchange.RealizedPnL - realized,
			FeesPaid:    sum.Exchange.FeesPaid - fees,
			FundingPaid: sum.Exchange.FundingPaid - funding,
			NetPnL:      sum.Exchange.NetPnLAfterFees - net,
		}
		return
	}
	sum.Reconciliation = model.ReconciliationDelta{
		RealizedPnL: sum.Exchange.RealizedPnL - realized,
		FeesPaid:    sum.Exchange.FeesPaid - fees,
		FundingPaid: sum.Exchange.FundingPaid - funding,
		NetPnL:      sum.Exchange.NetPnLAfterFees - net,
	}
	const eps = 0.02
	if math.Abs(sum.Reconciliation.NetPnL) <= eps && math.Abs(sum.Reconciliation.FeesPaid) <= eps && math.Abs(sum.Reconciliation.RealizedPnL) <= eps {
		sum.ReconciliationVerified = true
	}
	_ = ledgerMode
}

package ledger

import (
	"fmt"
	"math"
	"strings"
)

const reconEps = 0.02

// DemoReconInput is the evidenced split used to compare Demo exchange income
// with the strategy ledger. Earlier test activity stays visible and is not
// mixed into current strategy totals.
type DemoReconInput struct {
	IncomeVerified bool
	LedgerVerified bool
	UnscopedTrades int

	ExchangeRealized   float64
	ExchangeFees       float64
	ExchangeFunding    float64
	ExchangeNet        float64
	ExchangeUnrealized float64

	EarlierRealized float64
	EarlierFees     float64
	EarlierFunding  float64

	StrategyRealized float64
	StrategyFees     float64
	StrategyFunding  float64

	LedgerRealized float64
	LedgerFees     float64
	LedgerFunding  float64
	LedgerNet      float64

	OpenSymbol      string
	HasOpenPosition bool
	OpenFees        float64
	OpenFeesKnown   bool
	OpenFunding     float64

	LeftoverRealized float64
	LeftoverFees     float64
	LeftoverKnown    bool
	LeftoverOrders   []int64
}

// DemoReconResult is the dashboard-facing reconciliation outcome.
type DemoReconResult struct {
	Verified bool
	Note     string

	EarlierNet  float64
	StrategyNet float64

	StrategyRealizedDelta float64
	StrategyFeesDelta     float64
	StrategyFundingDelta  float64
	StrategyNetDelta      float64
}

// ExplainDemoReconciliation compares strategy-window exchange income with the
// closed-trade ledger after accounting for earlier test activity, open-position
// fees and funding, and leftover exchange fills. It never marks the books
// verified unless those evidenced pieces actually match.
func ExplainDemoReconciliation(in DemoReconInput) DemoReconResult {
	out := DemoReconResult{
		EarlierNet:  in.EarlierRealized - in.EarlierFees + in.EarlierFunding,
		StrategyNet: in.StrategyRealized - in.StrategyFees + in.StrategyFunding,
	}
	comparableRealized := in.LedgerRealized
	comparableFees := in.LedgerFees
	comparableFunding := in.LedgerFunding
	if in.LeftoverKnown {
		comparableRealized += in.LeftoverRealized
		comparableFees += in.LeftoverFees
	}
	if in.OpenFeesKnown {
		comparableFees += in.OpenFees
	}
	if in.HasOpenPosition {
		comparableFunding += in.OpenFunding
	}
	comparableNet := comparableRealized - comparableFees + comparableFunding
	out.StrategyRealizedDelta = in.StrategyRealized - comparableRealized
	out.StrategyFeesDelta = in.StrategyFees - comparableFees
	out.StrategyFundingDelta = in.StrategyFunding - comparableFunding
	out.StrategyNetDelta = out.StrategyNet - comparableNet

	var parts []string
	if !in.IncomeVerified {
		parts = append(parts, "Exchange income for the last 30 days could not be read, so the money check is not verified.")
		out.Note = strings.Join(parts, " ")
		return out
	}
	if !in.LedgerVerified {
		parts = append(parts, "Some closed trade records are not bound to this exchange account, so the money check is not verified.")
	}

	parts = append(parts, fmt.Sprintf(
		"The 30-day exchange result is realized %s, fees %s, funding %s, net %s. The closed-trade ledger is realized %s, fees %s, funding %s, net %s.",
		usdt(in.ExchangeRealized), usdt(in.ExchangeFees), usdt(in.ExchangeFunding), usdt(in.ExchangeNet),
		usdt(in.LedgerRealized), usdt(in.LedgerFees), usdt(in.LedgerFunding), usdt(in.LedgerNet),
	))

	if math.Abs(in.EarlierRealized) > 1e-12 || math.Abs(in.EarlierFees) > 1e-12 || math.Abs(in.EarlierFunding) > 1e-12 {
		parts = append(parts, fmt.Sprintf(
			"Earlier test activity before 26 Dec 2026 04:14 UTC is kept separate: realized %s, fees %s, funding %s, net %s.",
			usdt(in.EarlierRealized), usdt(in.EarlierFees), usdt(in.EarlierFunding), usdt(out.EarlierNet),
		))
	} else {
		parts = append(parts, "No earlier test-activity income was found before 26 Dec 2026 04:14 UTC.")
	}

	parts = append(parts, fmt.Sprintf(
		"Current strategy-window exchange income is realized %s, fees %s, funding %s, net %s.",
		usdt(in.StrategyRealized), usdt(in.StrategyFees), usdt(in.StrategyFunding), usdt(out.StrategyNet),
	))

	if in.HasOpenPosition {
		if in.OpenFeesKnown {
			parts = append(parts, fmt.Sprintf(
				"The open %s position paid %s in entry fees. Those fees are on the exchange and are not in the closed-trade ledger.",
				in.OpenSymbol, usdt(in.OpenFees),
			))
		} else {
			parts = append(parts, fmt.Sprintf(
				"The open %s position is still live, but its entry fees could not be confirmed from the exchange fills.",
				in.OpenSymbol,
			))
		}
		parts = append(parts, fmt.Sprintf(
			"Funding on the open %s position is %s. Closed-trade ledger funding is %s.",
			in.OpenSymbol, usdt(in.OpenFunding), usdt(in.LedgerFunding),
		))
		if math.Abs(in.ExchangeUnrealized) > 1e-12 {
			parts = append(parts, fmt.Sprintf(
				"Open unrealized PnL is %s on the exchange. That mark-to-market amount is not part of closed-trade net.",
				usdt(in.ExchangeUnrealized),
			))
		}
	}

	if !in.LeftoverKnown {
		parts = append(parts, "Exchange fills for the strategy window could not be read, so leftover fills cannot be confirmed.")
	} else if math.Abs(in.LeftoverRealized) > 1e-12 || math.Abs(in.LeftoverFees) > 1e-12 {
		orderText := "unmatched exchange fills"
		if len(in.LeftoverOrders) > 0 {
			ids := make([]string, 0, len(in.LeftoverOrders))
			for _, id := range in.LeftoverOrders {
				ids = append(ids, fmt.Sprintf("%d", id))
			}
			orderText = "exchange order " + strings.Join(ids, ", ")
		}
		parts = append(parts, fmt.Sprintf(
			"A leftover fill that is not in the closed-trade ledger remains visible: %s, realized %s, fees %s.",
			orderText, usdt(in.LeftoverRealized), usdt(in.LeftoverFees),
		))
	}

	matched := in.IncomeVerified && in.LedgerVerified && in.LeftoverKnown && (!in.HasOpenPosition || in.OpenFeesKnown) &&
		math.Abs(out.StrategyRealizedDelta) <= reconEps &&
		math.Abs(out.StrategyFeesDelta) <= reconEps &&
		math.Abs(out.StrategyFundingDelta) <= reconEps &&
		math.Abs(out.StrategyNetDelta) <= reconEps
	out.Verified = matched
	if matched {
		parts = append(parts, "After separating earlier test activity and accounting for the open position and leftover fills, the strategy window matches the ledger.")
	} else {
		parts = append(parts, fmt.Sprintf(
			"The remaining strategy-window difference is realized %s, fees %s, funding %s, net %s. The money check stays unverified until that difference is explained.",
			usdt(out.StrategyRealizedDelta), usdt(out.StrategyFeesDelta), usdt(out.StrategyFundingDelta), usdt(out.StrategyNetDelta),
		))
	}
	out.Note = strings.Join(parts, " ")
	return out
}

func usdt(v float64) string {
	return fmt.Sprintf("%.8f USDT", v)
}

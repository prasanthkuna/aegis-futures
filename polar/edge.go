package polar

import (
	"math"
	"strings"
)

// Conservative Binance USD-M round-trip: maker entry plus taker exit.
const PolarRoundTripFeeRate = 0.0007

// PriceOrderOK reports whether stop, entry, and target sit on the correct sides.
func PriceOrderOK(side string, entry, tp, sl float64) bool {
	if entry <= 0 || tp <= 0 || sl <= 0 {
		return false
	}
	if strings.EqualFold(side, "LONG") {
		return sl < entry && entry < tp
	}
	if strings.EqualFold(side, "SHORT") {
		return sl > entry && entry > tp
	}
	return false
}

// SetupInvalidated is true when mark has already hit the stop or the target.
func SetupInvalidated(side string, mark, tp, sl float64) bool {
	if mark <= 0 {
		return false
	}
	if strings.EqualFold(side, "LONG") {
		return (sl > 0 && mark <= sl) || (tp > 0 && mark >= tp)
	}
	return (sl > 0 && mark >= sl) || (tp > 0 && mark <= tp)
}

// LimitFillable reports whether a resting limit at entry would fill at mark.
func LimitFillable(side string, mark, entry float64) bool {
	if mark <= 0 || entry <= 0 {
		return false
	}
	if strings.EqualFold(side, "LONG") {
		return mark <= entry
	}
	return mark >= entry
}

// AfterFeeEdgeOK skips trades whose expected profit after fees does not beat risk.
func AfterFeeEdgeOK(side string, entry, tp, sl float64) bool {
	if !PriceOrderOK(side, entry, tp, sl) {
		return false
	}
	reward := math.Abs(tp-entry) / entry
	risk := math.Abs(entry-sl) / entry
	netReward := reward - PolarRoundTripFeeRate
	netRisk := risk + PolarRoundTripFeeRate
	return netReward > 0 && netReward > netRisk
}

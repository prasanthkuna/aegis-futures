package binanceex

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// ParseRat parses a decimal string into an exact rational.
func ParseRat(s string) (*big.Rat, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("empty decimal")
	}
	r := new(big.Rat)
	if _, ok := r.SetString(s); !ok {
		return nil, fmt.Errorf("invalid decimal %q", s)
	}
	return r, nil
}

func floatRat(v float64) *big.Rat {
	return new(big.Rat).SetFloat64(v)
}

func stepDecimals(step string) int {
	step = strings.TrimSpace(step)
	if i := strings.IndexByte(step, '.'); i >= 0 {
		frac := strings.TrimRight(step[i+1:], "0")
		return len(frac)
	}
	return 0
}

func formatRat(r *big.Rat, decimals int) string {
	if decimals < 0 {
		decimals = 0
	}
	s := r.FloatString(decimals)
	if decimals == 0 {
		return s
	}
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" || s == "-" {
		return "0"
	}
	return s
}

// RoundDownToStep rounds value down to an exact multiple of step.
func RoundDownToStep(value float64, step string) (string, float64, error) {
	if value <= 0 {
		return "0", 0, nil
	}
	st, err := ParseRat(step)
	if err != nil {
		return "", 0, err
	}
	if st.Sign() <= 0 {
		return "", 0, fmt.Errorf("step must be positive")
	}
	vr := floatRat(value)
	quot := new(big.Rat).Quo(vr, st)
	n := new(big.Int).Quo(quot.Num(), quot.Denom()) // trunc toward zero; value > 0
	out := new(big.Rat).Mul(new(big.Rat).SetInt(n), st)
	s := formatRat(out, stepDecimals(step))
	f, _ := strconv.ParseFloat(s, 64)
	return s, f, nil
}

// RoundToTick rounds price to the nearest tick, then formats to tick precision.
func RoundToTick(price float64, tick string) (string, float64, error) {
	if price <= 0 {
		return "", 0, fmt.Errorf("price must be positive")
	}
	tk, err := ParseRat(tick)
	if err != nil {
		return "", 0, err
	}
	if tk.Sign() <= 0 {
		return "", 0, fmt.Errorf("tick must be positive")
	}
	pr := floatRat(price)
	quot := new(big.Rat).Quo(pr, tk)
	// nearest integer
	f, _ := quot.Float64()
	n := int64(f + 0.5)
	if f < 0 {
		n = int64(f - 0.5)
	}
	out := new(big.Rat).Mul(new(big.Rat).SetInt64(n), tk)
	s := formatRat(out, stepDecimals(tick))
	v, _ := strconv.ParseFloat(s, 64)
	return s, v, nil
}

// CmpDecimal compares two decimal strings. Returns -1, 0, 1.
func CmpDecimal(a, b string) (int, error) {
	ar, err := ParseRat(a)
	if err != nil {
		return 0, err
	}
	br, err := ParseRat(b)
	if err != nil {
		return 0, err
	}
	return ar.Cmp(br), nil
}

// MulDecimal multiplies two decimal strings.
func MulDecimal(a, b string) (string, error) {
	ar, err := ParseRat(a)
	if err != nil {
		return "", err
	}
	br, err := ParseRat(b)
	if err != nil {
		return "", err
	}
	out := new(big.Rat).Mul(ar, br)
	return formatRat(out, 16), nil
}

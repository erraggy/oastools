// numbers.go orders and divides the numbers a schema constrains without
// rounding, and without allocating where a float64 holds both sides exactly.

package httpvalidator

import (
	"cmp"
	"math"
	"math/big"

	"github.com/erraggy/oastools/internal/equalutil"
)

// exactFloat returns v as a float64 when v is a number that a float64 holds
// exactly: any float64 or float32, and an integer of a value a float64 has.
// Two such numbers compare as float64 values with no rounding.
func exactFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return intFloat(int64(x))
	case int64:
		return intFloat(x)
	case int32:
		return float64(x), true
	case uint64:
		f := float64(x)
		// 2^64 is the first float64 above every uint64.
		return f, f < 1<<64 && uint64(f) == x
	}
	return 0, false
}

// intFloat returns x as a float64 when a float64 has its value.
func intFloat(x int64) (float64, bool) {
	f := float64(x)
	// 2^63 is the first float64 above every int64, and converting it back is
	// not defined.
	return f, f < 1<<63 && int64(f) == x
}

// compareToBound orders n against bound. ok is false when n is not a number
// or either side is NaN, which no bound rejects.
func compareToBound(n any, bound float64) (order int, ok bool) {
	if math.IsNaN(bound) {
		return 0, false
	}
	if x, exact := exactFloat(n); exact {
		if math.IsNaN(x) {
			return 0, false
		}
		return cmp.Compare(x, bound), true
	}
	// An integer no float64 holds, such as 2^53+1, is compared without rounding.
	x := equalutil.ExactNumber(n)
	if x == nil {
		return 0, false
	}
	return x.Cmp(big.NewFloat(bound)), true
}

// compareNumbers orders n against bound, a number of any Go type. ok is false
// when either is not a number or is NaN.
func compareNumbers(n, bound any) (order int, ok bool) {
	if b, exact := exactFloat(bound); exact {
		return compareToBound(n, b)
	}
	x, y := equalutil.ExactNumber(n), equalutil.ExactNumber(bound)
	if x == nil || y == nil {
		return 0, false
	}
	return x.Cmp(y), true
}

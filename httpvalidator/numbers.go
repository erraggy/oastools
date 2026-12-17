// numbers.go orders and divides the numbers a schema constrains without
// rounding, and without allocating where a float64 holds both sides exactly.

package httpvalidator

import (
	"cmp"
	"math"
	"math/big"
	"strconv"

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

// decimalMultiple decides isMultipleOf without allocating where it can, and
// reports whether it did. It reads each number as the decimal isMultipleOf
// does, as a whole number of units of a power of ten, and divides the two in
// uint64 arithmetic that cannot overflow. It declines a value or divisor that
// is not finite, is zero, or is of another Go type, and a negative answer that
// the exact binary reading of a whole number at or past 2^53 could overturn.
func decimalMultiple(n any, divisor float64) (multiple, decided bool) {
	d, dExp, ok := floatDecimal(divisor)
	if !ok || d == 0 {
		return false, false
	}
	var x uint64
	var xExp int
	large := math.Abs(divisor) >= 1<<53
	switch v := n.(type) {
	case float64:
		if x, xExp, ok = floatDecimal(v); !ok {
			return false, false
		}
		large = large || math.Abs(v) >= 1<<53
	case int64:
		x = absInt(v)
	case int:
		x = absInt(int64(v))
	case uint64:
		x = v
	default:
		return false, false
	}
	if decimalDivides(x, xExp, d, dExp) {
		return true, true
	}
	// Up to 2^53 a whole float64 is the integer its shortest decimal spells, so
	// the exact binary reading gives the same answer.
	return false, !large
}

// decimalDivides reports whether x*10^xExp is a whole multiple of d*10^dExp.
// d is not zero.
func decimalDivides(x uint64, xExp int, d uint64, dExp int) bool {
	if x == 0 {
		return true
	}
	k := xExp - dExp
	if k >= 0 {
		// x*10^k mod d, a power of ten at a time, so nothing overflows: the
		// remainder stays below d, which is below 10^17.
		r := x % d
		for ; k > 0 && r != 0; k-- {
			r = r * 10 % d
		}
		return r == 0
	}
	// x mod d*10^-k, which is not zero once d*10^-k exceeds x.
	q := d
	for ; k < 0; k++ {
		if q > x/10 {
			return false
		}
		q *= 10
	}
	return x%q == 0
}

// floatDecimal returns the shortest decimal that reads back as f, the one fmt
// prints, as m*10^exp with m its digits. ok is false when f is not finite.
func floatDecimal(f float64) (m uint64, exp int, ok bool) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, 0, false
	}
	var buf [32]byte
	// At most 17 digits, so m fits a uint64 with room for one more.
	s := strconv.AppendFloat(buf[:0], f, 'e', -1, 64)
	if s[0] == '-' {
		s = s[1:]
	}
	digits, i := 0, 0
	for ; s[i] != 'e'; i++ {
		if s[i] != '.' {
			m = m*10 + uint64(s[i]-'0')
			digits++
		}
	}
	// The exponent is a sign and two or three digits.
	e := 0
	for _, c := range s[i+2:] {
		e = e*10 + int(c-'0')
	}
	if s[i+1] == '-' {
		e = -e
	}
	return m, e - (digits - 1), true
}

// absInt returns the magnitude of x, which for math.MinInt64 is 2^63.
func absInt(x int64) uint64 {
	if x < 0 {
		// -(x+1) is at most math.MaxInt64, so it converts as it is.
		return uint64(-(x + 1)) + 1 //nolint:gosec // G115: -(x+1) is not negative
	}
	return uint64(x)
}

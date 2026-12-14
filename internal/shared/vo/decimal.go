package vo

import (
	"math/big"
	"strings"
)

// DecimalNumber is the wire representation of a money/rate value, held as a
// *normalized string form* so values serialize byte-identically to the frozen
// API regardless of how the database stored them.
//
// Normalization trims trailing zeros in the fraction and leading zeros in the
// integer part, so e.g. the stored "0.92000000" and "0.92" both render as
// "0.92". The SQLite engine already strips trailing zeros via NUMERIC affinity,
// but PostgreSQL returns the padded "0.92000000"; normalizing here makes both
// engines byte-identical.
//
// Arithmetic (Add/Sub/Mul/Div/Round at scale 8) is backed by math/big in exact
// integer space scaled by 10^8. Mul/Div TRUNCATE toward zero at scale 8; Round
// is half-away-from-zero. Golden vectors live in decimal_test.go + testdata.
// This type is a silent-drift hotspot — changing the rounding/truncation
// behavior shifts stored and emitted values, breaking the frozen wire contract.
type DecimalNumber struct {
	value string // already normalized
}

const decimalScale = 8

// NewDecimal builds a DecimalNumber from a raw numeric string (as read from the
// DB), normalizing it. A non-numeric or empty input normalizes to "0".
func NewDecimal(raw string) DecimalNumber {
	return DecimalNumber{value: normalizeDecimal(raw)}
}

// String returns the normalized wire form.
func (d DecimalNumber) String() string {
	if d.value == "" {
		return "0"
	}
	return d.value
}

// scaled returns the value as a big.Int scaled by 10^8. It is exact for the
// fixed-point decimals the app handles. A malformed value scales to 0
// (NewDecimal already normalized the input, so this should not happen).
func (d DecimalNumber) scaled() *big.Int {
	s := d.value
	if s == "" {
		return big.NewInt(0)
	}
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	intPart, fracPart := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, fracPart = s[:i], s[i+1:]
	}
	if len(fracPart) > decimalScale {
		fracPart = fracPart[:decimalScale]
	}
	for len(fracPart) < decimalScale {
		fracPart += "0"
	}
	n, ok := new(big.Int).SetString(intPart+fracPart, 10)
	if !ok {
		return big.NewInt(0)
	}
	if neg {
		n.Neg(n)
	}
	return n
}

// fromScaled builds a DecimalNumber from a 10^8-scaled big.Int, rendering it as
// a fixed-point string and normalizing (so trailing zeros are trimmed).
func fromScaled(n *big.Int) DecimalNumber {
	neg := n.Sign() < 0
	abs := new(big.Int).Abs(n).String()
	for len(abs) <= decimalScale {
		abs = "0" + abs
	}
	cut := len(abs) - decimalScale
	raw := abs[:cut] + "." + abs[cut:]
	if neg {
		raw = "-" + raw
	}
	return NewDecimal(raw)
}

// Sub returns d - other at scale 8 (exact).
func (d DecimalNumber) Sub(other DecimalNumber) DecimalNumber {
	return fromScaled(new(big.Int).Sub(d.scaled(), other.scaled()))
}

// IsZero reports whether the value equals zero.
func (d DecimalNumber) IsZero() bool { return d.scaled().Sign() == 0 }

// IsNegative reports whether the value is strictly less than zero.
func (d DecimalNumber) IsNegative() bool { return d.scaled().Sign() < 0 }

// Equals reports whether d and other are numerically equal.
func (d DecimalNumber) Equals(other DecimalNumber) bool {
	return d.scaled().Cmp(other.scaled()) == 0
}

// Abs returns the absolute value.
func (d DecimalNumber) Abs() DecimalNumber {
	return fromScaled(new(big.Int).Abs(d.scaled()))
}

// Add returns d + other at scale 8 (exact).
func (d DecimalNumber) Add(other DecimalNumber) DecimalNumber {
	return fromScaled(new(big.Int).Add(d.scaled(), other.scaled()))
}

// Mul returns d * other at scale 8: the full product is computed exactly then
// TRUNCATED toward zero to 8 fraction digits (no rounding). With both operands
// scaled by 10^8, the raw product is scaled by 10^16; truncating to scale 8
// means dividing by 10^8 toward zero.
func (d DecimalNumber) Mul(other DecimalNumber) DecimalNumber {
	prod := new(big.Int).Mul(d.scaled(), other.scaled()) // scale 16
	q := new(big.Int).Quo(prod, decimalPow8)             // Quo truncates toward zero
	return fromScaled(q)
}

// Div returns d / other at scale 8, truncated toward zero. Panics on division
// by zero. Computed as floor_toward_zero((d_scaled * 10^8) / other_scaled).
func (d DecimalNumber) Div(other DecimalNumber) DecimalNumber {
	den := other.scaled()
	if den.Sign() == 0 {
		panic("vo.DecimalNumber: division by zero")
	}
	num := new(big.Int).Mul(d.scaled(), decimalPow8) // scale 16
	q := new(big.Int).Quo(num, den)                  // truncates toward zero -> scale 8
	return fromScaled(q)
}

// Round rounds to `precision` decimal places, half AWAY from zero. precision may be 0.
// Implemented in exact integer space: the scale-8 value is taken to `precision`
// places by dividing by 10^(8-precision) with half-away rounding on the
// remainder, then re-scaled.
func (d DecimalNumber) Round(precision int) DecimalNumber {
	if precision < 0 {
		precision = 0
	}
	if precision >= decimalScale {
		return d // already within scale 8; nothing to round
	}
	val := d.scaled() // scale 8
	div := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimalScale-precision)), nil)

	q, r := new(big.Int).QuoRem(val, div, new(big.Int)) // q toward zero, r same sign as val
	// half-away-from-zero: if 2*|r| >= div, bump q away from zero.
	twoAbsR := new(big.Int).Abs(r)
	twoAbsR.Lsh(twoAbsR, 1) // *2
	if twoAbsR.Cmp(div) >= 0 {
		if val.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	// q is now at scale `precision`; re-scale back to 8.
	q.Mul(q, div)
	return fromScaled(q)
}

// IsGreaterThan reports whether d > other.
func (d DecimalNumber) IsGreaterThan(other DecimalNumber) bool {
	return d.scaled().Cmp(other.scaled()) == 1
}

// IsLessThan reports whether d < other.
func (d DecimalNumber) IsLessThan(other DecimalNumber) bool {
	return d.scaled().Cmp(other.scaled()) == -1
}

// decimalPow8 is 10^8 (the scale factor) as a big.Int, computed once.
var decimalPow8 = new(big.Int).Exp(big.NewInt(10), big.NewInt(decimalScale), nil)

// normalizeDecimal normalizes string inputs that are plain decimals (the only
// form the DB yields: a fixed-point NUMERIC(19,8) string, optionally signed).
// Scientific notation and float formatting are not needed for DB-sourced
// values, so they are intentionally omitted.
//
// Rules:
//   - "" or "0" -> "0"
//   - strip a leading '-' (re-applied at the end), so "-0" cases collapse to "0"
//   - if it has a '.': trim the integer part's leading zeros (keeping one "0"),
//     truncate the fraction to scale 8, then trim the fraction's trailing zeros;
//     drop the '.' entirely if the fraction becomes empty
//   - if no '.': trim leading zeros (keeping one "0")
//   - a value of just "0" after trimming is returned unsigned ("0", never "-0")
//
// expandScientific converts a scientific-notation string into a normalized
// fixed-point decimal at scale 8. num[i] is the 'e'/'E'. The exponent moves the
// decimal point of the base's digits before anything is truncated: SQLite hands
// a large NUMERIC back as a float ("1.2345678901e+08"), and scaling the base to
// 8 decimals first would drop the amount's cents.
func expandScientific(num string, i int) string {
	base := strings.TrimSpace(num[:i])
	expStr := num[i+1:]
	exp := 0
	expNeg := false
	if len(expStr) > 0 && (expStr[0] == '+' || expStr[0] == '-') {
		expNeg = expStr[0] == '-'
		expStr = expStr[1:]
	}
	if expStr == "" || len(expStr) > 4 {
		return "0"
	}
	for _, c := range expStr {
		if c < '0' || c > '9' {
			return "0"
		}
		exp = exp*10 + int(c-'0')
	}
	if expNeg {
		exp = -exp
	}

	negative := false
	if base != "" && (base[0] == '-' || base[0] == '+') {
		negative = base[0] == '-'
		base = base[1:]
	}
	intPart, fracPart := base, ""
	if j := strings.IndexByte(base, '.'); j >= 0 {
		intPart, fracPart = base[:j], base[j+1:]
	}
	digits := intPart + fracPart
	if digits == "" {
		return "0"
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return "0"
		}
	}
	point := len(intPart) + exp
	switch {
	case point <= 0:
		digits = strings.Repeat("0", -point+1) + digits
		point = 1
	case point > len(digits):
		digits += strings.Repeat("0", point-len(digits))
	}
	plain := digits[:point]
	if point < len(digits) {
		plain += "." + digits[point:]
	}
	if negative {
		plain = "-" + plain
	}
	return normalizeDecimalPlain(plain)
}

// normalizeDecimalPlain is normalizeDecimal without the scientific-notation
// branch, used by expandScientific to normalize the (plain-decimal) base part
// and avoid infinite recursion.
func normalizeDecimalPlain(num string) string {
	num = strings.TrimSpace(num)
	if num == "" || num == "0" {
		return "0"
	}
	negative := strings.HasPrefix(num, "-")
	if negative {
		num = num[1:]
	}
	if strings.Contains(num, ".") {
		parts := strings.SplitN(num, ".", 2)
		intPart, fracPart := parts[0], parts[1]
		if intPart == "" || intPart == "0" {
			intPart = "0"
		} else {
			intPart = strings.TrimLeft(intPart, "0")
			if intPart == "" {
				intPart = "0"
			}
		}
		if len(fracPart) > decimalScale {
			fracPart = fracPart[:decimalScale]
		}
		fracPart = strings.TrimRight(fracPart, "0")
		if fracPart == "" {
			num = intPart
		} else {
			num = intPart + "." + fracPart
		}
	} else {
		num = strings.TrimLeft(num, "0")
		if num == "" {
			num = "0"
		}
	}
	if strings.HasPrefix(num, ".") {
		num = "0" + num
	}
	if negative && num != "0" {
		return "-" + num
	}
	return num
}

func normalizeDecimal(num string) string {
	num = strings.TrimSpace(num)
	if num == "" || num == "0" {
		return "0"
	}

	// Scientific notation (e.g. "2.586E-5", "1.2e-05"): databases sometimes store
	// rates this way. Split on 'e', then base * 10^exp (exp>=0) or
	// base / 10^|exp| (exp<0) at scale 8 — before the
	// normal normalization runs on the expanded value.
	if i := strings.IndexAny(num, "eE"); i >= 0 {
		num = expandScientific(num, i)
		// expandScientific returns an already-normalized fixed-point string.
		return num
	}

	negative := strings.HasPrefix(num, "-")
	if negative {
		num = num[1:]
	}

	if strings.Contains(num, ".") {
		parts := strings.SplitN(num, ".", 2)
		intPart, fracPart := parts[0], parts[1]
		if intPart == "" || intPart == "0" {
			intPart = "0"
		} else {
			intPart = strings.TrimLeft(intPart, "0")
			if intPart == "" {
				intPart = "0"
			}
		}
		if len(fracPart) > decimalScale {
			fracPart = fracPart[:decimalScale]
		}
		fracPart = strings.TrimRight(fracPart, "0")
		if fracPart == "" {
			num = intPart
		} else {
			num = intPart + "." + fracPart
		}
	} else {
		num = strings.TrimLeft(num, "0")
		if num == "" {
			num = "0"
		}
	}

	// Add a leading zero for ".x" forms; our integer-part handling already
	// guarantees a leading "0", so this is belt-and-suspenders.
	if strings.HasPrefix(num, ".") {
		num = "0" + num
	}

	// A zero magnitude drops the sign: SQLite's SUM() yields "-0" for some
	// netted-to-zero account balances, and the API must emit an unsigned "0".
	if negative && num != "0" {
		return "-" + num
	}
	return num
}

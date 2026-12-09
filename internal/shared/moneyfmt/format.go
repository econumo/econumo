package moneyfmt

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	minus = "−"
	nbsp  = " "
)

// Format rounds first and decides the sign afterwards, so a value that rounds
// to zero never shows one.
func Format(amount vo.DecimalNumber, r Recipe, label string, decimals int, signed bool) string {
	if decimals < 0 {
		decimals = 0
	}
	rounded := amount.Round(decimals)
	digits := rounded.Abs().String()
	intPart, frac, _ := strings.Cut(digits, ".")
	if len(frac) < decimals {
		frac += strings.Repeat("0", decimals-len(frac))
	}

	number := groupDigits(intPart, r)
	if decimals > 0 {
		number += r.Decimal + frac
	}

	sign := ""
	switch {
	case rounded.IsZero():
	case rounded.IsNegative():
		sign = minus
	case signed:
		sign = "+"
	}

	if label == "" {
		return sign + number
	}
	if r.Symbol == SymbolAfter {
		return sign + number + separator(label, r, false) + label
	}
	return sign + label + separator(label, r, true) + number
}

func separator(label string, r Recipe, labelFirst bool) string {
	var edge rune
	if labelFirst {
		edge, _ = utf8.DecodeLastRuneInString(label)
	} else {
		edge, _ = utf8.DecodeRuneInString(label)
	}
	if unicode.IsLetter(edge) || unicode.IsDigit(edge) || r.Space {
		return nbsp
	}
	return ""
}

func groupDigits(intPart string, r Recipe) string {
	if r.Group == "" || len(intPart) < 3+r.MinGrouping {
		return intPart
	}
	first := r.GroupSizes[0]
	rest := r.GroupSizes[len(r.GroupSizes)-1]
	var groups []string
	end := len(intPart)
	size := first
	for end > 0 {
		start := max(end-size, 0)
		groups = append(groups, intPart[start:end])
		end = start
		size = rest
	}
	for i, j := 0, len(groups)-1; i < j; i, j = i+1, j-1 {
		groups[i], groups[j] = groups[j], groups[i]
	}
	return strings.Join(groups, r.Group)
}

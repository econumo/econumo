package imports

import (
	"regexp"
	"strings"
)

const merchantTextMaxRunes = 100

var (
	trailingAmount = regexp.MustCompile(`\(\s*(?:[A-Za-z]{3}\s*\p{Nd}[\p{Nd}.,]*|\p{Nd}[\p{Nd}.,]*\s*[A-Za-z]{3})\s*\)\s*$`)
	emailAddress   = regexp.MustCompile(`[^\s@]+@[^\s@]+`)
	isoDate        = regexp.MustCompile(`\p{Nd}{4}-\p{Nd}{1,2}-\p{Nd}{1,2}|\p{Nd}{1,2}[./]\p{Nd}{1,2}[./]\p{Nd}{2,4}`)
	emptyBrackets  = regexp.MustCompile(`[(\[][^\p{L}\p{Nd}()\[\]]*[)\]]`)
	decimalNumber  = regexp.MustCompile(`\p{Nd}[\p{Nd}.,]*[.,]\p{Nd}+`)
	longDigitRun   = regexp.MustCompile(`\p{Nd}{4,}`)
)

// merchantText is the only part of a file row that may leave the server for
// the AI: the description with amounts, emails and long digit runs (card and
// account numbers) removed, so what remains reads as a merchant name.
func merchantText(s string) string {
	s = trailingAmount.ReplaceAllString(s, "")
	s = emailAddress.ReplaceAllString(s, " ")
	s = isoDate.ReplaceAllString(s, " ")
	s = decimalNumber.ReplaceAllString(s, " ")
	s = longDigitRun.ReplaceAllString(s, " ")
	s = emptyBrackets.ReplaceAllString(s, " ")
	s = NormalizeText(s)
	if r := []rune(s); len(r) > merchantTextMaxRunes {
		s = strings.TrimSpace(string(r[:merchantTextMaxRunes]))
	}
	return s
}

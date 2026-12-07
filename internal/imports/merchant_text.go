package imports

import (
	"regexp"
	"strings"
)

const merchantTextMaxRunes = 100

var (
	trailingAmount = regexp.MustCompile(`\(\s*(?:[A-Za-z]{3}\s*\p{Nd}[\p{Nd}.,]*|\p{Nd}[\p{Nd}.,]*\s*[A-Za-z]{3})\s*\)\s*$`)
	emailAddress   = regexp.MustCompile(`[^\s@]+@[^\s@]+`)
	isoDate        = regexp.MustCompile(`\p{Nd}{4}-\p{Nd}{1,2}-\p{Nd}{1,2}|\p{Nd}{1,2}[-./]\p{Nd}{1,2}[-./]\p{Nd}{2,4}`)
	emptyBrackets  = regexp.MustCompile(`[(\[][^\p{L}\p{Nd}()\[\]]*[)\]]`)
	decimalNumber  = regexp.MustCompile(`\p{Nd}[\p{Nd}.,]*[.,]\p{Nd}+`)
	longDigitRun   = regexp.MustCompile(`\p{Nd}{4,}`)
	currencyAmount = regexp.MustCompile(`(?i)\p{Sc}\s*` + amountNumber + `|` + amountNumber + `\s*\p{Sc}|\b(?:` + currencyCodes + `)\s*` + amountNumber + `|` + amountNumber + `\s*(?:` + currencyCodes + `)\b`)
)

// amountNumber is an amount as banks write it: digits, optional thousands
// groups, optional decimals.
const amountNumber = `\p{Nd}+(?:[ .,'\x{00A0}]\p{Nd}{3})*(?:[.,]\p{Nd}+)?`

// currencyCodes are the ISO 4217 codes, current and withdrawn (the
// internal/currency list, which this feature may not import). Matched in any
// letter case: a number next to "usd" is as much an amount as next to "USD".
const currencyCodes = `ADP|AED|AFN|ALL|AMD|ANG|AOA|ARA|ARS|ATS|AUD|AWG|AZN|BAM|BBD|BDT|BEF|BGL|BGM|BGN|BHD|BIF|BMD|BND|` +
	`BOB|BOP|BOV|BRL|BSD|BTN|BUK|BWP|BYN|BYR|BZD|CAD|CDF|CHE|CHF|CHW|CLE|CLP|CNX|CNY|COP|COU|CRC|CSK|CUC|` +
	`CUP|CVE|CYP|CZK|DDM|DEM|DJF|DKK|DOP|DZD|ECS|ECV|EEK|EGP|ERN|ESP|ETB|EUR|FIM|FJD|FKP|FRF|GBP|GEK|` +
	`GEL|GHS|GIP|GMD|GNF|GNS|GQE|GRD|GTQ|GWE|GWP|GYD|HKD|HNL|HRD|HRK|HTG|HUF|IDR|IEP|ILP|ILS|INR|IQD|` +
	`IRR|ISK|ITL|JMD|JOD|JPY|KES|KGS|KHR|KMF|KPW|KRW|KWD|KYD|KZT|LAK|LBP|LKR|LRD|LSL|LTL|LTT|LUC|LUF|` +
	`LUL|LVL|LVR|LYD|MAD|MAF|MCF|MDC|MDL|MGA|MGF|MKD|MLF|MMK|MNT|MOP|MRU|MTL|MTP|MUR|MVR|MWK|MXN|MXV|` +
	`MYR|MZE|MZN|NAD|NGN|NIO|NLG|NOK|NPR|NZD|OMR|PAB|PEI|PEN|PGK|PHP|PKR|PLN|PTE|PYG|QAR|RHD|RON|RSD|` +
	`RUB|RUR|RWF|SAR|SBD|SCR|SDG|SEK|SGD|SHP|SIT|SKK|SLE|SOS|SRD|SRG|SSP|STN|SUR|SVC|SYP|SZL|THB|TJR|TJS|` +
	`TMT|TND|TOP|TPE|TRY|TTD|TWD|TZS|UAH|UAK|UGX|USD|UYU|UYW|UZS|VED|VES|VND|VUV|WST|YDD|YER|ZAR|ZMW|` +
	`ZWG|ZWL`

// merchantText is the only part of a file row that may leave the server for
// the AI: the description with amounts (a decimal number, or any number next
// to a currency symbol or code), emails and long digit runs (card and account
// numbers) removed, so what remains reads as a merchant name.
func merchantText(s string) string {
	// emails and dates go first, whole: a number inside one ("john@usd5.com")
	// must not be cut out and leave the rest behind
	s = emailAddress.ReplaceAllString(s, " ")
	s = isoDate.ReplaceAllString(s, " ")
	s = trailingAmount.ReplaceAllString(s, "")
	s = currencyAmount.ReplaceAllString(s, " ")
	s = decimalNumber.ReplaceAllString(s, " ")
	s = longDigitRun.ReplaceAllString(s, " ")
	s = emptyBrackets.ReplaceAllString(s, " ")
	s = NormalizeText(s)
	if r := []rune(s); len(r) > merchantTextMaxRunes {
		s = strings.TrimSpace(string(r[:merchantTextMaxRunes]))
	}
	return s
}

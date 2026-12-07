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
	cjkDate        = regexp.MustCompile(`\p{Nd}{2,4}\s*年|\p{Nd}{1,2}\s*月(?:\s*\p{Nd}{1,2}\s*[日号])?|\p{Nd}{1,2}\s*[日号]`)
	// a word that is only a number: signed or not, with decimals, an ordinal
	// ending, or a day and month without a year ("12/06", "06.12")
	numberToken    = regexp.MustCompile(`(?i)^[#№(+\-−]?(?:\p{Nd}+(?:[.,]\p{Nd}+)*(?:st|nd|rd|th|er|e|º|ª)?|\p{Nd}{1,2}[-./]\p{Nd}{1,2})[.,:;)]?$`)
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
// the AI: the description with amounts (any number standing on its own, a
// decimal number, a number next to a currency symbol or code), dates (numeric,
// or a month name next to a number), emails and digit runs (card and account
// numbers) removed, so what remains reads as a merchant name. A number joined
// to letters ("7-Eleven", "A1") stays: it is part of a name.
func merchantText(s string) string {
	// emails and dates go first, whole: a number inside one ("john@usd5.com")
	// must not be cut out and leave the rest behind
	s = emailAddress.ReplaceAllString(s, " ")
	s = isoDate.ReplaceAllString(s, " ")
	s = cjkDate.ReplaceAllString(s, " ")
	s = trailingAmount.ReplaceAllString(s, "")
	s = currencyAmount.ReplaceAllString(s, " ")
	s = dropNumbersAndDates(s)
	s = decimalNumber.ReplaceAllString(s, " ")
	s = longDigitRun.ReplaceAllString(s, " ")
	s = emptyBrackets.ReplaceAllString(s, " ")
	s = NormalizeText(s)
	if r := []rune(s); len(r) > merchantTextMaxRunes {
		s = strings.TrimSpace(string(r[:merchantTextMaxRunes]))
	}
	return s
}

// dropNumbersAndDates removes every word that is only a number ("50", "-12.50",
// "#12", "6th", "26.", "12/06") and every month name next to one ("Nov 26", "6 декабря",
// "December 6, 2026"): an amount or a date never reaches the AI, even without
// a currency or a year next to it.
func dropNumbersAndDates(s string) string {
	words := strings.Fields(s)
	drop := make([]bool, len(words))
	number := func(i int) bool { return i >= 0 && i < len(words) && numberToken.MatchString(words[i]) }
	connector := func(i int) bool { return i >= 0 && i < len(words) && dateConnectors[strings.ToLower(words[i])] }
	for i, w := range words {
		if number(i) {
			drop[i] = true
			continue
		}
		if !monthNames[strings.ToLower(strings.Trim(w, ".,;:()"))] {
			continue
		}
		// "6 de diciembre de 2026": a connector between the month and its number goes with them
		for _, side := range []int{-1, 1} {
			if number(i + side) {
				drop[i] = true
			} else if connector(i+side) && number(i+2*side) {
				drop[i], drop[i+side] = true, true
			}
		}
	}
	kept := words[:0:0]
	for i, w := range words {
		if !drop[i] {
			kept = append(kept, w)
		}
	}
	return strings.Join(kept, " ")
}

// dateConnectors join a day or year to its month name ("6 de diciembre", "6 of May").
var dateConnectors = map[string]bool{"de": true, "del": true, "di": true, "du": true, "of": true}

// monthNames are the month names and their usual short forms in the app's
// languages (CJK dates are matched by cjkDate), lower-cased; Polish, Russian
// and Ukrainian also in the genitive a date uses.
var monthNames = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`
		jan feb mar apr may jun jul aug sep sept oct nov dec
		january february march april june july august september october november december
		januar jän jänner februar märz mai juni juli oktober okt dezember dez
		enero ene febrero marzo abril abr mayo junio julio agosto ago septiembre setiembre octubre noviembre diciembre dic
		janvier janv février fevrier févr fevr mars avril avr juin juillet juil août aout septembre octobre novembre décembre decembre déc
		gennaio gen febbraio aprile maggio mag giugno giu luglio lug settembre set ottobre ott dicembre
		januari februari maart mrt mei augustus
		styczeń stycznia sty luty lutego lut marzec marca kwiecień kwietnia kwi maj maja czerwiec czerwca cze lipiec lipca lip
		sierpień sierpnia sie wrzesień września wrz październik października paź listopad listopada lis grudzień grudnia gru
		janeiro fevereiro fev março marco maio junho julho setembro outubro out novembro dezembro
		январь января янв февраль февраля фев март марта апрель апреля май мая июнь июня июн июль июля июл
		август августа авг сентябрь сентября сен сент октябрь октября окт ноябрь ноября ноя декабрь декабря дек
		січень січня січ лютий лютого лют березень березня бер квітень квітня кві травень травня тра червень червня чер
		липень липня лип серпень серпня сер вересень вересня вер жовтень жовтня жов листопада грудень грудня`) {
		m[w] = true
	}
	return m
}()

package notification

import (
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/moneyfmt"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	nameRunes         = 64
	nameEllipsis      = "…"
	telegramTextRunes = 4096
)

var monthKeys = [12]string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

// MessageFacts is what a low balance message says. For a transfer, Name is
// the recipient account, empty when the warned user cannot see it ("Transfer").
type MessageFacts struct {
	Account, Name  string
	Transfer       bool
	Amount, Needed vo.DecimalNumber
	CurrencyCode   string
	FractionDigits int
	// Symbol and Recipe are the currency symbol and the recipient's number
	// format; a nil Recipe keeps the plain "12.50 USD" form.
	Symbol string
	Recipe *moneyfmt.Recipe
	// Date is the payment date and Today the warned user's local date, both as
	// calendar midnights in the repo's wall clock.
	Date, Today time.Time
}

// CleanName drops control and format characters (bidi overrides could
// disguise a name), line and paragraph separators (they would break the
// message's lines) and the blank fillers, and cuts the rest to 64 runes plus
// an ellipsis. A name it already cut is returned unchanged.
func CleanName(s string) string {
	r := make([]rune, 0, len(s))
	for _, c := range s {
		if unicode.IsControl(c) || unicode.In(c, unicode.Cf, unicode.Zl, unicode.Zp) || c == utf8.RuneError || model.IsBlankFiller(c) {
			continue
		}
		r = append(r, c)
	}
	out := strings.TrimSpace(string(r))
	r = []rune(out)
	if len(r) == nameRunes+1 && string(r[nameRunes:]) == nameEllipsis {
		return out
	}
	if len(r) > nameRunes {
		return strings.TrimSpace(string(r[:nameRunes])) + nameEllipsis
	}
	return out
}

// InboxURL is the Inbox page under ECONUMO_URL, keeping only its scheme, host
// and path: credentials, a query or a fragment never reach a chat.
func InboxURL(appURL string) string {
	if appURL == "" {
		return ""
	}
	u, err := url.Parse(appURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	clean := url.URL{Scheme: u.Scheme, Host: u.Host, Path: strings.TrimRight(u.Path, "/") + "/inbox"}
	return clean.String()
}

// RenderLowBalance renders one warning as plain text. The amounts and the
// date are never shortened; the Inbox link is dropped when the text would
// pass Telegram's limit.
func RenderLowBalance(lang string, f MessageFacts, inboxURL string) string {
	name := CleanName(f.Name)
	switch {
	case f.Transfer && name != "":
		name = i18n.T(lang, "notifications.lowBalance.transferTo", map[string]any{"account": name})
	case f.Transfer:
		name = i18n.T(lang, "notifications.lowBalance.transfer", nil)
	case name == "":
		name = i18n.T(lang, "notifications.lowBalance.payment", nil)
	}
	text := i18n.T(lang, "notifications.lowBalance.message", map[string]any{
		"account": CleanName(f.Account),
		"name":    name,
		"amount":  f.money(f.Amount),
		"date":    formatDay(lang, f.Date, f.Today),
		"needed":  f.money(neededAmount(f.Needed, f.FractionDigits)),
	})
	if inboxURL == "" {
		return text
	}
	withLink := text + "\n\n" + i18n.T(lang, "notifications.lowBalance.openInbox", map[string]any{"url": inboxURL})
	if utf8.RuneCountInString(withLink) > telegramTextRunes {
		return text
	}
	return withLink
}

func (f MessageFacts) money(d vo.DecimalNumber) string {
	if f.Recipe == nil {
		return formatMoney(d, f.CurrencyCode, f.FractionDigits)
	}
	return moneyfmt.Format(d, *f.Recipe, moneyfmt.Label(f.Symbol, f.CurrencyCode), f.FractionDigits, false)
}

// formatMoney rounds to the currency's decimal places, so float noise from
// summed balances never shows, and always prints that many.
func formatMoney(d vo.DecimalNumber, code string, digits int) string {
	digits = max(digits, 0)
	s := d.Round(digits).String()
	if digits > 0 {
		i := strings.IndexByte(s, '.')
		if i < 0 {
			s, i = s+".", len(s)
		}
		s += strings.Repeat("0", max(digits-(len(s)-i-1), 0))
	}
	if code == "" {
		return s
	}
	return s + " " + code
}

func formatNeeded(d vo.DecimalNumber, code string, digits int) string {
	return formatMoney(neededAmount(d, digits), code, digits)
}

// neededAmount rounds the needed amount UP to the currency's decimal places:
// a shortfall of 0.001 must read 0.01, never 0.00. It is first rounded to 7
// places so float noise from a summed balance (69.99999999 for 70) never
// adds a cent; a positive shortfall that rounding would erase still shows
// one smallest unit.
func neededAmount(d vo.DecimalNumber, digits int) vo.DecimalNumber {
	digits = max(digits, 0)
	unit := vo.NewDecimal("1").Div(pow10(digits))
	positive := d.IsGreaterThan(vo.NewDecimal("0"))
	if digits < 7 {
		d = d.Round(7)
		if r := d.Round(digits); r.IsLessThan(d) {
			d = r.Add(unit)
		}
	}
	if positive && d.Round(digits).IsZero() {
		d = unit
	}
	return d
}

func pow10(n int) vo.DecimalNumber {
	return vo.NewDecimal("1" + strings.Repeat("0", n))
}

func formatDay(lang string, date, today time.Time) string {
	switch {
	case date.Equal(today):
		return i18n.T(lang, "notifications.lowBalance.today", nil)
	case date.Equal(today.AddDate(0, 0, 1)):
		return i18n.T(lang, "notifications.lowBalance.tomorrow", nil)
	}
	return i18n.T(lang, "notifications.lowBalance.date", map[string]any{
		"day":   strconv.Itoa(date.Day()),
		"month": i18n.T(lang, "notifications.lowBalance.months."+monthKeys[date.Month()-1], nil),
	})
}

// AddTransactionURL is the add-transaction deep link under ECONUMO_URL,
// keeping its path like InboxURL, tagged with where it was opened from; ""
// when unset.
func AddTransactionURL(appURL, src string) string {
	if appURL == "" {
		return ""
	}
	u, err := url.Parse(appURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	clean := url.URL{Scheme: u.Scheme, Host: u.Host, Path: strings.TrimRight(u.Path, "/") + "/", RawQuery: addTransactionQuery(src)}
	return clean.String()
}

func addTransactionQuery(src string) string {
	return "add=transaction&src=" + url.QueryEscape(src)
}

// RenderReminder is the reminder as plain text, with the deep link line only
// when there is a link.
func RenderReminder(lang, link string) string {
	text := i18n.T(lang, "notifications.reminder.title", nil) + "\n" + i18n.T(lang, "notifications.reminder.body", nil)
	if strings.TrimSpace(link) == "" {
		return text
	}
	return text + "\n\n" + i18n.T(lang, "notifications.reminder.open", map[string]any{"url": link})
}

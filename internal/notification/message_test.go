package notification_test

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/moneyfmt"
	"github.com/econumo/econumo/internal/shared/vo"
)

func deRecipe() moneyfmt.Recipe {
	return moneyfmt.Recipe{Locale: "de-DE", Decimal: ",", Group: ".", GroupSizes: []int{3}, MinGrouping: 1, Symbol: moneyfmt.SymbolAfter, Space: true}
}

func recipeFacts(symbol string) notification.MessageFacts {
	r := deRecipe()
	f := rentFacts()
	f.Amount, f.Needed, f.Symbol, f.Recipe = vo.NewDecimal("1234.5"), vo.NewDecimal("0.001"), symbol, &r
	return f
}

func rentFacts() notification.MessageFacts {
	return notification.MessageFacts{
		Account: "Checking", Name: "Rent",
		Amount: vo.NewDecimal("120.5"), Needed: vo.NewDecimal("69.999999"), CurrencyCode: "EUR", FractionDigits: 2,
		Date: date(2026, 12, 7), Today: date(2026, 12, 5),
	}
}

func TestMessage_RendersFacts(t *testing.T) {
	got := notification.RenderLowBalance("en", rentFacts(), "https://econumo.example/inbox")
	for _, want := range []string{"Checking", "Rent", "120.50 EUR", "70.00 EUR", "on Dec 7", "https://econumo.example/inbox"} {
		if !strings.Contains(got, want) {
			t.Errorf("message %q lacks %q", got, want)
		}
	}
	f := rentFacts()
	f.Date = f.Today
	if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, "due today") || strings.Contains(got, "inbox") {
		t.Errorf("today message = %q", got)
	}
	f.Date = date(2026, 12, 6)
	if got := notification.RenderLowBalance("de", f, ""); !strings.Contains(got, "fällig morgen") {
		t.Errorf("tomorrow message = %q", got)
	}
	f.Date = date(2026, 12, 7)
	if got := notification.RenderLowBalance("ru", f, ""); !strings.Contains(got, "7 декабря.") {
		t.Errorf("ru date = %q", got)
	}
}

func TestMessage_WithoutRecipeKeepsTheLegacyText(t *testing.T) {
	f := rentFacts()
	f.Symbol = "€"
	want := "Low balance ahead on Checking.\nRent: 120.50 EUR, due on Dec 7.\nAdd 70.00 EUR to cover it."
	if got := notification.RenderLowBalance("en", f, ""); got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

func TestMessage_FollowsTheRecipe(t *testing.T) {
	got := notification.RenderLowBalance("en", recipeFacts("€"), "")
	for _, want := range []string{"Rent: 1.234,50\u00a0€,", "Add 0,01\u00a0€ to cover"} {
		if !strings.Contains(got, want) {
			t.Errorf("message %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "EUR") {
		t.Errorf("message %q names the code despite a symbol", got)
	}
}

func TestMessage_RecipeNeededRoundsUpOnce(t *testing.T) {
	f := recipeFacts("€")
	f.Needed = vo.NewDecimal("69.999999")
	if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, "Add 70,00\u00a0€ to cover") {
		t.Errorf("float noise added a cent: %q", got)
	}
	f.Needed = vo.NewDecimal("12.341")
	if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, "Add 12,35\u00a0€ to cover") {
		t.Errorf("needed not rounded up: %q", got)
	}
}

// A stored symbol is text, never a placeholder: "{needed}" stays literal and
// the needed amount is filled in once.
func TestMessage_SymbolIsNotAPlaceholder(t *testing.T) {
	got := notification.RenderLowBalance("en", recipeFacts("{needed}"), "")
	if !strings.Contains(got, "Rent: 1.234,50\u00a0{needed},") {
		t.Errorf("payment amount lost its literal label: %q", got)
	}
	if n := strings.Count(got, "0,01"); n != 1 {
		t.Errorf("needed amount appears %d times in %q", n, got)
	}
}

func TestMessage_SymbolDropsBidiControls(t *testing.T) {
	got := notification.RenderLowBalance("en", recipeFacts("\u202e€"), "")
	if strings.ContainsRune(got, '\u202e') || !strings.Contains(got, "1.234,50\u00a0€") {
		t.Errorf("message = %q", got)
	}
}

func TestMessage_TruncatesNamesKeepsAmounts(t *testing.T) {
	f := rentFacts()
	f.Name = strings.Repeat("x", 300)
	f.Account = strings.Repeat("a", 300)
	got := notification.RenderLowBalance("en", f, "https://econumo.example/inbox")
	if !strings.Contains(got, strings.Repeat("x", 64)+"…") || strings.Contains(got, strings.Repeat("x", 65)) {
		t.Errorf("name not cut to 64 runes plus an ellipsis: %q", got)
	}
	if strings.Contains(got, strings.Repeat("a", 65)) {
		t.Errorf("account not cut: %q", got)
	}
	for _, want := range []string{"120.50 EUR", "70.00 EUR", "on Dec 7", "/inbox"} {
		if !strings.Contains(got, want) {
			t.Errorf("message lacks %q", want)
		}
	}
	if n := utf8.RuneCountInString(got); n >= 4096 {
		t.Errorf("message is %d runes", n)
	}
}

func TestMessage_DropsLinkWhenTooLong(t *testing.T) {
	long := "https://econumo.example/" + strings.Repeat("p", 4100) + "/inbox"
	got := notification.RenderLowBalance("en", rentFacts(), long)
	if strings.Contains(got, "https://") {
		t.Errorf("link kept in a message over the limit (%d runes)", utf8.RuneCountInString(got))
	}
	if !strings.Contains(got, "70.00 EUR") {
		t.Errorf("message lost its facts: %q", got)
	}
}

func TestInboxURL_StripsCredentials(t *testing.T) {
	cases := map[string]string{
		"https://u:p@host/base?q#f": "https://host/base/inbox",
		"https://host":              "https://host/inbox",
		"https://host/":             "https://host/inbox",
		"http://localhost:8181/a/":  "http://localhost:8181/a/inbox",
		"":                          "",
		"::not a url":               "",
		"ftp://host/x":              "",
		"/relative":                 "",
	}
	for in, want := range cases {
		if got := notification.InboxURL(in); got != want {
			t.Errorf("InboxURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMessage_HiddenRecipientSaysTransfer(t *testing.T) {
	f := rentFacts()
	f.Name, f.Transfer = "", true
	if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, "Transfer: 120.50 EUR") {
		t.Errorf("en = %q", got)
	}
	if got := notification.RenderLowBalance("de", f, ""); !strings.Contains(got, "Überweisung: 120.50 EUR") {
		t.Errorf("de = %q", got)
	}
	f.Name = "Savings"
	if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, "Transfer to Savings: 120.50 EUR") {
		t.Errorf("visible transfer = %q", got)
	}
	if got := notification.RenderLowBalance("de", f, ""); !strings.Contains(got, "Überweisung auf Savings: 120.50 EUR") {
		t.Errorf("de visible transfer = %q", got)
	}
	f.Name, f.Transfer = "", false
	if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, "Payment: 120.50 EUR") {
		t.Errorf("unnamed payment = %q", got)
	}
}

func TestCleanName_DropsFormatCharactersAndIsIdempotent(t *testing.T) {
	if got := notification.CleanName("Ren‮t\x00\n "); got != "Rent" {
		t.Errorf("CleanName = %q", got)
	}
	once := notification.CleanName(strings.Repeat("ж", 100))
	if utf8.RuneCountInString(once) != 65 || !strings.HasSuffix(once, "…") {
		t.Fatalf("cut = %q", once)
	}
	if twice := notification.CleanName(once); twice != once {
		t.Errorf("second pass changed %q to %q", once, twice)
	}
}

func TestMessage_EveryLanguageAndMonthReadsCleanly(t *testing.T) {
	for _, lang := range []string{"de", "en", "es", "fr", "it", "nl", "pl", "pt", "ru", "uk", "zh"} {
		for m := time.January; m <= time.December; m++ {
			f := rentFacts()
			f.Today, f.Date = date(2026, m, 1), date(2026, m, 20)
			got := notification.RenderLowBalance(lang, f, "https://econumo.example/inbox")
			if strings.Contains(got, "..") || strings.Contains(got, "{") || strings.Contains(got, "notifications.") {
				t.Errorf("%s %s: %q", lang, m, got)
			}
			if !strings.Contains(got, "20") || !strings.Contains(got, "120.50 EUR") || !strings.Contains(got, "70.00 EUR") {
				t.Errorf("%s %s lacks its facts: %q", lang, m, got)
			}
		}
	}
}

func TestMessage_RoundsToTheCurrencyPrecision(t *testing.T) {
	f := rentFacts()
	f.Amount, f.Needed, f.CurrencyCode, f.FractionDigits = vo.NewDecimal("1200.4"), vo.NewDecimal("0.30000000004"), "JPY", 0
	if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, "1200 JPY") || !strings.Contains(got, "Add 1 JPY") {
		t.Errorf("JPY = %q", got)
	}
	f.Amount, f.Needed, f.CurrencyCode, f.FractionDigits = vo.NewDecimal("5"), vo.NewDecimal("0.1234"), "BHD", 3
	if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, "5.000 BHD") || !strings.Contains(got, "Add 0.124 BHD") {
		t.Errorf("BHD = %q", got)
	}
}

func TestMessage_NeededRoundsUp(t *testing.T) {
	for needed, want := range map[string]string{
		"0.001":       "Add 0.01 EUR",
		"70.001":      "Add 70.01 EUR",
		"70":          "Add 70.00 EUR",
		"10.00000001": "Add 10.00 EUR",
		"9.99999999":  "Add 10.00 EUR",
		"0.00000001":  "Add 0.01 EUR",
	} {
		f := rentFacts()
		f.Needed = vo.NewDecimal(needed)
		if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, want) {
			t.Errorf("needed %s: message %q lacks %q", needed, got, want)
		}
	}
	jpy := rentFacts()
	jpy.Needed, jpy.CurrencyCode, jpy.FractionDigits = vo.NewDecimal("0.00000001"), "JPY", 0
	if got := notification.RenderLowBalance("en", jpy, ""); !strings.Contains(got, "Add 1 JPY") {
		t.Errorf("tiny JPY shortfall: %q", got)
	}
	fine := rentFacts()
	fine.Needed, fine.CurrencyCode, fine.FractionDigits = vo.NewDecimal("0.00000001"), "XYZ", 7
	if got := notification.RenderLowBalance("en", fine, ""); !strings.Contains(got, "Add 0.0000001 XYZ") {
		t.Errorf("tiny shortfall at 7 digits: %q", got)
	}
	f := rentFacts()
	f.Amount = vo.NewDecimal("120.001")
	if got := notification.RenderLowBalance("en", f, ""); !strings.Contains(got, "120.00 EUR") {
		t.Errorf("amount must keep plain rounding: %q", got)
	}
}

func TestAddTransactionURL(t *testing.T) {
	for in, want := range map[string]string{
		"": "",
		"https://user:secret@econumo.example/app?x=1#f": "https://econumo.example/app/?add=transaction&src=telegram",
		"https://econumo.example/app/":                  "https://econumo.example/app/?add=transaction&src=telegram",
		"http://localhost:8181":                         "http://localhost:8181/?add=transaction&src=telegram",
		"ftp://econumo.example":                         "",
		"econumo.example":                               "",
	} {
		if got := notification.AddTransactionURL(in, "telegram"); got != want {
			t.Errorf("AddTransactionURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderReminder_WithAndWithoutURL(t *testing.T) {
	plain := "Anything to log today?\nYou haven't added any spending today. It takes a minute."
	if got := notification.RenderReminder("en", ""); got != plain {
		t.Fatalf("without url = %q, want %q", got, plain)
	}
	url := "https://econumo.example/?add=transaction&src=telegram"
	if got, want := notification.RenderReminder("en", url), plain+"\n\nAdd transaction: "+url; got != want {
		t.Fatalf("with url = %q, want %q", got, want)
	}
	for _, lang := range []string{"de", "en", "es", "fr", "it", "nl", "pl", "pt", "ru", "uk", "zh"} {
		text := notification.RenderReminder(lang, url)
		if strings.Contains(text, "notifications.reminder") || !strings.Contains(text, url) {
			t.Errorf("%s: %q", lang, text)
		}
		for _, channel := range []string{"telegram", "push", "inbox"} {
			if strings.Contains(strings.ToLower(strings.ReplaceAll(text, url, "")), channel) {
				t.Errorf("%s names a channel (%s): %q", lang, channel, text)
			}
		}
		if lang != "en" && text == notification.RenderReminder("en", url) {
			t.Errorf("%s is not translated", lang)
		}
	}
}

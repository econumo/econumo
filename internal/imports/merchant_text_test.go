package imports

import (
	"strings"
	"testing"
)

func TestMerchantText(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"trailing currency amount", "COFFEE ROASTERS NYC (USD 12.50)", "COFFEE ROASTERS NYC"},
		{"trailing amount then currency", "COFFEE ROASTERS NYC (12.50 USD)", "COFFEE ROASTERS NYC"},
		{"email and decimal amount", "Rent jane@example.com 1200.00", "Rent"},
		{"card number", "CARD 4111111111111111 SHELL", "CARD SHELL"},
		{"decimal comma", "Market 1.234,50 Oslo", "Market Oslo"},
		{"a number on its own is dropped", "Store 24 Berlin", "Store Berlin"},
		{"integer amount", "Rent 50", "Rent"},
		{"negative amount", "Refund -5", "Refund"},
		{"positive amount", "Transfer +100", "Transfer"},
		{"signed decimal amount", "Taxi -12.50", "Taxi"},
		{"minus sign amount", "Cafe −45", "Cafe"},
		{"day and month with a slash", "POS 12/06 STARBUCKS", "POS STARBUCKS"},
		{"day and month with a dot", "POS 06.12 STARBUCKS", "POS STARBUCKS"},
		{"day and month with a hyphen", "POS 06-12 STARBUCKS", "POS STARBUCKS"},
		{"day and short month", "Taxi 6 Dec", "Taxi"},
		{"short month and day", "Taxi Dec 6", "Taxi"},
		{"numbered and ordinal words", "Order #12 on the 6th", "Order on the"},
		{"a number joined to letters stays", "7-Eleven A1 Shop", "7-Eleven A1 Shop"},
		{"month name date, en", "Purchase December 6, 2026", "Purchase"},
		{"day month year", "Taxi 26 Nov 2026", "Taxi"},
		{"month day", "Cafe Nov 26", "Cafe"},
		{"german date", "Miete 6. Dezember", "Miete"},
		{"russian genitive date", "Аренда 6 декабря", "Аренда"},
		{"ukrainian date", "Оренда 6 грудня 2026", "Оренда"},
		{"spanish date", "Compra 6 de diciembre", "Compra"},
		{"portuguese date with year", "Loja 6 de dezembro de 2026", "Loja"},
		{"a connector not in a date stays", "Casa de Pasta 12", "Casa de Pasta"},
		{"chinese date", "星巴克 12月6日", "星巴克"},
		{"a month word without a number stays", "May Street Bakery", "May Street Bakery"},
		{"spaces collapse", "  A    B  ", "A B"},
		{"empty", "", ""},
		{"arabic-indic digit run", "Shop ١٢٣٤٥ Cairo", "Shop Cairo"},
		{"fullwidth digit run", "Shop １２３４５ Tokyo", "Shop Tokyo"},
		{"iso date", "Shop 2024-05-01 Oslo", "Shop Oslo"},
		{"dotted date", "Shop 01.05.2024 Oslo", "Shop Oslo"},
		{"hyphenated short-year date", "CARD PURCHASE 12-06-26 SHOP", "CARD PURCHASE SHOP"},
		{"hyphenated long-year date", "Shop 01-05-2024 Oslo", "Shop Oslo"},
		{"bracket emptied by stripping", "COFFEE (12.50)", "COFFEE"},
		{"symbol-only bracket", "(€12.50)", ""},
		{"bracket with a word stays", "COFFEE (Main St)", "COFFEE (Main St)"},
		{"only numbers", "123456 12.50", ""},
		{"integer before a code", "COFFEE 12 USD", "COFFEE"},
		{"amount mid-text", "Transfer 500 EUR to John", "Transfer to John"},
		{"symbol before", "$45 Uber", "Uber"},
		{"symbol after", "Uber 45$", "Uber"},
		{"code before, no space", "Taxi EUR45 Paris", "Taxi Paris"},
		{"code after a decimal", "Market 12.50 USD", "Market"},
		{"lower-case code", "coffee 12 usd", "coffee"},
		{"thousands group", "Rent 1 200 RUB May", "Rent May"},
		{"symbol and decimals", "Cafe €3,40", "Cafe"},
		{"no currency next to it", "Route 66 Inn", "Route Inn"},
		{"code word without a number", "USD Exchange", "USD Exchange"},
		{"email holding a code and digit", "pay john.doe@usd5.com", "pay"},
		{"email holding an amount, then an amount", "Refund jane@eur10.de 12 EUR", "Refund"},
	}
	for _, tc := range cases {
		if got := merchantText(tc.in); got != tc.want {
			t.Errorf("%s: merchantText(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
	long := merchantText(strings.Repeat("é", 150))
	if n := len([]rune(long)); n != 100 {
		t.Errorf("long text runes = %d, want 100", n)
	}
}

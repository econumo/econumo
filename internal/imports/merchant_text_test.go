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
		{"short digits stay", "Store 24 Berlin", "Store 24 Berlin"},
		{"spaces collapse", "  A    B  ", "A B"},
		{"empty", "", ""},
		{"arabic-indic digit run", "Shop ١٢٣٤٥ Cairo", "Shop Cairo"},
		{"fullwidth digit run", "Shop １２３４５ Tokyo", "Shop Tokyo"},
		{"iso date", "Shop 2024-05-01 Oslo", "Shop Oslo"},
		{"dotted date", "Shop 01.05.2024 Oslo", "Shop Oslo"},
		{"bracket emptied by stripping", "COFFEE (12.50)", "COFFEE"},
		{"symbol-only bracket", "(€12.50)", ""},
		{"bracket with a word stays", "COFFEE (Main St)", "COFFEE (Main St)"},
		{"only numbers", "123456 12.50", ""},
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

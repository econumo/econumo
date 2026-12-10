// Package moneyfmt renders decimal amounts through a user's number-format recipe.
// The SPA applies the same rules (web/src/lib/money.ts); money_vectors.json pins both.
package moneyfmt

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Recipe struct {
	Locale      string `json:"locale"`
	Decimal     string `json:"decimal"`
	Group       string `json:"group"`
	GroupSizes  []int  `json:"groupSizes"`
	MinGrouping int    `json:"minGrouping"`
	Symbol      string `json:"symbol"`
	Space       bool   `json:"space"`
}

const (
	SymbolBefore = "before"
	SymbolAfter  = "after"
)

var (
	localePattern = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?-([A-Z]{2}|\d{3})$`)
	groupMarks    = []string{",", ".", " ", " ", " ", "'", "’", ""}
)

// Parse requires all seven keys with their exact spelling: encoding/json alone
// would accept "SPACE" and silently default a missing key.
func Parse(raw string) (Recipe, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil || len(fields) != 7 {
		return Recipe{}, false
	}
	var r Recipe
	targets := map[string]any{
		"locale":      &r.Locale,
		"decimal":     &r.Decimal,
		"group":       &r.Group,
		"groupSizes":  &r.GroupSizes,
		"minGrouping": &r.MinGrouping,
		"symbol":      &r.Symbol,
		"space":       &r.Space,
	}
	for key, target := range targets {
		v, present := fields[key]
		if !present || string(v) == "null" {
			return Recipe{}, false
		}
		if err := json.Unmarshal(v, target); err != nil {
			return Recipe{}, false
		}
	}
	if r.Validate() != nil {
		return Recipe{}, false
	}
	return r, true
}

func (r Recipe) Validate() error {
	if len(r.Locale) > 35 || !localePattern.MatchString(r.Locale) {
		return errors.New("invalid locale")
	}
	if r.Decimal != "." && r.Decimal != "," {
		return errors.New("invalid decimal mark")
	}
	if !slices.Contains(groupMarks, r.Group) {
		return errors.New("invalid group mark")
	}
	if r.Decimal == r.Group {
		return errors.New("decimal and group marks must differ")
	}
	if !slices.Equal(r.GroupSizes, []int{3}) && !slices.Equal(r.GroupSizes, []int{3, 2}) {
		return errors.New("invalid group sizes")
	}
	if r.MinGrouping != 1 && r.MinGrouping != 2 {
		return errors.New("invalid minimum grouping")
	}
	if r.Symbol != SymbolBefore && r.Symbol != SymbolAfter {
		return errors.New("invalid symbol position")
	}
	return nil
}

func (r Recipe) JSON() string {
	b, err := json.Marshal(r)
	if err != nil {
		return ""
	}
	return string(b)
}

// Label drops control and bidirectional-format characters so a stored symbol
// cannot reorder or hide surrounding text; an empty result falls back to the code.
func Label(symbol, code string) string {
	cleaned := strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == utf8.RuneError {
			return -1
		}
		return c
	}, symbol)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return code
	}
	return cleaned
}

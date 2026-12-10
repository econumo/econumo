package moneyfmt

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/shared/vo"
)

type vector struct {
	Name     string `json:"name"`
	Amount   string `json:"amount"`
	Recipe   Recipe `json:"recipe"`
	Symbol   string `json:"symbol"`
	Code     string `json:"code"`
	Decimals int    `json:"decimals"`
	Signed   bool   `json:"signed"`
	Want     string `json:"want"`
}

func TestVectors(t *testing.T) {
	raw, err := os.ReadFile("../../../web/src/lib/money_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []vector
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) == 0 {
		t.Fatal("no vectors")
	}
	for _, c := range vectors {
		t.Run(c.Name, func(t *testing.T) {
			if err := c.Recipe.Validate(); err != nil {
				t.Fatalf("recipe invalid: %v", err)
			}
			got := Format(vo.NewDecimal(c.Amount), c.Recipe, Label(c.Symbol, c.Code), c.Decimals, c.Signed)
			if got != c.Want {
				t.Fatalf("got %+q want %+q", got, c.Want)
			}
		})
	}
}

const canonical = `{"locale":"en-US","decimal":".","group":",","groupSizes":[3],"minGrouping":1,"symbol":"before","space":false}`

func TestParse(t *testing.T) {
	r, ok := Parse(canonical)
	if !ok {
		t.Fatal("canonical rejected")
	}
	if r.JSON() != canonical {
		t.Fatalf("round trip: %s", r.JSON())
	}
	if _, ok := Parse(`{"locale":"sr-Latn-RS","decimal":",","group":".","groupSizes":[3,2],"minGrouping":2,"symbol":"after","space":true}`); !ok {
		t.Fatal("sr-Latn-RS rejected")
	}

	bad := map[string]string{
		"upper-case key":     strings.Replace(canonical, `"space"`, `"SPACE"`, 1),
		"null space":         strings.Replace(canonical, `"space":false`, `"space":null`, 1),
		"null group":         strings.Replace(canonical, `"group":","`, `"group":null`, 1),
		"extra key":          strings.Replace(canonical, `"space":false`, `"space":false,"x":1`, 1),
		"missing space":      strings.Replace(canonical, `,"space":false`, ``, 1),
		"decimal == group":   strings.Replace(canonical, `"group":","`, `"group":"."`, 1),
		"groupSizes [2]":     strings.Replace(canonical, `[3]`, `[2]`, 1),
		"long locale":        strings.Replace(canonical, `en-US`, `en-Latn-`+strings.Repeat("A", 28), 1),
		"bad group":          strings.Replace(canonical, `"group":","`, `"group":"x"`, 1),
		"bad minGrouping":    strings.Replace(canonical, `"minGrouping":1`, `"minGrouping":3`, 1),
		"bad symbol":         strings.Replace(canonical, `"before"`, `"middle"`, 1),
		"space as string":    strings.Replace(canonical, `"space":false`, `"space":"no"`, 1),
		"garbage":            `nope`,
		"empty":              ``,
		"json null":          `null`,
		"array":              `[]`,
		"lowercase region":   strings.Replace(canonical, `en-US`, `en-us`, 1),
		"locale no region":   strings.Replace(canonical, `en-US`, `en`, 1),
		"groupSizes [3,2,2]": strings.Replace(canonical, `[3]`, `[3,2,2]`, 1),
	}
	for name, s := range bad {
		if _, ok := Parse(s); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLabel(t *testing.T) {
	cases := []struct{ symbol, code, want string }{
		{" $ ", "USD", "$"},
		{"", "USD", "USD"},
		{"​", "XYZ", "XYZ"},
		{"�", "XYZ", "XYZ"},
	}
	for _, c := range cases {
		if got := Label(c.symbol, c.code); got != c.want {
			t.Errorf("Label(%q,%q)=%q want %q", c.symbol, c.code, got, c.want)
		}
	}
}

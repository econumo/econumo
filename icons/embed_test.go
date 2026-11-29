package icons_test

import (
	"regexp"
	"testing"

	"github.com/econumo/econumo/icons"
)

func TestNames(t *testing.T) {
	if len(icons.Names) == 0 {
		t.Fatal("empty catalogue")
	}
	ligature := regexp.MustCompile(`^[a-z0-9_]+$`)
	seen := map[string]bool{}
	for _, n := range icons.Names {
		if !ligature.MatchString(n) {
			t.Errorf("%q is not a ligature name", n)
		}
		if seen[n] {
			t.Errorf("%q is listed twice", n)
		}
		seen[n] = true
	}
}

func TestCatalogueFitsOneChoice(t *testing.T) {
	if len(icons.Names) > 255 {
		t.Fatalf("%d names; the AI choice options hold at most 255", len(icons.Names))
	}
}

func TestEveryIconHasADescription(t *testing.T) {
	names := map[string]bool{}
	for _, n := range icons.Names {
		names[n] = true
		if icons.Descriptions[n] == "" {
			t.Errorf("%q has no description", n)
		}
	}
	for n := range icons.Descriptions {
		if !names[n] {
			t.Errorf("description for %q, which is not in the catalogue", n)
		}
	}
}

func TestIconNamesAreValidOptionKeys(t *testing.T) {
	key := regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	for _, n := range icons.Names {
		if !key.MatchString(n) {
			t.Errorf("%q is not a valid option key", n)
		}
	}
}

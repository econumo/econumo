package model

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/shared/errs"
)

func TestValidateDescription(t *testing.T) {
	if err := ValidateDescription(strings.Repeat("я", DescriptionMaxRunes)); err != nil {
		t.Fatalf("at the cap (counted in characters, not bytes): %v", err)
	}
	ve, ok := errs.AsValidation(ValidateDescription(strings.Repeat("a", DescriptionMaxRunes+1)))
	if !ok || ve.Fields[0].Key != "description" || ve.Fields[0].Code != errs.CodeTooLong {
		t.Fatalf("over the cap: want description too_long, got %+v", ve)
	}
}

func TestTruncateDescription(t *testing.T) {
	short := "note"
	if got := TruncateDescription(short); got != short {
		t.Fatalf("short note changed: %q", got)
	}
	got := TruncateDescription(strings.Repeat("я", DescriptionMaxRunes+5))
	if n := utf8.RuneCountInString(got); n != DescriptionMaxRunes || !utf8.ValidString(got) {
		t.Fatalf("want %d valid characters, got %d", DescriptionMaxRunes, n)
	}
}

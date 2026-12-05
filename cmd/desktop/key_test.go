package main

import (
	"regexp"
	"testing"
)

func TestNewDesktopKey_RandomAndURLSafe(t *testing.T) {
	a, err := newDesktopKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := newDesktopKey()
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("two keys are equal")
	}
	if len(a) != 43 || !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(a) {
		t.Fatalf("unexpected key shape %q", a)
	}
}

func TestWindowURL_CarriesKeyInFragment(t *testing.T) {
	if got, want := windowURL("47000", "abc"), "http://127.0.0.1:47000/#desktop-key=abc"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

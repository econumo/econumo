//go:build darwin && cgo

package main

import (
	"strings"
	"testing"
)

func TestDataDirBase_IgnoresHOME(t *testing.T) {
	want, err := dataDirBase()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(want, "/Library/Application Support") {
		t.Fatalf("base %q", want)
	}

	t.Setenv("HOME", t.TempDir())
	if got, err := dataDirBase(); err != nil || got != want {
		t.Fatalf("HOME set: %q %v, want %q", got, err, want)
	}

	t.Setenv("HOME", "")
	if got, err := dataDirBase(); err != nil || got != want {
		t.Fatalf("HOME empty: %q %v, want %q", got, err, want)
	}
}

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStartupLocation(t *testing.T) {
	cases := []struct {
		name       string
		file       string
		db         bool
		want       location
		wantChoose bool
	}{
		{"saved cloud", `{"location":"cloud"}`, false, locationCloud, false},
		{"saved local", `{"location":"local"}`, false, locationLocal, false},
		{"none with db", "", true, locationLocal, false},
		{"none no db", "", false, "", true},
		{"corrupt no db", `{nope`, false, "", true},
		{"corrupt with db", `{nope`, true, locationLocal, false},
		{"unknown value", `{"location":"mars"}`, false, "", true},
		{"saved cloud with db", `{"location":"cloud"}`, true, locationCloud, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.file != "" {
				writeFile(t, dir, "location.json", c.file)
			}
			if c.db {
				writeFile(t, dir, "econumo.sqlite", "")
			}
			got, choose := startupLocation(dir)
			if got != c.want || choose != c.wantChoose {
				t.Errorf("got (%q, %v), want (%q, %v)", got, choose, c.want, c.wantChoose)
			}
		})
	}
}

func TestSaveLocationAtomic(t *testing.T) {
	dir := t.TempDir()
	if err := saveLocation(dir, locationCloud); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "location.json"))
	if string(data) != `{"location":"cloud"}` {
		t.Errorf("file = %q", data)
	}
	if err := saveLocation(dir, locationLocal); err != nil {
		t.Fatal(err)
	}
	if l, ok, err := loadLocation(dir); err != nil || !ok || l != locationLocal {
		t.Errorf("load = %q, %v, %v", l, ok, err)
	}
	if err := saveLocation(dir, "mars"); err == nil {
		t.Error("unknown value saved")
	}
	if l, _, _ := loadLocation(dir); l != locationLocal {
		t.Errorf("unknown value changed the file: %q", l)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("leftover files: %v", entries)
	}
}

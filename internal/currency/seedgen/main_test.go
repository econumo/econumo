package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRunReproducesTheMigrationAndRefusesToOverwrite(t *testing.T) {
	out := t.TempDir()
	if err := run("codes.txt", out); err != nil {
		t.Fatal(err)
	}
	for _, engine := range []string{"sqlite", "pgsql"} {
		got, err := os.ReadFile(filepath.Join(out, engine, version+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("..", "..", "infra", "storage", "migrations", engine, version+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: output differs from the committed migration", engine)
		}
	}
	if err := run("codes.txt", out); err == nil {
		t.Error("run overwrote existing files")
	}
}

func TestReadCodesRejectsBadLines(t *testing.T) {
	for name, line := range map[string]string{
		"fields": "EUR 01a295bd-bbcc-7334-871e-090b0039ad02 e282ac\n",
		"hex":    "EUR 01a295bd-bbcc-7334-871e-090b0039ad02 zz 2\n",
		"utf8":   "EUR 01a295bd-bbcc-7334-871e-090b0039ad02 ff 2\n",
		"digits": "EUR 01a295bd-bbcc-7334-871e-090b0039ad02 e282ac two\n",
	} {
		path := filepath.Join(t.TempDir(), "codes.txt")
		if err := os.WriteFile(path, []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readCodes(path); err == nil {
			t.Errorf("%s: accepted %q", name, line)
		}
	}
	if _, err := readCodes(filepath.Join(t.TempDir(), "missing.txt")); err == nil {
		t.Error("accepted a missing file")
	}
}

func TestPgsqlSymbolEscapes(t *testing.T) {
	for in, want := range map[string]string{
		"$":     "'$'",
		"€":     `U&'\20AC'`,
		"a'€\\": `U&'a''\20AC\\'`,
		"𝄞":     `U&'\+01D11E'`,
	} {
		if got := pgsqlDialect.symbol(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
	if got := sqliteDialect.symbol("€"); got != "CAST(X'E282AC' AS TEXT)" {
		t.Errorf("sqlite euro: %s", got)
	}
}

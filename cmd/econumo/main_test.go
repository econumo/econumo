package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDotEnv_ParseErrorIsValueFree(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("ECONUMO_NOTIFY_URL=\"telegram://123:SENTINELSECRET@telegram\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	buf := &bytes.Buffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	loadDotEnv()

	if !strings.Contains(buf.String(), "failed to load .env") {
		t.Fatalf("expected a parse warning, got %q", buf.String())
	}
	if strings.Contains(buf.String(), "SENTINELSECRET") {
		t.Fatalf("log leaks the value: %s", buf.String())
	}
}

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/web/router"
)

func TestLoadDotEnv_ParseErrorIsValueFree(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("ECONUMO_NOTIFY_TELEGRAM_TOKEN=\"123:SENTINELSECRET\n"), 0o600); err != nil {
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

func TestWebPushKeyCommand(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "econumo")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	for _, args := range [][]string{{"notify:webpush-key", "-vvv"}, {"-vvv", "notify:webpush-key"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			run := exec.Command(bin, args...)
			run.Dir = t.TempDir()
			// a .env next to the binary must not be loaded or logged about
			if err := os.WriteFile(filepath.Join(run.Dir, ".env"), []byte("PORT=1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			run.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + run.Dir}
			var stdout, stderr bytes.Buffer
			run.Stdout, run.Stderr = &stdout, &stderr
			if err := run.Run(); err != nil {
				t.Fatalf("exit: %v, stderr %q", err, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr: %q", stderr.String())
			}
			lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
			if len(lines) != 2 {
				t.Fatalf("stdout: %q", stdout.String())
			}
			priv, ok1 := strings.CutPrefix(lines[0], "Private key: ")
			pub, ok2 := strings.CutPrefix(lines[1], "Public key: ")
			if !ok1 || !ok2 {
				t.Fatalf("stdout: %q", stdout.String())
			}
			k, err := config.ParseWebPushKey(priv)
			if err != nil {
				t.Fatal(err)
			}
			if webpush.PublicKeyB64(k) != pub {
				t.Fatal("public key does not match the private key")
			}
		})
	}
}

type stubPinger struct{ err error }

func (s stubPinger) Ping(context.Context) error { return s.err }

func TestHealthcheckCommand(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"database up", nil, 0},
		{"database down", errors.New("connection refused"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(router.New(router.Deps{SPA: fstest.MapFS{}, DB: stubPinger{tc.err}}))
			defer srv.Close()
			t.Setenv("PORT", srv.URL[strings.LastIndex(srv.URL, ":")+1:])
			if got := healthcheck(); got != tc.want {
				t.Fatalf("exit code %d, want %d", got, tc.want)
			}
		})
	}
}

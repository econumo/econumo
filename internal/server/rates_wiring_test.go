package server_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
)

func fakeFrankfurter(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v2/rates" || r.URL.Query().Get("base") != "USD" {
			http.NotFound(w, r)
			return
		}
		today := time.Now().UTC().Format("2006-01-02")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `[{"date":%q,"base":"USD","quote":"EUR","rate":0.9},{"date":%q,"base":"USD","quote":"GBP","rate":0.8}]`, today, today)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func countRates(t *testing.T, db *dbtest.DB) int {
	t.Helper()
	var n int
	if err := db.Raw.QueryRow(`SELECT COUNT(*) FROM currencies_rates`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRatesWiring_FrankfurterUpdaterRuns(t *testing.T) {
	srv, hits := fakeFrankfurter(t)
	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	cfg.CurrencyProvider = "frankfurter"
	cfg.CurrencyProviderURL = srv.URL
	cfg.CurrencyUpdateIntervalDays = 1

	_, _, workers, err := server.Build(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workers.Rates.StartPolling(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for countRates(t, db) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("no rates stored; provider hits = %d", hits.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRatesWiring_IntervalZeroDisablesUpdater(t *testing.T) {
	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	cfg.CurrencyProvider = "frankfurter"
	cfg.CurrencyProviderURL = "http://127.0.0.1:1"
	cfg.CurrencyUpdateIntervalDays = 0

	_, _, workers, err := server.Build(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)})
	if err != nil {
		t.Fatal(err)
	}
	if workers.Rates.Enabled() {
		t.Fatal("interval 0 must leave the rate updater disabled")
	}
}

// The updater logs a failed fetch at WARN; with Open Exchange Rates the key
// rides in the request URL, so that WARN must not carry it.
func TestRatesWiring_FailedFetchWarnHidesTheKey(t *testing.T) {
	const key = "oxr-secret-key-4815162342"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("response writer cannot hijack")
			return
		}
		conn, _, err := hj.Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)

	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	cfg.CurrencyProvider = "openexchangerates"
	cfg.CurrencyProviderURL = srv.URL
	cfg.CurrencyAPIKey = key
	cfg.CurrencyUpdateIntervalDays = 1

	var mu sync.Mutex
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{mu: &mu, w: &buf}, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	_, _, workers, err := server.Build(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workers.Rates.StartPolling(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		out := buf.String()
		mu.Unlock()
		if strings.Contains(out, "rate updater: load failed") {
			if strings.Contains(out, key) {
				t.Fatalf("the WARN carries the key: %q", out)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no load-failed WARN; logs %q", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestRatesWiring_ECBWithEURBaseBoots(t *testing.T) {
	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	cfg.CurrencyProvider = "ecb"
	cfg.CurrencyProviderURL = "http://127.0.0.1:1"
	cfg.CurrencyBase = "EUR"
	cfg.CurrencyUpdateIntervalDays = 1
	if _, _, _, err := server.Build(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}); err != nil {
		t.Fatalf("Build with ecb and base EUR: %v", err)
	}
}

func TestRatesWiring_UnknownProviderFails(t *testing.T) {
	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	cfg.CurrencyProvider = "nope"
	if _, _, _, err := server.Build(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}); err == nil {
		t.Fatal("Build with an unknown provider must fail")
	}
}

func TestRatesWiring_NoIntervalWithoutTokenWarn(t *testing.T) {
	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	cfg.CurrencyProvider = "frankfurter"
	cfg.CurrencyProviderURL = "http://127.0.0.1:1"
	cfg.CurrencyUpdateIntervalDays = 1
	msgs := captureWarns(t)
	if _, _, _, err := server.Build(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}); err != nil {
		t.Fatal(err)
	}
	for _, m := range *msgs {
		if m == "ECONUMO_CURRENCY_UPDATE_INTERVAL is set but OPEN_EXCHANGE_RATES_TOKEN is empty; in-process rate updates are disabled" {
			t.Fatalf("stale WARN still logged: %q", m)
		}
	}
}

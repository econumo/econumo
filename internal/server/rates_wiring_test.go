package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	srv, hits := fakeFrankfurter(t)
	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	cfg.CurrencyProvider = "frankfurter"
	cfg.CurrencyProviderURL = srv.URL
	cfg.CurrencyUpdateIntervalDays = 0

	_, _, workers, err := server.Build(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workers.Rates.StartPolling(ctx)
	time.Sleep(200 * time.Millisecond)
	if n := hits.Load(); n != 0 {
		t.Fatalf("provider hits = %d, want 0 with the interval off", n)
	}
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

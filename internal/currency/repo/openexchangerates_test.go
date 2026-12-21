package repo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fixedNow returns a now func pinned to d (for latest-vs-historical selection).
func fixedNow(d time.Time) func() time.Time { return func() time.Time { return d } }

// TestLoad_ParsesAndSelectsEndpoint verifies request construction (endpoint by
// date, app_id/base/symbols query) and response mapping (rates -> RateInput with
// 8-digit decimal strings and the timestamp's date at midnight).
func TestLoad_ParsesAndSelectsEndpoint(t *testing.T) {
	today := time.Date(2025, 4, 10, 9, 0, 0, 0, time.UTC)
	// 2025-04-09 12:00:00 UTC -> the published date must collapse to 2025-04-09.
	ts := time.Date(2025, 4, 9, 12, 0, 0, 0, time.UTC).Unix()

	var gotPath, gotAppID, gotBase, gotSymbols, gotAlternative string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAppID = r.URL.Query().Get("app_id")
		gotBase = r.URL.Query().Get("base")
		gotSymbols = r.URL.Query().Get("symbols")
		gotAlternative = r.URL.Query().Get("show_alternative")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"timestamp":` + strconv.FormatInt(ts, 10) + `,"base":"USD","rates":{"EUR":0.92,"GBP":0.8}}`))
	}))
	defer srv.Close()

	l := NewLoader("test-token", fixedNow(today))
	l.baseURL = srv.URL

	// Historical date (not today) -> /historical/<date>.json.
	histDate := time.Date(2025, 4, 9, 0, 0, 0, 0, time.UTC)
	rates, err := l.Load(context.Background(), histDate, "USD", []string{"EUR", "GBP"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if gotPath != "/historical/2025-04-09.json" {
		t.Errorf("endpoint path = %q, want /historical/2025-04-09.json", gotPath)
	}
	if gotAppID != "test-token" || gotBase != "USD" {
		t.Errorf("query app_id=%q base=%q", gotAppID, gotBase)
	}
	if gotSymbols != "EUR,GBP" {
		t.Errorf("symbols = %q, want EUR,GBP", gotSymbols)
	}
	if gotAlternative != "1" {
		t.Errorf("show_alternative = %q, want 1", gotAlternative)
	}

	byCode := map[string]string{}
	for _, r := range rates {
		if r.Base != "USD" {
			t.Errorf("rate %s base = %q, want USD", r.Code, r.Base)
		}
		if !r.Date.Equal(time.Date(2025, 4, 9, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("rate %s date = %v, want 2025-04-09 midnight", r.Code, r.Date)
		}
		byCode[r.Code] = r.Rate
	}
	if byCode["EUR"] != "0.92000000" {
		t.Errorf("EUR rate = %q, want 0.92000000", byCode["EUR"])
	}
	if byCode["GBP"] != "0.80000000" {
		t.Errorf("GBP rate = %q, want 0.80000000", byCode["GBP"])
	}

	// today's date -> /latest.json.
	if _, err := l.Load(context.Background(), today, "USD", nil); err != nil {
		t.Fatalf("Load(latest): %v", err)
	}
	if gotPath != "/latest.json" {
		t.Errorf("endpoint path = %q, want /latest.json", gotPath)
	}
}

// TestLoad_MissingToken returns a clear error and makes no request.
func TestLoad_MissingToken(t *testing.T) {
	l := NewLoader("", fixedNow(time.Now()))
	_, err := l.Load(context.Background(), time.Now(), "USD", nil)
	if err == nil || !strings.Contains(err.Error(), "OPEN_EXCHANGE_RATES_TOKEN") {
		t.Fatalf("want OPEN_EXCHANGE_RATES_TOKEN error, got %v", err)
	}
}

// TestLoad_NonOKError names the status and never the provider's body, which can
// echo the App ID.
func TestLoad_NonOKError(t *testing.T) {
	const key = "secret-app-id-123"
	cases := []struct {
		name, body string
		status     int
		want       string // the error's exact text
	}{
		{"identifier and hint", `{"error":true,"message":"invalid_app_id","description":"` + key + ` is not valid"}`, http.StatusUnauthorized,
			"open exchange rates request failed (401: invalid_app_id): check the App ID"},
		{"missing app id", `{"error":true,"message":"missing_app_id"}`, http.StatusUnauthorized,
			"open exchange rates request failed (401: missing_app_id): check the App ID"},
		{"identifier without hint", `{"error":true,"message":"not_allowed","description":"Upgrade ` + key + `"}`, http.StatusForbidden,
			"open exchange rates request failed (403: not_allowed)"},
		{"invalid base", `{"error":true,"message":"invalid_base"}`, http.StatusBadRequest,
			"open exchange rates request failed (400: invalid_base)"},
		{"unmatched message dropped", `{"error":true,"message":"Bad ` + key + `"}`, http.StatusUnauthorized,
			"open exchange rates request failed (401): check the App ID"},
		{"identifier-shaped key dropped", `{"error":true,"message":"secretkey"}`, http.StatusForbidden,
			"open exchange rates request failed (403)"},
		{"no JSON", `<html>` + key + `</html>`, http.StatusForbidden,
			"open exchange rates request failed (403)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			l := NewLoader(key, fixedNow(time.Now()))
			l.baseURL = srv.URL
			_, err := l.Load(context.Background(), time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), "USD", nil)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if strings.Contains(logs.String(), key) {
				t.Errorf("a log record holds the key: %s", logs.String())
			}
		})
	}
}

func TestLoad_TransportErrorHidesKey(t *testing.T) {
	const key = "secret-app-id-123"
	logs := captureLogs(t)
	l := NewLoader(key, fixedNow(time.Now()))
	l.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed for " + r.URL.String() + " app_id=" + key)
	})}
	_, err := l.Load(context.Background(), time.Now(), "USD", []string{"EUR"})
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), key) {
		t.Errorf("error carries the key: %v", err)
	}
	for e := errors.Unwrap(err); e != nil; e = errors.Unwrap(e) {
		if strings.Contains(e.Error(), key) {
			t.Errorf("a wrapped error carries the key: %v", e)
		}
	}
	if strings.Contains(logs.String(), key) {
		t.Errorf("a log record holds the key: %s", logs.String())
	}
}

func TestLoad_CancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l := NewLoader("key", fixedNow(time.Now()))
	l.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, r.Context().Err()
	})}
	if _, err := l.Load(ctx, time.Now(), "USD", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

type failingBody struct{ msg string }

func (b failingBody) Read([]byte) (int, error) { return 0, errors.New(b.msg) }
func (failingBody) Close() error               { return nil }

func TestNewRateLoader_OpenExchangeRates(t *testing.T) {
	const key = "secret-app-id-123"
	logs := captureLogs(t)
	today := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

	var paths []string
	var bases []string
	body := `{"timestamp":` + strconv.FormatInt(today.Unix(), 10) + `,"base":"USD","rates":{"EUR":0.93}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		bases = append(bases, r.URL.Query().Get("base"))
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	rl, err := NewRateLoader("openexchangerates", srv.URL, key, fixedNow(today))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rl.Load(context.Background(), today, "USD", []string{"EUR"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rl.Load(context.Background(), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "EUR", []string{"USD"}); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || paths[0] != "/api/latest.json" || paths[1] != "/api/historical/2026-12-01.json" {
		t.Errorf("paths = %v", paths)
	}
	if bases[0] != "USD" || bases[1] != "EUR" {
		t.Errorf("bases = %v", bases)
	}

	body = `{"timestamp":1,"base":"USD","rates":{"EUR":` + key + `}}`
	_, err = rl.Load(context.Background(), today, "USD", nil)
	if err == nil || strings.Contains(err.Error(), key) {
		t.Errorf("malformed JSON: want an error without the key, got %v", err)
	}

	rl.(*Loader).client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: failingBody{msg: "read " + key + " failed"}, Header: http.Header{}, Request: r}, nil
	})}
	_, err = rl.Load(context.Background(), today, "USD", nil)
	if err == nil || strings.Contains(err.Error(), key) {
		t.Errorf("body read failure: want an error without the key, got %v", err)
	}
	if strings.Contains(logs.String(), key) {
		t.Errorf("a log record holds the key: %s", logs.String())
	}
}

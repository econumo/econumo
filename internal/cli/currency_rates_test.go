package cli

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

type countingServer struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

func (s *countingServer) count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

func newCountingServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *countingServer {
	t.Helper()
	s := &countingServer{hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func rateDSN(scheme string, srv *httptest.Server) string {
	return scheme + "://" + strings.TrimPrefix(srv.URL, "http://") + "?insecure=true"
}

func TestCurrencyUpdateRates_ConfiguredProvider(t *testing.T) {
	dbPath := cliEnvDB(t)
	srv := newCountingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/rates" || r.URL.Query().Get("base") != "USD" {
			http.NotFound(w, r)
			return
		}
		// The provider files rows under its publication dates, which lag today.
		fmt.Fprintf(w, `[{"date":%q,"base":"USD","quote":"EUR","rate":0.9},{"date":%q,"base":"USD","quote":"GBP","rate":0.8}]`,
			time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02"), time.Now().UTC().AddDate(0, 0, -3).Format("2006-01-02"))
	})
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "")
	t.Setenv("ECONUMO_CURRENCY_DSN", rateDSN("frankfurter", srv.Server))

	code, stdout, stderr := runApp(t, "currency:update-rates")
	if code != 0 || !strings.Contains(stdout, "Loaded 2 rate(s); updated 2") {
		t.Fatalf("currency:update-rates = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if srv.count("/v2/rates") != 1 {
		t.Fatalf("provider hits = %v", srv.hits)
	}
	var n int
	if err := deletionTestDB(t, dbPath).QueryRow(`SELECT COUNT(*) FROM currencies_rates`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("stored rates = %d (%v), want 2", n, err)
	}
	if dates := storedRateDates(t, dbPath); len(dates) != 1 || dates[0] != time.Now().UTC().Format("2006-01-02") {
		t.Errorf("stored dates = %v, want only today", dates)
	}
	last, ok := lastFetchAt(t, dbPath)
	if !ok {
		t.Fatal("currency:update-rates for today did not record the fetch")
	}
	if age := time.Since(last); age < -time.Minute || age > time.Minute {
		t.Errorf("rates.last_fetch_at = %v, want about now", last)
	}
}

func lastFetchAt(t *testing.T, dbPath string) (time.Time, bool) {
	t.Helper()
	var v string
	err := deletionTestDB(t, dbPath).QueryRow(`SELECT value FROM instance_settings WHERE key = 'rates.last_fetch_at'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse("2006-01-02 15:04:05", v)
	if err != nil {
		t.Fatalf("rates.last_fetch_at %q: %v", v, err)
	}
	return at, true
}

func storedRateDates(t *testing.T, dbPath string) []string {
	t.Helper()
	rows, err := deletionTestDB(t, dbPath).Query(`SELECT DISTINCT substr(published_at, 1, 10) FROM currencies_rates ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		out = append(out, d)
	}
	return out
}

// A past date is history: the provider's own date is kept (the ECB's Friday for a Saturday).
func TestCurrencyUpdateRates_PastDateDoesNotMarkAFetch(t *testing.T) {
	dbPath := cliEnvDB(t)
	srv := newCountingServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"date":"2020-01-14","base":"USD","quote":"EUR","rate":0.9}]`)
	})
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "")
	t.Setenv("ECONUMO_CURRENCY_DSN", rateDSN("frankfurter", srv.Server))

	code, stdout, stderr := runApp(t, "currency:update-rates", "2020-01-15")
	if code != 0 || !strings.Contains(stdout, "updated 1") {
		t.Fatalf("currency:update-rates 2020-01-15 = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, ok := lastFetchAt(t, dbPath); ok {
		t.Error("a past date recorded rates.last_fetch_at")
	}
	if dates := storedRateDates(t, dbPath); len(dates) != 1 || dates[0] != "2020-01-14" {
		t.Errorf("stored dates = %v, want the provider's 2020-01-14", dates)
	}
}

func ecbHistoryZip(t *testing.T, csv string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("eurofxref-hist.csv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(csv)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Fixes on weekdays only: 2026-06-06 and 2026-06-07 are a weekend.
func TestCurrencyBackfillRates_ECBWeekend(t *testing.T) {
	dbPath := cliEnvDB(t)
	raw := deletionTestDB(t, dbPath)
	f := fixture.New(t, &dbtest.DB{Raw: raw, Engine: "sqlite"})
	var usd string
	if err := raw.QueryRow(`SELECT id FROM currencies WHERE code = 'USD' AND user_id IS NULL`).Scan(&usd); err != nil {
		t.Fatal(err)
	}
	user := f.User(fixture.User{})
	account := f.Account(fixture.Account{UserID: user, CurrencyID: usd})
	f.Transaction(fixture.Transaction{UserID: user, AccountID: account, Amount: "5", SpentAt: "2026-06-05 12:00:00"})

	zipped := ecbHistoryZip(t, "Date,USD,JPY,\n2026-06-09,1.1009,170.0,\n2026-06-08,1.1008,170.0,\n2026-06-05,1.1005,170.0,\n2026-06-04,1.1004,170.0,\n")
	srv := newCountingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/stats/eurofxref/eurofxref-hist.zip" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(zipped)
	})
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "")
	t.Setenv("ECONUMO_CURRENCY_DSN", rateDSN("ecb", srv.Server))

	code, stdout, stderr := runApp(t, "currency:backfill-rates", "2026-06-05", "2026-06-09", "--daily")
	if code != 0 {
		t.Fatalf("currency:backfill-rates = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, ok := lastFetchAt(t, dbPath); ok {
		t.Error("currency:backfill-rates recorded rates.last_fetch_at")
	}
	for _, line := range []string{
		"2026-06-06  no fix of its own; kept 2026-06-05's rates",
		"2026-06-07  no fix of its own; kept 2026-06-05's rates",
	} {
		if !strings.Contains(stdout, line) {
			t.Errorf("backfill output lacks %q: %q", line, stdout)
		}
	}
	if strings.Contains(stdout, "2026-06-06  stored") || strings.Contains(stdout, "2026-06-07  stored") {
		t.Errorf("a weekend day reads as filled: %q", stdout)
	}
	if strings.Contains(stdout, "one request each") {
		t.Errorf("output still promises one request per date: %q", stdout)
	}
	if n := srv.count("/stats/eurofxref/eurofxref-hist.zip"); n != 1 {
		t.Errorf("history zip fetched %d times, want 1 (hits %v)", n, srv.hits)
	}

	rows, err := raw.Query(`SELECT r.published_at, r.rate FROM currencies_rates r JOIN currencies c ON c.id = r.currency_id WHERE c.code = 'USD' ORDER BY r.published_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var published, rate string
		if err := rows.Scan(&published, &rate); err != nil {
			t.Fatal(err)
		}
		got = append(got, published[:10]+"="+rate)
	}
	want := []string{"2026-06-05=1.1005", "2026-06-08=1.1008", "2026-06-09=1.1009"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("stored USD rates = %v, want %v", got, want)
	}

	code, stdout, stderr = runApp(t, "currency:show-rate-gaps", "2026-06-05", "2026-06-09", "--daily")
	if code != 0 {
		t.Fatalf("currency:show-rate-gaps = %d, stderr %q", code, stderr)
	}
	for _, d := range []string{"2026-06-06", "2026-06-07"} {
		if !strings.Contains(stdout, d+"  missing USD") {
			t.Errorf("gap report lacks the weekend day %s: %q", d, stdout)
		}
	}
	for _, d := range []string{"2026-06-05", "2026-06-08", "2026-06-09"} {
		if strings.Contains(stdout, d+"  missing") {
			t.Errorf("gap report lists the fixed day %s: %q", d, stdout)
		}
	}
}

func TestPrintRateBackfill_KeptWording(t *testing.T) {
	d := func(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }
	cases := []struct {
		r    model.RateBackfill
		want string
	}{
		{model.RateBackfill{Date: d("2026-06-08"), Stored: 3}, "2026-06-08  stored 3 rate(s)\n"},
		{model.RateBackfill{Date: d("2026-06-06"), Stored: 2, NoFix: true, Kept: []model.KeptRates{{From: d("2026-06-05"), Codes: []string{"EUR", "GBP"}}}}, "2026-06-06  no fix of its own; kept 2026-06-05's rates\n"},
		{model.RateBackfill{Date: d("2026-06-08"), Stored: 3, Kept: []model.KeptRates{{From: d("2026-06-05"), Codes: []string{"EUR", "GBP"}}}}, "2026-06-08  stored 3 rate(s); kept 2026-06-05's rates for EUR, GBP\n"},
		{model.RateBackfill{Date: d("2026-06-08"), Stored: 3, Kept: []model.KeptRates{{From: d("2026-06-05"), Codes: []string{"EUR"}}, {From: d("2026-06-04"), Codes: []string{"GBP"}}}}, "2026-06-08  stored 3 rate(s); kept 2026-06-05's rates for EUR; kept 2026-06-04's rates for GBP\n"},
		{model.RateBackfill{Date: d("2026-06-07"), Stored: 2, NoFix: true, Kept: []model.KeptRates{{From: d("2026-06-05"), Codes: []string{"EUR"}}, {From: d("2026-06-04"), Codes: []string{"GBP"}}}}, "2026-06-07  no fix of its own; kept 2026-06-05's rates for EUR; kept 2026-06-04's rates for GBP\n"},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		printRateBackfill(&buf, tc.r)
		if buf.String() != tc.want {
			t.Errorf("printRateBackfill(%+v) = %q, want %q", tc.r, buf.String(), tc.want)
		}
	}
}

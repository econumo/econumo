package repo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const frankfurterSample = `[
 {"date":"2026-12-19","base":"USD","quote":"BTC","rate":0.0000105},
 {"date":"2026-12-21","base":"USD","quote":"EUR","rate":0.93381},
 {"date":"2026-12-19","base":"USD","quote":"GGP","rate":0.7891},
 {"date":"2026-12-19","base":"USD","quote":"XAU","rate":0.00038}
]`

type frankfurterStub struct {
	srv   *httptest.Server
	query url.Values
	path  string
	body  string
}

func newFrankfurterStub(t *testing.T, body string) *frankfurterStub {
	t.Helper()
	s := &frankfurterStub{body: body}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.path = r.URL.Path
		s.query = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(s.body))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func newTestFrankfurter(t *testing.T, s *frankfurterStub) *FrankfurterLoader {
	t.Helper()
	l, err := NewRateLoader("frankfurter", s.srv.URL, "", fixedNow(day(2026, 12, 20).Add(9*time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	return l.(*FrankfurterLoader)
}

func TestFrankfurter_TodayRequestAndRows(t *testing.T) {
	s := newFrankfurterStub(t, frankfurterSample)
	l := newTestFrankfurter(t, s)

	rates, err := l.Load(context.Background(), day(2026, 12, 20), "USD", []string{"EUR", "BTC", "XAU"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.path != "/v2/rates" {
		t.Errorf("path = %q, want /v2/rates", s.path)
	}
	if s.query.Get("base") != "USD" || s.query.Has("quotes") || s.query.Has("symbols") || s.query.Has("date") {
		t.Errorf("query = %v, want only base=USD", s.query)
	}
	got := ratesByCode(t, rates)
	if len(got) != 3 {
		t.Fatalf("got %d rows (%v), want 3", len(got), got)
	}
	if _, ok := got["GGP"]; ok {
		t.Error("GGP was not asked for and must be dropped")
	}
	if eur := got["EUR"]; eur.Rate != "0.93381000" || !eur.Date.Equal(day(2026, 12, 20)) || eur.Base != "USD" {
		t.Errorf("EUR = %+v, want 0.93381000 dated 2026-12-20 base USD", eur)
	}
	if btc := got["BTC"]; !btc.Date.Equal(day(2026, 12, 19)) || btc.Rate != "0.00001050" {
		t.Errorf("BTC = %+v, want dated 2026-12-19", btc)
	}
}

func TestFrankfurter_NoSymbolsKeepsEveryRow(t *testing.T) {
	s := newFrankfurterStub(t, frankfurterSample)
	rates, err := newTestFrankfurter(t, s).Load(context.Background(), day(2026, 12, 20), "USD", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rates) != 4 {
		t.Fatalf("got %d rows, want 4", len(rates))
	}
}

func TestFrankfurter_PastDate(t *testing.T) {
	s := newFrankfurterStub(t, `[{"date":"2026-12-10","base":"EUR","quote":"USD","rate":1.07}]`)
	rates, err := newTestFrankfurter(t, s).Load(context.Background(), day(2026, 12, 10), "EUR", []string{"USD"})
	if err != nil {
		t.Fatal(err)
	}
	if s.query.Get("date") != "2026-12-10" || s.query.Get("base") != "EUR" {
		t.Errorf("query = %v, want base=EUR date=2026-12-10", s.query)
	}
	if len(rates) != 1 || !rates[0].Date.Equal(day(2026, 12, 10)) || rates[0].Base != "EUR" {
		t.Errorf("rates = %+v", rates)
	}
}

func TestFrankfurter_Errors(t *testing.T) {
	cases := map[string]string{
		"other base":     `[{"date":"2026-12-19","base":"EUR","quote":"GBP","rate":0.84}]`,
		"empty":          `[]`,
		"only bad rates": `[{"date":"2026-12-19","base":"USD","quote":"A","rate":100000000},{"date":"2026-12-19","base":"USD","quote":"B","rate":"NaN"},{"date":"2026-12-19","base":"USD","quote":"C","rate":"Inf"},{"date":"2026-12-19","base":"USD","quote":"D","rate":0.000000001}]`,
		"malformed":      `[{"date":"2026-12-19",`,
		"bad date":       `[{"date":"19.12.2026","base":"USD","quote":"EUR","rate":0.9}]`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			s := newFrankfurterStub(t, body)
			if rates, err := newTestFrankfurter(t, s).Load(context.Background(), day(2026, 12, 20), "USD", nil); err == nil {
				t.Fatalf("want an error, got %+v", rates)
			}
		})
	}
}

func TestFrankfurter_BadRatesDropped(t *testing.T) {
	s := newFrankfurterStub(t, `[
	 {"date":"2026-12-19","base":"USD","quote":"EUR","rate":0.93},
	 {"date":"2026-12-19","base":"USD","quote":"A","rate":100000000},
	 {"date":"2026-12-19","base":"USD","quote":"B","rate":"NaN"},
	 {"date":"2026-12-19","base":"USD","quote":"C","rate":"Inf"},
	 {"date":"2026-12-19","base":"USD","quote":"D","rate":0.000000001}]`)
	rates, err := newTestFrankfurter(t, s).Load(context.Background(), day(2026, 12, 20), "USD", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rates) != 1 || rates[0].Code != "EUR" {
		t.Fatalf("rates = %+v, want only EUR", rates)
	}
}

func TestFrankfurter_DuplicateNewestWins(t *testing.T) {
	today := `{"date":"2026-12-20","base":"USD","quote":"EUR","rate":0.91}`
	tomorrow := `{"date":"2026-12-21","base":"USD","quote":"EUR","rate":0.92}`
	older := `{"date":"2026-12-18","base":"USD","quote":"EUR","rate":0.90}`
	for _, body := range []string{
		"[" + today + "," + tomorrow + "]",
		"[" + tomorrow + "," + today + "]",
		"[" + older + "," + tomorrow + "," + today + "]",
	} {
		s := newFrankfurterStub(t, body)
		rates, err := newTestFrankfurter(t, s).Load(context.Background(), day(2026, 12, 20), "USD", nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(rates) != 1 || rates[0].Rate != "0.92000000" || !rates[0].Date.Equal(day(2026, 12, 20)) {
			t.Errorf("%s: rates = %+v, want the 2026-12-21 rate under 2026-12-20", body, rates)
		}
	}
}

func TestFrankfurter_OversizedBody(t *testing.T) {
	s := newFrankfurterStub(t, `[{"date":"2026-12-19","base":"USD","quote":"EUR","rate":0.93}`+strings.Repeat(" ", 5<<20)+`]`)
	if _, err := newTestFrankfurter(t, s).Load(context.Background(), day(2026, 12, 20), "USD", nil); err == nil {
		t.Fatal("want an error for a 5 MiB body")
	}
}

func TestFrankfurter_NonOKStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream down", http.StatusBadGateway)
	}))
	defer srv.Close()
	l, _ := NewRateLoader("frankfurter", srv.URL, "", fixedNow(day(2026, 12, 20)))
	_, err := l.Load(context.Background(), day(2026, 12, 20), "USD", nil)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("want a 502 error, got %v", err)
	}
}

func TestFrankfurter_TruncatedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte(`[{"date":"2026-12-19","base":"USD","quote":"EUR","rate":0.93}]`))
	}))
	defer srv.Close()
	l, _ := NewRateLoader("frankfurter", srv.URL, "", fixedNow(day(2026, 12, 20)))
	if rates, err := l.Load(context.Background(), day(2026, 12, 20), "USD", nil); err == nil {
		t.Fatalf("want an error for a truncated body, got %+v", rates)
	}
}

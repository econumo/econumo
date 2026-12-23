package repo

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	ecbDailyPath = "/stats/eurofxref/eurofxref-daily.xml"
	ecb90dPath   = "/stats/eurofxref/eurofxref-hist-90d.xml"
	ecbHistPath  = "/stats/eurofxref/eurofxref-hist.zip"
)

type ecbStub struct {
	srv *httptest.Server

	mu       sync.Mutex
	files    map[string][]byte
	requests map[string]int
	// failNext makes the next request for a path answer 500.
	failNext map[string]bool
}

func newECBStub(t *testing.T) *ecbStub {
	t.Helper()
	s := &ecbStub{files: map[string][]byte{}, requests: map[string]int{}, failNext: map[string]bool{}}
	for path, file := range map[string]string{
		ecbDailyPath: "testdata/ecb-daily.xml",
		ecb90dPath:   "testdata/ecb-hist-90d.xml",
		ecbHistPath:  "testdata/ecb-hist.zip",
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		s.files[path] = b
	}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests[r.URL.Path]++
		fail := s.failNext[r.URL.Path]
		delete(s.failNext, r.URL.Path)
		body, ok := s.files[r.URL.Path]
		s.mu.Unlock()
		if fail {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *ecbStub) count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[path]
}

func (s *ecbStub) set(path string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[path] = body
}

// The fixtures' "today" is Friday 2026-12-18.
func newTestECB(t *testing.T, s *ecbStub, today time.Time) *ECBLoader {
	t.Helper()
	l, err := NewRateLoader("ecb", s.srv.URL, "", fixedNow(today.Add(15*time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	return l.(*ECBLoader)
}

func ecbLoad(t *testing.T, l *ECBLoader, date time.Time, symbols ...string) map[string]string {
	t.Helper()
	rates, err := l.Load(context.Background(), date, "EUR", symbols)
	if err != nil {
		t.Fatalf("Load(%s): %v", date.Format("2006-01-02"), err)
	}
	out := map[string]string{}
	for code, r := range ratesByCode(t, rates) {
		if r.Base != "EUR" {
			t.Errorf("%s base = %q, want EUR", code, r.Base)
		}
		out[code] = r.Rate + "@" + r.Date.Format("2006-01-02")
	}
	return out
}

func TestECB_TodayUsesDailyFile(t *testing.T) {
	s := newECBStub(t)
	got := ecbLoad(t, newTestECB(t, s, day(2026, 12, 18)), day(2026, 12, 18), "USD", "JPY")
	if s.count(ecbDailyPath) != 1 || s.count(ecb90dPath) != 0 || s.count(ecbHistPath) != 0 {
		t.Errorf("requests = %v, want the daily file only", s.requests)
	}
	if len(got) != 2 || got["USD"] != "1.07040000@2026-12-18" || got["JPY"] != "161.52000000@2026-12-18" {
		t.Errorf("rates = %v", got)
	}
}

func TestECB_SundayTodayKeepsFridayDate(t *testing.T) {
	s := newECBStub(t)
	got := ecbLoad(t, newTestECB(t, s, day(2026, 12, 20)), day(2026, 12, 20), "USD")
	if got["USD"] != "1.07040000@2026-12-18" {
		t.Errorf("rates = %v, want Friday's fix under Friday's date", got)
	}
}

func TestECB_RecentDateUses90DayFile(t *testing.T) {
	s := newECBStub(t)
	l := newTestECB(t, s, day(2026, 12, 18))
	if got := ecbLoad(t, l, day(2026, 12, 8), "USD"); got["USD"] != "1.06550000@2026-12-08" {
		t.Errorf("10 days back = %v", got)
	}
	if got := ecbLoad(t, l, day(2026, 12, 13), "USD"); got["USD"] != "1.06710000@2026-12-11" {
		t.Errorf("Sunday = %v, want the Friday fix under Friday's date", got)
	}
	if s.count(ecbHistPath) != 0 || s.count(ecbDailyPath) != 0 {
		t.Errorf("requests = %v, want the 90-day file only", s.requests)
	}
}

func TestECB_OldDateUsesHistoryOnce(t *testing.T) {
	s := newECBStub(t)
	l := newTestECB(t, s, day(2026, 12, 18))
	got := ecbLoad(t, l, day(2026, 6, 1))
	if got["USD"] != "1.12000000@2026-06-01" || got["JPY"] != "170.50000000@2026-06-01" {
		t.Errorf("200 days back = %v", got)
	}
	if _, ok := got["GBP"]; ok {
		t.Error("an N/A cell must be skipped")
	}
	if got := ecbLoad(t, l, day(2026, 5, 31)); got["GBP"] != "0.86000000@2026-05-29" {
		t.Errorf("second old date = %v", got)
	}
	if n := s.count(ecbHistPath); n != 1 {
		t.Errorf("history requested %d times, want once", n)
	}
	if got := ecbLoad(t, l, day(1999, 1, 4), "USD"); got["USD"] != "1.17890000@1999-01-04" {
		t.Errorf("1999-01-04 = %v", got)
	}
}

func TestECB_FallsBackToHistory(t *testing.T) {
	s := newECBStub(t)
	l := newTestECB(t, s, day(2026, 12, 18))
	// Older than the 90-day file's oldest entry (2026-11-20) though within 90 days.
	if got := ecbLoad(t, l, day(2026, 11, 19), "USD"); got["USD"] != "1.06000000@2026-11-19" {
		t.Errorf("before the 90-day file = %v", got)
	}
	// The 90-day file's latest earlier fix is 15 days back; the history has 2026-12-04.
	if got := ecbLoad(t, l, day(2026, 12, 5), "USD"); got["USD"] != "1.06400000@2026-12-04" {
		t.Errorf("no fix within 7 days = %v", got)
	}
}

func TestECB_Errors(t *testing.T) {
	s := newECBStub(t)
	l := newTestECB(t, s, day(2026, 12, 18))
	if _, err := l.Load(context.Background(), day(1998, 12, 31), "EUR", nil); err == nil {
		t.Error("1998-12-31: want an error")
	}
	if _, err := l.Load(context.Background(), day(2026, 12, 18), "USD", nil); err == nil {
		t.Error("base USD: want an error")
	}
	// The history's latest fix before 2026-06-15 is 14 days back.
	if _, err := l.Load(context.Background(), day(2026, 6, 15), "EUR", nil); err == nil {
		t.Error("no fix within 7 days in the history: want an error")
	}
	if _, err := l.Load(context.Background(), day(2026, 12, 18), "EUR", []string{"XYZ"}); err == nil {
		t.Error("no usable rate: want an error")
	}
	if n := s.count(ecbDailyPath) + s.count(ecb90dPath) + s.count(ecbHistPath); n != 2 {
		t.Errorf("requests = %v, want the history and the daily file once each", s.requests)
	}
}

func TestECB_HistoryFailureIsNotCached(t *testing.T) {
	s := newECBStub(t)
	l := newTestECB(t, s, day(2026, 12, 18))
	s.failNext[ecbHistPath] = true
	if _, err := l.Load(context.Background(), day(2026, 6, 1), "EUR", nil); err == nil {
		t.Fatal("first call: want an error")
	}
	if got := ecbLoad(t, l, day(2026, 6, 1), "USD"); got["USD"] != "1.12000000@2026-06-01" {
		t.Errorf("second call = %v", got)
	}
}

func TestECB_BadRatesDropped(t *testing.T) {
	s := newECBStub(t)
	s.set(ecbDailyPath, []byte(`<?xml version="1.0"?><gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube><Cube time="2026-12-18">
	<Cube currency="USD" rate="1.07"/><Cube currency="A" rate="100000000"/><Cube currency="B" rate="NaN"/><Cube currency="C" rate="Inf"/><Cube currency="D" rate="0.000000001"/>
	</Cube></Cube></gesmes:Envelope>`))
	got := ecbLoad(t, newTestECB(t, s, day(2026, 12, 18)), day(2026, 12, 18))
	if len(got) != 1 || got["USD"] != "1.07000000@2026-12-18" {
		t.Errorf("rates = %v, want only USD", got)
	}

	s.set(ecbDailyPath, []byte(`<gesmes:Envelope xmlns:gesmes="g" xmlns="e"><Cube><Cube time="2026-12-18"><Cube currency="A" rate="100000000"/><Cube currency="B" rate="NaN"/></Cube></Cube></gesmes:Envelope>`))
	if _, err := newTestECB(t, s, day(2026, 12, 18)).Load(context.Background(), day(2026, 12, 18), "EUR", nil); err == nil {
		t.Error("only bad rates: want an error")
	}
}

func zipOf(t *testing.T, name string, write func(w *bytes.Buffer)) []byte {
	t.Helper()
	var content bytes.Buffer
	write(&content)
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	f, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(content.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestECB_SizeAndFormatLimits(t *testing.T) {
	random := make([]byte, 4<<20+1)
	_, _ = rand.Read(random)
	bigCSV := zipOf(t, "eurofxref-hist.csv", func(w *bytes.Buffer) {
		w.WriteString("Date,USD,\n")
		line := "2026-06-01,1.1200,\n"
		for w.Len() < 16<<20+len(line) {
			w.WriteString(line)
		}
	})
	if len(bigCSV) > 1<<20 {
		t.Fatalf("expanded-CSV zip is %d bytes, expected a small compressed file", len(bigCSV))
	}
	bigXML := []byte(`<gesmes:Envelope xmlns="e"><Cube><Cube time="2026-12-18"><Cube currency="USD" rate="1.07"/></Cube></Cube>` + strings.Repeat(" ", 4<<20) + `</gesmes:Envelope>`)
	cases := []struct {
		name string
		path string
		body []byte
		date time.Time
	}{
		{"xml over 4 MiB", ecbDailyPath, bigXML, day(2026, 12, 18)},
		{"malformed xml", ecb90dPath, []byte(`<gesmes:Envelope><Cube><Cube time="2026-12-08"><Cube currency="USD" rate="1.07"/>`), day(2026, 12, 8)},
		{"zip over 4 MiB", ecbHistPath, random, day(2026, 6, 1)},
		{"expanded csv over 16 MiB", ecbHistPath, bigCSV, day(2026, 6, 1)},
		{"malformed zip", ecbHistPath, []byte("PK\x03\x04 not a zip"), day(2026, 6, 1)},
		{"zip without csv", ecbHistPath, zipOf(t, "readme.txt", func(w *bytes.Buffer) { w.WriteString("hi") }), day(2026, 6, 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newECBStub(t)
			s.set(tc.path, tc.body)
			if rates, err := newTestECB(t, s, day(2026, 12, 18)).Load(context.Background(), tc.date, "EUR", nil); err == nil {
				t.Fatalf("want an error, got %+v", rates)
			}
		})
	}
}

func TestECB_TruncatedBody(t *testing.T) {
	daily, err := os.ReadFile("testdata/ecb-daily.xml")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write(daily)
	}))
	defer srv.Close()
	l, _ := NewRateLoader("ecb", srv.URL, "", fixedNow(day(2026, 12, 18)))
	if rates, err := l.Load(context.Background(), day(2026, 12, 18), "EUR", nil); err == nil {
		t.Fatalf("want an error for a truncated body, got %+v", rates)
	}
}

func TestECB_CancelledContext(t *testing.T) {
	s := newECBStub(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := newTestECB(t, s, day(2026, 12, 18)).Load(ctx, day(2026, 12, 18), "EUR", nil); err == nil {
		t.Fatal("want an error for a cancelled context")
	}
}

func TestECB_ShortFileWithoutFixesIsAnError(t *testing.T) {
	empty := []byte(`<?xml version="1.0" encoding="UTF-8"?><gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube></Cube></gesmes:Envelope>`)
	for name, tc := range map[string]struct {
		path string
		date time.Time
	}{
		"daily": {ecbDailyPath, day(2026, 12, 18)},
		"90d":   {ecb90dPath, day(2026, 12, 1)},
	} {
		t.Run(name, func(t *testing.T) {
			s := newECBStub(t)
			s.set(tc.path, empty)
			l := newTestECB(t, s, day(2026, 12, 18))
			if _, err := l.Load(context.Background(), tc.date, "EUR", nil); err == nil {
				t.Fatal("want an error for a file without a dated fix")
			}
			if n := s.count(ecbHistPath); n != 0 {
				t.Errorf("history requested %d times, want 0", n)
			}
		})
	}
}

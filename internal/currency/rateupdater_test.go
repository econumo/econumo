package currency

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
)

type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }

type fakeLoader struct {
	calls   int
	lastDay time.Time
	rates   []model.RateInput
	err     error
	called  chan struct{}
}

func (l *fakeLoader) Load(_ context.Context, date time.Time, _ string, _ []string) ([]model.RateInput, error) {
	l.calls++
	l.lastDay = date
	if l.called != nil {
		select {
		case l.called <- struct{}{}:
		default:
		}
	}
	if l.err != nil {
		return nil, l.err
	}
	return l.rates, nil
}

type fakeStore struct {
	last        time.Time
	lastOK      bool
	lastErr     error
	marks       []time.Time
	markErr     error
	codes       []string
	updated     int
	updateCalls int
	updateErr   error
	storeNone   bool
	stored      []model.RateInput
	// rateBase is the base of the newest stored rate; "" means the configured base.
	rateBase string
	noRates  bool
}

const testBaseID = "base-usd"

func (s *fakeStore) HasRateOnBaseSince(_ context.Context, baseID string, _ time.Time) (bool, error) {
	if s.noRates {
		return false, nil
	}
	return s.rateBase == "" && baseID == testBaseID || s.rateBase == baseID, nil
}

func (s *fakeStore) LastFetchAt(context.Context) (time.Time, bool, error) {
	return s.last, s.lastOK, s.lastErr
}

func (s *fakeStore) MarkFetched(_ context.Context, at time.Time) error {
	if s.markErr != nil {
		return s.markErr
	}
	s.marks = append(s.marks, at)
	s.last, s.lastOK = at, true
	return nil
}

func (s *fakeStore) AvailableCodes(context.Context) ([]string, error) { return s.codes, nil }

func (s *fakeStore) UpdateRates(_ context.Context, rates []model.RateInput) (int, error) {
	s.updateCalls++
	if s.updateErr != nil {
		return 0, s.updateErr
	}
	if s.storeNone {
		return 0, nil
	}
	s.updated = len(rates)
	s.stored = append(s.stored, rates...)
	return len(rates), nil
}

var (
	today  = time.Date(2026, 7, 22, 9, 0, 0, 0, time.UTC)
	eurFix = []model.RateInput{{Code: "EUR", Base: "USD", Rate: "0.9", Date: today}}
)

func newTestUpdater(intervalDays int, loader *fakeLoader, store *fakeStore, now time.Time) *RateUpdater {
	return NewRateUpdater(intervalDays > 0, intervalDays, model.BaseCurrency{ID: testBaseID, Code: "USD"}, loader, store, fakeClock{now})
}

// captureLogs records every slog record at WARN and above as text.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestRateUpdater_DisabledNeverFetches(t *testing.T) {
	loader := &fakeLoader{}
	store := &fakeStore{}
	u := newTestUpdater(0, loader, store, today)
	if u.Enabled() {
		t.Fatal("interval 0 must disable the updater")
	}
	u.StartPolling(context.Background())
	u.updateOnce(context.Background())
	if loader.calls != 0 || store.updateCalls != 0 {
		t.Fatalf("disabled updater fetched: load=%d update=%d", loader.calls, store.updateCalls)
	}
}

func TestRateUpdater_NoLastFetchFetchesAndMarks(t *testing.T) {
	loader := &fakeLoader{rates: eurFix}
	store := &fakeStore{codes: []string{"EUR"}}
	u := newTestUpdater(1, loader, store, today)
	if !u.Enabled() {
		t.Fatal("interval 1 must enable the updater")
	}
	u.updateOnce(context.Background())
	if loader.calls != 1 || store.updateCalls != 1 {
		t.Fatalf("no last fetch should fetch: load=%d update=%d", loader.calls, store.updateCalls)
	}
	if loader.lastDay.Format("2006-01-02") != "2026-07-22" {
		t.Errorf("loader called for %s, want 2026-07-22", loader.lastDay.Format("2006-01-02"))
	}
	if len(store.marks) != 1 || !store.marks[0].Equal(today) {
		t.Errorf("marks = %v, want [%v]", store.marks, today)
	}
}

func TestRateUpdater_Freshness(t *testing.T) {
	tokyo := time.FixedZone("UTC+9", 9*3600)
	cases := []struct {
		name         string
		intervalDays int
		since        time.Duration
		wantFetch    bool
	}{
		{"1h in the future, daily", 1, -time.Hour, true},
		{"2h ago, daily", 1, 2 * time.Hour, false},
		{"23h59m ago, daily", 1, 23*time.Hour + 59*time.Minute, false},
		{"exactly 24h ago, daily", 1, 24 * time.Hour, true},
		{"25h ago, daily", 1, 25 * time.Hour, true},
		{"2 days ago, every 3 days", 3, 48 * time.Hour, false},
		{"3 days ago, every 3 days", 3, 72 * time.Hour, true},
	}
	for _, tc := range cases {
		for _, zone := range []*time.Location{time.UTC, tokyo} {
			t.Run(tc.name+" "+zone.String(), func(t *testing.T) {
				now := today.In(zone)
				loader := &fakeLoader{rates: eurFix}
				store := &fakeStore{last: today.Add(-tc.since).UTC(), lastOK: true, codes: []string{"EUR"}}
				newTestUpdater(tc.intervalDays, loader, store, now).updateOnce(context.Background())
				if got := loader.calls == 1; got != tc.wantFetch {
					t.Fatalf("fetched=%v, want %v", got, tc.wantFetch)
				}
				if tc.wantFetch && (len(store.marks) != 1 || !store.marks[0].Equal(today)) {
					t.Errorf("marks = %v, want one at %v", store.marks, today)
				}
				if !tc.wantFetch && len(store.marks) != 0 {
					t.Errorf("a skipped tick marked: %v", store.marks)
				}
			})
		}
	}
}

func TestRateUpdater_LoaderErrorRetriesNextTick(t *testing.T) {
	logs := captureLogs(t)
	loader := &fakeLoader{err: errors.New("provider down")}
	store := &fakeStore{codes: []string{"EUR"}}
	u := newTestUpdater(1, loader, store, today)
	u.updateOnce(context.Background())
	if len(store.marks) != 0 || store.updateCalls != 0 {
		t.Fatalf("a failed load marked or stored: marks=%v update=%d", store.marks, store.updateCalls)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "provider down") {
		t.Errorf("want a WARN for the failed load, got %q", logs.String())
	}

	loader.err = nil
	loader.rates = eurFix
	u.updateOnce(context.Background())
	if loader.calls != 2 || len(store.marks) != 1 {
		t.Fatalf("next tick: load=%d marks=%v, want a retry that marks", loader.calls, store.marks)
	}
}

func TestRateUpdater_RepeatedLoadFailureWarnsOnce(t *testing.T) {
	logs := captureLogs(t)
	loader := &fakeLoader{err: errors.New("provider down")}
	store := &fakeStore{codes: []string{"EUR"}}
	u := newTestUpdater(1, loader, store, today)
	u.updateOnce(context.Background())
	u.updateOnce(context.Background())
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
		t.Fatalf("want one WARN for two consecutive failures, got %d: %s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "ECONUMO_CURRENCY_UPDATE_INTERVAL=0") {
		t.Errorf("the WARN should name the switch: %s", logs.String())
	}

	loader.err = nil
	loader.rates = eurFix
	u.updateOnce(context.Background())
	loader.err = errors.New("provider down")
	store.last, store.lastOK = time.Time{}, false
	u.updateOnce(context.Background())
	if n := strings.Count(logs.String(), "level=WARN"); n != 2 {
		t.Fatalf("a success must reset the warning, got %d WARNs: %s", n, logs.String())
	}
}

func TestRateUpdater_UpdateFailureOrNothingStoredDoesNotMark(t *testing.T) {
	for _, store := range []*fakeStore{
		{codes: []string{"EUR"}, updateErr: errors.New("disk full")},
		{codes: []string{"EUR"}, storeNone: true},
	} {
		loader := &fakeLoader{rates: eurFix}
		newTestUpdater(1, loader, store, today).updateOnce(context.Background())
		if store.updateCalls != 1 || len(store.marks) != 0 {
			t.Errorf("update=%d marks=%v, want one update and no mark", store.updateCalls, store.marks)
		}
	}
}

func TestRateUpdater_MarkFailureRetriesNextTick(t *testing.T) {
	logs := captureLogs(t)
	loader := &fakeLoader{rates: eurFix}
	store := &fakeStore{codes: []string{"EUR"}, markErr: errors.New("locked")}
	u := newTestUpdater(1, loader, store, today)
	u.updateOnce(context.Background())
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "locked") {
		t.Errorf("want a WARN for the failed mark, got %q", logs.String())
	}
	store.markErr = nil
	u.updateOnce(context.Background())
	if loader.calls != 2 || len(store.marks) != 1 {
		t.Fatalf("next tick: load=%d marks=%v, want a refetch that marks", loader.calls, store.marks)
	}
}

func TestRateUpdater_LastFetchReadFailureFetchesAnyway(t *testing.T) {
	captureLogs(t)
	loader := &fakeLoader{rates: eurFix}
	store := &fakeStore{codes: []string{"EUR"}, lastErr: errors.New("busy")}
	newTestUpdater(1, loader, store, today).updateOnce(context.Background())
	if loader.calls != 1 || len(store.marks) != 1 {
		t.Fatalf("load=%d marks=%v, want a fetch that marks", loader.calls, store.marks)
	}
}

func TestRateUpdater_TicksUntilCancelled(t *testing.T) {
	loader := &fakeLoader{err: errors.New("offline"), called: make(chan struct{}, 1)}
	store := &fakeStore{codes: []string{"EUR"}}
	captureLogs(t)
	u := newTestUpdater(1, loader, store, today)
	u.tick = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		u.run(ctx)
		close(done)
	}()
	for range 2 {
		select {
		case <-loader.called:
		case <-time.After(5 * time.Second):
			t.Fatal("the failed attempt was not retried on a later tick")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop after cancel")
	}
	if loader.calls < 2 {
		t.Errorf("load attempts = %d, want the failed attempt retried on later ticks", loader.calls)
	}
}

func TestRateUpdater_DefaultTickIsHourly(t *testing.T) {
	u := newTestUpdater(1, &fakeLoader{}, &fakeStore{}, today)
	if u.tick != time.Hour {
		t.Errorf("tick = %v, want 1h", u.tick)
	}
}

// Providers file a fetch under their publication date (the ECB's Friday fix on a Saturday,
// Frankfurter's per-currency dates); a fetch for today stores every row under today, so a month
// starting on a weekend has its own rate.
func TestRateUpdater_StoresTodaysFetchUnderToday(t *testing.T) {
	friday := time.Date(2026, 7, 17, 0, 0, 0, 0, time.UTC)
	loader := &fakeLoader{rates: []model.RateInput{
		{Code: "EUR", Base: "USD", Rate: "0.9", Date: friday},
		{Code: "GBP", Base: "USD", Rate: "0.8", Date: friday.AddDate(0, 0, -1)},
	}}
	store := &fakeStore{codes: []string{"EUR", "GBP"}}
	newTestUpdater(1, loader, store, today).updateOnce(context.Background())
	if len(store.stored) != 2 {
		t.Fatalf("stored = %+v, want two rows", store.stored)
	}
	for _, r := range store.stored {
		if r.Date.Format(time.DateTime) != "2026-07-22 00:00:00" {
			t.Errorf("%s stored under %s, want today 2026-07-22", r.Code, r.Date.Format(time.DateTime))
		}
	}
}

// A fresh mark means nothing once the base changed (ecb://, ECONUMO_CURRENCY_BASE) or no rate is
// stored: conversions would run 1:1 until the mark aged out.
func TestRateUpdater_FreshMarkWithoutRatesOnTheBaseFetches(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store fakeStore
		fetch bool
	}{
		{"rates on the base", fakeStore{}, false},
		{"rates on another base", fakeStore{rateBase: "base-eur"}, true},
		{"no rates", fakeStore{noRates: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.store
			store.last, store.lastOK, store.codes = today.Add(-time.Hour), true, []string{"EUR"}
			loader := &fakeLoader{rates: eurFix}
			newTestUpdater(1, loader, &store, today).updateOnce(context.Background())
			if got := loader.calls == 1; got != tc.fetch {
				t.Fatalf("fetched = %v, want %v", got, tc.fetch)
			}
		})
	}
}

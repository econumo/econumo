package repo_test

import (
	"context"
	"testing"
	"time"

	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestWriteRepo_LastFetchRoundTrip(t *testing.T) {
	db := dbtest.New(t)
	w := currencyrepo.NewWriteRepo(db.Engine, db.TX)
	ctx := context.Background()

	if _, ok, err := w.LastFetchAt(ctx); err != nil || ok {
		t.Fatalf("empty: ok=%v err=%v, want ok=false err=nil", ok, err)
	}

	tokyo := time.FixedZone("UTC+9", 9*3600)
	first := time.Date(2026, 7, 22, 18, 30, 15, 987654321, tokyo)
	if err := w.MarkFetched(ctx, first); err != nil {
		t.Fatalf("MarkFetched: %v", err)
	}
	got, ok, err := w.LastFetchAt(ctx)
	if err != nil || !ok {
		t.Fatalf("LastFetchAt: ok=%v err=%v", ok, err)
	}
	if want := first.UTC().Truncate(time.Second); !got.Equal(want) || got.Location() != time.UTC {
		t.Errorf("LastFetchAt = %v, want %v in UTC", got, want)
	}
	var stored string
	if err := db.Raw.QueryRow(`SELECT value FROM instance_settings WHERE key = 'rates.last_fetch_at'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "2026-07-22 09:30:15" {
		t.Errorf("stored value = %q, want 2026-07-22 09:30:15", stored)
	}

	second := first.Add(25 * time.Hour)
	if err := w.MarkFetched(ctx, second); err != nil {
		t.Fatalf("MarkFetched again: %v", err)
	}
	if got, _, _ := w.LastFetchAt(ctx); !got.Equal(second.UTC().Truncate(time.Second)) {
		t.Errorf("after a second mark LastFetchAt = %v, want %v", got, second.UTC())
	}
}

// Rates written by the rate updater must be visible to the convertor. On
// SQLite a bound time.Time is stored as "2026-09-14 00:00:00 +0000 UTC", which
// date()/datetime() read as NULL, so every updater-written rate was skipped and
// budgets converted foreign-currency amounts 1:1 (issue #257).
func TestWriteRepo_UpsertedRateIsUsedByRateProvider(t *testing.T) {
	db := dbtest.New(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	xts := f.Currency(fixture.Currency{Code: "XTS", Symbol: "x"})

	w := currencyrepo.NewWriteRepo(db.Engine, db.TX)
	for _, rr := range []struct {
		day  int
		rate string
	}{{1, "10.00000000"}, {14, "11.00000000"}, {14, "12.00000000"}} {
		if err := w.UpsertRate(ctx, model.RateRow{
			ID:             vo.NewId().String(),
			CurrencyID:     xts,
			BaseCurrencyID: seededUSD,
			Date:           time.Date(2026, 9, rr.day, 9, 30, 0, 0, time.UTC),
			Rate:           rr.rate,
		}); err != nil {
			t.Fatalf("UpsertRate: %v", err)
		}
	}

	p := currencyrepo.NewRateProvider(db.Engine, db.TX, currencyrepo.New(db.Engine, db.TX), seededUSD)
	// A quarter-long request: the period must snap to September, the month of
	// the latest stored rate, rather than fall back to the raw request.
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	rs, re, err := p.SnappedRatePeriod(ctx, start, end)
	if err != nil {
		t.Fatalf("SnappedRatePeriod: %v", err)
	}
	if rs.Format("2006-01-02") != "2026-09-01" || re.Format("2006-01-02") != "2026-10-01" {
		t.Errorf("snapped period = %s..%s, want 2026-09-01..2026-10-01", rs.Format("2006-01-02"), re.Format("2006-01-02"))
	}

	rates, err := p.AverageRates(ctx, start, end)
	if err != nil {
		t.Fatalf("AverageRates: %v", err)
	}
	var got string
	for _, r := range rates {
		if r.CurrencyID.String() == xts {
			got = r.Rate.String()
		}
	}
	// The second write on the 14th replaces the first: AVG(10, 12) = 11.
	if got != "11" {
		t.Fatalf("XTS average rate = %q, want 11; rates=%+v", got, rates)
	}
}

func TestWriteRepo_HasRateOnBaseSince(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	w := currencyrepo.NewWriteRepo(db.Engine, db.TX)
	ctx := context.Background()
	var eur, gbp string
	if err := db.Raw.QueryRow(`SELECT id FROM currencies WHERE code = 'EUR' AND user_id IS NULL`).Scan(&eur); err != nil {
		t.Fatal(err)
	}
	if err := db.Raw.QueryRow(`SELECT id FROM currencies WHERE code = 'GBP' AND user_id IS NULL`).Scan(&gbp); err != nil {
		t.Fatal(err)
	}
	f.Rate(fixture.Rate{CurrencyID: eur, PublishedAt: "2026-07-22"})
	f.Rate(fixture.Rate{CurrencyID: gbp, BaseCurrencyID: eur, PublishedAt: "2026-07-21"})
	tokyo := time.FixedZone("UTC+9", 9*3600)
	cases := []struct {
		base  string
		since time.Time
		want  bool
	}{
		{fixture.USD, time.Date(2026, 7, 22, 23, 0, 0, 0, time.UTC), true},
		{fixture.USD, time.Date(2026, 7, 23, 8, 0, 0, 0, tokyo), true}, // still the 22nd in UTC
		{fixture.USD, time.Date(2026, 7, 23, 0, 0, 0, 0, time.UTC), false},
		{eur, time.Date(2026, 7, 21, 9, 0, 0, 0, time.UTC), true},
		{eur, time.Date(2026, 7, 22, 9, 0, 0, 0, time.UTC), false},
		{gbp, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), false},
	}
	for _, tc := range cases {
		got, err := w.HasRateOnBaseSince(ctx, tc.base, tc.since)
		if err != nil || got != tc.want {
			t.Errorf("HasRateOnBaseSince(%s, %v) = %v, %v; want %v", tc.base, tc.since, got, err, tc.want)
		}
	}
}

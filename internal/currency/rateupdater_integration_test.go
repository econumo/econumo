package currency_test

import (
	"context"
	"testing"
	"time"

	appcurrency "github.com/econumo/econumo/internal/currency"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

type steppingClock struct{ now time.Time }

func (c *steppingClock) Now() time.Time { return c.now }

type countingLoader struct{ calls int }

func (l *countingLoader) Load(_ context.Context, date time.Time, base string, _ []string) ([]model.RateInput, error) {
	l.calls++
	return []model.RateInput{{Code: "GBP", Base: base, Rate: "0.90000000", Date: date}}, nil
}

// A provider can publish a date ahead of the server's day (Frankfurter does
// per currency), so a future-dated row must not count as a fresh fetch.
func TestRateUpdater_LastFetchDrivesFreshness(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	var eur string
	if err := db.Raw.QueryRow(`SELECT id FROM currencies WHERE code = 'EUR' AND user_id IS NULL`).Scan(&eur); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 22, 9, 30, 0, 0, time.UTC)
	f.Rate(fixture.Rate{CurrencyID: eur, PublishedAt: "2026-07-23"})

	clk := &steppingClock{now: now}
	svc := appcurrency.NewWriteService(currencyrepo.NewWriteRepo(db.Engine, db.TX), db.TX, clk)
	loader := &countingLoader{}
	u := appcurrency.NewRateUpdater(true, 1, model.BaseCurrency{ID: fixture.USD, Code: "USD"}, loader, svc, clk)
	ctx := context.Background()

	u.UpdateOnceForTest(ctx)
	if loader.calls != 1 {
		t.Fatalf("load calls = %d, want a fetch despite the future-dated row", loader.calls)
	}
	last, ok, err := svc.LastFetchAt(ctx)
	if err != nil || !ok || !last.Equal(now) {
		t.Fatalf("LastFetchAt = %v ok=%v err=%v, want %v", last, ok, err, now)
	}

	clk.now = now.Add(time.Hour)
	u.UpdateOnceForTest(ctx)
	if loader.calls != 1 {
		t.Fatalf("load calls = %d an hour later, want no fetch", loader.calls)
	}

	clk.now = now.Add(24 * time.Hour)
	u.UpdateOnceForTest(ctx)
	if loader.calls != 2 {
		t.Fatalf("load calls = %d a day later, want a second fetch", loader.calls)
	}
}

// After the base changes, a fresh mark over rates written against the old base must not skip.
func TestRateUpdater_BaseChangeFetchesDespiteAFreshMark(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	var eur string
	if err := db.Raw.QueryRow(`SELECT id FROM currencies WHERE code = 'EUR' AND user_id IS NULL`).Scan(&eur); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 22, 9, 30, 0, 0, time.UTC)
	f.Rate(fixture.Rate{CurrencyID: eur, PublishedAt: "2026-07-22"})
	clk := &steppingClock{now: now}
	svc := appcurrency.NewWriteService(currencyrepo.NewWriteRepo(db.Engine, db.TX), db.TX, clk)
	ctx := context.Background()
	if err := svc.MarkFetched(ctx, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	loader := &countingLoader{}
	appcurrency.NewRateUpdater(true, 1, model.BaseCurrency{ID: eur, Code: "EUR"}, loader, svc, clk).UpdateOnceForTest(ctx)
	if loader.calls != 1 {
		t.Fatalf("load calls = %d, want a fetch for the new base", loader.calls)
	}
}

// A same-day base switch leaves both bases' rows on today (a fetch for today is filed under today).
// Once the new base was fetched, the next tick must skip: re-fetching hourly until midnight would
// spend a paid request each time.
func TestRateUpdater_SameDayBaseSwitchFetchesOnce(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	var eur string
	if err := db.Raw.QueryRow(`SELECT id FROM currencies WHERE code = 'EUR' AND user_id IS NULL`).Scan(&eur); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 22, 9, 30, 0, 0, time.UTC)
	clk := &steppingClock{now: now}
	svc := appcurrency.NewWriteService(currencyrepo.NewWriteRepo(db.Engine, db.TX), db.TX, clk)
	ctx := context.Background()
	// The USD-based fetch of this morning, many rows so a newest-row check would likely see USD.
	for _, code := range []string{"GBP", "CHF", "JPY", "CAD", "AUD", "EUR"} {
		var id string
		if err := db.Raw.QueryRow(db.Rebind(`SELECT id FROM currencies WHERE code = ? AND user_id IS NULL`), code).Scan(&id); err != nil {
			t.Fatal(err)
		}
		f.Rate(fixture.Rate{CurrencyID: id, PublishedAt: "2026-07-22"})
	}
	if err := svc.MarkFetched(ctx, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	loader := &countingLoader{}
	u := appcurrency.NewRateUpdater(true, 1, model.BaseCurrency{ID: eur, Code: "EUR"}, loader, svc, clk)
	u.UpdateOnceForTest(ctx)
	if loader.calls != 1 {
		t.Fatalf("load calls = %d, want a fetch for the new base", loader.calls)
	}
	clk.now = now.Add(time.Hour)
	u.UpdateOnceForTest(ctx)
	if loader.calls != 1 {
		t.Fatalf("load calls = %d an hour later, want the new base's fetch to count", loader.calls)
	}
}

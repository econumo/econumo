package currency_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	appcurrency "github.com/econumo/econumo/internal/currency"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

// rateGapWorld seeds EUR on an account, GBP as a user's display currency, an
// unused global XTS and a custom currency on an account. Only EUR and GBP need
// rates: XTS converts nothing and a custom currency carries its own rate.
func rateGapWorld(t *testing.T) (*dbtest.DB, *fixture.Builder, map[string]string) {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	f.DropSeededCurrencies()
	ids := map[string]string{
		"EUR": f.Currency(fixture.Currency{Code: "EUR", Symbol: "E"}),
		"GBP": f.Currency(fixture.Currency{Code: "GBP", Symbol: "G"}),
		"XTS": f.Currency(fixture.Currency{Code: "XTS", Symbol: "X"}),
	}
	user := f.User(fixture.User{})
	custom := f.Currency(fixture.Currency{Code: "BTC", Symbol: "B", UserID: user, Rate: "0.00001000"})
	eurAccount := f.Account(fixture.Account{UserID: user, CurrencyID: ids["EUR"]})
	f.Account(fixture.Account{UserID: user, CurrencyID: custom})
	gbp := ids["GBP"]
	f.Option(user, "currency", &gbp)
	f.Transaction(fixture.Transaction{UserID: user, AccountID: eurAccount, Amount: "5", SpentAt: "2026-01-10 12:00:00"})
	return db, f, ids
}

func newGapSvc(db *dbtest.DB, now string) *appcurrency.WriteService {
	return appcurrency.NewWriteService(currencyrepo.NewWriteRepo(db.Engine, db.TX), db.TX, fixedClock{t: day(now).Add(15 * time.Hour)})
}

func TestFindRateGaps_Monthly(t *testing.T) {
	db, f, ids := rateGapWorld(t)
	f.Rate(fixture.Rate{CurrencyID: ids["EUR"], PublishedAt: "2026-01-15"})
	f.Rate(fixture.Rate{CurrencyID: ids["GBP"], PublishedAt: "2026-01-31"})
	f.Rate(fixture.Rate{CurrencyID: ids["EUR"], PublishedAt: "2026-03-01"})
	// A rate against another base does not count for USD conversions.
	f.Rate(fixture.Rate{CurrencyID: ids["GBP"], BaseCurrencyID: ids["EUR"], PublishedAt: "2026-03-02"})

	svc := newGapSvc(db, "2026-03-20")
	got, err := svc.FindRateGaps(context.Background(), "usd", model.RatePeriodMonth, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	want := model.RateGapReport{
		Base:       "USD",
		Period:     model.RatePeriodMonth,
		From:       day("2026-01-01"),
		To:         day("2026-03-01"),
		Currencies: []string{"EUR", "GBP"},
		Gaps: []model.RateGap{
			{Start: day("2026-02-01"), Missing: []string{"EUR", "GBP"}},
			{Start: day("2026-03-01"), Missing: []string{"GBP"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("report =\n%+v\nwant\n%+v", got, want)
	}
}

func TestFindRateGaps_Daily(t *testing.T) {
	db, f, ids := rateGapWorld(t)
	f.Rate(fixture.Rate{CurrencyID: ids["EUR"], PublishedAt: "2026-03-01"})
	f.Rate(fixture.Rate{CurrencyID: ids["GBP"], PublishedAt: "2026-03-01"})
	f.Rate(fixture.Rate{CurrencyID: ids["EUR"], PublishedAt: "2026-03-03"})
	f.Rate(fixture.Rate{CurrencyID: ids["EUR"], PublishedAt: "2026-03-04"})

	svc := newGapSvc(db, "2026-03-20")
	got, err := svc.FindRateGaps(context.Background(), "USD", model.RatePeriodDay, day("2026-03-01"), day("2026-03-03"))
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	want := []model.RateGap{
		{Start: day("2026-03-02"), Missing: []string{"EUR", "GBP"}},
		{Start: day("2026-03-03"), Missing: []string{"GBP"}},
	}
	if !reflect.DeepEqual(got.Gaps, want) {
		t.Errorf("gaps = %+v, want %+v", got.Gaps, want)
	}
}

func TestFindRateGaps_Range(t *testing.T) {
	db, _, _ := rateGapWorld(t)
	svc := newGapSvc(db, "2026-03-20")
	ctx := context.Background()

	got, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodDay, day("2026-03-19"), day("2027-01-01"))
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	if !got.To.Equal(day("2026-03-20")) || len(got.Gaps) != 2 {
		t.Errorf("an end past today must stop at today: to=%s gaps=%d", got.To.Format("2006-01-02"), len(got.Gaps))
	}

	if _, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodMonth, day("2026-04-01"), time.Time{}); err == nil {
		t.Error("a start after today must be refused")
	}
	if _, err := svc.FindRateGaps(ctx, "ZZZ", model.RatePeriodMonth, time.Time{}, time.Time{}); err == nil {
		t.Error("an unknown base must be refused")
	}
}

func TestFindRateGaps_FutureOnlyLedgerStartsToday(t *testing.T) {
	db, _, _ := rateGapWorld(t)
	svc := newGapSvc(db, "2025-12-20")
	got, err := svc.FindRateGaps(context.Background(), "USD", model.RatePeriodMonth, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	if !got.From.Equal(day("2025-12-01")) || !got.To.Equal(day("2025-12-01")) {
		t.Errorf("range = %s..%s, want 2025-12 only", got.From.Format("2006-01-02"), got.To.Format("2006-01-02"))
	}
}

func TestFindRateGaps_NothingInUse(t *testing.T) {
	db := dbtest.New(t)
	svc := newGapSvc(db, "2026-03-20")
	got, err := svc.FindRateGaps(context.Background(), "USD", model.RatePeriodMonth, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	if len(got.Currencies) != 0 || len(got.Gaps) != 0 || !got.From.Equal(day("2026-03-01")) {
		t.Errorf("empty database: %+v, want no currencies, no gaps, from this month", got)
	}
}

// A paid-off debt keeps its currency after its element moves to another one,
// and its payments still convert into it, so that currency needs rates.
func TestFindRateGaps_CountsDebtCurrencies(t *testing.T) {
	db, f, ids := rateGapWorld(t)
	user := f.User(fixture.User{Email: "debtor@example.test"})
	cat := f.Category(fixture.Category{UserID: user, Name: "Loan"})
	budget := f.Budget(fixture.Budget{UserID: user, CurrencyID: ids["EUR"]})
	db.Exec(t, db.Rebind(`INSERT INTO debts (id, budget_id, element_external_id, element_type, status, ended_at, currency_id, payment, schedule,
		created_day, created_at, updated_at) VALUES (?, ?, ?, 'category', 'paid_off', '2026-02-01', ?, 10, 'monthly',
		'2026-01-10', '2026-01-10 00:00:00', '2026-01-10 00:00:00')`), fixture.NewID(), budget, cat, ids["XTS"])

	svc := newGapSvc(db, "2026-03-20")
	got, err := svc.FindRateGaps(context.Background(), "USD", model.RatePeriodMonth, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	if want := []string{"EUR", "GBP", "XTS"}; !reflect.DeepEqual(got.Currencies, want) {
		t.Errorf("currencies = %v, want %v", got.Currencies, want)
	}
}

type recordingLoader struct {
	calls []string
	fail  error
}

func (l *recordingLoader) Load(_ context.Context, date time.Time, base string, symbols []string) ([]model.RateInput, error) {
	l.calls = append(l.calls, date.Format("2006-01-02")+" "+base+" "+strings.Join(symbols, ","))
	if l.fail != nil {
		return nil, l.fail
	}
	var out []model.RateInput
	for _, s := range symbols {
		if s == "GBP" {
			continue
		}
		// Stamped a day late, as a response timestamp past midnight UTC would be.
		out = append(out, model.RateInput{Code: s, Base: base, Rate: "0.90000000", Date: date.AddDate(0, 0, 1)})
	}
	return out, nil
}

func TestBackfillRates(t *testing.T) {
	db, f, ids := rateGapWorld(t)
	f.Rate(fixture.Rate{CurrencyID: ids["GBP"], PublishedAt: "2026-02-10"})
	svc := newGapSvc(db, "2026-02-20")
	ctx := context.Background()

	report, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodMonth, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	loader := &recordingLoader{}
	var results []model.RateBackfill
	if err := svc.BackfillRates(ctx, loader, report, func(r model.RateBackfill) { results = append(results, r) }); err != nil {
		t.Fatalf("BackfillRates: %v", err)
	}
	// Every global currency but the base, so a backfilled date is as complete
	// as one the in-process updater writes.
	wantCalls := []string{"2026-01-01 USD EUR,GBP,XTS", "2026-02-01 USD EUR,GBP,XTS"}
	if !reflect.DeepEqual(loader.calls, wantCalls) {
		t.Errorf("loader calls = %v, want %v", loader.calls, wantCalls)
	}
	wantResults := []model.RateBackfill{
		{Date: day("2026-01-01"), Missing: []string{"EUR", "GBP"}, Stored: 2, Unavailable: []string{"GBP"}},
		{Date: day("2026-02-01"), Missing: []string{"EUR"}, Stored: 2},
	}
	if !reflect.DeepEqual(results, wantResults) {
		t.Errorf("results = %+v, want %+v", results, wantResults)
	}

	after, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodDay, day("2026-01-01"), day("2026-01-01"))
	if err != nil {
		t.Fatalf("FindRateGaps after: %v", err)
	}
	wantGaps := []model.RateGap{{Start: day("2026-01-01"), Missing: []string{"GBP"}}}
	if !reflect.DeepEqual(after.Gaps, wantGaps) {
		t.Errorf("after backfill the 1st must hold EUR, only GBP missing: %+v", after.Gaps)
	}
}

func TestBackfillRates_StopsAtFirstFailure(t *testing.T) {
	db, _, _ := rateGapWorld(t)
	svc := newGapSvc(db, "2026-03-20")
	ctx := context.Background()
	report, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodMonth, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	boom := errors.New("quota exceeded")
	loader := &recordingLoader{fail: boom}
	err = svc.BackfillRates(ctx, loader, report, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "2026-01-01") {
		t.Errorf("err = %v, want the loader error naming the date", err)
	}
	if len(loader.calls) != 1 {
		t.Errorf("loader called %d times, want 1", len(loader.calls))
	}
}

type earlierFixLoader struct{}

// Answers a weekend day with Friday's fix, the way the ECB loader does.
func (earlierFixLoader) Load(_ context.Context, date time.Time, base string, symbols []string) ([]model.RateInput, error) {
	fix := date
	for fix.Weekday() == time.Saturday || fix.Weekday() == time.Sunday {
		fix = fix.AddDate(0, 0, -1)
	}
	out := make([]model.RateInput, 0, len(symbols))
	for _, s := range symbols {
		out = append(out, model.RateInput{Code: s, Base: base, Rate: "0.90000000", Date: fix})
	}
	return out, nil
}

func TestBackfillRates_EarlierFixKeepsItsDate(t *testing.T) {
	db, _, _ := rateGapWorld(t)
	svc := newGapSvc(db, "2026-03-20")
	ctx := context.Background()
	// 2026-01-09 is a Friday.
	report, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodDay, day("2026-01-09"), day("2026-01-12"))
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	kept := map[string]string{}
	if err := svc.BackfillRates(ctx, earlierFixLoader{}, report, func(r model.RateBackfill) {
		if r.NoFix && len(r.Kept) == 1 {
			kept[r.Date.Format("2006-01-02")] = r.Kept[0].From.Format("2006-01-02")
		}
	}); err != nil {
		t.Fatalf("BackfillRates: %v", err)
	}
	if want := map[string]string{"2026-01-10": "2026-01-09", "2026-01-11": "2026-01-09"}; !reflect.DeepEqual(kept, want) {
		t.Errorf("days without a fix of their own = %v, want %v", kept, want)
	}
	after, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodDay, day("2026-01-09"), day("2026-01-12"))
	if err != nil {
		t.Fatalf("FindRateGaps after: %v", err)
	}
	var starts []string
	for _, g := range after.Gaps {
		starts = append(starts, g.Start.Format("2006-01-02"))
	}
	if want := []string{"2026-01-10", "2026-01-11"}; !reflect.DeepEqual(starts, want) {
		t.Errorf("gaps after backfill = %v, want the weekend %v", starts, want)
	}
}

func TestBackfillRates_MonthStartingOnAWeekendCloses(t *testing.T) {
	db, _, _ := rateGapWorld(t)
	svc := newGapSvc(db, "2026-03-20")
	ctx := context.Background()
	// 2026-02-01 is a Sunday; its fix is Friday 2026-01-30.
	report, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodMonth, day("2026-02-01"), day("2026-02-01"))
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	if len(report.Gaps) != 1 {
		t.Fatalf("gaps before = %+v, want February", report.Gaps)
	}
	if err := svc.BackfillRates(ctx, earlierFixLoader{}, report, nil); err != nil {
		t.Fatalf("BackfillRates: %v", err)
	}
	after, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodMonth, day("2026-02-01"), day("2026-02-01"))
	if err != nil {
		t.Fatalf("FindRateGaps after: %v", err)
	}
	if len(after.Gaps) != 0 {
		t.Errorf("February still open after a monthly backfill: %+v", after.Gaps)
	}
}

type partialFixLoader struct{}

// EUR has no fix of its own on the day; the other currencies do.
func (partialFixLoader) Load(_ context.Context, date time.Time, base string, symbols []string) ([]model.RateInput, error) {
	out := make([]model.RateInput, 0, len(symbols))
	for _, s := range symbols {
		d := date
		if s == "EUR" {
			d = date.AddDate(0, 0, -1)
		}
		out = append(out, model.RateInput{Code: s, Base: base, Rate: "0.90000000", Date: d})
	}
	return out, nil
}

func TestBackfillRates_KeptFromLooksAtTheMissingCurrencies(t *testing.T) {
	db, f, ids := rateGapWorld(t)
	f.Rate(fixture.Rate{CurrencyID: ids["GBP"], PublishedAt: "2026-01-14"})
	svc := newGapSvc(db, "2026-03-20")
	ctx := context.Background()
	report, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodDay, day("2026-01-14"), day("2026-01-14"))
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	if len(report.Gaps) != 1 || !reflect.DeepEqual(report.Gaps[0].Missing, []string{"EUR"}) {
		t.Fatalf("gaps before = %+v, want only EUR missing on the 14th", report.Gaps)
	}
	var results []model.RateBackfill
	if err := svc.BackfillRates(ctx, partialFixLoader{}, report, func(r model.RateBackfill) { results = append(results, r) }); err != nil {
		t.Fatalf("BackfillRates: %v", err)
	}
	want := []model.KeptRates{{From: day("2026-01-13"), Codes: []string{"EUR"}}}
	if len(results) != 1 || !results[0].NoFix || !reflect.DeepEqual(results[0].Kept, want) {
		t.Errorf("results = %+v, want the 14th kept from the 13th", results)
	}
}

func TestBackfillRates_PartlyKeptDayNamesTheKeptCurrencies(t *testing.T) {
	db, _, _ := rateGapWorld(t)
	svc := newGapSvc(db, "2026-03-20")
	ctx := context.Background()
	report, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodDay, day("2026-01-14"), day("2026-01-14"))
	if err != nil {
		t.Fatalf("FindRateGaps: %v", err)
	}
	if len(report.Gaps) != 1 || !reflect.DeepEqual(report.Gaps[0].Missing, []string{"EUR", "GBP"}) {
		t.Fatalf("gaps before = %+v, want EUR and GBP missing on the 14th", report.Gaps)
	}
	var results []model.RateBackfill
	if err := svc.BackfillRates(ctx, partialFixLoader{}, report, func(r model.RateBackfill) { results = append(results, r) }); err != nil {
		t.Fatalf("BackfillRates: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %+v, want one", results)
	}
	r := results[0]
	if r.NoFix || !reflect.DeepEqual(r.Kept, []model.KeptRates{{From: day("2026-01-13"), Codes: []string{"EUR"}}}) {
		t.Errorf("result = %+v, want EUR kept from the 13th, GBP filled", r)
	}
}

// staggeredFixLoader answers EUR with the day before, GBP with two days before and the rest with
// the day itself.
type staggeredFixLoader struct{}

func (staggeredFixLoader) Load(_ context.Context, date time.Time, base string, symbols []string) ([]model.RateInput, error) {
	out := make([]model.RateInput, 0, len(symbols))
	for _, s := range symbols {
		d := date
		switch s {
		case "EUR":
			d = date.AddDate(0, 0, -1)
		case "GBP":
			d = date.AddDate(0, 0, -2)
		}
		out = append(out, model.RateInput{Code: s, Base: base, Rate: "0.90000000", Date: d})
	}
	return out, nil
}

func TestBackfillRates_KeptDatesStayPerCurrency(t *testing.T) {
	for _, tc := range []struct {
		name    string
		withXTS bool
	}{{"wholly kept", false}, {"partly kept", true}} {
		t.Run(tc.name, func(t *testing.T) {
			db, f, ids := rateGapWorld(t)
			missing := []string{"EUR", "GBP"}
			if tc.withXTS {
				f.Account(fixture.Account{UserID: f.User(fixture.User{Email: "xts@econumo.test"}), CurrencyID: ids["XTS"]})
				missing = append(missing, "XTS")
			}
			svc := newGapSvc(db, "2026-03-20")
			ctx := context.Background()
			report, err := svc.FindRateGaps(ctx, "USD", model.RatePeriodDay, day("2026-01-14"), day("2026-01-14"))
			if err != nil {
				t.Fatalf("FindRateGaps: %v", err)
			}
			if len(report.Gaps) != 1 || !reflect.DeepEqual(report.Gaps[0].Missing, missing) {
				t.Fatalf("gaps before = %+v, want %v missing on the 14th", report.Gaps, missing)
			}
			var results []model.RateBackfill
			if err := svc.BackfillRates(ctx, staggeredFixLoader{}, report, func(r model.RateBackfill) { results = append(results, r) }); err != nil {
				t.Fatalf("BackfillRates: %v", err)
			}
			want := []model.KeptRates{{From: day("2026-01-13"), Codes: []string{"EUR"}}, {From: day("2026-01-12"), Codes: []string{"GBP"}}}
			if len(results) != 1 || results[0].NoFix == tc.withXTS || !reflect.DeepEqual(results[0].Kept, want) {
				t.Errorf("results = %+v, want EUR kept from the 13th and GBP from the 12th", results)
			}
		})
	}
}

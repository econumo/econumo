package currency

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/model"
)

// FindRateGaps lists the periods in [from, to] where a currency in use has no
// rate against base. A zero from starts at the oldest transaction (today when
// there are none or it is in the future), a zero to ends today, and a to past
// today is clamped to today: future rates do not exist yet.
func (s *WriteService) FindRateGaps(ctx context.Context, base string, period model.RatePeriod, from, to time.Time) (model.RateGapReport, error) {
	base = normalizeCode(base)
	codes, err := s.write.CurrencyCodes(ctx)
	if err != nil {
		return model.RateGapReport{}, err
	}
	baseID, ok := codes[base]
	if !ok {
		return model.RateGapReport{}, fmt.Errorf("base currency %s is not a known currency", base)
	}

	today := periodStart(s.clock.Now(), model.RatePeriodDay)
	if from.IsZero() {
		first, ok, err := s.write.EarliestTransactionDate(ctx)
		if err != nil {
			return model.RateGapReport{}, err
		}
		// Future-dated transactions exist, so the oldest one can still be ahead
		// of today; the range then starts today.
		from = today
		if ok && first.Before(today) {
			from = first
		}
	}
	if to.IsZero() || to.After(today) {
		to = today
	}
	from, to = periodStart(from, period), periodStart(to, period)
	if from.After(to) {
		return model.RateGapReport{}, fmt.Errorf("start %s is after end %s", from.Format("2006-01-02"), to.Format("2006-01-02"))
	}

	used, err := s.write.UsedCurrencyCodes(ctx)
	if err != nil {
		return model.RateGapReport{}, err
	}
	used = slices.DeleteFunc(used, func(c string) bool { return c == base })
	report := model.RateGapReport{Base: base, Period: period, From: from, To: to, Currencies: used}
	if len(used) == 0 {
		return report, nil
	}

	rated, err := s.write.RatedPeriods(ctx, baseID, period, from, nextPeriod(to, period))
	if err != nil {
		return model.RateGapReport{}, err
	}
	have := make(map[model.RatedPeriod]bool, len(rated))
	for _, r := range rated {
		have[model.RatedPeriod{Start: r.Start.UTC(), Code: r.Code}] = true
	}
	for p := from; !p.After(to); p = nextPeriod(p, period) {
		var missing []string
		for _, code := range used {
			if !have[model.RatedPeriod{Start: p, Code: code}] {
				missing = append(missing, code)
			}
		}
		if len(missing) > 0 {
			report.Gaps = append(report.Gaps, model.RateGap{Start: p, Missing: missing})
		}
	}
	return report, nil
}

// BackfillRates loads the rates of every gap in the report, one loader
// request per gap, dated the gap's first day. It stops at the first failure;
// the gaps already filled stay stored, so running it again resumes.
//
// Each request asks for every global currency, not only the missing ones, so
// a backfilled date is as complete as one the in-process updater writes.
func (s *WriteService) BackfillRates(ctx context.Context, loader RateLoader, report model.RateGapReport, progress func(model.RateBackfill)) error {
	if len(report.Gaps) == 0 {
		return nil
	}
	codes, err := s.AvailableCodes(ctx)
	if err != nil {
		return err
	}
	symbols := slices.DeleteFunc(codes, func(c string) bool { return c == report.Base })
	for _, gap := range report.Gaps {
		rates, err := loader.Load(ctx, gap.Start, report.Base, symbols)
		if err != nil {
			return fmt.Errorf("load rates for %s: %w", gap.Start.Format("2006-01-02"), err)
		}
		returned := make(map[string]bool, len(rates))
		newest := make(map[string]time.Time, len(gap.Missing))
		for i := range rates {
			code := normalizeCode(rates[i].Code)
			if slices.Contains(gap.Missing, code) && rates[i].Date.After(newest[code]) {
				newest[code] = rates[i].Date
			}
			returned[code] = true
			// Open Exchange Rates dates a past day's file by a timestamp that can
			// fall past midnight UTC, so a later date is filed under the day asked
			// for. An earlier one is a real fix of an earlier day (the ECB and
			// Frankfurter have none on weekends): a day gap keeps its date, while a
			// month gap files it under the month's first day, the rate in force
			// then, or a month starting on a weekend would stay open.
			if rates[i].Date.After(gap.Start) || report.Period == model.RatePeriodMonth {
				rates[i].Date = gap.Start
			}
		}
		stored, err := s.UpdateRates(ctx, rates)
		if err != nil {
			return fmt.Errorf("store rates for %s: %w", gap.Start.Format("2006-01-02"), err)
		}
		result := model.RateBackfill{Date: gap.Start, Missing: gap.Missing, Stored: stored}
		if report.Period == model.RatePeriodDay {
			result.Kept, result.NoFix = keptEarlier(gap, newest)
		}
		for _, code := range gap.Missing {
			if !returned[code] {
				result.Unavailable = append(result.Unavailable, code)
			}
		}
		if progress != nil {
			progress(result)
		}
	}
	return nil
}

// keptEarlier groups the missing currencies whose rows predate the day by the
// day of their fix, newest first, and reports whether none got the day's own fix.
func keptEarlier(gap model.RateGap, newest map[string]time.Time) ([]model.KeptRates, bool) {
	byDay := map[time.Time][]string{}
	filled := false
	for code, d := range newest {
		if !d.Before(gap.Start) {
			filled = true
			continue
		}
		from := periodStart(d, model.RatePeriodDay)
		byDay[from] = append(byDay[from], code)
	}
	if len(byDay) == 0 {
		return nil, false
	}
	kept := make([]model.KeptRates, 0, len(byDay))
	for from, codes := range byDay {
		slices.Sort(codes)
		kept = append(kept, model.KeptRates{From: from, Codes: codes})
	}
	slices.SortFunc(kept, func(a, b model.KeptRates) int { return b.From.Compare(a.From) })
	return kept, !filled
}

func periodStart(t time.Time, period model.RatePeriod) time.Time {
	t = t.UTC()
	if period == model.RatePeriodDay {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func nextPeriod(t time.Time, period model.RatePeriod) time.Time {
	if period == model.RatePeriodDay {
		return t.AddDate(0, 0, 1)
	}
	return t.AddDate(0, 1, 0)
}

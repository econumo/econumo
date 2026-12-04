package budget

import (
	"context"
	"sort"
	"strconv"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) flowWindows(ctx context.Context, req model.GetFlowReportRequest, accounts []vo.Id, budgetStart time.Time, endCap *time.Time, day int, build func(reportWindow, time.Time) (model.FlowReportResult, error)) (*model.GetFlowReportResult, error) {
	if req.Step == "" {
		window, err := s.resolveReportWindow(ctx, req.From, req.To, accounts, endCap)
		if err != nil {
			return nil, err
		}
		item, err := build(window, time.Time{})
		if err != nil {
			return nil, err
		}
		return &model.GetFlowReportResult{Item: item}, nil
	}
	today := localToday(s.clock.Now(), reqctx.Location(ctx))
	from, hasFrom, err := parseReportMonth(req.From, "from")
	if err != nil {
		return nil, err
	}
	to, hasTo, err := parseReportMonth(req.To, "to")
	if err != nil {
		return nil, err
	}
	active := model.PeriodOf(today, day)
	if !hasTo || to.After(active) {
		to = active
	}
	if endCap != nil && to.After(*endCap) {
		to = *endCap
	}
	var first *time.Time
	if len(accounts) > 0 {
		date, err := s.read.FirstTransactionDate(ctx, accounts)
		if err != nil {
			return nil, err
		}
		if date != nil {
			start := model.PeriodOf(date.UTC(), day)
			first = &start
		}
	}
	if !hasFrom {
		from = to
		if first != nil {
			from = *first
		}
	}
	window, err := boundedReportWindow(from, to, hasFrom)
	if err != nil {
		return nil, err
	}
	previous := reportWindow{window.from.AddDate(0, -window.months, 0), window.months}
	last := window.end().AddDate(0, -1, 0)
	if req.CompareYear != "" {
		year, err := time.Parse("2006", req.CompareYear)
		if err != nil || year.Year() < 1 || year.Year() >= window.from.Year() || last.Year() != window.from.Year() || !hasFrom {
			return nil, invalidChoice("compareYear")
		}
		previous.from = window.from.AddDate(year.Year()-window.from.Year(), 0, 0)
	}
	item, err := build(window, time.Time{})
	if err != nil {
		return nil, err
	}
	report := model.SpendingResult{From: window.from.Format(datetime.DateLayout), To: last.Format(datetime.DateLayout)}
	var prior, yearAgo model.FlowReportResult
	start, end := model.PeriodWindow(active, day)
	partial := last.Equal(active) && today.AddDate(0, 0, 1).Before(end)
	cutoff := func(w reportWindow) time.Time {
		if !partial {
			return time.Time{}
		}
		startEarlier, endEarlier := model.PeriodWindow(w.end().AddDate(0, -1, 0), day)
		until := startEarlier.Add(today.AddDate(0, 0, 1).Sub(start))
		if until.After(endEarlier) {
			return endEarlier
		}
		return until
	}
	if partial {
		report.Through = today.Format(datetime.DateLayout)
	}
	var inRange *spendingYears
	if hasFrom && first != nil && !previous.from.Before(*first) {
		until := cutoff(previous)
		if !until.IsZero() {
			report.PreviousThrough = until.AddDate(0, 0, -1).Format(datetime.DateLayout)
		}
		prior, err = build(previous, until)
		if err != nil {
			return nil, err
		}
		report.Comparable = true
		report.PreviousFrom = previous.from.Format(datetime.DateLayout)
		report.PreviousTo = previous.end().AddDate(0, -1, 0).Format(datetime.DateLayout)
	} else if req.CompareYear == "" && first != nil {
		inRange = fullSpendingYears(window, today, day)
		if inRange != nil {
			earlier := window.from.AddDate(0, inRange.offset, 0)
			report.Comparable = true
			report.ComparisonKind = "inRangeYears"
			report.PreviousFrom = earlier.Format(datetime.DateLayout)
			report.PreviousTo = earlier.AddDate(0, 11, 0).Format(datetime.DateLayout)
			report.LaterFrom = earlier.AddDate(1, 0, 0).Format(datetime.DateLayout)
			report.LaterTo = earlier.AddDate(1, 11, 0).Format(datetime.DateLayout)
		}
	}
	report.Step = req.Step
	if report.Step == "auto" {
		report.Step = "month"
		if window.months > 36 {
			report.Step = "quarter"
		}
	}
	buckets := spendingBuckets(window, report.Step, today, day, endCap)
	report.EstimateMonths = buckets[len(buckets)-1].completed
	annual := reportWindow{from: window.from.AddDate(-1, 0, 0), months: window.months}
	if first != nil && annual.end().After(*first) {
		if report.Comparable && inRange == nil && annual.from.Equal(previous.from) {
			yearAgo = prior
		} else {
			yearAgo, err = build(annual, cutoff(annual))
			if err != nil {
				return nil, err
			}
		}
		for i, b := range buckets {
			buckets[i].yearComparable = !annual.from.AddDate(0, b.start, 0).Before(*first)
		}
	}
	report.Expense = spendingSide(item.Expense, prior.Expense, yearAgo.Expense, buckets, window.months, report.Comparable, inRange)
	report.Income = spendingSide(item.Income, prior.Income, yearAgo.Income, buckets, window.months, report.Comparable, inRange)
	item.Spending = &report
	return &model.GetFlowReportResult{Item: item}, nil
}

// The two years are consecutive slices of the already converted range actuals.
type spendingYears struct{ offset int }

func fullSpendingYears(w reportWindow, today time.Time, day int) *spendingYears {
	// A budget year closes when its December reporting period ends.
	last := w.end().AddDate(0, -1, 0)
	december := time.Date(last.Year(), time.December, 1, 0, 0, 0, 0, time.UTC)
	_, closes := model.PeriodWindow(december, day)
	if december.After(last) || closes.After(today) {
		december = december.AddDate(-1, 0, 0)
	}
	earlier := december.AddDate(0, -23, 0)
	// Months before a budget's start are part of its report range, so they may
	// supply the earlier year just as they supply the range total.
	if earlier.Before(w.from) {
		return nil
	}
	return &spendingYears{offset: (earlier.Year()-w.from.Year())*12 + int(earlier.Month()-w.from.Month())}
}

type spendingSpan struct {
	yearComparable       bool
	first, last          string
	start, end           int
	completed, remaining int
}

func spendingBuckets(window reportWindow, step string, today time.Time, day int, endCap *time.Time) []spendingSpan {
	width := 1
	switch step {
	case "quarter":
		width = 3
	case "year":
		width = 12
	}
	active := model.PeriodOf(today, day)
	spans := []spendingSpan{}
	for i, m := range window.monthList() {
		offset := (int(m.Month()) - 1) % width
		key := m.Format(datetime.DateLayout)
		if i == 0 || offset == 0 {
			spans = append(spans, spendingSpan{first: key, start: i})
		}
		b := &spans[len(spans)-1]
		b.last = key
		b.end = i + 1
		fullLast := m.AddDate(0, width-1-offset, 0)
		if width > 1 && m.Equal(active) && b.end-b.start == offset+1 && (endCap == nil || !fullLast.After(*endCap)) {
			_, end := model.PeriodWindow(m, day)
			completed := offset
			if !today.AddDate(0, 0, 1).Before(end) {
				completed++
			}
			if completed > 0 && completed < width {
				b.completed = completed
				b.remaining = width - completed
			}
		}
	}
	return spans
}

type spendingPair struct {
	current, prior, yearAgo model.ReportRow
	total                   vo.DecimalNumber
}

func (p spendingPair) metadata() model.ReportRow {
	if p.current.Id != "" {
		return p.current
	}
	return p.prior
}

func pairSpendingRows(current, prior, yearAgo []model.ReportRow) []spendingPair {
	type key struct{ id, kind string }
	seen := map[key]int{}
	pairs := make([]spendingPair, 0, len(current))
	for _, r := range current {
		seen[key{r.Id, r.Kind}] = len(pairs)
		pairs = append(pairs, spendingPair{current: r, total: sumSpending(r.Amounts, 0, len(r.Amounts))})
	}
	for _, r := range prior {
		if i, ok := seen[key{r.Id, r.Kind}]; ok {
			pairs[i].prior = r
		} else {
			pairs = append(pairs, spendingPair{prior: r})
		}
	}
	annual := make(map[key]model.ReportRow, len(yearAgo))
	for _, r := range yearAgo {
		annual[key{r.Id, r.Kind}] = r
	}
	for i, p := range pairs {
		r := p.metadata()
		pairs[i].yearAgo = annual[key{r.Id, r.Kind}]
	}
	sort.Slice(pairs, func(i, j int) bool {
		a, b := pairs[i], pairs[j]
		if !a.total.Equals(b.total) {
			return a.total.IsGreaterThan(b.total)
		}
		x, y := a.metadata(), b.metadata()
		if x.Name != y.Name {
			return x.Name < y.Name
		}
		if x.Kind != y.Kind {
			return x.Kind < y.Kind
		}
		return x.Id < y.Id
	})
	return pairs
}

func childRows(children []model.ReportChildRow) []model.ReportRow {
	rows := make([]model.ReportRow, len(children))
	for i, c := range children {
		rows[i] = model.ReportRow{Id: c.Id, Kind: c.Kind, Name: c.Name, Icon: c.Icon, Amounts: c.Amounts}
		if c.OwnerUserId != "" {
			rows[i].OwnerUserId = &c.OwnerUserId
		}
	}
	return rows
}

func sumSpending(values []string, start, end int) vo.DecimalNumber {
	var total vo.DecimalNumber
	for i := start; i < end && i < len(values); i++ {
		total = total.Add(vo.NewDecimal(values[i]))
	}
	return total
}

func percent(value, base vo.DecimalNumber) float64 {
	n, _ := strconv.ParseFloat(value.Mul(vo.NewDecimal("100")).Div(base).String(), 64)
	return n
}

// A baseline below one display unit makes percentage changes misleading.
func spendingChangePercent(change, base vo.DecimalNumber) *float64 {
	if base.Abs().IsLessThan(vo.NewDecimal("1")) {
		return nil
	}
	return new(percent(change, base))
}

func spendingRow(meta model.ReportRow, pairs []spendingPair, spans []spendingSpan, months int, comparable bool, sideTotal vo.DecimalNumber, inRange *spendingYears) model.SpendingReportRow {
	r := model.SpendingReportRow{Id: meta.Id, Kind: meta.Kind, Name: meta.Name, Icon: meta.Icon, OwnerUserId: meta.OwnerUserId, FolderId: meta.FolderId, FolderName: meta.FolderName, Children: []model.SpendingReportRow{}, Buckets: make([]model.SpendingBucket, len(spans))}
	var total, previous vo.DecimalNumber
	// Year-over-year details belong to selectable rows. The synthetic remainder's
	// membership is ranked in the displayed range and can differ a year earlier.
	selectedPeriod := meta.Kind != "summary" && meta.Kind != "other"
	for i, span := range spans {
		var actual, prior, annual, plan, completedTotal vo.DecimalNumber
		hasPlan := false
		for _, pair := range pairs {
			actual = actual.Add(sumSpending(pair.current.Amounts, span.start, span.end))
			if span.completed > 0 {
				completedTotal = completedTotal.Add(sumSpending(pair.current.Amounts, span.start, span.start+span.completed))
			}
			if selectedPeriod && span.yearComparable {
				annual = annual.Add(sumSpending(pair.yearAgo.Amounts, span.start, span.end))
			}
			prior = prior.Add(sumSpending(pair.prior.Amounts, span.start, span.end))
			for m := span.start; m < span.end && m < len(pair.current.Planned); m++ {
				if v := pair.current.Planned[m]; v != "" {
					hasPlan = true
					plan = plan.Add(vo.NewDecimal(v))
				}
			}
		}
		b := model.SpendingBucket{First: span.first, Last: span.last, Total: actual.String(), Previous: prior.String()}
		if selectedPeriod && span.yearComparable {
			change := actual.Sub(annual)
			b.YearChange = new(change.String())
			b.YearPct = spendingChangePercent(change, annual)
		}
		if hasPlan {
			v := plan.String()
			b.Planned = &v
		}
		if span.completed > 0 {
			avg := completedTotal.Div(vo.NewDecimal(strconv.Itoa(span.completed)))
			estimate := completedTotal.Add(avg.Mul(vo.NewDecimal(strconv.Itoa(span.remaining))))
			// The open month contributes at least its actual, even if a large bill has already cleared.
			if open := actual.Sub(completedTotal); span.end-span.start > span.completed && open.IsGreaterThan(avg) {
				estimate = estimate.Add(open.Sub(avg))
			}
			b.Projected = new(estimate.String())
		}
		r.Buckets[i] = b
		total = total.Add(actual)
		previous = previous.Add(prior)
	}
	r.Total = total.String()
	later := total
	if inRange != nil {
		later = vo.NewDecimal("0")
		for _, p := range pairs {
			values := p.current.Amounts
			previous = previous.Add(sumSpending(values, inRange.offset, inRange.offset+12))
			later = later.Add(sumSpending(values, inRange.offset+12, inRange.offset+24))
		}
		r.ComparisonTotal = later.String()
	}
	r.Previous = previous.String()
	r.Change = "0"
	if comparable {
		change := later.Sub(previous)
		r.Change = change.String()
		r.Pct = spendingChangePercent(change, previous)
	}
	if !sideTotal.IsZero() {
		r.Share = percent(total, sideTotal)
	}
	r.MonthlyAvg = total.Div(vo.NewDecimal(strconv.Itoa(months))).String()
	return r
}

func spendingSide(current, prior, yearAgo []model.ReportRow, spans []spendingSpan, months int, comparable bool, inRange *spendingYears) model.SpendingSide {
	pairs := pairSpendingRows(current, prior, yearAgo)
	var sideTotal vo.DecimalNumber
	for _, p := range pairs {
		sideTotal = sideTotal.Add(p.total)
	}
	build := func(meta model.ReportRow, pairs []spendingPair) model.SpendingReportRow {
		return spendingRow(meta, pairs, spans, months, comparable, sideTotal, inRange)
	}
	rows := func(pairs []spendingPair) []model.SpendingReportRow {
		list := make([]model.SpendingReportRow, len(pairs))
		for i, p := range pairs {
			list[i] = build(p.metadata(), pairs[i:i+1])
		}
		return list
	}
	list := rows(pairs)
	for i, p := range pairs {
		list[i].Children = rows(pairSpendingRows(childRows(p.current.Children), childRows(p.prior.Children), childRows(p.yearAgo.Children)))
	}
	tail := pairs[min(5, len(pairs)):]
	return model.SpendingSide{
		Summary: build(model.ReportRow{Id: "summary", Kind: "summary"}, pairs),
		Rows:    list,
		Other:   build(model.ReportRow{Id: "other", Kind: "other"}, tail),
	}
}

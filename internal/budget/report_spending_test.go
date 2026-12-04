package budget_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestSpendingComparisonHistoryAndYear(t *testing.T) {
	h := newReportHarness(t)
	prior := h.f.Category(fixture.Category{UserID: h.user, Name: "Prior"})
	h.tx(0, h.acct, prior, "", "", "15", "2024-03-28 12:00:00")
	h.tx(0, h.acct, "", "", "", "10", "2024-05-01 12:00:00")
	h.tx(0, h.acct, "", "", "", "75", "2026-05-01 12:00:00")
	req := model.GetFlowReportRequest{From: "2026-03-01", To: "2026-12-01", CompareYear: "2024", Step: "month"}
	r := h.report(t, req).Spending
	if !r.Comparable || r.To != "2026-05-01" || r.PreviousFrom != "2024-03-01" || r.PreviousTo != "2024-05-01" {
		t.Fatalf("dates %+v", r)
	}
	s := r.Expense.Summary
	if s.Previous != "25" || s.Total != "75" || s.Change != "50" || s.Pct == nil || *s.Pct != 200 || s.MonthlyAvg != "25" || s.Share != 100 || s.Buckets[1].Previous != "0" || s.Buckets[2].Previous != "10" || s.Buckets[2].Projected != nil || s.Buckets[1].Projected != nil {
		t.Fatalf("summary %+v", s)
	}
	dropped := r.Expense.Rows[1]
	if dropped.Id != prior || dropped.Total != "0" || dropped.Previous != "15" || dropped.Pct == nil || *dropped.Pct != -100 {
		t.Fatalf("prior-only %+v", dropped)
	}
	req.From = "2026-02-01"
	r = h.report(t, req).Spending
	if r.Comparable || r.PreviousFrom != "" || r.PreviousTo != "" || r.Expense.Summary.Pct != nil || len(r.Expense.Rows) != 1 {
		t.Fatalf("incomplete comparison %+v", r)
	}
	req.From = ""
	req.CompareYear = ""
	r = h.report(t, req).Spending
	if r.Comparable || r.From != "2024-03-01" {
		t.Fatalf("all time %+v", r)
	}
}

func TestSpendingBucketsAndEverythingElse(t *testing.T) {
	h := newReportHarness(t)
	for i := 1; i <= 7; i++ {
		name := strconv.Itoa(i)
		cat := h.f.Category(fixture.Category{UserID: h.user, Name: name})
		h.tx(0, h.acct, cat, "", "", name, "2026-05-02 10:00:00")
	}
	h.tx(0, h.acct, "", "", "", "7", "2026-04-01 10:00:00")
	req := model.GetFlowReportRequest{From: "2026-04-01", Step: "quarter"}
	r := h.report(t, req).Spending
	b := r.Expense.Summary.Buckets[0]
	if b.Total != "35" || b.Projected == nil || *b.Projected != "42" || b.Planned != nil || r.Expense.Other.Total != "6" || r.Expense.Rows[0].Total != "7" {
		t.Fatalf("bucket %+v, other %+v", b, r.Expense.Other)
	}
	// This row spent seven in April and nothing yet in May.
	for _, row := range r.Expense.Rows {
		if row.Id == model.UncategorizedID {
			if got := row.Buckets[0].Projected; got == nil || *got != "21" {
				t.Fatalf("open month below its completed-month average: %+v", row.Buckets[0])
			}
		}
	}
	req.From = "2026-05-01"
	if got := h.report(t, req).Spending.Expense.Summary.Buckets[0].Projected; got != nil {
		t.Fatalf("clipped quarter projected %s", *got)
	}
	req.From = "2026-01-01"
	req.Step = "year"
	b = h.report(t, req).Spending.Expense.Summary.Buckets[0]
	if b.Projected == nil || *b.Projected != "47.25" {
		t.Fatalf("year %+v", b)
	}
}

func TestSpendingShiftedBudgetHistoryPlanAndProjection(t *testing.T) {
	h := newReportHarness(t)
	b := h.budget(t, "2026-04-01 00:00:00", h.acct)
	h.exec(t, "UPDATE budgets SET period_start_day = ? WHERE id = ?", 20, b)
	cat := h.f.Category(fixture.Category{UserID: h.user, Name: "Food"})
	el := h.f.BudgetElement(fixture.BudgetElement{BudgetID: b, ExternalID: cat, Type: 1})
	folder := h.f.BudgetFolder(fixture.BudgetFolder{BudgetID: b, Name: "Daily"})
	h.exec(t, "UPDATE budgets_elements SET folder_id = ? WHERE id = ?", folder, el)
	h.f.BudgetLimit(fixture.BudgetLimit{ElementID: el, Period: "2026-04-01 00:00:00", Amount: "100"})
	h.tx(0, h.acct, cat, "", "", "9", "2026-04-03 10:00:00")
	h.tx(0, h.acct, cat, "", "", "56", "2026-05-03 10:00:00")
	req := model.GetFlowReportRequest{BudgetId: b, From: "2026-04-01", Step: "quarter"}
	r := h.report(t, req).Spending
	if r.To != "2026-04-01" || r.PreviousFrom != "2026-03-01" || !r.Comparable {
		t.Fatalf("shifted ranges %+v", r)
	}
	row := r.Expense.Rows[0]
	bucket := row.Buckets[0]
	if row.FolderName != "Daily" || row.FolderId != folder || bucket.Previous != "9" || bucket.Total != "56" || bucket.Projected != nil || bucket.Planned == nil || *bucket.Planned != "100" {
		t.Fatalf("shifted row %+v", row)
	}
	req.From = ""
	if r = h.report(t, req).Spending; r.From != "2026-03-01" || r.Comparable {
		t.Fatalf("shifted all time %+v", r)
	}
	h.exec(t, "UPDATE budgets SET period_start_day = ? WHERE id = ?", 5, b)
	for _, end := range []string{"2026-04-01 00:00:00", "2026-05-01 00:00:00", "2026-06-01 00:00:00"} {
		h.exec(t, "UPDATE budgets SET ended_at = ? WHERE id = ?", end, b)
		req.From = "2026-04-01"
		req.Step = "quarter"
		projected := h.report(t, req).Spending.Expense.Summary.Buckets[0].Projected
		if (projected != nil) != (end == "2026-06-01 00:00:00") {
			t.Fatalf("quarter projection for end %s = %v", end, projected)
		}
		req.From = "2026-01-01"
		req.Step = "year"
		if p := h.report(t, req).Spending.Expense.Summary.Buckets[0].Projected; p != nil {
			t.Fatalf("year projection beyond end %s = %s", end, *p)
		}
		req.From = "2026-04-01"
		req.Step = "month"
		if p := h.report(t, req).Spending.Expense.Summary.Buckets[0].Projected; p != nil {
			t.Fatalf("shifted monthly projection for end %s = %v", end, p)
		}
	}
	req.Step = "quarter"
	h.exec(t, "UPDATE budgets SET ended_at = ? WHERE id = ?", "2026-03-01 00:00:00", b)
	req.From = "2026-03-01"
	req.CompareYear = "2025"
	req.To = "2026-12-01"
	if r = h.report(t, req).Spending; r.To != "2026-03-01" || r.Expense.Summary.Buckets[0].Projected != nil {
		t.Fatalf("ended %+v", r)
	}
}

func TestSpendingSameDayAndAnnualBuckets(t *testing.T) {
	h := newReportHarness(t)
	cat := h.f.Category(fixture.Category{UserID: h.user, Name: "Food"})
	budget := h.budget(t, "2024-01-01 00:00:00", h.acct)
	h.f.BudgetElement(fixture.BudgetElement{BudgetID: budget, ExternalID: cat, Type: 1})
	h.tx(0, h.acct, cat, "", "", "1", "2024-01-01 09:00:00")
	h.tx(0, h.acct, cat, "", "", "10", "2024-05-17 23:00:00")
	h.tx(0, h.acct, cat, "", "", "500", "2024-05-18 00:00:00")
	h.tx(0, h.acct, cat, "", "", "30", "2025-05-17 23:00:00")
	h.tx(0, h.acct, cat, "", "", "900", "2025-05-18 00:00:00")
	h.tx(0, h.acct, cat, "", "", "45", "2026-05-17 23:00:00")
	for _, scope := range []string{"", budget} {
		req := model.GetFlowReportRequest{BudgetId: scope, From: "2026-01-01", CompareYear: "2024", Step: "auto"}
		report := h.report(t, req).Spending
		row := report.Expense.Rows[0]
		may := row.Buckets[4]
		if report.Step != "month" || report.Through != "2026-05-17" || report.PreviousThrough != "2024-05-17" || row.Previous != "11" || may.Previous != "10" || may.YearChange == nil || *may.YearChange != "15" || may.YearPct == nil || *may.YearPct != 50 {
			t.Fatalf("scope %q, row %+v, May %+v, cutoffs %s/%s", scope, row, may, report.Through, report.PreviousThrough)
		}
		if scope != "" && (row.OwnerUserId == nil || *row.OwnerUserId != h.user) {
			t.Fatalf("owner %+v", row.OwnerUserId)
		}
		req.From, req.CompareYear = "2023-01-01", ""
		report = h.report(t, req).Spending
		if report.Step != "quarter" || report.ComparisonKind != "inRangeYears" || report.Expense.Rows[0].Buckets[0].YearChange != nil {
			t.Fatalf("long range %+v", report)
		}
	}
}

func TestSpendingEstimatesWithRentPaidOnTheFirst(t *testing.T) {
	h := newReportHarnessAt(t, time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	budget := h.budget(t, "2026-01-01 00:00:00", h.acct)
	cat := h.f.Category(fixture.Category{UserID: h.user, Name: "Rent"})
	h.f.BudgetElement(fixture.BudgetElement{BudgetID: budget, ExternalID: cat, Type: 1})
	h.tx(0, h.acct, cat, "", "", "0.01", "2025-01-01 12:00:00")
	for month := time.January; month <= time.December; month++ {
		at := time.Date(2026, month, 1, 12, 0, 0, 0, time.UTC)
		h.tx(0, h.acct, cat, "", "", "2600", at.Format(time.DateTime))
	}
	for _, scope := range []string{"", budget} {
		for _, tc := range []struct {
			step, want string
			completed  int
		}{{"month", "", 0}, {"quarter", "7800", 2}, {"year", "31200", 11}} {
			req := model.GetFlowReportRequest{BudgetId: scope, From: "2026-01-01", CompareYear: "2025", Step: tc.step}
			r := h.report(t, req).Spending
			if r.EstimateMonths != tc.completed || r.Through != "2026-12-03" || !r.Comparable || r.Expense.Summary.Pct != nil || r.Expense.Rows[0].Pct != nil {
				t.Fatalf("cutoff %s, comparison against a cent: %+v", r.Through, r.Expense.Summary)
			}
			for _, row := range []model.SpendingReportRow{r.Expense.Summary, r.Expense.Rows[0]} {
				for i, b := range row.Buckets {
					if i != len(row.Buckets)-1 || tc.want == "" {
						if b.Projected != nil {
							t.Fatalf("%s/%s unexpected estimate %s", tc.step, b.First, *b.Projected)
						}
					} else if b.Projected == nil || *b.Projected != tc.want {
						t.Fatalf("%s/%s estimate %+v, want %s", tc.step, b.First, b, tc.want)
					}
				}
			}
		}
	}
}

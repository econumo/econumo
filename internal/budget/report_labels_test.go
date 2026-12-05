package budget_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
	transactionrepo "github.com/econumo/econumo/internal/transaction/repo"
)

func (h *reportHarness) labelled(t *testing.T, tx fixture.Transaction, labels ...string) {
	t.Helper()
	tx.UserID = h.user
	id := h.f.Transaction(tx)
	for _, label := range labels {
		h.exec(t, "INSERT INTO transactions_labels (transaction_id,label_id) VALUES (?,?)", id, label)
	}
}

func TestReportLabelRowMatchesTransactions(t *testing.T) {
	h := newReportHarness(t)
	h.svc.SetTransactionLabels(transactionrepo.NewRepo(h.tdb.Engine, h.tdb.TX))
	owner := vo.MustParseId(h.user)
	business := h.f.Label(fixture.Label{UserID: h.user, Name: "Business"})
	colleague := h.f.User(fixture.User{Name: "Colleague", Email: "colleague@flow.test"})
	h.f.AccountAccess(h.f.Account(fixture.Account{UserID: colleague}), h.user, 1)
	shared := h.f.Label(fixture.Label{UserID: colleague, Name: "Reimbursable", Archived: true})
	partner := h.f.User(fixture.User{Name: "Partner"})
	private := h.f.Label(fixture.Label{UserID: partner})
	savings := h.f.Account(fixture.Account{UserID: h.user, Name: "Savings"})
	deleted := h.f.Account(fixture.Account{UserID: h.user, Name: "Closed", Deleted: true})
	outside := h.f.Account(fixture.Account{UserID: partner, Name: "External"})
	budget := h.budget(t, "2024-01-01 00:00:00", h.acct, savings, deleted)
	h.exec(t, "UPDATE budgets_accounts SET is_savings = ? WHERE budget_id = ? AND account_id = ?", true, budget, savings)
	food := h.f.Category(fixture.Category{UserID: h.user, Name: "Food"})
	rent := h.f.Category(fixture.Category{UserID: h.user, Name: "Rent"})
	salary := h.f.Category(fixture.Category{UserID: h.user, Name: "Salary", Type: 1})
	tag := h.f.Tag(fixture.Tag{UserID: h.user, Name: "Work"})
	envelope := h.f.BudgetEnvelope(fixture.BudgetEnvelope{BudgetID: budget, Name: "Home"})
	h.f.EnvelopeCategory(envelope, rent)
	h.f.BudgetElement(fixture.BudgetElement{BudgetID: budget, ExternalID: envelope, Type: 0})
	eur := h.f.Currency(fixture.Currency{Code: "EUR", Symbol: "E"})
	h.f.Rate(fixture.Rate{CurrencyID: eur, BaseCurrencyID: fixture.USD, Rate: "0.5", PublishedAt: "2024-03-01"})
	element := h.f.BudgetElement(fixture.BudgetElement{BudgetID: budget, ExternalID: food, Type: 1, CurrencyID: eur})
	h.f.BudgetLimit(fixture.BudgetLimit{ElementID: element, Period: "2024-03-01 00:00:00", Amount: "100"})
	at := "2024-03-04 10:00:00"
	expense := func(acct, cat, tag, amount string, labels ...string) {
		h.labelled(t, fixture.Transaction{AccountID: acct, CategoryID: cat, TagID: tag, SpentAt: at, Amount: amount}, labels...)
	}
	expense(h.acct, food, "", "7", business, shared)
	expense(deleted, food, "", "3", shared)
	expense(h.acct, food, "", "4", private)
	expense(h.acct, food, tag, "11", business)
	expense(h.acct, "", tag, "1", shared)
	expense(h.acct, rent, "", "25", business)
	expense(h.acct, rent, "", "50")
	expense(savings, food, "", "6", business)
	h.labelled(t, fixture.Transaction{AccountID: h.acct, CategoryID: salary, TagID: tag, Amount: "90", Type: 1, SpentAt: at}, shared)
	h.labelled(t, fixture.Transaction{AccountID: h.acct, AccountRecipientID: savings, Amount: "30", AmountRecipient: "30", Type: 2, SpentAt: at}, business, shared)
	h.labelled(t, fixture.Transaction{AccountID: outside, AccountRecipientID: h.acct, Amount: "5", AmountRecipient: "5", Type: 2, SpentAt: at}, shared)
	h.labelled(t, fixture.Transaction{AccountID: outside, AccountRecipientID: h.acct, Amount: "10", AmountRecipient: "10", Type: 2, SpentAt: at})
	req := model.GetFlowReportRequest{BudgetId: budget, From: "2024-03-01", To: "2024-03-01", Step: "month", LabelIds: business + "," + shared + "," + private}
	report := h.report(t, req)
	eqAmounts(t, report.TransfersIn, "5")
	eqAmounts(t, report.Savings[0].Amounts, "24")
	if report.Spending.Expense.Summary.Total != "47" || report.Spending.Income.Summary.Total != "90" {
		t.Fatalf("filtered totals %s/%s", report.Spending.Expense.Summary.Total, report.Spending.Income.Summary.Total)
	}
	check := func(row model.ReportRow, selector model.BudgetTransactionListRequest, want string) {
		t.Helper()
		selector.BudgetId, selector.PeriodStart = budget, req.From
		list, err := h.svc.GetTransactionList(h.ctx, owner, selector)
		if err != nil {
			t.Fatal(err)
		}
		selected := map[string]bool{}
		var sum vo.DecimalNumber
		for _, tx := range list.Items {
			for _, id := range tx.LabelIds {
				if id == business || id == shared {
					sum = sum.Add(vo.NewDecimal(tx.Amount))
					selected[tx.Id] = true
					break
				}
			}
		}
		if !decEq(sum.String(), want) || !decEq(row.Amounts[0], sum.String()) {
			t.Fatalf("%s: row %s, transaction sum %s, want %s", row.Name, row.Amounts[0], sum.String(), want)
		}
		if len(row.Planned) > 0 && row.Planned[0] != "" {
			t.Fatalf("%s still has plan %v", row.Name, row.Planned)
		}
		selector.ReportRow = true
		for _, label := range []string{business, shared} {
			selector.LabelId = &label
			filtered, err := h.svc.GetTransactionList(h.ctx, owner, selector)
			if err != nil {
				t.Fatal(err)
			}
			for _, tx := range filtered.Items {
				if _, ok := selected[tx.Id]; !ok {
					t.Fatalf("%s returned outside row %s", row.Name, tx.Id)
				}
				selected[tx.Id] = false
			}
		}
		for id, missing := range selected {
			if missing {
				t.Fatalf("%s missing from drill %s", id, row.Name)
			}
		}
	}
	check(rowByName(t, report.Expense, "Food"), model.BudgetTransactionListRequest{CategoryId: &food}, "10")
	check(rowByName(t, report.Expense, "Home"), model.BudgetTransactionListRequest{EnvelopeId: &envelope}, "25")
	work := rowByName(t, report.Expense, "Work")
	check(work, model.BudgetTransactionListRequest{TagId: &tag}, "12")
	for _, child := range work.Children {
		selector := model.BudgetTransactionListRequest{TagId: &tag, CategoryId: &child.Id}
		want := "11"
		if child.Id == model.UncategorizedID {
			selector.CategoryId = nil
			selector.Uncategorized = true
			want = "1"
		}
		check(model.ReportRow{Name: child.Name, Amounts: child.Amounts}, selector, want)
	}
	check(rowByName(t, report.Income, "Salary"), model.BudgetTransactionListRequest{Income: true, CategoryId: &salary}, "90")
	req.BudgetId = ""
	personal := h.report(t, req)
	eqAmounts(t, rowByName(t, personal.Expense, "Food").Amounts, "27")
	eqAmounts(t, personal.TransfersIn, "5")
	for _, scope := range []string{"", budget} {
		req.BudgetId = scope
		req.LabelIds = ""
		unfiltered, _ := json.Marshal(h.report(t, req))
		for _, ignored := range []string{private, vo.NewId().String()} {
			req.LabelIds = ignored
			r := h.report(t, req)
			if r.LabelIds == nil || len(r.LabelIds) != 0 {
				t.Fatalf("effective labels = %v", r.LabelIds)
			}
			r.LabelIds = nil
			result, _ := json.Marshal(r)
			if string(result) != string(unfiltered) {
				t.Fatalf("unavailable label changed scope %q", scope)
			}
		}
	}
	for _, invalid := range []string{"bad-id", business + ",", strings.Repeat(business+",", 50) + business} {
		req.LabelIds = invalid
		if _, err := h.svc.GetFlowReport(h.ctx, owner, req); err == nil {
			t.Fatal("accepted invalid labelIds")
		}
	}
}

func TestSpendingInRangeFullYears(t *testing.T) {
	h := newReportHarness(t)
	label := h.f.Label(fixture.Label{UserID: h.user})
	budget := h.budget(t, "2024-01-01 00:00:00", h.acct)
	for _, tx := range []struct{ at, amount string }{{"2024-01-12", "20"}, {"2025-02-01", "30"}, {"2026-01-01", "40"}} {
		h.labelled(t, fixture.Transaction{AccountID: h.acct, Amount: tx.amount, SpentAt: tx.at + " 12:00:00"}, label)
	}
	h.tx(0, h.acct, "", "", "", "200", "2025-01-01 09:00:00")
	for _, scope := range []string{"", budget} {
		req := model.GetFlowReportRequest{From: "2023-09-01", To: "2026-05-01", BudgetId: scope, LabelIds: label, Step: "quarter"}
		for _, tc := range []struct {
			from, to   string
			comparable bool
		}{{"2024-01-01", "2025-12-01", true}, {"2023-09-01", "2026-03-01", true}, {"2024-02-01", "2026-05-01", false}, {"2024-01-01", "2025-11-01", false}} {
			req.From, req.To = tc.from, tc.to
			r := h.report(t, req).Spending
			if r.Comparable != tc.comparable {
				t.Fatalf("%s, %s–%s: comparable %t", scope, tc.from, tc.to, r.Comparable)
			}
			if !r.Comparable {
				continue
			}
			if r.ComparisonKind != "inRangeYears" || r.PreviousFrom != "2024-01-01" || r.PreviousTo != "2024-12-01" || r.LaterFrom != "2025-01-01" || r.LaterTo != "2025-12-01" {
				t.Fatalf("wrong years: %+v", r)
			}
			total := "50"
			if tc.to >= "2026-01-01" {
				total = "90"
			}
			for _, row := range []model.SpendingReportRow{r.Expense.Summary, r.Expense.Rows[0]} {
				if row.Total != total || row.Previous != "20" || row.ComparisonTotal != "30" || row.Change != "10" || row.Pct == nil || *row.Pct != 50 {
					t.Fatalf("row %+v", row)
				}
			}
		}
	}
	req := model.GetFlowReportRequest{From: "2023-01-01", To: "2026-12-01", Step: "year", BudgetId: budget}
	h.exec(t, "UPDATE budgets SET ended_at=? WHERE id=?", "2025-12-01 00:00:00", budget)
	if r := h.report(t, req).Spending; r.LaterTo != "2025-12-01" || r.Expense.Summary.ComparisonTotal != "230" {
		t.Fatalf("ended budget: %+v", r)
	}
	// Months before the budget's start are part of its report range, so they
	// still supply the earlier full year.
	h.exec(t, "UPDATE budgets SET started_at=? WHERE id=?", "2025-02-01 00:00:00", budget)
	if r := h.report(t, req).Spending; !r.Comparable || r.ComparisonKind != "inRangeYears" || r.PreviousFrom != "2024-01-01" || r.LaterTo != "2025-12-01" {
		t.Fatalf("budget started inside the later year: %+v", r)
	}
}

func TestLabelledComparisonsAndEstimate(t *testing.T) {
	h := newReportHarness(t)
	budget := h.budget(t, "2023-01-01 00:00:00", h.acct)
	label := h.f.Label(fixture.Label{UserID: h.user})
	for _, tc := range []struct{ date, amount string }{{"2025-01-30", "12"}, {"2026-01-15", "24"}, {"2026-05-05", "6"}} {
		h.labelled(t, fixture.Transaction{AccountID: h.acct, Amount: tc.amount, SpentAt: tc.date + " 13:00:00"}, label)
	}
	h.tx(0, h.acct, "", "", "", "1200", "2025-02-01 10:00:00")
	h.tx(0, h.acct, "", "", "", "900", "2026-02-01 10:00:00")
	h.tx(0, h.acct, "", "", "", "400", "2022-01-01 10:00:00")
	for _, scope := range []string{"", budget} {
		req := model.GetFlowReportRequest{BudgetId: scope, From: "2026-01-01", CompareYear: "2025", Step: "year", LabelIds: label}
		r := h.report(t, req).Spending
		sum := r.Expense.Summary
		if !r.Comparable || r.ComparisonKind != "" || sum.Total != "30" || sum.Previous != "12" || sum.Change != "18" || sum.Buckets[0].Projected == nil || *sum.Buckets[0].Projected != "72" {
			t.Fatalf("explicit years and estimate: %+v", sum)
		}
		req.CompareYear = ""
		req.From = "2024-01-01"
		r = h.report(t, req).Spending
		if r.ComparisonKind != "inRangeYears" || r.PreviousFrom != "2024-01-01" || r.Expense.Summary.Change != "12" || r.Expense.Summary.Previous != "0" {
			t.Fatalf("first labelled activity in later year: %+v", r)
		}
	}
}

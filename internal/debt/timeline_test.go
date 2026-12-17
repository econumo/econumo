package debt_test

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestTimelines_PlansMoveProjection(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	res := e.create(t, nil)
	months := []time.Time{ymd(2026, 4, 1), ymd(2026, 5, 1), ymd(2026, 6, 1)}

	plain, err := e.svc.Timelines(ctx, model.DebtTimelineRequest{Scope: e.scope(e.budget), DebtIDs: []string{res.Id}, Months: months, Today: ymd(2026, 3, 10)})
	if err != nil {
		t.Fatal(err)
	}
	planned, err := e.svc.Timelines(ctx, model.DebtTimelineRequest{Scope: e.scope(e.budget), DebtIDs: []string{res.Id}, Months: months, Today: ymd(2026, 3, 10),
		Plans: map[string]map[string]string{res.Id: {"2026-05-01": "3000"}}})
	if err != nil {
		t.Fatal(err)
	}
	p, q := plain[res.Id], planned[res.Id]
	if len(p.Months) != 3 || len(q.Months) != 3 {
		t.Fatalf("months = %v / %v", p.Months, q.Months)
	}
	apr := q.Months["2026-04-01"]
	if apr.ScheduledTotal != "1000" || apr.StillDue != "1000" {
		t.Errorf("April = %+v", apr)
	}
	if p.PayoffDate != "2027-03-01" || p.BasePayoffDate != p.PayoffDate || p.OverpaymentLeft != p.BaseOverpaymentLeft {
		t.Errorf("plain = %+v", p)
	}
	if q.PayoffDate >= q.BasePayoffDate || q.BasePayoffDate != p.PayoffDate {
		t.Errorf("an extra payment should bring the payoff forward: planned %s, base %s", q.PayoffDate, q.BasePayoffDate)
	}
	if !vo.NewDecimal(q.OverpaymentLeft).IsLessThan(vo.NewDecimal(q.BaseOverpaymentLeft)) || q.BaseOverpaymentLeft != p.OverpaymentLeft {
		t.Errorf("overpayment %s should be below base %s", q.OverpaymentLeft, q.BaseOverpaymentLeft)
	}
	if !vo.NewDecimal(q.Months["2026-05-01"].ClosingBalance).IsLessThan(vo.NewDecimal(p.Months["2026-05-01"].ClosingBalance)) {
		t.Errorf("May closing with the plan %s should be below %s", q.Months["2026-05-01"].ClosingBalance, p.Months["2026-05-01"].ClosingBalance)
	}
}

// The budget row of the current period and the debt's Overview (the forecast)
// read the same payments left and payoff, whatever the plans, the budget's
// periods and the payments recorded around today.
func TestTimelines_CurrentPeriodMatchesTheForecast(t *testing.T) {
	cases := []struct {
		name     string
		today    time.Time
		startDay int
		plans    map[string]string
		pay      time.Time
	}{
		{name: "extra in a later period", today: ymd(2026, 3, 10), plans: map[string]string{"2026-06-01": "3000"}},
		{name: "extra in the current period", today: ymd(2026, 3, 10), plans: map[string]string{"2026-03-01": "2000"}},
		{name: "periods start on the 15th", today: ymd(2026, 3, 10), startDay: 15, plans: map[string]string{"2026-05-01": "3000"}},
		{name: "payment recorded ahead of today", today: ymd(2026, 3, 10), pay: ymd(2026, 4, 1), plans: map[string]string{"2026-06-01": "3000"}},
		{name: "overdue due from last period", today: ymd(2026, 5, 10), plans: map[string]string{"2026-06-01": "3000"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			res := e.create(t, nil)
			if c.startDay != 0 {
				e.fakeBudget(e.budget).startDay = c.startDay
			}
			if !c.pay.IsZero() {
				e.expense(t, e.account, c.pay, "1000", "")
			}
			e.clock.now = c.today
			e.planOf(t, res.Id, c.plans)
			e.sync(t)
			startDay := max(c.startDay, 1)
			current := model.PeriodOf(c.today, startDay)
			got, err := e.svc.Timelines(context.Background(), model.DebtTimelineRequest{Scope: e.scope(e.budget), DebtIDs: []string{res.Id},
				Months: []time.Time{current}, Today: c.today, PeriodStartDay: startDay, Plans: map[string]map[string]string{res.Id: c.plans}})
			if err != nil {
				t.Fatal(err)
			}
			fc := e.forecast(t, res.Id)
			if fc.ExtraPlanned == "0" {
				t.Fatalf("forecast = %+v, want the plan to count as an extra", fc)
			}
			tl := got[res.Id]
			if left := tl.Months[current.Format("2006-01-02")].PaymentsLeft; left != fc.PaymentsLeft || tl.PayoffDate != fc.PayoffDate {
				t.Fatalf("current row = %d left, payoff %s; Overview = %d left, payoff %s", left, tl.PayoffDate, fc.PaymentsLeft, fc.PayoffDate)
			}
		})
	}
}

func TestTimelines_UnknownDebtIsLeftOut(t *testing.T) {
	e := newEnv(t)
	got, err := e.svc.Timelines(context.Background(), model.DebtTimelineRequest{DebtIDs: []string{vo.NewId().String()}, Months: []time.Time{ymd(2026, 4, 1)}})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestTimelines_ReadOnly(t *testing.T) {
	e := newEnv(t)
	res := e.create(t, nil)
	tx := e.expense(t, e.account, ymd(2026, 4, 1), "1000", "")
	april := []time.Time{ymd(2026, 4, 1)}

	got, err := e.svc.Timelines(context.Background(), model.DebtTimelineRequest{Scope: e.scope(e.budget), DebtIDs: []string{res.Id}, Months: april, Today: ymd(2026, 4, 15)})
	if err != nil {
		t.Fatal(err)
	}
	// The unsynced payment still counts: April's due is paid.
	if m := got[res.Id].Months["2026-04-01"]; m.StillDue != "0" {
		t.Errorf("April = %+v, want the payment counted in memory", m)
	}
	if s := e.splits(t, res.Id); len(s) != 0 {
		t.Errorf("Timelines stored splits %v", s)
	}
	e.sync(t)
	if s := e.splits(t, res.Id); s[tx] == "" {
		t.Errorf("Sync stored no split for the payment: %v", s)
	}
}

// The budget's timelines count the payments on its accounts only, and leave
// out a debt of another budget.
func TestTimelines_ScopeLimitsPayments(t *testing.T) {
	e := newEnv(t)
	res := e.create(t, nil)
	other := e.newBudget(e.user, "Other")
	e.elements.set(other, e.elements.items[e.budget][e.category])
	elsewhere := e.create(t, func(r *createSpec) { r.BudgetId = other })
	outside := e.f.Account(fixture.Account{UserID: e.user})
	e.expense(t, outside, ymd(2026, 4, 1), "1000", "")
	april := []time.Time{ymd(2026, 4, 1)}
	req := model.DebtTimelineRequest{Scope: e.scope(e.budget), DebtIDs: []string{res.Id, elsewhere.Id}, Months: april, Today: ymd(2026, 4, 15)}
	got, err := e.svc.Timelines(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if m := got[res.Id].Months["2026-04-01"]; m.StillDue != "1000" {
		t.Errorf("April = %+v, want the due unpaid: the payment is on another account", m)
	}
	if _, ok := got[elsewhere.Id]; ok {
		t.Error("a debt of another budget is in the timelines")
	}
	req.Scope.AccountIDs = append(req.Scope.AccountIDs, vo.MustParseId(outside))
	if got, err = e.svc.Timelines(context.Background(), req); err != nil || got[res.Id].Months["2026-04-01"].StillDue != "0" {
		t.Fatalf("with the account in scope: %+v, %v", got[res.Id], err)
	}
}

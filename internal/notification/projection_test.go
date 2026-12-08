package notification_test

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

var (
	today   = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	acct    = vo.MustParseId("01900000-0000-7000-8000-000000000001")
	other   = vo.MustParseId("01900000-0000-7000-8000-000000000002")
	tx1     = vo.MustParseId("01900000-0000-7000-8000-0000000000a1")
	tx2     = vo.MustParseId("01900000-0000-7000-8000-0000000000a2")
	tx3     = vo.MustParseId("01900000-0000-7000-8000-0000000000a3")
	tmpl1   = vo.MustParseId("01900000-0000-7000-8000-0000000000b1")
	tmpl2   = vo.MustParseId("01900000-0000-7000-8000-0000000000b2")
	tmpl3   = vo.MustParseId("01900000-0000-7000-8000-0000000000b3")
	dec     = vo.NewDecimal
	day     = func(n int) time.Time { return today.AddDate(0, 0, n) }
	yestNow = today.Add(-2 * time.Hour)
	nowTime = today.Add(10 * time.Hour)
)

func until(n int) time.Time { return today.AddDate(0, 0, n+1) }

func expense(id vo.Id, amount string, spentAt, createdAt time.Time, key string) notification.RealTx {
	return notification.RealTx{ID: id, Type: model.TransactionTypeExpense, AccountID: acct,
		Amount: dec(amount), AmountRecipient: dec(amount), SpentAt: spentAt, CreatedAt: createdAt, SortKey: key}
}

func income(id vo.Id, amount string, spentAt time.Time, key string) notification.RealTx {
	return notification.RealTx{ID: id, Type: model.TransactionTypeIncome, AccountID: acct,
		Amount: dec(amount), AmountRecipient: dec(amount), SpentAt: spentAt, CreatedAt: yestNow, SortKey: key}
}

func template(id vo.Id, typ model.TransactionType, amount string, next time.Time, recipient *vo.Id) *model.RecurringTransaction {
	return &model.RecurringTransaction{ID: id, Type: typ, AccountID: acct, AccountRecipID: recipient,
		Amount: amount, Schedule: model.RecurringScheduleMonthly, NextPaymentAt: next, ScheduledDay: int16(next.Day())}
}

type want struct {
	kind     model.PaymentKind
	id       vo.Id
	dueAtKey string
	date     time.Time
	amount   string
	needed   string
}

func check(t *testing.T, in notification.ProjectionInput, expected []want) {
	t.Helper()
	if in.AccountID.IsZero() {
		in.AccountID = acct
	}
	if in.Today.IsZero() {
		in.Today = today
	}
	if in.Until.IsZero() {
		in.Until = until(3)
	}
	if in.Kind == "" {
		in.Kind = model.KindNone
	}
	got := notification.Project(in)
	if len(got) != len(expected) {
		t.Fatalf("got %d uncovered, want %d: %+v", len(got), len(expected), got)
	}
	for i, w := range expected {
		g := got[i]
		if g.Kind != w.kind || !g.ID.Equal(w.id) || g.DueAtKey != w.dueAtKey || !g.Date.Equal(w.date) ||
			!g.Amount.Equals(dec(w.amount)) || !g.Needed.Equals(dec(w.needed)) {
			t.Errorf("uncovered[%d] = {%s %s %q %s %s %s}, want {%s %s %q %s %s %s}", i,
				g.Kind, g.ID, g.DueAtKey, g.Date.Format(time.DateOnly), g.Amount, g.Needed,
				w.kind, w.id, w.dueAtKey, w.date.Format(time.DateOnly), w.amount, w.needed)
		}
	}
}

func TestProject_SpecExample(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("60"),
		Real: []notification.RealTx{
			expense(tx2, "20", day(1), yestNow, "b"),
			expense(tx1, "70", day(1), yestNow, "a"),
		},
	}, []want{
		{model.PaymentKindTransaction, tx1, "", day(1), "70", "10"},
		{model.PaymentKindTransaction, tx2, "", day(1), "20", "30"},
	})
}

func TestProject_TodaysSpendingAppliedFirst(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("100"),
		Real: []notification.RealTx{
			expense(tx1, "80", today, yestNow, "a"),
			expense(tx2, "30", today, nowTime, "b"),
		},
	}, []want{
		{model.PaymentKindTransaction, tx1, "", today, "80", "10"},
	})
}

func TestProject_CorrectionDatedTodayIsHistory(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Real:    []notification.RealTx{expense(tx1, "50", nowTime, nowTime, "a")},
	}, nil)
}

func TestProject_OverdueTemplateReducesButNeverWarns(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("100"),
		Templates: []*model.RecurringTransaction{
			template(tmpl1, model.TransactionTypeExpense, "90", day(-3), nil),
			template(tmpl2, model.TransactionTypeExpense, "20", day(1), nil),
		},
	}, []want{
		{model.PaymentKindRecurring, tmpl2, day(1).Format(time.DateOnly), day(1), "20", "10"},
	})
}

func TestProject_IncomeTemplatesIgnoredRealIncomeCounts(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Real:    []notification.RealTx{income(tx1, "50", day(1), "a")},
		Templates: []*model.RecurringTransaction{
			template(tmpl1, model.TransactionTypeIncome, "100", day(1), nil),
			template(tmpl2, model.TransactionTypeExpense, "40", day(1), nil),
		},
	}, nil)
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Templates: []*model.RecurringTransaction{
			template(tmpl1, model.TransactionTypeIncome, "100", day(1), nil),
			template(tmpl2, model.TransactionTypeExpense, "40", day(1), nil),
		},
	}, []want{
		{model.PaymentKindRecurring, tmpl2, day(1).Format(time.DateOnly), day(1), "40", "40"},
	})
}

func TestProject_IncomingTransferTemplateIgnored(t *testing.T) {
	in := template(tmpl1, model.TransactionTypeTransfer, "100", day(1), &acct)
	in.AccountID = other
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Templates: []*model.RecurringTransaction{
			in,
			template(tmpl2, model.TransactionTypeTransfer, "40", day(2), &other),
		},
	}, []want{
		{model.PaymentKindRecurring, tmpl2, day(2).Format(time.DateOnly), day(2), "40", "40"},
	})
}

func TestProject_SameAccountTransferTemplateZero(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Templates: []*model.RecurringTransaction{
			template(tmpl1, model.TransactionTypeTransfer, "40", day(1), &acct),
		},
	}, nil)
}

func TestProject_SameAccountRealTransferNets(t *testing.T) {
	r := notification.RealTx{ID: tx1, Type: model.TransactionTypeTransfer, AccountID: acct, RecipientID: &acct,
		Amount: dec("40"), AmountRecipient: dec("40"), SpentAt: day(1), CreatedAt: yestNow, SortKey: "a", RecipientSortKey: "b"}
	check(t, notification.ProjectionInput{Opening: dec("0"), Real: []notification.RealTx{r}}, nil)
}

func TestProject_UsesAccountCurrencyLegs(t *testing.T) {
	in := notification.RealTx{ID: tx1, Type: model.TransactionTypeTransfer, AccountID: other, RecipientID: &acct,
		Amount: dec("100"), AmountRecipient: dec("80"), SpentAt: day(1), CreatedAt: yestNow, SortKey: "z", RecipientSortKey: "a"}
	out := notification.RealTx{ID: tx2, Type: model.TransactionTypeTransfer, AccountID: acct, RecipientID: &other,
		Amount: dec("10"), AmountRecipient: dec("1000"), SpentAt: day(2), CreatedAt: yestNow, SortKey: "a", RecipientSortKey: "a"}
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Real:    []notification.RealTx{in, expense(tx3, "90", day(1), yestNow, "b"), out},
	}, []want{
		{model.PaymentKindTransaction, tx3, "", day(1), "90", "10"},
		{model.PaymentKindTransaction, tx2, "", day(2), "10", "20"},
	})
}

func TestProject_WeeklyTemplateTwiceInWindow(t *testing.T) {
	w := template(tmpl1, model.TransactionTypeExpense, "30", day(1), nil)
	w.Schedule = model.RecurringScheduleWeekly
	check(t, notification.ProjectionInput{
		Opening:   dec("50"),
		Until:     until(14),
		Templates: []*model.RecurringTransaction{w},
	}, []want{
		{model.PaymentKindRecurring, tmpl1, day(8).Format(time.DateOnly), day(8), "30", "10"},
	})
}

func TestProject_WindowBoundsInOwnerZone(t *testing.T) {
	zone := time.FixedZone("owner", 5*3600)
	localToday := time.Date(2026, 12, 5, 0, 0, 0, 0, zone)
	end := localToday.AddDate(0, 0, 4)
	last := end.AddDate(0, 0, -1)
	r1 := expense(tx1, "10", end, yestNow, "a")
	r2 := expense(tx2, "10", last.Add(23*time.Hour), yestNow, "a")
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Today:   localToday,
		Until:   end,
		Real:    []notification.RealTx{r1, r2},
		Templates: []*model.RecurringTransaction{
			template(tmpl1, model.TransactionTypeExpense, "5", end, nil),
			template(tmpl2, model.TransactionTypeExpense, "5", last, nil),
		},
	}, []want{
		{model.PaymentKindTransaction, tx2, "", last, "10", "10"},
		{model.PaymentKindRecurring, tmpl2, last.Format(time.DateOnly), last, "5", "15"},
	})
}

func limit(v string) *vo.DecimalNumber {
	d := dec(v)
	return &d
}

func oneExpense(amount string) []notification.RealTx {
	return []notification.RealTx{expense(tx1, amount, day(1), yestNow, "a")}
}

func payment(amount, needed string) []want {
	return []want{{model.PaymentKindTransaction, tx1, "", day(1), amount, needed}}
}

func TestNoneOpeningNegativeNowWarns(t *testing.T) {
	check(t, notification.ProjectionInput{Kind: model.KindNone, Opening: dec("-50"), Real: oneExpense("20")},
		payment("20", "70"))
}

func TestNoneOpeningNegativeWarnsAfterALaterCredit(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("-10"),
		Real: []notification.RealTx{
			income(tx1, "100", day(1), "a"),
			expense(tx2, "200", day(2), yestNow, "a"),
		},
	}, []want{{model.PaymentKindTransaction, tx2, "", day(2), "200", "110"}})
}

func TestNoneIgnoresStrayLimit(t *testing.T) {
	check(t, notification.ProjectionInput{Kind: model.KindNone, NegativeLimit: limit("100"), Opening: dec("0"), Real: oneExpense("20")},
		payment("20", "20"))
}

func TestCreditCardWithinLimit(t *testing.T) {
	check(t, notification.ProjectionInput{Kind: model.KindCreditCard, NegativeLimit: limit("2000"), Opening: dec("-1800"), Real: oneExpense("150")}, nil)
}

func TestCreditCardExactlyAtLimit(t *testing.T) {
	check(t, notification.ProjectionInput{Kind: model.KindCreditCard, NegativeLimit: limit("2000"), Opening: dec("-1800"), Real: oneExpense("200")}, nil)
}

func TestCreditCardOverLimit(t *testing.T) {
	check(t, notification.ProjectionInput{Kind: model.KindCreditCard, NegativeLimit: limit("2000"), Opening: dec("-1800"), Real: oneExpense("300")},
		payment("300", "100"))
}

func TestCreditCardWithoutLimitNeverWarns(t *testing.T) {
	check(t, notification.ProjectionInput{
		Kind:      model.KindCreditCard,
		Opening:   dec("-1200"),
		Until:     until(40),
		Templates: []*model.RecurringTransaction{template(tmpl1, model.TransactionTypeExpense, "15", day(1), nil)},
	}, nil)
}

func TestCreditCardZeroLimit(t *testing.T) {
	check(t, notification.ProjectionInput{Kind: model.KindCreditCard, NegativeLimit: limit("0"), Opening: dec("10"), Real: oneExpense("20")},
		payment("20", "10"))
}

func TestCheckingOverdraft(t *testing.T) {
	check(t, notification.ProjectionInput{Kind: model.KindChecking, NegativeLimit: limit("100"), Opening: dec("0"), Real: oneExpense("150")},
		payment("150", "50"))
	check(t, notification.ProjectionInput{Kind: model.KindChecking, Opening: dec("0"), Real: oneExpense("20")},
		payment("20", "20"))
}

func TestSavingsOpeningNegativeWarns(t *testing.T) {
	check(t, notification.ProjectionInput{Kind: model.KindSavings, NegativeLimit: limit("100"), Opening: dec("-10"), Real: oneExpense("5")},
		payment("5", "15"))
}

func TestUnknownKindBehavesAsNone(t *testing.T) {
	check(t, notification.ProjectionInput{Kind: model.AccountKind("ca_tfsa"), Opening: dec("-5"), Real: oneExpense("5")},
		payment("5", "10"))
}

func TestProject_TodaysHistoryCountsTowardTheNextPayment(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("50"),
		Real: []notification.RealTx{
			expense(tx1, "60", today.Add(9*time.Hour), nowTime, "a"),
			expense(tx2, "500", day(1), yestNow, "a"),
		},
	}, []want{
		{model.PaymentKindTransaction, tx2, "", day(1), "500", "510"},
	})
}

func TestProject_ZeroOpeningPaymentWarns(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Real:    []notification.RealTx{expense(tx1, "20", day(1), yestNow, "a")},
	}, []want{
		{model.PaymentKindTransaction, tx1, "", day(1), "20", "20"},
	})
}

func TestProject_LaterCreditDoesNotChangeTheGate(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("10"),
		Real: []notification.RealTx{
			expense(tx1, "30", day(1), yestNow, "a"),
			income(tx2, "15", day(2), "a"),
			expense(tx3, "40", day(3), yestNow, "a"),
		},
	}, []want{
		{model.PaymentKindTransaction, tx1, "", day(1), "30", "20"},
		{model.PaymentKindTransaction, tx3, "", day(3), "40", "45"},
	})
}

func TestProject_PaymentLandingOnZeroIsCovered(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Real: []notification.RealTx{
			income(tx1, "20", day(1), "a"),
			expense(tx2, "20", day(1), yestNow, "b"),
			expense(tx3, "5", day(2), yestNow, "a"),
		},
	}, []want{
		{model.PaymentKindTransaction, tx3, "", day(2), "5", "5"},
	})
}

func TestProject_ZeroDeltaNeverWarns(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Real:    []notification.RealTx{expense(tx1, "0", day(1), yestNow, "a")},
		Templates: []*model.RecurringTransaction{
			template(tmpl1, model.TransactionTypeExpense, "0", day(1), nil),
		},
	}, nil)
}

func TestProject_TemplatePaymentsOrderedByDueAtThenID(t *testing.T) {
	check(t, notification.ProjectionInput{
		Opening: dec("0"),
		Real:    []notification.RealTx{expense(tx1, "5", day(1), yestNow, "z")},
		Templates: []*model.RecurringTransaction{
			template(tmpl3, model.TransactionTypeExpense, "3", day(1), nil),
			template(tmpl2, model.TransactionTypeExpense, "2", day(1), nil),
		},
	}, []want{
		{model.PaymentKindTransaction, tx1, "", day(1), "5", "5"},
		{model.PaymentKindRecurring, tmpl2, day(1).Format(time.DateOnly), day(1), "2", "7"},
		{model.PaymentKindRecurring, tmpl3, day(1).Format(time.DateOnly), day(1), "3", "10"},
	})
}

func TestProject_CompletedTemplateIgnored(t *testing.T) {
	c := template(tmpl1, model.TransactionTypeExpense, "30", day(1), nil)
	done := yestNow
	c.CompletedAt = &done
	check(t, notification.ProjectionInput{Opening: dec("0"), Templates: []*model.RecurringTransaction{c}}, nil)
}

package notification_test

import (
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func TestRekey_NoSecondTelegramAfterPost(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
	tpl := &model.RecurringTransaction{
		ID: vo.NewId(), UserID: h.user, Type: model.TransactionTypeExpense, AccountID: h.account,
		Amount: "80", Schedule: model.RecurringScheduleMonthly, NextPaymentAt: date(2026, 12, 7), ScheduledDay: 7,
	}
	h.facts.templates[h.account] = []*model.RecurringTransaction{tpl}
	h.link()
	n := h.promote()
	if n.PaymentKind != model.PaymentKindRecurring || n.DueAtKey != "2026-12-07" {
		t.Fatalf("row before post = %+v", n)
	}
	h.markSent(n.ID, h.at(2026, 12, 5, 10, 6))

	posted := h.addTx(model.TransactionTypeExpense, "90", date(2026, 12, 6), h.at(2026, 12, 5, 10, 30))
	h.facts.templates[h.account] = nil
	if err := h.svc.RecurringPosted(h.ctx, tpl.ID, tpl.NextPaymentAt, posted); err != nil {
		t.Fatal(err)
	}
	h.reconcile(h.at(2026, 12, 5, 11, 5))

	got := h.state(model.NotificationActive)
	if got.ID != n.ID || got.PaymentKind != model.PaymentKindTransaction || !got.PaymentID.Equal(posted) || got.DueAtKey != "" {
		t.Fatalf("row after post = %+v", got)
	}
	if ds := h.deliveries(got.ID); len(ds) != 1 || ds[0].Status != model.DeliverySent {
		t.Fatalf("deliveries after post = %+v", ds)
	}
}

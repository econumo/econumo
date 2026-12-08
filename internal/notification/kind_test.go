package notification_test

import (
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// setKind gives the watched account a kind and a fresh limit value, so a
// snapshot taken earlier never aliases it.
func (h *harness) setKind(kind model.AccountKind, negativeLimit string) {
	h.t.Helper()
	w := h.facts.watched[h.user]
	if len(w) != 1 {
		h.t.Fatalf("watched = %+v", w)
	}
	w[0].Kind, w[0].NegativeLimit = kind, nil
	if negativeLimit != "" {
		d := vo.NewDecimal(negativeLimit)
		w[0].NegativeLimit = &d
	}
}

// overdrawnBy sets the opening balance to -opening (spent on Dec 1) and adds
// a payment on Dec 7 entered in advance.
func (h *harness) overdrawnBy(opening, payment string) vo.Id {
	h.addTx(model.TransactionTypeExpense, opening, date(2026, 12, 1), date(2026, 12, 1))
	return h.addTx(model.TransactionTypeExpense, payment, date(2026, 12, 7), time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
}

func TestDispatch_LimitClearedAfterTheSnapshotSendsNothing(t *testing.T) {
	e := newDispatchEnv(t)
	e.setKind(model.KindCreditCard, "2000")
	e.overdrawnBy("1800", "300")
	e.link()
	n := e.promote()
	if !n.Needed.Equals(vo.NewDecimal("100")) {
		t.Fatalf("needed = %s, want 100", n.Needed)
	}
	// Fence calls: 1 expires claims, 2 opens the claim transaction, which
	// runs after the snapshot was read.
	e.onFence[2] = func() { e.setKind(model.KindCreditCard, "") }

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if e.client.attempts() != 0 {
		t.Fatal("sent a warning projected under the old limit")
	}
	if got := e.get(n.ID); got.State != model.NotificationActive {
		t.Fatalf("state = %s, want active until a fresh projection", got.State)
	}
	if d := e.delivery(n.ID); d.Status != model.DeliveryPending || d.Attempts != 0 {
		t.Fatalf("delivery = %+v, want pending", d)
	}

	e.onFence = map[int]func(){}
	e.dispatch(e.at(2026, 12, 5, 10, 7))
	if e.client.attempts() != 0 {
		t.Fatal("sent for a card without a limit")
	}
	if got := e.get(n.ID); got.State != model.NotificationResolved {
		t.Fatalf("state = %s, want resolved by the fresh projection", got.State)
	}
}

func TestDispatch_LimitLoweredAfterACoveredSnapshotKeepsTheWarning(t *testing.T) {
	e := newDispatchEnv(t)
	e.setKind(model.KindCreditCard, "100")
	e.overdrawnBy("100", "50")
	e.link()
	n := e.promote()
	e.setKind(model.KindCreditCard, "200")
	e.onFence[2] = func() { e.setKind(model.KindCreditCard, "100") }

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if e.client.attempts() != 0 {
		t.Fatal("sent during the race")
	}
	if got := e.get(n.ID); got.State != model.NotificationActive {
		t.Fatalf("state = %s, want active: the covered snapshot is stale", got.State)
	}
	if d := e.delivery(n.ID); d.Status != model.DeliveryPending {
		t.Fatalf("delivery = %+v, want pending", d)
	}

	e.onFence = map[int]func(){}
	e.dispatch(e.at(2026, 12, 5, 10, 7))
	sent := e.client.Sent()
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "Add 50.00 USD") {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestNeededRoundsUpWhenShown(t *testing.T) {
	e := newDispatchEnv(t)
	e.setKind(model.KindCreditCard, "9.999")
	e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 7), time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	e.link()
	n := e.promote()
	if !n.Needed.Equals(vo.NewDecimal("0.001")) {
		t.Fatalf("stored needed = %s, want the exact 0.001", n.Needed)
	}

	e.clock.t = e.at(2026, 12, 5, 10, 6)
	res, err := e.svc.List(e.ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Needed != "0.01" {
		t.Fatalf("items = %+v, want needed 0.01", res.Items)
	}

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if sent := e.client.Sent(); len(sent) != 1 || !strings.Contains(sent[0].Text, "Add 0.01 USD") {
		t.Fatalf("sent = %+v", sent)
	}
}

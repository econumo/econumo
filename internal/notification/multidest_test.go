package notification_test

import (
	"context"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

const testPush = "testpush"

// pushSender stands in for a multi-device provider (web push later): it has
// no sender instance and fails the addresses listed in errs.
type pushSender struct {
	mu   sync.Mutex
	errs map[string]error
	sent []notification.Recipient
}

func (*pushSender) Provider() string               { return testPush }
func (*pushSender) SenderInstance() (string, bool) { return "", true }

func (p *pushSender) Send(_ context.Context, r notification.Recipient, _ notification.Message) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.errs[r.Address]; err != nil {
		return err
	}
	p.sent = append(p.sent, r)
	return nil
}

// Two devices of one user get one delivery each, and each outcome is its
// own: the phone's success and the laptop's 403 do not touch each other.
func TestDispatch_SeveralDestinationsDeliverIndependently(t *testing.T) {
	e := newDispatchEnv(t)
	sender := &pushSender{errs: map[string]error{"laptop": telegram.ErrBlocked}}
	e.svc.UseSenderForTest(sender)
	devices := map[string]model.Destination{}
	for _, address := range []string{"laptop", "phone"} {
		d := model.Destination{ID: vo.NewId(), UserID: e.user, Provider: testPush, Address: address, ConnectedAt: date(2026, 12, 1)}
		if err := e.tg.r.ConnectDestination(e.ctx, d, nil); err != nil {
			t.Fatal(err)
		}
		devices[address] = d
	}
	e.link() // a Telegram chat too: not the installation's provider here

	e.shortOfRent()
	n := e.promote()
	ds := e.deliveries(n.ID)
	if len(ds) != 2 {
		t.Fatalf("deliveries = %+v, want one per device", ds)
	}
	for _, d := range ds {
		if d.Provider != testPush || d.Status != model.DeliveryPending {
			t.Fatalf("delivery = %+v", d)
		}
	}

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if len(sender.sent) != 1 || sender.sent[0].Address != "phone" || !sender.sent[0].DestinationID.Equal(devices["phone"].ID) {
		t.Fatalf("sent = %+v", sender.sent)
	}
	got := map[vo.Id]model.Delivery{}
	for _, d := range e.deliveries(n.ID) {
		got[d.DestinationID] = d
	}
	if d := got[devices["phone"].ID]; d.Status != model.DeliverySent || d.SentAt == nil {
		t.Fatalf("phone delivery = %+v", d)
	}
	if d := got[devices["laptop"].ID]; d.Status != model.DeliveryFailed || d.ErrorKind != "blocked" {
		t.Fatalf("laptop delivery = %+v", d)
	}
	if d, _ := e.tg.r.Destination(e.ctx, devices["laptop"].ID); d != nil {
		t.Fatalf("blocked device kept: %+v", d)
	}
	if d, _ := e.tg.r.Destination(e.ctx, devices["phone"].ID); d == nil {
		t.Fatal("the 403 removed the other device")
	}

	e.dispatch(e.at(2026, 12, 5, 10, 7))
	if len(sender.sent) != 1 {
		t.Fatalf("sent again: %+v", sender.sent)
	}
}

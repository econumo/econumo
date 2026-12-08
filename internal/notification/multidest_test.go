package notification_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

const testPush = "testpush"

// pushSender stands in for a multi-device provider: it has no sender instance
// and fails the addresses listed in errs. provider defaults to testPush.
type pushSender struct {
	provider string
	unknown  bool
	mu       sync.Mutex
	errs     map[string]error
	sent     []notification.Recipient
	msgs     []notification.Message
	calls    int
	// onSend runs at every send, before it answers.
	onSend func()
}

func (p *pushSender) Provider() string {
	if p.provider == "" {
		return testPush
	}
	return p.provider
}

func (p *pushSender) SenderInstance() (string, bool) { return "", !p.unknown }

func (p *pushSender) Send(_ context.Context, r notification.Recipient, m notification.Message) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.onSend != nil {
		p.onSend()
	}
	if err := p.errs[r.Address]; err != nil {
		return err
	}
	p.sent = append(p.sent, r)
	p.msgs = append(p.msgs, m)
	return nil
}

func (p *pushSender) sentTo(address string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, r := range p.sent {
		if r.Address == address {
			n++
		}
	}
	return n
}

func (p *pushSender) attempts() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// connectDevice stores a destination of provider for the env's user; a web
// push one gets keys and a live session.
func (e *dispatchEnv) connectDevice(provider, address string) model.Destination {
	e.t.Helper()
	d := model.Destination{ID: vo.NewId(), UserID: e.user, Provider: provider, Address: address, ConnectedAt: date(2026, 12, 1)}
	if provider == model.ProviderWebPush {
		d.Data = livePushData(e)
	}
	if err := e.tg.r.ConnectDestination(e.ctx, d, nil); err != nil {
		e.t.Fatal(err)
	}
	return d
}

// Two devices of one user get one delivery each, and each outcome is its
// own: the phone's success and the laptop's gone answer do not touch each
// other.
func TestDispatch_SeveralDestinationsDeliverIndependently(t *testing.T) {
	e := newDispatchEnv(t)
	sender := &pushSender{errs: map[string]error{"laptop": notification.ErrSendGone}}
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

// Promotion binds a delivery to every destination of every offered provider,
// and to none of a provider without a sender.
func TestPromotion_DeliversToEveryOfferedProvider(t *testing.T) {
	for _, tc := range []struct {
		name      string
		providers []string
		want      map[string]int
	}{
		{"push and telegram", []string{model.ProviderWebPush, model.ProviderTelegram}, map[string]int{model.ProviderWebPush: 2, model.ProviderTelegram: 1}},
		{"telegram only", []string{model.ProviderTelegram}, map[string]int{model.ProviderTelegram: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDispatchEnv(t)
			e.svc = notification.NewService(notification.Deps{
				Repo: e.repo, Destinations: e.tg.r, Users: e.users, Clock: e.clock,
				Tx: e.db.TX, Accounts: e.names, Transactions: e.names, Recurring: e.names,
			})
			for _, p := range tc.providers {
				e.svc.AddSenderForTest(&pushSender{provider: p})
			}
			if got := e.svc.Providers(); !slices.Equal(got, tc.providers) {
				t.Fatalf("providers = %v, want %v", got, tc.providers)
			}
			e.connectDevice(model.ProviderWebPush, "https://push.example/phone")
			e.connectDevice(model.ProviderWebPush, "https://push.example/laptop")
			e.link()

			e.shortOfRent()
			n := e.promote()
			got := map[string]int{}
			for _, d := range e.deliveries(n.ID) {
				got[d.Provider]++
			}
			if !maps.Equal(got, tc.want) {
				t.Fatalf("deliveries per provider = %v, want %v", got, tc.want)
			}
		})
	}
}

// pushBatch connects two web push devices at first and second, promotes one
// warning and moves first's delivery ahead of second's in the due list.
func pushBatch(t *testing.T, first, second string, errs map[string]error) (*dispatchEnv, *pushSender, vo.Id, model.Destination, model.Destination) {
	t.Helper()
	e := newDispatchEnv(t)
	sender := &pushSender{provider: model.ProviderWebPush, errs: errs}
	e.svc.UseSenderForTest(sender)
	a := e.connectDevice(model.ProviderWebPush, first)
	b := e.connectDevice(model.ProviderWebPush, second)
	e.shortOfRent()
	n := e.promote()
	ahead := e.deliveryTo(n.ID, a.ID).NextAttemptAt.Add(-time.Second)
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind("UPDATE notification_deliveries SET next_attempt_at = ? WHERE notification_id = ? AND destination_id = ?"),
		ahead, n.ID.String(), a.ID.String()); err != nil {
		t.Fatal(err)
	}
	return e, sender, n.ID, a, b
}

// A push service that fails holds only its own devices: a device on another
// service is still sent to in the same tick.
func TestDispatch_PushFailureStopsOnlyItsService(t *testing.T) {
	first, second := "https://one.push.example/a", "https://two.push.example/b"
	e, sender, n, a, b := pushBatch(t, first, second, map[string]error{first: notification.ErrSendTemporary})

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if sender.attempts() != 2 || sender.sentTo(second) != 1 {
		t.Fatalf("attempts = %d, sent to the other service = %d, want 2 and 1", sender.attempts(), sender.sentTo(second))
	}
	if d := e.deliveryTo(n, a.ID); d.Status != model.DeliveryPending || d.ErrorKind != "temporary" || d.Attempts != 1 {
		t.Fatalf("failed delivery = %+v", d)
	}
	if d := e.deliveryTo(n, b.ID); d.Status != model.DeliverySent {
		t.Fatalf("other service's delivery = %+v", d)
	}
}

// After a push service fails, its other devices are not tried in that tick:
// their rows wait for the failing row's next attempt, with no attempt
// counted and nothing else changed.
func TestDispatch_PushFailureHoldsTheSameService(t *testing.T) {
	first, second := "https://one.push.example/a", "https://one.push.example/b"
	e, sender, n, a, b := pushBatch(t, first, second, map[string]error{
		first: notification.ErrSendTemporary, second: notification.ErrSendTemporary,
	})
	before := e.deliveryTo(n, b.ID)

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if sender.attempts() != 1 {
		t.Fatalf("attempts = %d, want 1", sender.attempts())
	}
	failed := e.deliveryTo(n, a.ID)
	if failed.Status != model.DeliveryPending || failed.ErrorKind != "temporary" || failed.Attempts != 1 {
		t.Fatalf("failed delivery = %+v", failed)
	}
	d := e.deliveryTo(n, b.ID)
	if d.Status != model.DeliveryPending || d.Attempts != 0 || d.ClaimID != "" || d.ClaimUntil != nil ||
		d.ErrorKind != before.ErrorKind || d.SentAt != nil {
		t.Fatalf("held delivery = %+v, want only its next attempt moved from %+v", d, before)
	}
	if !d.NextAttemptAt.After(before.NextAttemptAt) || !d.NextAttemptAt.Equal(failed.NextAttemptAt) {
		t.Fatalf("held next attempt = %s, want the failing row's %s", d.NextAttemptAt, failed.NextAttemptAt)
	}

	e.dispatch(d.NextAttemptAt.Add(-time.Second))
	if sender.attempts() != 1 {
		t.Fatalf("attempts before the held time = %d, want 1", sender.attempts())
	}
	sender.mu.Lock()
	clear(sender.errs)
	sender.mu.Unlock()
	e.dispatch(d.NextAttemptAt)
	if sender.sentTo(second) != 1 {
		t.Fatalf("held device sent %d times at its next attempt, want 1", sender.sentTo(second))
	}
}

// Rows held for a failing push service leave the head of the due list, so a
// full batch of them cannot keep another service's row out of the batch.
func TestDispatch_HeldRowsDoNotStarveOtherServices(t *testing.T) {
	e := newDispatchEnv(t)
	sender := &pushSender{provider: model.ProviderWebPush, errs: map[string]error{}}
	e.svc.UseSenderForTest(sender)
	var failing []model.Destination
	for i := range 60 {
		address := fmt.Sprintf("https://one.push.example/%d", i)
		sender.errs[address] = notification.ErrSendTemporary
		failing = append(failing, e.connectDevice(model.ProviderWebPush, address))
	}
	other := e.connectDevice(model.ProviderWebPush, "https://two.push.example/b")
	e.shortOfRent()
	n := e.promote()
	behind := e.deliveryTo(n.ID, other.ID).NextAttemptAt.Add(time.Minute)
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind("UPDATE notification_deliveries SET next_attempt_at = ? WHERE notification_id = ? AND destination_id = ?"),
		behind, n.ID.String(), other.ID.String()); err != nil {
		t.Fatal(err)
	}

	start := behind.Add(time.Second)
	for tick := range 2 {
		if sender.sentTo(other.Address) > 0 {
			break
		}
		e.dispatch(start.Add(time.Duration(tick) * 5 * time.Second))
	}
	if sender.sentTo(other.Address) != 1 {
		t.Fatalf("other service sent %d times in the first two ticks, want 1 (attempts %d)", sender.sentTo(other.Address), sender.attempts())
	}

	attempted := 0
	for _, dest := range failing {
		d := e.deliveryTo(n.ID, dest.ID)
		if d.Status != model.DeliveryPending {
			t.Fatalf("failing service's delivery = %+v", d)
		}
		if d.Attempts > 0 {
			attempted++
			continue
		}
		if d.ClaimID != "" || d.ErrorKind != "" || d.SentAt != nil || !d.NextAttemptAt.After(start) {
			t.Fatalf("held delivery = %+v, want only a later next attempt", d)
		}
	}
	if attempted != 2 {
		t.Fatalf("failing service attempted %d times in two ticks, want one per tick", attempted)
	}
}

// One subscription's long Retry-After is that subscription's: the other rows
// of its service wait about a minute, keep attempts 0 and are not finished.
func TestDispatch_LongRetryAfterHoldsTheServiceBriefly(t *testing.T) {
	first, second := "https://one.push.example/a", "https://one.push.example/b"
	e, sender, n, a, b := pushBatch(t, first, second, map[string]error{
		first: notification.SendRetryAfter{After: 24 * time.Hour}, second: notification.ErrSendTemporary,
	})
	now := e.at(2026, 12, 5, 10, 6)

	e.dispatch(now)
	if sender.attempts() != 1 {
		t.Fatalf("attempts = %d, want 1", sender.attempts())
	}
	if d := e.deliveryTo(n, a.ID); d.Status != model.DeliverySkipped || d.ErrorKind != "expired" {
		t.Fatalf("failing delivery = %+v, want its own Retry-After to expire it", d)
	}
	d := e.deliveryTo(n, b.ID)
	if d.Status != model.DeliveryPending || d.Attempts != 0 || d.ErrorKind != "" || d.ClaimID != "" {
		t.Fatalf("held delivery = %+v, want pending, unattempted and unfinished", d)
	}
	if !d.NextAttemptAt.After(now) || d.NextAttemptAt.After(now.Add(time.Minute)) {
		t.Fatalf("held next attempt = %s, want within a minute of %s", d.NextAttemptAt, now)
	}
}

// A row on its fourth failure backs itself off for an hour, but holds the
// other rows of its service for a minute only.
func TestDispatch_FourthFailureHoldsTheServiceForAMinute(t *testing.T) {
	first, second := "https://one.push.example/a", "https://one.push.example/b"
	e, sender, n, a, b := pushBatch(t, first, second, map[string]error{
		first: notification.ErrSendTemporary, second: notification.ErrSendTemporary,
	})
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind("UPDATE notification_deliveries SET attempts = 3 WHERE notification_id = ? AND destination_id = ?"),
		n.String(), a.ID.String()); err != nil {
		t.Fatal(err)
	}
	now := e.at(2026, 12, 5, 10, 6)

	e.dispatch(now)
	if sender.attempts() != 1 {
		t.Fatalf("attempts = %d, want 1", sender.attempts())
	}
	if d := e.deliveryTo(n, a.ID); d.Attempts != 4 || !d.NextAttemptAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("failing delivery = %+v, want its own hour of backoff", d)
	}
	if d := e.deliveryTo(n, b.ID); d.Attempts != 0 || !d.NextAttemptAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("held delivery = %+v, want held for a minute", d)
	}
}

// A hold past a row's lifetime stops at the lifetime end; the row is not
// finished by the hold but ended by prepare on its own turn.
func TestDispatch_HeldRowStopsAtItsLifetime(t *testing.T) {
	first, second := "https://one.push.example/a", "https://one.push.example/b"
	e, sender, n, a, b := pushBatch(t, first, second, map[string]error{
		first: notification.ErrSendTemporary, second: notification.ErrSendTemporary,
	})
	lifetimeEnd := e.get(n).ActivatedAt.Add(24 * time.Hour)
	// the send takes 30 s, so the minute's hold starts 30 s before the end
	sender.onSend = func() { e.clock.t = e.clock.t.Add(30 * time.Second) }

	e.dispatch(lifetimeEnd.Add(-time.Minute))
	sender.onSend = nil
	if sender.attempts() != 1 {
		t.Fatalf("attempts = %d, want 1", sender.attempts())
	}
	held := e.deliveryTo(n, b.ID)
	if held.Status != model.DeliveryPending || held.Attempts != 0 || !held.NextAttemptAt.Equal(lifetimeEnd) {
		t.Fatalf("held delivery = %+v, want pending until the lifetime end %s", held, lifetimeEnd)
	}
	if d := e.deliveryTo(n, a.ID); d.Status != model.DeliverySkipped || d.ErrorKind != "expired" || d.Attempts != 1 {
		t.Fatalf("failing delivery = %+v, want its own backoff to expire it", d)
	}

	e.dispatch(lifetimeEnd)
	if sender.attempts() != 1 {
		t.Fatalf("attempts after the lifetime end = %d, want 1", sender.attempts())
	}
	if d := e.deliveryTo(n, b.ID); d.Status != model.DeliverySkipped || d.ErrorKind != "expired" || d.Attempts != 0 {
		t.Fatalf("held delivery = %+v, want ended as expired by its own turn", d)
	}
}

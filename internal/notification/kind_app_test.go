package notification_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const appClientID = "0190c4c2-7a3b-7c8d-9e0f-123456789abc"

const appText = "App: Notes\nRent is due tomorrow\nOpen in Econumo: https://econumo.test/apps/" + appClientID + "?p=%2Fbills%2F7"

type appEnv struct {
	*dispatchEnv
	apps          *fakeApps
	app, approval vo.Id
}

// newAppEnv is a dispatch env whose user approved the app appClientID with
// notifications; the fake answers it allowed with Send on and no bound.
func newAppEnv(t *testing.T) *appEnv {
	t.Helper()
	e := newDispatchEnv(t)
	client := vo.MustParseId(e.f.OAuthClient(fixture.OAuthClient{ID: appClientID, OwnerUserID: e.user.String()}))
	approval := vo.NewId()
	e.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: e.user.String(), ClientID: client.String(), Origin: "https://app.example", Access: "read", Notifications: true, ApprovalID: approval.String()})
	a := &appEnv{dispatchEnv: e, app: client, approval: approval}
	a.apps = &fakeApps{user: e.user, client: client, access: model.AppNotifyAccess{ApprovalID: approval, Send: true, Dot: true}}
	a.allow(true, nil)
	e.svc = notification.NewService(notification.Deps{
		Repo: hookedRepo{Repository: e.repo, e: e}, Destinations: e.tg.r, Users: e.users, Clock: e.clock, TelegramAvailable: true,
		Tx: e.db.TX, Accounts: e.names, Transactions: e.names, Recurring: e.names,
		TelegramClient: e.client, AppURL: "https://econumo.test", Apps: a.apps,
	})
	e.svc.SetBot(telegram.Bot{ID: testBotID, Username: "econumo_test_bot"})
	return a
}

func (a *appEnv) allow(send bool, since *time.Time) {
	a.apps.set(model.AppNotifyEligibility{State: model.AppNotifyAllowed, ApprovalID: a.approval, Send: send, SendSince: since, Name: "Notes"})
}

// plant stores an active app notification of the env's app activated at
// activated and expiring at expires, with one pending delivery to dest due
// at activation.
func (a *appEnv) plant(key string, activated, expires time.Time, dest vo.Id, provider string) vo.Id {
	a.t.Helper()
	id := vo.NewId()
	at := activated.UTC()
	if _, err := a.db.Raw.ExecContext(a.ctx, a.db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, client_id, approval_id, app_notification_id, app_text, app_path, expires_at, first_seen_at, activated_at, updated_at)
		VALUES (?, ?, 'app', 'active', ?, ?, ?, 'Rent is due tomorrow', '/bills/7', ?, ?, ?, ?)`), id.String(), a.user.String(), a.app.String(), a.approval.String(), key, expires.UTC(), at, at, at); err != nil {
		a.t.Fatal(err)
	}
	if err := a.repo.InsertDelivery(a.ctx, model.Delivery{NotificationID: id, DestinationID: dest, Provider: provider, Status: model.DeliveryPending, NextAttemptAt: at}); err != nil {
		a.t.Fatal(err)
	}
	return id
}

// scripted is a web push sender whose every call runs the next step; a call
// past the script succeeds.
type scripted struct {
	mu    sync.Mutex
	steps []func() error
	msgs  []notification.Message
	calls int
}

func (s *scripted) Provider() string               { return model.ProviderWebPush }
func (s *scripted) SenderInstance() (string, bool) { return "", true }
func (s *scripted) Send(_ context.Context, _ notification.Recipient, m notification.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.msgs = append(s.msgs, m)
	if i := s.calls - 1; i < len(s.steps) {
		return s.steps[i]()
	}
	return nil
}

func (s *scripted) attempts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// pushDevice makes the scripted sender the installation's only one and
// connects one device for it.
func (a *appEnv) pushDevice(steps ...func() error) (*scripted, model.Destination) {
	a.t.Helper()
	s := &scripted{steps: steps}
	a.svc.UseSenderForTest(s)
	return s, a.connectDevice(model.ProviderWebPush, "https://push.example/phone")
}

func TestAppKind_Prepare(t *testing.T) {
	activated := func(a *appEnv) time.Time { return a.at(2026, 12, 5, 10, 0) }
	week := func(a *appEnv) time.Time { return activated(a).AddDate(0, 0, 7) }
	for _, tc := range []struct {
		name string
		// setup runs after the row is planted and before the dispatch
		setup    func(a *appEnv, id vo.Id)
		dispatch func(a *appEnv) time.Time
		expires  func(a *appEnv) time.Time
		status   model.DeliveryStatus
		kind     string
		next     func(a *appEnv) time.Time
		text     string
	}{
		{name: "allowed", status: model.DeliverySent, text: appText},
		{name: "held", setup: func(a *appEnv, _ vo.Id) { a.apps.set(model.AppNotifyEligibility{State: model.AppNotifyHeld}) },
			status: model.DeliveryPending, next: func(a *appEnv) time.Time { return activated(a).Add(time.Minute + 15*time.Minute) }},
		{name: "held past the lifetime", setup: func(a *appEnv, _ vo.Id) { a.apps.set(model.AppNotifyEligibility{State: model.AppNotifyHeld}) },
			dispatch: func(a *appEnv) time.Time { return activated(a).Add(24 * time.Hour) }, status: model.DeliverySkipped, kind: "expired"},
		{name: "an unknown state is held", setup: func(a *appEnv, _ vo.Id) { a.apps.set(model.AppNotifyEligibility{}) },
			status: model.DeliveryPending, next: func(a *appEnv) time.Time { return activated(a).Add(time.Minute + 15*time.Minute) }},
		{name: "gone", setup: func(a *appEnv, _ vo.Id) { a.apps.set(model.AppNotifyEligibility{State: model.AppNotifyGone}) },
			status: model.DeliverySkipped, kind: "app"},
		{name: "another approval", setup: func(a *appEnv, _ vo.Id) {
			a.apps.set(model.AppNotifyEligibility{State: model.AppNotifyAllowed, ApprovalID: vo.NewId(), Send: true, Name: "Notes"})
		}, status: model.DeliverySkipped, kind: "generation"},
		{name: "send off", setup: func(a *appEnv, _ vo.Id) { a.allow(false, nil) }, status: model.DeliverySkipped, kind: "off"},
		{name: "activated before send came back", setup: func(a *appEnv, _ vo.Id) {
			since := activated(a).Add(time.Second)
			a.allow(true, &since)
		}, status: model.DeliverySkipped, kind: "off"},
		{name: "activated in the second send came back", setup: func(a *appEnv, _ vo.Id) {
			since := activated(a)
			a.allow(true, &since)
		}, status: model.DeliverySent, text: appText},
		{name: "user inactive", setup: func(a *appEnv, _ vo.Id) { a.users.inactive[a.user] = true }, status: model.DeliverySkipped, kind: "inactive"},
		{name: "outside the range", dispatch: func(a *appEnv) time.Time { return a.at(2026, 12, 5, 23, 0) },
			status: model.DeliveryPending, next: func(a *appEnv) time.Time { return a.at(2026, 12, 6, 0, 0) }},
		{name: "inbox switch off", setup: func(a *appEnv, _ vo.Id) {
			s := model.DefaultNotifySettings()
			s.Inbox = false
			a.users.settings[a.user] = s
		}, status: model.DeliverySent, text: appText},
		{name: "low balance switch off", setup: func(a *appEnv, _ vo.Id) {
			s := model.DefaultNotifySettings()
			s.LowBalance = false
			a.users.settings[a.user] = s
		}, status: model.DeliverySent, text: appText},
		{name: "dismissed", setup: func(a *appEnv, id vo.Id) {
			if _, err := a.db.Raw.ExecContext(a.ctx, a.db.Rebind(`UPDATE notifications SET state = 'dismissed' WHERE id = ?`), id.String()); err != nil {
				a.t.Fatal(err)
			}
		}, status: model.DeliverySkipped, kind: "dismissed"},
		{name: "expired", expires: func(a *appEnv) time.Time { return activated(a).Add(time.Hour) },
			dispatch: func(a *appEnv) time.Time { return activated(a).Add(2 * time.Hour) }, status: model.DeliverySkipped, kind: "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newAppEnv(t)
			link := a.link()
			expires := week(a)
			if tc.expires != nil {
				expires = tc.expires(a)
			}
			id := a.plant("k1", activated(a), expires, link.ID, model.ProviderTelegram)
			if tc.setup != nil {
				tc.setup(a, id)
			}
			at := activated(a).Add(time.Minute)
			if tc.dispatch != nil {
				at = tc.dispatch(a)
			}
			a.dispatch(at)

			d := a.delivery(id)
			if d.Status != tc.status || (tc.kind != "" && d.ErrorKind != tc.kind) {
				t.Fatalf("delivery = %+v, want %s %q", d, tc.status, tc.kind)
			}
			if tc.next != nil && !d.NextAttemptAt.Equal(tc.next(a)) {
				t.Fatalf("next attempt = %s, want %s", d.NextAttemptAt, tc.next(a))
			}
			sent := a.client.Sent()
			if tc.text == "" {
				if a.client.attempts() != 0 {
					t.Fatalf("sent %+v", sent)
				}
				return
			}
			if len(sent) != 1 || sent[0].ChatID != link.ChatID || sent[0].Text != tc.text {
				t.Fatalf("sent = %+v, want\n%q", sent, tc.text)
			}
		})
	}
}

func TestAppKind_PushPayload(t *testing.T) {
	a := newAppEnv(t)
	sender, device := a.pushDevice()
	activated := a.at(2026, 12, 5, 10, 0)
	id := a.plant("k1", activated, activated.AddDate(0, 0, 7), device.ID, model.ProviderWebPush)

	a.dispatch(activated.Add(time.Minute))
	if d := a.delivery(id); d.Status != model.DeliverySent {
		t.Fatalf("delivery = %+v", d)
	}
	if len(sender.msgs) != 1 || sender.msgs[0].Push == nil {
		t.Fatalf("messages = %+v", sender.msgs)
	}
	p := *sender.msgs[0].Push
	want := notification.PushContent{
		Tag: id.String(), Title: "App: Notes", Body: "Rent is due tomorrow",
		URL: "/apps/" + appClientID + "?p=%2Fbills%2F7", Expires: a.at(2026, 12, 5, 22, 0).Unix(),
	}
	if p != want {
		t.Fatalf("push = %+v, want %+v", p, want)
	}
	if sender.msgs[0].Text != "" {
		t.Fatalf("a push carries text %q", sender.msgs[0].Text)
	}
}

// firstAttempts are the four ways a claimed delivery comes back to pending.
// Each takes the env, so the delayed outcome can change the switches while
// the send is in flight, before its outcome is written.
var firstAttempts = []struct {
	name string
	send func(a *appEnv, change func()) func() error
}{
	{"temporary failure", func(_ *appEnv, _ func()) func() error {
		return func() error { return notification.ErrSendTemporary }
	}},
	{"retry after", func(_ *appEnv, _ func()) func() error {
		return func() error { return notification.SendRetryAfter{After: 10 * time.Minute} }
	}},
	{"not attempted", func(_ *appEnv, _ func()) func() error {
		return func() error { return notification.ErrSendNotAttempted }
	}},
	{"delayed outcome", func(_ *appEnv, change func()) func() error {
		return func() error {
			change()
			return notification.ErrSendTemporary
		}
	}},
}

// sendBackLater runs the first attempt of one app push and answers the
// delivery's row and when it is due again.
func sendBackLater(t *testing.T, a *appEnv, first func() error) (*scripted, vo.Id) {
	t.Helper()
	sender, device := a.pushDevice(first)
	activated := a.at(2026, 12, 5, 10, 0)
	id := a.plant("k1", activated, activated.AddDate(0, 0, 7), device.ID, model.ProviderWebPush)
	a.dispatch(activated.Add(time.Minute))
	if d := a.delivery(id); sender.attempts() != 1 || d.Status != model.DeliveryPending {
		t.Fatalf("after the first attempt: attempts=%d delivery=%+v", sender.attempts(), d)
	}
	return sender, id
}

func TestAppKind_NoBacklogAfterSendOffAndOn(t *testing.T) {
	for _, fa := range firstAttempts {
		t.Run(fa.name, func(t *testing.T) {
			a := newAppEnv(t)
			activated := a.at(2026, 12, 5, 10, 0)
			offAndOn := func() {
				a.allow(false, nil)
				since := activated.Add(time.Second)
				a.allow(true, &since)
			}
			sender, id := sendBackLater(t, a, fa.send(a, offAndOn))
			offAndOn()

			a.dispatch(a.delivery(id).NextAttemptAt)
			if d := a.delivery(id); d.Status != model.DeliverySkipped || d.ErrorKind != "off" {
				t.Fatalf("delivery = %+v, want skipped off", d)
			}
			if sender.attempts() != 1 {
				t.Fatalf("attempts = %d, want 1", sender.attempts())
			}
		})
	}
}

func TestAppKind_SendOffBetweenRetries(t *testing.T) {
	for _, fa := range firstAttempts {
		t.Run(fa.name, func(t *testing.T) {
			a := newAppEnv(t)
			off := func() { a.allow(false, nil) }
			sender, id := sendBackLater(t, a, fa.send(a, off))
			off()

			a.dispatch(a.delivery(id).NextAttemptAt)
			if d := a.delivery(id); d.Status != model.DeliverySkipped || d.ErrorKind != "off" {
				t.Fatalf("delivery = %+v, want skipped off", d)
			}
			if sender.attempts() != 1 {
				t.Fatalf("attempts = %d, want 1", sender.attempts())
			}
		})
	}
}

func TestAppKind_TerminalOutcomesAreNeverRewritten(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result error
		status model.DeliveryStatus
	}{
		{"sent", nil, model.DeliverySent},
		{"failed", notification.ErrSendPermanent, model.DeliveryFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newAppEnv(t)
			activated := a.at(2026, 12, 5, 10, 0)
			sender, device := a.pushDevice(func() error {
				a.allow(false, nil)
				since := activated.Add(time.Second)
				a.allow(true, &since)
				return tc.result
			})
			id := a.plant("k1", activated, activated.AddDate(0, 0, 7), device.ID, model.ProviderWebPush)

			a.dispatch(activated.Add(time.Minute))
			want := a.delivery(id)
			if want.Status != tc.status || want.Attempts != 1 {
				t.Fatalf("delivery = %+v, want %s", want, tc.status)
			}
			a.dispatch(activated.Add(time.Hour))
			a.dispatch(activated.Add(2 * time.Hour))
			if d := a.delivery(id); d.Status != want.Status || d.ErrorKind != want.ErrorKind || d.Attempts != 1 || sender.attempts() != 1 {
				t.Fatalf("delivery = %+v (attempts %d), want it kept as %+v", d, sender.attempts(), want)
			}
		})
	}
}

func TestAppKind_ANoticeSentAfterSendCameBackIsDelivered(t *testing.T) {
	a := newAppEnv(t)
	sender, device := a.pushDevice()
	since := a.at(2026, 12, 5, 10, 0)
	a.allow(true, &since)
	before := a.plant("before", since.Add(-time.Second), since.AddDate(0, 0, 7), device.ID, model.ProviderWebPush)
	tie := a.plant("tie", since, since.AddDate(0, 0, 7), device.ID, model.ProviderWebPush)
	after := a.plant("after", since.Add(time.Second), since.AddDate(0, 0, 7), device.ID, model.ProviderWebPush)

	a.dispatch(since.Add(time.Minute))
	if d := a.delivery(before); d.Status != model.DeliverySkipped || d.ErrorKind != "off" {
		t.Fatalf("the earlier one = %+v, want skipped off", d)
	}
	for name, id := range map[string]vo.Id{"tie": tie, "after": after} {
		if d := a.delivery(id); d.Status != model.DeliverySent {
			t.Fatalf("%s = %+v, want sent", name, d)
		}
	}
	if sender.attempts() != 2 {
		t.Fatalf("attempts = %d, want 2", sender.attempts())
	}
}

func TestAppKind_HeldWithoutAppFacts(t *testing.T) {
	a := newAppEnv(t)
	a.svc = notification.NewService(notification.Deps{
		Repo: a.repo, Destinations: a.tg.r, Users: a.users, Clock: a.clock, TelegramAvailable: true,
		Tx: a.db.TX, Accounts: a.names, Transactions: a.names, Recurring: a.names,
		TelegramClient: a.client, AppURL: "https://econumo.test",
	})
	a.svc.SetBot(telegram.Bot{ID: testBotID, Username: "econumo_test_bot"})
	link := a.link()
	activated := a.at(2026, 12, 5, 10, 0)
	id := a.plant("k1", activated, activated.AddDate(0, 0, 7), link.ID, model.ProviderTelegram)

	a.dispatch(activated.Add(time.Minute))
	if d := a.delivery(id); a.client.attempts() != 0 || d.Status != model.DeliveryPending || !d.NextAttemptAt.Equal(activated.Add(16*time.Minute)) {
		t.Fatalf("attempts=%d delivery=%+v", a.client.attempts(), d)
	}
}

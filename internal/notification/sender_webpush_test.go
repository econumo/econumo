package notification_test

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

// pushEnv is a dispatch env whose only sender is web push, over a Fake
// client.
type pushEnv struct {
	*dispatchEnv
	fake *webpush.Fake
	key  *ecdsa.PrivateKey
}

func newPushEnv(t *testing.T) *pushEnv {
	t.Helper()
	e := newDispatchEnv(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := &pushEnv{dispatchEnv: e, fake: &webpush.Fake{}, key: key}
	e.svc = notification.NewService(notification.Deps{
		Repo: hookedRepo{Repository: e.repo, e: e}, Destinations: e.tg.r, Users: e.users, Clock: e.clock,
		Tx: e.db.TX, Accounts: e.names, Transactions: e.names, Recurring: e.names,
		WebPush: p.fake, WebPushKey: key,
	})
	if got := e.svc.Providers(); len(got) != 1 || got[0] != model.ProviderWebPush {
		t.Fatalf("providers = %v", got)
	}
	return p
}

// livePushData is a subscription's keys and a live session of the env's user.
func livePushData(e *dispatchEnv) model.DestinationData {
	e.t.Helper()
	ua, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		e.t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	session := vo.NewId()
	e.users.sessions[session] = e.user
	return model.DestinationData{
		P256dh:    base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()),
		Auth:      base64.RawURLEncoding.EncodeToString(auth),
		SessionID: session.String(),
	}
}

// device stores an active push device of the env's user; edit changes it
// before it is stored.
func (e *pushEnv) device(label string, edit func(*model.Destination)) model.Destination {
	e.t.Helper()
	d := model.Destination{
		ID: vo.NewId(), UserID: e.user, Provider: model.ProviderWebPush,
		Address: "https://fcm.googleapis.com/fcm/send/" + label, SenderInstanceID: webpush.SenderInstance(e.key),
		DisplayName: label, Data: livePushData(e.dispatchEnv), ConnectedAt: date(2026, 12, 1),
	}
	if edit != nil {
		edit(&d)
	}
	if err := e.tg.r.ConnectDestination(e.ctx, d, nil); err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *pushEnv) stored(id vo.Id) model.Destination {
	e.t.Helper()
	d, err := e.tg.r.Destination(e.ctx, id)
	if err != nil || d == nil {
		e.t.Fatalf("destination %s: %+v, %v", id, d, err)
	}
	return *d
}

// answer makes the Fake answer each send with the next error, then accept.
func (e *pushEnv) answer(errs ...error) {
	var mu sync.Mutex
	e.fake.Result = func(webpush.Message) error {
		mu.Lock()
		defer mu.Unlock()
		if len(errs) == 0 {
			return nil
		}
		err := errs[0]
		errs = errs[1:]
		return err
	}
}

// warnings promotes the rent and extra more 10-debits on Dec 8, all short.
func (e *pushEnv) warnings(extra int) []*model.Notification {
	e.t.Helper()
	e.shortOfRent()
	for range extra {
		e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 8), date(2026, 12, 1))
	}
	e.reconcile(e.at(2026, 12, 5, 10, 0))
	e.reconcile(e.at(2026, 12, 5, 10, 5))
	rows := e.rows()
	if len(rows) != extra+1 {
		e.t.Fatalf("warnings = %d, want %d", len(rows), extra+1)
	}
	for _, n := range rows {
		if n.State != model.NotificationActive {
			e.t.Fatalf("warning not active: %+v", n)
		}
	}
	return rows
}

func payload(t *testing.T, m webpush.Message) map[string]any {
	t.Helper()
	var p map[string]any
	if err := json.Unmarshal(m.Payload, &p); err != nil {
		t.Fatalf("payload: %v", err)
	}
	return p
}

func TestPush_FullPayload(t *testing.T) {
	for _, inbox := range []bool{true, false} {
		t.Run(fmt.Sprintf("inbox %v", inbox), func(t *testing.T) {
			e := newPushEnv(t)
			e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: inbox, From: 9, To: 22}
			dev := e.device("phone", nil)
			e.shortOfRent()
			n := e.promote()

			e.dispatch(e.at(2026, 12, 5, 10, 6))
			msgs := e.fake.Messages()
			if len(msgs) != 1 || msgs[0].Endpoint != dev.Address {
				t.Fatalf("messages = %+v", msgs)
			}
			deadline := e.at(2026, 12, 5, 22, 0)
			if !msgs[0].Deadline.Equal(deadline) || msgs[0].P256dh == nil || len(msgs[0].Auth) != 16 {
				t.Fatalf("message = %+v", msgs[0])
			}
			p := payload(t, msgs[0])
			if p["v"] != float64(1) || p["tag"] != n.ID.String() || p["title"] != "Low balance" ||
				p["url"] != "/account/"+e.account.String() || p["expires"] != float64(deadline.Unix()) {
				t.Fatalf("payload = %v", p)
			}
			body, _ := p["body"].(string)
			for _, want := range []string{"Checking", "Rent: 120.00 USD", "Add 70.00 USD"} {
				if !strings.Contains(body, want) {
					t.Errorf("body %q lacks %q", body, want)
				}
			}
			if strings.Contains(body, "inbox") || strings.Contains(body, "http") {
				t.Errorf("body links somewhere: %q", body)
			}
			if d := e.delivery(n.ID); d.Status != model.DeliverySent || d.Attempts != 1 {
				t.Fatalf("delivery = %+v", d)
			}
		})
	}
}

func TestPush_Skips(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		edit         func(e *pushEnv, d *model.Destination)
	}{
		{"signed out", "signedOut", func(e *pushEnv, d *model.Destination) {
			delete(e.users.sessions, vo.MustParseId(d.Data.SessionID))
		}},
		{"session of another user", "signedOut", func(e *pushEnv, d *model.Destination) {
			e.users.sessions[vo.MustParseId(d.Data.SessionID)] = vo.NewId()
		}},
		{"unparseable session", "signedOut", func(_ *pushEnv, d *model.Destination) { d.Data.SessionID = "not-an-id" }},
		{"expired", "expired", func(_ *pushEnv, d *model.Destination) { d.Data.Expired = true }},
		{"three failures", "repair", func(_ *pushEnv, d *model.Destination) { d.Data.Failures = 3 }},
		{"missing keys", "repair", func(_ *pushEnv, d *model.Destination) { d.Data.P256dh = "" }},
		{"other instance", "destination", func(_ *pushEnv, d *model.Destination) { d.SenderInstanceID = "v1:another-key" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPushEnv(t)
			e.device("phone", func(d *model.Destination) { tc.edit(e, d) })
			e.shortOfRent()
			n := e.promote()

			e.dispatch(e.at(2026, 12, 5, 10, 6))
			if d := e.delivery(n.ID); d.Status != model.DeliverySkipped || d.ErrorKind != tc.reason || d.Attempts != 0 {
				t.Fatalf("delivery = %+v, want skipped %s", d, tc.reason)
			}
			if msgs := e.fake.Messages(); len(msgs) != 0 {
				t.Fatalf("sent: %+v", msgs)
			}
		})
	}
}

func TestPush_Deadline(t *testing.T) {
	t.Run("window close", func(t *testing.T) {
		e := newPushEnv(t)
		e.device("phone", nil)
		e.shortOfRent()
		e.promote()
		e.dispatch(e.at(2026, 12, 5, 21, 0))
		if msgs := e.fake.Messages(); len(msgs) != 1 || !msgs[0].Deadline.Equal(e.at(2026, 12, 5, 22, 0)) {
			t.Fatalf("messages = %+v", msgs)
		}
	})
	t.Run("lifetime", func(t *testing.T) {
		e := newPushEnv(t)
		e.device("phone", nil)
		e.shortOfRent()
		n := e.promote()
		lifetime := n.ActivatedAt.Add(24 * time.Hour)
		e.dispatch(lifetime.Add(-30 * time.Minute))
		msgs := e.fake.Messages()
		if len(msgs) != 1 || !msgs[0].Deadline.Equal(lifetime) || payload(t, msgs[0])["expires"] != float64(lifetime.Unix()) {
			t.Fatalf("messages = %+v, want the deadline at %s", msgs, lifetime)
		}
	})
	t.Run("under a minute left", func(t *testing.T) {
		e := newPushEnv(t)
		e.device("phone", nil)
		e.shortOfRent()
		n := e.promote()
		e.dispatch(e.at(2026, 12, 5, 21, 59).Add(time.Second))
		d := e.delivery(n.ID)
		if len(e.fake.Messages()) != 0 || d.Status != model.DeliveryPending || d.Attempts != 0 || !d.NextAttemptAt.Equal(e.at(2026, 12, 5, 22, 0)) {
			t.Fatalf("messages=%d delivery=%+v, want pending at the window close", len(e.fake.Messages()), d)
		}
	})
	t.Run("client did not attempt", func(t *testing.T) {
		e := newPushEnv(t)
		e.device("phone", nil)
		e.shortOfRent()
		n := e.promote()
		e.answer(webpush.ErrNotAttempted)
		logs := captureWarnings(t)
		e.dispatch(e.at(2026, 12, 5, 21, 0))
		d := e.delivery(n.ID)
		if len(e.fake.Messages()) != 1 || d.Status != model.DeliveryPending || d.Attempts != 0 || !d.NextAttemptAt.Equal(e.at(2026, 12, 5, 22, 0)) {
			t.Fatalf("delivery = %+v, want pending at the deadline", d)
		}
		if got := countMessage(logs.warnings(), "notification send failed"); got != 0 {
			t.Fatalf("send failure warnings = %d", got)
		}
	})
}

func TestPush_Outcomes(t *testing.T) {
	forbidden := &webpush.StatusError{Code: 403, Class: webpush.ErrForbidden}

	t.Run("gone marks the device expired", func(t *testing.T) {
		e := newPushEnv(t)
		dev := e.device("phone", nil)
		e.shortOfRent()
		n := e.promote()
		e.answer(&webpush.StatusError{Code: 410, Class: webpush.ErrGone})
		e.dispatch(e.at(2026, 12, 5, 10, 6))
		if d := e.delivery(n.ID); d.Status != model.DeliveryFailed || d.ErrorKind != "blocked" {
			t.Fatalf("delivery = %+v", d)
		}
		if got := e.stored(dev.ID); !got.Data.Expired || got.Data.SessionID != dev.Data.SessionID || got.Data.P256dh != dev.Data.P256dh {
			t.Fatalf("device = %+v, want expired with its data kept", got.Data)
		}
	})
	for _, k := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d forbidden then sent", k), func(t *testing.T) {
			e := newPushEnv(t)
			dev := e.device("phone", nil)
			rows := e.warnings(k)
			errs := make([]error, k)
			for i := range errs {
				errs[i] = forbidden
			}
			e.answer(errs...)
			e.dispatch(e.at(2026, 12, 5, 10, 6))
			if n := len(e.fake.Messages()); n != k+1 {
				t.Fatalf("sends = %d, want %d", n, k+1)
			}
			statuses := map[model.DeliveryStatus]int{}
			for _, n := range rows {
				statuses[e.delivery(n.ID).Status]++
			}
			if statuses[model.DeliveryFailed] != k || statuses[model.DeliverySent] != 1 {
				t.Fatalf("statuses = %v", statuses)
			}
			if got := e.stored(dev.ID).Data.Failures; got != 0 {
				t.Fatalf("failures = %d, want 0 after a sent push", got)
			}
		})
	}
	t.Run("three forbidden then repair", func(t *testing.T) {
		e := newPushEnv(t)
		dev := e.device("phone", nil)
		rows := e.warnings(3)
		e.answer(forbidden, forbidden, forbidden, forbidden)
		e.dispatch(e.at(2026, 12, 5, 10, 6))
		if n := len(e.fake.Messages()); n != 3 {
			t.Fatalf("sends = %d, want 3", n)
		}
		if got := e.stored(dev.ID).Data.Failures; got != 3 {
			t.Fatalf("failures = %d, want 3", got)
		}
		kinds := map[string]int{}
		for _, n := range rows {
			d := e.delivery(n.ID)
			kinds[string(d.Status)+"/"+d.ErrorKind]++
		}
		if kinds["failed/permanent"] != 3 || kinds["skipped/repair"] != 1 {
			t.Fatalf("deliveries = %v", kinds)
		}
	})
	t.Run("unknown is not retried", func(t *testing.T) {
		e := newPushEnv(t)
		e.device("phone", nil)
		e.shortOfRent()
		n := e.promote()
		e.answer(webpush.ErrUnknown)
		e.dispatch(e.at(2026, 12, 5, 10, 6))
		if d := e.delivery(n.ID); d.Status != model.DeliveryUnknown || d.ErrorKind != "unknown" || d.Attempts != 1 {
			t.Fatalf("delivery = %+v", d)
		}
		e.dispatch(e.at(2026, 12, 5, 11, 0))
		e.dispatch(e.at(2026, 12, 5, 15, 0))
		if n := len(e.fake.Messages()); n != 1 {
			t.Fatalf("sends = %d, want 1", n)
		}
	})
	t.Run("retry after", func(t *testing.T) {
		e := newPushEnv(t)
		e.device("phone", nil)
		e.shortOfRent()
		n := e.promote()
		e.answer(&webpush.RetryAfterError{Code: 429, After: 2 * time.Minute})
		at := e.at(2026, 12, 5, 10, 6)
		e.dispatch(at)
		if d := e.delivery(n.ID); d.Status != model.DeliveryPending || d.ErrorKind != "temporary" || !d.NextAttemptAt.Equal(at.Add(2*time.Minute)) {
			t.Fatalf("delivery = %+v, want pending at +2m", d)
		}
		e.dispatch(at.Add(2 * time.Minute))
		if d := e.delivery(n.ID); d.Status != model.DeliverySent || len(e.fake.Messages()) != 2 {
			t.Fatalf("delivery = %+v after the wait", d)
		}
	})
	t.Run("retry after past the lifetime", func(t *testing.T) {
		e := newPushEnv(t)
		e.device("phone", nil)
		e.shortOfRent()
		n := e.promote()
		e.answer(&webpush.RetryAfterError{Code: 503, After: 2 * time.Hour})
		e.dispatch(n.ActivatedAt.Add(23 * time.Hour))
		if d := e.delivery(n.ID); d.Status != model.DeliverySkipped || d.ErrorKind != "expired" || d.Attempts != 1 {
			t.Fatalf("delivery = %+v", d)
		}
	})
}

// The effects on one device land in send order even when the first
// outcome's write has to be retried.
func TestPush_OutcomesApplyInOrder(t *testing.T) {
	forbidden := &webpush.StatusError{Code: 403, Class: webpush.ErrForbidden}
	for _, tc := range []struct {
		name     string
		answers  []error
		failures int
	}{
		{"forbidden then sent", []error{forbidden, nil}, 0},
		{"sent then forbidden", []error{nil, forbidden}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPushEnv(t)
			dev := e.device("phone", nil)
			rows := e.warnings(1)
			e.answer(tc.answers...)
			// Fence calls: 1 expire, 2 first claim, 3 its outcome (fails), 4 the
			// second delivery's park.
			e.failFence[3] = errors.New("outcome write failed")
			at := e.at(2026, 12, 5, 10, 6)
			e.dispatch(at)
			if n := len(e.fake.Messages()); n != 1 {
				t.Fatalf("sends = %d, want 1", n)
			}
			e.dispatch(at.Add(time.Minute))
			if n := len(e.fake.Messages()); n != 2 {
				t.Fatalf("sends = %d, want 2", n)
			}
			for _, n := range rows {
				if d := e.delivery(n.ID); d.Attempts != 1 {
					t.Fatalf("delivery = %+v, want one send", d)
				}
			}
			if got := e.stored(dev.ID).Data.Failures; got != tc.failures {
				t.Fatalf("failures = %d, want %d", got, tc.failures)
			}
		})
	}
}

// An outcome written under a newer lease generation changes nothing on the
// device; written under its own generation it does.
func TestRecordOutcome_OlderGenerationPushEffects(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures int
		answer   error
		applied  func(model.DestinationData) model.DestinationData
	}{
		{"markExpired", 0, &webpush.StatusError{Code: 404, Class: webpush.ErrGone},
			func(d model.DestinationData) model.DestinationData { d.Expired = true; return d }},
		{"bumpFailures", 1, &webpush.StatusError{Code: 403, Class: webpush.ErrForbidden},
			func(d model.DestinationData) model.DestinationData { d.Failures = 2; return d }},
		{"resetFailures", 2, nil,
			func(d model.DestinationData) model.DestinationData { d.Failures = 0; return d }},
	} {
		for _, newer := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s newer %v", tc.name, newer), func(t *testing.T) {
				e := newPushEnv(t)
				dev := e.device("phone", func(d *model.Destination) { d.Data.Failures = tc.failures })
				e.shortOfRent()
				n := e.promote()
				e.answer(tc.answer)
				// Fence calls: 1 expire, 2 claim, 3 outcome (fails).
				e.failFence[3] = errors.New("outcome write failed")
				e.dispatch(e.at(2026, 12, 5, 10, 6))

				if newer {
					e.gen = 2
				}
				e.maintain(e.at(2026, 12, 5, 10, 7))
				if d := e.delivery(n.ID); d.Status == model.DeliverySending || d.Attempts != 1 {
					t.Fatalf("delivery = %+v, want the result recorded", d)
				}
				want := tc.applied(dev.Data)
				if newer {
					want = dev.Data
				}
				if got := e.stored(dev.ID).Data; got != want {
					t.Fatalf("device data = %+v, want %+v", got, want)
				}
			})
		}
	}
}

func TestPush_CorruptDataFailsOnlyThatDelivery(t *testing.T) {
	e := newPushEnv(t)
	healthy := e.device("phone", nil)
	bad := e.device("laptop", nil)
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind("UPDATE notification_destinations SET data = ? WHERE id = ?"), "not json", bad.ID.String()); err != nil {
		t.Fatal(err)
	}
	e.shortOfRent()
	n := e.promote()

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if msgs := e.fake.Messages(); len(msgs) != 1 || msgs[0].Endpoint != healthy.Address {
		t.Fatalf("messages = %+v", msgs)
	}
	if d := e.deliveryTo(n.ID, healthy.ID); d.Status != model.DeliverySent {
		t.Fatalf("healthy delivery = %+v", d)
	}
	if d := e.deliveryTo(n.ID, bad.ID); d.Status != model.DeliveryFailed || d.ErrorKind != "data" {
		t.Fatalf("corrupt delivery = %+v", d)
	}
	e.dispatch(e.at(2026, 12, 5, 10, 7))
	if d := e.deliveryTo(n.ID, bad.ID); d.Status != model.DeliveryFailed || d.ErrorKind != "data" || len(e.fake.Messages()) != 1 {
		t.Fatalf("corrupt delivery after a second tick = %+v", d)
	}
}

// allRecords keeps every log record at every level.
type allRecords struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *allRecords) Enabled(context.Context, slog.Level) bool { return true }
func (h *allRecords) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r.Clone())
	return nil
}
func (h *allRecords) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *allRecords) WithGroup(string) slog.Handler      { return h }

func TestPush_LogsNoSecrets(t *testing.T) {
	logs := &allRecords{}
	prev := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newPushEnv(t)
	dev := e.device("SENTINEL-ENDPOINT", func(d *model.Destination) { d.DisplayName = "SENTINEL-LABEL" })
	e.warnings(2)
	e.answer(
		&webpush.StatusError{Code: 400, Class: webpush.ErrPermanent},
		&webpush.StatusError{Code: 403, Class: webpush.ErrForbidden},
		&webpush.RetryAfterError{Code: 429, After: time.Minute},
	)
	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if n := len(e.fake.Messages()); n != 3 {
		t.Fatalf("sends = %d, want 3", n)
	}

	sentinels := []string{"SENTINEL-ENDPOINT", "SENTINEL-LABEL", dev.Address, dev.Data.P256dh, dev.Data.Auth, dev.Data.SessionID}
	want := map[string]bool{"permanent/400": true, "forbidden/403": true, "temporary/429": true}
	got := map[string]bool{}
	logs.mu.Lock()
	defer logs.mu.Unlock()
	for _, r := range logs.records {
		var text strings.Builder
		text.WriteString(r.Message)
		attrs := map[string]slog.Value{}
		r.Attrs(func(a slog.Attr) bool {
			attrs[a.Key] = a.Value
			fmt.Fprintf(&text, " %s=%v", a.Key, a.Value.Any())
			return true
		})
		for _, s := range sentinels {
			if strings.Contains(text.String(), s) {
				t.Errorf("log line %q carries a secret", text.String())
			}
		}
		if r.Message != "notification send failed" {
			continue
		}
		if r.Level != slog.LevelWarn || len(attrs) != 3 || attrs["destination_id"].String() != dev.ID.String() {
			t.Fatalf("send failure line = %s", text.String())
		}
		got[fmt.Sprintf("%s/%d", attrs["err_type"].String(), attrs["http_status"].Int64())] = true
	}
	if len(got) != len(want) {
		t.Fatalf("send failure lines = %v, want %v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Fatalf("send failure lines = %v, want %v", got, want)
		}
	}
}

func TestWebpushSender_MapsErrors(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "UTC")
	data := livePushData(&dispatchEnv{harness: h})
	r := notification.Recipient{Provider: model.ProviderWebPush, Address: "https://fcm.googleapis.com/fcm/send/x", Data: data}
	m := notification.Message{Push: &notification.PushContent{Tag: "t", Title: "Low balance", URL: "/account/a"}, Deadline: time.Unix(1765555200, 0)}
	for _, tc := range []struct {
		name   string
		err    error
		class  error
		status int
	}{
		{"accepted", nil, nil, 0},
		{"not attempted", webpush.ErrNotAttempted, notification.ErrSendNotAttempted, 0},
		{"forbidden", &webpush.StatusError{Code: 403, Class: webpush.ErrForbidden}, notification.ErrSendForbidden, 403},
		{"gone", &webpush.StatusError{Code: 410, Class: webpush.ErrGone}, notification.ErrSendGone, 410},
		{"permanent", &webpush.StatusError{Code: 400, Class: webpush.ErrPermanent}, notification.ErrSendPermanent, 400},
		{"redirect", webpush.ErrPermanent, notification.ErrSendPermanent, 0},
		{"temporary", webpush.ErrTemporary, notification.ErrSendTemporary, 0},
		{"retry after", &webpush.RetryAfterError{Code: 429, After: time.Minute}, notification.ErrSendTemporary, 429},
		{"unknown", webpush.ErrUnknown, notification.ErrSendUnknown, 0},
		{"unclassified", errors.New("boom"), notification.ErrSendUnknown, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &webpush.Fake{Result: func(webpush.Message) error { return tc.err }}
			snd := notification.NewWebpushSenderForTest(fake, key)
			if id, ok := snd.SenderInstance(); !ok || id != webpush.SenderInstance(key) || snd.Provider() != model.ProviderWebPush {
				t.Fatalf("instance = %q %v", id, ok)
			}
			got := snd.Send(context.Background(), r, m)
			if tc.class == nil {
				if got != nil {
					t.Fatalf("err = %v", got)
				}
				msgs := fake.Messages()
				if len(msgs) != 1 || msgs[0].Endpoint != r.Address || !msgs[0].Deadline.Equal(m.Deadline) {
					t.Fatalf("messages = %+v", msgs)
				}
				return
			}
			for _, secret := range []string{r.Address, data.P256dh, data.Auth} {
				if strings.Contains(got.Error(), secret) {
					t.Fatalf("error %q carries a secret", got)
				}
			}
			n := 0
			for _, c := range []error{notification.ErrSendNotAttempted, notification.ErrSendForbidden, notification.ErrSendGone, notification.ErrSendPermanent, notification.ErrSendTemporary, notification.ErrSendUnknown} {
				if errors.Is(got, c) {
					n++
				}
			}
			if !errors.Is(got, tc.class) || n != 1 {
				t.Fatalf("err = %v, want only %v", got, tc.class)
			}
			var retry notification.SendRetryAfter
			if errors.As(got, &retry) != (tc.name == "retry after") || (tc.name == "retry after" && retry.After != time.Minute) {
				t.Fatalf("retry after = %+v", retry)
			}
			var status notification.SendStatus
			if found := errors.As(got, &status); found != (tc.status != 0) || (found && status.HTTPStatus() != tc.status) {
				t.Fatalf("status = %v", status)
			}
		})
	}

	t.Run("bad keys", func(t *testing.T) {
		fake := &webpush.Fake{}
		bad := r
		bad.Data.Auth = "short"
		err := notification.NewWebpushSenderForTest(fake, key).Send(context.Background(), bad, m)
		if !errors.Is(err, notification.ErrSendPermanent) || len(fake.Messages()) != 0 || strings.Contains(err.Error(), "short") {
			t.Fatalf("err = %v, sent %d", err, len(fake.Messages()))
		}
	})
}

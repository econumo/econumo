package notification_test

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// deviceEnv runs the device routes over the real repositories, so the
// transaction, the unique endpoint and the ownership checks are the
// database's.
type deviceEnv struct {
	db        *dbtest.DB
	f         *fixture.Builder
	users     *fakeUsers
	repo      *notificationrepo.Repo
	dest      *notificationrepo.DestinationRepo
	clock     *movingClock
	key       *ecdsa.PrivateKey
	pub       string
	svc       *notification.Service
	alice     vo.Id
	bob       vo.Id
	aliceSes  vo.Id
	aliceSes2 vo.Id
	bobSes    vo.Id
	alicePAT  vo.Id
}

type deviceOpts struct {
	pushOff bool
	desktop bool
	wrap    func(notification.DestinationRepository) notification.DestinationRepository
}

func newDeviceEnv(t *testing.T) *deviceEnv {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	e := &deviceEnv{
		db: db, f: f, users: newFakeUsers(),
		repo:  notificationrepo.NewRepo(db.Engine, db.TX),
		dest:  notificationrepo.NewDestinationRepo(db.Engine, db.TX),
		clock: &movingClock{tgNow},
		key:   key, pub: webpush.PublicKeyB64(key),
		alice: vo.MustParseId(f.User(fixture.User{Email: "alice@example.test"})),
		bob:   vo.MustParseId(f.User(fixture.User{Email: "bob@example.test"})),
	}
	e.aliceSes, e.aliceSes2, e.bobSes, e.alicePAT = vo.NewId(), vo.NewId(), vo.NewId(), vo.NewId()
	e.users.sessions[e.aliceSes] = e.alice
	e.users.sessions[e.aliceSes2] = e.alice
	e.users.sessions[e.bobSes] = e.bob
	e.svc = e.service(deviceOpts{})
	return e
}

func (e *deviceEnv) service(o deviceOpts) *notification.Service {
	var dest notification.DestinationRepository = e.dest
	if o.wrap != nil {
		dest = o.wrap(dest)
	}
	d := notification.Deps{
		Repo: e.repo, Destinations: dest, Users: e.users, Tx: e.db.TX, Clock: e.clock,
		TelegramAvailable: true, TelegramClient: telegram.NewFake(tgBot),
		Desktop:    o.desktop,
		Background: func(f func()) { f() },
	}
	if !o.pushOff {
		d.WebPush, d.WebPushKey = &webpush.Fake{}, e.key
	}
	svc := notification.NewService(d)
	svc.SetBot(tgBot)
	return svc
}

type testSub struct{ endpoint, p256dh, auth string }

func newSub(t *testing.T, name string) testSub {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	return testSub{
		endpoint: "https://fcm.googleapis.com/fcm/send/" + name,
		p256dh:   base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()),
		auth:     base64.RawURLEncoding.EncodeToString(auth),
	}
}

func (s testSub) withNewKeys(t *testing.T) testSub {
	t.Helper()
	fresh := newSub(t, "x")
	fresh.endpoint = s.endpoint
	return fresh
}

func (e *deviceEnv) request(s testSub, label, replaces string) model.AddChannelDeviceRequest {
	return model.AddChannelDeviceRequest{
		Provider: model.ProviderWebPush, PublicKey: e.pub, Label: label, Replaces: replaces,
		Subscription: model.PushSubscription{Endpoint: s.endpoint, Keys: model.PushSubscriptionKeys{P256dh: s.p256dh, Auth: s.auth}},
	}
}

func (e *deviceEnv) add(t *testing.T, user, session vo.Id, s testSub, label, replaces string) *model.AddChannelDeviceResult {
	t.Helper()
	res, err := e.svc.AddChannelDevice(context.Background(), user, session, e.request(s, label, replaces))
	if err != nil {
		t.Fatalf("AddChannelDevice: %v", err)
	}
	return res
}

func (e *deviceEnv) addOK(t *testing.T, user, session vo.Id, s testSub, label, replaces string) model.PushDevice {
	t.Helper()
	res := e.add(t, user, session, s, label, replaces)
	if res.Result != model.AddDeviceOK || res.Device == nil {
		t.Fatalf("add = %+v, want ok with a device", res)
	}
	return *res.Device
}

func (e *deviceEnv) devices(t *testing.T, user vo.Id) []model.Destination {
	t.Helper()
	ds, err := e.dest.Destinations(context.Background(), user, model.ProviderWebPush)
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func (e *deviceEnv) allPushRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.db.Raw.QueryRow(e.db.Rebind(`SELECT COUNT(*) FROM notification_destinations WHERE provider = ?`), model.ProviderWebPush).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// pendingDelivery stores an active warning of the user with a pending
// delivery bound to the destination.
func (e *deviceEnv) pendingDelivery(t *testing.T, userID, destID vo.Id, provider string) vo.Id {
	t.Helper()
	ctx := context.Background()
	account := vo.MustParseId(e.f.Account(fixture.Account{UserID: userID.String()}))
	date := tgNow.AddDate(0, 0, 1)
	activated := tgNow
	n := &model.Notification{
		ID: vo.NewId(), UserID: userID, AccountID: account,
		Kind: model.NotificationKindLowBalance, State: model.NotificationActive,
		PaymentKind: model.PaymentKindTransaction, PaymentID: vo.NewId(),
		PaymentDate: &date, FirstSeenAt: tgNow, ActivatedAt: &activated, UpdatedAt: tgNow,
	}
	if err := e.repo.InsertLowBalance(ctx, n); err != nil {
		t.Fatal(err)
	}
	if err := e.repo.InsertDelivery(ctx, model.Delivery{
		NotificationID: n.ID, Provider: provider, DestinationID: destID,
		Status: model.DeliveryPending, NextAttemptAt: tgNow,
	}); err != nil {
		t.Fatal(err)
	}
	return n.ID
}

func (e *deviceEnv) deliveryStatus(t *testing.T, notificationID vo.Id) model.DeliveryStatus {
	t.Helper()
	ds, err := e.repo.Deliveries(context.Background(), notificationID)
	if err != nil || len(ds) != 1 {
		t.Fatalf("deliveries: %+v, err %v", ds, err)
	}
	return ds[0].Status
}

func (e *deviceEnv) settings(t *testing.T, user, session vo.Id) *model.NotificationSettings {
	t.Helper()
	got, err := e.svc.GetSettings(context.Background(), user, session)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func pushOf(t *testing.T, s *model.NotificationSettings) model.WebPushChannel {
	t.Helper()
	for _, c := range s.Channels {
		if ch, ok := c.(model.WebPushChannel); ok {
			return ch
		}
	}
	t.Fatalf("no webpush channel in %v", channelProviders(s))
	return model.WebPushChannel{}
}

func hasPush(s *model.NotificationSettings) bool {
	for _, c := range s.Channels {
		if _, ok := c.(model.WebPushChannel); ok {
			return true
		}
	}
	return false
}

func mustID(t *testing.T, s string) vo.Id {
	t.Helper()
	id, err := vo.ParseId(s)
	if err != nil {
		t.Fatalf("id %q: %v", s, err)
	}
	return id
}

func TestAddDevice_OkReturnsActiveDevice(t *testing.T) {
	e := newDeviceEnv(t)
	d := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a1"), "  iPhone  ", "")
	if d.State != model.PushDeviceActive || !d.ThisSession || d.Label != "iPhone" || d.ConnectedAt != tgNow.Format(datetime.Layout) {
		t.Fatalf("device = %+v", d)
	}
	got := e.settings(t, e.alice, e.aliceSes)
	if p := channelProviders(got); len(p) != 3 || p[0] != model.ChannelInbox || p[1] != model.ProviderWebPush || p[2] != model.ProviderTelegram {
		t.Fatalf("providers = %v, want inbox, webpush, telegram", p)
	}
	ch := pushOf(t, got)
	if ch.Kind != model.ChannelKindDevice || !ch.Available || ch.PublicKey != e.pub || len(ch.Devices) != 1 || ch.Devices[0] != d {
		t.Fatalf("webpush = %+v, want the added device", ch)
	}
	other := pushOf(t, e.settings(t, e.alice, e.aliceSes2))
	if len(other.Devices) != 1 || other.Devices[0].ThisSession || other.Devices[0].State != model.PushDeviceActive {
		t.Fatalf("from another session = %+v", other.Devices)
	}
}

func TestAddDevice_RepeatKeepsIDAndPendingDeliveries(t *testing.T) {
	e := newDeviceEnv(t)
	s := newSub(t, "a1")
	d := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", "")
	n := e.pendingDelivery(t, e.alice, mustID(t, d.ID), model.ProviderWebPush)
	e.clock.t = e.clock.t.Add(time.Hour)
	again := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", "")
	if again.ID != d.ID || again.ConnectedAt != d.ConnectedAt {
		t.Fatalf("again = %+v, want %+v", again, d)
	}
	if st := e.deliveryStatus(t, n); st != model.DeliveryPending {
		t.Fatalf("delivery = %s, want pending", st)
	}
	if rows := e.devices(t, e.alice); len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
}

// In place, the counters a send outcome moves start over.
func TestAddDevice_RepeatResetsFailures(t *testing.T) {
	e := newDeviceEnv(t)
	s := newSub(t, "a1")
	d := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", "")
	since := tgNow
	if _, err := e.dest.UpdateDestinationData(context.Background(), mustID(t, d.ID), func(cur model.DestinationData, _ bool) (model.DestinationData, *string, bool) {
		cur.Failures, cur.Expired, cur.InactiveSince = 3, true, &since
		return cur, nil, true
	}); err != nil {
		t.Fatal(err)
	}
	if st := pushOf(t, e.settings(t, e.alice, e.aliceSes)).Devices[0].State; st != model.PushDeviceRepair {
		t.Fatalf("state = %s, want repair", st)
	}
	again := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", "")
	row := e.devices(t, e.alice)[0]
	if again.ID != d.ID || again.State != model.PushDeviceActive || row.Data.Failures != 0 || row.Data.Expired || row.Data.InactiveSince != nil {
		t.Fatalf("again = %+v, row data = %+v", again, row.Data)
	}
}

func TestAddDevice_KeyChanged(t *testing.T) {
	e := newDeviceEnv(t)
	req := e.request(newSub(t, "a1"), "iPhone", "")
	other, _, err := webpush.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	req.PublicKey = other
	res, err := e.svc.AddChannelDevice(context.Background(), e.alice, e.aliceSes, req)
	if err != nil || res.Result != model.AddDeviceKeyChanged || res.Device != nil {
		t.Fatalf("res = %+v, err %v", res, err)
	}
	if n := e.allPushRows(t); n != 0 {
		t.Fatalf("rows = %d, want none", n)
	}
}

func TestAddDevice_TakenByOtherUser(t *testing.T) {
	e := newDeviceEnv(t)
	s := newSub(t, "shared")
	bobs := e.addOK(t, e.bob, e.bobSes, s, "Bob's phone", "")
	res := e.add(t, e.alice, e.aliceSes, s, "iPhone", "")
	if res.Result != model.AddDeviceTaken || res.Device != nil {
		t.Fatalf("res = %+v, want taken", res)
	}
	rows := e.devices(t, e.bob)
	if len(rows) != 1 || rows[0].ID.String() != bobs.ID || rows[0].DisplayName != "Bob's phone" || rows[0].Data.SessionID != e.bobSes.String() {
		t.Fatalf("bob's rows = %+v", rows)
	}
	if len(e.devices(t, e.alice)) != 0 {
		t.Fatal("alice got a row")
	}
}

func TestAddDevice_ReplacedGone(t *testing.T) {
	e := newDeviceEnv(t)
	res := e.add(t, e.alice, e.aliceSes, newSub(t, "a1"), "iPhone", vo.NewId().String())
	if res.Result != model.AddDeviceReplacedGone || res.Device != nil {
		t.Fatalf("res = %+v, want replacedGone", res)
	}
	if n := e.allPushRows(t); n != 0 {
		t.Fatalf("rows = %d, want none", n)
	}
}

func TestAddDevice_RepeatIgnoresStaleReplaces(t *testing.T) {
	e := newDeviceEnv(t)
	s := newSub(t, "a1")
	first := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", "")
	again := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", vo.NewId().String())
	if again.ID != first.ID {
		t.Fatalf("id = %s, want kept %s", again.ID, first.ID)
	}
	if rows := e.devices(t, e.alice); len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestAddDevice_SameUserNewKeysGetsNewID(t *testing.T) {
	e := newDeviceEnv(t)
	s := newSub(t, "a1")
	old := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", "")
	n := e.pendingDelivery(t, e.alice, mustID(t, old.ID), model.ProviderWebPush)
	fresh := e.addOK(t, e.alice, e.aliceSes, s.withNewKeys(t), "iPhone", "")
	if fresh.ID == old.ID {
		t.Fatal("new keys kept the old id")
	}
	rows := e.devices(t, e.alice)
	if len(rows) != 1 || rows[0].ID.String() != fresh.ID {
		t.Fatalf("rows = %+v", rows)
	}
	if st := e.deliveryStatus(t, n); st != model.DeliverySkipped {
		t.Fatalf("old delivery = %s, want skipped", st)
	}
}

func TestAddDevice_ReplacesRemovesOld(t *testing.T) {
	e := newDeviceEnv(t)
	old := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a1"), "iPhone", "")
	n := e.pendingDelivery(t, e.alice, mustID(t, old.ID), model.ProviderWebPush)
	fresh := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a2"), "iPhone", old.ID)
	rows := e.devices(t, e.alice)
	if len(rows) != 1 || rows[0].ID.String() != fresh.ID {
		t.Fatalf("rows = %+v", rows)
	}
	if st := e.deliveryStatus(t, n); st != model.DeliverySkipped {
		t.Fatalf("old delivery = %s, want skipped", st)
	}
}

// The SPA recovers a lost answer by sending the same subscription again: an
// earlier attempt that committed is found by its endpoint.
func TestAddDevice_ReplayAfterCommit(t *testing.T) {
	e := newDeviceEnv(t)
	old := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a1"), "iPhone", "")
	s := newSub(t, "a2")
	first := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", old.ID)
	again := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", old.ID)
	if again.ID != first.ID {
		t.Fatalf("replay id = %s, want %s", again.ID, first.ID)
	}
	rebound := e.addOK(t, e.alice, e.aliceSes2, s, "iPhone", old.ID)
	rows := e.devices(t, e.alice)
	if len(rows) != 1 || rows[0].ID.String() != rebound.ID || rows[0].Data.SessionID != e.aliceSes2.String() || !rebound.ThisSession {
		t.Fatalf("rows = %+v, rebound = %+v", rows, rebound)
	}
	if ch := pushOf(t, e.settings(t, e.alice, e.aliceSes)); len(ch.Devices) != 1 || ch.Devices[0].ThisSession {
		t.Fatalf("from the first session = %+v", ch.Devices)
	}
	if _, err := e.svc.RemoveChannelDevice(context.Background(), e.alice, model.RemoveChannelDeviceRequest{Provider: model.ProviderWebPush, DeviceId: rebound.ID}); err != nil {
		t.Fatal(err)
	}
	res := e.add(t, e.alice, e.aliceSes2, s, "iPhone", old.ID)
	if res.Result != model.AddDeviceReplacedGone {
		t.Fatalf("after removal = %+v, want replacedGone", res)
	}
	if n := e.allPushRows(t); n != 0 {
		t.Fatalf("rows = %d, want none", n)
	}
}

func TestAddDevice_Cap(t *testing.T) {
	e := newDeviceEnv(t)
	var ids []string
	for i := range 10 {
		e.clock.t = e.clock.t.Add(time.Minute)
		ids = append(ids, e.addOK(t, e.alice, e.aliceSes, newSub(t, fmt.Sprintf("d%d", i)), "Device", "").ID)
	}
	bobs := e.addOK(t, e.bob, e.bobSes, newSub(t, "bob"), "Bob", "")
	e.clock.t = e.clock.t.Add(time.Minute)
	replaced := e.addOK(t, e.alice, e.aliceSes, newSub(t, "d10"), "Device", ids[4])
	want := map[string]bool{replaced.ID: true}
	for i, id := range ids {
		if i != 4 {
			want[id] = true
		}
	}
	checkRows := func(label string) {
		t.Helper()
		rows := e.devices(t, e.alice)
		if len(rows) != len(want) {
			t.Fatalf("%s: rows = %d, want %d", label, len(rows), len(want))
		}
		for _, r := range rows {
			if !want[r.ID.String()] {
				t.Fatalf("%s: unexpected row %s", label, r.ID)
			}
		}
	}
	checkRows("10 + replace")
	e.clock.t = e.clock.t.Add(time.Minute)
	newest := e.addOK(t, e.alice, e.aliceSes, newSub(t, "d11"), "Device", "")
	delete(want, ids[0])
	want[newest.ID] = true
	checkRows("10 + new")
	if rows := e.devices(t, e.bob); len(rows) != 1 || rows[0].ID.String() != bobs.ID {
		t.Fatalf("bob's rows = %+v", rows)
	}
}

func TestAddDevice_ValidationErrors(t *testing.T) {
	e := newDeviceEnv(t)
	const sentinel = "sentinel-7f3a"
	good := newSub(t, sentinel)
	cases := []struct {
		name  string
		edit  func(r *model.AddChannelDeviceRequest)
		field string
	}{
		{"http endpoint", func(r *model.AddChannelDeviceRequest) {
			r.Subscription.Endpoint = "http://fcm.googleapis.com/fcm/send/" + sentinel
		}, "subscription"},
		{"off-allowlist host", func(r *model.AddChannelDeviceRequest) {
			r.Subscription.Endpoint = "https://push.example.test/" + sentinel
		}, "subscription"},
		{"too long endpoint", func(r *model.AddChannelDeviceRequest) {
			r.Subscription.Endpoint = good.endpoint + "/" + strings.Repeat("a", model.MaxPushEndpointBytes)
		}, "subscription"},
		{"bad p256dh", func(r *model.AddChannelDeviceRequest) {
			r.Subscription.Keys.P256dh = base64.RawURLEncoding.EncodeToString([]byte(sentinel + strings.Repeat("x", 50)))
		}, "subscription.keys"},
		{"15-byte auth", func(r *model.AddChannelDeviceRequest) {
			r.Subscription.Keys.Auth = base64.RawURLEncoding.EncodeToString([]byte("123456789012345"))
		}, "subscription.keys"},
		{"empty label", func(r *model.AddChannelDeviceRequest) { r.Label = " \t " }, "label"},
		{"long label", func(r *model.AddChannelDeviceRequest) { r.Label = strings.Repeat("я", 65) }, "label"},
		{"other provider", func(r *model.AddChannelDeviceRequest) { r.Provider = model.ProviderTelegram }, "provider"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := e.request(good, sentinel+" label", "")
			c.edit(&req)
			_, err := e.svc.AddChannelDevice(context.Background(), e.alice, e.aliceSes, req)
			ve, ok := errs.AsValidation(err)
			if !ok || len(ve.Fields) != 1 || ve.Fields[0].Key != c.field {
				t.Fatalf("err = %v, want one field error on %s", err, c.field)
			}
			text := err.Error() + ve.Msg
			for _, f := range ve.Fields {
				text += f.Message
			}
			if strings.Contains(text, sentinel) || strings.Contains(text, req.Subscription.Keys.Auth) || strings.Contains(text, req.Subscription.Keys.P256dh) {
				t.Fatalf("error text carries a submitted value: %q", text)
			}
		})
	}
	if n := e.allPushRows(t); n != 0 {
		t.Fatalf("rows = %d, want none", n)
	}
}

func TestAddDevice_PATRefused(t *testing.T) {
	e := newDeviceEnv(t)
	_, err := e.svc.AddChannelDevice(context.Background(), e.alice, e.alicePAT, e.request(newSub(t, "a1"), "iPhone", ""))
	requireCode(t, err, errs.CodeNotificationDeviceSessionRequired)
	_, err = e.svc.AddChannelDevice(context.Background(), e.alice, e.bobSes, e.request(newSub(t, "a1"), "iPhone", ""))
	requireCode(t, err, errs.CodeNotificationDeviceSessionRequired)
	if n := e.allPushRows(t); n != 0 {
		t.Fatalf("rows = %d, want none", n)
	}
}

func TestAddDevice_PushOff(t *testing.T) {
	e := newDeviceEnv(t)
	for name, svc := range map[string]*notification.Service{
		"no key":  e.service(deviceOpts{pushOff: true}),
		"desktop": e.service(deviceOpts{desktop: true}),
	} {
		_, err := svc.AddChannelDevice(context.Background(), e.alice, e.aliceSes, e.request(newSub(t, "a1"), "iPhone", ""))
		var ve *errs.ValidationError
		if !errors.As(err, &ve) || ve.MsgCode != errs.CodeNotificationPushUnavailable {
			t.Fatalf("%s: err = %v, want push_unavailable", name, err)
		}
	}
}

func TestRemoveDevice_UnknownIsOk(t *testing.T) {
	e := newDeviceEnv(t)
	for _, id := range []string{vo.NewId().String(), "not-a-uuid"} {
		res, err := e.svc.RemoveChannelDevice(context.Background(), e.alice, model.RemoveChannelDeviceRequest{Provider: model.ProviderWebPush, DeviceId: id})
		if err != nil || res == nil {
			t.Fatalf("remove %q: res %v, err %v", id, res, err)
		}
	}
	_, err := e.svc.RemoveChannelDevice(context.Background(), e.alice, model.RemoveChannelDeviceRequest{Provider: model.ProviderTelegram, DeviceId: vo.NewId().String()})
	requireCode(t, err, errs.CodeNotificationChannelUnsupported)
	_, err = e.svc.RemoveChannelDevice(context.Background(), e.alice, model.RemoveChannelDeviceRequest{})
	if _, ok := errs.AsValidation(err); !ok {
		t.Fatalf("blank request: err = %v", err)
	}
}

func TestRemoveDevice_WorksWhenPushOff(t *testing.T) {
	e := newDeviceEnv(t)
	d := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a1"), "iPhone", "")
	off := e.service(deviceOpts{pushOff: true})
	if _, err := off.RemoveChannelDevice(context.Background(), e.alice, model.RemoveChannelDeviceRequest{Provider: model.ProviderWebPush, DeviceId: d.ID}); err != nil {
		t.Fatal(err)
	}
	if n := e.allPushRows(t); n != 0 {
		t.Fatalf("rows = %d, want none", n)
	}
}

func TestDevice_ForeignAndTelegramIDs(t *testing.T) {
	e := newDeviceEnv(t)
	ctx := context.Background()
	bobs := e.addOK(t, e.bob, e.bobSes, newSub(t, "bob"), "Bob", "")
	bobDelivery := e.pendingDelivery(t, e.bob, mustID(t, bobs.ID), model.ProviderWebPush)
	tgID := vo.NewId()
	if err := e.dest.ConnectDestination(ctx, model.Destination{ID: tgID, UserID: e.alice, Provider: model.ProviderTelegram,
		Address: "5001", SenderInstanceID: "777", DisplayName: "Alice chat", ConnectedAt: tgNow}, nil); err != nil {
		t.Fatal(err)
	}
	tgDelivery := e.pendingDelivery(t, e.alice, tgID, model.ProviderTelegram)
	for _, id := range []string{bobs.ID, tgID.String()} {
		res, err := e.svc.RemoveChannelDevice(ctx, e.alice, model.RemoveChannelDeviceRequest{Provider: model.ProviderWebPush, DeviceId: id})
		if err != nil || res == nil {
			t.Fatalf("remove %s: %v", id, err)
		}
	}
	if rows := e.devices(t, e.bob); len(rows) != 1 {
		t.Fatalf("bob's device gone: %+v", rows)
	}
	if d, err := e.dest.Destination(ctx, tgID); err != nil || d == nil {
		t.Fatalf("telegram destination gone: %v", err)
	}
	for _, n := range []vo.Id{bobDelivery, tgDelivery} {
		if st := e.deliveryStatus(t, n); st != model.DeliveryPending {
			t.Fatalf("delivery %s = %s, want pending", n, st)
		}
	}
}

func TestAddDevice_SameIDNewLabel(t *testing.T) {
	e := newDeviceEnv(t)
	s := newSub(t, "a1")
	d := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", "")
	n := e.pendingDelivery(t, e.alice, mustID(t, d.ID), model.ProviderWebPush)
	e.clock.t = e.clock.t.Add(time.Hour)
	again := e.addOK(t, e.alice, e.aliceSes, s, "iPhone · Safari", "")
	if again.ID != d.ID || again.ConnectedAt != d.ConnectedAt || again.Label != "iPhone · Safari" {
		t.Fatalf("again = %+v, first = %+v", again, d)
	}
	if listed := pushOf(t, e.settings(t, e.alice, e.aliceSes)).Devices; len(listed) != 1 || listed[0].Label != "iPhone · Safari" {
		t.Fatalf("listed = %+v", listed)
	}
	if st := e.deliveryStatus(t, n); st != model.DeliveryPending {
		t.Fatalf("delivery = %s, want pending", st)
	}
}

func TestDisconnectChannel_RemovesAllPushDevices(t *testing.T) {
	e := newDeviceEnv(t)
	ctx := context.Background()
	e.addOK(t, e.alice, e.aliceSes, newSub(t, "a1"), "iPhone", "")
	e.addOK(t, e.alice, e.aliceSes, newSub(t, "a2"), "Mac", "")
	bobs := e.addOK(t, e.bob, e.bobSes, newSub(t, "bob"), "Bob", "")
	tgID := vo.NewId()
	if err := e.dest.ConnectDestination(ctx, model.Destination{ID: tgID, UserID: e.alice, Provider: model.ProviderTelegram,
		Address: "5001", SenderInstanceID: "777", DisplayName: "Alice chat", ConnectedAt: tgNow}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DisconnectChannel(ctx, e.alice, model.DisconnectChannelRequest{Provider: model.ProviderWebPush}); err != nil {
		t.Fatal(err)
	}
	if rows := e.devices(t, e.alice); len(rows) != 0 {
		t.Fatalf("alice's devices = %+v", rows)
	}
	if rows := e.devices(t, e.bob); len(rows) != 1 || rows[0].ID.String() != bobs.ID {
		t.Fatalf("bob's devices = %+v", rows)
	}
	if d, err := e.dest.Destination(ctx, tgID); err != nil || d == nil {
		t.Fatalf("telegram destination gone: %v", err)
	}
}

func TestLinkRoutes_RefuseWebPush(t *testing.T) {
	e := newDeviceEnv(t)
	ctx := context.Background()
	_, err := e.svc.StartChannelLink(ctx, e.alice, e.aliceSes, model.StartChannelLinkRequest{Provider: model.ProviderWebPush})
	requireCode(t, err, errs.CodeNotificationChannelUnsupported)
	_, err = e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes, model.ConfirmChannelLinkRequest{Provider: model.ProviderWebPush, VerificationId: vo.NewId().String(), Code: "123456"})
	requireCode(t, err, errs.CodeNotificationChannelUnsupported)
	_, err = e.svc.CancelChannelLink(ctx, e.alice, model.CancelChannelLinkRequest{Provider: model.ProviderWebPush, VerificationId: vo.NewId().String()})
	requireCode(t, err, errs.CodeNotificationChannelUnsupported)
}

func TestSettings_CorruptDeviceListedAsRepairAndRemovable(t *testing.T) {
	e := newDeviceEnv(t)
	d := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a1"), "iPhone", "")
	if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE notification_destinations SET data = ? WHERE id = ?`), `{"p256dh":`, d.ID); err != nil {
		t.Fatal(err)
	}
	ch := pushOf(t, e.settings(t, e.alice, e.aliceSes))
	if len(ch.Devices) != 1 || ch.Devices[0].ID != d.ID || ch.Devices[0].State != model.PushDeviceRepair || ch.Devices[0].ThisSession {
		t.Fatalf("devices = %+v", ch.Devices)
	}
	if _, err := e.svc.RemoveChannelDevice(context.Background(), e.alice, model.RemoveChannelDeviceRequest{Provider: model.ProviderWebPush, DeviceId: d.ID}); err != nil {
		t.Fatal(err)
	}
	if n := e.allPushRows(t); n != 0 {
		t.Fatalf("rows = %d, want none", n)
	}
}

func TestSettings_DeviceStates(t *testing.T) {
	e := newDeviceEnv(t)
	ctx := context.Background()
	signedOut := e.addOK(t, e.alice, e.aliceSes2, newSub(t, "out"), "Out", "")
	delete(e.users.sessions, e.aliceSes2)
	expired := e.addOK(t, e.alice, e.aliceSes, newSub(t, "exp"), "Expired", "")
	repair := e.addOK(t, e.alice, e.aliceSes, newSub(t, "rep"), "Repair", "")
	rotated := e.addOK(t, e.alice, e.aliceSes, newSub(t, "rot"), "Rotated", "")
	set := func(id string, fn func(*model.DestinationData)) {
		t.Helper()
		if _, err := e.dest.UpdateDestinationData(ctx, mustID(t, id), func(cur model.DestinationData, _ bool) (model.DestinationData, *string, bool) {
			fn(&cur)
			return cur, nil, true
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(expired.ID, func(d *model.DestinationData) { d.Expired = true })
	set(repair.ID, func(d *model.DestinationData) { d.Failures = 3 })
	if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE notification_destinations SET sender_instance_id = 'v1:rotated-away' WHERE id = ?`), rotated.ID); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		signedOut.ID: model.PushDeviceSignedOut, expired.ID: model.PushDeviceExpired,
		repair.ID: model.PushDeviceRepair, rotated.ID: model.PushDeviceRepair,
	}
	for _, d := range pushOf(t, e.settings(t, e.alice, e.aliceSes)).Devices {
		if want[d.ID] != d.State {
			t.Fatalf("device %s state = %s, want %s", d.Label, d.State, want[d.ID])
		}
	}
}

func TestSettings_NoWebPushInDesktopMode(t *testing.T) {
	e := newDeviceEnv(t)
	e.addOK(t, e.alice, e.aliceSes, newSub(t, "a1"), "iPhone", "")
	got, err := e.service(deviceOpts{desktop: true}).GetSettings(context.Background(), e.alice, e.aliceSes)
	if err != nil {
		t.Fatal(err)
	}
	if hasPush(got) {
		t.Fatalf("providers = %v, want no webpush in desktop mode", channelProviders(got))
	}
}

func TestSettings_DevicesListedWhenProviderOff(t *testing.T) {
	e := newDeviceEnv(t)
	off := e.service(deviceOpts{pushOff: true})
	got, err := off.GetSettings(context.Background(), e.alice, e.aliceSes)
	if err != nil {
		t.Fatal(err)
	}
	if hasPush(got) {
		t.Fatal("webpush listed with push off and no device")
	}
	d := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a1"), "iPhone", "")
	got, err = off.GetSettings(context.Background(), e.alice, e.aliceSes)
	if err != nil {
		t.Fatal(err)
	}
	ch := pushOf(t, got)
	if ch.Available || ch.PublicKey != "" || len(ch.Devices) != 1 || ch.Devices[0].ID != d.ID || ch.Devices[0].State != model.PushDeviceRepair {
		t.Fatalf("webpush = %+v", ch)
	}
}

// failAfter fails CountDestinations, which runs only after the caller's own
// row of the endpoint was removed, the new row inserted and the replaced
// device removed.
type failAfter struct {
	notification.DestinationRepository
}

var errLate = errors.New("late failure")

func (failAfter) CountDestinations(context.Context, vo.Id, string) (int, error) { return 0, errLate }

func TestAddDevice_RollsBackOnLateFailure(t *testing.T) {
	e := newDeviceEnv(t)
	s := newSub(t, "a1")
	own := e.addOK(t, e.alice, e.aliceSes, s, "iPhone", "")
	replaced := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a2"), "Mac", "")
	ownDelivery := e.pendingDelivery(t, e.alice, mustID(t, own.ID), model.ProviderWebPush)
	replacedDelivery := e.pendingDelivery(t, e.alice, mustID(t, replaced.ID), model.ProviderWebPush)
	svc := e.service(deviceOpts{wrap: func(r notification.DestinationRepository) notification.DestinationRepository { return failAfter{r} }})
	_, err := svc.AddChannelDevice(context.Background(), e.alice, e.aliceSes, e.request(s.withNewKeys(t), "iPhone", replaced.ID))
	if !errors.Is(err, errLate) {
		t.Fatalf("err = %v, want the late failure", err)
	}
	if strings.Contains(err.Error(), "late failure") {
		t.Fatalf("storage error text reached the caller: %q", err.Error())
	}
	rows := e.devices(t, e.alice)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want both old rows", rows)
	}
	for _, n := range []vo.Id{ownDelivery, replacedDelivery} {
		if st := e.deliveryStatus(t, n); st != model.DeliveryPending {
			t.Fatalf("delivery = %s, want pending", st)
		}
	}
}

// hideEndpoint stands in for another user's enrolment committing between the
// preliminary lookup and the insert: the lookup misses the row the insert
// then collides with.
type hideEndpoint struct {
	notification.DestinationRepository
}

func (hideEndpoint) PushDestinationByAddress(context.Context, string) (*model.Destination, error) {
	return nil, nil
}

func TestAddDevice_InsertConflictAnswersTakenAndRollsBack(t *testing.T) {
	e := newDeviceEnv(t)
	s := newSub(t, "shared")
	bobs := e.addOK(t, e.bob, e.bobSes, s, "Bob", "")
	replaced := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a2"), "Mac", "")
	svc := e.service(deviceOpts{wrap: func(r notification.DestinationRepository) notification.DestinationRepository { return hideEndpoint{r} }})
	res, err := svc.AddChannelDevice(context.Background(), e.alice, e.aliceSes, e.request(s, "iPhone", replaced.ID))
	if err != nil || res.Result != model.AddDeviceTaken || res.Device != nil {
		t.Fatalf("res = %+v, err %v, want taken", res, err)
	}
	if rows := e.devices(t, e.alice); len(rows) != 1 || rows[0].ID.String() != replaced.ID {
		t.Fatalf("alice's rows = %+v, want the replaced device kept", rows)
	}
	if rows := e.devices(t, e.bob); len(rows) != 1 || rows[0].ID.String() != bobs.ID {
		t.Fatalf("bob's rows = %+v", rows)
	}
}

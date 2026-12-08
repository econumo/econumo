package notification_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// countingLimiter is the production limiter on the env's clock, counting the
// attempts the service reserves.
type countingLimiter struct {
	*ratelimit.Limiter
	mu       sync.Mutex
	reserves int
}

func (l *countingLimiter) Reserve(scope, key string) error {
	l.mu.Lock()
	l.reserves++
	l.mu.Unlock()
	return l.Limiter.Reserve(scope, key)
}

func (l *countingLimiter) reserved() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reserves
}

type testSendEnv struct {
	*deviceEnv
	tg      *telegram.Fake
	push    *webpush.Fake
	limiter *countingLimiter
}

type testSendOpts struct {
	noTelegram bool
	botUnknown bool
	pushOff    bool
	desktop    bool
}

func newTestSendEnv(t *testing.T) *testSendEnv {
	t.Helper()
	e := &testSendEnv{deviceEnv: newDeviceEnv(t)}
	e.limiter = &countingLimiter{Limiter: ratelimit.New(ratelimit.Config{
		Limits: map[string]int{notification.RateScopeTest: 10}, Window: 15 * time.Minute,
	}, e.clock)}
	e.svc = e.testService(testSendOpts{})
	return e
}

func (e *testSendEnv) testService(o testSendOpts) *notification.Service {
	e.tg, e.push = telegram.NewFake(tgBot), &webpush.Fake{}
	d := notification.Deps{
		Repo: e.repo, Destinations: e.dest, Users: e.users, Tx: e.db.TX, Clock: e.clock,
		Desktop: o.desktop, Background: func(f func()) { f() }, Limiter: e.limiter,
	}
	if !o.noTelegram {
		d.TelegramAvailable, d.TelegramClient = true, e.tg
	}
	if !o.pushOff {
		d.WebPush, d.WebPushKey = e.push, e.key
	}
	svc := notification.NewService(d)
	if !o.botUnknown {
		svc.SetBot(tgBot)
	}
	return svc
}

// telegramDest connects a Telegram chat of the user under the bot id.
func (e *testSendEnv) telegramDest(t *testing.T, user vo.Id, chat, botID int64) model.Destination {
	t.Helper()
	d := model.Destination{
		ID: vo.NewId(), UserID: user, Provider: model.ProviderTelegram, Address: str(chat),
		SenderInstanceID: str(botID), DisplayName: "Chat", ConnectedAt: tgNow,
	}
	if err := e.dest.ConnectDestination(context.Background(), d, nil); err != nil {
		t.Fatal(err)
	}
	return d
}

// pushDest stores an active push device of the user bound to the session;
// edit changes it before it is stored.
func (e *testSendEnv) pushDest(t *testing.T, user, session vo.Id, name string, edit func(*model.Destination)) model.Destination {
	t.Helper()
	sub := newSub(t, name)
	d := model.Destination{
		ID: vo.NewId(), UserID: user, Provider: model.ProviderWebPush, Address: sub.endpoint,
		SenderInstanceID: webpush.SenderInstance(e.key), DisplayName: name, ConnectedAt: tgNow,
		Data: model.DestinationData{P256dh: sub.p256dh, Auth: sub.auth, SessionID: session.String()},
	}
	if edit != nil {
		edit(&d)
	}
	if err := e.dest.ConnectDestination(context.Background(), d, nil); err != nil {
		t.Fatal(err)
	}
	return d
}

func (e *testSendEnv) send(user vo.Id, provider, deviceID string) (model.SendTestNotificationResult, error) {
	return e.svc.SendTest(context.Background(), user, model.SendTestNotificationRequest{Provider: provider, DeviceId: deviceID})
}

func (e *testSendEnv) sent(t *testing.T, user vo.Id, provider, deviceID string) {
	t.Helper()
	res, err := e.send(user, provider, deviceID)
	if err != nil || res.Result != model.TestSent {
		t.Fatalf("SendTest(%s) = %+v, %v, want sent", provider, res, err)
	}
}

func (e *testSendEnv) advance(d time.Duration) { e.clock.t = e.clock.t.Add(d) }

// storedRow is the destination row as stored, every column.
func (e *testSendEnv) storedRow(t *testing.T, id vo.Id) string {
	t.Helper()
	var user, provider, address, instance, name, data string
	var connected any
	if err := e.db.Raw.QueryRow(e.db.Rebind(`SELECT user_id, provider, address, sender_instance_id, display_name, data, connected_at
		FROM notification_destinations WHERE id = ?`), id.String()).Scan(&user, &provider, &address, &instance, &name, &data, &connected); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(user, provider, address, instance, name, data, connected)
}

func (e *testSendEnv) rowCount(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := e.db.Raw.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func requireTooMany(t *testing.T, err error, retryAfter int) {
	t.Helper()
	tm, ok := errs.AsTooManyRequests(err)
	if !ok {
		t.Fatalf("err = %v, want 429", err)
	}
	if tm.Error() != ratelimit.Message {
		t.Fatalf("429 message = %q", tm.Error())
	}
	if retryAfter > 0 && tm.RetryAfter != retryAfter {
		t.Fatalf("Retry-After = %d, want %d", tm.RetryAfter, retryAfter)
	}
}

func requireNotConnected(t *testing.T, err error) {
	t.Helper()
	var ve *errs.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want not connected", err)
	}
	if ve.MsgCode != errs.CodeNotificationTestNotConnected || ve.Msg != "This channel is not connected. Connect it and try again." || len(ve.Fields) != 0 {
		t.Fatalf("err = %+v, want the bare not-connected error", ve)
	}
}

// testLogs records every log line as text and the attributes of each WARN.
type testLogs struct {
	mu    sync.Mutex
	text  strings.Builder
	warns map[string][]map[string]any
}

func captureTestLogs(t *testing.T) *testLogs {
	t.Helper()
	l := &testLogs{warns: map[string][]map[string]any{}}
	prev := slog.Default()
	slog.SetDefault(slog.New(l))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return l
}

func (l *testLogs) Enabled(context.Context, slog.Level) bool { return true }
func (l *testLogs) Handle(_ context.Context, r slog.Record) error {
	attrs := map[string]any{}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Any()
		fmt.Fprintf(&l.text, " %s=%v", a.Key, a.Value.Any())
		return true
	})
	l.text.WriteString("\n")
	if r.Level >= slog.LevelWarn {
		l.warns[r.Message] = append(l.warns[r.Message], attrs)
	}
	return nil
}
func (l *testLogs) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *testLogs) WithGroup(string) slog.Handler      { return l }

// fnSender stands in a provider's sender with a send function.
type fnSender struct {
	provider, instance string
	send               func(ctx context.Context, r notification.Recipient, m notification.Message) error
}

func (f fnSender) Provider() string               { return f.provider }
func (f fnSender) SenderInstance() (string, bool) { return f.instance, true }
func (f fnSender) Send(ctx context.Context, r notification.Recipient, m notification.Message) error {
	return f.send(ctx, r, m)
}

func TestSendTest_TelegramSendsTheLocalizedMessageAndWritesNothing(t *testing.T) {
	e := newTestSendEnv(t)
	e.users.langs[e.alice] = "ru"
	d := e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
	before := e.storedRow(t, d.ID)

	e.sent(t, e.alice, model.ProviderTelegram, "")

	sent := e.tg.Sent()
	want := i18n.T("ru", "notifications.test.message", nil)
	if want == i18n.T("en", "notifications.test.message", nil) {
		t.Fatalf("no Russian test message: %q", want)
	}
	if len(sent) != 1 || sent[0].ChatID != aliceChat || sent[0].Text != want {
		t.Fatalf("sent = %+v, want one %q to %d", sent, want, aliceChat)
	}
	if after := e.storedRow(t, d.ID); after != before {
		t.Fatalf("destination changed:\n%s\n%s", before, after)
	}
	for _, table := range []string{"notifications", "notification_deliveries"} {
		if n := e.rowCount(t, table); n != 0 {
			t.Fatalf("%s rows = %d, want 0", table, n)
		}
	}
}

func TestSendTest_TelegramAvailabilityAndBot(t *testing.T) {
	t.Run("bot not known yet", func(t *testing.T) {
		e := newTestSendEnv(t)
		e.svc = e.testService(testSendOpts{botUnknown: true})
		e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
		_, err := e.send(e.alice, model.ProviderTelegram, "")
		requireCode(t, err, errs.CodeNotificationTelegramUnavailable)
		if len(e.tg.Sent()) != 0 || e.limiter.reserved() != 0 {
			t.Fatalf("sent %d, reserved %d", len(e.tg.Sent()), e.limiter.reserved())
		}
	})
	t.Run("no telegram sender", func(t *testing.T) {
		e := newTestSendEnv(t)
		e.svc = e.testService(testSendOpts{noTelegram: true})
		e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
		_, err := e.send(e.alice, model.ProviderTelegram, "")
		requireCode(t, err, errs.CodeNotificationTelegramUnavailable)
		if e.limiter.reserved() != 0 {
			t.Fatalf("reserved %d", e.limiter.reserved())
		}
	})
	t.Run("linked under another bot", func(t *testing.T) {
		e := newTestSendEnv(t)
		e.telegramDest(t, e.alice, aliceChat, 999)
		_, err := e.send(e.alice, model.ProviderTelegram, "")
		requireNotConnected(t, err)
		if len(e.tg.Sent()) != 0 || e.limiter.reserved() != 0 {
			t.Fatalf("sent %d, reserved %d", len(e.tg.Sent()), e.limiter.reserved())
		}
	})
	t.Run("not linked", func(t *testing.T) {
		e := newTestSendEnv(t)
		_, err := e.send(e.alice, model.ProviderTelegram, "")
		requireNotConnected(t, err)
	})
	t.Run("polling conflict with the known bot", func(t *testing.T) {
		e := newTestSendEnv(t)
		e.svc.SetPollConflictForTest(true)
		e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
		e.sent(t, e.alice, model.ProviderTelegram, "")
		if len(e.tg.Sent()) != 1 {
			t.Fatalf("sent = %d, want 1", len(e.tg.Sent()))
		}
	})
}

func TestSendTest_PushPayload(t *testing.T) {
	e := newTestSendEnv(t)
	e.users.langs[e.alice] = "de"
	d := e.pushDest(t, e.alice, e.aliceSes, "phone", nil)
	first := e.clock.t
	e.sent(t, e.alice, model.ProviderWebPush, d.ID.String())
	e.advance(5 * time.Second)
	e.sent(t, e.alice, model.ProviderWebPush, d.ID.String())

	msgs := e.push.Messages()
	if len(msgs) != 2 {
		t.Fatalf("pushes = %d, want 2", len(msgs))
	}
	title, body := i18n.T("de", "notifications.test.title", nil), i18n.T("de", "notifications.test.message", nil)
	if title == i18n.T("en", "notifications.test.title", nil) || body == i18n.T("en", "notifications.test.message", nil) {
		t.Fatalf("no German test copy: %q %q", title, body)
	}
	var tags []string
	for i, m := range msgs {
		now := first.Add(time.Duration(i) * 5 * time.Second)
		p := payload(t, m)
		tag, _ := p["tag"].(string)
		tags = append(tags, tag)
		if !strings.HasPrefix(tag, "econumo-test-") || p["title"] != title || p["body"] != body ||
			p["url"] != "/settings/profile/notifications" || p["expires"] != float64(now.Add(10*time.Minute).Unix()) {
			t.Fatalf("payload %d = %v", i, p)
		}
		if !m.Deadline.Equal(now.Add(10*time.Minute)) || m.Endpoint != d.Address {
			t.Fatalf("message %d: deadline %s, endpoint %s", i, m.Deadline, m.Endpoint)
		}
	}
	if tags[0] == tags[1] {
		t.Fatalf("tags repeat: %v", tags)
	}
}

// Every device the caller cannot test answers the same error, and nothing is
// sent or reserved.
func TestSendTest_PushNotConnectedLeaksNothing(t *testing.T) {
	e := newTestSendEnv(t)
	signedOut := vo.NewId()
	bobDevice := e.pushDest(t, e.bob, e.bobSes, "bob", nil)
	tgRow := e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
	corruptFor := func(user vo.Id, name string) vo.Id {
		d := e.pushDest(t, user, e.aliceSes, name, nil)
		if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE notification_destinations SET data = ? WHERE id = ?`), "not json", d.ID.String()); err != nil {
			t.Fatal(err)
		}
		return d.ID
	}
	cases := map[string]string{
		"missing":          vo.NewId().String(),
		"another user's":   bobDevice.ID.String(),
		"a telegram row":   tgRow.ID.String(),
		"corrupt, foreign": corruptFor(e.bob, "bob-corrupt").String(),
		"corrupt, own":     corruptFor(e.alice, "alice-corrupt").String(),
		"signed out":       e.pushDest(t, e.alice, signedOut, "signed-out", nil).ID.String(),
		"expired": e.pushDest(t, e.alice, e.aliceSes, "expired", func(d *model.Destination) {
			d.Data.Expired = true
		}).ID.String(),
		"needs repair": e.pushDest(t, e.alice, e.aliceSes, "repair", func(d *model.Destination) {
			d.Data.Failures = 3
		}).ID.String(),
		"other VAPID key": e.pushDest(t, e.alice, e.aliceSes, "other-key", func(d *model.Destination) {
			d.SenderInstanceID = "another-key"
		}).ID.String(),
	}
	for name, id := range cases {
		_, err := e.send(e.alice, model.ProviderWebPush, id)
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		requireNotConnected(t, err)
	}
	if n := len(e.push.Messages()); n != 0 {
		t.Fatalf("pushes = %d, want 0", n)
	}
	if n := e.limiter.reserved(); n != 0 {
		t.Fatalf("reserved = %d, want 0", n)
	}
}

func TestSendTest_PushUnavailable(t *testing.T) {
	for name, o := range map[string]testSendOpts{"desktop": {desktop: true}, "no key": {pushOff: true}} {
		t.Run(name, func(t *testing.T) {
			e := newTestSendEnv(t)
			d := e.pushDest(t, e.alice, e.aliceSes, "phone", nil)
			e.svc = e.testService(o)
			_, err := e.send(e.alice, model.ProviderWebPush, d.ID.String())
			requireCode(t, err, errs.CodeNotificationPushUnavailable)
			if len(e.push.Messages()) != 0 || e.limiter.reserved() != 0 {
				t.Fatalf("pushes %d, reserved %d", len(e.push.Messages()), e.limiter.reserved())
			}
		})
	}
}

func TestSendTest_Outcomes(t *testing.T) {
	const endpointSentinel = "outcome-endpoint"
	const sentinelChat int64 = 987654321
	cases := []struct {
		name     string
		provider string
		err      error
		want     string
		errType  string
		status   int64
	}{
		{"telegram blocked", model.ProviderTelegram, telegram.ErrBlocked, model.TestUnreachable, "gone", 0},
		{"telegram temporary", model.ProviderTelegram, telegram.ErrTemporary, model.TestFailed, "temporary", 0},
		{"telegram retry after", model.ProviderTelegram, &telegram.RetryAfterError{After: time.Second}, model.TestFailed, "temporary", 0},
		{"telegram unknown", model.ProviderTelegram, telegram.ErrUnknown, model.TestFailed, "unknown", 0},
		{"telegram permanent", model.ProviderTelegram, telegram.ErrPermanent, model.TestFailed, "permanent", 0},
		{"push gone", model.ProviderWebPush, &webpush.StatusError{Code: 410, Class: webpush.ErrGone}, model.TestUnreachable, "gone", 410},
		{"push forbidden", model.ProviderWebPush, &webpush.StatusError{Code: 403, Class: webpush.ErrForbidden}, model.TestUnreachable, "forbidden", 403},
		{"push temporary", model.ProviderWebPush, &webpush.StatusError{Code: 500, Class: webpush.ErrTemporary}, model.TestFailed, "temporary", 500},
		{"push retry after", model.ProviderWebPush, &webpush.RetryAfterError{Code: 429, After: time.Second}, model.TestFailed, "temporary", 429},
		{"push unknown", model.ProviderWebPush, webpush.ErrUnknown, model.TestFailed, "unknown", 0},
		{"push permanent", model.ProviderWebPush, &webpush.StatusError{Code: 400, Class: webpush.ErrPermanent}, model.TestFailed, "permanent", 400},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logs := captureTestLogs(t)
			e := newTestSendEnv(t)
			e.users.langs[e.alice] = "en"
			var d model.Destination
			deviceID := ""
			if c.provider == model.ProviderTelegram {
				d = e.telegramDest(t, e.alice, sentinelChat, tgBot.ID)
				e.tg.QueueSendError(c.err)
			} else {
				d = e.pushDest(t, e.alice, e.aliceSes, endpointSentinel, nil)
				deviceID = d.ID.String()
				e.push.Result = func(webpush.Message) error { return c.err }
			}
			before := e.storedRow(t, d.ID)

			res, err := e.send(e.alice, c.provider, deviceID)
			if err != nil || res.Result != c.want {
				t.Fatalf("SendTest = %+v, %v, want %s", res, err, c.want)
			}
			if after := e.storedRow(t, d.ID); after != before {
				t.Fatalf("destination changed:\n%s\n%s", before, after)
			}
			want := map[string]any{"provider": c.provider, "destination_id": d.ID.String(), "err_type": c.errType}
			if c.status != 0 {
				want["http_status"] = c.status
			}
			if lines := logs.warns["notification test send failed"]; len(lines) != 1 || !maps.Equal(lines[0], want) {
				t.Fatalf("warn lines = %v, want one %v", lines, want)
			}
			text := logs.text.String()
			vapid := base64.RawURLEncoding.EncodeToString(must(e.key.Bytes()))
			for _, secret := range []string{endpointSentinel, d.Data.P256dh, d.Data.Auth, str(sentinelChat), "test notification", vapid} {
				if secret != "" && strings.Contains(text, secret) {
					t.Fatalf("logs carry %q: %s", secret, text)
				}
			}
		})
	}
}

func TestSendTest_SentLogsNoWarning(t *testing.T) {
	logs := captureTestLogs(t)
	e := newTestSendEnv(t)
	e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
	e.sent(t, e.alice, model.ProviderTelegram, "")
	if len(logs.warns) != 0 {
		t.Fatalf("warnings = %v", logs.warns)
	}
}

// A provider that never answers is given up on within the server bound.
func TestSendTest_HungSenderFailsWithinTenSeconds(t *testing.T) {
	e := newTestSendEnv(t)
	d := e.pushDest(t, e.alice, e.aliceSes, "phone", nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var left time.Duration
	e.svc.AddSenderForTest(fnSender{provider: model.ProviderWebPush, instance: webpush.SenderInstance(e.key),
		send: func(sctx context.Context, _ notification.Recipient, _ notification.Message) error {
			deadline, ok := sctx.Deadline()
			if !ok {
				t.Error("send has no deadline")
			}
			left = time.Until(deadline)
			cancel()
			<-sctx.Done()
			return fmt.Errorf("%w: %w", notification.ErrSendUnknown, sctx.Err())
		}})
	res, err := e.svc.SendTest(ctx, e.alice, model.SendTestNotificationRequest{Provider: model.ProviderWebPush, DeviceId: d.ID.String()})
	if err != nil || res.Result != model.TestFailed {
		t.Fatalf("SendTest = %+v, %v, want failed", res, err)
	}
	if left > 10*time.Second || left < 9*time.Second {
		t.Fatalf("send deadline in %s, want 10s", left)
	}
}

func TestSendTest_Limits(t *testing.T) {
	t.Run("ten per window", func(t *testing.T) {
		e := newTestSendEnv(t)
		e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
		e.telegramDest(t, e.bob, bobChat, tgBot.ID)
		for range 10 {
			e.sent(t, e.alice, model.ProviderTelegram, "")
			e.advance(5 * time.Second)
		}
		_, err := e.send(e.alice, model.ProviderTelegram, "")
		requireTooMany(t, err, 0)
		if tm, _ := errs.AsTooManyRequests(err); tm.RetryAfter <= 5 {
			t.Fatalf("Retry-After = %d, want the window's", tm.RetryAfter)
		}
		// the refusal left nothing in flight: the next try meets the limiter again
		_, err = e.send(e.alice, model.ProviderTelegram, "")
		if tm, ok := errs.AsTooManyRequests(err); !ok || tm.RetryAfter <= 5 {
			t.Fatalf("second refusal = %v", err)
		}
		e.sent(t, e.bob, model.ProviderTelegram, "")
		if n := len(e.tg.Sent()); n != 11 {
			t.Fatalf("sent = %d, want 11", n)
		}
	})
	t.Run("spacing per destination", func(t *testing.T) {
		e := newTestSendEnv(t)
		e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
		push := e.pushDest(t, e.alice, e.aliceSes, "phone", nil)
		e.telegramDest(t, e.bob, bobChat, tgBot.ID)
		e.sent(t, e.alice, model.ProviderTelegram, "")
		e.sent(t, e.alice, model.ProviderWebPush, push.ID.String())
		e.sent(t, e.bob, model.ProviderTelegram, "")
		e.advance(2 * time.Second)
		reserved := e.limiter.reserved()
		_, err := e.send(e.alice, model.ProviderTelegram, "")
		requireTooMany(t, err, 3)
		e.advance(500 * time.Millisecond)
		_, err = e.send(e.alice, model.ProviderTelegram, "")
		requireTooMany(t, err, 3)
		if e.limiter.reserved() != reserved {
			t.Fatalf("a gate refusal reserved quota")
		}
		e.advance(2500 * time.Millisecond)
		e.sent(t, e.alice, model.ProviderTelegram, "")
	})
	t.Run("retry after holds the destination", func(t *testing.T) {
		e := newTestSendEnv(t)
		d := e.pushDest(t, e.alice, e.aliceSes, "phone", nil)
		e.push.Result = func(webpush.Message) error { return &webpush.RetryAfterError{Code: 429, After: 30 * time.Second} }
		res, err := e.send(e.alice, model.ProviderWebPush, d.ID.String())
		if err != nil || res.Result != model.TestFailed {
			t.Fatalf("SendTest = %+v, %v", res, err)
		}
		e.push.Result = nil
		e.advance(5 * time.Second)
		_, err = e.send(e.alice, model.ProviderWebPush, d.ID.String())
		requireTooMany(t, err, 25)
		e.advance(25 * time.Second)
		e.sent(t, e.alice, model.ProviderWebPush, d.ID.String())
	})
	t.Run("a long retry after is bounded", func(t *testing.T) {
		e := newTestSendEnv(t)
		d := e.pushDest(t, e.alice, e.aliceSes, "phone", nil)
		e.push.Result = func(webpush.Message) error { return &webpush.RetryAfterError{Code: 429, After: 7 * 24 * time.Hour} }
		res, err := e.send(e.alice, model.ProviderWebPush, d.ID.String())
		if err != nil || res.Result != model.TestFailed {
			t.Fatalf("SendTest = %+v, %v", res, err)
		}
		e.push.Result = nil
		e.advance(30 * time.Second)
		_, err = e.send(e.alice, model.ProviderWebPush, d.ID.String())
		requireTooMany(t, err, 30)
		e.advance(30 * time.Second)
		e.sent(t, e.alice, model.ProviderWebPush, d.ID.String())
	})
	t.Run("refusals spend no quota", func(t *testing.T) {
		e := newTestSendEnv(t)
		for _, req := range []model.SendTestNotificationRequest{
			{}, {Provider: model.ChannelInbox}, {Provider: "carrier-pigeon"}, {Provider: model.ProviderWebPush},
			{Provider: model.ProviderWebPush, DeviceId: "nope"}, {Provider: model.ProviderWebPush, DeviceId: vo.NewId().String()},
			{Provider: model.ProviderTelegram},
		} {
			if _, err := e.svc.SendTest(context.Background(), e.alice, req); err == nil {
				t.Fatalf("%+v: no error", req)
			}
		}
		if n := e.limiter.reserved(); n != 0 {
			t.Fatalf("reserved = %d, want 0", n)
		}
	})
}

// One test in flight per user: a second one, to any destination, waits; other
// users do not.
func TestSendTest_OneInFlightPerUser(t *testing.T) {
	e := newTestSendEnv(t)
	push := e.pushDest(t, e.alice, e.aliceSes, "phone", nil)
	e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
	e.telegramDest(t, e.bob, bobChat, tgBot.ID)
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	e.svc.AddSenderForTest(fnSender{provider: model.ProviderWebPush, instance: webpush.SenderInstance(e.key),
		send: func(context.Context, notification.Recipient, notification.Message) error {
			close(started)
			<-release
			return nil
		}})
	done := make(chan error, 1)
	go func() {
		res, err := e.send(e.alice, model.ProviderWebPush, push.ID.String())
		if err == nil && res.Result != model.TestSent {
			err = fmt.Errorf("result %s", res.Result)
		}
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("first test never reached the sender: %v", err)
	}
	_, err := e.send(e.alice, model.ProviderTelegram, "")
	requireTooMany(t, err, 5)
	e.sent(t, e.bob, model.ProviderTelegram, "")
	unblock()
	if err := <-done; err != nil {
		t.Fatalf("first test: %v", err)
	}
	e.sent(t, e.alice, model.ProviderTelegram, "")
}

func TestSendTest_Validation(t *testing.T) {
	e := newTestSendEnv(t)
	e.telegramDest(t, e.alice, aliceChat, tgBot.ID)
	field := func(req model.SendTestNotificationRequest, key, code, msg string) {
		t.Helper()
		_, err := e.svc.SendTest(context.Background(), e.alice, req)
		var ve *errs.ValidationError
		if !errors.As(err, &ve) || ve.MsgCode != "" || len(ve.Fields) != 1 ||
			ve.Fields[0].Key != key || ve.Fields[0].Message != msg || ve.Fields[0].Code != code {
			t.Fatalf("%+v: err = %+v, want field %s %s", req, err, key, code)
		}
	}
	field(model.SendTestNotificationRequest{}, "provider", errs.CodeIsBlank, "This value should not be blank.")
	field(model.SendTestNotificationRequest{DeviceId: "nope"}, "provider", errs.CodeIsBlank, "This value should not be blank.")
	field(model.SendTestNotificationRequest{Provider: model.ProviderWebPush}, "deviceId", errs.CodeIsBlank, "This value should not be blank.")
	field(model.SendTestNotificationRequest{Provider: model.ProviderWebPush, DeviceId: "nope"}, "deviceId", errs.CodeInvalidUUID, "This value is not a valid UUID.")
	for _, p := range []string{model.ChannelInbox, "carrier-pigeon"} {
		_, err := e.send(e.alice, p, "")
		var ve *errs.ValidationError
		if !errors.As(err, &ve) || ve.MsgCode != errs.CodeNotificationChannelUnsupported || len(ve.Fields) != 0 {
			t.Fatalf("%s: err = %+v, want channel_unsupported", p, err)
		}
	}
	e.sent(t, e.alice, model.ProviderTelegram, "not-a-uuid")
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

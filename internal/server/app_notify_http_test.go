package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

const appNotifyOK = `{"success":true,"message":"","data":{}}`

// rigClock is a settable clock inside the default notification hours.
type rigClock struct {
	mu  sync.Mutex
	now time.Time
}

func newRigClock() *rigClock {
	return &rigClock{now: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
}

func (c *rigClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *rigClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// countingTelegram counts every send it is asked for, failed ones included.
type countingTelegram struct {
	*telegram.Fake
	mu    sync.Mutex
	calls int
}

func (c *countingTelegram) SendMessage(ctx context.Context, chatID int64, text string) error {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return c.Fake.SendMessage(ctx, chatID, text)
}

func (c *countingTelegram) sends() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

const rigBotID = 777

// notifyRig is the real API on a fixed clock with Notes asking for
// notifications, a Telegram bot, and the notification service at hand.
type notifyRig struct {
	*appRig
	clock  *rigClock
	tg     *countingTelegram
	notify *appnotification.Service
	seq    int
}

func newNotifyRig(t *testing.T) *notifyRig {
	t.Helper()
	return newNotifyRigOn(t, dbtest.New(t))
}

func newNotifyRigOn(t *testing.T, db *dbtest.DB) *notifyRig {
	t.Helper()
	r := &notifyRig{clock: newRigClock(), tg: &countingTelegram{Fake: telegram.NewFake(telegram.Bot{ID: rigBotID, Username: "econumo_bot"})}}
	r.appRig = newAppRig(t, db, func(_ *config.Config, s *Seams) {
		s.Clock = r.clock
		s.Telegram = r.tg
		s.TelegramBot = &telegram.Bot{ID: rigBotID, Username: "econumo_bot"}
		s.captureNotification = func(n *appnotification.Service) { r.notify = n }
	})
	r.fetcher.setNotifications(true)
	if _, err := r.auth.RefreshApp(context.Background(), r.notes); err != nil {
		t.Fatal(err)
	}
	return r
}

// user registers a new user and returns its session and id.
func (r *notifyRig) user(t *testing.T) (string, vo.Id) {
	t.Helper()
	session, _, id := r.userWithEmail(t)
	return session, id
}

func (r *notifyRig) userWithEmail(t *testing.T) (session, email string, id vo.Id) {
	t.Helper()
	r.seq++
	email = "notify" + string(rune('a'+r.seq)) + "@example.test"
	r.register(t, email, "notify-password-1")
	session = r.login(t, email, "notify-password-1")
	return session, email, r.principal(t, session).UserID
}

// grant approves the app (acknowledging its notifications) and exchanges an
// app code for a new token; every call adds one more grant.
func (r *notifyRig) grant(t *testing.T, session string, client vo.Id, origin string) string {
	t.Helper()
	if status, out := r.json(t, "POST", "/api/v1/apps/install-app", session, map[string]any{"id": client.String()}); status != 200 {
		t.Fatalf("install-app: %d %v", status, out)
	}
	if status, out := r.json(t, "POST", "/api/v1/apps/approve-app", session, map[string]any{"id": client.String(), "origin": origin,
		"permissions": []string{"read", "write", "import", "notifications"}, "grant": []string{"notifications"}}); status != 200 {
		t.Fatalf("approve-app: %d %v", status, out)
	}
	status, out := r.json(t, "POST", "/api/v1/apps/issue-app-code", session,
		map[string]any{"id": client.String(), "codeChallenge": rigChallenge, "origin": origin})
	data, _ := out["data"].(map[string]any)
	code, _ := data["code"].(string)
	if status != 200 || code == "" {
		t.Fatalf("issue-app-code: %d %v", status, out)
	}
	status, out = r.token(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {client.String()}, "code": {code},
		"redirect_uri": {origin}, "code_verifier": {rigVerifier}, "resource": {rigAppURL + "/mcp"}})
	access, _ := out["access_token"].(string)
	if status != 200 || access == "" {
		t.Fatalf("token: %d %v", status, out)
	}
	return access
}

func (r *notifyRig) raw(t *testing.T, path, token, body string, header map[string]string) (int, string) {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func (r *notifyRig) send(t *testing.T, token, id, text string) (int, string) {
	t.Helper()
	return r.raw(t, middleware.AppNotifySendPath, token, `{"id":"`+id+`","text":"`+text+`"}`, nil)
}

func (r *notifyRig) clear(t *testing.T, token, id string) (int, string) {
	t.Helper()
	return r.raw(t, middleware.AppNotifyClearPath, token, `{"id":"`+id+`"}`, nil)
}

// Status text goes off only with both others.
func (r *notifyRig) switches(t *testing.T, session string, send, dot bool) {
	t.Helper()
	if status, out := r.json(t, "POST", "/api/v1/apps/set-app-notifications", session,
		map[string]any{"id": r.notes.String(), "send": send, "dot": dot, "status": send || dot}); status != 200 {
		t.Fatalf("set-app-notifications %v %v: %d %v", send, dot, status, out)
	}
}

func (r *notifyRig) connectTelegram(t *testing.T, user vo.Id, chat string) {
	t.Helper()
	if err := notificationrepo.NewDestinationRepo(r.db.Engine, r.db.TX).ConnectDestination(context.Background(), model.Destination{
		ID: vo.NewId(), UserID: user, Provider: model.ProviderTelegram, Address: chat, SenderInstanceID: strconv.Itoa(rigBotID),
		DisplayName: "Chat", ConnectedAt: r.clock.Now(),
	}, nil); err != nil {
		t.Fatal(err)
	}
}

func (r *notifyRig) appText(t *testing.T, user vo.Id, key string) string {
	t.Helper()
	var text string
	if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT app_text FROM notifications WHERE kind = 'app' AND user_id = ? AND app_notification_id = ?`),
		user.String(), key).Scan(&text); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return text
}

func wantStatus(t *testing.T, label string, status int, body string, want int) {
	t.Helper()
	if status != want {
		t.Fatalf("%s: %d %s, want %d", label, status, body, want)
	}
}

func TestAppNotify_IdempotencyKeyIsIgnored(t *testing.T) {
	r := newNotifyRig(t)
	session, user := r.user(t)
	token := r.grant(t, session, r.notes, rigNotes)
	key := map[string]string{"Idempotency-Key": vo.NewId().String()}
	for _, text := range []string{"First", "Second"} {
		status, body := r.raw(t, middleware.AppNotifySendPath, token, `{"id":"k1","text":"`+text+`"}`, key)
		wantStatus(t, text, status, body, 200)
	}
	if got := r.appText(t, user, "k1"); got != "Second" {
		t.Fatalf("text = %q, want the second", got)
	}
}

func TestAppNotify_AnswersAreIdentical(t *testing.T) {
	r := newNotifyRig(t)
	session, user := r.user(t)
	r.connectTelegram(t, user, "4242")
	token := r.grant(t, session, r.notes, rigNotes)
	bareSession, _ := r.user(t)
	bare := r.grant(t, bareSession, r.notes, rigNotes)

	answers := map[string]string{}
	record := func(label string, status int, body string) {
		t.Helper()
		wantStatus(t, label, status, body, 200)
		answers[label] = body
	}
	status, body := r.send(t, token, "k1", "Stored")
	record("stored", status, body)
	if n := r.count(t, `SELECT COUNT(*) FROM notification_deliveries d JOIN notifications n ON n.id = d.notification_id
		WHERE n.user_id = ? AND n.app_notification_id = 'k1'`, user); n != 1 {
		t.Fatalf("%d deliveries of the stored notification, want 1", n)
	}
	status, body = r.send(t, token, "k1", "Updated")
	record("updated", status, body)
	status, body = r.send(t, token, "k2", "To dismiss")
	record("stored again", status, body)
	if _, err := r.db.Raw.Exec(r.db.Rebind(`UPDATE notifications SET state = 'dismissed' WHERE user_id = ? AND app_notification_id = 'k2'`),
		user.String()); err != nil {
		t.Fatal(err)
	}
	status, body = r.send(t, token, "k2", "Dismissed id")
	record("dismissed id", status, body)
	status, body = r.send(t, bare, "k1", "No destination")
	record("no destination", status, body)
	r.switches(t, session, false, true)
	status, body = r.send(t, token, "k3", "Send off")
	record("send off", status, body)
	r.switches(t, session, true, true)
	status, body = r.send(t, token, "k4", "Send came back")
	record("stored after Send came back", status, body)
	status, body = r.clear(t, token, "never-sent")
	record("clear of a missing id", status, body)

	for label, b := range answers {
		if b != appNotifyOK {
			t.Errorf("%s: %s, want %s", label, b, appNotifyOK)
		}
	}
	if n := r.count(t, `SELECT COUNT(*) FROM notification_deliveries d JOIN notifications n ON n.id = d.notification_id
		WHERE n.user_id = ? AND n.app_notification_id = 'k3'`, user); n != 0 {
		t.Fatal("a send with Send off has a delivery")
	}
}

func TestAppNotify_RateLimitIsPerUserAndApp(t *testing.T) {
	r := newNotifyRig(t)
	other, _, err := r.auth.RegisterEmbeddableApp(context.Background(), "Other", "https://other.example.test", []string{rigCallback}, false)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := r.user(t)
	a, b := r.grant(t, session, r.notes, rigNotes), r.grant(t, session, r.notes, rigNotes)
	secondApp := r.grant(t, session, other.ID, "https://other.example.test")
	otherSession, _ := r.user(t)
	otherUser := r.grant(t, otherSession, r.notes, rigNotes)

	for i := range 20 {
		token := a
		if i%2 == 1 {
			token = b
		}
		status, body := r.send(t, token, "k", "Hello")
		wantStatus(t, "send", status, body, 200)
	}
	status, body := r.send(t, b, "k", "Hello")
	wantStatus(t, "the 21st send", status, body, 429)
	status, body = r.send(t, otherUser, "k", "Hello")
	wantStatus(t, "another user of the app", status, body, 200)
	status, body = r.send(t, secondApp, "k", "Hello")
	wantStatus(t, "another app of the user", status, body, 200)

	for i := range 120 {
		token := a
		if i%2 == 1 {
			token = b
		}
		status, body := r.clear(t, token, "k")
		wantStatus(t, "clear", status, body, 200)
	}
	status, body = r.clear(t, a, "k")
	wantStatus(t, "the 121st clear", status, body, 429)
}

func TestAppNotify_EveryOutcomeIsChargedOnce(t *testing.T) {
	r := newNotifyRig(t)
	oversized := `{"id":"k","text":"` + strings.Repeat("a", httpx.MaxJSONBody) + `"}`
	type outcome struct {
		name, body, message string
		unapproved          bool
	}
	unapprove := func(t *testing.T, user vo.Id) {
		if _, err := r.db.Raw.Exec(r.db.Rebind(`UPDATE oauth_app_installs SET granted_permissions = ? WHERE user_id = ? AND client_id = ?`),
			"import read write", user.String(), r.notes.String()); err != nil {
			t.Fatal(err)
		}
	}
	notApproved := "This app isn't approved to send notifications."
	run := func(t *testing.T, path string, limit int, valid string, outcomes []outcome) {
		for _, o := range outcomes {
			t.Run(o.name, func(t *testing.T) {
				session, user := r.user(t)
				a, b := r.grant(t, session, r.notes, rigNotes), r.grant(t, session, r.notes, rigNotes)
				if o.unapproved {
					unapprove(t, user)
				}
				for i := range limit {
					token := a
					if i >= limit/2 {
						token = b
					}
					status, body := r.raw(t, path, token, o.body, nil)
					want := 400
					if o.message == "" {
						want = 200
					}
					wantStatus(t, o.name, status, body, want)
					if o.message != "" && !strings.Contains(body, o.message) {
						t.Fatalf("%s: %s, want %q", o.name, body, o.message)
					}
				}
				status, body := r.raw(t, path, b, valid, nil)
				wantStatus(t, "the request after the budget", status, body, 429)
			})
		}
	}
	t.Run("send", func(t *testing.T) {
		valid := `{"id":"k","text":"Hello"}`
		run(t, middleware.AppNotifySendPath, 20, valid, []outcome{
			{name: "malformed JSON", body: "{]", message: "Request body is not valid JSON."},
			{name: "oversized body", body: oversized, message: "Request body too large."},
			{name: "blank text", body: `{"id":"k","text":"  "}`, message: "Text must not be empty"},
			{name: "long text", body: `{"id":"k","text":"` + strings.Repeat("a", 201) + `"}`, message: "Text must be at most 200 characters"},
			{name: "bad path", body: `{"id":"k","text":"Hi","path":"//evil.test"}`, message: "Path is not valid"},
			{name: "unapproved install", body: valid, message: notApproved, unapproved: true},
			{name: "success", body: valid},
		})
	})
	t.Run("clear", func(t *testing.T) {
		valid := `{"id":"k"}`
		run(t, middleware.AppNotifyClearPath, 120, valid, []outcome{
			{name: "malformed JSON", body: "{]", message: "Request body is not valid JSON."},
			{name: "oversized body", body: `{"id":"` + strings.Repeat("a", httpx.MaxJSONBody) + `"}`, message: "Request body too large."},
			{name: "bad id", body: `{"id":""}`, message: "Id must be 1 to 200 characters"},
			{name: "unapproved install", body: valid, message: notApproved, unapproved: true},
			{name: "success", body: valid},
		})
	})
}

func TestAppNotify_ANonAppCallerIsNotCharged(t *testing.T) {
	r := newNotifyRig(t)
	session, _ := r.user(t)
	token := r.grant(t, session, r.notes, rigNotes)
	for range 19 {
		status, body := r.send(t, token, "k", "Hello")
		wantStatus(t, "app send", status, body, 200)
	}
	for range 30 {
		status, body := r.send(t, session, "k", "Hello")
		wantStatus(t, "session send", status, body, 401)
		if body != `{"success":false,"message":"Invalid access token","code":0,"errors":{}}` {
			t.Fatalf("session send: %s", body)
		}
	}
	status, body := r.send(t, token, "k", "Hello")
	wantStatus(t, "the app's 20th send", status, body, 200)
	status, body = r.send(t, token, "k", "Hello")
	wantStatus(t, "the app's 21st send", status, body, 429)
}

// unreadable fails the test if the handler reads the body.
type unreadable struct{ t *testing.T }

func (u unreadable) Read([]byte) (int, error) {
	u.t.Error("the body was read")
	return 0, io.EOF
}

func TestAppNotify_OverTheLimitReadsNoBody(t *testing.T) {
	r := newNotifyRig(t)
	session, _ := r.user(t)
	token := r.grant(t, session, r.notes, rigNotes)
	for range 20 {
		status, body := r.send(t, token, "k", "Hello")
		wantStatus(t, "send", status, body, 200)
	}
	req := httptest.NewRequest("POST", middleware.AppNotifySendPath, unreadable{t})
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("%d %s, want 429", rec.Code, rec.Body.String())
	}
}

func TestAppNotify_NoBacklogThroughTheRealDispatcher(t *testing.T) {
	r := newNotifyRig(t)
	ctx := context.Background()
	lease := appnotification.LeaseHold{Generation: 1, Fence: func(context.Context) error { return nil }}
	session, user := r.user(t)
	r.connectTelegram(t, user, "4242")
	token := r.grant(t, session, r.notes, rigNotes)
	delivery := func(key string) string {
		t.Helper()
		var status string
		if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT d.status FROM notification_deliveries d
			JOIN notifications n ON n.id = d.notification_id WHERE n.user_id = ? AND n.app_notification_id = ?`),
			user.String(), key).Scan(&status); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return status
	}

	status, body := r.send(t, token, "k1", "Rent is due")
	wantStatus(t, "send k1", status, body, 200)
	r.tg.QueueSendError(telegram.ErrTemporary)
	if err := r.notify.DispatchOnce(ctx, model.ProviderTelegram, r.clock.Now(), lease); err != nil {
		t.Fatal(err)
	}
	if st := delivery("k1"); st != string(model.DeliveryPending) || r.tg.sends() != 1 {
		t.Fatalf("after the failed attempt: %s, %d sends", st, r.tg.sends())
	}
	r.switches(t, session, false, true)
	r.switches(t, session, true, true)
	r.clock.add(2 * time.Minute)
	if err := r.notify.DispatchOnce(ctx, model.ProviderTelegram, r.clock.Now(), lease); err != nil {
		t.Fatal(err)
	}
	var kind string
	if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT COALESCE(d.error_kind, '') FROM notification_deliveries d
		JOIN notifications n ON n.id = d.notification_id WHERE n.user_id = ? AND n.app_notification_id = ?`),
		user.String(), "k1").Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if st := delivery("k1"); st != string(model.DeliverySkipped) || kind != "off" || r.tg.sends() != 1 {
		t.Fatalf("k1 after Send off and on: %s %q, %d sends", st, kind, r.tg.sends())
	}

	r.clock.add(time.Second)
	status, body = r.send(t, token, "k2", "Water bill")
	wantStatus(t, "send k2", status, body, 200)
	if err := r.notify.DispatchOnce(ctx, model.ProviderTelegram, r.clock.Now(), lease); err != nil {
		t.Fatal(err)
	}
	sent := r.tg.Sent()
	if len(sent) != 1 || !strings.HasPrefix(sent[0].Text, "App: Notes\nWater bill") {
		t.Fatalf("sent = %+v, want k2 alone", sent)
	}
	if st := delivery("k2"); st != string(model.DeliverySent) {
		t.Fatalf("k2: %s", st)
	}
}

func wantFrozen401Body(t *testing.T, label string, status int, body string) {
	t.Helper()
	if status != 401 || body != `{"success":false,"message":"Invalid access token","code":0,"errors":{}}` {
		t.Fatalf("%s: %d %s, want the frozen 401", label, status, body)
	}
}

// A token minted while the OAuth server was on is refused on both routes by
// a server built with it off.
func TestAppNotify_OAuthServerDisabledAnswersTheFrozen401(t *testing.T) {
	r := newNotifyRig(t)
	session, _ := r.user(t)
	token := r.grant(t, session, r.notes, rigNotes)
	status, body := r.send(t, token, "k1", "Hello")
	wantStatus(t, "send while enabled", status, body, 200)

	cfg := config.Config{DatabaseDriver: r.db.Engine, CurrencyBase: "USD", AllowRegistration: true,
		RateLimitLogin: 1000, RateLimitRegister: 1000, RateLimitWindow: 15 * time.Minute, RateLimitIP: 100000}
	disabled, _, _, err := Build(cfg, r.db.Raw, Seams{Clock: r.clock, Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar),
		AppManifestFetcher: r.fetcher, Mailer: r.mail})
	if err != nil {
		t.Fatal(err)
	}
	r.h = disabled
	status, body = r.send(t, token, "k1", "Hello")
	wantFrozen401Body(t, "send", status, body)
	status, body = r.clear(t, token, "k1")
	wantFrozen401Body(t, "clear", status, body)
}

// An app installed by address turns inert when user install goes off: both
// routes refuse its token, and the user can still dismiss its row, since a
// dismissal only hides it.
func TestAppNotify_InertAppAnswersTheFrozen401(t *testing.T) {
	r := newNotifyRig(t)
	session, _ := r.user(t)
	status, out := r.json(t, "POST", "/api/v1/apps/install-app", session,
		map[string]any{"url": rigCalendar, "permissions": []string{"read", "write", "import", "notifications"}, "grant": []string{"notifications"}})
	data, _ := out["data"].(map[string]any)
	calendar, _ := data["id"].(string)
	if status != 200 || calendar == "" {
		t.Fatalf("install-app: %d %v", status, out)
	}
	status, out = r.json(t, "POST", "/api/v1/apps/issue-app-code", session,
		map[string]any{"id": calendar, "codeChallenge": rigChallenge, "origin": rigCalendar})
	data, _ = out["data"].(map[string]any)
	code, _ := data["code"].(string)
	if status != 200 || code == "" {
		t.Fatalf("issue-app-code: %d %v", status, out)
	}
	status, out = r.token(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {calendar}, "code": {code},
		"redirect_uri": {rigCalendar}, "code_verifier": {rigVerifier}, "resource": {rigAppURL + "/mcp"}})
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		t.Fatalf("token: %d %v", status, out)
	}
	sendStatus, body := r.send(t, token, "k1", "Hello")
	wantStatus(t, "send while user install is on", sendStatus, body, 200)

	r.auth.SetUserInstall(false)
	sendStatus, body = r.send(t, token, "k1", "Hello")
	wantFrozen401Body(t, "send", sendStatus, body)
	sendStatus, body = r.clear(t, token, "k1")
	wantFrozen401Body(t, "clear", sendStatus, body)

	var id string
	if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT id FROM notifications WHERE client_id = ? AND app_notification_id = 'k1'`), calendar).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if status, out := r.json(t, "POST", "/api/v1/notification/dismiss-notification", session, map[string]any{"id": id}); status != 200 {
		t.Fatalf("dismiss-notification of the inert app's row: %d %v", status, out)
	}
	var state string
	if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT state FROM notifications WHERE id = ?`), id).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != string(model.NotificationDismissed) {
		t.Fatalf("state %s, want dismissed", state)
	}
}

func TestAppNotify_CORSPreflightAnswersTheAppOriginOnly(t *testing.T) {
	r := newNotifyRig(t)
	preflight := func(path, origin string) http.Header {
		req := httptest.NewRequest(http.MethodOptions, path, nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec.Header()
	}
	for _, path := range []string{middleware.AppNotifySendPath, middleware.AppNotifyClearPath} {
		own := preflight(path, rigNotes)
		if got := own.Get("Access-Control-Allow-Origin"); got != rigNotes {
			t.Errorf("%s from the app's origin: Allow-Origin=%q, want %q", path, got, rigNotes)
		}
		if got := own.Get("Access-Control-Allow-Methods"); !headerListHas(got, "POST") {
			t.Errorf("%s from the app's origin: Allow-Methods=%q, want POST in it", path, got)
		}
		for _, want := range []string{"Authorization", "Content-Type"} {
			if got := own.Get("Access-Control-Allow-Headers"); !headerListHas(got, want) {
				t.Errorf("%s from the app's origin: Allow-Headers=%q, want %s in it", path, got, want)
			}
		}
		hdr := preflight(path, "https://evil.example.test")
		for _, h := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Methods", "Access-Control-Allow-Headers"} {
			if got := hdr.Get(h); got != "" {
				t.Errorf("%s from another origin: %s=%q, want none", path, h, got)
			}
		}
	}
}

func headerListHas(list, want string) bool {
	for v := range strings.SplitSeq(list, ",") {
		if strings.EqualFold(strings.TrimSpace(v), want) {
			return true
		}
	}
	return false
}

// A user whose trial ended still lists and dismisses an app's notification.
func TestAppNotify_ReadonlyUserListsAndDismisses(t *testing.T) {
	r := newNotifyRig(t)
	session, user := r.user(t)
	token := r.grant(t, session, r.notes, rigNotes)
	status, body := r.send(t, token, "k1", "Hello")
	wantStatus(t, "send", status, body, 200)
	if _, err := r.db.Raw.Exec(r.db.Rebind(`UPDATE users SET access_level = 'readonly' WHERE id = ?`), user.String()); err != nil {
		t.Fatal(err)
	}
	status, out := r.json(t, "GET", "/api/v1/apps/get-app-notification-list", session, nil)
	data, _ := out["data"].(map[string]any)
	items, _ := data["items"].([]any)
	if status != 200 || len(items) != 1 {
		t.Fatalf("get-app-notification-list: %d %v, want one item", status, out)
	}
	id, _ := items[0].(map[string]any)["id"].(string)
	if status, out := r.json(t, "POST", "/api/v1/notification/dismiss-notification", session, map[string]any{"id": id}); status != 200 {
		t.Fatalf("dismiss-notification: %d %v", status, out)
	}
	var state string
	if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT state FROM notifications WHERE id = ?`), id).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != string(model.NotificationDismissed) {
		t.Fatalf("state %s, want dismissed", state)
	}
}

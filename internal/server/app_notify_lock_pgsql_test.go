//go:build enginecompare

package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	appauthserver "github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	handlernotification "github.com/econumo/econumo/internal/notification/api"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
	"github.com/econumo/econumo/internal/web/middleware"
)

// A send holds the user's row while it stores an app notification; an
// uninstall that starts meanwhile waits for it and then leaves nothing behind.
// It proves the wait and that no deadlock follows, not the delete order: on
// PostgreSQL the cascade alone would also leave nothing.
func TestUninstallWaitsForTheUserRowThenLeavesNothing(t *testing.T) {
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("row locks need real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var schema string
	if err := db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	open := func() *sql.DB {
		raw, err := pgsql.OpenDB(os.Getenv(dbtest.PgsqlURLEnv))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = raw.Close() })
		raw.SetMaxOpenConns(1)
		if _, err := raw.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	sender, monitor := open(), open()
	db.Raw.SetMaxOpenConns(4)

	r := newAppRig(t, db)
	r.fetcher.setNotifications(true)
	if _, err := r.auth.RefreshApp(ctx, r.notes); err != nil {
		t.Fatal(err)
	}
	r.register(t, "waits@example.test", "waits-password-1")
	session := r.login(t, "waits@example.test", "waits-password-1")
	r.writeToken(t, session)
	p := r.principal(t, session)
	var approval string
	if err := db.Raw.QueryRowContext(ctx, "SELECT approval_id FROM oauth_app_installs WHERE user_id = $1 AND client_id = $2",
		p.UserID.String(), r.notes.String()).Scan(&approval); err != nil {
		t.Fatal(err)
	}

	held, err := sender.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	var holderPID int
	if err := held.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	row := vo.NewId().String()
	now := time.Now().UTC().Truncate(time.Second)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{p.UserID.String()}},
		{`INSERT INTO notifications (id, user_id, kind, state, client_id, approval_id, app_notification_id, app_text, expires_at,
			first_seen_at, activated_at, updated_at) VALUES ($1, $2, 'app', 'active', $3, $4, 'k1', 'Hello', $5, $6, $6, $6)`,
			[]any{row, p.UserID.String(), r.notes.String(), approval, now.AddDate(0, 0, 7), now}},
		{`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at)
			VALUES ($1, $2, $3, 'pending', $4)`, []any{row, vo.NewId().String(), model.ProviderTelegram, now}},
	} {
		if _, err := held.ExecContext(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	done := make(chan error, 1)
	go func() {
		_, err := r.auth.UninstallApp(ctx, p.UserID, p.TokenID, model.AppIDRequest{ID: r.notes.String()})
		done <- err
	}()
	for {
		var waiting bool
		if err := monitor.QueryRowContext(ctx,
			"SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY (pg_blocking_pids(pid)))", holderPID).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the uninstall finished while the user's row was locked: %v", err)
		case <-ctx.Done():
			t.Fatal("the uninstall never waited for the user's row")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := held.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("the uninstall did not finish after the user's row was released")
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND kind = 'app'", p.UserID); n != 0 {
		t.Fatalf("%d app notifications left", n)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", row); n != 0 {
		t.Fatalf("%d deliveries left", n)
	}
}

func fireRaceHook(h *func()) {
	if *h != nil {
		fire := *h
		*h = nil
		fire()
	}
}

// parkRace runs fn in the background and returns once hook fired inside its
// transaction; the transaction stays open until release.
func parkRace(t *testing.T, install func(hook func()), fn func() error) (done <-chan error, release func()) {
	t.Helper()
	reached, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	install(func() {
		close(reached)
		<-gate
	})
	out := make(chan error, 1)
	go func() { out <- fn() }()
	select {
	case <-reached:
	case err := <-out:
		t.Fatalf("finished before its hook: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("never reached its hook")
	}
	return out, release
}

func background(fn func() error) <-chan error {
	out := make(chan error, 1)
	go func() { out <- fn() }()
	return out
}

func waitDone(t *testing.T, who string, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatalf("%s never finished", who)
		return nil
	}
}

// raceFacts parks a send once its locked access check passed, and a
// dismissal once it holds the client share lock.
type raceFacts struct {
	appnotification.AppFacts
	afterLockForNotify, afterLockForDismiss func()
}

func (f *raceFacts) LockForDismiss(ctx context.Context, userID, clientID vo.Id) error {
	err := f.AppFacts.LockForDismiss(ctx, userID, clientID)
	if err == nil {
		fireRaceHook(&f.afterLockForDismiss)
	}
	return err
}

func (f *raceFacts) LockForNotify(ctx context.Context, userID, clientID, tokenID vo.Id) (model.AppNotifyAccess, error) {
	a, err := f.AppFacts.LockForNotify(ctx, userID, clientID, tokenID)
	if err == nil {
		fireRaceHook(&f.afterLockForNotify)
	}
	return a, err
}

// raceCleanup parks the authorization server's deletes and skips inside the
// caller's transaction.
type raceCleanup struct {
	appauthserver.AppNotifications
	afterDeleteForClient, afterDeleteForUser, afterSkipPending func()
}

func (c *raceCleanup) DeleteForClient(ctx context.Context, clientID vo.Id, userID *vo.Id) error {
	err := c.AppNotifications.DeleteForClient(ctx, clientID, userID)
	if err == nil {
		fireRaceHook(&c.afterDeleteForClient)
	}
	return err
}

func (c *raceCleanup) DeleteForUser(ctx context.Context, userID vo.Id) error {
	err := c.AppNotifications.DeleteForUser(ctx, userID)
	if err == nil {
		fireRaceHook(&c.afterDeleteForUser)
	}
	return err
}

func (c *raceCleanup) SkipPending(ctx context.Context, clientID, userID vo.Id) error {
	err := c.AppNotifications.SkipPending(ctx, clientID, userID)
	if err == nil {
		fireRaceHook(&c.afterSkipPending)
	}
	return err
}

// raceRepo parks the notification repository's app writes.
type raceRepo struct {
	appnotification.Repository
	afterInsertApp, afterUpdateApp, afterDeleteApp, afterListExpiredApp, afterDismiss, afterClaim func()
	mu                                                                                            sync.Mutex
	listedExpired                                                                                 []appnotification.ExpiredApp
}

func (r *raceRepo) expiredListed() []appnotification.ExpiredApp {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.listedExpired
}

func (r *raceRepo) ClaimDelivery(ctx context.Context, notificationID, destinationID vo.Id, claimID string, now, until time.Time) (bool, error) {
	ok, err := r.Repository.ClaimDelivery(ctx, notificationID, destinationID, claimID, now, until)
	if err == nil && ok {
		fireRaceHook(&r.afterClaim)
	}
	return ok, err
}

func (r *raceRepo) UpdateActiveApp(ctx context.Context, id vo.Id, text, path string, expiresAt, now time.Time) (int64, error) {
	n, err := r.Repository.UpdateActiveApp(ctx, id, text, path, expiresAt, now)
	if err == nil {
		fireRaceHook(&r.afterUpdateApp)
	}
	return n, err
}

func (r *raceRepo) Dismiss(ctx context.Context, id vo.Id, now time.Time) error {
	err := r.Repository.Dismiss(ctx, id, now)
	if err == nil {
		fireRaceHook(&r.afterDismiss)
	}
	return err
}

func (r *raceRepo) ListExpiredApp(ctx context.Context, now time.Time) ([]appnotification.ExpiredApp, error) {
	rows, err := r.Repository.ListExpiredApp(ctx, now)
	if err == nil {
		r.mu.Lock()
		r.listedExpired = rows
		r.mu.Unlock()
		fireRaceHook(&r.afterListExpiredApp)
	}
	return rows, err
}

func (r *raceRepo) InsertApp(ctx context.Context, n *model.Notification) error {
	err := r.Repository.InsertApp(ctx, n)
	if err == nil {
		fireRaceHook(&r.afterInsertApp)
	}
	return err
}

func (r *raceRepo) DeleteApp(ctx context.Context, id vo.Id) error {
	err := r.Repository.DeleteApp(ctx, id)
	if err == nil {
		fireRaceHook(&r.afterDeleteApp)
	}
	return err
}

// raceTelegram parks the sender with the message on its way.
type raceTelegram struct {
	*telegram.Fake
	mu       sync.Mutex
	calls    int
	inSender func()
}

func (c *raceTelegram) SendMessage(ctx context.Context, chatID int64, text string) error {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	fireRaceHook(&c.inSender)
	return c.Fake.SendMessage(ctx, chatID, text)
}

func (c *raceTelegram) sends() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// raceSide is one connection with the user, authorization-server and
// notification services wired on it as Build wires them, each write path
// with its park points, and the send route behind authentication.
type raceSide struct {
	pid           int
	users         *appuser.Service
	auth          *appauthserver.Service
	notify        *appnotification.Service
	facts         *raceFacts
	cleanup       *raceCleanup
	repo          *raceRepo
	txm           *backend.TxManager
	tg            *raceTelegram
	beforeUseCase func()
	h             http.Handler
}

// notifyRaceRig is a user with a session, a Telegram chat and Notes' token
// (notifications approved), and two sides on their own connections.
type notifyRaceRig struct {
	*notifyRig
	monitor  *sql.DB
	one, two *raceSide
	session  string
	email    string
	user     vo.Id
	sessID   vo.Id
	token    string
	tokenID  vo.Id
	grantID  vo.Id
}

var raceLease = appnotification.LeaseHold{Generation: 1, Fence: func(context.Context) error { return nil }}

func newNotifyRaceRig(t *testing.T) *notifyRaceRig {
	t.Helper()
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("row locks need real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	db.Raw.SetMaxOpenConns(4)
	ctx := context.Background()
	var schema string
	if err := db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	open := func() *sql.DB {
		raw, err := pgsql.OpenDB(os.Getenv(dbtest.PgsqlURLEnv))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = raw.Close() })
		raw.SetMaxOpenConns(1)
		if _, err := raw.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	r := &notifyRaceRig{notifyRig: newNotifyRigOn(t, db), monitor: open()}
	r.session, r.email, r.user = r.userWithEmail(t)
	r.sessID = r.principal(t, r.session).TokenID
	r.connectTelegram(t, r.user, "4242")
	r.token = r.grant(t, r.session, r.notes, rigNotes)
	p := r.principal(t, r.token)
	r.tokenID, r.grantID = p.TokenID, *p.GrantID
	r.one, r.two = r.side(t, open()), r.side(t, open())
	return r
}

func (r *notifyRaceRig) side(t *testing.T, pool *sql.DB) *raceSide {
	t.Helper()
	engine := r.db.Engine
	bot := telegram.Bot{ID: rigBotID, Username: "econumo_bot"}
	s := &raceSide{tg: &raceTelegram{Fake: telegram.NewFake(bot)}}
	cfg := config.Config{DatabaseDriver: engine, CurrencyBase: "USD", AllowRegistration: true, AppURL: rigAppURL,
		RateLimitLogin: 1000, RateLimitRegister: 1000, RateLimitWindow: 15 * time.Minute, RateLimitIP: 100000}
	if _, _, _, err := Build(cfg, pool, Seams{Clock: r.clock, Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar),
		AppManifestFetcher: r.fetcher, Mailer: r.mail,
		captureAuth: func(u *appuser.Service, a *appauthserver.Service) { s.users, s.auth = u, a }}); err != nil {
		t.Fatal(err)
	}
	txm := backend.NewTxManager(pool)
	s.txm = txm
	s.repo = &raceRepo{Repository: notificationrepo.NewRepo(engine, txm)}
	s.facts = &raceFacts{AppFacts: NewNotificationApps(s.auth)}
	s.notify = appnotification.NewService(appnotification.Deps{
		Repo: s.repo, Destinations: notificationrepo.NewDestinationRepo(engine, txm),
		Users: NewNotificationUsers(s.users, userrepo.NewRepo(engine, txm)), Apps: s.facts, Tx: txm, Clock: r.clock,
		TelegramAvailable: true, TelegramClient: s.tg, AppURL: rigAppURL,
	})
	s.notify.SetBot(bot)
	s.cleanup = &raceCleanup{AppNotifications: NewAuthServerNotifications(s.notify)}
	s.auth.SetAppNotifications(s.cleanup)
	handlers := handlernotification.NewHandlers(s.notify)
	s.h = middleware.Auth(NewOAuthScopeGate(s.users, s.auth.Enabled(), s.auth, nil))(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fireRaceHook(&s.beforeUseCase)
		handlers.SendAppNotification(w, req)
	}))
	if err := pool.QueryRowContext(context.Background(), "SELECT pg_backend_pid()").Scan(&s.pid); err != nil {
		t.Fatal(err)
	}
	return s
}

// waitLock returns once pid waits on a lock; done finishing first fails.
func (r *notifyRaceRig) waitLock(t *testing.T, pid int, who string, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("%s finished (err=%v) while the other transaction was open; it should have waited on a lock", who, err)
		default:
		}
		var wait sql.NullString
		if err := r.monitor.QueryRow(`SELECT wait_event_type FROM pg_stat_activity WHERE pid = $1`, pid).Scan(&wait); err != nil {
			t.Fatal(err)
		}
		if wait.String == "Lock" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never waited on a lock", who)
}

func (r *notifyRaceRig) send(s *raceSide, key, text string) func() error {
	return func() error {
		_, err := s.notify.SendAppNotification(context.Background(), r.user, r.notes, r.tokenID,
			model.SendAppNotificationRequest{ID: key, Text: text})
		return err
	}
}

func (r *notifyRaceRig) clearKey(s *raceSide, key string) func() error {
	return func() error {
		_, err := s.notify.ClearAppNotification(context.Background(), r.user, r.notes, r.tokenID, model.ClearAppNotificationRequest{ID: key})
		return err
	}
}

func (r *notifyRaceRig) dismiss(s *raceSide, id string) func() error {
	return func() error {
		_, err := s.notify.Dismiss(context.Background(), r.user, r.sessID, model.DismissNotificationRequest{Id: id})
		return err
	}
}

func (r *notifyRaceRig) uninstall(s *raceSide) func() error {
	return func() error {
		_, err := s.auth.UninstallApp(context.Background(), r.user, r.sessID, model.AppIDRequest{ID: r.notes.String()})
		return err
	}
}

func (r *notifyRaceRig) reclaim(s *raceSide) func() error {
	return func() error { return s.users.AdminChangePassword(context.Background(), r.email, "notify-password-2") }
}

// Status text goes off only with both others.
func (r *notifyRaceRig) setSwitches(s *raceSide, send, dot bool) func() error {
	return func() error {
		status := send || dot
		_, err := s.auth.SetAppNotifySwitches(context.Background(), r.user, r.sessID,
			model.SetAppNotificationsRequest{ID: r.notes.String(), Send: &send, Dot: &dot, Status: &status})
		return err
	}
}

func (r *notifyRaceRig) dispatch(s *raceSide) func() error {
	return func() error {
		return s.notify.DispatchOnce(context.Background(), model.ProviderTelegram, r.clock.Now(), raceLease)
	}
}

func (r *notifyRaceRig) appRows(t *testing.T) int {
	t.Helper()
	return r.count(t, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND kind = 'app'", r.user)
}

func (r *notifyRaceRig) appDeliveries(t *testing.T) int {
	t.Helper()
	return r.count(t, `SELECT COUNT(*) FROM notification_deliveries d JOIN notifications n ON n.id = d.notification_id
		WHERE n.user_id = ? AND n.kind = 'app'`, r.user)
}

func (r *notifyRaceRig) wantNothingStored(t *testing.T) {
	t.Helper()
	if n := r.appRows(t); n != 0 {
		t.Errorf("%d app notifications stored", n)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id NOT IN (SELECT id FROM notifications)"); n != 0 {
		t.Errorf("%d orphan deliveries", n)
	}
	if n := r.appDeliveries(t); n != 0 {
		t.Errorf("%d app deliveries left", n)
	}
}

func (r *notifyRaceRig) deliveryStatus(t *testing.T, key string) string {
	t.Helper()
	var status string
	if err := r.db.Raw.QueryRow(`SELECT d.status FROM notification_deliveries d JOIN notifications n ON n.id = d.notification_id
		WHERE n.user_id = $1 AND n.app_notification_id = $2`, r.user.String(), key).Scan(&status); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return status
}

func wantFrozen401Err(t *testing.T, label string, err error) {
	t.Helper()
	if u, ok := errs.AsUnauthorized(err); !ok || u.Msg != "Invalid access token" {
		t.Fatalf("%s: %v, want the frozen 401", label, err)
	}
}

func wantNotificationsNotApproved(t *testing.T, label string, err error) {
	t.Helper()
	var ve *errs.ValidationError
	if !errors.As(err, &ve) || ve.MsgCode != errs.CodeAuthServerAppNotificationsNotApproved {
		t.Fatalf("%s: %v, want app_notifications_not_approved", label, err)
	}
}

func wantNoErr(t *testing.T, label string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

func TestSendAndUninstall_BothOrders(t *testing.T) {
	t.Run("send first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		sent, release := parkRace(t, func(h func()) { r.one.facts.afterLockForNotify = h }, r.send(r.one, "k1", "Hello"))
		uninstalled := background(r.uninstall(r.two))
		r.waitLock(t, r.two.pid, "the uninstall", uninstalled)
		release()
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantNoErr(t, "uninstall", waitDone(t, "uninstall", uninstalled))
		r.wantNothingStored(t)
		if n := r.count(t, "SELECT COUNT(*) FROM oauth_app_installs WHERE user_id = ? AND client_id = ? AND state = 'approved'", r.user, r.notes); n != 0 {
			t.Fatal("the approval survived the uninstall")
		}
	})
	t.Run("uninstall first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		uninstalled, release := parkRace(t, func(h func()) { r.two.cleanup.afterDeleteForClient = h }, r.uninstall(r.two))
		sent := background(r.send(r.one, "k1", "Hello"))
		r.waitLock(t, r.one.pid, "the send", sent)
		release()
		wantNoErr(t, "uninstall", waitDone(t, "uninstall", uninstalled))
		// The uninstall revoked the grant, so the token check refuses before
		// the install is read.
		wantFrozen401Err(t, "send", waitDone(t, "send", sent))
		r.wantNothingStored(t)
	})
}

func TestSendAndReclaim_BothOrders(t *testing.T) {
	t.Run("send first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		sent, release := parkRace(t, func(h func()) { r.one.facts.afterLockForNotify = h }, r.send(r.one, "k1", "Hello"))
		reclaimed := background(r.reclaim(r.two))
		r.waitLock(t, r.two.pid, "the reclaim", reclaimed)
		release()
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantNoErr(t, "reclaim", waitDone(t, "reclaim", reclaimed))
		r.wantNothingStored(t)
	})
	t.Run("reclaim first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		reclaimed, release := parkRace(t, func(h func()) { r.two.cleanup.afterDeleteForUser = h }, r.reclaim(r.two))
		sent := background(r.send(r.one, "k1", "Hello"))
		r.waitLock(t, r.one.pid, "the send", sent)
		release()
		wantNoErr(t, "reclaim", waitDone(t, "reclaim", reclaimed))
		wantFrozen401Err(t, "send", waitDone(t, "send", sent))
		r.wantNothingStored(t)
	})
}

func TestSendAfterTheTokenWasRevokedBehindTheMiddleware(t *testing.T) {
	post := func(r *notifyRaceRig) <-chan *httptest.ResponseRecorder {
		out := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			req := httptest.NewRequest("POST", middleware.AppNotifySendPath, strings.NewReader(`{"id":"k1","text":"Hello"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+r.token)
			rec := httptest.NewRecorder()
			r.one.h.ServeHTTP(rec, req)
			out <- rec
		}()
		return out
	}
	parked := func(t *testing.T, r *notifyRaceRig) (<-chan *httptest.ResponseRecorder, func()) {
		reached, gate := make(chan struct{}), make(chan struct{})
		var once sync.Once
		release := func() { once.Do(func() { close(gate) }) }
		t.Cleanup(release)
		r.one.beforeUseCase = func() {
			close(reached)
			<-gate
		}
		out := post(r)
		select {
		case <-reached:
		case <-time.After(10 * time.Second):
			t.Fatal("the request never passed authentication")
		}
		return out, release
	}
	finish := func(t *testing.T, r *notifyRaceRig, out <-chan *httptest.ResponseRecorder) {
		t.Helper()
		select {
		case rec := <-out:
			if rec.Code != 401 || !strings.Contains(rec.Body.String(), `"message":"Invalid access token"`) {
				t.Fatalf("%d %s, want the frozen 401", rec.Code, rec.Body.String())
			}
		case <-time.After(15 * time.Second):
			t.Fatal("the request never finished")
		}
		r.wantNothingStored(t)
	}
	t.Run("revoked", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		out, release := parked(t, r)
		_, err := r.two.auth.RevokeConnectedApp(context.Background(), r.user, r.grantID)
		wantNoErr(t, "revoke", err)
		release()
		finish(t, r, out)
	})
	t.Run("expired", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		out, release := parked(t, r)
		r.clock.add(2 * time.Hour)
		release()
		finish(t, r, out)
	})
}

func TestSendAndClear_BothOrders(t *testing.T) {
	t.Run("send first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		sent, release := parkRace(t, func(h func()) { r.one.repo.afterInsertApp = h }, r.send(r.one, "k1", "Hello"))
		cleared := background(r.clearKey(r.two, "k1"))
		r.waitLock(t, r.two.pid, "the clear", cleared)
		release()
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantNoErr(t, "clear", waitDone(t, "clear", cleared))
		r.wantNothingStored(t)
	})
	t.Run("clear first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		wantNoErr(t, "first send", r.send(r.one, "k1", "Old")())
		var old string
		if err := r.db.Raw.QueryRow(`SELECT id FROM notifications WHERE user_id = $1 AND app_notification_id = 'k1'`, r.user.String()).Scan(&old); err != nil {
			t.Fatal(err)
		}
		cleared, release := parkRace(t, func(h func()) { r.two.repo.afterDeleteApp = h }, r.clearKey(r.two, "k1"))
		sent := background(r.send(r.one, "k1", "New"))
		r.waitLock(t, r.one.pid, "the send", sent)
		release()
		wantNoErr(t, "clear", waitDone(t, "clear", cleared))
		wantNoErr(t, "send", waitDone(t, "send", sent))
		var id, state, text string
		if err := r.db.Raw.QueryRow(`SELECT id, state, app_text FROM notifications WHERE user_id = $1 AND app_notification_id = 'k1'`,
			r.user.String()).Scan(&id, &state, &text); err != nil {
			t.Fatal(err)
		}
		if id == old || state != "active" || text != "New" {
			t.Fatalf("row %s %s %q, want a fresh active row (old id %s)", id, state, text, old)
		}
		if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", id); n != 1 {
			t.Fatalf("%d deliveries of the fresh row, want 1", n)
		}
		if n := r.appDeliveries(t); n != 1 {
			t.Fatalf("%d app deliveries, want the fresh row's alone", n)
		}
	})
}

func TestSendAndSwitch_BothOrders(t *testing.T) {
	t.Run("both off first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		switched, release := parkRace(t, func(h func()) { r.two.cleanup.afterDeleteForClient = h }, r.setSwitches(r.two, false, false))
		sent := background(r.send(r.one, "k1", "Hello"))
		r.waitLock(t, r.one.pid, "the send", sent)
		release()
		wantNoErr(t, "switches", waitDone(t, "switches", switched))
		// Both off withdrew the permission before the send read the install.
		wantNotificationsNotApproved(t, "send", waitDone(t, "send", sent))
		r.wantNothingStored(t)
	})
	t.Run("send first, then both off", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		sent, release := parkRace(t, func(h func()) { r.one.facts.afterLockForNotify = h }, r.send(r.one, "k1", "Hello"))
		switched := background(r.setSwitches(r.two, false, false))
		r.waitLock(t, r.two.pid, "the switch change", switched)
		release()
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantNoErr(t, "switches", waitDone(t, "switches", switched))
		r.wantNothingStored(t)
	})
	t.Run("Send off first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		switched, release := parkRace(t, func(h func()) { r.two.cleanup.afterSkipPending = h }, r.setSwitches(r.two, false, true))
		sent := background(r.send(r.one, "k1", "Hello"))
		r.waitLock(t, r.one.pid, "the send", sent)
		release()
		wantNoErr(t, "switches", waitDone(t, "switches", switched))
		wantNoErr(t, "send", waitDone(t, "send", sent))
		if n := r.appRows(t); n != 1 {
			t.Fatalf("%d app rows, want the stored one", n)
		}
		if n := r.appDeliveries(t); n != 0 {
			t.Fatalf("%d deliveries created while Send was off", n)
		}
	})
	t.Run("send first, then Send off", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		sent, release := parkRace(t, func(h func()) { r.one.facts.afterLockForNotify = h }, r.send(r.one, "k1", "Hello"))
		switched := background(r.setSwitches(r.two, false, true))
		r.waitLock(t, r.two.pid, "the switch change", switched)
		release()
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantNoErr(t, "switches", waitDone(t, "switches", switched))
		if st := r.deliveryStatus(t, "k1"); st != string(model.DeliverySkipped) {
			t.Fatalf("delivery %s, want skipped", st)
		}
	})
}

func TestSendOffAndOnAgainstAClaimedDelivery(t *testing.T) {
	r := newNotifyRaceRig(t)
	wantNoErr(t, "send", r.send(r.one, "k1", "Hello")())
	r.two.tg.QueueSendError(telegram.ErrTemporary)
	dispatched, release := parkRace(t, func(h func()) { r.two.tg.inSender = h }, r.dispatch(r.two))
	wantNoErr(t, "Send off", r.setSwitches(r.one, false, true)())
	if st := r.deliveryStatus(t, "k1"); st != string(model.DeliverySending) {
		t.Fatalf("delivery %s after Send off, want sending", st)
	}
	wantNoErr(t, "Send on", r.setSwitches(r.one, true, true)())
	release()
	wantNoErr(t, "dispatch", waitDone(t, "dispatch", dispatched))
	if st := r.deliveryStatus(t, "k1"); st != string(model.DeliveryPending) {
		t.Fatalf("delivery %s after the temporary failure, want pending", st)
	}
	r.clock.add(2 * time.Minute)
	wantNoErr(t, "second dispatch", r.dispatch(r.two)())
	var status, kind string
	if err := r.db.Raw.QueryRow(`SELECT d.status, COALESCE(d.error_kind, '') FROM notification_deliveries d
		JOIN notifications n ON n.id = d.notification_id WHERE n.user_id = $1`, r.user.String()).Scan(&status, &kind); err != nil {
		t.Fatal(err)
	}
	if status != string(model.DeliverySkipped) || kind != "off" || r.two.tg.sends() != 1 {
		t.Fatalf("delivery %s %q, %d sends; want skipped off after one send", status, kind, r.two.tg.sends())
	}
}

func TestDispatchAndInvalidation_BothOrders(t *testing.T) {
	invalidations := map[string]func(r *notifyRaceRig, s *raceSide) func() error{
		"uninstall": func(r *notifyRaceRig, s *raceSide) func() error { return r.uninstall(s) },
		"both off":  func(r *notifyRaceRig, s *raceSide) func() error { return r.setSwitches(s, false, false) },
		"reclaim":   func(r *notifyRaceRig, s *raceSide) func() error { return r.reclaim(s) },
	}
	for name, invalidate := range invalidations {
		for _, outcome := range []string{"success", "temporary failure"} {
			t.Run(name+" while the message is on its way, "+outcome, func(t *testing.T) {
				r := newNotifyRaceRig(t)
				wantNoErr(t, "send", r.send(r.one, "k1", "Hello")())
				if outcome != "success" {
					r.two.tg.QueueSendError(telegram.ErrTemporary)
				}
				dispatched, release := parkRace(t, func(h func()) { r.two.tg.inSender = h }, r.dispatch(r.two))
				wantNoErr(t, name, invalidate(r, r.one)())
				r.wantNothingStored(t)
				release()
				wantNoErr(t, "dispatch", waitDone(t, "dispatch", dispatched))
				r.wantNothingStored(t)
				r.clock.add(2 * time.Minute)
				wantNoErr(t, "next dispatch", r.dispatch(r.two)())
				if n := r.two.tg.sends(); n != 1 {
					t.Fatalf("the sender was called %d times, want once", n)
				}
				r.wantNothingStored(t)
			})
		}
	}
	t.Run("uninstall holds the delivery first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		wantNoErr(t, "send", r.send(r.one, "k1", "Hello")())
		uninstalled, release := parkRace(t, func(h func()) { r.one.cleanup.afterDeleteForClient = h }, r.uninstall(r.one))
		dispatched := background(r.dispatch(r.two))
		r.waitLock(t, r.two.pid, "the dispatcher's claim", dispatched)
		release()
		wantNoErr(t, "uninstall", waitDone(t, "uninstall", uninstalled))
		wantNoErr(t, "dispatch", waitDone(t, "dispatch", dispatched))
		if n := r.two.tg.sends(); n != 0 {
			t.Fatalf("the sender was called %d times", n)
		}
		r.wantNothingStored(t)
	})
}

func TestConcurrentSendsOfOneNewId_OneRow(t *testing.T) {
	r := newNotifyRaceRig(t)
	first, release := parkRace(t, func(h func()) { r.one.repo.afterInsertApp = h }, r.send(r.one, "k1", "First"))
	second := background(r.send(r.two, "k1", "Second"))
	r.waitLock(t, r.two.pid, "the second send", second)
	release()
	wantNoErr(t, "first send", waitDone(t, "first send", first))
	wantNoErr(t, "second send", waitDone(t, "second send", second))
	if n := r.appRows(t); n != 1 {
		t.Fatalf("%d rows, want one", n)
	}
	var text string
	if err := r.db.Raw.QueryRow(`SELECT app_text FROM notifications WHERE user_id = $1 AND app_notification_id = 'k1'`, r.user.String()).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if text != "Second" {
		t.Fatalf("text %q, want the second send's", text)
	}
	if n := r.appDeliveries(t); n != 1 {
		t.Fatalf("%d deliveries, want one set", n)
	}
}

func (r *notifyRaceRig) sendExpiring(s *raceSide, key, text string, at time.Time) func() error {
	return func() error {
		expires := at.UTC().Format(datetime.Layout)
		_, err := s.notify.SendAppNotification(context.Background(), r.user, r.notes, r.tokenID,
			model.SendAppNotificationRequest{ID: key, Text: text, ExpiresAt: &expires})
		return err
	}
}

func (r *notifyRaceRig) sweep(s *raceSide, now time.Time) func() error {
	return func() error { return s.notify.SweepExpiredAppNotifications(context.Background(), now, raceLease) }
}

func (r *notifyRaceRig) appRow(t *testing.T, key string) (string, time.Time) {
	t.Helper()
	var id string
	var expires time.Time
	if err := r.db.Raw.QueryRow(`SELECT id, expires_at FROM notifications WHERE user_id = $1 AND app_notification_id = $2`,
		r.user.String(), key).Scan(&id, &expires); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return id, expires
}

// wantOneLiveRow: exactly one row under key, active and unexpired at now, and
// no delivery left without its row.
func (r *notifyRaceRig) wantOneLiveRow(t *testing.T, key string, now time.Time) {
	t.Helper()
	if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND app_notification_id = ?", r.user, key); n != 1 {
		t.Fatalf("%d rows under %s, want one", n, key)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND app_notification_id = ? AND state = 'active' AND expires_at > ?",
		r.user, key, now); n != 1 {
		t.Fatalf("the row under %s is not active and unexpired at %s", key, now)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id NOT IN (SELECT id FROM notifications)"); n != 0 {
		t.Fatalf("%d orphan deliveries", n)
	}
}

func listedID(rows []appnotification.ExpiredApp, id string) bool {
	for _, row := range rows {
		if row.ID.String() == id {
			return true
		}
	}
	return false
}

// expiringRig stores k1 expiring at T, ten minutes ahead, and answers T and
// the row's id; the rig clock still reads the time of that send.
func expiringRig(t *testing.T) (*notifyRaceRig, time.Time, string) {
	t.Helper()
	r := newNotifyRaceRig(t)
	at := r.clock.Now().Add(10 * time.Minute)
	wantNoErr(t, "first send", r.sendExpiring(r.one, "k1", "Old", at)())
	old, _ := r.appRow(t, "k1")
	return r, at, old
}

// The sweep runs at T; the send, one second earlier, still sees the row live.
func TestSweepAndExpiryExtension_BothOrders(t *testing.T) {
	t.Run("the send commits before the sweep takes the user row", func(t *testing.T) {
		r, at, old := expiringRig(t)
		r.clock.add(10*time.Minute - time.Second)
		swept, release := parkRace(t, func(h func()) { r.two.repo.afterListExpiredApp = h }, r.sweep(r.two, at))
		if !listedID(r.two.repo.expiredListed(), old) {
			t.Fatal("the sweep did not list the row")
		}
		wantNoErr(t, "send", r.send(r.one, "k1", "New")())
		release()
		wantNoErr(t, "sweep", waitDone(t, "sweep", swept))
		id, expires := r.appRow(t, "k1")
		if id != old || !expires.After(at) {
			t.Fatalf("row %s expiring %s, want %s extended past %s", id, expires, old, at)
		}
		if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", old); n != 1 {
			t.Fatalf("%d deliveries of the row, want its one kept", n)
		}
		r.wantOneLiveRow(t, "k1", at)
	})
	t.Run("the sweep waits for the send that extended the row", func(t *testing.T) {
		r, at, old := expiringRig(t)
		r.clock.add(10*time.Minute - time.Second)
		sent, release := parkRace(t, func(h func()) { r.one.repo.afterUpdateApp = h }, r.send(r.one, "k1", "New"))
		swept := background(r.sweep(r.two, at))
		r.waitLock(t, r.two.pid, "the sweep", swept)
		if !listedID(r.two.repo.expiredListed(), old) {
			t.Fatal("the sweep did not list the row")
		}
		release()
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantNoErr(t, "sweep", waitDone(t, "sweep", swept))
		id, expires := r.appRow(t, "k1")
		if id != old || !expires.After(at) {
			t.Fatalf("row %s expiring %s, want %s extended past %s", id, expires, old, at)
		}
		if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", old); n != 1 {
			t.Fatalf("%d deliveries of the row, want its one kept", n)
		}
		r.wantOneLiveRow(t, "k1", at)
	})
	t.Run("the send waits for the sweep's delete", func(t *testing.T) {
		r, at, old := expiringRig(t)
		r.clock.add(10*time.Minute - time.Second)
		swept, release := parkRace(t, func(h func()) { r.two.repo.afterDeleteApp = h }, r.sweep(r.two, at))
		sent := background(r.send(r.one, "k1", "New"))
		r.waitLock(t, r.one.pid, "the send", sent)
		release()
		wantNoErr(t, "sweep", waitDone(t, "sweep", swept))
		wantNoErr(t, "send", waitDone(t, "send", sent))
		id, _ := r.appRow(t, "k1")
		if id == old {
			t.Fatalf("row %s extended after the sweep deleted it", id)
		}
		if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", id); n != 1 {
			t.Fatalf("%d deliveries of the fresh row, want 1", n)
		}
		if n := r.appDeliveries(t); n != 1 {
			t.Fatalf("%d app deliveries, want the fresh row's alone", n)
		}
		r.wantOneLiveRow(t, "k1", at)
	})
}

// The sweep fences the lease row before it locks user rows, the order of the
// reminder pass (fence, then the user row): while it waits for a user row it
// already holds the lease row. The other order let a stale worker's sweep
// (user, then lease) and the live worker's reminder (lease, then user)
// deadlock.
func TestSweepFencesBeforeWaitingOnAUserRow(t *testing.T) {
	r, at, _ := expiringRig(t)
	r.clock.add(10 * time.Minute)
	ctx := context.Background()
	lease := notificationrepo.NewLease(r.db.Engine, r.two.txm)
	gen, ok, err := lease.Acquire(ctx, "w1", r.clock.Now())
	if err != nil || !ok {
		t.Fatalf("acquire: ok=%v err=%v", ok, err)
	}
	hold := appnotification.LeaseHold{Generation: gen, Fence: func(ctx context.Context) error {
		return lease.Fence(ctx, "w1", gen, r.clock.Now())
	}}
	held, err := r.db.Raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	if _, err := held.ExecContext(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", r.user.String()); err != nil {
		t.Fatal(err)
	}
	swept := background(func() error { return r.two.notify.SweepExpiredAppNotifications(ctx, at, hold) })
	r.waitLock(t, r.two.pid, "the sweep", swept)

	probe, err := r.db.Raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := probe.ExecContext(ctx, "SELECT 1 FROM notification_worker_lease WHERE id = 1 FOR UPDATE NOWAIT"); err == nil {
		t.Fatal("the lease row was free while the sweep waited for the user row: it locked the user before fencing")
	}
	_ = probe.Rollback()

	if err := held.Commit(); err != nil {
		t.Fatal(err)
	}
	wantNoErr(t, "sweep", waitDone(t, "sweep", swept))
	if n := r.appRows(t); n != 0 {
		t.Fatalf("%d app rows, want the expired one deleted", n)
	}
}

// Both run at T, when the stored row has expired for both.
func TestSweepAndSendOfAnExpiredId_BothOrders(t *testing.T) {
	t.Run("send first", func(t *testing.T) {
		r, at, old := expiringRig(t)
		r.clock.add(10 * time.Minute)
		sent, release := parkRace(t, func(h func()) { r.one.repo.afterInsertApp = h }, r.send(r.one, "k1", "New"))
		swept := background(r.sweep(r.two, at))
		r.waitLock(t, r.two.pid, "the sweep", swept)
		if !listedID(r.two.repo.expiredListed(), old) {
			t.Fatal("the sweep did not list the old row")
		}
		release()
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantNoErr(t, "sweep", waitDone(t, "sweep", swept))
		id, _ := r.appRow(t, "k1")
		if id == old {
			t.Fatalf("row %s, want the send's fresh row", id)
		}
		if n := r.appDeliveries(t); n != 1 {
			t.Fatalf("%d app deliveries, want the fresh row's alone", n)
		}
		r.wantOneLiveRow(t, "k1", at)
	})
	t.Run("sweep first", func(t *testing.T) {
		r, at, old := expiringRig(t)
		r.clock.add(10 * time.Minute)
		swept, release := parkRace(t, func(h func()) { r.two.repo.afterDeleteApp = h }, r.sweep(r.two, at))
		sent := background(r.send(r.one, "k1", "New"))
		r.waitLock(t, r.one.pid, "the send", sent)
		release()
		wantNoErr(t, "sweep", waitDone(t, "sweep", swept))
		wantNoErr(t, "send", waitDone(t, "send", sent))
		id, _ := r.appRow(t, "k1")
		if id == old {
			t.Fatalf("row %s, want a fresh row", id)
		}
		if n := r.appDeliveries(t); n != 1 {
			t.Fatalf("%d app deliveries, want the fresh row's alone", n)
		}
		r.wantOneLiveRow(t, "k1", at)
	})
}

func wantNotificationNotFound(t *testing.T, label string, err error) {
	t.Helper()
	var ve *errs.ValidationError
	if !errors.As(err, &ve) || ve.MsgCode != errs.CodeNotificationNotFound {
		t.Fatalf("%s: %v, want the notification's not found", label, err)
	}
}

// sentRow sends key and answers the stored row's id.
func (r *notifyRaceRig) sentRow(t *testing.T, key, text string) string {
	t.Helper()
	wantNoErr(t, "send", r.send(r.one, key, text)())
	id, _ := r.appRow(t, key)
	return id
}

func (r *notifyRaceRig) rowState(t *testing.T, id string) (state, text string) {
	t.Helper()
	if err := r.db.Raw.QueryRow(`SELECT state, app_text FROM notifications WHERE id = $1`, id).Scan(&state, &text); err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	return state, text
}

func TestDismissTakesTheUserLockBeforeTheNotificationLock(t *testing.T) {
	r := newNotifyRaceRig(t)
	id := r.sentRow(t, "k1", "Hello")
	ctx := context.Background()
	held, err := r.db.Raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	if _, err := held.ExecContext(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", r.user.String()); err != nil {
		t.Fatal(err)
	}
	dismissed := background(r.dismiss(r.one, id))
	r.waitLock(t, r.one.pid, "the dismissal", dismissed)

	probe, err := r.db.Raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := probe.ExecContext(ctx, "SELECT 1 FROM notifications WHERE id = $1 FOR UPDATE NOWAIT", id); err != nil {
		t.Fatalf("the notification row was locked while the dismissal waited for the user row: %v", err)
	}
	_ = probe.Rollback()

	if err := held.Commit(); err != nil {
		t.Fatal(err)
	}
	wantNoErr(t, "dismissal", waitDone(t, "dismissal", dismissed))
	if state, _ := r.rowState(t, id); state != string(model.NotificationDismissed) {
		t.Fatalf("state %s, want dismissed", state)
	}
}

func TestDismissAndClear_BothOrders(t *testing.T) {
	t.Run("dismissal first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		id := r.sentRow(t, "k1", "Hello")
		dismissed, release := parkRace(t, func(h func()) { r.one.repo.afterDismiss = h }, r.dismiss(r.one, id))
		cleared := background(r.clearKey(r.two, "k1"))
		r.waitLock(t, r.two.pid, "the clear", cleared)
		release()
		wantNoErr(t, "dismissal", waitDone(t, "dismissal", dismissed))
		wantNoErr(t, "clear", waitDone(t, "clear", cleared))
		r.wantNothingStored(t)
	})
	t.Run("clear first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		id := r.sentRow(t, "k1", "Hello")
		cleared, release := parkRace(t, func(h func()) { r.two.repo.afterDeleteApp = h }, r.clearKey(r.two, "k1"))
		dismissed := background(r.dismiss(r.one, id))
		r.waitLock(t, r.one.pid, "the dismissal", dismissed)
		release()
		wantNoErr(t, "clear", waitDone(t, "clear", cleared))
		wantNotificationNotFound(t, "dismissal", waitDone(t, "dismissal", dismissed))
		r.wantNothingStored(t)
	})
}

func TestDismissAndInvalidation_BothOrders(t *testing.T) {
	t.Run("uninstall first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		id := r.sentRow(t, "k1", "Hello")
		uninstalled, release := parkRace(t, func(h func()) { r.two.cleanup.afterDeleteForClient = h }, r.uninstall(r.two))
		dismissed := background(r.dismiss(r.one, id))
		r.waitLock(t, r.one.pid, "the dismissal", dismissed)
		release()
		wantNoErr(t, "uninstall", waitDone(t, "uninstall", uninstalled))
		wantNotificationNotFound(t, "dismissal", waitDone(t, "dismissal", dismissed))
		r.wantNothingStored(t)
	})
	t.Run("dismissal first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		id := r.sentRow(t, "k1", "Hello")
		dismissed, release := parkRace(t, func(h func()) { r.one.repo.afterDismiss = h }, r.dismiss(r.one, id))
		uninstalled := background(r.uninstall(r.two))
		r.waitLock(t, r.two.pid, "the uninstall", uninstalled)
		release()
		wantNoErr(t, "dismissal", waitDone(t, "dismissal", dismissed))
		wantNoErr(t, "uninstall", waitDone(t, "uninstall", uninstalled))
		r.wantNothingStored(t)
	})
}

// A send that read the row as active must not write onto it after a
// dismissal committed: the dismissal serializes with the send on the user row.
func TestSendAfterDismissalInFlightChangesNothing(t *testing.T) {
	wantDismissedAs := func(t *testing.T, r *notifyRaceRig, id, text string, deliveries int) {
		t.Helper()
		if state, got := r.rowState(t, id); state != string(model.NotificationDismissed) || got != text {
			t.Fatalf("row %s %q, want dismissed with %q", state, got, text)
		}
		if n := r.appRows(t); n != 1 {
			t.Fatalf("%d app rows, want the dismissed one", n)
		}
		if n := r.appDeliveries(t); n != deliveries {
			t.Fatalf("%d app deliveries, want %d", n, deliveries)
		}
	}
	t.Run("dismissal first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		id := r.sentRow(t, "k1", "Old")
		deliveries := r.appDeliveries(t)
		dismissed, release := parkRace(t, func(h func()) { r.one.facts.afterLockForDismiss = h }, r.dismiss(r.one, id))
		sent := background(r.send(r.two, "k1", "New"))
		r.waitLock(t, r.two.pid, "the send", sent)
		release()
		wantNoErr(t, "dismissal", waitDone(t, "dismissal", dismissed))
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantDismissedAs(t, r, id, "Old", deliveries)
	})
	t.Run("send first", func(t *testing.T) {
		r := newNotifyRaceRig(t)
		id := r.sentRow(t, "k1", "Old")
		deliveries := r.appDeliveries(t)
		sent, release := parkRace(t, func(h func()) { r.two.facts.afterLockForNotify = h }, r.send(r.two, "k1", "New"))
		dismissed := background(r.dismiss(r.one, id))
		r.waitLock(t, r.one.pid, "the dismissal", dismissed)
		release()
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantNoErr(t, "dismissal", waitDone(t, "dismissal", dismissed))
		wantDismissedAs(t, r, id, "New", deliveries)
		wantNoErr(t, "send after the dismissal", r.send(r.two, "k1", "Newer")())
		wantDismissedAs(t, r, id, "New", deliveries)
	})
}

// evictionRig stores twenty active rows of Notes, the oldest one second
// earlier with the text "Evicted"; only that row's delivery is still due, so a
// dispatcher takes nothing else. It answers the oldest row's id.
func evictionRig(t *testing.T) (*notifyRaceRig, string) {
	t.Helper()
	r := newNotifyRaceRig(t)
	oldest := r.sentRow(t, "evicted", "Evicted")
	r.clock.add(time.Second)
	for i := range appnotification.AppNotificationsPerApp - 1 {
		wantNoErr(t, "send", r.send(r.one, fmt.Sprintf("k%d", i), "Kept")())
	}
	if _, err := r.db.Raw.Exec(`UPDATE notification_deliveries SET status = 'sent' WHERE notification_id <> $1`, oldest); err != nil {
		t.Fatal(err)
	}
	r.clock.add(time.Second)
	return r, oldest
}

func (r *notifyRaceRig) sentTexts(s *raceSide, part string) int {
	n := 0
	for _, m := range s.tg.Sent() {
		if strings.Contains(m.Text, part) {
			n++
		}
	}
	return n
}

// wantEvicted: the cap holds, the oldest row and its delivery are gone and
// the new row is stored.
func (r *notifyRaceRig) wantEvicted(t *testing.T, oldest string) {
	t.Helper()
	if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND kind = 'app' AND state = 'active'", r.user); n != appnotification.AppNotificationsPerApp {
		t.Fatalf("%d active app rows, want %d", n, appnotification.AppNotificationsPerApp)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE id = ?", oldest); n != 0 {
		t.Fatal("the oldest row was not evicted")
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", oldest); n != 0 {
		t.Fatalf("%d deliveries of the evicted row left", n)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id NOT IN (SELECT id FROM notifications)"); n != 0 {
		t.Fatalf("%d orphan deliveries", n)
	}
	r.appRow(t, "fresh")
}

func TestEvictionAndDispatch_BothOrders(t *testing.T) {
	// A claim that committed before the eviction is a message on its way: it is
	// sent once, and nothing sends the evicted row again.
	t.Run("the dispatcher holds the delivery first", func(t *testing.T) {
		r, oldest := evictionRig(t)
		dispatched, releaseClaim := parkRace(t, func(h func()) { r.two.repo.afterClaim = h }, r.dispatch(r.two))
		sent := background(r.send(r.one, "fresh", "Fresh"))
		r.waitLock(t, r.one.pid, "the evicting send", sent)
		inSender, releaseSender := make(chan struct{}), make(chan struct{})
		t.Cleanup(func() {
			select {
			case <-releaseSender:
			default:
				close(releaseSender)
			}
		})
		r.two.tg.inSender = func() {
			close(inSender)
			<-releaseSender
		}
		releaseClaim()
		select {
		case <-inSender:
		case <-time.After(10 * time.Second):
			t.Fatal("the dispatcher never reached the sender")
		}
		wantNoErr(t, "send", waitDone(t, "send", sent))
		r.wantEvicted(t, oldest)
		close(releaseSender)
		wantNoErr(t, "dispatch", waitDone(t, "dispatch", dispatched))
		r.clock.add(2 * time.Minute)
		wantNoErr(t, "next dispatch", r.dispatch(r.two)())
		if n := r.sentTexts(r.two, "Evicted"); n != 1 {
			t.Fatalf("the evicted row was sent %d times, want once", n)
		}
		r.wantEvicted(t, oldest)
	})
	t.Run("the eviction holds the delivery first", func(t *testing.T) {
		r, oldest := evictionRig(t)
		sent, release := parkRace(t, func(h func()) { r.one.repo.afterDeleteApp = h }, r.send(r.one, "fresh", "Fresh"))
		dispatched := background(r.dispatch(r.two))
		r.waitLock(t, r.two.pid, "the dispatcher's claim", dispatched)
		release()
		wantNoErr(t, "send", waitDone(t, "send", sent))
		wantNoErr(t, "dispatch", waitDone(t, "dispatch", dispatched))
		r.clock.add(2 * time.Minute)
		wantNoErr(t, "next dispatch", r.dispatch(r.two)())
		if n := r.sentTexts(r.two, "Evicted"); n != 0 {
			t.Fatalf("the evicted row was sent %d times after the eviction", n)
		}
		r.wantEvicted(t, oldest)
	})
}

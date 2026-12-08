package notification_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const unhandledWarning = "notification kind not handled"

// plantApp seeds an app notification (a kind this build has no handler for)
// activated at the given time, with one pending delivery to dest due then.
func plantApp(e *harness, client, approval, key string, activated time.Time, dest vo.Id, provider string) vo.Id {
	e.t.Helper()
	id := vo.NewId()
	at := activated.UTC()
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, client_id, approval_id, app_notification_id, app_text, expires_at, first_seen_at, activated_at, updated_at)
		VALUES (?, ?, 'app', 'active', ?, ?, ?, 'Hello', ?, ?, ?, ?)`), id.String(), e.user.String(), client, approval, key, at.AddDate(0, 0, 7), at, at, at); err != nil {
		e.t.Fatal(err)
	}
	if err := e.repo.InsertDelivery(e.ctx, model.Delivery{NotificationID: id, DestinationID: dest, Provider: provider, Status: model.DeliveryPending, NextAttemptAt: at}); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// installApp approves an app for the user, so app notifications can be planted.
func installApp(e *harness) (client, approval string) {
	client = e.f.OAuthClient(fixture.OAuthClient{OwnerUserID: e.user.String()})
	approval = vo.NewId().String()
	e.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: e.user.String(), ClientID: client, Origin: "https://app.example", Access: "read", Notifications: true, ApprovalID: approval})
	return client, approval
}

func appRowText(h *harness, id vo.Id) string {
	h.t.Helper()
	cols := []string{"id", "user_id", "kind", "state", "account_id", "payment_kind", "payment_id", "due_at_key", "payment_date", "amount", "needed",
		"first_seen_at", "activated_at", "resolved_at", "updated_at", "client_id", "approval_id", "app_notification_id", "app_text", "app_path", "expires_at"}
	vals := make([]sql.NullString, len(cols))
	dest := make([]any, len(cols))
	for i := range vals {
		dest[i] = &vals[i]
	}
	if err := h.db.Raw.QueryRowContext(h.ctx, h.db.Rebind("SELECT "+strings.Join(cols, ", ")+" FROM notifications WHERE id = ?"), id.String()).Scan(dest...); err != nil {
		h.t.Fatal(err)
	}
	var b strings.Builder
	for i, c := range cols {
		v := "NULL"
		if vals[i].Valid {
			v = vals[i].String
		}
		b.WriteString(c + "=" + v + "\n")
	}
	return b.String()
}

func (r hookedRepo) Get(ctx context.Context, id vo.Id) (*model.Notification, error) {
	if r.e.getGone {
		return nil, errs.NewNotFound("Notification not found")
	}
	return r.Repository.Get(ctx, id)
}

// The notification of a row held for a failing push service can be gone by
// the time of the hold (deleted after the due list was read): the hold
// tolerates it.
func TestDispatch_ServiceHoldOfAVanishedNotification(t *testing.T) {
	first, second := "https://one.push.example/a", "https://one.push.example/b"
	e, sender, n, _, b := pushBatch(t, first, second, map[string]error{first: notification.ErrSendTemporary})
	before := e.deliveryTo(n, b.ID)
	sender.onSend = func() { e.getGone = true }

	e.clock.t = e.at(2026, 12, 5, 10, 6)
	if err := e.svc.DispatchOnce(e.ctx, model.ProviderWebPush, e.at(2026, 12, 5, 10, 6), e.lease()); err != nil {
		t.Fatalf("dispatch = %v", err)
	}
	e.getGone = false
	if sender.attempts() != 1 {
		t.Fatalf("attempts = %d, want 1", sender.attempts())
	}
	d := e.deliveryTo(n, b.ID)
	if d.Status != model.DeliveryPending || d.Attempts != 0 || !d.NextAttemptAt.After(before.NextAttemptAt) {
		t.Fatalf("held delivery = %+v, want pending and moved from %s", d, before.NextAttemptAt)
	}
}

func TestReconcile_LeavesAnotherKindAlone(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	link := h.link()
	client, approval := installApp(h)
	app := plantApp(h, client, approval, "k1", h.at(2026, 12, 5, 9, 0), link.ID, model.ProviderTelegram)
	before := appRowText(h, app)
	h.shortOfRent()

	h.reconcile(h.at(2026, 12, 5, 10, 0))
	h.reconcile(h.at(2026, 12, 5, 10, 5))

	n := h.state(model.NotificationActive)
	if ds := h.deliveries(n.ID); len(ds) != 1 {
		t.Fatalf("low balance deliveries = %+v", ds)
	}
	if got := appRowText(h, app); got != before {
		t.Fatalf("app row changed:\n%s\nwant\n%s", got, before)
	}
	if ds := h.deliveries(app); len(ds) != 1 {
		t.Fatalf("app deliveries = %+v, want only the planted one", ds)
	}
}

func TestUsersToReconcile_IgnoresAnotherKind(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	link := h.link()
	client, approval := installApp(h)
	plantApp(h, client, approval, "k1", h.at(2026, 12, 5, 9, 0), link.ID, model.ProviderTelegram)

	users, err := h.svc.UsersToReconcile(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 0 {
		t.Fatalf("users = %v, want none", users)
	}
}

func TestList_LeavesOutAnotherKind(t *testing.T) {
	e := newListEnv(t)
	link := e.link()
	client, approval := installApp(e.harness)
	plantApp(e.harness, client, approval, "k1", e.at(2026, 12, 5, 9, 0), link.ID, model.ProviderTelegram)
	e.shortOfRent()
	n := e.promote()

	items := e.list()
	if len(items) != 1 || items[0].Id != n.ID.String() {
		t.Fatalf("items = %+v, want only the warning %s", items, n.ID)
	}
}

func TestDismiss_IsCommonAcrossKinds(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.svc = notification.NewService(notification.Deps{
		Repo: h.repo, Destinations: h.tg.r, Users: h.users, Clock: fixedClock{}, TelegramAvailable: true,
		Tx: h.db.TX, Accounts: h.facts, Transactions: h.facts, Recurring: h.facts,
		TelegramClient: telegram.NewFake(telegram.Bot{ID: testBotID, Username: "econumo_test_bot"}), Apps: &fakeApps{},
	})
	h.svc.RemoveKindHandlerForTest(model.NotificationKindApp)
	session := vo.NewId()
	h.users.sessions[session] = h.user
	link := h.link()
	client, approval := installApp(h)
	app := plantApp(h, client, approval, "k1", h.at(2026, 12, 5, 9, 0), link.ID, model.ProviderTelegram)
	before := appRowText(h, app)

	if _, err := h.svc.Dismiss(h.ctx, h.user, session, model.DismissNotificationRequest{Id: app.String()}); err != nil {
		t.Fatal(err)
	}
	n, err := h.repo.Get(h.ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	if n.State != model.NotificationDismissed {
		t.Fatalf("state = %s", n.State)
	}
	dismissed := appRowText(h, app)
	if rowWithout(dismissed) != rowWithout(before) {
		t.Fatalf("dismissal wrote more than the state and its time:\n%s\nwant\n%s", dismissed, before)
	}
	if _, err := h.svc.Dismiss(h.ctx, h.user, session, model.DismissNotificationRequest{Id: app.String()}); err != nil {
		t.Fatal(err)
	}
	if got := appRowText(h, app); got != dismissed {
		t.Fatalf("second dismissal changed the row:\n%s\nwant\n%s", got, dismissed)
	}

	otherID := vo.NewId().String()
	other := vo.MustParseId(h.f.User(fixture.User{ID: otherID, Email: otherID + "@example.test"}))
	_, err = h.svc.Dismiss(h.ctx, other, session, model.DismissNotificationRequest{Id: app.String()})
	requireCode(t, err, errs.CodeNotificationNotFound)
}

func TestDispatch_UnhandledKindIsHeldThenSkipped(t *testing.T) {
	e := newDispatchEnv(t)
	e.svc.RemoveKindHandlerForTest(model.NotificationKindApp)
	logs := captureWarnings(t)
	link := e.link()
	client, approval := installApp(e.harness)
	start := e.at(2026, 12, 5, 10, 0)
	app := plantApp(e.harness, client, approval, "k1", start, link.ID, model.ProviderTelegram)
	before := e.delivery(app)

	check := func(at time.Time, status model.DeliveryStatus, next time.Time, kind string, warnings int) {
		t.Helper()
		e.dispatch(at)
		d := e.delivery(app)
		if e.client.attempts() != 0 || d.Status != status || !d.NextAttemptAt.Equal(next) || d.Attempts != 0 || d.ErrorKind != kind || d.ClaimUntil != nil || d.SentAt != nil {
			t.Fatalf("at %s: attempts=%d delivery=%+v, want %s next %s kind %q", at, e.client.attempts(), d, status, next, kind)
		}
		if got := countMessage(logs.warnings(), unhandledWarning); got != warnings {
			t.Fatalf("at %s: warnings = %d, want %d", at, got, warnings)
		}
	}
	check(start.Add(6*time.Minute), model.DeliveryPending, start.Add(21*time.Minute), before.ErrorKind, 1)
	check(start.Add(7*time.Minute), model.DeliveryPending, start.Add(21*time.Minute), before.ErrorKind, 1)
	check(start.Add(21*time.Minute), model.DeliveryPending, start.Add(36*time.Minute), before.ErrorKind, 2)
	check(start.Add(24*time.Hour), model.DeliverySkipped, start.Add(36*time.Minute), "kind", 3)
	check(start.Add(25*time.Hour), model.DeliverySkipped, start.Add(36*time.Minute), "kind", 3)
}

func TestDispatch_DismissedUnhandledKindIsSkippedAsDismissed(t *testing.T) {
	e := newDispatchEnv(t)
	e.svc.RemoveKindHandlerForTest(model.NotificationKindApp)
	logs := captureWarnings(t)
	link := e.link()
	client, approval := installApp(e.harness)
	start := e.at(2026, 12, 5, 10, 0)
	app := plantApp(e.harness, client, approval, "k1", start, link.ID, model.ProviderTelegram)
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind(`UPDATE notifications SET state = 'dismissed' WHERE id = ?`), app.String()); err != nil {
		t.Fatal(err)
	}
	e.dispatch(start.Add(6 * time.Minute))
	if d := e.delivery(app); d.Status != model.DeliverySkipped || d.ErrorKind != "dismissed" || countMessage(logs.warnings(), unhandledWarning) != 0 {
		t.Fatalf("delivery = %+v warnings = %v", d, logs.warnings())
	}
}

func TestDispatch_UnhandledKindBehindAnUnwrittenOutcomeIsHeld(t *testing.T) {
	e := newDispatchEnv(t)
	e.svc.RemoveKindHandlerForTest(model.NotificationKindApp)
	n, _, link := e.promoted()
	logs := captureWarnings(t)
	e.finishErr[link.ID] = errors.New("write keeps failing")
	at := e.at(2026, 12, 5, 10, 6)
	e.dispatch(at)
	if d := e.delivery(n.ID); e.client.attempts() != 1 || d.Status != model.DeliverySending {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
	client, approval := installApp(e.harness)
	app := plantApp(e.harness, client, approval, "k1", at, link.ID, model.ProviderTelegram)
	before := e.delivery(app)

	e.dispatch(at.Add(time.Minute))
	d := e.delivery(app)
	if e.client.attempts() != 1 || d.Status != model.DeliveryPending || !d.NextAttemptAt.Equal(at.Add(16*time.Minute)) || d.Attempts != 0 || d.ErrorKind != before.ErrorKind {
		t.Fatalf("parked delivery = %+v", d)
	}
	if got := countMessage(logs.warnings(), unhandledWarning); got != 1 {
		t.Fatalf("warnings = %d, want 1", got)
	}
	e.dispatch(at.Add(24 * time.Hour))
	if d := e.delivery(app); e.client.attempts() != 1 || d.Status != model.DeliverySkipped || d.ErrorKind != "kind" || d.Attempts != 0 {
		t.Fatalf("delivery past its lifetime = %+v", d)
	}
}

func TestDispatch_UnhandledKindDoesNotStarveLowBalance(t *testing.T) {
	e := newDispatchEnv(t)
	e.svc.RemoveKindHandlerForTest(model.NotificationKindApp)
	n, _, link := e.promoted()
	logs := captureWarnings(t)
	client, approval := installApp(e.harness)
	start := e.at(2026, 12, 5, 10, 0)
	var apps []vo.Id
	for i := range 60 {
		apps = append(apps, plantApp(e.harness, client, approval, fmt.Sprintf("k%d", i+1), start, link.ID, model.ProviderTelegram))
	}
	at := start.Add(6 * time.Minute)
	e.dispatch(at)
	if e.client.attempts() != 0 {
		t.Fatalf("attempts after the first batch = %d, want 0", e.client.attempts())
	}
	e.dispatch(at)
	if d := e.delivery(n.ID); e.client.attempts() != 1 || d.Status != model.DeliverySent {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
	for _, id := range apps {
		if d := e.delivery(id); d.Status != model.DeliveryPending || !d.NextAttemptAt.Equal(at.Add(15*time.Minute)) || d.Attempts != 0 {
			t.Fatalf("app delivery = %+v", d)
		}
	}
	if got := countMessage(logs.warnings(), unhandledWarning); got != 1 {
		t.Fatalf("warnings = %d, want 1", got)
	}
}

// projectionReads counts the reads a low-balance projection starts with.
type projectionReads struct{ n atomic.Int32 }

type countingUsers struct {
	notification.UserFacts
	reads *projectionReads
}

func (c countingUsers) IsActive(ctx context.Context, userID vo.Id) (bool, error) {
	c.reads.n.Add(1)
	return c.UserFacts.IsActive(ctx, userID)
}

func (c countingUsers) NotifySettings(ctx context.Context, userID vo.Id) (model.NotifySettings, error) {
	c.reads.n.Add(1)
	return c.UserFacts.NotifySettings(ctx, userID)
}

func (c countingUsers) Location(ctx context.Context, userID vo.Id) (*time.Location, error) {
	c.reads.n.Add(1)
	return c.UserFacts.Location(ctx, userID)
}

type countingAccounts struct {
	notification.AccountFacts
	reads *projectionReads
}

func (c countingAccounts) WatchedAccounts(ctx context.Context, userID vo.Id) ([]notification.WatchedAccount, error) {
	c.reads.n.Add(1)
	return c.AccountFacts.WatchedAccounts(ctx, userID)
}

// The snapshot read before the claim stops at a kind with no handler: an app
// row's empty account never reaches the low-balance projection.
func TestDispatch_UnhandledKindReadsNoProjection(t *testing.T) {
	e := newDispatchEnv(t)
	reads := &projectionReads{}
	e.svc = notification.NewService(notification.Deps{
		Repo: hookedRepo{Repository: e.repo, e: e}, Destinations: e.tg.r, Users: countingUsers{UserFacts: e.users, reads: reads}, Clock: e.clock, TelegramAvailable: true,
		Tx: e.db.TX, Accounts: countingAccounts{AccountFacts: e.names, reads: reads}, Transactions: e.names, Recurring: e.names,
		TelegramClient: e.client, AppURL: "https://user:secret@econumo.example/app?x=1",
	})
	e.svc.SetBot(telegram.Bot{ID: testBotID, Username: "econumo_test_bot"})
	e.svc.RemoveKindHandlerForTest(model.NotificationKindApp)
	captureWarnings(t)
	link := e.link()
	client, approval := installApp(e.harness)
	start := e.at(2026, 12, 5, 10, 0)
	app := plantApp(e.harness, client, approval, "k1", start, link.ID, model.ProviderTelegram)

	at := start.Add(6 * time.Minute)
	e.clock.t = at
	if err := e.svc.DispatchOnce(e.ctx, model.ProviderTelegram, at, e.lease()); err != nil {
		t.Fatal(err)
	}
	if d := e.delivery(app); d.Status != model.DeliveryPending || !d.NextAttemptAt.Equal(at.Add(15*time.Minute)) {
		t.Fatalf("delivery = %+v, want held until %s", d, at.Add(15*time.Minute))
	}
	if got := reads.n.Load(); got != 0 {
		t.Fatalf("projection reads = %d, want 0", got)
	}
}

func TestDispatch_KindHandlerWithNoVerdictSendsNothing(t *testing.T) {
	e := newDispatchEnv(t)
	e.svc.HandleKindWithNoVerdictForTest("app")
	link := e.link()
	client, approval := installApp(e.harness)
	start := e.at(2026, 12, 5, 10, 0)
	app := plantApp(e.harness, client, approval, "k1", start, link.ID, model.ProviderTelegram)

	at := start.Add(6 * time.Minute)
	e.dispatch(at)
	d := e.delivery(app)
	if e.client.attempts() != 0 || d.Status != model.DeliveryPending || d.ErrorKind != "prepare" ||
		d.Attempts != 1 || !d.NextAttemptAt.Equal(at.Add(time.Minute)) || d.SentAt != nil {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

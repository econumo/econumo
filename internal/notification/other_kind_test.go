package notification_test

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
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
	link := h.link()
	client, approval := installApp(h)
	app := plantApp(h, client, approval, "k1", h.at(2026, 12, 5, 9, 0), link.ID, model.ProviderTelegram)

	if _, err := h.svc.Dismiss(h.ctx, h.user, model.DismissNotificationRequest{Id: app.String()}); err != nil {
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
	if _, err := h.svc.Dismiss(h.ctx, h.user, model.DismissNotificationRequest{Id: app.String()}); err != nil {
		t.Fatal(err)
	}
	if got := appRowText(h, app); got != dismissed {
		t.Fatalf("second dismissal changed the row:\n%s\nwant\n%s", got, dismissed)
	}

	otherID := vo.NewId().String()
	other := vo.MustParseId(h.f.User(fixture.User{ID: otherID, Email: otherID + "@example.test"}))
	_, err = h.svc.Dismiss(h.ctx, other, model.DismissNotificationRequest{Id: app.String()})
	requireCode(t, err, errs.CodeNotificationNotFound)
}

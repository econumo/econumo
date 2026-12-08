package repo_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// plantApp seeds an active app notification of the env's user, first seen a
// year before t0, with one pending delivery.
func plantApp(t *testing.T, e env) vo.Id {
	t.Helper()
	return plantAppFor(t, e, e.userID)
}

func plantAppFor(t *testing.T, e env, user vo.Id) vo.Id {
	t.Helper()
	client := e.f.OAuthClient(fixture.OAuthClient{OwnerUserID: user.String()})
	approval := vo.NewId().String()
	e.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: user.String(), ClientID: client, Origin: "https://app.example", Access: "read", Notifications: true, ApprovalID: approval})
	id := vo.MustParseId(e.f.AppNotification(fixture.AppNotification{UserID: user.String(), ClientID: client, ApprovalID: approval, FirstSeenAt: t0.AddDate(-1, 0, 0)}))
	mustNoErr(t, e.repo.InsertDelivery(context.Background(), e.delivery(id, model.DeliveryPending)))
	return id
}

func rowText(t *testing.T, e env, id vo.Id) string {
	t.Helper()
	cols := []string{"id", "user_id", "kind", "state", "account_id", "payment_kind", "payment_id", "due_at_key", "payment_date", "amount", "needed",
		"first_seen_at", "activated_at", "resolved_at", "updated_at", "client_id", "approval_id", "app_notification_id", "app_text", "app_path", "expires_at"}
	vals := make([]sql.NullString, len(cols))
	dest := make([]any, len(cols))
	for i := range vals {
		dest[i] = &vals[i]
	}
	if err := e.db.Raw.QueryRowContext(context.Background(),
		e.db.Rebind("SELECT "+strings.Join(cols, ", ")+" FROM notifications WHERE id = ?"), id.String()).Scan(dest...); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i, c := range cols {
		b.WriteString(c + "=")
		if vals[i].Valid {
			b.WriteString(vals[i].String)
		} else {
			b.WriteString("NULL")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestRepo_GetReadsAnotherKindsCommonFields(t *testing.T) {
	e := newEnv(t)
	app := plantApp(t, e)
	n, err := e.repo.Get(context.Background(), app)
	mustNoErr(t, err)
	if n.Kind != "app" || n.State != model.NotificationActive || !n.UserID.Equal(e.userID) || !n.ID.Equal(app) || n.ActivatedAt == nil {
		t.Fatalf("common fields: %+v", n)
	}
	if !n.AccountID.IsZero() || !n.PaymentID.IsZero() || n.PaymentKind != "" || n.Amount != nil {
		t.Fatalf("an app row carries low balance facts: %+v", n)
	}
}

func TestRepo_LowBalanceRowWithClearedFactsHydrates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.notification(model.NotificationResolved, model.PaymentKindTransaction, vo.NewId(), "")
	n.PaymentDate, n.Amount, n.Needed = nil, nil, nil
	mustNoErr(t, e.repo.InsertLowBalance(ctx, n))

	got, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	listed, err := e.repo.ListLowBalance(ctx, e.userID)
	mustNoErr(t, err)
	if len(listed) != 1 {
		t.Fatalf("listed = %d, want 1", len(listed))
	}
	for _, r := range []*model.Notification{got, listed[0]} {
		if r.PaymentDate != nil || r.Amount != nil || r.Needed != nil || !r.AccountID.Equal(e.account) || !r.PaymentID.Equal(n.PaymentID) {
			t.Fatalf("cleared row: %+v", r)
		}
	}
}

func TestRepo_LowBalanceReadsLeaveOutAnotherKind(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	lb := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, lb))
	plantApp(t, e)
	otherID := vo.NewId().String()
	other := vo.MustParseId(e.f.User(fixture.User{ID: otherID, Email: otherID + "@example.test"}))
	plantAppFor(t, e, other)

	all, err := e.repo.ListLowBalance(ctx, e.userID)
	mustNoErr(t, err)
	active, err := e.repo.ListLowBalance(ctx, e.userID, model.NotificationActive)
	mustNoErr(t, err)
	for name, rows := range map[string][]*model.Notification{"all": all, "active": active} {
		if len(rows) != 1 || !rows[0].ID.Equal(lb.ID) {
			t.Fatalf("%s = %+v, want only the low balance row", name, rows)
		}
	}

	users, err := e.repo.UsersWithOpenLowBalance(ctx)
	mustNoErr(t, err)
	if len(users) != 1 || !users[0].Equal(e.userID) {
		t.Fatalf("users = %v, want only %s", users, e.userID)
	}
}

// The CHECK alone already keeps app rows out of these predicates; this pins it against a later relaxation.
func TestRepo_PurgeAndRekeyLeaveAnotherKind(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	app := plantApp(t, e)
	stale := e.notification(model.NotificationCandidate, model.PaymentKindTransaction, e.transaction(t), "")
	stale.FirstSeenAt = t0.Add(-25 * time.Hour)
	mustNoErr(t, e.repo.InsertLowBalance(ctx, stale))
	before := rowText(t, e, app)

	mustNoErr(t, e.repo.Purge(ctx, t0))
	newID := vo.NewId()
	mustNoErr(t, e.repo.RekeyLowBalance(ctx, newID, "2026-12-07", newID, t0))
	mustNoErr(t, e.repo.DeleteLowBalanceCandidate(ctx, app))

	if after := rowText(t, e, app); after != before {
		t.Fatalf("app row changed:\n%s\nwant\n%s", after, before)
	}
	if status, _, ok := e.deliveryState(t, app); !ok || status != string(model.DeliveryPending) {
		t.Fatalf("app delivery: %q found=%v", status, ok)
	}
	var nf *errs.NotFoundError
	if _, err := e.repo.Get(ctx, stale.ID); !errors.As(err, &nf) {
		t.Fatalf("stale candidate should be purged, got %v", err)
	}
}

func TestRepo_LowBalanceWritesRefuseAnotherKind(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	app := plantApp(t, e)
	before := rowText(t, e, app)

	n, err := e.repo.Get(ctx, app)
	mustNoErr(t, err)
	if err := e.repo.SaveLowBalance(ctx, n); !errors.Is(err, notification.ErrNotLowBalance) {
		t.Fatalf("SaveLowBalance(app row) = %v, want ErrNotLowBalance", err)
	}
	if got := rowText(t, e, app); got != before {
		t.Fatalf("app row changed:\n%s", got)
	}

	forged := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	forged.ID = app
	var nf *errs.NotFoundError
	if err := e.repo.SaveLowBalance(ctx, forged); !errors.As(err, &nf) {
		t.Fatalf("SaveLowBalance(forged) = %v, want NotFound", err)
	}
	if got := rowText(t, e, app); got != before {
		t.Fatalf("app row changed:\n%s", got)
	}

	other := &model.Notification{ID: vo.NewId(), UserID: e.userID, Kind: "app", State: model.NotificationActive, FirstSeenAt: t0, UpdatedAt: t0}
	if err := e.repo.InsertLowBalance(ctx, other); !errors.Is(err, notification.ErrNotLowBalance) {
		t.Fatalf("InsertLowBalance(app) = %v, want ErrNotLowBalance", err)
	}
}

func TestRepo_DismissAnyKind(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	at := t0.Add(time.Hour)

	app := plantApp(t, e)
	appBefore, err := e.repo.Get(ctx, app)
	mustNoErr(t, err)
	var text, expires string
	readApp := func() {
		t.Helper()
		var ex sql.NullString
		if err := e.db.Raw.QueryRowContext(ctx, e.db.Rebind("SELECT app_text, expires_at FROM notifications WHERE id = ?"), app.String()).Scan(&text, &ex); err != nil {
			t.Fatal(err)
		}
		expires = ex.String
	}
	readApp()
	textBefore, expiresBefore := text, expires
	mustNoErr(t, e.repo.Dismiss(ctx, app, at))
	got, err := e.repo.Get(ctx, app)
	mustNoErr(t, err)
	readApp()
	if got.State != model.NotificationDismissed || !got.UpdatedAt.Equal(at) || text != textBefore || expires != expiresBefore || !got.FirstSeenAt.Equal(appBefore.FirstSeenAt) {
		t.Fatalf("dismissed app row: %+v text=%q expires=%q", got, text, expires)
	}

	activated := t0
	lb := e.notification(model.NotificationActive, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")
	lb.ActivatedAt = &activated
	mustNoErr(t, e.repo.InsertLowBalance(ctx, lb))
	mustNoErr(t, e.repo.Dismiss(ctx, lb.ID, at))
	d, err := e.repo.Get(ctx, lb.ID)
	mustNoErr(t, err)
	if d.State != model.NotificationDismissed || !d.UpdatedAt.Equal(at) || !d.AccountID.Equal(lb.AccountID) || d.PaymentKind != lb.PaymentKind ||
		!d.PaymentID.Equal(lb.PaymentID) || d.DueAtKey != lb.DueAtKey || d.Amount.String() != lb.Amount.String() ||
		d.Needed.String() != lb.Needed.String() || d.ActivatedAt == nil || !d.ActivatedAt.Equal(activated) {
		t.Fatalf("dismissed low balance row: %+v", d)
	}

	var nf *errs.NotFoundError
	if err := e.repo.Dismiss(ctx, vo.NewId(), at); !errors.As(err, &nf) {
		t.Fatalf("Dismiss(unknown) = %v, want NotFound", err)
	}
}

func TestRepo_AppKeyIsOneTo200Characters(t *testing.T) {
	e := newEnv(t)
	client := e.f.OAuthClient(fixture.OAuthClient{OwnerUserID: e.userID.String()})
	approval := vo.NewId().String()
	e.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: e.userID.String(), ClientID: client, Origin: "https://app.example", Access: "read", Notifications: true, ApprovalID: approval})
	key := strings.Repeat("é", 200)
	id := vo.MustParseId(e.f.AppNotification(fixture.AppNotification{UserID: e.userID.String(), ClientID: client, ApprovalID: approval, Key: key}))
	if !strings.Contains(rowText(t, e, id), "app_notification_id="+key+"\n") {
		t.Fatal("a 200 character key was not stored whole")
	}
	for name, k := range map[string]string{"empty": "", "201 characters": strings.Repeat("é", 201)} {
		_, err := e.db.Raw.ExecContext(context.Background(), e.db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, client_id, approval_id, app_notification_id, app_text, expires_at, first_seen_at, activated_at, updated_at)
			VALUES (?, ?, 'app', 'active', ?, ?, ?, 'Hello', ?, ?, ?, ?)`), vo.NewId().String(), e.userID.String(), client, approval, k, t0.AddDate(0, 0, 7), t0, t0, t0)
		if err == nil {
			t.Errorf("an app key of %s was stored", name)
		}
	}
}

package repo_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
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

type appPair struct{ user, client, approval vo.Id }

// installedApp seeds a client and the user's approved install of it.
func installedApp(t *testing.T, e env, user vo.Id) appPair {
	t.Helper()
	client := e.f.OAuthClient(fixture.OAuthClient{OwnerUserID: user.String()})
	return installFor(t, e, user, vo.MustParseId(client))
}

func installFor(t *testing.T, e env, user, client vo.Id) appPair {
	t.Helper()
	approval := vo.NewId()
	e.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: user.String(), ClientID: client.String(), Origin: "https://app.example", Access: "read", Notifications: true, ApprovalID: approval.String()})
	return appPair{user: user, client: client, approval: approval}
}

func (e env) secondUser(t *testing.T) vo.Id {
	t.Helper()
	id := vo.NewId().String()
	return vo.MustParseId(e.f.User(fixture.User{ID: id, Email: id + "@example.test"}))
}

func seedApp(t *testing.T, e env, p appPair, n fixture.AppNotification) vo.Id {
	t.Helper()
	n.UserID, n.ClientID, n.ApprovalID = p.user.String(), p.client.String(), p.approval.String()
	return vo.MustParseId(e.f.AppNotification(n))
}

func (e env) appNotification(p appPair, key, text, path string) *model.Notification {
	activated := t0.Add(time.Minute)
	return &model.Notification{
		ID: vo.NewId(), UserID: p.user, Kind: model.NotificationKindApp, State: model.NotificationActive,
		FirstSeenAt: t0, ActivatedAt: &activated, UpdatedAt: t0,
		App: &model.AppNotificationFacts{ClientID: p.client, ApprovalID: p.approval, Key: key, Text: text, Path: path, ExpiresAt: t0.AddDate(0, 0, 7)},
	}
}

func countRows(t *testing.T, e env, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.db.Raw.QueryRowContext(context.Background(), e.db.Rebind(query), args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func noOrphanDeliveries(t *testing.T, e env) {
	t.Helper()
	if n := countRows(t, e, "SELECT COUNT(*) FROM notification_deliveries d WHERE NOT EXISTS (SELECT 1 FROM notifications n WHERE n.id = d.notification_id)"); n != 0 {
		t.Fatalf("%d deliveries reference a missing notification", n)
	}
}

func deliveriesOf(t *testing.T, e env, id vo.Id) int {
	t.Helper()
	return countRows(t, e, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", id.String())
}

func exists(t *testing.T, e env, id vo.Id) bool {
	t.Helper()
	return countRows(t, e, "SELECT COUNT(*) FROM notifications WHERE id = ?", id.String()) == 1
}

func ids(ns []model.Notification) []vo.Id {
	out := make([]vo.Id, len(ns))
	for i, n := range ns {
		out[i] = n.ID
	}
	return out
}

func sameIDs(got, want []vo.Id) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !got[i].Equal(want[i]) {
			return false
		}
	}
	return true
}

func TestAppRows_RoundTrip(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := installedApp(t, e, e.userID)
	for _, path := range []string{"/bills/7", ""} {
		n := e.appNotification(p, "rent"+path, "Rent is due", path)
		mustNoErr(t, e.repo.InsertApp(ctx, n))
		byKey, err := e.repo.GetApp(ctx, p.user, p.client, n.App.Key)
		mustNoErr(t, err)
		byID, err := e.repo.Get(ctx, n.ID)
		mustNoErr(t, err)
		for _, got := range []*model.Notification{byKey, byID} {
			if !got.ID.Equal(n.ID) || got.Kind != model.NotificationKindApp || got.State != model.NotificationActive || !got.UserID.Equal(p.user) ||
				!got.FirstSeenAt.Equal(n.FirstSeenAt) || got.ActivatedAt == nil || !got.ActivatedAt.Equal(*n.ActivatedAt) || !got.UpdatedAt.Equal(n.UpdatedAt) {
				t.Fatalf("common fields: %+v", got)
			}
			if got.App == nil || !got.App.ClientID.Equal(p.client) || !got.App.ApprovalID.Equal(p.approval) || got.App.Key != n.App.Key ||
				got.App.Text != "Rent is due" || got.App.Path != path || !got.App.ExpiresAt.Equal(n.App.ExpiresAt) {
				t.Fatalf("app facts: %+v", got.App)
			}
		}
		if path == "" && !strings.Contains(rowText(t, e, n.ID), "app_path=NULL\n") {
			t.Fatal("an empty path was not stored as NULL")
		}
	}

	var nf *errs.NotFoundError
	if _, err := e.repo.GetApp(ctx, p.user, p.client, "missing"); !errors.As(err, &nf) {
		t.Fatalf("GetApp(missing) = %v, want NotFound", err)
	}
	lb := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, lb))
	got, err := e.repo.Get(ctx, lb.ID)
	mustNoErr(t, err)
	if got.App != nil {
		t.Fatalf("a low balance row carries app facts: %+v", got.App)
	}
	if err := e.repo.InsertApp(ctx, lb); !errors.Is(err, notification.ErrNotApp) {
		t.Fatalf("InsertApp(low balance) = %v, want ErrNotApp", err)
	}
}

func TestAppRows_UpdateActiveIsConditional(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := installedApp(t, e, e.userID)
	n := e.appNotification(p, "k", "Old", "/old")
	mustNoErr(t, e.repo.InsertApp(ctx, n))

	at := t0.Add(time.Hour)
	expires := t0.AddDate(0, 0, 3)
	affected, err := e.repo.UpdateActiveApp(ctx, n.ID, "New", "", expires, at)
	mustNoErr(t, err)
	if affected != 1 {
		t.Fatalf("affected = %d, want 1", affected)
	}
	got, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	if got.App.Text != "New" || got.App.Path != "" || !got.App.ExpiresAt.Equal(expires) || !got.UpdatedAt.Equal(at) {
		t.Fatalf("updated fields: %+v %+v", got, got.App)
	}
	if got.State != model.NotificationActive || !got.FirstSeenAt.Equal(n.FirstSeenAt) || !got.ActivatedAt.Equal(*n.ActivatedAt) || got.App.Key != "k" {
		t.Fatalf("kept fields changed: %+v", got)
	}

	mustNoErr(t, e.repo.Dismiss(ctx, n.ID, at))
	before := rowText(t, e, n.ID)
	affected, err = e.repo.UpdateActiveApp(ctx, n.ID, "Newer", "/x", expires.Add(time.Hour), at.Add(time.Hour))
	mustNoErr(t, err)
	if affected != 0 {
		t.Fatalf("affected on a dismissed row = %d, want 0", affected)
	}
	if after := rowText(t, e, n.ID); after != before {
		t.Fatalf("dismissed row changed:\n%s\nwant\n%s", after, before)
	}
}

func TestAppRows_DeletesTakeDeliveriesFirst(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u1, u2 := e.userID, e.secondUser(t)
	p11 := installedApp(t, e, u1)
	p21 := installFor(t, e, u2, p11.client)
	p12 := installedApp(t, e, u1)
	withDelivery := func(p appPair) vo.Id {
		id := seedApp(t, e, p, fixture.AppNotification{})
		mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(id, model.DeliveryPending)))
		return id
	}
	n11, n21, n12 := withDelivery(p11), withDelivery(p21), withDelivery(p12)
	lb := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, lb))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(lb.ID, model.DeliveryPending)))

	check := func(step string, gone, kept []vo.Id) {
		t.Helper()
		for _, id := range gone {
			if exists(t, e, id) || deliveriesOf(t, e, id) != 0 {
				t.Fatalf("%s: %s or its delivery remains", step, id)
			}
		}
		for _, id := range append(kept, lb.ID) {
			if !exists(t, e, id) || deliveriesOf(t, e, id) != 1 {
				t.Fatalf("%s: %s or its delivery is gone", step, id)
			}
		}
		noOrphanDeliveries(t, e)
	}

	mustNoErr(t, e.repo.DeleteAppByClient(ctx, p11.client, &u1))
	check("by client and user", []vo.Id{n11}, []vo.Id{n21, n12})
	mustNoErr(t, e.repo.DeleteAppByClient(ctx, p11.client, nil))
	check("by client", []vo.Id{n11, n21}, []vo.Id{n12})
	n11 = withDelivery(p11)
	n21 = withDelivery(p21)
	mustNoErr(t, e.repo.DeleteAppByUser(ctx, u1))
	check("by user", []vo.Id{n11, n12}, []vo.Id{n21})

	n12 = withDelivery(p12)
	mustNoErr(t, e.repo.DeleteApp(ctx, n12))
	check("one row", []vo.Id{n12}, []vo.Id{n21})

	lbBefore := rowText(t, e, lb.ID)
	mustNoErr(t, e.repo.DeleteApp(ctx, lb.ID))
	check("a low balance id", nil, []vo.Id{n21})
	affected, err := e.repo.UpdateActiveApp(ctx, lb.ID, "New", "/x", t0.AddDate(0, 0, 3), t0.Add(time.Hour))
	mustNoErr(t, err)
	if affected != 0 {
		t.Fatalf("UpdateActiveApp(low balance) affected %d rows, want 0", affected)
	}
	if after := rowText(t, e, lb.ID); after != lbBefore {
		t.Fatalf("low balance row changed:\n%s\nwant\n%s", after, lbBefore)
	}
}

func TestAppRows_ListsAndPairs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := t0
	p1 := installedApp(t, e, e.userID)
	p2 := installedApp(t, e, e.userID)
	older := seedApp(t, e, p1, fixture.AppNotification{Key: "older", FirstSeenAt: now.Add(-3 * time.Hour), ActivatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)})
	newer := seedApp(t, e, p1, fixture.AppNotification{Key: "newer", FirstSeenAt: now.Add(-2 * time.Hour), ActivatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Second)})
	expiredNow := seedApp(t, e, p1, fixture.AppNotification{Key: "expired", FirstSeenAt: now.Add(-4 * time.Hour), ExpiresAt: now})
	seedApp(t, e, p1, fixture.AppNotification{Key: "dismissed", State: "dismissed", FirstSeenAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)})
	sameA := seedApp(t, e, p2, fixture.AppNotification{Key: "a", FirstSeenAt: now.Add(-5 * time.Hour), ActivatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(time.Hour)})
	sameB := seedApp(t, e, p2, fixture.AppNotification{Key: "b", FirstSeenAt: now.Add(-5 * time.Hour), ActivatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(time.Hour)})
	lb := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, lb))
	other := installFor(t, e, e.secondUser(t), p1.client)
	seedApp(t, e, other, fixture.AppNotification{Key: "other user", ExpiresAt: now.Add(time.Hour)})
	quiet := installedApp(t, e, e.userID)
	seedApp(t, e, quiet, fixture.AppNotification{Key: "dismissed", State: "dismissed", FirstSeenAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)})
	seedApp(t, e, quiet, fixture.AppNotification{Key: "expired", FirstSeenAt: now.Add(-time.Hour), ExpiresAt: now})

	first, second := sameA, sameB
	if second.String() < first.String() {
		first, second = second, first
	}
	active, err := e.repo.ListActiveApp(ctx, e.userID, now)
	mustNoErr(t, err)
	if want := []vo.Id{newer, older, first, second}; !sameIDs(ids(active), want) {
		t.Fatalf("ListActiveApp = %v, want %v", ids(active), want)
	}
	for _, n := range active {
		if n.App == nil {
			t.Fatalf("listed row without app facts: %+v", n)
		}
	}

	pairs, err := e.repo.ListWaitingAppPairs(ctx, e.userID, now)
	mustNoErr(t, err)
	seen := map[string]int{}
	for _, pr := range pairs {
		seen[pr.ClientID.String()+"/"+pr.ApprovalID.String()]++
	}
	if len(pairs) != 2 || seen[p1.client.String()+"/"+p1.approval.String()] != 1 || seen[p2.client.String()+"/"+p2.approval.String()] != 1 {
		t.Fatalf("ListWaitingAppPairs = %+v", pairs)
	}
	for _, pr := range pairs {
		if pr.ClientID.Equal(quiet.client) {
			t.Fatalf("ListWaitingAppPairs lists a client with only dismissed or expired rows: %+v", pairs)
		}
	}

	oldest, err := e.repo.ListActiveAppIDs(ctx, e.userID, p1.client)
	mustNoErr(t, err)
	if want := []vo.Id{expiredNow, older, newer}; !sameIDs(oldest, want) {
		t.Fatalf("ListActiveAppIDs = %v, want %v", oldest, want)
	}
	tied, err := e.repo.ListActiveAppIDs(ctx, e.userID, p2.client)
	mustNoErr(t, err)
	if want := []vo.Id{first, second}; !sameIDs(tied, want) {
		t.Fatalf("ListActiveAppIDs (tie) = %v, want %v", tied, want)
	}

	lowBalance, err := e.repo.ListLowBalance(ctx, e.userID)
	mustNoErr(t, err)
	if len(lowBalance) != 1 || !lowBalance[0].ID.Equal(lb.ID) {
		t.Fatalf("ListLowBalance = %+v, want only the low balance row", lowBalance)
	}
	users, err := e.repo.UsersWithOpenLowBalance(ctx)
	mustNoErr(t, err)
	if len(users) != 1 || !users[0].Equal(e.userID) {
		t.Fatalf("UsersWithOpenLowBalance = %v", users)
	}
}

func TestAppRows_ListExpiredIsBoundedAndOrdered(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := t0
	p := installedApp(t, e, e.userID)
	type row struct {
		id      vo.Id
		expires time.Time
	}
	var rows []row
	for i := range 101 {
		state := "active"
		if i%3 == 0 {
			state = "dismissed"
		}
		expires := now.Add(-time.Duration(i%50) * time.Minute)
		id := seedApp(t, e, p, fixture.AppNotification{Key: fmt.Sprintf("k%d", i), State: state, FirstSeenAt: now.AddDate(0, 0, -8), ExpiresAt: expires})
		rows = append(rows, row{id, expires})
	}
	seedApp(t, e, p, fixture.AppNotification{Key: "live", ExpiresAt: now.Add(time.Second)})
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].expires.Equal(rows[j].expires) {
			return rows[i].expires.Before(rows[j].expires)
		}
		return rows[i].id.String() < rows[j].id.String()
	})

	got, err := e.repo.ListExpiredApp(ctx, now)
	mustNoErr(t, err)
	if len(got) != 100 {
		t.Fatalf("ListExpiredApp = %d rows, want 100", len(got))
	}
	for i, x := range got {
		if !x.ID.Equal(rows[i].id) || !x.UserID.Equal(e.userID) {
			t.Fatalf("row %d = %+v, want %s", i, x, rows[i].id)
		}
	}
}

func TestAppRows_SkipPendingForApp(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := installedApp(t, e, e.userID)
	otherClient := installedApp(t, e, e.userID)
	otherUser := installFor(t, e, e.secondUser(t), p.client)
	withStatus := func(pr appPair, key string, status model.DeliveryStatus) vo.Id {
		id := seedApp(t, e, pr, fixture.AppNotification{Key: key})
		d := e.delivery(id, status)
		d.ErrorKind = "temporary"
		if status == model.DeliverySending {
			until := t0.Add(time.Minute)
			d.ClaimID, d.ClaimUntil = "claim", &until
		}
		if status == model.DeliverySent {
			d.SentAt = &t0
		}
		mustNoErr(t, e.repo.InsertDelivery(ctx, d))
		return id
	}
	pending := withStatus(p, "pending", model.DeliveryPending)
	sending := withStatus(p, "sending", model.DeliverySending)
	sent := withStatus(p, "sent", model.DeliverySent)
	otherClientPending := withStatus(otherClient, "pending", model.DeliveryPending)
	otherUserPending := withStatus(otherUser, "pending", model.DeliveryPending)
	lb := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, lb))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(lb.ID, model.DeliveryPending)))

	mustNoErr(t, e.repo.SkipPendingForApp(ctx, p.user, p.client))

	for id, want := range map[vo.Id]model.DeliveryStatus{
		pending: model.DeliverySkipped, sending: model.DeliverySending, sent: model.DeliverySent,
		otherClientPending: model.DeliveryPending, otherUserPending: model.DeliveryPending, lb.ID: model.DeliveryPending,
	} {
		if status, _, ok := e.deliveryState(t, id); !ok || status != string(want) {
			t.Errorf("delivery of %s = %q (found %v), want %q", id, status, ok, want)
		}
	}
	for id, want := range map[vo.Id]string{pending: "off", sending: "temporary", sent: "temporary", otherClientPending: "temporary"} {
		var kind string
		mustNoErr(t, e.db.Raw.QueryRowContext(ctx, e.db.Rebind(
			"SELECT COALESCE(error_kind, '') FROM notification_deliveries WHERE notification_id = ?"), id.String()).Scan(&kind))
		if kind != want {
			t.Errorf("error kind of %s = %q, want %q", id, kind, want)
		}
	}
}

func TestAppRows_DeleteExpiredOf(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := t0
	u2 := e.secondUser(t)
	p := installedApp(t, e, e.userID)
	pOtherClient := installedApp(t, e, e.userID)
	pOtherUser := installFor(t, e, u2, p.client)
	seen := now.AddDate(0, 0, -8)
	expiredActive := seedApp(t, e, p, fixture.AppNotification{Key: "a", FirstSeenAt: seen, ExpiresAt: now.Add(-time.Hour)})
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(expiredActive, model.DeliveryPending)))
	expiredDismissed := seedApp(t, e, p, fixture.AppNotification{Key: "d", State: "dismissed", FirstSeenAt: seen, ExpiresAt: now.Add(-time.Minute)})
	expiringNow := seedApp(t, e, p, fixture.AppNotification{Key: "n", FirstSeenAt: seen, ExpiresAt: now})
	live := seedApp(t, e, p, fixture.AppNotification{Key: "l", FirstSeenAt: seen, ExpiresAt: now.Add(time.Second)})
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(live, model.DeliveryPending)))
	otherClient := seedApp(t, e, pOtherClient, fixture.AppNotification{FirstSeenAt: seen, ExpiresAt: now.Add(-time.Hour)})
	otherUser := seedApp(t, e, pOtherUser, fixture.AppNotification{FirstSeenAt: seen, ExpiresAt: now.Add(-time.Hour)})

	mustNoErr(t, e.repo.DeleteExpiredAppOf(ctx, p.user, p.client, now))

	for _, id := range []vo.Id{expiredActive, expiredDismissed, expiringNow} {
		if exists(t, e, id) {
			t.Errorf("expired row %s remains", id)
		}
	}
	for _, id := range []vo.Id{live, otherClient, otherUser} {
		if !exists(t, e, id) {
			t.Errorf("row %s was deleted", id)
		}
	}
	if deliveriesOf(t, e, expiredActive) != 0 || deliveriesOf(t, e, live) != 1 {
		t.Fatal("deliveries were not deleted with their rows only")
	}
	noOrphanDeliveries(t, e)
}

func TestAppRows_GetAppIsPerUserAndClient(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mine := installedApp(t, e, e.userID)
	otherClient := installedApp(t, e, e.userID)
	otherUser := installFor(t, e, e.secondUser(t), mine.client)
	want := map[appPair]vo.Id{}
	for _, p := range []appPair{mine, otherClient, otherUser} {
		want[p] = seedApp(t, e, p, fixture.AppNotification{Key: "same"})
	}
	for p, id := range want {
		got, err := e.repo.GetApp(ctx, p.user, p.client, "same")
		mustNoErr(t, err)
		if !got.ID.Equal(id) || !got.UserID.Equal(p.user) || !got.App.ClientID.Equal(p.client) {
			t.Errorf("GetApp(%s, %s) = %s, want %s", p.user, p.client, got.ID, id)
		}
	}
}

func TestAppRows_IdentityIsExact(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := installedApp(t, e, e.userID)
	keys := []string{"a", "A", "a ", "ä"}
	want := map[string]vo.Id{}
	for _, k := range keys {
		n := e.appNotification(p, k, "Hello "+k, "")
		mustNoErr(t, e.repo.InsertApp(ctx, n))
		want[k] = n.ID
	}
	for _, k := range keys {
		got, err := e.repo.GetApp(ctx, p.user, p.client, k)
		mustNoErr(t, err)
		if !got.ID.Equal(want[k]) || got.App.Key != k {
			t.Errorf("GetApp(%q) = %s %q, want %s", k, got.ID, got.App.Key, want[k])
		}
	}
}

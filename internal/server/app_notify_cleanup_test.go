package server

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

var rigResetCode = regexp.MustCompile(`code is: (\d{6})`)

// notifyingRig is the real API with a user who approved Notes with
// notifications and holds an OAuth token of it; the user has one app
// notification and one low-balance warning, each with a pending delivery.
type notifyingRig struct {
	*appRig
	email, password, session string
	user                     vo.Id
	appRow, lowBalance       vo.Id
}

func newNotifyingRig(t *testing.T) *notifyingRig {
	t.Helper()
	r := &notifyingRig{appRig: newAppRig(t, dbtest.New(t)), email: "notify@example.test", password: "notify-password-1"}
	r.fetcher.setNotifications(true)
	if _, err := r.auth.RefreshApp(context.Background(), r.notes); err != nil {
		t.Fatal(err)
	}
	r.register(t, r.email, r.password)
	r.session = r.login(t, r.email, r.password)
	r.writeToken(t, r.session)
	r.user = r.principal(t, r.session).UserID
	var approval string
	if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT approval_id FROM oauth_app_installs WHERE user_id = ? AND client_id = ? AND granted_permissions LIKE ?`),
		r.user.String(), r.notes.String(), "%notifications%").Scan(&approval); err != nil {
		t.Fatalf("no approval with notifications: %v", err)
	}
	f := fixture.New(t, r.db)
	r.appRow = vo.MustParseId(f.AppNotification(fixture.AppNotification{UserID: r.user.String(), ClientID: r.notes.String(), ApprovalID: approval}))
	repo := notificationrepo.NewRepo(r.db.Engine, r.db.TX)
	ctx := context.Background()
	account := vo.MustParseId(f.Account(fixture.Account{UserID: r.user.String()}))
	now := time.Now().UTC().Truncate(time.Second)
	date := now.AddDate(0, 0, 2)
	amount, needed := vo.NewDecimal("120.5"), vo.NewDecimal("20.25")
	low := &model.Notification{ID: vo.NewId(), UserID: r.user, AccountID: account, Kind: model.NotificationKindLowBalance,
		State: model.NotificationActive, PaymentKind: model.PaymentKindTransaction, PaymentID: vo.NewId(),
		PaymentDate: &date, Amount: &amount, Needed: &needed, FirstSeenAt: now, UpdatedAt: now}
	if err := repo.Insert(ctx, low); err != nil {
		t.Fatal(err)
	}
	r.lowBalance = low.ID
	refuseCascadedAppRows(t, r.db)
	for _, id := range []vo.Id{r.appRow, r.lowBalance} {
		if err := repo.InsertDelivery(ctx, model.Delivery{NotificationID: id, DestinationID: vo.NewId(), Provider: model.ProviderTelegram,
			Status: model.DeliveryPending, NextAttemptAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

// refuseCascadedAppRows fails any statement that removes an install while app
// notifications of it remain: the foreign key would delete them by cascade,
// notifications before deliveries, so the outcome alone cannot tell the
// explicit delete ran first.
func refuseCascadedAppRows(t *testing.T, db *dbtest.DB) {
	t.Helper()
	if db.Engine != "sqlite" {
		return
	}
	if _, err := db.Raw.Exec(`CREATE TRIGGER app_rows_first_on_delete BEFORE DELETE ON oauth_app_installs
		WHEN EXISTS (SELECT 1 FROM notifications WHERE kind = 'app' AND user_id = OLD.user_id AND client_id = OLD.client_id)
		BEGIN SELECT RAISE(ABORT, 'app notifications outlived their install'); END`); err != nil {
		t.Fatal(err)
	}
}

func (r *notifyingRig) wantOnlyTheAppRowGone(t *testing.T) {
	t.Helper()
	if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND kind = 'app'", r.user); n != 0 {
		t.Errorf("%d app notifications left", n)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", r.appRow); n != 0 {
		t.Errorf("%d deliveries of the app notification left", n)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE id = ?", r.lowBalance); n != 1 {
		t.Error("the low-balance warning was deleted")
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", r.lowBalance); n != 1 {
		t.Error("the low-balance delivery was deleted")
	}
}

func TestAppNotifications_GoWithTheApproval(t *testing.T) {
	cases := map[string]func(t *testing.T, r *notifyingRig){
		"uninstall-app": func(t *testing.T, r *notifyingRig) {
			if status, out := r.json(t, "POST", "/api/v1/apps/uninstall-app", r.session, map[string]any{"id": r.notes.String()}); status != 200 {
				t.Fatalf("uninstall-app: %d %v", status, out)
			}
		},
		"revoke-connected-app": func(t *testing.T, r *notifyingRig) {
			var grant string
			if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT id FROM oauth_grants WHERE user_id = ? AND revoked_at IS NULL`), r.user.String()).Scan(&grant); err != nil {
				t.Fatal(err)
			}
			if status, out := r.json(t, "POST", "/api/v1/authserver/revoke-connected-app", r.session, map[string]any{"id": grant}); status != 200 {
				t.Fatalf("revoke-connected-app: %d %v", status, out)
			}
		},
		"reset-password": func(t *testing.T, r *notifyingRig) {
			if status, out := r.json(t, "POST", "/api/v1/user/remind-password", "", map[string]any{"username": r.email}); status != 200 {
				t.Fatalf("remind-password: %d %v", status, out)
			}
			m := rigResetCode.FindStringSubmatch(r.mail.last(t).Text)
			if m == nil {
				t.Fatal("no reset code in the mail")
			}
			if status, out := r.json(t, "POST", "/api/v1/user/reset-password", "", map[string]any{"username": r.email, "code": m[1],
				"password": "notify-password-2"}); status != 200 {
				t.Fatalf("reset-password: %d %v", status, out)
			}
		},
		"deactivation": func(t *testing.T, r *notifyingRig) {
			if err := r.users.AdminDeactivate(context.Background(), r.email); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			r := newNotifyingRig(t)
			run(t, r)
			r.wantOnlyTheAppRowGone(t)
		})
	}
}

func TestRepeatedInstallOfAnApprovedGlobalApp_KeepsItsNotifications(t *testing.T) {
	r := newNotifyingRig(t)
	var approval string
	if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT approval_id FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`),
		r.user.String(), r.notes.String()).Scan(&approval); err != nil {
		t.Fatal(err)
	}
	dismissed := fixture.New(t, r.db).AppNotification(fixture.AppNotification{UserID: r.user.String(), ClientID: r.notes.String(),
		ApprovalID: approval, State: "dismissed", Key: "k2"})
	for _, body := range []map[string]any{
		{"id": r.notes.String()}, {"id": r.notes.String()},
		{"url": rigNotes, "permissions": []string{"read", "write", "import", "notifications"}, "grant": []string{"notifications"}},
		{"url": rigNotes, "permissions": []string{"read", "write", "import", "notifications"}, "grant": []string{"notifications"}},
	} {
		if status, out := r.json(t, "POST", "/api/v1/apps/install-app", r.session, body); status != 200 {
			t.Fatalf("install-app %v: %d %v", body, status, out)
		}
	}
	for _, id := range []string{r.appRow.String(), dismissed} {
		if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE id = ?", id); n != 1 {
			t.Errorf("row %s deleted", id)
		}
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ? AND status = 'pending'", r.appRow); n != 1 {
		t.Error("the pending delivery changed")
	}
	if n := r.count(t, "SELECT COUNT(*) FROM oauth_app_installs WHERE user_id = ? AND client_id = ? AND approval_id = ? AND state = 'approved'",
		r.user, r.notes, approval); n != 1 {
		t.Error("the approval changed")
	}
}

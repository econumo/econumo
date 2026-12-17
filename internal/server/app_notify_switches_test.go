package server

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func (r *notifyingRig) notesDot(t *testing.T) bool {
	t.Helper()
	status, out := r.json(t, "GET", "/api/v1/apps/get-app-list", r.session, nil)
	if status != 200 {
		t.Fatalf("get-app-list: %d %v", status, out)
	}
	apps, _ := out["data"].([]any)
	for _, a := range apps {
		if v, _ := a.(map[string]any); v["id"] == r.notes.String() {
			return v["hasNotifications"] == true
		}
	}
	t.Fatal("Notes is not listed")
	return false
}

// grantNotifications switches the permission back on after both switches
// withdrew it.
func (r *notifyingRig) grantNotifications(t *testing.T) {
	t.Helper()
	_, list := r.json(t, "GET", "/api/v1/apps/get-app-list", r.session, nil)
	apps, _ := list["data"].([]any)
	var asked any
	for _, a := range apps {
		if v, _ := a.(map[string]any); v["id"] == r.notes.String() {
			asked = v["permissions"]
		}
	}
	if status, out := r.json(t, "POST", "/api/v1/apps/set-app-permissions", r.session,
		map[string]any{"id": r.notes.String(), "permissions": asked, "permission": "notifications", "on": true}); status != 200 {
		t.Fatalf("set-app-permissions: %d %v", status, out)
	}
}

// Status text goes off only with both others.
func (r *notifyingRig) setSwitches(t *testing.T, send, dot bool) {
	t.Helper()
	if status, out := r.json(t, "POST", "/api/v1/apps/set-app-notifications", r.session,
		map[string]any{"id": r.notes.String(), "send": send, "dot": dot, "status": send || dot}); status != 200 {
		t.Fatalf("set-app-notifications %v %v: %d %v", send, dot, status, out)
	}
}

func TestBothSwitchesOff_FreesADismissedId(t *testing.T) {
	r := newNotifyingRig(t)
	ctx := context.Background()
	repo := notificationrepo.NewRepo(r.db.Engine, r.db.TX)
	var approval string
	if err := r.db.Raw.QueryRow(r.db.Rebind(`SELECT approval_id FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`),
		r.user.String(), r.notes.String()).Scan(&approval); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	f := fixture.New(t, r.db)
	for _, row := range []struct{ key, state string }{{"live", "active"}, {"gone", "dismissed"}} {
		id := f.AppNotification(fixture.AppNotification{UserID: r.user.String(), ClientID: r.notes.String(), ApprovalID: approval,
			Key: row.key, State: row.state, FirstSeenAt: now, ExpiresAt: now.AddDate(0, 0, 7)})
		if err := repo.InsertDelivery(ctx, model.Delivery{NotificationID: vo.MustParseId(id), DestinationID: vo.NewId(),
			Provider: model.ProviderTelegram, Status: model.DeliveryPending, NextAttemptAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if !r.notesDot(t) {
		t.Fatal("no dot before the switches change")
	}

	r.setSwitches(t, false, false)
	if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND kind = 'app'", r.user); n != 0 {
		t.Fatalf("%d app notifications left", n)
	}
	if n := r.count(t, `SELECT COUNT(*) FROM notification_deliveries d JOIN notifications n ON n.id = d.notification_id
		WHERE n.user_id = ? AND n.kind = 'app'`, r.user); n != 0 {
		t.Fatalf("%d app deliveries left", n)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", r.lowBalance); n != 1 {
		t.Fatal("the low-balance delivery was touched")
	}

	r.grantNotifications(t)
	for _, key := range []string{"k1", "live", "gone"} {
		if _, err := repo.GetApp(ctx, r.user, r.notes, key); !isNotFoundErr(err) {
			t.Errorf("%s: %v, want no row", key, err)
		}
	}
	if r.notesDot(t) {
		t.Fatal("a dot after both switches were off")
	}
}

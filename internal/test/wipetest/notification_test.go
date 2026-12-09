package wipetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

// warning is a low-balance notification with one pending delivery.
type warning struct {
	id, destination string
}

func seedWarning(t *testing.T, db *dbtest.DB, recipient, accountID string) warning {
	t.Helper()
	ctx := context.Background()
	repo := notificationrepo.NewRepo(db.Engine, db.TX)
	activated := Today.Add(-time.Hour)
	date := Today.AddDate(0, 0, 2)
	amount, needed := vo.NewDecimal("120"), vo.NewDecimal("20")
	n := &model.Notification{
		ID: vo.NewId(), UserID: vo.MustParseId(recipient), AccountID: vo.MustParseId(accountID),
		Kind: model.NotificationKindLowBalance, State: model.NotificationActive,
		PaymentKind: model.PaymentKindTransaction, PaymentID: vo.NewId(),
		PaymentDate: &date, Amount: &amount, Needed: &needed,
		FirstSeenAt: activated, ActivatedAt: &activated, UpdatedAt: activated,
	}
	if err := repo.InsertLowBalance(ctx, n); err != nil {
		t.Fatalf("insert notification: %v", err)
	}
	dest := vo.NewId()
	if err := repo.InsertDelivery(ctx, model.Delivery{NotificationID: n.ID, DestinationID: dest, Provider: model.ProviderTelegram,
		Status: model.DeliveryPending, NextAttemptAt: Today.Add(-time.Minute)}); err != nil {
		t.Fatalf("insert delivery: %v", err)
	}
	return warning{id: n.ID.String(), destination: dest.String()}
}

// seedAppNotification is an active app notification on the user's install of
// the client, with one pending delivery.
func seedAppNotification(t *testing.T, db *dbtest.DB, recipient, clientID, approvalID string) warning {
	t.Helper()
	id, dest := vo.NewId().String(), vo.NewId().String()
	activated := Today.Add(-time.Hour)
	db.Exec(t, db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, first_seen_at, activated_at, updated_at, client_id, approval_id, app_notification_id, app_text, expires_at)
		VALUES (?, ?, 'app', 'active', ?, ?, ?, ?, ?, ?, ?, ?)`),
		id, recipient, activated, activated, activated, clientID, approvalID, "n-1", "Something to look at", Today.AddDate(0, 0, 7))
	db.Exec(t, db.Rebind(`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, attempts, next_attempt_at) VALUES (?, ?, ?, ?, 0, ?)`),
		id, dest, model.ProviderTelegram, model.DeliveryPending, Today.Add(-time.Minute))
	return warning{id: id, destination: dest}
}

func seedChannel(t *testing.T, db *dbtest.DB, userID, address string) (destination, verification string) {
	t.Helper()
	destination, verification = vo.NewId().String(), vo.NewId().String()
	db.Exec(t, db.Rebind(`INSERT INTO notification_destinations (id, user_id, provider, address, sender_instance_id, display_name, data, connected_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		destination, userID, model.ProviderTelegram, address, "bot", "chat", "{}", Today)
	db.Exec(t, db.Rebind(`INSERT INTO notification_verifications (id, user_id, provider, stage, secret_hash, credentials_generation, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		verification, userID, model.ProviderTelegram, "token", "hash-"+verification, 0, Today.Add(10*time.Minute))
	return destination, verification
}

// erasedCheck runs inside the wipe's transaction, right after Erase: the
// notification rows must already be gone then, before the users row's
// cascade, which would delete them in the opposite lock order.
type erasedCheck struct {
	real  *server.UserDataWiper
	check func(ctx context.Context)
}

func (w *erasedCheck) LockBudgets(ctx context.Context, userID vo.Id) error {
	return w.real.LockBudgets(ctx, userID)
}

func (w *erasedCheck) Erase(ctx context.Context, userID vo.Id) error {
	if err := w.real.Erase(ctx, userID); err != nil {
		return err
	}
	w.check(ctx)
	return nil
}

func TestWipe_NotificationRows(t *testing.T) {
	db := dbtest.New(t)
	b := Build(t, db)
	fx := Seed(t, db, b)
	ctx := context.Background()

	uDest, uVerification := seedChannel(t, db, fx.U, "tg:u")
	pDest, pVerification := seedChannel(t, db, fx.P, "tg:p")
	own := seedWarning(t, db, fx.U, fx.UCash)
	aboutU := seedWarning(t, db, fx.P, fx.UCash)
	aboutUCard := seedWarning(t, db, fx.P, fx.UCard)
	kept := seedWarning(t, db, fx.P, fx.PCash)
	if err := b.Users.AdminMarkDeleted(ctx, fx.UEmail); err != nil {
		t.Fatalf("AdminMarkDeleted: %v", err)
	}
	// The mark deletes U's app notifications with U's approvals; one seeded
	// after it, on the uninstalled install that outlives the mark, stands for
	// any app notification still there when the wipe runs.
	var uninstalled string
	if err := db.Raw.QueryRowContext(ctx, db.Rebind(`SELECT client_id FROM oauth_app_installs WHERE user_id = ? AND state = 'uninstalled'`), fx.U).Scan(&uninstalled); err != nil {
		t.Fatal(err)
	}
	ownApp := seedAppNotification(t, db, fx.U, uninstalled, vo.NewId().String())
	repo := notificationrepo.NewRepo(db.Engine, db.TX)
	checked := false
	b.Users.SetDataWiper(&erasedCheck{real: b.Wiper, check: func(ctx context.Context) {
		checked = true
		for _, w := range []warning{own, aboutU, aboutUCard, ownApp} {
			var nf *errs.NotFoundError
			if _, err := repo.Get(ctx, vo.MustParseId(w.id)); !errors.As(err, &nf) {
				t.Errorf("after Erase notification %s is still there (err=%v)", w.id, err)
			}
			ds, err := repo.Deliveries(ctx, vo.MustParseId(w.id))
			if err != nil || len(ds) != 0 {
				t.Errorf("after Erase notification %s keeps %d deliveries (err=%v)", w.id, len(ds), err)
			}
		}
		if _, err := repo.Get(ctx, vo.MustParseId(kept.id)); err != nil {
			t.Errorf("after Erase P's own warning: %v", err)
		}
	}})

	out, err := b.Users.Wipe(ctx, vo.MustParseId(fx.U), nil)
	if err != nil || out != appuser.WipeDone {
		t.Fatalf("Wipe = %q, %v; want %q", out, err, appuser.WipeDone)
	}
	if !checked {
		t.Fatal("the in-transaction check never ran")
	}

	for _, w := range []warning{own, aboutU, aboutUCard, ownApp} {
		if count(t, db, `SELECT COUNT(*) FROM notifications WHERE id = ?`, w.id) != 0 ||
			count(t, db, `SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?`, w.id) != 0 {
			t.Errorf("warning %s or its delivery survived the wipe", w.id)
		}
	}
	if count(t, db, `SELECT COUNT(*) FROM notification_destinations WHERE id = ?`, uDest) != 0 ||
		count(t, db, `SELECT COUNT(*) FROM notification_verifications WHERE id = ?`, uVerification) != 0 {
		t.Error("U's destination or verification survived the wipe")
	}
	if count(t, db, `SELECT COUNT(*) FROM notifications WHERE id = ? AND user_id = ? AND account_id = ?`, kept.id, fx.P, fx.PCash) != 1 ||
		count(t, db, `SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ? AND destination_id = ?`, kept.id, kept.destination) != 1 {
		t.Error("P's warning about P's own account, or its delivery, was deleted")
	}
	if count(t, db, `SELECT COUNT(*) FROM notification_destinations WHERE id = ?`, pDest) != 1 ||
		count(t, db, `SELECT COUNT(*) FROM notification_verifications WHERE id = ?`, pVerification) != 1 {
		t.Error("P's destination or verification was deleted")
	}
}

// App notifications: the mark drops the user's own (RevokeAllForUser calls
// DeleteForUser before the approvals go), and the wipe drops every other
// user's from an app deleted with the user, deliveries first, before the
// users row's cascade.
func TestWipe_AppNotifications(t *testing.T) {
	db := dbtest.New(t)
	b := Build(t, db)
	fx := Seed(t, db, b)
	ctx := context.Background()
	f := fixture.New(t, db)

	approvalOf := func(user, client string) string {
		var id string
		if err := db.Raw.QueryRowContext(ctx, db.Rebind(`SELECT approval_id FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`), user, client).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	tApproval := fixture.NewID()
	f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: fx.T, ClientID: fx.UEmbeddedApp, Origin: "https://mine.wipe.test", Access: "read", Notifications: true, ApprovalID: tApproval})
	uOwn := seedAppNotification(t, db, fx.U, fx.OfficialApp, approvalOf(fx.U, fx.OfficialApp))
	tFromUApp := seedAppNotification(t, db, fx.T, fx.UEmbeddedApp, tApproval)
	tFromOfficial := seedAppNotification(t, db, fx.T, fx.OfficialApp, approvalOf(fx.T, fx.OfficialApp))

	gone := func(w warning) bool {
		return count(t, db, `SELECT COUNT(*) FROM notifications WHERE id = ?`, w.id) == 0 &&
			count(t, db, `SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?`, w.id) == 0
	}

	if err := b.Users.AdminMarkDeleted(ctx, fx.UEmail); err != nil {
		t.Fatalf("AdminMarkDeleted: %v", err)
	}
	if !gone(uOwn) {
		t.Error("the mark left U's own app notification or its delivery")
	}
	if gone(tFromUApp) {
		t.Fatal("the mark already dropped T's notification from U's app; the wipe is what must")
	}

	repo := notificationrepo.NewRepo(db.Engine, db.TX)
	checked := false
	b.Users.SetDataWiper(&erasedCheck{real: b.Wiper, check: func(ctx context.Context) {
		checked = true
		var nf *errs.NotFoundError
		if _, err := repo.Get(ctx, vo.MustParseId(tFromUApp.id)); !errors.As(err, &nf) {
			t.Errorf("after Erase T's notification from U's app is still there (err=%v)", err)
		}
		if ds, err := repo.Deliveries(ctx, vo.MustParseId(tFromUApp.id)); err != nil || len(ds) != 0 {
			t.Errorf("after Erase T's notification from U's app keeps %d deliveries (err=%v)", len(ds), err)
		}
	}})
	if out, err := b.Users.Wipe(ctx, vo.MustParseId(fx.U), nil); err != nil || out != appuser.WipeDone {
		t.Fatalf("Wipe = %q, %v; want %q", out, err, appuser.WipeDone)
	}
	if !checked {
		t.Fatal("the in-transaction check never ran")
	}
	if !gone(tFromUApp) {
		t.Error("T's notification from U's deleted app, or its delivery, survived the wipe")
	}
	if count(t, db, `SELECT COUNT(*) FROM notifications WHERE id = ?`, tFromOfficial.id) != 1 ||
		count(t, db, `SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?`, tFromOfficial.id) != 1 {
		t.Error("T's notification from the official app, or its delivery, was deleted")
	}
}

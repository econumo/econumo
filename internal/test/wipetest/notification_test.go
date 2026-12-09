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
	if err := repo.Insert(ctx, n); err != nil {
		t.Fatalf("insert notification: %v", err)
	}
	dest := vo.NewId()
	if err := repo.InsertDelivery(ctx, model.Delivery{NotificationID: n.ID, DestinationID: dest, Provider: model.ProviderTelegram,
		Status: model.DeliveryPending, NextAttemptAt: Today.Add(-time.Minute)}); err != nil {
		t.Fatalf("insert delivery: %v", err)
	}
	return warning{id: n.ID.String(), destination: dest.String()}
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
	repo := notificationrepo.NewRepo(db.Engine, db.TX)
	checked := false
	b.Users.SetDataWiper(&erasedCheck{real: b.Wiper, check: func(ctx context.Context) {
		checked = true
		for _, w := range []warning{own, aboutU, aboutUCard} {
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

	for _, w := range []warning{own, aboutU, aboutUCard} {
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

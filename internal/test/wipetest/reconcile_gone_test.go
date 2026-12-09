package wipetest

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

// The worker lists a user, then a wipe deletes them before the reconcile's
// first read: through the production user adapter that read answers
// not-found, which means nothing to do, not a failed reconcile.
func TestReconcile_RecipientWipedBeforeTheFirstRead(t *testing.T) {
	db := dbtest.New(t)
	b := Build(t, db)
	svc := notification.NewService(notification.Deps{
		Repo: notificationrepo.NewRepo(db.Engine, db.TX), Destinations: notificationrepo.NewDestinationRepo(db.Engine, db.TX),
		Users: server.NewNotificationUsers(b.Users, userrepo.NewRepo(db.Engine, db.TX)), Tx: db.TX, Clock: fixedClock{},
	})
	gone := vo.NewId()
	if err := svc.ReconcileUser(context.Background(), gone, Today, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("ReconcileUser for a wiped user = %v, want nothing to do", err)
	}
}

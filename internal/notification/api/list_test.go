package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	handlernotification "github.com/econumo/econumo/internal/notification/api"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/authstub"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	"github.com/econumo/econumo/internal/web/router"
)

func TestDismiss_ReadonlyAllowed(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userID, Email: "readonly@example.test"})
	account := vo.MustParseId(f.Account(fixture.Account{UserID: userID}))
	repo := notificationrepo.NewRepo(db.Engine, db.TX)
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	date, amount, needed := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC), vo.NewDecimal("120"), vo.NewDecimal("70")
	n := &model.Notification{
		ID: vo.NewId(), UserID: vo.MustParseId(userID), AccountID: account, Kind: model.NotificationKindLowBalance,
		State: model.NotificationActive, PaymentKind: model.PaymentKindTransaction, PaymentID: vo.NewId(),
		PaymentDate: &date, Amount: &amount, Needed: &needed, FirstSeenAt: now, ActivatedAt: &now, UpdatedAt: now,
	}
	if err := repo.InsertLowBalance(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	svc := appnotification.NewService(appnotification.Deps{Repo: repo, Tx: db.TX, Clock: fixedClock{now}})
	h := router.New(router.Deps{
		Cfg:         config.Config{CORSAllowedOrigins: []string{"*"}},
		RegisterAPI: handlernotification.RegisterAPI(handlernotification.NewHandlers(svc), authstub.Authenticator{Level: model.AccessLevelReadonly}),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	status, env := call(t, srv, "POST", "/api/v1/notification/dismiss-notification", `{"id":"`+n.ID.String()+`"}`)
	if status != http.StatusOK || env["success"] != true {
		t.Fatalf("status = %d, body %v", status, env)
	}
	got, err := repo.Get(context.Background(), n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.NotificationDismissed {
		t.Fatalf("state = %s, want dismissed", got.State)
	}
}

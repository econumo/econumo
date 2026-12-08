package repo_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestRepo_DeleteCandidateOnlyWhileCandidate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	cand := e.notification(model.NotificationCandidate, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")
	active := e.notification(model.NotificationActive, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, cand))
	mustNoErr(t, e.repo.InsertLowBalance(ctx, active))

	mustNoErr(t, e.repo.DeleteLowBalanceCandidate(ctx, cand.ID))
	mustNoErr(t, e.repo.DeleteLowBalanceCandidate(ctx, active.ID))

	var nf *errs.NotFoundError
	if _, err := e.repo.Get(ctx, cand.ID); !errors.As(err, &nf) {
		t.Fatalf("candidate still there: %v", err)
	}
	if _, err := e.repo.Get(ctx, active.ID); err != nil {
		t.Fatalf("active row deleted: %v", err)
	}
}

func TestRepo_UsersWithOpenLowBalance(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other := vo.MustParseId(e.f.User(fixture.User{ID: "66666666-6666-6666-6666-666666666666"}))
	quiet := vo.MustParseId(e.f.User(fixture.User{ID: "77777777-7777-7777-7777-777777777777"}))

	mustNoErr(t, e.repo.InsertLowBalance(ctx, e.notification(model.NotificationCandidate, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")))
	n := e.notification(model.NotificationActive, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")
	n.UserID = other
	mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
	for _, st := range []model.NotificationState{model.NotificationResolved, model.NotificationDismissed} {
		q := e.notification(st, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")
		q.UserID = quiet
		mustNoErr(t, e.repo.InsertLowBalance(ctx, q))
	}

	got, err := e.repo.UsersWithOpenLowBalance(ctx)
	mustNoErr(t, err)
	want := []vo.Id{e.userID, other}
	slices.SortFunc(want, func(a, b vo.Id) int { return strings.Compare(a.String(), b.String()) })
	if !slices.Equal(got, want) {
		t.Fatalf("users = %v, want %v", got, want)
	}
}

func TestRepo_Deliveries(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.notification(model.NotificationActive, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
	d := e.delivery(n.ID, model.DeliveryPending)
	mustNoErr(t, e.repo.InsertDelivery(ctx, d))

	got, err := e.repo.Deliveries(ctx, n.ID)
	mustNoErr(t, err)
	if len(got) != 1 || got[0].Provider != model.ProviderTelegram || got[0].DestinationID != d.DestinationID || got[0].Status != model.DeliveryPending {
		t.Fatalf("deliveries = %+v", got)
	}
	none, err := e.repo.Deliveries(ctx, vo.NewId())
	mustNoErr(t, err)
	if len(none) != 0 {
		t.Fatalf("unknown notification has deliveries: %+v", none)
	}
}

package notification_test

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type chargeClock struct{}

func (chargeClock) Now() time.Time { return time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC) }

func TestChargeAppNotify_PerUserAndApp(t *testing.T) {
	limiter := ratelimit.New(ratelimit.Config{
		Limits: map[string]int{notification.RateScopeAppNotifySend: 2, notification.RateScopeAppNotifyClear: 3},
		Window: time.Minute,
	}, chargeClock{})
	svc := notification.NewService(notification.Deps{Clock: chargeClock{}, AppLimiter: limiter})
	user, other, app, otherApp := vo.NewId(), vo.NewId(), vo.NewId(), vo.NewId()
	charge := func(scope string, u, c vo.Id) error { return svc.ChargeAppNotify(scope, u, c) }
	for range 2 {
		if err := charge(notification.RateScopeAppNotifySend, user, app); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := errs.AsTooManyRequests(charge(notification.RateScopeAppNotifySend, user, app)); !ok {
		t.Fatal("the third send was allowed")
	}
	for name, err := range map[string]error{
		"another user":  charge(notification.RateScopeAppNotifySend, other, app),
		"another app":   charge(notification.RateScopeAppNotifySend, user, otherApp),
		"another scope": charge(notification.RateScopeAppNotifyClear, user, app),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestChargeAppNotify_NoLimiterAllows(t *testing.T) {
	svc := notification.NewService(notification.Deps{Clock: chargeClock{}})
	for range 50 {
		if err := svc.ChargeAppNotify(notification.RateScopeAppNotifySend, vo.NewId(), vo.NewId()); err != nil {
			t.Fatal(err)
		}
	}
}

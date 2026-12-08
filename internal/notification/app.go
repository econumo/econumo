package notification

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	AppNotificationDefaultLifetime = 7 * 24 * time.Hour
	AppNotificationMaxLifetime     = 30 * 24 * time.Hour
	AppNotificationsPerApp         = 20

	RateScopeAppNotifySend  = "app-notify-send"
	RateScopeAppNotifyClear = "app-notify-clear"

	// appHoldRecheck is how long a held app delivery waits before it is looked at again.
	appHoldRecheck = 15 * time.Minute
)

// DeleteAppNotificationsForClient deletes the app's rows of every user, or of
// userID alone when it is set, in the caller's transaction.
func (s *Service) DeleteAppNotificationsForClient(ctx context.Context, clientID vo.Id, userID *vo.Id) error {
	return s.repo.DeleteAppByClient(ctx, clientID, userID)
}

func (s *Service) DeleteAppNotificationsForUser(ctx context.Context, userID vo.Id) error {
	return s.repo.DeleteAppByUser(ctx, userID)
}

func (s *Service) SkipPendingAppDeliveries(ctx context.Context, clientID, userID vo.Id) error {
	return s.repo.SkipPendingForApp(ctx, userID, clientID)
}

func (s *Service) WaitingAppNotifications(ctx context.Context, userID vo.Id, now time.Time) ([]model.AppNotificationPair, error) {
	return s.repo.ListWaitingAppPairs(ctx, userID, now)
}

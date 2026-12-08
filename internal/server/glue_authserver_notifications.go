package server

import (
	"context"
	"time"

	appauthserver "github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

// AuthServerNotifications deletes and reads an app's notifications for the
// authorization server; the caller's transaction travels in ctx.
type AuthServerNotifications struct {
	notifications *appnotification.Service
}

func NewAuthServerNotifications(n *appnotification.Service) appauthserver.AppNotifications {
	return AuthServerNotifications{notifications: n}
}

func (a AuthServerNotifications) DeleteForClient(ctx context.Context, clientID vo.Id, userID *vo.Id) error {
	return a.notifications.DeleteAppNotificationsForClient(ctx, clientID, userID)
}

func (a AuthServerNotifications) DeleteForUser(ctx context.Context, userID vo.Id) error {
	return a.notifications.DeleteAppNotificationsForUser(ctx, userID)
}

func (a AuthServerNotifications) SkipPending(ctx context.Context, clientID, userID vo.Id) error {
	return a.notifications.SkipPendingAppDeliveries(ctx, clientID, userID)
}

func (a AuthServerNotifications) Waiting(ctx context.Context, userID vo.Id, now time.Time) ([]model.AppNotificationPair, error) {
	return a.notifications.WaitingAppNotifications(ctx, userID, now)
}

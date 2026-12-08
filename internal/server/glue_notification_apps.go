package server

import (
	"context"

	appauthserver "github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

// NotificationApps answers the notification feature's questions about an
// app's right to notify; the caller's transaction travels in ctx.
type NotificationApps struct {
	apps *appauthserver.Service
}

func NewNotificationApps(apps *appauthserver.Service) appnotification.AppFacts {
	return NotificationApps{apps: apps}
}

func (a NotificationApps) LockForNotify(ctx context.Context, userID, clientID, tokenID vo.Id) (model.AppNotifyAccess, error) {
	return a.apps.LockForNotify(ctx, userID, clientID, tokenID)
}

func (a NotificationApps) LockForDismiss(ctx context.Context, userID, clientID vo.Id) error {
	return a.apps.LockForDismiss(ctx, userID, clientID)
}

func (a NotificationApps) NotifyEligibility(ctx context.Context, userID, clientID vo.Id, lang string) (model.AppNotifyEligibility, error) {
	return a.apps.NotifyEligibility(ctx, userID, clientID, lang)
}

func (a NotificationApps) NotifyingApps(ctx context.Context, userID vo.Id, lang string) ([]model.AppNotifyFacts, error) {
	return a.apps.NotifyingApps(ctx, userID, lang)
}

package server

import (
	"context"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

type notificationUserSettings interface {
	NotifySettings(ctx context.Context, userID vo.Id) (bool, int, int, error)
	UpdateNotifySettings(ctx context.Context, userID vo.Id, enabled bool, days, hour int) error
}

type notificationUserRepo interface {
	GetByID(ctx context.Context, id vo.Id) (*model.User, error)
	GetTimezone(ctx context.Context, id vo.Id) (string, error)
	GetLanguage(ctx context.Context, id vo.Id) (string, error)
	LockRow(ctx context.Context, userID vo.Id) error
}

var errNotificationUserFactNotWired = errors.New("notification user fact not implemented yet")

// NotificationUsers adapts the user service (the locked settings write) and
// repository to notification.UserFacts.
type NotificationUsers struct {
	settings notificationUserSettings
	repo     notificationUserRepo
}

var _ appnotification.UserFacts = (*NotificationUsers)(nil)

func NewNotificationUsers(settings notificationUserSettings, repo notificationUserRepo) *NotificationUsers {
	return &NotificationUsers{settings: settings, repo: repo}
}

func (n *NotificationUsers) NotifySettings(ctx context.Context, userID vo.Id) (bool, int, int, error) {
	return n.settings.NotifySettings(ctx, userID)
}

func (n *NotificationUsers) UpdateNotifySettings(ctx context.Context, userID vo.Id, enabled bool, days, hour int) error {
	return n.settings.UpdateNotifySettings(ctx, userID, enabled, days, hour)
}

// Location falls back to UTC for an absent or unloadable stored name, like
// the /mcp timezone fallback.
func (n *NotificationUsers) Location(ctx context.Context, userID vo.Id) (*time.Location, error) {
	tz, err := n.repo.GetTimezone(ctx, userID)
	if err != nil {
		return nil, err
	}
	if tz == "" {
		return time.UTC, nil
	}
	loc, lerr := time.LoadLocation(tz)
	if lerr != nil {
		return time.UTC, nil
	}
	return loc, nil
}

func (n *NotificationUsers) Language(ctx context.Context, userID vo.Id) (string, error) {
	return n.repo.GetLanguage(ctx, userID)
}

func (n *NotificationUsers) LockRow(ctx context.Context, userID vo.Id) error {
	return n.repo.LockRow(ctx, userID)
}

func (n *NotificationUsers) Generation(ctx context.Context, userID vo.Id) (int64, error) {
	u, err := n.repo.GetByID(ctx, userID)
	if err != nil {
		return 0, err
	}
	return u.CredentialsGeneration, nil
}

func (n *NotificationUsers) IsActive(ctx context.Context, userID vo.Id) (bool, error) {
	u, err := n.repo.GetByID(ctx, userID)
	if err != nil {
		return false, err
	}
	return u.IsActive, nil
}

// PresenterIsLiveSession is wired by the Telegram linking task, which needs
// the check fenced inside its write.
func (n *NotificationUsers) PresenterIsLiveSession(context.Context, vo.Id, vo.Id) (bool, error) {
	return false, errNotificationUserFactNotWired
}

// UsersToReconcile is wired by the reconciliation task, which adds its query.
func (n *NotificationUsers) UsersToReconcile(context.Context) ([]vo.Id, error) {
	return nil, errNotificationUserFactNotWired
}

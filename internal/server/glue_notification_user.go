package server

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/moneyfmt"
	"github.com/econumo/econumo/internal/shared/vo"
)

type notificationUserSettings interface {
	NotifySettings(ctx context.Context, userID vo.Id) (model.NotifySettings, error)
	UpdateNotifySettings(ctx context.Context, userID vo.Id, apply func(model.NotifySettings) model.NotifySettings) (before, after model.NotifySettings, err error)
	IsLiveSession(ctx context.Context, userID, tokenID vo.Id) (bool, error)
}

type notificationUserRepo interface {
	GetByID(ctx context.Context, id vo.Id) (*model.User, error)
	GetTimezone(ctx context.Context, id vo.Id) (string, error)
	GetLanguage(ctx context.Context, id vo.Id) (string, error)
	LockRow(ctx context.Context, userID vo.Id) error
	ListActiveIDsWithWritableAccounts(ctx context.Context) ([]vo.Id, error)
	HasWritableAccount(ctx context.Context, userID vo.Id) (bool, error)
	IsMarkedForDeletion(ctx context.Context, userID vo.Id) (bool, error)
	ReminderCandidates(ctx context.Context) ([]model.ReminderCandidate, error)
}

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

func (n *NotificationUsers) NotifySettings(ctx context.Context, userID vo.Id) (model.NotifySettings, error) {
	return n.settings.NotifySettings(ctx, userID)
}

func (n *NotificationUsers) UpdateNotifySettings(ctx context.Context, userID vo.Id, apply func(model.NotifySettings) model.NotifySettings) (model.NotifySettings, model.NotifySettings, error) {
	return n.settings.UpdateNotifySettings(ctx, userID, apply)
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

func (n *NotificationUsers) NumberFormat(ctx context.Context, userID vo.Id) (moneyfmt.Recipe, bool, error) {
	u, err := n.repo.GetByID(ctx, userID)
	if err != nil {
		return moneyfmt.Recipe{}, false, err
	}
	r, ok := u.NumberFormat()
	return r, ok, nil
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

func (n *NotificationUsers) PresenterIsLiveSession(ctx context.Context, userID, tokenID vo.Id) (bool, error) {
	return n.settings.IsLiveSession(ctx, userID, tokenID)
}

func (n *NotificationUsers) UsersToReconcile(ctx context.Context) ([]vo.Id, error) {
	return n.repo.ListActiveIDsWithWritableAccounts(ctx)
}

// WriteAccess is the rule the transaction write path applies: an active user
// whose effective access level, with any expiry applied at now, is full. A
// user marked for deletion has none here: they are never reminded.
func (n *NotificationUsers) WriteAccess(ctx context.Context, userID vo.Id, now time.Time) (bool, error) {
	u, err := n.repo.GetByID(ctx, userID)
	if err != nil {
		return false, err
	}
	if !u.IsActive || u.EffectiveAccessLevel(now) != model.AccessLevelFull {
		return false, nil
	}
	marked, err := n.repo.IsMarkedForDeletion(ctx, userID)
	return !marked, err
}

func (n *NotificationUsers) HasWritableAccount(ctx context.Context, userID vo.Id) (bool, error) {
	return n.repo.HasWritableAccount(ctx, userID)
}

func (n *NotificationUsers) ReminderCandidates(ctx context.Context) ([]model.ReminderCandidate, error) {
	return n.repo.ReminderCandidates(ctx)
}

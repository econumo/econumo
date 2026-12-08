package notification

import (
	"context"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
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

// ChargeAppNotify counts one request against the (user, app) budget of scope;
// over the limit it returns the frozen 429 error. With no limiter it allows.
// Every grant of one user for one app shares the budget.
func (s *Service) ChargeAppNotify(scope string, userID, clientID vo.Id) error {
	if s.appLimiter == nil {
		return nil
	}
	return s.appLimiter.Reserve(scope, userID.String()+":"+clientID.String())
}

func appExpiryOutOfRange() error {
	return errs.NewValidation("Validation failed", errs.FieldError{Key: "expiresAt", Message: "Expiry must be in the future and at most 30 days ahead"})
}

// lockAppAccess takes the user row lock before the port's client share lock:
// LockForNotify expects the user row already locked.
func (s *Service) lockAppAccess(ctx context.Context, userID, clientID, tokenID vo.Id) (model.AppNotifyAccess, error) {
	if s.apps == nil {
		return model.AppNotifyAccess{}, errs.NewUnauthorized("Invalid access token")
	}
	if err := s.users.LockRow(ctx, userID); err != nil {
		return model.AppNotifyAccess{}, err
	}
	return s.apps.LockForNotify(ctx, userID, clientID, tokenID)
}

// getApp answers nil when the user has no row of the app under key.
func (s *Service) getApp(ctx context.Context, userID, clientID vo.Id, key string) (*model.Notification, error) {
	n, err := s.repo.GetApp(ctx, userID, clientID, key)
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return nil, nil
	}
	return n, err
}

// SendAppNotification answers the same empty result whether the notification
// was stored, updated, kept dismissed or dropped: the app never learns the
// user's switches.
func (s *Service) SendAppNotification(ctx context.Context, userID, clientID, tokenID vo.Id, req model.SendAppNotificationRequest) (model.AppEmptyResult, error) {
	now := s.clock.Now().UTC().Truncate(time.Second)
	expires := now.Add(AppNotificationDefaultLifetime)
	if req.ExpiresAt != nil {
		at, err := time.ParseInLocation(datetime.Layout, *req.ExpiresAt, time.UTC)
		if err != nil || !at.After(now) || at.After(now.Add(AppNotificationMaxLifetime)) {
			return model.AppEmptyResult{}, appExpiryOutOfRange()
		}
		expires = at
	}
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		access, err := s.lockAppAccess(ctx, userID, clientID, tokenID)
		if err != nil {
			return err
		}
		if err := s.repo.DeleteExpiredAppOf(ctx, userID, clientID, now); err != nil {
			return err
		}
		n, err := s.getApp(ctx, userID, clientID, req.ID)
		if err != nil {
			return err
		}
		// A row of another approval generation cannot normally exist (cleanup
		// runs before every approval change); it is treated as gone.
		if n != nil && !n.App.ApprovalID.Equal(access.ApprovalID) {
			if err := s.repo.DeleteApp(ctx, n.ID); err != nil {
				return err
			}
			n = nil
		}
		if n != nil {
			if n.State == model.NotificationActive {
				_, err := s.repo.UpdateActiveApp(ctx, n.ID, req.Text, req.AppPath(), expires, now)
				return err
			}
			return nil
		}
		if !access.Send && !access.Dot {
			return nil
		}
		ids, err := s.repo.ListActiveAppIDs(ctx, userID, clientID)
		if err != nil {
			return err
		}
		for len(ids) > AppNotificationsPerApp-1 {
			if err := s.repo.DeleteApp(ctx, ids[0]); err != nil {
				return err
			}
			ids = ids[1:]
		}
		fresh := &model.Notification{
			ID: vo.NewId(), UserID: userID, Kind: model.NotificationKindApp, State: model.NotificationActive,
			FirstSeenAt: now, ActivatedAt: &now, UpdatedAt: now,
			App: &model.AppNotificationFacts{ClientID: clientID, ApprovalID: access.ApprovalID, Key: req.ID, Text: req.Text, Path: req.AppPath(), ExpiresAt: expires},
		}
		if err := s.repo.InsertApp(ctx, fresh); err != nil {
			return err
		}
		if model.AppSendEligible(access.Send, access.SendSince, now) {
			return s.createDeliveries(ctx, fresh, now)
		}
		return nil
	})
	if err != nil {
		return model.AppEmptyResult{}, err
	}
	return model.AppEmptyResult{}, nil
}

// ClearAppNotification removes the row under the id in any state, expired or
// not; a message already handed to a provider is not recalled.
func (s *Service) ClearAppNotification(ctx context.Context, userID, clientID, tokenID vo.Id, req model.ClearAppNotificationRequest) (model.AppEmptyResult, error) {
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.lockAppAccess(ctx, userID, clientID, tokenID); err != nil {
			return err
		}
		n, err := s.getApp(ctx, userID, clientID, req.ID)
		if err != nil || n == nil {
			return err
		}
		return s.repo.DeleteApp(ctx, n.ID)
	})
	if err != nil {
		return model.AppEmptyResult{}, err
	}
	return model.AppEmptyResult{}, nil
}

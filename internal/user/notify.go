package user

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) NotifySettings(ctx context.Context, userID vo.Id) (model.NotifySettings, error) {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return model.NotifySettings{}, err
	}
	return u.NotifySettings(), nil
}

// UpdateNotifySettings writes the notification settings under the user row
// lock. The caller validates the ranges.
func (s *Service) UpdateNotifySettings(ctx context.Context, userID vo.Id, settings model.NotifySettings) error {
	_, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.SetNotifySettings(settings, s.repo.NextIdentity, now)
		return nil
	})
	return err
}

package user

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) NotifySettings(ctx context.Context, userID vo.Id) (bool, int, int, error) {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return false, 0, 0, err
	}
	enabled, days, hour := u.NotifySettings()
	return enabled, days, hour, nil
}

// UpdateNotifySettings writes the low-balance warning settings under the user
// row lock. The caller validates the ranges.
func (s *Service) UpdateNotifySettings(ctx context.Context, userID vo.Id, enabled bool, days, hour int) error {
	_, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.SetNotifySettings(enabled, days, hour, s.repo.NextIdentity, now)
		return nil
	})
	return err
}

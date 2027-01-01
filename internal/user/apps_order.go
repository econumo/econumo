package user

import (
	"context"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) GetAppOrder(ctx context.Context, userID vo.Id) ([]string, error) {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	o := u.Option(model.OptionAppsOrder)
	if o == nil || o.Value == nil || *o.Value == "" {
		return nil, nil
	}
	return strings.Split(*o.Value, ","), nil
}

func (s *Service) SetAppOrder(ctx context.Context, userID vo.Id, ids []string) error {
	_, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.SetAppsOrder(strings.Join(ids, ","), s.repo.NextIdentity(), now)
		return nil
	})
	return err
}

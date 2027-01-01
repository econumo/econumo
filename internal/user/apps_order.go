package user

import (
	"context"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// GetAppOrder reads the launcher order saved before apps stood in the account
// folders; nothing writes it any more.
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

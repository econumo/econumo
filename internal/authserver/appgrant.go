package authserver

import (
	"context"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// GrantApp resolves an OAuth token's grant to its client and the client's app
// origin ("" when the client is not embeddable), for the request gate. The
// grant of an inert app is reported gone, so its tokens are refused.
func (s *Service) GrantApp(ctx context.Context, grantID vo.Id) (vo.Id, string, error) {
	g, err := s.repo.GetGrantApp(ctx, grantID)
	if err != nil {
		return vo.Id{}, "", err
	}
	if !s.userInstall && g.AppOrigin != "" && !g.IsGlobal {
		return vo.Id{}, "", errs.NewNotFound("Grant not found")
	}
	return g.ClientID, g.AppOrigin, nil
}

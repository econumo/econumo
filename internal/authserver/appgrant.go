package authserver

import (
	"context"

	"github.com/econumo/econumo/internal/shared/vo"
)

// GrantApp resolves an OAuth token's grant to its client and the client's app
// origin ("" when the client is not embeddable), for the request gate.
func (s *Service) GrantApp(ctx context.Context, grantID vo.Id) (vo.Id, string, error) {
	return s.repo.GetGrantApp(ctx, grantID)
}

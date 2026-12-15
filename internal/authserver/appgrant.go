package authserver

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// GrantApp resolves an OAuth token's grant to its client, the client's app
// origin ("" when the client is not embeddable), its app name and, for an app
// grant, whether its approval is current and what that grants, for the request
// gate. The grant of an inert app, or of one whose manifest does not list this
// server, is reported gone, so its tokens are refused.
func (s *Service) GrantApp(ctx context.Context, grantID vo.Id) (model.GrantApp, error) {
	g, err := s.repo.GetGrantApp(ctx, grantID, s.clock.Now())
	if err != nil {
		return model.GrantApp{}, err
	}
	if g.AppOrigin != "" && (s.inertApp(g.IsGlobal, g.AppOrigin) || !model.IssuersAllow(g.Issuers, s.issuerKey)) {
		return model.GrantApp{}, errs.NewNotFound("Grant not found")
	}
	return g, nil
}

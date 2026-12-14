package authserver

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// SetAppLauncher stores the text an app shows on its own launcher entry. The
// user and client are the calling token's; only a current approved install of
// that pair takes the text, so a token outliving its approval writes nothing.
func (s *Service) SetAppLauncher(ctx context.Context, userID, clientID vo.Id, req model.SetAppLauncherRequest) (model.AppEmptyResult, error) {
	if s.limiter != nil {
		key := userID.String() + ":" + clientID.String()
		if err := s.limiter.Allow(ctx, RateScopeAppLauncher, key); err != nil {
			return model.AppEmptyResult{}, err
		}
		if err := s.limiter.Reserve(RateScopeAppLauncher, key); err != nil {
			return model.AppEmptyResult{}, err
		}
	}
	n, err := s.repo.SetLauncherText(ctx, userID, clientID, model.CleanAppText(req.Text), s.clock.Now().UTC())
	if err != nil {
		return model.AppEmptyResult{}, err
	}
	if n == 0 {
		return model.AppEmptyResult{}, appNotApproved()
	}
	return model.AppEmptyResult{}, nil
}

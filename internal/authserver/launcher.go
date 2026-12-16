package authserver

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// SetAppLauncher stores the text an app shows on its own launcher entry. The
// user, client and token are the calling token's; the text is written under
// the user lock and the client share lock, only while the token's grant holds
// the current approval, so a token outliving its approval writes nothing.
func (s *Service) SetAppLauncher(ctx context.Context, userID, clientID, tokenID vo.Id, req model.SetAppLauncherRequest) (model.AppEmptyResult, error) {
	if s.limiter != nil {
		key := userID.String() + ":" + clientID.String()
		if err := s.limiter.Allow(ctx, RateScopeAppLauncher, key); err != nil {
			return model.AppEmptyResult{}, err
		}
		if err := s.limiter.Reserve(RateScopeAppLauncher, key); err != nil {
			return model.AppEmptyResult{}, err
		}
	}
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.creds.LockForOAuth(ctx, userID); err != nil {
			return err
		}
		if _, _, err := s.lockAppGrant(ctx, userID, clientID, tokenID); err != nil {
			return err
		}
		n, err := s.repo.SetLauncherText(ctx, userID, clientID, model.CleanAppText(req.Text), s.clock.Now().UTC())
		if err != nil {
			return err
		}
		if n == 0 {
			return appNotApproved()
		}
		return nil
	})
	if err != nil {
		return model.AppEmptyResult{}, err
	}
	return model.AppEmptyResult{}, nil
}

package authserver

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// appPlacements is in the order the user sees the apps.
func (s *Service) appPlacements(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error) {
	if s.placer == nil {
		return nil, nil
	}
	return s.placer.AppPlacements(ctx, userID)
}

// MoveApp puts an installed app right after another row of the user's account
// list, or takes it out of its folder.
func (s *Service) MoveApp(ctx context.Context, userID, tokenID vo.Id, req model.MoveAppRequest) (model.AppView, error) {
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppView{}, err
	}
	id, afterID := vo.MustParseId(req.ID), ""
	if req.AfterID != nil {
		afterID = vo.MustParseId(*req.AfterID).String()
	}
	var folderID *vo.Id
	if req.FolderID != nil {
		folder := vo.MustParseId(*req.FolderID)
		folderID = &folder
	}
	reqctx.AddLogAttr(ctx, "client_id", id.String())
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.lockLiveSession(ctx, userID, tokenID); err != nil {
			return err
		}
		if err := s.repo.ShareLockClient(ctx, id); err != nil {
			return fetchError(err)
		}
		c, err := s.visibleApp(ctx, userID, id)
		if err != nil {
			return err
		}
		has, err := s.hasInstalled(ctx, userID, c)
		if err != nil {
			return err
		}
		if !has {
			return appNotInstalled()
		}
		if s.placer == nil {
			return nil
		}
		return s.placer.MoveApp(ctx, userID, id, afterID, folderID)
	})
	if err != nil {
		return model.AppView{}, err
	}
	return s.viewApp(ctx, userID, id)
}

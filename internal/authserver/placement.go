package authserver

import (
	"context"
	"slices"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// installedApps lists the user's installed apps by id, origin and standing
// only, the inert ones included: they keep their places while a switch is off.
// An install row whose permissions no longer decode counts like any other.
func (s *Service) installedApps(ctx context.Context, userID vo.Id) ([]model.OAuthClient, error) {
	apps, err := s.repo.ListVisibleAppRefs(ctx, userID)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.ListUserInstallOrigins(ctx, userID)
	if err != nil {
		return nil, err
	}
	byApp := make(map[vo.Id]*model.OAuthAppInstall, len(rows))
	for _, in := range rows {
		byApp[in.ClientID] = in
	}
	return slices.DeleteFunc(apps, func(c model.OAuthClient) bool { return !installed(&c, byApp[c.ID]) }), nil
}

// placeApp gives an app its place. It runs in the install's transaction, after
// the install row is written and with the user row locked, so that two installs
// cannot both create the apps folder.
func (s *Service) placeApp(ctx context.Context, userID, id vo.Id) error {
	if s.placer == nil {
		return nil
	}
	apps, err := s.installedApps(ctx, userID)
	if err != nil {
		return err
	}
	ids := make([]vo.Id, len(apps))
	for i, a := range apps {
		ids[i] = a.ID
	}
	return s.placer.PlaceApp(ctx, userID, id, ids)
}

// appPlacements is in the order the user sees the apps.
func (s *Service) appPlacements(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error) {
	if s.placer == nil {
		return nil, nil
	}
	return s.placer.AppPlacements(ctx, userID)
}

// MoveApp puts an installed app right after another row of the user's account
// list, or gives one without a place its first.
func (s *Service) MoveApp(ctx context.Context, userID, tokenID vo.Id, req model.MoveAppRequest) (model.AppView, error) {
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppView{}, err
	}
	id, folderID, afterID := vo.MustParseId(req.ID), vo.MustParseId(req.FolderID), ""
	if req.AfterID != nil {
		afterID = vo.MustParseId(*req.AfterID).String()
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

// SetAppOrder serves tabs of the build before apps stood among the accounts:
// it hands the places of the named installed apps out again in the given order.
func (s *Service) SetAppOrder(ctx context.Context, userID, tokenID vo.Id, req model.SetAppOrderRequest) (model.AppEmptyResult, error) {
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppEmptyResult{}, err
	}
	if s.appsDisabled || s.placer == nil {
		return model.AppEmptyResult{}, nil
	}
	return model.AppEmptyResult{}, s.tx.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.lockLiveSession(ctx, userID, tokenID); err != nil {
			return err
		}
		apps, err := s.installedApps(ctx, userID)
		if err != nil {
			return err
		}
		ids := []vo.Id{}
		for _, raw := range req.IDs {
			id, err := vo.ParseId(raw)
			if err != nil {
				continue
			}
			if slices.ContainsFunc(apps, func(a model.OAuthClient) bool { return a.ID.Equal(id) && !s.inert(&a) }) {
				ids = append(ids, id)
			}
		}
		if ids, err = s.shareLockApps(ctx, ids); err != nil {
			return err
		}
		return s.placer.ReorderApps(ctx, userID, ids)
	})
}

// shareLockApps locks the apps against deletion and returns, in the given
// order, those still there. The user lock alone does not keep them: an
// operator's delete locks only the users with an approval or a grant.
func (s *Service) shareLockApps(ctx context.Context, ids []vo.Id) ([]vo.Id, error) {
	gone := map[vo.Id]bool{}
	for _, id := range slices.SortedFunc(slices.Values(ids), func(a, b vo.Id) int { return strings.Compare(a.String(), b.String()) }) {
		if err := s.repo.ShareLockClient(ctx, id); isNotFound(err) {
			gone[id] = true
		} else if err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id vo.Id) bool { return gone[id] }), nil
}

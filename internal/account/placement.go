// App placement use cases: where the embedded apps stand in the user's folders.
// Apps are opaque ids here; the caller knows which ones are installed.
package account

import (
	"cmp"
	"context"
	"slices"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// PlaceApp gives a newly installed app its first place; an app that stands in a
// folder keeps it. installed is the set of the user's installed apps: a
// placement outlives an uninstall, and a place beside an app the user no longer
// sees would look arbitrary. folderName names the folder new apps go to when
// there is none yet.
func (s *Service) PlaceApp(ctx context.Context, userID, appID vo.Id, installed []vo.Id, folderName string) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		folders, err := s.sortedFolders(ctx, userID)
		if err != nil {
			return err
		}
		placements, err := s.folderFirstPlacements(ctx, userID, folders)
		if err != nil {
			return err
		}
		for _, p := range placements {
			if p.AppID.Equal(appID) && p.FolderID != nil {
				return nil
			}
		}

		for _, f := range folders {
			if f.IsApps && f.IsVisible {
				return s.setAppLast(ctx, userID, appID, f.ID)
			}
		}
		visible := visibleFolders(folders)
		for _, p := range slices.Backward(placements) {
			if p.FolderID != nil && visible[*p.FolderID] && slices.Contains(installed, p.AppID) {
				return s.setAppAfter(ctx, userID, appID, p.AppID.String(), *p.FolderID)
			}
		}
		for _, f := range folders {
			if f.IsVisible && f.Name == folderName {
				if err := s.placements.SetAppsFolder(ctx, userID, f.ID); err != nil {
					return err
				}
				return s.setAppLast(ctx, userID, appID, f.ID)
			}
		}

		if len(folders) == 0 {
			// Otherwise the user's first account would land among the apps.
			if _, err := s.createNumberedFolder(ctx, userID, defaultFolderName, false); err != nil {
				return err
			}
		}
		created, err := s.createNumberedFolder(ctx, userID, folderName, true)
		if err != nil {
			return err
		}
		return s.setAppLast(ctx, userID, appID, created.ID)
	})
}

// MoveApp puts the app right after afterID, an account or an app ("" = front,
// unknown = end), in one of the user's folders. An app without a placement gets
// its first one.
func (s *Service) MoveApp(ctx context.Context, userID, appID vo.Id, afterID string, folderID vo.Id) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		folder, err := s.folders.GetByID(ctx, folderID)
		if err != nil {
			return err
		}
		if !folder.UserID.Equal(userID) {
			return errs.NewAccessDenied("Access denied")
		}
		return s.setAppAfter(ctx, userID, appID, afterID, folderID)
	})
}

// ReorderApps hands the places (folder and key) of the named apps that stand in
// visible folders out again in the given order. Every other id is ignored.
func (s *Service) ReorderApps(ctx context.Context, userID vo.Id, ids []vo.Id) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		folders, err := s.sortedFolders(ctx, userID)
		if err != nil {
			return err
		}
		placements, err := s.folderFirstPlacements(ctx, userID, folders)
		if err != nil {
			return err
		}
		visible := visibleFolders(folders)
		var places []model.AppPlacement
		waiting := map[vo.Id]bool{}
		for _, p := range placements {
			if p.FolderID != nil && visible[*p.FolderID] && slices.Contains(ids, p.AppID) {
				places = append(places, p)
				waiting[p.AppID] = true
			}
		}
		now := s.clock.Now()
		for _, id := range ids {
			if !waiting[id] {
				continue
			}
			delete(waiting, id)
			place := places[0]
			places = places[1:]
			if place.AppID.Equal(id) {
				continue
			}
			place.AppID = id
			if err := s.placements.SavePlacement(ctx, userID, place, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// AppPlacements lists the user's placements in the order the user sees them:
// folder position, then key, then id, with the apps without a folder last. Those
// of uninstalled apps are among them.
func (s *Service) AppPlacements(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error) {
	var out []model.AppPlacement
	err := s.tx.WithReadSnapshot(ctx, func(ctx context.Context) error {
		folders, err := s.sortedFolders(ctx, userID)
		if err != nil {
			return err
		}
		out, err = s.folderFirstPlacements(ctx, userID, folders)
		return err
	})
	return out, err
}

// folderFirstPlacements takes the user's folders as sortedFolders returns them.
func (s *Service) folderFirstPlacements(ctx context.Context, userID vo.Id, folders []*model.Folder) ([]model.AppPlacement, error) {
	placements, err := s.placements.PlacementsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	position := make(map[vo.Id]int, len(folders))
	for i, f := range folders {
		position[f.ID] = i
	}
	rank := func(p model.AppPlacement) int {
		if p.FolderID != nil {
			if i, ok := position[*p.FolderID]; ok {
				return i
			}
		}
		return len(folders)
	}
	slices.SortFunc(placements, func(a, b model.AppPlacement) int {
		return cmp.Or(
			cmp.Compare(rank(a), rank(b)),
			cmp.Compare(a.SortKey, b.SortKey),
			cmp.Compare(a.AppID.String(), b.AppID.String()),
		)
	})
	return placements, nil
}

func visibleFolders(folders []*model.Folder) map[vo.Id]bool {
	out := make(map[vo.Id]bool, len(folders))
	for _, f := range folders {
		out[f.ID] = f.IsVisible
	}
	return out
}

func (s *Service) setAppAfter(ctx context.Context, userID, appID vo.Id, afterID string, folderID vo.Id) error {
	accts, err := s.accounts.ListAvailable(ctx, userID)
	if err != nil {
		return err
	}
	items, err := s.orderItems(ctx, userID, accts)
	if err != nil {
		return err
	}
	key, err := s.placeAfter(ctx, userID, appID.String(), afterID, items)
	if err != nil {
		return err
	}
	return s.placements.SavePlacement(ctx, userID, model.AppPlacement{AppID: appID, FolderID: &folderID, SortKey: key}, s.clock.Now())
}

func (s *Service) setAppLast(ctx context.Context, userID, appID, folderID vo.Id) error {
	key, err := s.nextKey(ctx, userID)
	if err != nil {
		return err
	}
	return s.placements.SavePlacement(ctx, userID, model.AppPlacement{AppID: appID, FolderID: &folderID, SortKey: key}, s.clock.Now())
}

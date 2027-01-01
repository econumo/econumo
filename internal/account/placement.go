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

// MoveApp puts the app right after afterID, an account or an app ("" = front,
// unknown = end), in one of the user's folders. A nil folderID takes it out of
// its folder, and afterID is ignored.
func (s *Service) MoveApp(ctx context.Context, userID, appID vo.Id, afterID string, folderID *vo.Id) error {
	if folderID == nil {
		return s.placements.DeletePlacement(ctx, userID, appID)
	}
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		folder, err := s.folders.GetByID(ctx, *folderID)
		if err != nil {
			return err
		}
		if !folder.UserID.Equal(userID) {
			return errs.NewAccessDenied("Access denied")
		}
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
		return s.placements.SavePlacement(ctx, userID, model.AppPlacement{AppID: appID, FolderID: *folderID, SortKey: key}, s.clock.Now())
	})
}

// AppPlacements lists the user's placements in the order the user sees them:
// folder position, then key, then id. Those of uninstalled apps are among them.
func (s *Service) AppPlacements(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error) {
	var (
		folders    []*model.Folder
		placements []model.AppPlacement
	)
	if err := s.tx.WithReadSnapshot(ctx, func(ctx context.Context) error {
		var err error
		if folders, err = s.sortedFolders(ctx, userID); err != nil {
			return err
		}
		placements, err = s.placements.PlacementsByUser(ctx, userID)
		return err
	}); err != nil {
		return nil, err
	}
	position := make(map[vo.Id]int, len(folders))
	for i, f := range folders {
		position[f.ID] = i
	}
	slices.SortFunc(placements, func(a, b model.AppPlacement) int {
		return cmp.Or(
			cmp.Compare(position[a.FolderID], position[b.FolderID]),
			cmp.Compare(a.SortKey, b.SortKey),
			cmp.Compare(a.AppID.String(), b.AppID.String()),
		)
	})
	return placements, nil
}

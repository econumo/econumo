package authserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

var errPlacementNotWired = errors.New("placing the installed apps needs the app placer and the saved app order")

// PlaceInstalledApps is migration:place-apps. Before apps stood among the
// accounts, a launcher showed them in the saved apps_order, the rest by
// creation. Each installed app without a place gets one in that order, whatever
// the switches say now. One transaction per user, so a run that stopped halfway
// goes on with the users it did not reach. Idempotent: an app that stands in a
// folder keeps its place.
func (s *Service) PlaceInstalledApps(ctx context.Context) (int, error) {
	// Failing keeps the step due; passing without the order would lose it.
	if s.placer == nil || s.order == nil {
		return 0, errPlacementNotWired
	}
	users, err := s.repo.ListUsersWithApps(ctx)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, userID := range users {
		n, err := s.placeInstalledApps(ctx, userID)
		if _, corrupt := errs.AsValidation(err); corrupt {
			// A malformed stored id or sort key, which a retry cannot heal, must not
			// stop every boot: this user's apps stay without a place, listed last.
			slog.WarnContext(ctx, "place installed apps: user skipped", "user_id", userID.String(), "err", err)
			continue
		}
		if err != nil {
			return total, fmt.Errorf("place the apps of user %s: %w", userID, err)
		}
		total += n
	}
	return total, nil
}

func (s *Service) placeInstalledApps(ctx context.Context, userID vo.Id) (int, error) {
	n := 0
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		n = 0
		if _, err := s.creds.LockForOAuth(ctx, userID); isNotFound(err) {
			return nil
		} else if err != nil {
			return err
		}
		apps, err := s.installedApps(ctx, userID)
		if err != nil {
			return err
		}
		placements, err := s.placer.AppPlacements(ctx, userID)
		if err != nil {
			return err
		}
		installed := make([]vo.Id, len(apps))
		for i, a := range apps {
			installed[i] = a.ID
		}
		missing := slices.DeleteFunc(slices.Clone(installed), func(id vo.Id) bool {
			return slices.ContainsFunc(placements, func(p model.AppPlacement) bool { return p.AppID.Equal(id) && p.FolderID != nil })
		})
		if len(missing) == 0 {
			return nil
		}
		if missing, err = s.shareLockApps(ctx, missing); err != nil {
			return err
		}
		saved, err := s.order.GetAppOrder(ctx, userID)
		if err != nil {
			return err
		}
		for _, id := range inSavedOrder(missing, saved) {
			if err := s.placer.PlaceApp(ctx, userID, id, installed); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// inSavedOrder puts the ids that saved names first, in its order; the others
// keep theirs.
func inSavedOrder(ids []vo.Id, saved []string) []vo.Id {
	rank := func(id vo.Id) int {
		if i := slices.Index(saved, id.String()); i >= 0 {
			return i
		}
		return len(saved)
	}
	out := slices.Clone(ids)
	slices.SortStableFunc(out, func(a, b vo.Id) int { return rank(a) - rank(b) })
	return out
}

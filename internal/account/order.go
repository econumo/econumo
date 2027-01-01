// The user's one order of accounts and embedded apps. Their keys live in two
// tables but form one key space, so whatever computes a key counts both kinds.
package account

import (
	"cmp"
	"context"
	"slices"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

type orderItem struct {
	sortkey.Item
	isApp bool
}

// orderItems is the user's accounts and placed apps, sorted by key, then id.
// Rows of uninstalled apps are among them: they are harmless siblings.
func (s *Service) orderItems(ctx context.Context, userID vo.Id, accts []*model.Account) ([]orderItem, error) {
	keys, err := s.positions.SortKeysByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	placements, err := s.placements.PlacementsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	items := make([]orderItem, 0, len(accts)+len(placements))
	for _, a := range accts {
		id := a.ID.String()
		items = append(items, orderItem{Item: sortkey.Item{ID: id, Key: keys[id]}})
	}
	for _, p := range placements {
		items = append(items, orderItem{Item: sortkey.Item{ID: p.AppID.String(), Key: p.SortKey}, isApp: true})
	}
	slices.SortFunc(items, func(a, b orderItem) int {
		return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.ID, b.ID))
	})
	return items, nil
}

// placeAfter repairs empty or repeated keys, then returns the key that puts
// movedID right after afterID ("" = front, unknown = end). movedID need not be
// among items, which must be sorted as orderItems returns them.
func (s *Service) placeAfter(ctx context.Context, userID vo.Id, movedID, afterID string, items []orderItem) (sortkey.Key, error) {
	if err := s.repairKeys(ctx, userID, items); err != nil {
		return "", err
	}
	siblings := make([]sortkey.Item, 0, len(items))
	for _, it := range items {
		if it.ID != movedID {
			siblings = append(siblings, it.Item)
		}
	}
	return sortkey.Place(siblings, afterID, sortkey.GrowsUp)
}

// repairKeys gives every row a key of its own, in the current order, in the
// tables and in items. Legacy accounts can have no accounts_options row, hence
// no key, and two writes at once can have picked the same next key; no key fits
// between such rows, so a move anchored on one would land after all of them.
func (s *Service) repairKeys(ctx context.Context, userID vo.Id, items []orderItem) error {
	broken := false
	order := make([]string, 0, len(items))
	for i, it := range items {
		broken = broken || it.Key == "" || (i > 0 && it.Key == items[i-1].Key)
		order = append(order, it.ID)
	}
	if !broken {
		return nil
	}
	changed, err := sortkey.Resequence(items, order, func(i orderItem) sortkey.Item { return i.Item }, sortkey.GrowsUp)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	for i := range items {
		key, ok := changed[items[i].ID]
		if !ok {
			continue
		}
		id, err := vo.ParseId(items[i].ID)
		if err != nil {
			return err
		}
		if items[i].isApp {
			err = s.placements.SavePlacementKey(ctx, userID, id, key, now)
		} else {
			err = s.positions.SaveSortKey(ctx, id, userID, key, now)
		}
		if err != nil {
			return err
		}
		items[i].Key = key
	}
	return nil
}

// nextKey is past every key of the user, of either kind.
func (s *Service) nextKey(ctx context.Context, userID vo.Id) (sortkey.Key, error) {
	keys, err := s.positions.SortKeysByUser(ctx, userID)
	if err != nil {
		return "", err
	}
	placements, err := s.placements.PlacementsByUser(ctx, userID)
	if err != nil {
		return "", err
	}
	var last sortkey.Key
	for _, k := range keys {
		last = max(last, k)
	}
	for _, p := range placements {
		last = max(last, p.SortKey)
	}
	return sortkey.Between(last, "")
}

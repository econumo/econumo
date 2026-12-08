// Create use case: create a category.
package category

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

// CreateCategory creates a category for the current user and returns it.
//
// New-category position = count(user's existing categories); the new category is
// active with created/updated = now.
func (s *Service) CreateCategory(ctx context.Context, userID vo.Id, req model.CreateCategoryRequest) (*model.CreateCategoryResult, error) {
	id := vo.NewId()
	name, err := newCategoryName(req.Name)
	if err != nil {
		return nil, err
	}
	typ, err := newCategoryType(req.Type)
	if err != nil {
		return nil, err
	}
	iconVal := model.DefaultIcon
	if req.Icon != nil && *req.Icon != "" {
		iconVal = *req.Icon
	}
	icon, err := newIcon(iconVal)
	if err != nil {
		return nil, err
	}

	// accountId, when present, selects which user owns the new category: an
	// account may belong to a connected user, and a category added in the context
	// of a shared account is owned by the ACCOUNT OWNER, gated by an owner/admin
	// access check. Absent accountId -> owned by the caller.
	ownerID := userID
	if req.AccountId != nil && *req.AccountId != "" {
		accountID, perr := vo.ParseId(*req.AccountId)
		if perr != nil {
			return nil, perr
		}
		resolved, aerr := s.resolveAccountOwner(ctx, userID, accountID)
		if aerr != nil {
			return nil, aerr
		}
		ownerID = resolved
	}

	var created *model.Category
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		cats, cerr := s.repo.ListByOwner(ctx, ownerID)
		if cerr != nil {
			return cerr
		}
		key, kerr := sortkey.Append(cats, categoryItem, sortkey.GrowsUp)
		if kerr != nil {
			return kerr
		}
		now := s.clock.Now()
		c := model.NewCategory(id, ownerID, name, typ, icon, now)
		c.SetSortKey(key)
		if serr := s.repo.Save(ctx, c); serr != nil {
			return serr
		}
		if s.icons != nil && icon == model.PlaceholderIcon {
			s.icons.CategoryCreated(ctx, ownerID, id)
		}
		// Pinned because the list read that builds the response runs after the
		// commit and can still fail; a resend then learns the id from the replay.
		reqctx.SetIdempotencyResource(ctx, id.String())
		reqctx.PinIdempotency(ctx)
		created = c
		return nil
	}); err != nil {
		return nil, err
	}

	item, err := s.itemResult(ctx, ownerID, created)
	if err != nil {
		return nil, err
	}
	return &model.CreateCategoryResult{Item: item}, nil
}

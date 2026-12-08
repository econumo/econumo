package tag

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

// CreateTag adds a tag at the end of the owner's list.
func (s *Service) CreateTag(ctx context.Context, userID vo.Id, req model.CreateTagRequest) (*model.CreateTagResult, error) {
	id := vo.NewId()
	name, err := newTagName(req.Name)
	if err != nil {
		return nil, err
	}

	// accountId, when present, selects which user owns the new tag: a tag added
	// in the context of a shared account is owned by the ACCOUNT OWNER, gated by
	// an owner/admin access check. Absent accountId -> owned by the caller.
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

	var created *model.Tag
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if uerr := s.ensureNameUnique(ctx, ownerID, name, vo.Id{}); uerr != nil {
			return uerr
		}

		rows, cerr := s.repo.ListByOwner(ctx, ownerID)
		if cerr != nil {
			return cerr
		}
		key, kerr := sortkey.Append(rows, tagItem, sortkey.GrowsUp)
		if kerr != nil {
			return kerr
		}
		now := s.clock.Now()
		t := model.NewTag(id, ownerID, name, now)
		t.SetSortKey(key)
		if serr := s.repo.Save(ctx, t); serr != nil {
			return serr
		}
		// Pinned because the list read that builds the response runs after the
		// commit and can still fail; a resend then learns the id from the replay.
		reqctx.SetIdempotencyResource(ctx, id.String())
		reqctx.PinIdempotency(ctx)
		created = t
		return nil
	}); err != nil {
		return nil, err
	}

	item, err := s.itemResult(ctx, ownerID, created)
	if err != nil {
		return nil, err
	}
	return &model.CreateTagResult{Item: item}, nil
}

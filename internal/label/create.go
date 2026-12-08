package label

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

// CreateLabel adds a label at the end of the owner's list.
func (s *Service) CreateLabel(ctx context.Context, userID vo.Id, req model.CreateLabelRequest) (*model.CreateLabelResult, error) {
	id := vo.NewId()
	name, err := newLabelName(req.Name)
	if err != nil {
		return nil, err
	}

	// accountId, when present, selects which user owns the new label: a label
	// added in the context of a shared account is owned by the ACCOUNT OWNER,
	// gated by an owner/admin access check. Absent accountId -> owned by the
	// caller.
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

	var created *model.Label
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if uerr := s.ensureNameUnique(ctx, ownerID, name, vo.Id{}); uerr != nil {
			return uerr
		}

		rows, cerr := s.repo.ListByOwner(ctx, ownerID)
		if cerr != nil {
			return cerr
		}
		key, kerr := sortkey.Append(rows, labelItem, sortkey.GrowsUp)
		if kerr != nil {
			return kerr
		}
		now := s.clock.Now()
		l := model.NewLabel(id, ownerID, name, now)
		l.SetSortKey(key)
		if serr := s.repo.Save(ctx, l); serr != nil {
			return serr
		}
		// Pinned because the list read that builds the response runs after the
		// commit and can still fail; a resend then learns the id from the replay.
		reqctx.SetIdempotencyResource(ctx, id.String())
		reqctx.PinIdempotency(ctx)
		created = l
		return nil
	}); err != nil {
		return nil, err
	}

	item, err := s.itemResult(ctx, ownerID, created)
	if err != nil {
		return nil, err
	}
	return &model.CreateLabelResult{Item: item}, nil
}

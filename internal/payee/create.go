package payee

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

// CreatePayee adds a payee at the end of the owner's list.
func (s *Service) CreatePayee(ctx context.Context, userID vo.Id, req model.CreatePayeeRequest) (*model.CreatePayeeResult, error) {
	id := vo.NewId()
	name, err := newPayeeName(req.Name)
	if err != nil {
		return nil, err
	}

	// accountId, when present, selects which user owns the new payee: a payee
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

	var created *model.Payee
	if err := s.tx.WithTx(ctx, func(txCtx context.Context) error {
		if lerr := s.repo.LockOwner(txCtx, ownerID); lerr != nil {
			return lerr
		}
		if uerr := s.ensureNameUnique(txCtx, ownerID, name, vo.Id{}); uerr != nil {
			return uerr
		}

		rows, cerr := s.repo.ListByOwner(txCtx, ownerID)
		if cerr != nil {
			return cerr
		}
		key, kerr := sortkey.Append(rows, payeeItem, sortkey.GrowsUp)
		if kerr != nil {
			return kerr
		}
		now := s.clock.Now()
		p := model.NewPayee(id, ownerID, name, now)
		p.SetSortKey(key)
		if serr := s.repo.Save(txCtx, p); serr != nil {
			return serr
		}
		// Pinned because the list read that builds the response runs after the
		// commit and can still fail; a resend then learns the id from the replay.
		reqctx.SetIdempotencyResource(txCtx, id.String())
		reqctx.PinIdempotency(txCtx)
		created = p
		return nil
	}); err != nil {
		return nil, err
	}

	item, err := s.itemResult(ctx, ownerID, created)
	if err != nil {
		return nil, err
	}
	return &model.CreatePayeeResult{Item: item}, nil
}

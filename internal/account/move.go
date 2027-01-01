// Move use case: reposition one account and set which folder it lives in.
package account

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
)

// MoveAccount places the account immediately after req.AfterId, an account or an
// app (nil = first), and moves it into req.FolderId (nil = no folder), removing
// it from any other of the user's folders. An account the user cannot see is
// ignored rather than rejected, matching the endpoint this replaces.
//
// Both the ordering key and the folder membership are per-user, so a shared
// account can sit in a different slot and folder for each participant. The
// response list is rebuilt INSIDE the transaction, unlike the endpoint this
// replaces, so it can never observe a partially applied move.
func (s *Service) MoveAccount(ctx context.Context, userID vo.Id, req model.MoveAccountRequest) (*model.MoveAccountResult, error) {
	accountID, err := vo.ParseId(req.Id)
	if err != nil {
		return nil, err
	}
	var targetFolder *vo.Id
	if req.FolderId != nil {
		fid, ferr := vo.ParseId(*req.FolderId)
		if ferr != nil {
			return nil, ferr
		}
		targetFolder = &fid
	}
	afterID := ""
	if req.AfterId != nil {
		afterID = *req.AfterId
	}

	var items []model.AccountResult
	moved := false
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		accts, aerr := s.accounts.ListAvailable(ctx, userID)
		if aerr != nil {
			return aerr
		}
		visible := false
		for _, a := range accts {
			if a.ID.Equal(accountID) {
				visible = true
				break
			}
		}
		if visible {
			if merr := s.setAccountFolder(ctx, userID, accountID, targetFolder); merr != nil {
				return merr
			}
			if kerr := s.reorderAccount(ctx, userID, accountID, afterID, accts); kerr != nil {
				return kerr
			}
			moved = true
		}
		built, berr := s.buildAccountList(ctx, userID, false)
		if berr != nil {
			return berr
		}
		items = built
		return nil
	}); err != nil {
		return nil, err
	}
	// An id the caller cannot see is a silent no-op: it names no resource.
	if moved {
		activity.ReportCommitted(ctx, s.tx, activity.SubjectAccount, accountID)
	}
	return &model.MoveAccountResult{Items: items}, nil
}

// setAccountFolder makes target the ONLY one of the user's folders holding the
// account; a nil target removes it from all of them.
func (s *Service) setAccountFolder(ctx context.Context, userID, accountID vo.Id, target *vo.Id) error {
	folders, err := s.folders.ListByUser(ctx, userID)
	if err != nil {
		return err
	}
	memberships, err := s.memberships.MembershipsByUser(ctx, userID)
	if err != nil {
		return err
	}
	for _, f := range folders {
		contains := false
		for _, aid := range memberships[f.ID.String()] {
			if aid == accountID.String() {
				contains = true
				break
			}
		}
		wanted := target != nil && f.ID.Equal(*target)
		switch {
		case wanted && !contains:
			if aerr := s.memberships.AddAccount(ctx, f.ID, accountID); aerr != nil {
				return aerr
			}
		case !wanted && contains:
			if rerr := s.memberships.RemoveAccount(ctx, f.ID, accountID); rerr != nil {
				return rerr
			}
		}
	}
	return nil
}

// reorderAccount gives the account its new per-user key. No other row is
// written, unless the order needed a repair first.
func (s *Service) reorderAccount(ctx context.Context, userID, accountID vo.Id, afterID string, accts []*model.Account) error {
	items, err := s.orderItems(ctx, userID, accts)
	if err != nil {
		return err
	}
	key, err := s.placeAfter(ctx, userID, accountID.String(), afterID, items)
	if err != nil {
		return err
	}
	return s.positions.SaveSortKey(ctx, accountID, userID, key, s.clock.Now())
}

package recurring

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) CompleteRecurringTransaction(ctx context.Context, userID vo.Id, req model.CompleteRecurringTransactionRequest) (*model.CompleteRecurringTransactionResult, error) {
	item, err := s.changeStatus(ctx, userID, req.Id, (*model.RecurringTransaction).Complete)
	if err != nil {
		return nil, err
	}
	return &model.CompleteRecurringTransactionResult{Item: item}, nil
}

func (s *Service) UncompleteRecurringTransaction(ctx context.Context, userID vo.Id, req model.UncompleteRecurringTransactionRequest) (*model.UncompleteRecurringTransactionResult, error) {
	item, err := s.changeStatus(ctx, userID, req.Id, (*model.RecurringTransaction).Uncomplete)
	if err != nil {
		return nil, err
	}
	return &model.UncompleteRecurringTransactionResult{Item: item}, nil
}

func (s *Service) changeStatus(ctx context.Context, userID vo.Id, rawID string, change func(*model.RecurringTransaction, time.Time)) (model.RecurringTransactionResult, error) {
	id, err := vo.ParseId(rawID)
	if err != nil {
		return model.RecurringTransactionResult{}, err
	}
	var rt *model.RecurringTransaction
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if lerr := s.repo.LockRow(ctx, id); lerr != nil {
			return lerr
		}
		var gerr error
		rt, gerr = s.repo.GetByID(ctx, id)
		if gerr != nil {
			return gerr
		}
		if aerr := s.checkWriteAccess(ctx, userID, rt.AccountID); aerr != nil {
			return aerr
		}
		change(rt, s.clock.Now())
		if serr := s.repo.Save(ctx, rt); serr != nil {
			return serr
		}
		labelIDs, lerr := s.labelIDsFor(ctx, rt.ID)
		if lerr != nil {
			return lerr
		}
		rt.LabelIDs = labelIDs
		return nil
	}); err != nil {
		return model.RecurringTransactionResult{}, err
	}
	return toResult(rt, labelIDStrings(rt.LabelIDs)), nil
}

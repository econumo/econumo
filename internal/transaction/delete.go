package transaction

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// DeleteTransaction deletes the transaction and returns it (the deleted item)
// plus the refreshed account list. Write access is checked on the transaction's
// account; non-access yields a ValidationError
// ("transaction.transaction.not_available").
func (s *Service) DeleteTransaction(ctx context.Context, userID vo.Id, req model.DeleteTransactionRequest) (*model.DeleteTransactionResult, error) {
	id, err := vo.ParseId(req.Id)
	if err != nil {
		return nil, err
	}

	var item model.TransactionResult
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		t, gerr := s.repo.GetByID(ctx, id)
		if gerr != nil {
			return gerr
		}
		if aerr := s.checkStoredWriteAccess(ctx, userID, t); aerr != nil {
			return aerr
		}
		// Read again under the row lock: an edit committed since the read
		// above may have pointed the transfer at an account the caller cannot
		// write to.
		if t, gerr = s.lockAndReread(ctx, userID, id); gerr != nil {
			return gerr
		}
		// Fetched BEFORE Delete: the transactions_labels rows cascade away with
		// the transaction, so reading labels after the delete would always come
		// back empty even for a transaction that had them.
		labels, lerr := s.repo.LabelsByTransactionIDs(ctx, []vo.Id{id})
		if lerr != nil {
			return lerr
		}
		if derr := s.repo.Delete(ctx, id); derr != nil {
			return derr
		}
		// §5a: the removed flow moved any deleted party's balance off zero, so
		// re-pin it with an offsetting correction dated where the flow used to
		// sit. Live accounts are a no-op. Inside this WithTx, so the delete and
		// its corrections commit together.
		for _, acctID := range partySet(t) {
			if zerr := s.zeroer.ZeroDeleted(ctx, acctID, t.SpentAt, correctionDeletedTx); zerr != nil {
				return zerr
			}
		}
		// Before the commit, while the row is locked: once it is released the
		// author's account can be deleted, and the saved write would answer an
		// error.
		var ierr error
		if item, ierr = s.toResult(ctx, t, labels[id.String()]); ierr != nil {
			return ierr
		}
		reqctx.PinIdempotency(ctx)
		return nil
	}); err != nil {
		return nil, err
	}
	activity.ReportCommitted(ctx, s.tx, activity.SubjectTransaction, id)

	accounts, err := s.accountListEmbed(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &model.DeleteTransactionResult{Item: item, Accounts: accounts}, nil
}

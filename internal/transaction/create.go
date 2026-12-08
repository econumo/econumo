package transaction

import (
	"context"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// CreateTransaction creates a transaction for the current user and returns it
// plus the refreshed account list (balances updated). The user must have write
// access to the account: they own it, or hold an admin/user grant on it (see
// checkWriteAccess).
func (s *Service) CreateTransaction(ctx context.Context, userID vo.Id, req model.CreateTransactionRequest) (*model.CreateTransactionResult, error) {
	return s.createTransaction(ctx, userID, req, nil)
}

// CreateTransactionFromRecurring is CreateTransaction with the originating
// template recorded on the row. It is a separate method rather than a field on
// CreateTransactionRequest so provenance stays server-controlled: no REST or MCP
// client can claim a transaction came from a template it did not.
func (s *Service) CreateTransactionFromRecurring(ctx context.Context, userID vo.Id, req model.CreateTransactionRequest, recurringID vo.Id) (*model.CreateTransactionResult, error) {
	return s.createTransaction(ctx, userID, req, &recurringID)
}

func (s *Service) createTransaction(ctx context.Context, userID vo.Id, req model.CreateTransactionRequest, recurringID *vo.Id) (*model.CreateTransactionResult, error) {
	// req.Id is the operation/idempotency id; the entity id is freshly minted.
	// A blank one opts out of the operation guard (Idempotency-Key covers it).
	var opID vo.Id
	guarded := strings.TrimSpace(req.Id) != ""
	if guarded {
		var perr error
		if opID, perr = vo.ParseId(req.Id); perr != nil {
			return nil, perr
		}
	}
	id := vo.NewId()
	typ, err := parseType(req.Type)
	if err != nil {
		return nil, err
	}
	accountID, err := vo.ParseId(req.AccountId)
	if err != nil {
		return nil, err
	}
	spentAt, err := parseSpentAt(req.Date)
	if err != nil {
		return nil, err
	}
	description := ""
	if req.Description != nil {
		description = *req.Description
	}
	if err := model.ValidateDescription(description); err != nil {
		return nil, err
	}

	var created *model.Transaction
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if aerr := s.checkWriteAccess(ctx, userID, accountID, "account.account.not_available"); aerr != nil {
			return aerr
		}
		if guarded {
			already, cerr := s.ops.Claim(ctx, opID, s.clock.Now())
			if cerr != nil {
				return cerr
			}
			if already {
				return &errs.ValidationError{Msg: "Operation is locked", MsgCode: errs.CodeOperationLocked}
			}
		}
		now := s.clock.Now()
		st, berr := buildState(id, userID, typ, accountID, req.Amount.String(),
			req.AmountRecipient.StrPtr(), req.AccountRecipientId, req.CategoryId, req.PayeeId, req.TagId,
			description, spentAt, now)
		if berr != nil {
			return berr
		}
		st.RecurringID = recurringID
		if nerr := s.normalizeTransferAmounts(ctx, &st); nerr != nil {
			return nerr
		}
		if rerr := s.checkReferences(ctx, userID, &st, req.LabelIds, nil); rerr != nil {
			return rerr
		}
		// After checkReferences, which is where the recipient's write access is
		// verified — the deleted state of an account the caller may not write to
		// must stay invisible to them.
		if derr := s.rejectDeletedParties(ctx, &st); derr != nil {
			return derr
		}
		t := model.New(st)
		if serr := s.repo.Save(ctx, t); serr != nil {
			return serr
		}
		if lerr := s.repo.ReplaceLabels(ctx, t.ID, t.LabelIDs); lerr != nil {
			return lerr
		}
		if guarded {
			if merr := s.ops.MarkHandled(ctx, opID, now); merr != nil {
				return merr
			}
		}
		reqctx.SetIdempotencyResource(ctx, t.ID.String())
		reqctx.PinIdempotency(ctx)
		created = t
		return nil
	}); err != nil {
		return nil, err
	}
	activity.ReportCommitted(ctx, s.tx, activity.SubjectTransaction, created.ID)

	item, err := s.toResult(ctx, created, labelIDStrings(created.LabelIDs))
	if err != nil {
		return nil, err
	}
	accounts, err := s.accountListEmbed(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &model.CreateTransactionResult{Item: item, Accounts: accounts}, nil
}

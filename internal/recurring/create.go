package recurring

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) CreateRecurringTransaction(ctx context.Context, userID vo.Id, req model.CreateRecurringTransactionRequest) (*model.CreateRecurringTransactionResult, error) {
	st, err := s.buildState(req.Type, req.AccountId, req.AccountRecipientId, req.Amount.String(),
		req.CategoryId, req.PayeeId, req.TagId, req.Description, req.Schedule, req.NextPaymentAt)
	if err != nil {
		return nil, err
	}
	if err := model.ValidateDescription(st.Description); err != nil {
		return nil, err
	}
	sourceTxID, err := parseOptID(req.SourceTransactionId)
	if err != nil {
		return nil, err
	}
	if st.EndsAt, err = req.EndsAtValue(); err != nil {
		return nil, endsAtInvalid()
	}
	st.ID = vo.NewId()
	st.UserID = userID

	var created *model.RecurringTransaction
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if aerr := s.checkWriteAccess(ctx, userID, st.AccountID); aerr != nil {
			return aerr
		}
		now := s.clock.Now()
		st.CreatedAt = now
		if !st.Type.IsTransfer() {
			ownerID, operr := s.accounts.AccountOwner(ctx, st.AccountID)
			if operr != nil {
				return &errs.ValidationError{Msg: "account.account.not_available", MsgCode: errs.CodeTransactionAccountNotAvailable}
			}
			ids, lerr := s.resolveLabels(ctx, ownerID, req.LabelIds)
			if lerr != nil {
				return lerr
			}
			st.LabelIDs = ids
			if cerr := s.checkCategoryKind(ctx, ownerID, st.Type, st.CategoryID, nil); cerr != nil {
				return cerr
			}
		}
		created = model.NewRecurringTransaction(st)
		if created.EndsBeforeNextPayment() {
			return errs.NewValidation("Validation failed", errs.FieldError{
				Key: "endsAt", Message: "The end date must be on or after the next payment.", Code: errs.CodeRecurringEndsBeforeNextPayment,
			})
		}
		if serr := s.repo.Save(ctx, created); serr != nil {
			return serr
		}
		if lerr := s.repo.ReplaceLabels(ctx, created.ID, created.LabelIDs); lerr != nil {
			return lerr
		}
		// created FROM an existing transaction: attach the source as the series'
		// first instance, atomically with the template itself
		if sourceTxID != nil {
			if lerr := s.creator.LinkTransactionToRecurring(ctx, userID, *sourceTxID, created.ID); lerr != nil {
				return lerr
			}
		}
		reqctx.SetIdempotencyResource(ctx, created.ID.String())
		reqctx.PinIdempotency(ctx)
		return nil
	}); err != nil {
		return nil, err
	}
	return &model.CreateRecurringTransactionResult{Item: toResult(created, labelIDStrings(created.LabelIDs))}, nil
}

// buildState parses and validates the shared create/update payload into a
// RecurringNewState (ID/UserID/CreatedAt left for the caller).
func (s *Service) buildState(typAlias, accountID string, accountRecipID *string, amount string,
	categoryID, payeeID, tagID *string, description *string, schedule, nextPaymentAt string) (model.RecurringNewState, error) {
	var st model.RecurringNewState

	typ, err := parseType(typAlias)
	if err != nil {
		return st, err
	}
	accID, err := vo.ParseId(accountID)
	if err != nil {
		return st, err
	}
	sched, ok := model.ParseRecurringSchedule(schedule)
	if !ok {
		return st, errs.NewValidation("Validation failed", errs.FieldError{Key: "schedule", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
	}
	nextAt, err := time.Parse(datetime.Layout, nextPaymentAt)
	if err != nil {
		return st, errs.NewValidation("Validation failed", errs.FieldError{Key: "nextPaymentAt", Message: "This value is not a valid datetime.", Code: errs.CodeInvalidDatetime})
	}
	// PostgreSQL's TIMESTAMP(0) rounds a fraction while responses drop it: a
	// value sent back as expectedNextPaymentAt must match what was stored
	nextAt = nextAt.Truncate(time.Second)
	recip, err := parseOptID(accountRecipID)
	if err != nil {
		return st, err
	}
	if typ.IsTransfer() && recip == nil {
		return st, errs.NewValidation("Validation failed", errs.FieldError{Key: "accountRecipientId", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	cat, err := parseOptID(categoryID)
	if err != nil {
		return st, err
	}
	payee, err := parseOptID(payeeID)
	if err != nil {
		return st, err
	}
	tag, err := parseOptID(tagID)
	if err != nil {
		return st, err
	}

	st.Type = typ
	st.AccountID = accID
	st.AccountRecipID = recip
	st.Amount = vo.NewDecimal(amount).String()
	st.CategoryID = cat
	st.PayeeID = payee
	st.TagID = tag
	if description != nil {
		st.Description = *description
	}
	st.Schedule = sched
	st.NextPaymentAt = nextAt
	return st, nil
}

func endsAtInvalid() error {
	return errs.NewValidation("Validation failed", errs.FieldError{Key: "endsAt", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
}

func parseOptID(s *string) (*vo.Id, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	id, err := vo.ParseId(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

package transaction

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// parseSpentAt parses the wire date ("Y-m-d H:i:s").
func parseSpentAt(v string) (time.Time, error) {
	t, err := time.Parse(datetime.Layout, v)
	if err != nil {
		return time.Time{}, errs.NewValidation("Validation failed",
			errs.FieldError{Key: "date", Message: "Invalid date format, expected Y-m-d H:i:s", Code: errs.CodeInvalidDatetimeFormat})
	}
	return t, nil
}

// UpdateTransaction applies a full update to the transaction (access required on
// the target account) and returns it plus the refreshed account list. This is
// the REST contract: req.LabelIds fully replaces the label set, same as
// categoryId/payeeId/tagId (omitting it clears). It is a hand edit: any change
// is reported to the HandEditListener.
func (s *Service) UpdateTransaction(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error) {
	return s.updateTransaction(ctx, userID, req, updateMode{handEdit: true})
}

// UpdateTransactionPreservingLabels is UpdateTransaction except the
// transaction's existing labels are left exactly as they are, instead of
// being replaced by req.LabelIds. Used by the MCP update_transaction tool
// only when the caller omits its label_ids argument: routing an omitted
// value through the normal full-replace path would read the JSON zero value
// as "clear every label" and silently delete them. When the caller supplies
// label_ids (including an explicit empty list), MCP calls plain
// UpdateTransaction instead.
func (s *Service) UpdateTransactionPreservingLabels(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error) {
	return s.updateTransaction(ctx, userID, req, updateMode{preserveLabels: true, handEdit: true})
}

// AutomatedUpdateTransaction and AutomatedUpdateTransactionPreservingLabels
// are the same writes made by automation on the user's behalf (the importer's
// rules, accepted suggestions and AI): they are not hand edits, so nothing is
// reported to the HandEditListener.
func (s *Service) AutomatedUpdateTransaction(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error) {
	return s.updateTransaction(ctx, userID, req, updateMode{})
}

func (s *Service) AutomatedUpdateTransactionPreservingLabels(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error) {
	return s.updateTransaction(ctx, userID, req, updateMode{preserveLabels: true})
}

type updateMode struct {
	preserveLabels bool
	handEdit       bool
}

func (s *Service) updateTransaction(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest, mode updateMode) (*model.UpdateTransactionResult, error) {
	id, err := vo.ParseId(req.Id)
	if err != nil {
		return nil, err
	}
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

	var item model.TransactionResult
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if aerr := s.checkWriteAccess(ctx, userID, accountID, "account.account.not_available"); aerr != nil {
			return aerr
		}
		t, gerr := s.repo.GetByID(ctx, id)
		if gerr != nil {
			return gerr
		}
		// The row being mutated must ALSO be on an account the caller may write to
		// — otherwise a valid transaction UUID plus any account the caller owns
		// would let them overwrite and relocate a stranger's transaction.
		if aerr := s.checkStoredWriteAccess(ctx, userID, t); aerr != nil {
			return aerr
		}
		// A hand edit compares the stored row with what it writes: the row lock
		// makes it read what a concurrent writer (the import AI job, which
		// holds the same lock) committed instead of a stale row. Taken only
		// once the plain read above has shown the row is the caller's to edit.
		if mode.handEdit {
			if t, gerr = s.lockAndReread(ctx, userID, id); gerr != nil {
				return gerr
			}
		}
		// A note stored before the cap (SQLite never limited it) is kept as
		// long as the edit leaves it alone, so the row stays editable and
		// the importer's own updates of it still succeed.
		if description != t.Description {
			if verr := model.ValidateDescription(description); verr != nil {
				return verr
			}
		}
		labelIDs := req.LabelIds
		var stored []string
		if mode.preserveLabels || mode.handEdit {
			// The persisted labels: a hand edit compares them with what it
			// writes, and the preserving path seeds with them (not
			// req.LabelIds, which its caller never populates), so
			// checkReferences's full replace below ends up replacing the label
			// set with itself — a true no-op — rather than clearing it.
			existing, lerr := s.repo.LabelsByTransactionIDs(ctx, []vo.Id{id})
			if lerr != nil {
				return lerr
			}
			stored = existing[id.String()]
			if mode.preserveLabels {
				labelIDs = stored
			}
		}
		now := s.clock.Now()
		st, berr := buildState(id, userID, typ, accountID, req.Amount.String(),
			req.AmountRecipient.StrPtr(), req.AccountRecipientId, req.CategoryId, req.PayeeId, req.TagId,
			description, spentAt, now)
		if berr != nil {
			return berr
		}
		if nerr := s.normalizeTransferAmounts(ctx, &st); nerr != nil {
			return nerr
		}
		if rerr := s.checkReferences(ctx, userID, &st, labelIDs, t); rerr != nil {
			return rerr
		}
		// §5a: an edit may REMOVE a deleted account from the transaction but not
		// INTRODUCE one, so only the accounts newly joining the set are guarded.
		// As in create, this runs after every write-access check.
		oldParties := partySet(t)
		oldSpentAt := t.SpentAt
		before := carriedOf(t, stored)
		for _, p := range stateParties(&st) {
			if containsID(oldParties, p.id) {
				continue
			}
			if derr := s.rejectDeletedAccount(ctx, p); derr != nil {
				return derr
			}
		}
		t.Update(st, now)
		if serr := s.repo.Save(ctx, t); serr != nil {
			return serr
		}
		if lerr := s.repo.ReplaceLabels(ctx, t.ID, t.LabelIDs); lerr != nil {
			return lerr
		}
		if mode.handEdit {
			if herr := s.reportHandEdit(ctx, t, before, labelIDStrings(t.LabelIDs)); herr != nil {
				return herr
			}
		}
		// Re-zero every deleted account the edit could have moved. An account
		// that is still a party takes the NEW spent_at; one the edit swapped out
		// takes the old one, so the offsetting correction lands in the month the
		// removed flow left. A date-only move changes no total, so the re-zero
		// finds no residue and writes nothing.
		newParties := partySet(t)
		for _, id := range unionIDs(oldParties, newParties) {
			spentAt := oldSpentAt
			if containsID(newParties, id) {
				spentAt = t.SpentAt
			}
			if zerr := s.zeroer.ZeroDeleted(ctx, id, spentAt, correctionEditedTx); zerr != nil {
				return zerr
			}
		}
		// Before the commit, while the row is locked: once it is released the
		// author's account can be deleted, and the saved write would answer an
		// error.
		var ierr error
		if item, ierr = s.toResult(ctx, t, labelIDStrings(t.LabelIDs)); ierr != nil {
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
	return &model.UpdateTransactionResult{Item: item, Accounts: accounts}, nil
}

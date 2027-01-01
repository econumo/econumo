// Create use case: create an account, optionally seeding its balance via a
// correction transaction, and place it in a folder.
package account

import (
	"context"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// CreateAccount creates an account for the current user and returns {item}.
//
// Steps inside one tx: resolve the folder (the requested one, which must be
// owned by the user, or a default one for the user's first account); compute the
// key past every account and app; create the account + its accounts_options row
// and put it in the folder; if the requested balance is non-zero, write a
// balance-correction transaction dated at the account's creation time; record
// the account id on the Idempotency-Key. Returns {item} only (no accounts list).
func (s *Service) CreateAccount(ctx context.Context, userID vo.Id, req model.CreateAccountRequest) (*model.CreateAccountResult, error) {
	id := vo.NewId()
	name, err := newAccountName(req.Name)
	if err != nil {
		return nil, err
	}
	currencyID, err := vo.ParseId(req.CurrencyId)
	if err != nil {
		return nil, err
	}
	if err := s.currency.EnsureUsable(ctx, userID.String(), currencyID.String()); err != nil {
		return nil, err
	}
	icon, err := newIcon(req.Icon)
	if err != nil {
		return nil, err
	}
	balance := vo.NewDecimal(req.Balance.String())
	kind, limit, err := resolveKind(nil, req.Kind, req.NegativeLimit)
	if err != nil {
		return nil, err
	}

	var (
		created    *model.Account
		correction *model.CorrectionResult
	)
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		// Before the account exists: a blank folderId may depend on the user having none.
		folderID, ferr := s.resolveAccountFolder(ctx, userID, req.FolderId)
		if ferr != nil {
			return ferr
		}
		key, perr := s.nextKey(ctx, userID)
		if perr != nil {
			return perr
		}

		now := s.clock.Now()
		acct := model.NewAccount(id, userID, currencyID, name, icon, now)
		acct.SetKind(kind, limit, now)
		if serr := s.accounts.Save(ctx, acct); serr != nil {
			return serr
		}
		if serr := s.positions.SaveSortKey(ctx, id, userID, key, now); serr != nil {
			return serr
		}
		if s.icons != nil && icon == model.PlaceholderIcon {
			s.icons.AccountCreated(ctx, userID, id)
		}

		if aerr := s.memberships.AddAccount(ctx, folderID, id); aerr != nil {
			return aerr
		}

		// seed the balance via a correction transaction (only when non-zero).
		if !balance.IsZero() {
			corrID := s.accounts.NextIdentity()
			corrType := correctionType(balance)
			spentAt := s.localNow(ctx)
			corr := model.AccountCorrection{
				ID:          corrID,
				UserID:      userID,
				AccountID:   id,
				Description: "",
				Type:        corrType,
				Amount:      balance.Abs().String(),
				SpentAt:     spentAt,
				CreatedAt:   now,
			}
			if cerr := s.accounts.SaveCorrection(ctx, corr); cerr != nil {
				return cerr
			}
			typeAlias := "expense"
			if corrType == 1 {
				typeAlias = "income"
			}
			// amountRecipient falls back to amount; accountRecipientId/categoryId/
			// payeeId/tagId are null for a balance correction. author is filled in
			// after the tx (needs a UserLookup read).
			correction = &model.CorrectionResult{
				Id:                 corrID.String(),
				Type:               typeAlias,
				AccountId:          id.String(),
				AccountRecipientId: nil,
				Amount:             corr.Amount,
				AmountRecipient:    corr.Amount,
				CategoryId:         nil,
				Description:        "",
				PayeeId:            nil,
				TagId:              nil,
				Date:               spentAt.Format(datetime.Layout),
			}
		}

		// A client whose response was lost resends the same Idempotency-Key and learns
		// the account's id from the replay; pinned because the reads below can still fail
		// after the account is committed.
		reqctx.SetIdempotencyResource(ctx, id.String())
		reqctx.PinIdempotency(ctx)
		created = acct
		return nil
	}); err != nil {
		return nil, err
	}
	activity.ReportCommitted(ctx, s.tx, activity.SubjectAccount, id)

	// Build the result outside the write tx (reads on the pool see the committed
	// rows). Returns {item} ONLY (no accounts list).
	folders, err := s.sortedFolders(ctx, userID)
	if err != nil {
		return nil, err
	}
	memberships, err := s.memberships.MembershipsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	bal, err := s.balances.Balance(ctx, id, s.balanceBefore(ctx))
	if err != nil {
		return nil, err
	}
	item, err := s.buildAccountResult(ctx, userID, created, bal, folders, memberships, nil)
	if err != nil {
		return nil, err
	}
	// created predates the correction written in the tx, so its revision is stale.
	item.TransactionsRevision, err = s.accounts.TransactionsRevision(ctx, id)
	if err != nil {
		return nil, err
	}
	item.TransactionsCount, err = s.balances.TransactionsCount(ctx, id)
	if err != nil {
		return nil, err
	}
	item.Position, item.SortKey, err = s.accountSlot(ctx, userID, created.ID)
	if err != nil {
		return nil, err
	}
	// Fill the correction's author (the account owner = the requesting user).
	if correction != nil {
		owner, oerr := s.users.GetOwner(ctx, userID.String())
		if oerr != nil {
			return nil, oerr
		}
		correction.Author = model.UserResult{Id: owner.ID, Avatar: owner.Avatar, Name: owner.Name}
	}
	return &model.CreateAccountResult{Item: item, Transaction: correction}, nil
}

// defaultFolderName is the folder auto-created for a user's very first account
// (registration/onboarding never creates one). The frontend labels a user's
// primary folder itself, so this is only a fallback name.
const defaultFolderName = "General"

// resolveAccountFolder picks the folder to place a new account in, running in the
// caller's tx, before the account is the user's. With no folders at all a blank or
// unknown folderId creates the default one. Once the user owns a folder both are
// errors, except that a blank one is accepted while only apps have put folders
// there (folderBesideApps).
func (s *Service) resolveAccountFolder(ctx context.Context, userID vo.Id, rawFolderID string) (vo.Id, error) {
	if strings.TrimSpace(rawFolderID) == "" {
		beside, err := s.folderBesideApps(ctx, userID)
		if err != nil {
			return vo.Id{}, err
		}
		if beside != nil {
			return beside.ID, nil
		}
		return s.defaultFolderOr(ctx, userID, errs.NewValidation("Validation failed",
			errs.FieldError{Key: "folderId", Message: "This value should not be blank.", Code: errs.CodeIsBlank}))
	}
	folderID, err := vo.ParseId(rawFolderID)
	if err != nil {
		return vo.Id{}, err
	}
	folder, ferr := s.folders.GetByID(ctx, folderID)
	if ferr != nil {
		if _, ok := errs.AsNotFound(ferr); ok {
			return s.defaultFolderOr(ctx, userID, ferr)
		}
		return vo.Id{}, ferr
	}
	if !folder.UserID.Equal(userID) {
		return vo.Id{}, errs.NewAccessDenied("Access denied")
	}
	return folderID, nil
}

// folderBesideApps returns the folder for the first account of a user whose apps
// already have one: installing an app creates a folder, which must not cost the
// user the default folder their first account gets. It is the first visible
// folder that is not for apps, or a new one. Nil when the user has an account or
// no folder holds an app.
func (s *Service) folderBesideApps(ctx context.Context, userID vo.Id) (*model.Folder, error) {
	placements, err := s.placements.PlacementsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	holdsApp := map[string]bool{}
	for _, p := range placements {
		if p.FolderID != nil {
			holdsApp[p.FolderID.String()] = true
		}
	}
	if len(holdsApp) == 0 {
		return nil, nil
	}
	accounts, err := s.accounts.CountAvailable(ctx, userID)
	if err != nil || accounts > 0 {
		return nil, err
	}
	folders, err := s.sortedFolders(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, f := range folders {
		if f.IsVisible && !f.IsApps && !holdsApp[f.ID.String()] {
			return f, nil
		}
	}
	return s.createNumberedFolder(ctx, userID, defaultFolderName, false)
}

// defaultFolderOr returns the id of a freshly-created default folder when the user
// has none yet, otherwise returns whenHasFolders — the error that applies when the
// user already owns folders (blank/unknown folderId is then a real error).
func (s *Service) defaultFolderOr(ctx context.Context, userID vo.Id, whenHasFolders error) (vo.Id, error) {
	count, cerr := s.folders.CountByUser(ctx, userID)
	if cerr != nil {
		return vo.Id{}, cerr
	}
	if count > 0 {
		return vo.Id{}, whenHasFolders
	}
	f, ferr := s.createNumberedFolder(ctx, userID, defaultFolderName, false)
	if ferr != nil {
		return vo.Id{}, ferr
	}
	return f.ID, nil
}

// correctionType returns the transaction type for a balance correction: a
// positive balance is income (1), a negative balance is expense (0).
func correctionType(balance vo.DecimalNumber) int16 {
	if balance.IsNegative() {
		return 0 // expense
	}
	return 1 // income
}

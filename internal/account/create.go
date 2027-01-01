// Create use case: create an account, optionally seeding its balance via a
// correction transaction, and place it in a folder.
package account

import (
	"context"
	"slices"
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
// Steps inside one tx: compute the key past every account and app of the user;
// create the account + its accounts_options row; place it in a folder (the
// requested one, which must be owned by the user, or a freshly-created default
// folder when this is the user's first account); if the requested balance is
// non-zero, write a balance-correction transaction dated at the account's
// creation time; record the account id on the Idempotency-Key. Returns {item} only (no accounts list).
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

		// place in a folder (auto-creating the user's first one when needed).
		folderID, ferr := s.resolveAccountFolder(ctx, userID, req.FolderId)
		if ferr != nil {
			return ferr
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
// caller's tx. A blank or unknown folderId is tolerated ONLY when the user has no
// folders at all — the first-account/onboarding case — in which a default folder
// is created. Once the user owns any folder, a blank/unknown folderId is the same
// error it always was, preserving the frozen contract.
func (s *Service) resolveAccountFolder(ctx context.Context, userID vo.Id, rawFolderID string) (vo.Id, error) {
	if strings.TrimSpace(rawFolderID) == "" {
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

// DefaultFolder returns the folder for an account nobody chose a folder for: the
// user's first visible one that is not apps-only (it holds an app and no account);
// else a hidden "General" that is not, shown again rather than doubled; else a
// new one.
func (s *Service) DefaultFolder(ctx context.Context, userID vo.Id) (vo.Id, error) {
	var id vo.Id
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		f, err := s.defaultFolder(ctx, userID)
		if err != nil {
			return err
		}
		id = f.ID
		return nil
	})
	return id, err
}

// CreateAccountInDefaultFolder creates the account in DefaultFolder, whatever
// req.FolderId says. One unit: a refused account leaves no folder created or
// shown again for it, also in a caller's tx that goes on after the error.
func (s *Service) CreateAccountInDefaultFolder(ctx context.Context, userID vo.Id, req model.CreateAccountRequest) (*model.CreateAccountResult, error) {
	var res *model.CreateAccountResult
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		f, err := s.defaultFolder(ctx, userID)
		if err != nil {
			return err
		}
		req.FolderId = f.ID.String()
		res, err = s.CreateAccount(ctx, userID, req)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// defaultFolder is DefaultFolder within the caller's tx.
func (s *Service) defaultFolder(ctx context.Context, userID vo.Id) (*model.Folder, error) {
	folders, err := s.sortedFolders(ctx, userID)
	if err != nil {
		return nil, err
	}
	placements, err := s.placements.PlacementsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	holdsApp := map[string]bool{}
	for _, p := range placements {
		holdsApp[p.FolderID.String()] = true
	}
	// A deleted account keeps its membership row, so only the live ones count.
	accounts, err := s.accounts.ListAvailable(ctx, userID)
	if err != nil {
		return nil, err
	}
	live := make(map[string]bool, len(accounts))
	for _, a := range accounts {
		live[a.ID.String()] = true
	}
	memberships, err := s.memberships.MembershipsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	var hidden *model.Folder
	for _, f := range folders {
		id := f.ID.String()
		holdsAccount := slices.ContainsFunc(memberships[id], func(accountID string) bool { return live[accountID] })
		if holdsApp[id] && !holdsAccount {
			continue
		}
		if f.IsVisible {
			return f, nil
		}
		if hidden == nil && f.Name == defaultFolderName {
			hidden = f
		}
	}
	if hidden != nil {
		hidden.MakeVisible(s.clock.Now())
		return hidden, s.folders.Save(ctx, hidden)
	}
	return s.createNumberedFolder(ctx, userID, defaultFolderName)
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
	f, ferr := s.createFolderTx(ctx, userID, defaultFolderName)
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

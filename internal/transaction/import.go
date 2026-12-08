// Import side: import-transaction-list. Parses an uploaded CSV per a field
// mapping (+ optional overrides), find-or-creating accounts/categories/payees/
// tags, and creating one transaction per valid row inside a single transaction.
// Row-level failures are caught, counted as skipped, and recorded in the errors
// map (message -> [rowNumbers]); they do not abort the import.
package transaction

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// ImportTransactionList runs the CSV import for the user. It returns the result
// with counts + errors; only an infrastructure error (tx failure, override
// resolution failure) returns a non-nil error.
func (s *Service) ImportTransactionList(ctx context.Context, userID vo.Id, req model.ImportRequest) (*model.ImportResult, error) {
	result := &model.ImportResult{Errors: map[string][]int{}}
	if s.icons != nil {
		defer s.icons.ImportStarted(userID)()
	}

	if len(req.File) == 0 {
		addImportError(result, "No file provided", 0)
		return result, nil
	}

	overrideAccountID := trimPtr(req.AccountId)
	overrideDateStr := trimPtr(req.Date)

	// Mapping must include account + date (unless overridden).
	if req.Mapping.Account == "" && req.Mapping.AccountID == "" && overrideAccountID == "" {
		addImportError(result, `Mapping must include "account" and "date" fields`, 0)
		return result, nil
	}
	if req.Mapping.Date == "" && overrideDateStr == "" {
		addImportError(result, `Mapping must include "account" and "date" fields`, 0)
		return result, nil
	}

	dualMode := req.Mapping.AmountInflow != "" || req.Mapping.AmountOutflow != ""
	if dualMode && (req.Mapping.AmountInflow == "" || req.Mapping.AmountOutflow == "") {
		addImportError(result, `Mapping must include both "amountInflow" and "amountOutflow" fields when using dual amount mode`, 0)
		return result, nil
	}
	if !dualMode && req.Mapping.Amount == "" {
		addImportError(result, `Mapping must include either "amount" or both "amountInflow" and "amountOutflow"`, 0)
		return result, nil
	}

	header, records, perr := parseCSVRecords(req.File)
	if perr != nil {
		addImportError(result, "Failed to open CSV file", 0)
		return result, nil
	}
	if len(header) == 0 {
		addImportError(result, "CSV file is empty or invalid", 0)
		return result, nil
	}

	var created *importCreated
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		created = &importCreated{user: userID}
		if ierr := s.runImport(withImportCreated(ctx, created), userID, req, overrideAccountID, overrideDateStr, dualMode, header, records, result); ierr != nil {
			return ierr
		}
		// The rows' own creates recorded their ids on the Idempotency-Key; a chunk
		// is not one resource, so its replay names none.
		reqctx.SetIdempotencyResource(ctx, "")
		return nil
	}); err != nil {
		return nil, err
	}
	// every request, even one that created nothing, so a file sent in several
	// requests keeps its review waiting until the last one
	if s.icons != nil {
		s.icons.ReviewImportedIcons(ctx, userID, created.categories, created.accounts)
	}
	return result, nil
}

// importCreated collects what an import by user created, for the icon review
// that follows its commit. A row that fails after creating its account or
// category still leaves it created, so it is reviewed too.
type importCreated struct {
	user                 vo.Id
	categories, accounts []vo.Id
}

// ImportingUser names the user whose CSV import runs in ctx. What the import
// creates for that user is left to its own icon review (ReviewImportedIcons);
// a category it creates for a shared account's owner is not part of it.
func ImportingUser(ctx context.Context) (vo.Id, bool) {
	c, ok := ctx.Value(importCreatedKey{}).(*importCreated)
	if !ok {
		return vo.Id{}, false
	}
	return c.user, true
}

type importCreatedKey struct{}

func withImportCreated(ctx context.Context, c *importCreated) context.Context {
	return context.WithValue(ctx, importCreatedKey{}, c)
}

func noteCreated(ctx context.Context, id string, account bool) {
	c, ok := ctx.Value(importCreatedKey{}).(*importCreated)
	if !ok {
		return
	}
	parsed, err := vo.ParseId(id)
	if err != nil {
		return
	}
	if account {
		c.accounts = append(c.accounts, parsed)
	} else {
		c.categories = append(c.categories, parsed)
	}
}

// runImport performs the in-transaction work: resolve overrides, build the
// find-or-create caches, then process each row. Override-resolution failures
// abort the whole import with a single top-level error recorded in the result,
// returning nil to keep the 200 envelope; only true infra errors return non-nil.
func (s *Service) runImport(ctx context.Context, userID vo.Id, req model.ImportRequest, overrideAccountID, overrideDateStr string, dualMode bool, header []string, records []map[string]string, result *model.ImportResult) error {
	imp := s.importer

	accounts, err := imp.AvailableAccounts(ctx, userID)
	if err != nil {
		return err
	}
	// Only accounts the caller may add to: a guest share listed first under the same name
	// would otherwise hold the name, and every row naming it would make an account of its own.
	accountByName := newNameCache()
	for _, a := range accounts {
		if a.OwnerID != userID.String() {
			id, perr := vo.ParseId(a.ID)
			if perr != nil {
				continue
			}
			can, cerr := imp.CanAddTransaction(ctx, userID, id)
			if cerr != nil {
				return cerr
			}
			if !can {
				continue
			}
		}
		accountByName.put(a.Name, a)
	}

	// Override account (must exist + be accessible).
	var overrideAccount *model.ImportAccount
	accountOwnerID := userID
	// With an accountId column an unusable override fails only the rows that
	// depend on it; rows naming a usable account by id are unaffected.
	overrideStale := false
	if overrideAccountID != "" {
		var a *model.ImportAccount
		if oid, perr := vo.ParseId(overrideAccountID); perr == nil {
			var aerr error
			if a, aerr = imp.AccountByID(ctx, userID, oid); aerr != nil {
				return aerr
			}
		}
		if a == nil {
			if req.Mapping.AccountID == "" {
				addImportError(result, "Account not found for provided accountId", 0)
				return nil
			}
			overrideStale = true
		} else {
			overrideAccount = a
			if oo, oerr := vo.ParseId(a.OwnerID); oerr == nil {
				accountOwnerID = oo
			}
		}
	}

	categories, err := imp.CategoriesByOwner(ctx, accountOwnerID)
	if err != nil {
		return err
	}
	payees, err := imp.PayeesByOwner(ctx, accountOwnerID)
	if err != nil {
		return err
	}
	tags, err := imp.TagsByOwner(ctx, accountOwnerID)
	if err != nil {
		return err
	}
	labels, err := imp.LabelsByOwner(ctx, accountOwnerID)
	if err != nil {
		return err
	}
	// A row can land on any account the caller writes into, so each owner's
	// lists are fetched the first time a row reaches one of their accounts:
	// a category, payee, tag or label must belong to the account's owner, or
	// that owner can never save the transaction again (checkReferences).
	listsByOwner := map[string]*ownerLists{accountOwnerID.String(): newOwnerLists(categories, payees, tags, labels)}

	// Override date.
	var overrideDate *time.Time
	if overrideDateStr != "" {
		d, ok := parseImportDate(overrideDateStr)
		if !ok {
			addImportError(result, "Invalid date format '"+overrideDateStr+"'", 0)
			return nil
		}
		overrideDate = &d
	}

	// Override category/payee/tag (resolved by id among owner's entities). With
	// an accountId column a row may land on another owner's account, so an
	// override that is not the default owner's is kept to be resolved among
	// the lists of each row's owner instead of failing the whole import.
	perRowOverrides := req.Mapping.AccountID != ""
	overrideCategory, ok := resolveOverrideNamed(req.CategoryId, categories)
	if !ok && !perRowOverrides {
		addImportError(result, "Category not found for provided categoryId", 0)
		return nil
	}
	overridePayee, ok := resolveOverrideNamed(req.PayeeId, payees)
	if !ok && !perRowOverrides {
		addImportError(result, "Payee not found for provided payeeId", 0)
		return nil
	}
	overrideTag, ok := resolveOverrideNamed(req.TagId, tags)
	if !ok && !perRowOverrides {
		addImportError(result, "Tag not found for provided tagId", 0)
		return nil
	}
	overrideLabelIDs, ok, labelsTooMany := resolveOverrideLabelIDs(req.LabelIds, labels)
	if !ok && (labelsTooMany || !perRowOverrides) {
		if labelsTooMany {
			addImportError(result, fmt.Sprintf("Too many labelIds provided, exceeding the maximum of %d", maxTransactionLabels), 0)
		} else {
			addImportError(result, "Label not found for provided labelIds", 0)
		}
		return nil
	}
	var raw rawOverrides
	if perRowOverrides {
		raw = rawOverrides{category: trimPtr(req.CategoryId), payee: trimPtr(req.PayeeId), tag: trimPtr(req.TagId), labels: trimPtr(req.LabelIds)}
	}
	labelsSeparator := req.LabelsSeparator
	if labelsSeparator == "" {
		labelsSeparator = ";"
	}
	var overrideDescription *string
	if req.Description != nil {
		d := strings.TrimSpace(*req.Description)
		overrideDescription = &d
	}

	// belongs-to checks when an override account is set.
	if overrideAccount != nil {
		if overrideCategory != nil && overrideCategory.OwnerID != accountOwnerID.String() {
			addImportError(result, "Category does not belong to the account owner", 0)
			return nil
		}
		if overridePayee != nil && overridePayee.OwnerID != accountOwnerID.String() {
			addImportError(result, "Payee does not belong to the account owner", 0)
			return nil
		}
		if overrideTag != nil && overrideTag.OwnerID != accountOwnerID.String() {
			addImportError(result, "Tag does not belong to the account owner", 0)
			return nil
		}
	}

	rights := &createRights{userID: userID, imp: imp, byAccount: map[string]bool{}}
	accountByID := map[string]*model.ImportAccount{}

	// Rows are read top-down, so names a row creates take the file's first
	// spelling, but saved bottom-up: each new row lands on top of its day, so
	// this leaves a day's rows in file order.
	var pending []*model.Transaction
	for i, row := range records {
		rowNumber := i + 2
		if rerr := s.importRow(ctx, userID, accountOwnerID, rights, req, dualMode, row, rowNumber,
			overrideAccount, overrideStale, overrideDate, overrideCategory, overridePayee, overrideTag, overrideLabelIDs, raw, overrideDescription, labelsSeparator,
			accountByName, accountByID, listsByOwner, result, &pending); rerr != nil {
			// Row-level error: record + skip, continue.
			addImportError(result, rerr.Error(), rowNumber)
			result.Skipped++
		}
	}
	for i := len(pending) - 1; i >= 0; i-- {
		t := pending[i]
		if err := s.importer.SaveTransaction(ctx, t); err != nil {
			return err
		}
		// t is a brand-new row (NextIdentity), so ReplaceLabels's DELETE can never
		// match; skip the round trip entirely when there is nothing to attach
		// (the common case on an import with no labels mapping).
		if len(t.LabelIDs) > 0 {
			if err := s.repo.ReplaceLabels(ctx, t.ID, t.LabelIDs); err != nil {
				return err
			}
		}
		result.Imported++
	}
	return nil
}

// importRow processes a single CSV row, creating a transaction on success. A
// returned error is a row-level failure (recorded + skipped by the caller); a
// nil error with no transaction created means the row was already skipped
// internally (missing required field) — those paths record the error + increment
// skipped here and return nil so the import continues to the next row.
func (s *Service) importRow(
	ctx context.Context, userID, accountOwnerID vo.Id, rights *createRights, req model.ImportRequest, dualMode bool,
	row map[string]string, rowNumber int,
	overrideAccount *model.ImportAccount, overrideStale bool, overrideDate *time.Time,
	overrideCategory, overridePayee, overrideTag *model.ImportNamed, overrideLabelIDs []vo.Id, raw rawOverrides, overrideDescription *string,
	labelsSeparator string,
	accountByName *nameCache, accountByID map[string]*model.ImportAccount, listsByOwner map[string]*ownerLists, result *model.ImportResult,
	pending *[]*model.Transaction,
) error {
	imp := s.importer

	// account
	var account model.ImportAccount
	if idCell := fieldValue(row, req.Mapping.AccountID); idCell != "" {
		a, err := s.accountFromIDCell(ctx, userID, idCell, accountByID)
		if err != nil {
			return err
		}
		if a == nil {
			return errs.NewValidation("Account not found for provided accountId")
		}
		account = *a
	} else if overrideStale {
		return errs.NewValidation("Account not found for provided accountId")
	} else if overrideAccount != nil {
		account = *overrideAccount
	} else {
		name := fieldValue(row, req.Mapping.Account)
		if name == "" {
			addImportError(result, "Missing required fields (account or date)", rowNumber)
			result.Skipped++
			return nil
		}
		a, err := s.findOrCreateAccount(ctx, userID, name, accountByName)
		if err != nil {
			return err
		}
		account = a
	}

	// date
	var date time.Time
	if overrideDate != nil {
		date = *overrideDate
	} else {
		dateStr := fieldValue(row, req.Mapping.Date)
		if dateStr == "" {
			addImportError(result, "Missing required fields (account or date)", rowNumber)
			result.Skipped++
			return nil
		}
		d, ok := parseImportDate(dateStr)
		if !ok {
			addImportError(result, "Invalid date format '"+dateStr+"'", rowNumber)
			result.Skipped++
			return nil
		}
		date = d
	}

	// amount (signed; sign decides income vs expense, stored abs).
	amount, ok, aerr := parseRowAmount(req.Mapping, dualMode, row)
	if aerr != "" {
		addImportError(result, aerr, rowNumber)
		result.Skipped++
		return nil
	}
	if !ok {
		addImportError(result, "Invalid amount format", rowNumber)
		result.Skipped++
		return nil
	}

	// description
	description := ""
	if overrideDescription != nil {
		description = *overrideDescription
	} else {
		description = fieldValue(row, req.Mapping.Description)
	}
	description = model.TruncateDescription(description)

	income := !amount.IsNegative()

	// category / payee / tag / labels (override or find-or-create by mapped
	// name) resolve in the lists of the row's account owner. A name missing
	// from them is created only when the caller may grow them; otherwise the
	// row imports without it.
	ownerID := accountOwnerID
	if oo, operr := vo.ParseId(account.OwnerID); operr == nil {
		ownerID = oo
	}
	lists, err := s.listsForOwner(ctx, ownerID, listsByOwner)
	if err != nil {
		return err
	}
	mayCreate, err := rights.allowed(ctx, ownerID, account.ID)
	if err != nil {
		return err
	}
	// With an accountId column every row (one sent by its id cell, or one
	// with a blank cell falling back to the request account or an account
	// name) takes the request-level overrides that are its owner's, resolved
	// among that owner's lists; the others do not apply to it.
	if req.Mapping.AccountID != "" {
		overrideCategory = raw.named(raw.category, lists.categoryByID, overrideCategory)
		overridePayee = raw.named(raw.payee, lists.payeeByID, overridePayee)
		overrideTag = raw.named(raw.tag, lists.tagByID, overrideTag)
		overrideLabelIDs = raw.labelIDs(lists.labelByID, overrideLabelIDs)
	}
	var categoryID, payeeID, tagID *vo.Id
	if overrideCategory != nil {
		// one category for every row: the rows of the other kind import
		// without it rather than carry a category that cannot classify them
		if overrideCategory.Income == income {
			id, _ := vo.ParseId(overrideCategory.ID)
			categoryID = &id
		}
	} else if idCell := fieldValue(row, req.Mapping.CategoryID); idCell != "" {
		if c, ok := lists.categoryByID[normalizeID(idCell)]; ok && c.Income == income {
			categoryID = namedID(&c)
		}
	} else if name := fieldValue(row, req.Mapping.Category); name != "" {
		c, err := s.findOrMaybeCreate(ctx, name, lists.categoryByKind[income], mayCreate, func(ctx context.Context) (model.ImportNamed, error) {
			c, err := imp.CreateCategory(ctx, ownerID, name, income)
			if err == nil {
				noteCreated(ctx, c.ID, false)
			}
			return c, err
		})
		if err != nil {
			return err
		}
		categoryID = namedID(c)
	}
	if overridePayee != nil {
		id, _ := vo.ParseId(overridePayee.ID)
		payeeID = &id
	} else if idCell := fieldValue(row, req.Mapping.PayeeID); idCell != "" {
		if p, ok := lists.payeeByID[normalizeID(idCell)]; ok {
			payeeID = namedID(&p)
		}
	} else if name := fieldValue(row, req.Mapping.Payee); name != "" {
		p, err := s.findOrMaybeCreate(ctx, name, lists.payees, mayCreate, func(ctx context.Context) (model.ImportNamed, error) {
			return imp.CreatePayee(ctx, ownerID, name)
		})
		if err != nil {
			return err
		}
		payeeID = namedID(p)
	}
	// Tags and labels share one name space per owner: a name the
	// other kind already holds is left out of the row instead of failing it.
	if overrideTag != nil {
		id, _ := vo.ParseId(overrideTag.ID)
		tagID = &id
	} else if idCell := fieldValue(row, req.Mapping.TagID); idCell != "" {
		if tg, ok := lists.tagByID[normalizeID(idCell)]; ok {
			tagID = namedID(&tg)
		}
	} else if name := fieldValue(row, req.Mapping.Tag); name != "" {
		_, taken := lists.labels.get(name)
		tg, err := s.findOrMaybeCreate(ctx, name, lists.tags, mayCreate && !taken, func(ctx context.Context) (model.ImportNamed, error) {
			return imp.CreateTag(ctx, ownerID, name)
		})
		if err != nil {
			return err
		}
		tagID = namedID(tg)
	}

	var labelIDs []vo.Id
	if overrideLabelIDs != nil {
		if req.Mapping.AccountID == "" && !ownerID.Equal(accountOwnerID) {
			return errs.NewValidation("labelIds override does not apply: the resolved account belongs to a different owner")
		}
		labelIDs = overrideLabelIDs
	} else {
		var idLabels, nameLabels []vo.Id
		idsCell := fieldValue(row, req.Mapping.LabelIDs)
		if idsCell != "" {
			pieces := splitLabelCell(idsCell, ",")
			if len(pieces) > maxTransactionLabels {
				return errs.NewValidation(fmt.Sprintf("Row has %d labels, exceeding the maximum of %d", len(pieces), maxTransactionLabels))
			}
			for _, raw := range pieces {
				if lb, ok := lists.labelByID[normalizeID(raw)]; ok {
					idLabels = append(idLabels, *namedID(&lb))
				}
			}
		}
		namesCell := ""
		if req.Mapping.Labels != "" {
			namesCell = fieldValue(row, req.Mapping.Labels)
		}
		if idsCell == "" && req.Mapping.Labels != "" || idsCell != "" && namesCell != "" {
			names := splitLabelCell(namesCell, labelsSeparator)
			// a row error rather than a silent truncation, so a column mapped here
			// by mistake (one cell splits into many junk labels) shows up
			if len(names) > maxTransactionLabels {
				return errs.NewValidation(fmt.Sprintf("Row has %d labels, exceeding the maximum of %d", len(names), maxTransactionLabels))
			}
			for _, name := range names {
				_, taken := lists.tags.get(name)
				lb, err := s.findOrMaybeCreate(ctx, name, lists.labels, mayCreate && !taken, func(ctx context.Context) (model.ImportNamed, error) {
					id, cerr := imp.CreateLabel(ctx, ownerID, name)
					if cerr != nil {
						return model.ImportNamed{}, cerr
					}
					return model.ImportNamed{ID: id.String(), Name: name, OwnerID: ownerID.String()}, nil
				})
				if err != nil {
					return err
				}
				if id := namedID(lb); id != nil {
					nameLabels = append(nameLabels, *id)
				}
			}
		}
		// both cells filled (a draft edit that kept a file label and added an
		// existing one): the row carries both, not the ids alone
		labelIDs = idLabels
		if len(nameLabels) > 0 {
			labelIDs = nameLabels
			if len(idLabels) > 0 {
				labelIDs = mergeLabelIDs(idLabels, nameLabels)
				if len(labelIDs) > maxTransactionLabels {
					return errs.NewValidation(fmt.Sprintf("Row has %d labels, exceeding the maximum of %d", len(labelIDs), maxTransactionLabels))
				}
			}
		}
		if len(labelIDs) == 0 {
			labelIDs = nil
		}
	}

	accID, _ := vo.ParseId(account.ID)
	typ := model.TransactionTypeExpense
	if income {
		typ = model.TransactionTypeIncome
	}
	now := s.clock.Now()
	t := model.New(model.NewState{
		ID: s.repo.NextIdentity(), UserID: userID, Type: typ, AccountID: accID,
		Amount: amount.Abs().String(), CategoryID: categoryID, PayeeID: payeeID, TagID: tagID, LabelIDs: labelIDs,
		Description: description, SpentAt: date, CreatedAt: now, UpdatedAt: now,
	})
	*pending = append(*pending, t)
	return nil
}

// accountFromIDCell resolves an accountId cell to an account the caller may
// add to and that is not deleted, nil when it is none of those. Answers are
// cached for the import.
func (s *Service) accountFromIDCell(ctx context.Context, userID vo.Id, cell string, cache map[string]*model.ImportAccount) (*model.ImportAccount, error) {
	key := normalizeID(cell)
	if a, ok := cache[key]; ok {
		return a, nil
	}
	var a *model.ImportAccount
	if id, err := vo.ParseId(key); err == nil {
		if a, err = s.importer.AccountByID(ctx, userID, id); err != nil {
			return nil, err
		}
	}
	cache[key] = a
	return a, nil
}

func mergeLabelIDs(first, second []vo.Id) []vo.Id {
	seen := make(map[string]bool, len(first)+len(second))
	out := make([]vo.Id, 0, len(first)+len(second))
	for _, id := range append(append([]vo.Id{}, first...), second...) {
		if !seen[id.String()] {
			seen[id.String()] = true
			out = append(out, id)
		}
	}
	return out
}

// findOrCreateAccount returns a cached/existing account by case-insensitive name
// (only if the user can add a transaction to it) or creates one.
func (s *Service) findOrCreateAccount(ctx context.Context, userID vo.Id, name string, cache *nameCache) (model.ImportAccount, error) {
	if a, ok := cache.get(name); ok {
		acct := a.(model.ImportAccount)
		id, _ := vo.ParseId(acct.ID)
		can, err := s.importer.CanAddTransaction(ctx, userID, id)
		if err != nil {
			return model.ImportAccount{}, err
		}
		if can {
			return acct, nil
		}
	}
	created, err := s.importer.CreateAccount(ctx, userID, name)
	if err != nil {
		return model.ImportAccount{}, err
	}
	noteCreated(ctx, created.ID, true)
	cache.put(created.Name, created)
	return created, nil
}

// findOrCreateNamed returns a cached/existing named entity by case-insensitive
// name, or creates one via create.
func (s *Service) findOrCreateNamed(ctx context.Context, name string, cache *nameCache, create func(ctx context.Context) (model.ImportNamed, error)) (model.ImportNamed, error) {
	if v, ok := cache.get(name); ok {
		return v.(model.ImportNamed), nil
	}
	created, err := create(ctx)
	if err != nil {
		return model.ImportNamed{}, err
	}
	cache.put(created.Name, created)
	return created, nil
}

// findOrMaybeCreate is findOrCreateNamed for a list the caller may only read
// when mayCreate is false: a missing name then resolves to nil.
func (s *Service) findOrMaybeCreate(ctx context.Context, name string, cache *nameCache, mayCreate bool, create func(ctx context.Context) (model.ImportNamed, error)) (*model.ImportNamed, error) {
	if v, ok := cache.get(name); ok {
		n := v.(model.ImportNamed)
		return &n, nil
	}
	if !mayCreate {
		return nil, nil
	}
	n, err := s.findOrCreateNamed(ctx, name, cache, create)
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func namedID(n *model.ImportNamed) *vo.Id {
	if n == nil {
		return nil
	}
	id, _ := vo.ParseId(n.ID)
	return &id
}

// createRights answers, per account, whether this import may add categories,
// payees, tags and labels to a list owned by someone other than the caller:
// only the account's owner or an admin of it may; a user-role member uses the
// owner's existing names and leaves new ones out.
type createRights struct {
	userID    vo.Id
	imp       Importer
	byAccount map[string]bool
}

func (c *createRights) allowed(ctx context.Context, ownerID vo.Id, accountID string) (bool, error) {
	if ownerID.Equal(c.userID) {
		return true, nil
	}
	if can, ok := c.byAccount[accountID]; ok {
		return can, nil
	}
	id, err := vo.ParseId(accountID)
	if err != nil {
		return false, nil
	}
	can, err := c.imp.CanCreateForAccountOwner(ctx, c.userID, id)
	if err != nil {
		return false, err
	}
	c.byAccount[accountID] = can
	return can, nil
}

// ownerLists is one owner's categories (by kind), payees, tags and labels,
// by case-insensitive name; names an import creates are added as it goes.
type ownerLists struct {
	categoryByKind       map[bool]*nameCache
	payees, tags, labels *nameCache
	// by id, for the id columns: the same entities the name path sees, archived
	// ones included
	categoryByID, payeeByID, tagByID, labelByID map[string]model.ImportNamed
}

func byID(items []model.ImportNamed) map[string]model.ImportNamed {
	m := make(map[string]model.ImportNamed, len(items))
	for _, it := range items {
		m[normalizeID(it.ID)] = it
	}
	return m
}

func normalizeID(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

func newOwnerLists(categories, payees, tags, labels []model.ImportNamed) *ownerLists {
	// A category is looked up within its kind: a row resolves its name among
	// the categories of its own sign, and a missing one is created with that
	// kind, never reusing a same-named category of the other kind.
	byKind := map[bool]*nameCache{false: newNameCache(), true: newNameCache()}
	for _, c := range categories {
		byKind[c.Income].put(c.Name, c)
	}
	return &ownerLists{
		categoryByKind: byKind, payees: newNamedCache(payees), tags: newNamedCache(tags), labels: newNamedCache(labels),
		categoryByID: byID(categories), payeeByID: byID(payees), tagByID: byID(tags), labelByID: byID(labels),
	}
}

func (s *Service) listsForOwner(ctx context.Context, ownerID vo.Id, byOwner map[string]*ownerLists) (*ownerLists, error) {
	if l, ok := byOwner[ownerID.String()]; ok {
		return l, nil
	}
	imp := s.importer
	categories, err := imp.CategoriesByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	payees, err := imp.PayeesByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	tags, err := imp.TagsByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	labels, err := imp.LabelsByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	l := newOwnerLists(categories, payees, tags, labels)
	byOwner[ownerID.String()] = l
	return l, nil
}

// trimPtr returns the trimmed pointee, or "" when nil/blank (a blank override is
// treated the same as absent).
// rawOverrides are the request-level override ids as sent, kept when an
// accountId column lets rows land on accounts of different owners.
type rawOverrides struct {
	category, payee, tag, labels string
}

// named is the override among one owner's entities; nil when it is not theirs.
// Without raw ids (no accountId column) the override resolved up front stays.
func (r rawOverrides) named(id string, byID map[string]model.ImportNamed, resolved *model.ImportNamed) *model.ImportNamed {
	if r == (rawOverrides{}) {
		return resolved
	}
	if id == "" {
		return nil
	}
	if it, ok := byID[normalizeID(id)]; ok {
		return &it
	}
	return nil
}

// labelIDs are the labels override's ids that are the owner's, deduplicated.
func (r rawOverrides) labelIDs(byID map[string]model.ImportNamed, resolved []vo.Id) []vo.Id {
	if r == (rawOverrides{}) {
		return resolved
	}
	if r.labels == "" {
		return nil
	}
	var out []vo.Id
	seen := map[string]bool{}
	for _, piece := range strings.Split(r.labels, ",") {
		it, ok := byID[normalizeID(piece)]
		if !ok || seen[it.ID] {
			continue
		}
		id, err := vo.ParseId(it.ID)
		if err != nil {
			continue
		}
		seen[it.ID] = true
		out = append(out, id)
	}
	return out
}

func trimPtr(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// fieldValue returns the trimmed value of the mapped column ("" when unmapped,
// absent, or blank).
func fieldValue(row map[string]string, column string) string {
	if column == "" {
		return ""
	}
	v, ok := row[column]
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

// resolveOverrideNamed resolves an optional override id among the owner's
// entities. Returns (nil, true) when the id is absent/blank; (entity, true) when
// found; (nil, false) when an id was given but not found.
func resolveOverrideNamed(idPtr *string, list []model.ImportNamed) (*model.ImportNamed, bool) {
	id := trimPtr(idPtr)
	if id == "" {
		return nil, true
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], true
		}
	}
	return nil, false
}

// resolveOverrideLabelIDs parses the comma-joined labelIds override against
// the pre-fetched owner-scoped label list: membership in that list IS the
// belongs-to-the-account-owner check, the same way a single tagId override is
// authorized against the owner-scoped tags list. Duplicate ids collapse to
// one (first occurrence wins). The deduped count is capped at
// maxTransactionLabels, the most any row could carry anyway; checked here so
// a bad value is one top-level error rather than a failure on every row.
// Returns (nil, true) when
// idsCSV is absent/blank (a blank override is treated as absent, like every
// other override id); (ids, true) when every piece resolves within the cap;
// (nil, false, tooMany=false) when any piece is not found; (nil, false,
// tooMany=true) when the deduped count exceeds the cap - both are top-level
// errors, matching how a bad tagId override behaves, but distinguished so
// the caller can report the right message.
func resolveOverrideLabelIDs(idsCSV *string, list []model.ImportNamed) (ids []vo.Id, ok bool, tooMany bool) {
	csv := trimPtr(idsCSV)
	if csv == "" {
		return nil, true, false
	}
	pieces := strings.Split(csv, ",")
	seen := make(map[string]struct{}, len(pieces))
	out := make([]vo.Id, 0, len(pieces))
	for _, p := range pieces {
		raw := strings.TrimSpace(p)
		if raw == "" {
			continue
		}
		found := false
		for i := range list {
			if list[i].ID == raw {
				id, err := vo.ParseId(list[i].ID)
				if err != nil {
					return nil, false, false
				}
				if _, dup := seen[id.String()]; !dup {
					seen[id.String()] = struct{}{}
					out = append(out, id)
				}
				found = true
				break
			}
		}
		if !found {
			return nil, false, false
		}
	}
	if len(out) == 0 {
		// Every piece was blank (e.g. idsCSV == ","): treat exactly like an
		// absent override, not an explicit "no labels", so a mapped labels
		// column still resolves per row instead of being silently suppressed.
		return nil, true, false
	}
	if len(out) > maxTransactionLabels {
		return nil, false, true
	}
	return out, true, false
}

// addImportError appends a row number to the errors map under message (creating
// the bucket if needed). rowNumber 0 means a top-level error with no row.
func addImportError(result *model.ImportResult, message string, rowNumber int) {
	if _, ok := result.Errors[message]; !ok {
		result.Errors[message] = []int{}
	}
	if rowNumber != 0 {
		result.Errors[message] = append(result.Errors[message], rowNumber)
	}
}

// parseRowAmount extracts the signed amount for a row. Returns (amount, ok,
// errMsg): errMsg non-empty is a specific dual-mode error; ok=false with empty
// errMsg is the generic "invalid amount" path.
func parseRowAmount(m model.ImportMapping, dualMode bool, row map[string]string) (vo.DecimalNumber, bool, string) {
	if dualMode {
		inflowStr := fieldValue(row, m.AmountInflow)
		outflowStr := fieldValue(row, m.AmountOutflow)
		var inflow, outflow *vo.DecimalNumber
		if inflowStr != "" {
			if v, ok := parseImportAmount(inflowStr); ok {
				inflow = &v
			}
		}
		if outflowStr != "" {
			if v, ok := parseImportAmount(outflowStr); ok {
				outflow = &v
			}
		}
		if inflow != nil && outflow != nil {
			return vo.DecimalNumber{}, false, "Both inflow and outflow specified"
		}
		if inflow == nil && outflow == nil {
			return vo.DecimalNumber{}, false, "No amount specified"
		}
		if inflow != nil {
			return *inflow, true, ""
		}
		// outflow -> negative
		return negateDecimal(*outflow), true, ""
	}

	amountStr := fieldValue(row, m.Amount)
	if amountStr == "" {
		return vo.DecimalNumber{}, false, "Missing amount"
	}
	v, ok := parseImportAmount(amountStr)
	if !ok {
		return vo.DecimalNumber{}, false, ""
	}
	return v, true, ""
}

// Service wiring for the category module: the use-case orchestrator, its
// dependency seams, and the shared private helpers (entity->DTO conversion and
// the value-object constructors).
package category

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Service is the category write-side use-case orchestrator. It owns the tx
// boundary and builds the response-shaped *Result structs directly.
type Service struct {
	repo   Repository
	tx     port.TxRunner
	ops    port.OperationGuard
	clock  port.Clock
	read   ReadModel
	access AccountAccess
	budget BudgetElementMerger
	debts  DebtUsage
	icons  CreatedIcons
}

// SetCreatedIcons wires who hears of a category created on the placeholder
// icon; unset, nobody does.
func (s *Service) SetCreatedIcons(c CreatedIcons) { s.icons = c }

// SetDebtUsage installs the debt peer; the debt service is built after this
// one, so it cannot be a constructor argument. Nil leaves debts out of the
// checks.
func (s *Service) SetDebtUsage(d DebtUsage) { s.debts = d }

// NewService wires the category service. read is the own+shared category view
// (the same ReadModel get-category-list uses); order-category-list returns that
// full available list (own + shared, NOT owner-only). access resolves
// shared-account ownership for create-category-for-account. ops backs
// create-category's request-id idempotency (see CreateCategory).
func NewService(repo Repository, tx port.TxRunner, ops port.OperationGuard, clock port.Clock, read ReadModel, access AccountAccess, budget BudgetElementMerger) *Service {
	return &Service{repo: repo, tx: tx, ops: ops, clock: clock, read: read, access: access, budget: budget}
}

// resolveAccountOwner returns the user a category created in the context of
// accountID must be owned by — the account owner. The caller must own the
// account or hold an admin grant on it; otherwise AccessDenied.
func (s *Service) resolveAccountOwner(ctx context.Context, userID, accountID vo.Id) (vo.Id, error) {
	owner, err := s.access.AccountOwner(ctx, accountID)
	if err != nil {
		return vo.Id{}, err
	}
	if owner.Equal(userID) {
		return owner, nil
	}
	isAdmin, err := s.access.HasAdminGrant(ctx, accountID, userID)
	if err != nil {
		return vo.Id{}, err
	}
	if isAdmin {
		return owner, nil
	}
	return vo.Id{}, errs.NewAccessDenied("Access is not allowed")
}

// mutate loads the category, checks ownership, applies fn inside a transaction,
// and saves. It returns the mutated (in-memory) aggregate so the caller can
// build its result without a second read. Ownership failure -> AccessDenied
// (403).
func (s *Service) mutate(ctx context.Context, id, userID vo.Id, fn func(c *model.Category, now time.Time)) (*model.Category, error) {
	var loaded *model.Category
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		c, err := s.repo.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if !c.UserID.Equal(userID) {
			// Report a category owned by someone else exactly like a missing one
			// (the same NotFound the repo returns above), so the response can't be
			// used to probe which category ids exist.
			return errs.NewNotFound("Category not found")
		}
		fn(c, s.clock.Now())
		if err := s.repo.Save(ctx, c); err != nil {
			return err
		}
		loaded = c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return loaded, nil
}

// toResult is the single entity->DTO conversion in the module. It formats the
// timestamps in the "2006-01-02 15:04:05" wire form and maps the bool/type to
// the wire shapes (isArchived int 0/1, type alias string). See CLAUDE.md.
func toResult(c *model.Category) model.CategoryResult {
	archived := 0
	if c.IsArchived {
		archived = 1
	}
	return model.CategoryResult{
		Id:          c.ID.String(),
		OwnerUserId: c.UserID.String(),
		Name:        c.Name,
		Type:        c.Type.Alias(),
		Icon:        c.Icon,
		IsArchived:  archived,
		CreatedAt:   c.CreatedAt.Format(datetime.Layout),
		UpdatedAt:   c.UpdatedAt.Format(datetime.Layout),
	}
}

// listResults returns the user's AVAILABLE categories (own + shared via account
// access), ordered by position, in the wire shape — used by order-category-list.
// It reads through the same own+shared view as get-category-list so the order
// response carries the full list (own + shared, not owner-only).
func (s *Service) listResults(ctx context.Context, userID vo.Id) ([]model.CategoryResult, error) {
	rows, err := s.read.CategoryListView(ctx, userID.String())
	if err != nil {
		return nil, err
	}
	items := make([]model.CategoryResult, 0, len(rows))
	for _, r := range rows {
		items = append(items, toViewResult(r))
	}
	assignPositions(items)
	return items, nil
}

// newCategoryName enforces the category name invariant: rune length 3..64. The
// error message is EXACTLY "Category name must be 3-64 characters" (wire-compat
// with existing API clients) and the field key is "name". See CLAUDE.md.
func newCategoryName(v string) (string, error) {
	n := len([]rune(v))
	if n < 3 || n > 64 {
		return "", errs.NewValidation("Category name must be 3-64 characters",
			errs.FieldError{
				Key: "name", Message: "Category name must be 3-64 characters", Code: errs.CodeCategoryNameLength,
				Params: map[string]any{"min": 3, "max": 64},
			})
	}
	return v, nil
}

// newIcon enforces the icon invariant: must not be empty. The field key is "icon".
func newIcon(v string) (string, error) {
	if v == "" {
		return "", errs.NewValidation("Icon value must not be empty",
			errs.FieldError{Key: "icon", Message: "Icon value must not be empty", Code: errs.CodeIconRequired})
	}
	return v, nil
}

// newCategoryType parses a type alias via the domain parser, accepting only
// "expense"/"income". The field key is "type".
func newCategoryType(alias string) (model.CategoryType, error) {
	typ, ok := model.TypeFromAlias(alias)
	if !ok {
		return 0, errs.NewValidation("CategoryType not exists",
			errs.FieldError{Key: "type", Message: "CategoryType not exists", Code: errs.CodeCategoryTypeInvalid})
	}
	return typ, nil
}

// assignPositions stamps the dense 0-based index the wire contract calls
// "position". The stored sort key never leaves the server, so this index is what
// clients order by; it is derived from the already-sorted list rather than read
// from a column.
func assignPositions(items []model.CategoryResult) {
	for i := range items {
		items[i].Position = i
	}
}

// itemResult builds a single-item write response, stamping the dense index the
// item occupies in the caller's available list. Single-item responses must derive
// "position" exactly like list responses do, because the entity no longer carries
// one -- the stored sort key never leaves the server.
func (s *Service) itemResult(ctx context.Context, userID vo.Id, c *model.Category) (model.CategoryResult, error) {
	res := toResult(c)
	items, err := s.listResults(ctx, userID)
	if err != nil {
		return model.CategoryResult{}, err
	}
	id := c.ID.String()
	for i, it := range items {
		if it.Id == id {
			res.Position = i
			break
		}
	}
	return res, nil
}

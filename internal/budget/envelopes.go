package budget

import (
	"context"
	"slices"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

// CreateEnvelope creates an envelope + its budget element, assigns categories,
// and returns the new element (canConfigure). A new envelope has zero budgeted/spent.
func (s *Service) CreateEnvelope(ctx context.Context, userID vo.Id, req model.CreateEnvelopeRequest) (*model.CreateEnvelopeResult, error) {
	budgetID, err := vo.ParseId(req.BudgetId)
	if err != nil {
		return nil, model.ValidateBlank(map[string]string{"budgetId": ""})
	}
	envelopeID, err := vo.ParseId(req.Id)
	if err != nil {
		return nil, model.ValidateBlank(map[string]string{"id": ""})
	}
	if err := model.ValidateName("Envelope", req.Name); err != nil {
		return nil, err
	}
	envType, err := model.EnvelopeTypeFromSide(req.Side)
	if err != nil {
		return nil, err
	}
	curID, err := vo.ParseId(req.CurrencyId)
	if err != nil {
		return nil, model.ValidateBlank(map[string]string{"currencyId": ""})
	}
	var folderID *vo.Id
	if req.FolderId != nil && *req.FolderId != "" {
		fid, ferr := vo.ParseId(*req.FolderId)
		if ferr != nil {
			return nil, model.ValidateBlank(map[string]string{"folderId": ""})
		}
		folderID = &fid
	}
	b, err := s.loadAggregate(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	if !s.canConfigure(b, userID) {
		return nil, accessDenied()
	}
	if aerr := s.requireNotArchived(b); aerr != nil {
		return nil, aerr
	}
	if folderID != nil && !b.hasFolder(*folderID) {
		return nil, accessDenied()
	}
	if err := s.ensureEnvelopeCurrency(ctx, b, userID, curID); err != nil {
		return nil, err
	}
	if err := s.validateEnvelopeCategories(ctx, b, envType.IsIncomeSide(), req.Categories); err != nil {
		return nil, err
	}
	if folderID != nil {
		if err := b.placeInFolder(*folderID, envType); err != nil {
			return nil, err
		}
	}
	now := s.clock.Now()
	// A new envelope element lands at the FRONT of its group. With sort keys that
	// is a single write -- a key below the group's current first -- so no sibling
	// is touched.
	newKey, kerr := sortkey.Prepend(groupElements(b.elements, folderID, vo.Id{}, false), func(i sortkey.Item) sortkey.Item { return i }, sortkey.GrowsDown)
	if kerr != nil {
		return nil, kerr
	}
	err = s.tx.WithTx(ctx, func(txCtx context.Context) error {
		if derr := s.refuseDebtCarriers(txCtx, b, "categories", parseIDs(req.Categories)...); derr != nil {
			return derr
		}
		if eerr := s.requireFreeEnvelopeID(txCtx, envelopeID); eerr != nil {
			return eerr
		}
		env := model.NewBudgetEnvelope(envelopeID, budgetID, req.Name, req.Icon, now)
		if serr := s.envelopes.SaveEnvelope(txCtx, env); serr != nil {
			return serr
		}
		if s.newIcons != nil && env.Icon == model.PlaceholderIcon {
			s.newIcons.EnvelopeCreated(txCtx, b.budget.UserID, budgetID, envelopeID)
		}
		el := model.NewBudgetElement(s.elements.NextIdentity(), budgetID, envelopeID, envType, &curID, folderID, now)
		el.SetSortKey(newKey)
		if serr := s.elements.SaveElement(txCtx, el); serr != nil {
			return serr
		}
		for _, raw := range req.Categories {
			catID, perr := vo.ParseId(raw)
			if perr != nil {
				return model.ValidateBlank(map[string]string{"categories": ""})
			}
			if serr := s.envelopes.AddEnvelopeCategory(txCtx, envelopeID, catID); serr != nil {
				return serr
			}
		}
		return s.syncElements(txCtx, budgetID, now)
	})
	if err != nil {
		return nil, err
	}
	children, err := s.envelopeChildren(ctx, b, req.Categories, envType.IsIncomeSide())
	if err != nil {
		return nil, err
	}
	// The new envelope lands at the front of its group, so its dense index is 0.
	return &model.CreateEnvelopeResult{Item: newEnvelopeElementResult(envelopeID, req.Name, req.Icon, curID, folderID, 0, false, envType, children)}, nil
}

// ensureEnvelopeCurrency lets any writer pick the budget's own currency: it may
// be another user's custom currency (the owner's, or one a wipe moved), which
// EnsureUsable refuses to anyone but its owner.
func (s *Service) ensureEnvelopeCurrency(ctx context.Context, b *budgetAggregate, userID, curID vo.Id) error {
	if b.budget.CurrencyID.Equal(curID) {
		return nil
	}
	return s.currency.EnsureUsable(ctx, userID.String(), curID.String())
}

// EnvelopeIcons lists the budget's envelopes (archived ones included) for a
// caller who may update it; the AI icon assignment reads names and icons here.
func (s *Service) EnvelopeIcons(ctx context.Context, userID, budgetID vo.Id) ([]model.BudgetEnvelope, error) {
	b, err := s.loadAggregate(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	if !s.canUpdate(b, userID) {
		return nil, accessDenied()
	}
	out := make([]model.BudgetEnvelope, 0, len(b.envelopes))
	for _, e := range b.envelopes {
		out = append(out, *e)
	}
	return out, nil
}

// ReplaceEnvelopeIcon sets the icon of an envelope of a budget the caller may
// update, but only while it still shows from: one conditional write, so a
// change made in the meantime wins. An archived budget is refused.
func (s *Service) ReplaceEnvelopeIcon(ctx context.Context, userID, budgetID, envelopeID vo.Id, from, to string) (bool, error) {
	if to == "" || to == from {
		return false, nil
	}
	b, err := s.loadAggregate(ctx, budgetID)
	if err != nil {
		return false, err
	}
	if !s.canUpdate(b, userID) {
		return false, accessDenied()
	}
	if aerr := s.requireNotArchived(b); aerr != nil {
		return false, aerr
	}
	if !b.hasEnvelope(envelopeID) {
		return false, nil
	}
	return s.envelopes.ReplaceEnvelopeIcon(ctx, budgetID, envelopeID, from, to, s.clock.Now())
}

// UpdateEnvelope updates an envelope's name/icon/archived + categories (canConfigure).
func (s *Service) UpdateEnvelope(ctx context.Context, userID vo.Id, req model.UpdateEnvelopeRequest) (*model.UpdateEnvelopeResult, error) {
	budgetID, err := vo.ParseId(req.BudgetId)
	if err != nil {
		return nil, model.ValidateBlank(map[string]string{"budgetId": ""})
	}
	envelopeID, err := vo.ParseId(req.Id)
	if err != nil {
		return nil, model.ValidateBlank(map[string]string{"id": ""})
	}
	if err := model.ValidateName("Envelope", req.Name); err != nil {
		return nil, err
	}
	curID, err := vo.ParseId(req.CurrencyId)
	if err != nil {
		return nil, model.ValidateBlank(map[string]string{"currencyId": ""})
	}
	b, err := s.loadAggregate(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	if !s.canConfigure(b, userID) {
		return nil, accessDenied()
	}
	if aerr := s.requireNotArchived(b); aerr != nil {
		return nil, aerr
	}
	if !b.hasEnvelope(envelopeID) {
		return nil, accessDenied()
	}
	now := s.clock.Now()
	var elementKeyOfEnvelope sortkey.Key
	var folderID *vo.Id
	// The side is immutable by construction: there is no side field on update,
	// so it is read from the existing element row (default expense if missing).
	envType := model.ElementEnvelope
	err = s.tx.WithTx(ctx, func(txCtx context.Context) error {
		// The envelope's active debt follows its row's currency. The budget's
		// row lock goes before any element row's.
		if s.debts != nil {
			if derr := s.debts.LockBudget(txCtx, budgetID); derr != nil {
				return derr
			}
		}
		// only a category joining the envelope can bring an active debt in
		current, cerr := s.envelopes.EnvelopeCategoryIDs(txCtx, envelopeID)
		if cerr != nil {
			return cerr
		}
		if derr := s.refuseDebtCarriers(txCtx, b, "categories", newIDs(parseIDs(req.Categories), current)...); derr != nil {
			return derr
		}
		env, gerr := s.envelopes.GetEnvelope(txCtx, envelopeID)
		if gerr != nil {
			return gerr
		}
		env.UpdateName(req.Name, now)
		env.UpdateIcon(req.Icon, now)
		env.SetArchived(req.IsArchived == 1, now)
		if serr := s.envelopes.SaveEnvelope(txCtx, env); serr != nil {
			return serr
		}
		el, eerr := s.elements.GetElementByExternal(txCtx, budgetID, envelopeID)
		if eerr == nil {
			if el.CurrencyID == nil || !el.CurrencyID.Equal(curID) {
				if cerr := s.ensureEnvelopeCurrency(txCtx, b, userID, curID); cerr != nil {
					return cerr
				}
			}
			el.UpdateCurrency(&curID, now)
			if serr := s.elements.SaveElement(txCtx, el); serr != nil {
				return serr
			}
			elementKeyOfEnvelope = el.SortKey
			folderID = el.FolderID
			envType = el.Type
			if s.debts != nil {
				if derr := s.debts.SetElementCurrency(txCtx, budgetID, envelopeID, curID); derr != nil {
					return derr
				}
			}
		}
		if verr := s.validateEnvelopeCategories(txCtx, b, envType.IsIncomeSide(), req.Categories); verr != nil {
			return verr
		}
		// Replace category assignments.
		existing, cerr := s.envelopes.EnvelopeCategoryIDs(txCtx, envelopeID)
		if cerr != nil {
			return cerr
		}
		want := map[string]bool{}
		for _, raw := range req.Categories {
			catID, perr := vo.ParseId(raw)
			if perr != nil {
				return model.ValidateBlank(map[string]string{"categories": ""})
			}
			want[catID.String()] = true
			if serr := s.envelopes.AddEnvelopeCategory(txCtx, envelopeID, catID); serr != nil {
				return serr
			}
		}
		for _, ex := range existing {
			if !want[ex.String()] {
				if serr := s.envelopes.RemoveEnvelopeCategory(txCtx, envelopeID, ex); serr != nil {
					return serr
				}
			}
		}
		return s.syncElements(txCtx, budgetID, now)
	})
	if err != nil {
		return nil, err
	}
	children, err := s.envelopeChildren(ctx, b, req.Categories, envType.IsIncomeSide())
	if err != nil {
		return nil, err
	}
	return &model.UpdateEnvelopeResult{Item: newEnvelopeElementResult(
		envelopeID, req.Name, req.Icon, curID, folderID,
		elementIndex(b.elements, folderID, elementKeyOfEnvelope), req.IsArchived == 1, envType, children,
	)}, nil
}

// DeleteEnvelope removes an envelope + its element (canDelete).
func (s *Service) DeleteEnvelope(ctx context.Context, userID vo.Id, req model.DeleteEnvelopeRequest) (*model.DeleteEnvelopeResult, error) {
	budgetID, err := vo.ParseId(req.BudgetId)
	if err != nil {
		return nil, model.ValidateBlank(map[string]string{"budgetId": ""})
	}
	envelopeID, err := vo.ParseId(req.Id)
	if err != nil {
		return nil, model.ValidateBlank(map[string]string{"id": ""})
	}
	b, err := s.loadAggregate(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	if !s.canDelete(b, userID) {
		return nil, accessDenied()
	}
	if aerr := s.requireNotArchived(b); aerr != nil {
		return nil, aerr
	}
	if !b.hasEnvelope(envelopeID) {
		return nil, accessDenied()
	}
	now := s.clock.Now()
	err = s.tx.WithTx(ctx, func(txCtx context.Context) error {
		// The envelope's debts go with it. The debt hook takes the budget's
		// row lock, which goes before the element row's.
		if s.debts != nil {
			if derr := s.debts.DeleteElementDebts(txCtx, budgetID, envelopeID); derr != nil {
				return derr
			}
		}
		el, eerr := s.elements.GetElementByExternal(txCtx, budgetID, envelopeID)
		if eerr == nil {
			if serr := s.elements.DeleteElement(txCtx, el.ID); serr != nil {
				return serr
			}
		}
		if serr := s.envelopes.DeleteEnvelope(txCtx, envelopeID); serr != nil {
			return serr
		}
		return s.syncElements(txCtx, budgetID, now)
	})
	if err != nil {
		return nil, err
	}
	return &model.DeleteEnvelopeResult{}, nil
}

// parseIDs keeps the ids that parse; the caller validates the rest.
func parseIDs(raw []string) []vo.Id {
	out := make([]vo.Id, 0, len(raw))
	for _, r := range raw {
		if id, err := vo.ParseId(r); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// newIDs are the ids of want not in have.
func newIDs(want, have []vo.Id) []vo.Id {
	out := make([]vo.Id, 0, len(want))
	for _, id := range want {
		if !slices.ContainsFunc(have, id.Equal) {
			out = append(out, id)
		}
	}
	return out
}

// lastElementKey returns the greatest sort key among a budget's elements, so a
// caller can append after it. Unset (archived / child) elements carry no key and
// are naturally excluded by the string comparison.
func lastElementKey(b *budgetAggregate) sortkey.Key {
	var max sortkey.Key
	for _, e := range b.elements {
		if e.SortKey > max {
			max = e.SortKey
		}
	}
	return max
}

// newEnvelopeElementResult builds the model.ParentElementResult for a freshly
// created/updated envelope (no spending yet -> zero money fields). children are
// the envelope's category children (also zero spending). typ reflects the
// envelope's stored (immutable) side.
func newEnvelopeElementResult(id vo.Id, name, icon string, currencyID vo.Id, folderID *vo.Id, position int, archived bool, typ model.ElementType, children []model.ChildElementResult) model.ParentElementResult {
	var fid *string
	if folderID != nil {
		s := folderID.String()
		fid = &s
	}
	if children == nil {
		children = []model.ChildElementResult{}
	}
	return model.ParentElementResult{
		Id: id.String(), Type: int(typ.Int16()), Name: name, Icon: icon,
		CurrencyId: currencyID.String(), IsArchived: boolToInt(archived), FolderId: fid, Position: position,
		Budgeted: "0", Available: "0", Spent: "0", BudgetSpent: "0",
		Upcoming: "0", BudgetUpcoming: "0",
		Children: children, OwnerUserId: nil,
	}
}

// validateEnvelopeCategories checks every requested child id parses, belongs to
// a budget participant, and matches the envelope's side (the homogeneity rule).
// This is deliberately stricter than the historical behavior, which accepted
// arbitrary ids and hid mismatches at read time.
func (s *Service) validateEnvelopeCategories(ctx context.Context, b *budgetAggregate, income bool, categoryIDs []string) error {
	if len(categoryIDs) == 0 {
		return nil
	}
	userIDs := b.participantIDs()
	cats, err := s.metadata.CategoriesByOwners(ctx, userIDs)
	if err != nil {
		return err
	}
	byID := map[string]model.CategoryMeta{}
	for _, c := range cats {
		byID[c.ID] = c
	}
	for _, raw := range categoryIDs {
		if _, perr := vo.ParseId(raw); perr != nil {
			return model.ValidateBlank(map[string]string{"categories": ""})
		}
		c, ok := byID[raw]
		if !ok {
			return errs.NewValidation("Validation failed", errs.FieldError{
				Key: "categories", Message: "Category not found", Code: errs.CodeCategoryNotFound,
			})
		}
		if c.IsIncome != income {
			return errs.NewValidation("Validation failed", errs.FieldError{
				Key: "categories", Message: "An envelope cannot contain both income and expense categories", Code: errs.CodeBudgetEnvelopeSideMixed,
			})
		}
	}
	return nil
}

// envelopeChildren resolves a set of category ids to the response child shape
// (category metadata + zero spending), filtered to the envelope's own side.
// Order follows the requested category ids; the API comparison is
// order-insensitive.
func (s *Service) envelopeChildren(ctx context.Context, b *budgetAggregate, categoryIDs []string, income bool) ([]model.ChildElementResult, error) {
	if len(categoryIDs) == 0 {
		return []model.ChildElementResult{}, nil
	}
	userIDs := b.participantIDs()
	cats, err := s.metadata.CategoriesByOwners(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	byID := map[string]model.CategoryMeta{}
	for _, c := range cats {
		if c.IsIncome != income {
			continue // children render only on their own side
		}
		byID[c.ID] = c
	}
	childType := model.ElementCategory
	if income {
		childType = model.ElementIncomeCategory
	}
	out := make([]model.ChildElementResult, 0, len(categoryIDs))
	for _, cid := range categoryIDs {
		c, ok := byID[cid]
		if !ok {
			continue
		}
		out = append(out, model.ChildElementResult{
			Id: c.ID, Type: int(childType.Int16()), Name: c.Name, Icon: c.Icon,
			IsArchived: boolToInt(c.IsArchived), Spent: "0", BudgetSpent: "0", OwnerUserId: c.OwnerID,
			Upcoming: "0", BudgetUpcoming: "0",
		})
	}
	return out, nil
}

// elementIndex returns the dense 0-based index a key occupies among the live
// elements of a folder, which is what the wire contract calls "position".
// Single-item responses derive it the same way the budget structure does.
func elementIndex(elements []*model.BudgetElement, folderID *vo.Id, key sortkey.Key) int {
	if key == "" {
		return 0
	}
	index := 0
	for _, e := range elements {
		if e.IsSortKeyUnset() || !inFolder(e, folderID) {
			continue
		}
		if e.SortKey < key {
			index++
		}
	}
	return index
}

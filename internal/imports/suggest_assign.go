package imports

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// assignment is what the AI job writes onto one row's empty fields.
type assignment struct {
	row        suggestRow
	categoryID *vo.Id
	payeeID    *vo.Id
	// payeeName is a payee to create, or to reuse when this run already
	// created it, when payeeID is nil.
	payeeName string
	// ownCategory is the category this run's reuse step wrote on a row it
	// could not fill in full: while the row still carries it, the AI may fill
	// the payee the reuse left empty.
	ownCategory *vo.Id
}

// assign writes each row's values into the fields its transaction still has
// empty, one savepoint per row: a row that fails is skipped with a WARN and
// the others proceed. Rows of one merchant share the payee created for it.
// It returns the payee each new-payee name got (created, or found when the
// create lost a race), by similarityText of the name, by link, which fields
// of the rows it wrote are set by now, and the category it wrote.
func (s *Service) assign(ctx context.Context, owner vo.Id, list []assignment) (map[string]vo.Id, map[vo.Id]missingFields, map[vo.Id]vo.Id, error) {
	created := map[string]vo.Id{}
	written := map[vo.Id]missingFields{}
	categories := map[vo.Id]vo.Id{}
	s.lockAssignRows(ctx, owner, list)
	for _, a := range list {
		var newPayee *vo.Id
		var set missingFields
		var wrote bool
		err := s.tx.WithTx(ctx, func(ctx context.Context) error {
			var err error
			a, newPayee, set, wrote, err = s.assignRow(ctx, owner, a, created)
			return err
		})
		if err != nil {
			// Never the error text: a payee name can be in it.
			slog.Warn("import assign row skipped", "user_id", owner.String(), "link_id", a.row.Link.ID.String(), "err_type", fmt.Sprintf("%T", err))
			continue
		}
		// only once the row's savepoint is released: a rolled-back payee must
		// not be handed to the next row
		if newPayee != nil {
			created[similarityText(a.payeeName)] = *newPayee
		}
		if wrote {
			written[a.row.Link.ID] = set
			if a.categoryID != nil && a.ownCategory == nil {
				categories[a.row.Link.ID] = *a.categoryID
			}
		}
	}
	return created, written, categories, nil
}

// current keeps only the values still active, and turns a new-payee name into
// the payee that carries it by now (none when only an archived one does).
func (v suggestVocabulary) current(a assignment) assignment {
	if a.categoryID != nil && !v.active[*a.categoryID] {
		a.categoryID = nil
	}
	if a.payeeID != nil && !v.active[*a.payeeID] {
		a.payeeID = nil
	}
	if a.payeeID == nil && a.payeeName != "" {
		if id, isNew := v.names.resolve(a.payeeName); id != nil {
			a.payeeID, a.payeeName = id, ""
		} else if !isNew {
			a.payeeName = ""
		}
	}
	return a
}

// lockAssignRows takes every row lock of the run, in id order, before the first
// write. Each write holds its transaction row until commit (the account rows are
// locked only at commit, by the revision bump); taking the rows one by one in
// the run's own order while holding earlier ones could deadlock with another
// writer holding several of the same rows (a bulk edit, apply-rule, an accept)
// on PostgreSQL. A lock that fails is left to the row's own savepoint, which
// skips the row.
func (s *Service) lockAssignRows(ctx context.Context, owner vo.Id, list []assignment) {
	seen := map[vo.Id]bool{}
	var ids []vo.Id
	for _, a := range list {
		if id := a.row.Link.TransactionID; id != nil && !seen[*id] {
			seen[*id] = true
			ids = append(ids, *id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	for _, id := range ids {
		err := s.tx.WithTx(ctx, func(ctx context.Context) error { return s.repo.LockTransactionRow(ctx, id) })
		if err != nil {
			slog.Warn("import assign lock failed", "user_id", owner.String(), "transaction_id", id.String(), "err_type", fmt.Sprintf("%T", err))
		}
	}
}

// assignRow locks the transaction and reads it and its link again, so a hand
// edit since the scan is never overwritten: only fields still empty are
// written, and a row gone, moved off the owner's account, of another type or
// with a category by now is left alone: a transaction a rule or the user
// categorised keeps its empty payee (the owner's call), except for the row's
// ownCategory still in place: then only its payee is written. The applied
// snapshot moves for the fields written, as a rule's write does, so a later
// apply-rule may replace them. A payee written also clears a tap's description
// that is still the merchant text (tapDescription). It reports which of the
// two fields the row has once written; a value archived meanwhile leaves its
// field empty.
func (s *Service) assignRow(ctx context.Context, owner vo.Id, a assignment, created map[string]vo.Id) (assignment, *vo.Id, missingFields, bool, error) {
	if a.row.Link.TransactionID == nil {
		return a, nil, missingFields{}, false, nil
	}
	txID := *a.row.Link.TransactionID
	if err := s.repo.LockTransactionRow(ctx, txID); err != nil {
		return a, nil, missingFields{}, false, err
	}
	// Read for each row, under its lock: the locks can take a while, and so
	// can the earlier rows of the run, so a category or payee archived
	// meanwhile is not written, nor a new payee whose name an archived one
	// took. Reference validation alone would accept an archived owned one.
	vocab, err := s.suggestVocabulary(ctx, owner)
	if err != nil {
		return a, nil, missingFields{}, false, err
	}
	a = vocab.current(a)
	l, live, err := s.suggestionTarget(ctx, owner, a.row.Link.ID)
	if err != nil || live == nil || live.ID != txID || live.Type != a.row.Type {
		return a, nil, missingFields{}, false, err
	}
	if live.CategoryID != nil && (a.ownCategory == nil || !live.CategoryID.Equal(*a.ownCategory)) {
		return a, nil, missingFields{}, false, nil
	}
	fillCategory := a.categoryID != nil && live.CategoryID == nil
	payeeID := a.payeeID
	if live.PayeeID != nil {
		payeeID = nil
	}
	var newPayee *vo.Id
	if live.PayeeID == nil && payeeID == nil && a.payeeName != "" {
		if id, ok := created[similarityText(a.payeeName)]; ok {
			payeeID = &id
		} else if s.payees != nil {
			id, err := s.createPayee(ctx, owner, a.payeeName)
			if err != nil {
				return a, nil, missingFields{}, false, err
			}
			payeeID, newPayee = id, id
		}
	}
	if !fillCategory && payeeID == nil {
		return a, nil, missingFields{}, false, nil
	}
	next := model.ImportClassification{CategoryID: live.CategoryID, PayeeID: live.PayeeID, TagID: live.TagID, LabelIDs: live.LabelIDs}
	if fillCategory {
		next.CategoryID, l.AppliedCategoryID = a.categoryID, a.categoryID
	}
	if payeeID != nil {
		next.PayeeID, l.AppliedPayeeID = payeeID, payeeID
	}
	l.AssignedBy = model.ImportAssignedByAI
	req := updateRequest(live, next)
	if payeeID != nil {
		stale, err := s.tapDescription(ctx, l, live)
		if err != nil {
			return a, nil, missingFields{}, false, err
		}
		if stale {
			req.Description = nil
		}
	}
	if _, err := s.txns.UpdateTransaction(ctx, owner, req); err != nil {
		return a, nil, missingFields{}, false, err
	}
	if err := s.repo.UpdateLink(ctx, l); err != nil {
		return a, nil, missingFields{}, false, err
	}
	return a, newPayee, missingFields{Category: next.CategoryID != nil, Payee: next.PayeeID != nil}, true, nil
}

// tapDescription is whether the transaction's description is still the
// merchant text a push provider's tap was created with: the stand-in for a
// payee it did not have, which the payee written now replaces. A description
// the user changed, or a pull provider's (the bank's record), is not.
func (s *Service) tapDescription(ctx context.Context, l *model.ImportTransactionLink, live *model.Transaction) (bool, error) {
	text := strings.TrimSpace(l.ExternalPayee)
	if text == "" || strings.TrimSpace(live.Description) != text {
		return false, nil
	}
	src, err := s.repo.GetSource(ctx, l.SourceID)
	if err != nil {
		return false, err
	}
	return model.ImportProviderIsPush(src.Provider), nil
}

// createPayee creates the payee of a new-payee name. A refusal because that
// exact name exists by now (created meanwhile) reuses the payee if it is
// active, and otherwise gives none (nil), so the row still gets its category.
func (s *Service) createPayee(ctx context.Context, owner vo.Id, name string) (*vo.Id, error) {
	p, err := s.payees.CreatePayee(ctx, owner, name)
	if err != nil {
		if v, ok := errs.AsValidation(err); !ok || v.MsgCode != errs.CodePayeeAlreadyExists {
			return nil, err
		}
		payees, err := s.entities.PayeesByOwner(ctx, owner)
		if err != nil {
			return nil, err
		}
		id, _ := newPayeeNames(payees).resolve(name)
		return id, nil
	}
	id, err := vo.ParseId(p.ID)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// openAssignments gives each uncategorised row to be joined to an open
// suggestion before the AI call that suggestion's values, only for the fields
// the row lacks.
func openAssignments(joins map[vo.Id][]vo.Id, open []model.ImportSuggestion, rows []suggestRow) []assignment {
	byID := make(map[vo.Id]model.ImportSuggestion, len(open))
	for _, o := range open {
		byID[o.ID] = o
	}
	joinedTo := map[vo.Id]model.ImportSuggestion{}
	for id, links := range joins {
		o, ok := byID[id]
		if !ok {
			continue
		}
		for _, l := range links {
			joinedTo[l] = o
		}
	}
	var out []assignment
	for _, r := range rows {
		o, ok := joinedTo[r.Link.ID]
		if !ok || !r.Missing.Category {
			continue
		}
		a := assignment{row: r}
		a.categoryID = o.CategoryID
		if r.Missing.Payee {
			a.payeeID = o.PayeeID
			if o.PayeeID == nil && o.PayeeName != nil {
				a.payeeName = *o.PayeeName
			}
		}
		if a.categoryID != nil || a.payeeID != nil || a.payeeName != "" {
			out = append(out, a)
		}
	}
	return out
}

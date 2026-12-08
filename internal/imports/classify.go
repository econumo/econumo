package imports

import (
	"context"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// ClassifyRows answers what the account owner's import rules do to the rows of
// a file about to be imported, then, where the options and both users' AI
// switches allow, what the AI picks for the categories and payees the rules
// left empty. It writes nothing: the wizard sends the answers back as id and
// name columns of the CSV import.
func (s *Service) ClassifyRows(ctx context.Context, caller vo.Id, req model.ClassifyRowsRequest) (*model.ClassifyRowsResult, error) {
	owner, canCreate, err := s.classifyOwner(ctx, caller, req.AccountID)
	if err != nil {
		return nil, err
	}
	rules, own, err := s.ownerRules(ctx, owner)
	if err != nil {
		return nil, err
	}
	rs := newEverySourceRuleSet(rules)
	rs.income = own.incomeCategories
	out := &model.ClassifyRowsResult{Rows: make([]model.ClassifyRowResult, 0, len(req.Rows)), AISkipped: model.ClassifyAISkippedOff, CanCreate: canCreate}
	for _, row := range req.Rows {
		out.Rows = append(out.Rows, classifyRow(rs, own.names, row))
	}
	if err := s.classifyWithAI(ctx, caller, owner, canCreate, req, out); err != nil {
		return nil, err
	}
	return out, nil
}

func classifyRow(rs ruleSet, names map[vo.Id]string, row model.ClassifyRowInput) model.ClassifyRowResult {
	res := model.ClassifyRowResult{Key: row.Key, Labels: []model.ClassifyRef{}}
	text := strings.TrimSpace(row.Text)
	ev := model.IngestEvent{Description: text, Payee: text, Type: model.TransactionTypeExpense}
	if row.Type == model.TransactionTypeIncome.Alias() {
		ev.Type = model.TransactionTypeIncome
	}
	if row.Payee != nil {
		if p := strings.TrimSpace(*row.Payee); p != "" {
			ev.Payee = p
		}
	}
	// a skipped row is still classified: "Import anyway" brings it back with its answers
	if id := rs.skip(ev); id != nil {
		res.Skip = true
		skipID := id.String()
		res.SkipRuleID = &skipID
	}
	cls := rs.classify(ev)
	entity := func(id *vo.Id) *model.ClassifyEntity {
		if id == nil {
			return nil
		}
		idText := id.String()
		return &model.ClassifyEntity{ID: &idText, Name: names[*id], By: model.ClassifyByRule}
	}
	res.Category, res.Payee = entity(cls.CategoryID), entity(cls.PayeeID)
	if cls.TagID != nil {
		res.Tag = &model.ClassifyRef{ID: cls.TagID.String(), Name: names[*cls.TagID]}
	}
	for _, l := range cls.LabelIDs {
		res.Labels = append(res.Labels, model.ClassifyRef{ID: l.String(), Name: names[l]})
	}
	return res
}

// classifyOwner is whose rules and lists the rows are classified against: the
// caller's, or the account owner's when the file lands in an account shared
// with the caller. canCreate: only the owner or an admin of the account may add
// to the owner's lists.
func (s *Service) classifyOwner(ctx context.Context, caller vo.Id, rawAccountID *string) (owner vo.Id, canCreate bool, err error) {
	if rawAccountID == nil {
		return caller, true, nil
	}
	accountID, err := vo.ParseId(strings.TrimSpace(*rawAccountID))
	if err != nil {
		return vo.Id{}, false, errs.NewNotFound("Account not found")
	}
	owner, writable, err := s.writeAccess(ctx, caller, accountID)
	if err != nil {
		return vo.Id{}, false, err
	}
	if !writable {
		return vo.Id{}, false, errs.NewNotFound("Account not found")
	}
	deleted, err := s.accounts.AccountDeleted(ctx, accountID)
	if err != nil {
		return vo.Id{}, false, err
	}
	if deleted {
		return vo.Id{}, false, &errs.ValidationError{Msg: "Account is deleted", MsgCode: errs.CodeTransactionAccountDeleted}
	}
	if owner.Equal(caller) {
		return owner, true, nil
	}
	canCreate, err = s.accounts.HasAdminGrant(ctx, accountID, caller)
	return owner, canCreate, err
}

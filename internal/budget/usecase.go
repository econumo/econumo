// Service wiring for the budget module: the use-case orchestrator, its many
// dependency seams (the budget Repository, the read-model reports, the currency
// convertor + average rates, the cross-module account/user/metadata lookups),
// the constructor, and the loaded-aggregate helper. Individual use cases live in
// sibling files; the heavy read lives in builder*.go.
package budget

import (
	"context"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Service is the budget module orchestrator. The one Repository constructor
// param splits into its role interfaces here so every use-case file
// references the narrowest surface it actually needs.
type Service struct {
	budgets     BudgetStore
	access      AccessStore
	folders     FolderStore
	envelopes   EnvelopeStore
	elements    ElementStore
	limits      LimitStore
	comments    CommentStore
	read        ReadModel
	convertor   Convertor
	rates       AverageRateLookup
	users       UserLookup
	accounts    AccountLookup
	currency    CurrencyLookup
	metadata    MetadataLookup
	connections Connections
	ops         port.OperationGuard
	tx          port.TxRunner
	clock       port.Clock

	reportLabels ReportLabelLookup
	txLabels     TransactionLabels
	recurring    RecurringSource
	debts        DebtSource
	newIcons     CreatedIcons

	// shiftedConvertor/shiftedRates convert periods starting on a day other than
	// the 1st at the rates inside each window; nil falls back to the defaults.
	shiftedConvertor Convertor
	shiftedRates     AverageRateLookup
}

type ReportLabelLookup interface {
	LabelListView(context.Context, string) ([]model.LabelViewRow, error)
}

func (s *Service) SetReportLabels(l ReportLabelLookup) { s.reportLabels = l }

// SetTransactionLabels wires the label lookup. It is a setter rather
// than a constructor parameter because the transaction repo that backs it is
// built after the budget service at composition time; called once, in BuildAPI.
func (s *Service) SetTransactionLabels(l TransactionLabels) { s.txLabels = l }

// SetRecurring wires the recurring-template source behind the upcoming
// projection; a setter for the same reason as SetTransactionLabels. Unset, the
// projection is empty.
func (s *Service) SetRecurring(r RecurringSource) { s.recurring = r }

// SetCreatedIcons wires who hears of an envelope created on the placeholder
// icon; unset, nobody does.
func (s *Service) SetCreatedIcons(c CreatedIcons) { s.newIcons = c }

// SetDebts wires the debt source; the debt service is built after this one.
// Unset, no element shows a debt.
func (s *Service) SetDebts(d DebtSource) { s.debts = d }

// SetShiftedPeriodRates wires the conversions used for budgets whose periods
// start on a day other than the 1st. Calendar-month budgets keep the default
// convertor and rate lookup, so their figures never depend on this.
func (s *Service) SetShiftedPeriodRates(c Convertor, r AverageRateLookup) {
	s.shiftedConvertor, s.shiftedRates = c, r
}

func (s *Service) convertorFor(startDay int) Convertor {
	if startDay != model.MinPeriodStartDay && s.shiftedConvertor != nil {
		return s.shiftedConvertor
	}
	return s.convertor
}

func (s *Service) ratesFor(startDay int) AverageRateLookup {
	if startDay != model.MinPeriodStartDay && s.shiftedRates != nil {
		return s.shiftedRates
	}
	return s.rates
}

func NewService(
	repo Repository,
	read ReadModel,
	convertor Convertor,
	rates AverageRateLookup,
	users UserLookup,
	accounts AccountLookup,
	currency CurrencyLookup,
	metadata MetadataLookup,
	connections Connections,
	ops port.OperationGuard,
	tx port.TxRunner,
	clock port.Clock,
) *Service {
	return &Service{
		budgets: repo, access: repo, folders: repo, envelopes: repo, elements: repo, limits: repo, comments: repo,
		read: read, convertor: convertor, rates: rates,
		users: users, accounts: accounts, currency: currency, metadata: metadata, connections: connections,
		ops: ops, tx: tx, clock: clock,
	}
}

// budgetAggregate is the loaded budget with its related rows, assembled once and
// passed to the builders (avoids re-querying access/member accounts/folders/
// envelopes/elements repeatedly).
type budgetAggregate struct {
	budget    *model.Budget
	access    []*model.BudgetAccess
	accounts  []model.BudgetAccount
	folders   []*model.BudgetFolder
	envelopes []*model.BudgetEnvelope
	elements  []*model.BudgetElement
}

func (s *Service) loadAggregate(ctx context.Context, budgetID vo.Id) (*budgetAggregate, error) {
	b, err := s.budgets.GetByID(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	access, err := s.access.ListAccess(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	accounts, err := s.budgets.MemberAccounts(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	folders, err := s.folders.ListFolders(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	envelopes, err := s.envelopes.ListEnvelopes(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	elements, err := s.elements.ListElements(ctx, budgetID)
	if err != nil {
		return nil, err
	}
	return &budgetAggregate{budget: b, access: access, accounts: accounts, folders: folders, envelopes: envelopes, elements: elements}, nil
}

// participantIDs are the users whose categories and tags the budget
// shows: the owner and every accepted non-guest participant.
func (a *budgetAggregate) participantIDs() []vo.Id {
	ids := []vo.Id{a.budget.UserID}
	for _, ac := range a.access {
		if ac.IsAccepted && ac.Role != roleGuest() {
			ids = append(ids, ac.UserID)
		}
	}
	return ids
}

// debtScope is what the budget's debts match payments on: the everyday member
// accounts, soft-deleted ones included, as an element's Spent counts them.
func (a *budgetAggregate) debtScope() model.DebtScope {
	return model.DebtScope{BudgetID: a.budget.ID, AccountIDs: everydayIDs(a.accounts)}
}

// hasFolder reports whether folderID is one of this budget's folders. Child
// mutators role-check the request's budget, then reach a folder by its own id;
// this guards against reaching a folder that belongs to a DIFFERENT budget
// (the id alone is not authorization).
func (a *budgetAggregate) hasFolder(folderID vo.Id) bool {
	return a.folder(folderID) != nil
}

func (a *budgetAggregate) folder(folderID vo.Id) *model.BudgetFolder {
	for _, f := range a.folders {
		if f.ID.Equal(folderID) {
			return f
		}
	}
	return nil
}

// hasEnvelope reports whether envelopeID is one of this budget's envelopes (see
// hasFolder for why the id alone is insufficient authorization).
func (a *budgetAggregate) hasEnvelope(envelopeID vo.Id) bool {
	for _, e := range a.envelopes {
		if e.ID.Equal(envelopeID) {
			return true
		}
	}
	return false
}

// requireFreeFolderID rejects a create whose client-supplied id already exists
// in ANY budget: the folder upsert is keyed on id, so reusing a foreign id
// would overwrite that row instead of creating a new one.
func (s *Service) requireFreeFolderID(ctx context.Context, id vo.Id) error {
	_, err := s.folders.GetFolder(ctx, id)
	if err == nil {
		return accessDenied()
	}
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return nil
	}
	return err
}

// requireFreeEnvelopeID is the envelope counterpart of requireFreeFolderID.
func (s *Service) requireFreeEnvelopeID(ctx context.Context, id vo.Id) error {
	_, err := s.envelopes.GetEnvelope(ctx, id)
	if err == nil {
		return accessDenied()
	}
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return nil
	}
	return err
}

// roleGuest returns the guest role (the read-only "reader" role).
func roleGuest() model.BudgetRole { return model.BudgetRoleGuest }

// currentPeriod returns the key of the budget period holding the caller's
// local today (loc is the request timezone), as a UTC-typed wall clock:
// model.Budget timestamps are stored as naive "Y-m-d H:i:s". Snapping in UTC
// instead would start a budget in the NEXT period for a behind-UTC caller on
// the evening before the period rolls over.
func currentPeriod(now time.Time, loc *time.Location, startDay int) time.Time {
	return model.PeriodOf(localToday(now, loc), startDay)
}

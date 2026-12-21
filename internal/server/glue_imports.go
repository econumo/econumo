// Imports glue: adapters satisfying the ports the imports feature declares
// (internal/imports/ports.go). Features never import each other (archtest);
// the composition root bridges them here.
package server

import (
	"context"
	"time"

	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
	appuser "github.com/econumo/econumo/internal/user"
)

// classify-rows sends nothing through a completer without CompleteOnce, so
// the production client must keep it.
var _ imports.OnceCompleter = (*ai.Client)(nil)

type importsAccountSource interface {
	AccountOwner(ctx context.Context, id vo.Id) (vo.Id, error)
	AccountDeleted(ctx context.Context, id vo.Id) (bool, error)
	AccountCurrency(ctx context.Context, id vo.Id) (vo.Id, error)
	AccountListForUser(ctx context.Context, userID vo.Id) ([]model.AccountResult, error)
}

type importsAccountGrants interface {
	HasWriteGrant(ctx context.Context, accountID, userID vo.Id) (bool, error)
	HasAdminGrant(ctx context.Context, accountID, userID vo.Id) (bool, error)
}

type importsCurrencyByID interface {
	GetByID(ctx context.Context, id string) (currencyrepo.CurrencyView, error)
}

// ImportsAccountReader answers the pipeline's account questions from the
// account service, translating the currency id into the ISO code the
// Wallet payload speaks.
type ImportsAccountReader struct {
	accounts   importsAccountSource
	grants     importsAccountGrants
	currencies importsCurrencyByID
}

func NewImportsAccountReader(accounts importsAccountSource, grants importsAccountGrants, currencies importsCurrencyByID) *ImportsAccountReader {
	return &ImportsAccountReader{accounts: accounts, grants: grants, currencies: currencies}
}

func (r *ImportsAccountReader) AccountOwner(ctx context.Context, id vo.Id) (vo.Id, error) {
	return r.accounts.AccountOwner(ctx, id)
}

func (r *ImportsAccountReader) HasWriteGrant(ctx context.Context, accountID, userID vo.Id) (bool, error) {
	return r.grants.HasWriteGrant(ctx, accountID, userID)
}

func (r *ImportsAccountReader) HasAdminGrant(ctx context.Context, accountID, userID vo.Id) (bool, error) {
	return r.grants.HasAdminGrant(ctx, accountID, userID)
}

func (r *ImportsAccountReader) AccountDeleted(ctx context.Context, id vo.Id) (bool, error) {
	return r.accounts.AccountDeleted(ctx, id)
}

func (r *ImportsAccountReader) AccountCurrencyCode(ctx context.Context, id vo.Id) (string, error) {
	currencyID, err := r.accounts.AccountCurrency(ctx, id)
	if err != nil {
		return "", err
	}
	view, err := r.currencies.GetByID(ctx, currencyID.String())
	if err != nil {
		return "", err
	}
	return view.Code, nil
}

func (r *ImportsAccountReader) AccountCurrencyID(ctx context.Context, id vo.Id) (vo.Id, error) {
	return r.accounts.AccountCurrency(ctx, id)
}

func (r *ImportsAccountReader) AccountListForUser(ctx context.Context, userID vo.Id) ([]model.AccountResult, error) {
	return r.accounts.AccountListForUser(ctx, userID)
}

var _ imports.AccountReader = (*ImportsAccountReader)(nil)

type importsCurrencyCodeLookup interface {
	GetIDByCodeForUser(ctx context.Context, userID, code string) (string, error)
}

type importsRateSource interface {
	BaseCurrencyID(ctx context.Context) (vo.Id, error)
	StoredRates(ctx context.Context, start, end time.Time) ([]model.FullRate, error)
	SnappedRatePeriod(ctx context.Context, start, end time.Time) (time.Time, time.Time, error)
}

type importsConvertor interface {
	Convert(ctx context.Context, periodStart, periodEnd time.Time, from, to vo.Id, sum vo.DecimalNumber) (vo.DecimalNumber, error)
}

// ImportsCurrencyConverter wraps the shared convertor with the presence
// check it lacks: the convertor treats a missing rate as 1:1, which is fine
// for a budget total but would import a foreign tap at the wrong amount.
type ImportsCurrencyConverter struct {
	lookup    importsCurrencyCodeLookup
	rates     importsRateSource
	convertor importsConvertor
}

func NewImportsCurrencyConverter(lookup importsCurrencyCodeLookup, rates importsRateSource, convertor importsConvertor) *ImportsCurrencyConverter {
	return &ImportsCurrencyConverter{lookup: lookup, rates: rates, convertor: convertor}
}

func (c *ImportsCurrencyConverter) Convert(ctx context.Context, userID vo.Id, from string, toID vo.Id, amount string, at time.Time) (string, bool, error) {
	fromID, ok, err := c.resolve(ctx, userID, from)
	if err != nil || !ok {
		return "", false, err
	}
	if fromID.Equal(toID) {
		return vo.NewDecimal(amount).String(), true, nil
	}
	start := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	baseID, err := c.rates.BaseCurrencyID(ctx)
	if err != nil {
		return "", false, err
	}
	// The provider snaps [start,end) to the month of the latest published
	// rate at or before end, which can be arbitrarily older than the tap — a
	// currency last rated three months ago must queue as no-rate rather than
	// silently convert at a stale month's average.
	realStart, _, err := c.rates.SnappedRatePeriod(ctx, start, end)
	if err != nil {
		return "", false, err
	}
	atUTC := at.UTC()
	if realStart.Year() != atUTC.Year() || realStart.Month() != atUTC.Month() {
		return "", false, nil
	}
	rates, err := c.rates.StoredRates(ctx, start, end)
	if err != nil {
		return "", false, err
	}
	for _, id := range []vo.Id{fromID, toID} {
		if !id.Equal(baseID) && !hasRate(rates, id) {
			return "", false, nil
		}
	}
	converted, err := c.convertor.Convert(ctx, start, end, fromID, toID, vo.NewDecimal(amount))
	if err != nil {
		return "", false, err
	}
	return converted.String(), true, nil
}

func (c *ImportsCurrencyConverter) resolve(ctx context.Context, userID vo.Id, code string) (vo.Id, bool, error) {
	raw, err := c.lookup.GetIDByCodeForUser(ctx, userID.String(), code)
	if err != nil {
		if _, nf := errs.AsNotFound(err); nf {
			return vo.Id{}, false, nil
		}
		return vo.Id{}, false, err
	}
	id, err := vo.ParseId(raw)
	if err != nil {
		return vo.Id{}, false, err
	}
	return id, true, nil
}

func hasRate(rates []model.FullRate, id vo.Id) bool {
	for _, r := range rates {
		if r.CurrencyID.Equal(id) {
			return true
		}
	}
	return false
}

var _ imports.CurrencyConverter = (*ImportsCurrencyConverter)(nil)

type importsNamedByOwner func(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error)

// ImportsClassificationLister composes the four per-entity owner lists the
// CSV importer already exposes into the one port the rules engine reads.
type ImportsClassificationLister struct {
	categories, payees, tags, labels importsNamedByOwner
}

func NewImportsClassificationLister(categories, payees, tags, labels importsNamedByOwner) *ImportsClassificationLister {
	return &ImportsClassificationLister{categories: categories, payees: payees, tags: tags, labels: labels}
}

func (l *ImportsClassificationLister) CategoriesByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error) {
	return l.categories(ctx, ownerID)
}

func (l *ImportsClassificationLister) PayeesByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error) {
	return l.payees(ctx, ownerID)
}

func (l *ImportsClassificationLister) TagsByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error) {
	return l.tags(ctx, ownerID)
}

func (l *ImportsClassificationLister) LabelsByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error) {
	return l.labels(ctx, ownerID)
}

var _ imports.ClassificationLister = (*ImportsClassificationLister)(nil)

type importsTransactionSource interface {
	ListByAccountIDs(ctx context.Context, accountIDs []vo.Id, filter model.TransactionFilter) ([]*model.Transaction, error)
	GetByID(ctx context.Context, id vo.Id) (*model.Transaction, error)
	LabelsByTransactionIDs(ctx context.Context, ids []vo.Id) (map[string][]string, error)
}

// ImportsTransactionLister narrows the transaction repo's account-list read
// to the matcher's window.
type ImportsTransactionLister struct{ txns importsTransactionSource }

func NewImportsTransactionLister(txns importsTransactionSource) *ImportsTransactionLister {
	return &ImportsTransactionLister{txns: txns}
}

func (l *ImportsTransactionLister) ListByAccount(ctx context.Context, accountID vo.Id, from, to time.Time) ([]*model.Transaction, error) {
	return l.txns.ListByAccountIDs(ctx, []vo.Id{accountID}, model.TransactionFilter{PeriodStart: from, PeriodEnd: to})
}

// GetByID fills in LabelIDs, which the repo's row read leaves empty (labels
// are a join table, not a column): apply-rule compares a transaction's
// current label set against the rule's before it writes.
func (l *ImportsTransactionLister) GetByID(ctx context.Context, id vo.Id) (*model.Transaction, error) {
	t, err := l.txns.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	labels, err := l.txns.LabelsByTransactionIDs(ctx, []vo.Id{id})
	if err != nil {
		return nil, err
	}
	t.LabelIDs = t.LabelIDs[:0]
	for _, raw := range labels[id.String()] {
		lid, err := vo.ParseId(raw)
		if err != nil {
			return nil, err
		}
		t.LabelIDs = append(t.LabelIDs, lid)
	}
	return t, nil
}

var _ imports.TransactionLister = (*ImportsTransactionLister)(nil)

type importsTransactionWriterSource interface {
	CreateTransaction(ctx context.Context, userID vo.Id, req model.CreateTransactionRequest) (*model.CreateTransactionResult, error)
	AutomatedUpdateTransaction(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error)
	AutomatedUpdateTransactionPreservingLabels(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error)
}

// importsTransactionAdapter is the transaction feature's create/update
// use cases, narrowed to what an import touches. Updates are the automated
// variants: the importer's writes are not hand edits, so they leave
// assigned_by to the importer. Update goes through the labels-preserving
// variant: a tip amount correction changes only the amount, never the
// labels the user attached by hand.
type importsTransactionAdapter struct {
	svc importsTransactionWriterSource
}

func NewImportsTransactionWriter(svc importsTransactionWriterSource) imports.TransactionWriter {
	return importsTransactionAdapter{svc: svc}
}

func (a importsTransactionAdapter) CreateTransaction(ctx context.Context, userID vo.Id, req model.CreateTransactionRequest) (*model.CreateTransactionResult, error) {
	return a.svc.CreateTransaction(ctx, userID, req)
}

func (a importsTransactionAdapter) UpdateTransaction(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error) {
	return a.svc.AutomatedUpdateTransactionPreservingLabels(ctx, userID, req)
}

// UpdateTransactionReplacingLabels is the apply-rule path: the rule's label
// set is the user's intent, so it replaces whatever the transaction carries
// instead of preserving it the way a tip amount fix does.
func (a importsTransactionAdapter) UpdateTransactionReplacingLabels(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error) {
	return a.svc.AutomatedUpdateTransaction(ctx, userID, req)
}

var _ imports.TransactionWriter = importsTransactionAdapter{}

type importsOwnerFactsRepo interface {
	GetLanguage(ctx context.Context, id vo.Id) (string, error)
	GetTimezone(ctx context.Context, id vo.Id) (string, error)
	GetByID(ctx context.Context, id vo.Id) (*model.User, error)
}

// ImportsOwnerFacts reads what the suggestion job needs about an account
// owner straight from the user repository.
type ImportsOwnerFacts struct {
	users importsOwnerFactsRepo
	clk   port.Clock
}

func NewImportsOwnerFacts(users importsOwnerFactsRepo, clk port.Clock) *ImportsOwnerFacts {
	return &ImportsOwnerFacts{users: users, clk: clk}
}

func (f *ImportsOwnerFacts) OwnerFacts(ctx context.Context, userID vo.Id) (imports.OwnerInfo, error) {
	u, err := f.users.GetByID(ctx, userID)
	if err != nil {
		return imports.OwnerInfo{}, err
	}
	language, err := f.users.GetLanguage(ctx, userID)
	if err != nil {
		return imports.OwnerInfo{}, err
	}
	timezone, err := f.users.GetTimezone(ctx, userID)
	if err != nil {
		return imports.OwnerInfo{}, err
	}
	return imports.OwnerInfo{
		Language: language, Timezone: timezone,
		Readonly:     u.EffectiveAccessLevel(f.clk.Now()) == model.AccessLevelReadonly,
		AIOff:        !u.AIEnabled(),
		SuggestRules: u.AISuggestRules(),
		SuggestFill:  u.AISuggestFill(),
	}, nil
}

var (
	_ imports.OwnerFacts          = (*ImportsOwnerFacts)(nil)
	_ appuser.AISuggestionClearer = (*imports.Service)(nil)
)

type importsAccountListOverride struct {
	imports.AccountReader
	read AccountListRead
}

func (r importsAccountListOverride) AccountListForUser(ctx context.Context, userID vo.Id) ([]model.AccountResult, error) {
	return r.read(ctx, userID)
}

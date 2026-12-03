// Ports: the consumer-side interfaces this feature declares for capabilities
// other features provide. Implementations are wired in internal/server —
// features never import each other (enforced by internal/test/archtest).
package budget

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// CreatedIcons hears of an envelope created on the placeholder icon. It is
// called inside the create's transaction with the budget's owner; the
// implementation acts only once that transaction commits.
type CreatedIcons interface {
	EnvelopeCreated(ctx context.Context, ownerID, budgetID, id vo.Id)
}

// Connections reports whether two users hold a connection link — the
// precondition for sharing a budget (grant-access may only target a connected
// user). Satisfied by the connection feature at wiring time.
type Connections interface {
	AreConnected(ctx context.Context, a, b vo.Id) (bool, error)
}

// UserLookup resolves a budget participant's id/name/avatar + their currency code.
type UserLookup interface {
	GetOwner(ctx context.Context, userID string) (model.OwnerView, error)
	// DefaultCurrencyID returns the user's stored default currency id, or ""
	// when unset (for createBudget when
	// no currencyId is supplied).
	DefaultCurrencyID(ctx context.Context, userID string) (string, error)
	// SetActiveBudget records the user's active budget id.
	SetActiveBudget(ctx context.Context, userID, budgetID vo.Id) error
	// ClearActiveBudget clears the user's active-budget option when it points at
	// the given budget (no-op otherwise) — called when the user loses access.
	ClearActiveBudget(ctx context.Context, userID, budgetID vo.Id) error
}

// AccountLookup resolves the budget's member accounts + ownership. AccountsByIDs
// deliberately returns soft-deleted accounts too: a deleted member keeps
// counting in the budget.
type AccountLookup interface {
	AccountsByIDs(ctx context.Context, ids []vo.Id) ([]model.AccountView, error)
	AccountOwner(ctx context.Context, accountID vo.Id) (vo.Id, error)
	// OwnedLiveAccountIDs returns the accounts the user OWNS and has not
	// deleted — accounts merely shared with them are excluded. Feeds the
	// accept-access membership seeding.
	OwnedLiveAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
	// OwnedAccountIDs returns every account the user OWNS, soft-deleted
	// ones included: their history still belongs in the user's reports.
	OwnedAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
	// AvailableAccountIDs returns the accounts the user owns or that are
	// shared with them.
	AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
}

// CurrencyLookup resolves a currency id by code (createBudget default
// currency) and gates which currencies a user may denominate a
// budget/element in.
type CurrencyLookup interface {
	// EnsureUsable confirms the currency is usable by the user: global, or
	// their own non-archived custom.
	EnsureUsable(ctx context.Context, userID, currencyID string) error
}

// MetadataLookup resolves the categories + tags (+ payees) owned by a set of
// users (the budget participants), for the structure builder and the
// transaction list. Categories include both income and expense; the builder
// filters.
type MetadataLookup interface {
	CategoriesByOwners(ctx context.Context, userIDs []vo.Id) ([]model.CategoryMeta, error)
	TagsByOwners(ctx context.Context, userIDs []vo.Id) ([]model.TagMeta, error)
	PayeesByOwners(ctx context.Context, userIDs []vo.Id) ([]model.PayeeMeta, error)
	// The ByIDs forms resolve whichever of the ids exist, whoever owns them
	// (a partner writes with their own categories on a shared account);
	// unknown ids are simply absent from the result.
	CategoriesByIDs(ctx context.Context, ids []vo.Id) ([]model.CategoryMeta, error)
	TagsByIDs(ctx context.Context, ids []vo.Id) ([]model.TagMeta, error)
	PayeesByIDs(ctx context.Context, ids []vo.Id) ([]model.PayeeMeta, error)
}

// Convertor is the currency convertor port; the currency feature's convertor
// satisfies it directly (wired at the composition root).
type Convertor interface {
	BulkConvert(ctx context.Context, periodStart, periodEnd time.Time, items map[string][]model.ConvertItem) (map[string]vo.DecimalNumber, error)
}

// AverageRateLookup resolves period-average rates for the financial summary's
// currencyRates block; the currency rate provider satisfies it directly
// (wired at the composition root).
type AverageRateLookup interface {
	AverageRates(ctx context.Context, start, end time.Time) ([]model.FullRate, error)
	// SnappedRatePeriod returns the [start,end) AverageRates actually used (the
	// latest-rate month <= end, the earliest-rate month before the first rate,
	// or the requested period when no rate exists).
	// The currencyRates block reports THIS period.
	SnappedRatePeriod(ctx context.Context, start, end time.Time) (time.Time, time.Time, error)
	BaseCurrencyID(ctx context.Context) (vo.Id, error)
}

// TransactionLabels resolves the labels attached to a set of
// transactions. The budget's own transaction rows join category/payee/tag
// only; labels are many-per-transaction, so they come from a separate batch
// lookup over the transaction feature's join table.
type TransactionLabels interface {
	LabelsByTransactionIDs(ctx context.Context, ids []vo.Id) (map[string][]string, error)
}

// RecurringSource reads the recurring templates the budget projects as
// upcoming money. Satisfied by the recurring feature at wiring time.
type RecurringSource interface {
	// ListByAccountIDs returns the templates whose source OR transfer
	// recipient is one of accountIDs, with their label ids loaded: a transfer
	// from an outside account into a member counts for the budget.
	ListByAccountIDs(ctx context.Context, accountIDs []vo.Id) ([]*model.RecurringTransaction, error)
	// CanEdit reports whether the user may act on a template of the account:
	// its owner, or a non-guest write grant on it.
	CanEdit(ctx context.Context, userID, accountID vo.Id) (bool, error)
}

// DebtSource is the debt feature: the debts attached to the budget's
// elements. Satisfied by the debt service at wiring time. A scope is one
// budget and its everyday accounts, so a debt only ever matches payments on
// its own budget's members.
type DebtSource interface {
	// Views lists every debt of the budget, active and paid off, in creation
	// order. It reads only, so it can run inside a budget transaction.
	Views(ctx context.Context, scope model.DebtScope) ([]model.DebtView, error)
	// Sync takes the budget's row lock, so it must run outside any budget
	// transaction that already holds element rows.
	Sync(ctx context.Context, scope model.DebtScope) error
	Timelines(ctx context.Context, req model.DebtTimelineRequest) (map[string]model.DebtTimeline, error)
	// LockBudget, SetElementCurrency, AlignElementCurrencies,
	// DeleteElementDebts and CloneDebts join
	// the caller's transaction and take the budget's row lock, which goes
	// before any element row lock: a budget write calls LockBudget first.
	LockBudget(ctx context.Context, budgetID vo.Id) error
	// SetElementCurrency moves the element's active debt to the currency.
	SetElementCurrency(ctx context.Context, budgetID, elementID, currencyID vo.Id) error
	// AlignElementCurrencies moves every active debt to its element's
	// currency (the budget's for a row with none of its own).
	AlignElementCurrencies(ctx context.Context, budgetID vo.Id) error
	DeleteElementDebts(ctx context.Context, budgetID, elementID vo.Id) error
	// CloneDebts copies the debts of one budget into another, mapping their
	// elements through elementIDs, and returns the new id of each.
	CloneDebts(ctx context.Context, fromBudgetID, toBudgetID vo.Id, elementIDs map[vo.Id]vo.Id) (map[vo.Id]vo.Id, error)
}

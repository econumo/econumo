// Ports: the consumer-side interfaces the onboarding feature declares for
// capabilities other features and infrastructure provide. Implementations are
// wired in internal/server — features never import each other.
package onboarding

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
)

// BudgetWriter is the budget write the background savings classification makes.
type BudgetWriter interface {
	// MarkSavingsMembers flags accounts that are still live members as savings
	// and skips the rest.
	MarkSavingsMembers(ctx context.Context, userID, budgetID vo.Id, accountIDs []vo.Id) error
}

// AccountReader loads accounts by id; ids that do not exist are left out.
type AccountReader interface {
	AccountsByIDs(ctx context.Context, ids []vo.Id) ([]model.OnboardingAccount, error)
}

// UserFacts is what the AI jobs read about the user: the stored IANA timezone
// ("" when never seen) and language ("" when unknown), and whether AI is inactive for them, opted out or
// read-only (then no job starts). IconAIInactive is also true while their
// "Suggest icons" switch is off.
type UserFacts interface {
	StoredTimezone(ctx context.Context, userID vo.Id) (string, error)
	StoredLanguage(ctx context.Context, userID vo.Id) (string, error)
	AIInactive(ctx context.Context, userID vo.Id) (bool, error)
	IconAIInactive(ctx context.Context, userID vo.Id) (bool, error)
}

// Decider answers decision questions with the configured AI decision model.
// userID names the requesting user (the econumo gateway scheme signs a token
// for it).
type Decider interface {
	Decide(ctx context.Context, userID string, req ai.DecisionRequest) (map[string]ai.Answer, error)
}

// IconUsage lists the icons a user's own non-archived categories show, one
// entry per category (an icon two categories show is listed twice).
type IconUsage interface {
	UsedIcons(ctx context.Context, userID vo.Id) ([]string, error)
}

// AttemptLimiter caps the AI classification per user; every job counts.
type AttemptLimiter interface {
	Allow(ctx context.Context, scope, key string) error
	Reserve(scope, key string) error
}

// Steps are the dependencies of the step writes (finish-import,
// save-categories, save-accounts, save-plan, set-notifications-step,
// turn-on-reminder), the plan suggestions and the
// background import review. Every write goes through the owning feature's own
// use case; a step's writes run inside the step's one transaction.
type Steps struct {
	Tx         port.TxRunner
	Clock      port.Clock
	Users      UserSteps
	Categories CategorySteps
	Accounts   AccountSteps
	Currencies CurrencySteps
	Budgets    BudgetSteps
}

// UserSteps is the user feature: the row lock, the step state and the profile
// currency.
type UserSteps interface {
	// LockForOnboarding takes the user row lock in the caller's transaction.
	LockForOnboarding(ctx context.Context, userID vo.Id) (*model.CurrentUserResult, error)
	MarkOnboardingStep(ctx context.Context, userID vo.Id, step string) (*model.CurrentUserResult, error)
	// SetNotificationsStep writes the notifications step's entry under the row
	// lock, bypassing the progress merger.
	SetNotificationsStep(ctx context.Context, userID vo.Id, state string) (*model.CurrentUserResult, error)
	// TurnOnReminder switches the daily reminder on and reports whether this
	// call switched it.
	TurnOnReminder(ctx context.Context, userID vo.Id) (bool, error)
	// OnboardingUser reads the current user without the lock.
	OnboardingUser(ctx context.Context, userID vo.Id) (*model.CurrentUserResult, error)
	UpdateCurrency(ctx context.Context, userID vo.Id, req model.UpdateCurrencyRequest) (*model.UpdateCurrencyResult, error)
}

// CategorySteps is the category feature's create, sort, archive and icon
// change, plus the caller's own categories (archived included) in display order.
type CategorySteps interface {
	CreateCategory(ctx context.Context, userID vo.Id, req model.CreateCategoryRequest) (*model.CreateCategoryResult, error)
	SortCategoryList(ctx context.Context, userID vo.Id, req model.SortCategoryListRequest) (*model.SortCategoryListResult, error)
	ArchiveCategory(ctx context.Context, userID vo.Id, req model.ArchiveCategoryRequest) (*model.ArchiveCategoryResult, error)
	UnarchiveCategory(ctx context.Context, userID vo.Id, req model.UnarchiveCategoryRequest) (*model.UnarchiveCategoryResult, error)
	// ReplaceIcon changes the icon only while the category still shows from.
	ReplaceIcon(ctx context.Context, userID, id vo.Id, from, to string) (bool, error)
	OwnCategories(ctx context.Context, userID vo.Id) ([]model.CategoryResult, error)
}

// AccountSteps is the account feature's create, folder, move and icon use
// cases, plus the caller's own live accounts (with their icon, currency code
// and whether a hidden folder holds them).
type AccountSteps interface {
	CreateAccount(ctx context.Context, userID vo.Id, req model.CreateAccountRequest) (*model.CreateAccountResult, error)
	OwnLiveAccounts(ctx context.Context, userID vo.Id) ([]model.OnboardingAccount, error)
	GetFolderList(ctx context.Context, userID vo.Id) (*model.GetFolderListResult, error)
	CreateFolder(ctx context.Context, userID vo.Id, req model.CreateFolderRequest) (*model.CreateFolderResult, error)
	HideFolder(ctx context.Context, userID vo.Id, req model.HideFolderRequest) (*model.HideFolderResult, error)
	// DefaultFolder is the folder for an account the user chose no folder for,
	// shown again or created when they have no suitable visible one.
	DefaultFolder(ctx context.Context, userID vo.Id) (vo.Id, error)
	MoveAccount(ctx context.Context, userID vo.Id, req model.MoveAccountRequest) (*model.MoveAccountResult, error)
	// ReplaceIcon changes the icon only while the account still shows from.
	ReplaceIcon(ctx context.Context, userID, id vo.Id, from, to string) (bool, error)
	// ReviseAccounts changes accounts' currency and balance through
	// update-account, resending each account's own name and icon; an unchanged
	// balance writes no correction.
	ReviseAccounts(ctx context.Context, userID vo.Id, changes []model.OnboardingAccountRevision) error
}

// CurrencySteps is the currency feature: the code of a currency the caller may
// use (a global or their own live custom; a NotFound or validation error
// otherwise) and the caller's visible set.
type CurrencySteps interface {
	UsableCurrencyCode(ctx context.Context, userID vo.Id, currencyID string) (string, error)
	HideAllCurrencies(ctx context.Context, userID vo.Id) (*model.HideAllCurrenciesResult, error)
	ShowCurrency(ctx context.Context, userID vo.Id, req model.ShowCurrencyRequest) (*model.ShowCurrencyResult, error)
	FractionDigits(ctx context.Context, currencyID string) (int, error)
}

// BudgetSteps is the budget feature's create, update, add-account,
// remove-account and set-limit use cases, plus the reads that pick the budget, its current period
// and the categories' recent history, and the envelopes' icons.
type BudgetSteps interface {
	CreateBudget(ctx context.Context, userID vo.Id, req model.CreateBudgetRequest) (*model.CreateBudgetResult, error)
	UpdateBudget(ctx context.Context, userID vo.Id, req model.UpdateBudgetRequest) (*model.UpdateBudgetResult, error)
	// UnplannedOwnBudget reports the budget's name and currency, with ok set
	// only when the caller owns it alone (no other participant, invited or
	// accepted) and it has no limit in any period.
	UnplannedOwnBudget(ctx context.Context, userID, budgetID vo.Id) (name, currencyID string, ok bool, err error)
	AddAccount(ctx context.Context, userID vo.Id, req model.AddAccountRequest) (*model.AddAccountResult, error)
	RemoveAccount(ctx context.Context, userID vo.Id, req model.RemoveAccountRequest) (*model.RemoveAccountResult, error)
	CategoryHistory(ctx context.Context, userID, budgetID vo.Id, months int) ([]model.BudgetCategoryHistory, error)
	SetLimit(ctx context.Context, userID vo.Id, req model.SetLimitRequest) (*model.SetLimitResult, error)
	DefaultBudget(ctx context.Context, userID vo.Id, preferred string) (id vo.Id, writable, found bool, err error)
	CurrentPeriod(ctx context.Context, userID, budgetID vo.Id) (time.Time, error)
	// EnvelopeIcons lists the budget's envelopes, archived ones included, for
	// a caller who may update it.
	EnvelopeIcons(ctx context.Context, userID, budgetID vo.Id) ([]model.BudgetEnvelope, error)
	// ReplaceEnvelopeIcon changes the icon only while the envelope still shows from.
	ReplaceEnvelopeIcon(ctx context.Context, userID, budgetID, envelopeID vo.Id, from, to string) (bool, error)
}

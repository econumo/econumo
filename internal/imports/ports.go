// Ports: the consumer-side interfaces this feature declares for capabilities
// other features provide. Implementations are wired in internal/server —
// features never import each other (enforced by internal/test/archtest).
package imports

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// AccountReader is the slice of the account feature the pipeline needs:
// write access (link-account, and an account the user lost access to queues
// instead of failing), dormancy (a deleted account queues too), and the
// currency to convert into.
type AccountReader interface {
	AccountOwner(ctx context.Context, accountID vo.Id) (vo.Id, error)
	HasWriteGrant(ctx context.Context, accountID, userID vo.Id) (bool, error)
	// HasAdminGrant gates what a file import may add to the owner's lists.
	HasAdminGrant(ctx context.Context, accountID, userID vo.Id) (bool, error)
	AccountDeleted(ctx context.Context, accountID vo.Id) (bool, error)
	AccountCurrencyCode(ctx context.Context, accountID vo.Id) (string, error)
	// AccountCurrencyID is the conversion target: a code is ambiguous once a
	// user holds a custom currency with a global one's code.
	AccountCurrencyID(ctx context.Context, accountID vo.Id) (vo.Id, error)
	// AccountListForUser is read once a manual import has committed:
	// transactions_revision moves at commit, so an account list built inside
	// the transaction is one behind.
	AccountListForUser(ctx context.Context, userID vo.Id) ([]model.AccountResult, error)
}

// ReadableAccounts lists the accounts a user can read: owned or an accepted
// share of any role, not deleted, hidden folders included.
type ReadableAccounts interface {
	AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
}

// ReadSnapshotRunner gives every read of the pending list one consistent
// snapshot, so a share revoked or an account deleted meanwhile cannot pair an
// old access answer with rows written after it.
type ReadSnapshotRunner interface {
	WithReadSnapshot(ctx context.Context, fn func(ctx context.Context) error) error
}

// UserRowLocker is the user feature's row lock; CreateSource takes it before its
// first read so two connects cannot insert two sources for one provider.
type UserRowLocker interface {
	LockRow(ctx context.Context, userID vo.Id) error
}

// CurrencyConverter re-denominates amount (decimal text) from code `from`
// (the event's, resolved global-first) into the currency `to` at `at`. ok=false means "no rate for that pair and date" (or an
// unknown code) — the event queues; the shared convertor's silent 1:1
// fallback must never reach an imported amount.
type CurrencyConverter interface {
	Convert(ctx context.Context, userID vo.Id, from string, to vo.Id, amount string, at time.Time) (converted string, ok bool, err error)
}

// TransactionWriter is the transaction feature's create/update use cases, so
// an import goes through exactly the checks a hand-entered transaction does
// (deleted account, write access, idempotency on the request id). Update is
// used only to adopt a corrected amount on a tip-matched transaction.
// UpdateTransactionReplacingLabels is apply-rule's path: a rule's label set
// is a real edit, not an amount fix.
type TransactionWriter interface {
	CreateTransaction(ctx context.Context, userID vo.Id, req model.CreateTransactionRequest) (*model.CreateTransactionResult, error)
	UpdateTransaction(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error)
	UpdateTransactionReplacingLabels(ctx context.Context, userID vo.Id, req model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error)
}

// TransactionLister pre-selects the matcher's candidates: the account's
// transactions with spent_at inside [from, to].
type TransactionLister interface {
	ListByAccount(ctx context.Context, accountID vo.Id, from, to time.Time) ([]*model.Transaction, error)
	// GetByID returns the transaction with LabelIDs populated; errs.NotFound when missing.
	GetByID(ctx context.Context, id vo.Id) (*model.Transaction, error)
}

// ClassificationLister is the owner's current classification vocabulary —
// what a rule may target and what the pipeline may write. Every id a rule
// carries is re-checked against these lists before it reaches
// CreateTransaction, so a category deleted after the rule was saved never
// fails an import.
type ClassificationLister interface {
	CategoriesByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error)
	PayeesByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error)
	TagsByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error)
	LabelsByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error)
}

// PayeeCreator creates a payee owned by ownerID: the AI job's new payee for a
// well-known merchant. It goes through the payee feature's own checks (name
// length, uniqueness).
type PayeeCreator interface {
	CreatePayee(ctx context.Context, ownerID vo.Id, name string) (model.ImportNamed, error)
}

// Completer is one chat completion. nil = AI disabled. userID names the
// requesting user so a metering endpoint can attribute the call.
type Completer interface {
	Complete(ctx context.Context, userID, system, user string, schema *ai.Schema) (string, error)
}

// OnceCompleter is a Completer that sends exactly one request per call and
// returns ai.ErrSchemaRejected instead of retrying without the reply schema,
// so a caller that re-checks consent before every request (classify-rows)
// makes the retry itself. A completer without it gets no file-import calls.
type OnceCompleter interface {
	CompleteOnce(ctx context.Context, userID, system, user string, schema *ai.Schema) (string, error)
}

// Decider answers decision questions with the configured AI decision model;
// nil = no decision model. userID names the requesting user, as for Completer.
type Decider interface {
	Decide(ctx context.Context, userID string, req ai.DecisionRequest) (map[string]ai.Answer, error)
}

// OwnerFacts is what the suggestion job needs about an account owner.
type OwnerFacts interface {
	OwnerFacts(ctx context.Context, userID vo.Id) (OwnerInfo, error)
}

// OwnerInfo: the stored language and timezone ("" when unknown) for the
// prompt; Readonly when the effective access level is readonly and AIOff when
// the user opted out of AI. Either one means no AI call with their data.
// SuggestRules and SuggestFill are the user's two switches: suggest rules, and
// assign category and payee automatically.
type OwnerInfo struct {
	Language, Timezone string
	Readonly, AIOff    bool
	SuggestRules       bool
	SuggestFill        bool
}

// AttemptLimiter caps the unbounded import endpoints per user; every request
// counts. A nil limiter disables protection (tests).
type AttemptLimiter interface {
	Allow(ctx context.Context, scope, key string) error
	Reserve(scope, key string) error
}

const (
	RateScopeIngest          = "ingest"
	RateScopeClaimSetupToken = "import-claim"
	RateScopeSync            = "import-sync"
	RateScopePreviewRule     = "import-preview"
	RateScopeSuggest         = "import-ai-suggest"
	RateScopeClassify        = "import-classify"
	RateScopeBridgeStart     = "import-bridge-start"
	RateScopeBridgeAnswer    = "import-bridge-answer"
	RateScopeBridgeSearch    = "import-bridge-search"
)

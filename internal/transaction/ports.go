// Ports: the consumer-side interfaces this feature declares for capabilities
// other features provide. Implementations are wired in internal/server —
// often directly, but sometimes (ExportLookup, Importer) via an adapter in
// this feature's own repo package composing smaller cross-feature sub-ports.
// Features never import each other (enforced by internal/test/archtest).
package transaction

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Completer is one chat completion. nil = AI disabled. userID names the
// requesting user so a metering endpoint can attribute the call.
type Completer interface {
	Complete(ctx context.Context, userID, system, user string, schema *ai.Schema) (string, error)
}

// StatementCompleter is one multimodal chat completion that reads a statement
// file. nil = statement reading is off.
type StatementCompleter interface {
	CompleteParts(ctx context.Context, userID, system string, parts []ai.Part, schema *ai.Schema, opts ai.CallOptions) (ai.Reply, error)
}

// AIFacts is what the CSV column guesser needs about the caller, re-read
// right before each AI call so an opt-out takes effect at once.
type AIFacts interface {
	AIFacts(ctx context.Context, userID vo.Id) (AIFactsInfo, error)
}

// AIFactsInfo: the stored language ("" when unknown); Readonly when the
// effective access level is readonly, AIOff when the user opted out of AI and
// ImportFilesOff when their "Analyze import files" switch is off.
type AIFactsInfo struct {
	Language                        string
	Readonly, AIOff, ImportFilesOff bool
}

// ImportFilesAIInactive is the gate of every AI reading of an imported file
// (a CSV's first row today, PDF statements later): any of the three means no
// AI call.
func (f AIFactsInfo) ImportFilesAIInactive() bool {
	return f.AIOff || f.Readonly || f.ImportFilesOff
}

// AttemptLimiter caps the AI calls per user. A nil limiter disables
// protection (tests).
type AttemptLimiter interface {
	Allow(ctx context.Context, scope, key string) error
	Reserve(scope, key string) error
}

// ImportIconReviewer picks icons, in the background, for the categories and
// accounts a CSV import created. It is told about every successful import
// request, empty lists included (an import may span several requests). It
// returns at once and never fails the
// import: AI being off, the user's opt-out and the per-user cap are its
// concern.
type ImportIconReviewer interface {
	// ImportStarted holds a pending review while a request is in flight; its
	// release runs when the request ends, however it ends.
	ImportStarted(userID vo.Id) (release func())
	ReviewImportedIcons(ctx context.Context, userID vo.Id, categoryIDs, accountIDs []vo.Id)
}

// HandEditListener is told, inside the edit's DB transaction, about every
// transaction the user changed by hand: any field it carries (type, amounts,
// accounts, category, payee, tag, labels, description, date). A save that
// changes nothing is not reported. An error rolls the edit back. Writes made
// on the user's behalf by automation (the importer's rules and AI) are never
// reported.
type HandEditListener interface {
	EditedByHand(ctx context.Context, transactionID vo.Id) error
}

// UserLookup resolves the author (id, name, avatar).
type UserLookup interface {
	GetOwner(ctx context.Context, userID string) (model.OwnerView, error)
}

// AccountResolver answers ownership/existence questions about an account and
// supplies the account-list embed. The account module's service satisfies the
// list method; ownership is answered by a small repo lookup (AccountOwner).
type AccountResolver interface {
	// AccountOwner returns the owner user id of an account (for the access
	// check). Missing -> *errs.NotFoundError.
	AccountOwner(ctx context.Context, accountID vo.Id) (vo.Id, error)
	// AccountCurrency returns the account's currency id (for transfer
	// amount-recipient normalization). Missing -> *errs.NotFoundError.
	AccountCurrency(ctx context.Context, accountID vo.Id) (vo.Id, error)
	// AccountDeleted reports whether the account is soft-deleted, for the §5a
	// guard that keeps new flows off a deleted account. Missing ->
	// *errs.NotFoundError.
	AccountDeleted(ctx context.Context, accountID vo.Id) (bool, error)
	// AccountListForUser returns the user's available accounts in the wire shape
	// (reverse order), for the create/update/delete result embed.
	AccountListForUser(ctx context.Context, userID vo.Id) ([]model.AccountResult, error)
}

// AccountZeroer re-pins a deleted account's balance at zero after a write that
// moved it (spec §5a). It is a no-op on a live account, and runs INSIDE the
// caller's transaction — the correction and the write that made it necessary
// must commit together, or a crash between them would leave a deleted account
// carrying a balance.
type AccountZeroer interface {
	ZeroDeleted(ctx context.Context, accountID vo.Id, spentAt time.Time, description string) error
}

// VisibleAccounts supplies the account ids a user may read. VisibleAccountIDs
// (own + shared, minus deleted + hidden-folder) backs the app-wide list;
// AvailableAccountIDs (hidden folders included) backs a single account's list,
// since a hidden folder is a display preference, not an access boundary. The
// account module provides both.
type VisibleAccounts interface {
	VisibleAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
	AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
}

// AccountGrants reports whether a connected (non-owner) user holds an
// admin-or-user shared-access grant on an account, for the write-access
// check. Backed by the connection module's AccountAccess repository.
type AccountGrants interface {
	HasWriteGrant(ctx context.Context, accountID, userID vo.Id) (bool, error)
}

// LabelOwnership resolves the owning user for a set of label ids, for
// validating a create/update request's labelIds. A missing id is simply
// absent from the returned map rather than an error, so the caller's
// membership check (id present AND owner == the transaction's account owner)
// rejects both an unknown id and one owned by someone else.
type LabelOwnership interface {
	LabelOwners(ctx context.Context, ids []vo.Id) (map[string]vo.Id, error)
}

// ExportLookup supplies the read-side data the export needs without coupling the
// transaction service to the account/metadata repo packages: the user's
// accessible accounts (own + shared, not deleted) and name resolution for the
// optional category/tag/payee of each transaction. Name lookups return "" when
// the entity is missing.
type ExportLookup interface {
	ExportAccounts(ctx context.Context, userID vo.Id) ([]model.ExportAccount, error)
	CategoryName(ctx context.Context, id vo.Id) (string, error)
	TagName(ctx context.Context, id vo.Id) (string, error)
	PayeeName(ctx context.Context, id vo.Id) (string, error)
	// LabelNames resolves name + position for a batch of label ids in one call.
	// The exporter calls this once with every distinct label id referenced across
	// the whole export (gathered from the repo's LabelsByTransactionIDs batch),
	// never per transaction, so a shared account with many labeled transactions
	// still resolves each label at most once. A missing id is simply absent from
	// the returned map.
	LabelNames(ctx context.Context, ids []vo.Id) (map[string]model.ExportLabel, error)
}

// Importer is the read/write port the import orchestration drives. It abstracts
// the account/metadata repos + create services so app/transaction stays
// decoupled from those packages. All methods run within the service's
// import-wide transaction.
//
// Accepted: its 11-method breadth fronts the import pipeline's find-or-create
// surface (accounts, categories, payees, tags, plus the access check and the
// final save) by design — narrower ports would just push the same surface
// back into the service as several fields (decision recorded at Phase 6
// planning).
type Importer interface {
	// AvailableAccounts returns the user's available (own, not deleted) accounts.
	AvailableAccounts(ctx context.Context, userID vo.Id) ([]model.ImportAccount, error)
	// AccountByID returns an available account by id (nil if not found).
	AccountByID(ctx context.Context, userID vo.Id, id vo.Id) (*model.ImportAccount, error)
	// CanAddTransaction reports whether the user may add a transaction to the
	// account: they own it, or hold an admin/user grant on it.
	CanAddTransaction(ctx context.Context, userID vo.Id, accountID vo.Id) (bool, error)
	// CanCreateForAccountOwner reports whether the user may add categories,
	// payees, tags and labels to the account owner's lists: they own the
	// account or hold an accepted admin grant on it, as the category API asks.
	CanCreateForAccountOwner(ctx context.Context, userID vo.Id, accountID vo.Id) (bool, error)
	// CreateAccount creates a new account (base currency, first/new folder, the
	// placeholder icon, balance 0) and returns its view.
	CreateAccount(ctx context.Context, userID vo.Id, name string) (model.ImportAccount, error)

	// CategoriesByOwner / PayeesByOwner / TagsByOwner / LabelsByOwner return the
	// owner's entities.
	CategoriesByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error)
	PayeesByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error)
	TagsByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error)
	LabelsByOwner(ctx context.Context, ownerID vo.Id) ([]model.ImportNamed, error)
	// CreateCategory creates a category (income type when income==true, else
	// expense; the placeholder icon). CreatePayee/CreateTag create by name.
	CreateCategory(ctx context.Context, ownerID vo.Id, name string, income bool) (model.ImportNamed, error)
	CreatePayee(ctx context.Context, ownerID vo.Id, name string) (model.ImportNamed, error)
	CreateTag(ctx context.Context, ownerID vo.Id, name string) (model.ImportNamed, error)
	// CreateLabel creates a label by name and returns only its id: the import
	// loop tracks label ids per row, never a label's other fields, so there is
	// no need for the model.ImportNamed round trip CreateCategory/CreatePayee/
	// CreateTag return.
	CreateLabel(ctx context.Context, ownerID vo.Id, name string) (vo.Id, error)

	// SaveTransaction persists a built transaction under a fresh NextIdentity
	// id (no idempotency id): the row must not exist yet.
	SaveTransaction(ctx context.Context, t *model.Transaction) error
}

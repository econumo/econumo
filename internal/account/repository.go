package account

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

// AccountStore is the account entity's own persistence surface: identity,
// lookup/listing, the write, and the balance-correction insert. Consumed by
// CreateAccount, DeleteAccount, UpdateAccount, GetAccountList/AccountOwner/
// VisibleAccountIDs (read.go), OrderAccountList, and buildAccountList
// (usecase.go). A missing account returns an *errs.NotFoundError.
type AccountStore interface {
	// NextIdentity allocates a fresh id (accounts and corrections share the pool).
	NextIdentity() vo.Id

	GetByID(ctx context.Context, id vo.Id) (*model.Account, error)

	// TransactionsRevision reads the current revision on its own, for results
	// built from an aggregate loaded before the write that bumped it.
	TransactionsRevision(ctx context.Context, id vo.Id) (int64, error)

	// ListAvailable returns the user's non-deleted accounts.
	ListAvailable(ctx context.Context, userID vo.Id) ([]*model.Account, error)

	// ReplaceIcon sets the icon of the owner's live account only while it is
	// from, in one conditional write; it reports whether a row changed.
	ReplaceIcon(ctx context.Context, id, ownerID vo.Id, from, to string, now time.Time) (bool, error)

	// ListDeleted returns every soft-deleted account across all users (the
	// zero-deleted-accounts migration and self-healing sweep operate globally,
	// not per-user).
	ListDeleted(ctx context.Context) ([]*model.Account, error)

	// ListIDsByOwner returns every account the user owns, soft-deleted ones
	// included.
	ListIDsByOwner(ctx context.Context, userID vo.Id) ([]vo.Id, error)

	// LockByOwner locks every account row the user owns, in id order (FOR
	// UPDATE on PostgreSQL, nothing on SQLite).
	LockByOwner(ctx context.Context, userID vo.Id) error

	// CountAvailable returns how many non-deleted accounts the user has, accepted
	// shared ones included.
	CountAvailable(ctx context.Context, userID vo.Id) (int, error)

	// Save upserts the account; kind and limit are written only on insert.
	Save(ctx context.Context, a *model.Account) error

	// SaveKind writes the account's kind and limit (and updated_at).
	SaveKind(ctx context.Context, a *model.Account) error

	// SaveCorrection inserts a balance-correction transaction (type income/expense
	// by sign; amount is the absolute value).
	SaveCorrection(ctx context.Context, c model.AccountCorrection) error
}

// AccessStore persists the per-account grants (accounts_access) plus the two
// per-user cleanup reads revocation needs. A missing grant returns an
// *errs.NotFoundError.
type AccessStore interface {
	Get(ctx context.Context, accountID, userID vo.Id) (*model.AccountAccess, error)
	Save(ctx context.Context, a *model.AccountAccess) error
	Delete(ctx context.Context, accountID, userID vo.Id) error
	ListByAccount(ctx context.Context, accountID vo.Id) ([]*model.AccountAccess, error)
	ListReceived(ctx context.Context, userID vo.Id) ([]*model.AccountAccess, error)
	ListPendingReceived(ctx context.Context, userID vo.Id) ([]*model.AccountAccess, error)
	ListIssued(ctx context.Context, userID vo.Id) ([]*model.AccountAccess, error)
	// DeleteOption removes the user's accounts_options row for the account.
	DeleteOption(ctx context.Context, accountID, userID vo.Id) error
}

// PositionStore is the per-user account ordering surface (the accounts_options
// table). An account's order is per-user, so it lives here rather than on the
// account itself. Consumed by CreateAccount and MoveAccount (writes) and
// buildAccountList (usecase.go, the read for the embed).
type PositionStore interface {
	// SortKeysByUser returns every account's per-user sort key, keyed by account
	// id. Accounts with no options row are absent.
	SortKeysByUser(ctx context.Context, userID vo.Id) (map[string]sortkey.Key, error)

	// SaveSortKey upserts a per-user sort key row.
	SaveSortKey(ctx context.Context, accountID, userID vo.Id, key sortkey.Key, now time.Time) error
}

// BalanceReader computes account balances from the transactions table.
// Consumed by CreateAccount/UpdateAccount (the single-account balance) and
// buildAccountList (usecase.go, the bulk balances for a list).
type BalanceReader interface {
	// Balance returns one account's balance as of `before` (exclusive on
	// spent_at), normalized to the wire decimal form.
	Balance(ctx context.Context, accountID vo.Id, before time.Time) (string, error)

	// Balances returns balances for all the user's non-deleted accounts as of
	// `before`, keyed by account id (normalized decimal strings).
	Balances(ctx context.Context, userID vo.Id, before time.Time) (map[string]string, error)

	// TransactionsCount returns how many rows the account's transaction list
	// holds (either side of a transfer); clients size their downloads by it.
	TransactionsCount(ctx context.Context, accountID vo.Id) (int64, error)

	// TransactionsCounts returns TransactionsCount for all the user's
	// non-deleted accounts, keyed by account id.
	TransactionsCounts(ctx context.Context, userID vo.Id) (map[string]int64, error)
}

// Repository is the account aggregate's full persistence port — the composite
// of AccountStore, PositionStore and BalanceReader. It exists for wiring (one
// constructor param in server.go); consumers depend on the narrowest role they
// actually use.
type Repository interface {
	AccountStore
	PositionStore
	BalanceReader
}

// FolderStore is the folder entity's own persistence surface: identity,
// lookup/listing, write and delete. Consumed by CreateAccount's
// resolveAccountFolder/defaultFolderOr, CreateFolder/createFolderTx,
// UpdateFolder, toggleVisibility (Hide/ShowFolder), ReplaceFolder,
// resetFolderPositions, OrderFolderList (folder_usecase.go), GetFolderList/
// VisibleAccountIDs (read.go), OrderAccountList (order.go), and sortedFolders/
// buildAccountList (usecase.go).
type FolderStore interface {
	// NextIdentity allocates a fresh folder id.
	NextIdentity() vo.Id

	GetByID(ctx context.Context, id vo.Id) (*model.Folder, error)

	// ListByUser returns the user's folders (unordered; the caller sorts by
	// position).
	ListByUser(ctx context.Context, userID vo.Id) ([]*model.Folder, error)

	// CountByUser returns how many folders the user has.
	CountByUser(ctx context.Context, userID vo.Id) (int, error)

	Save(ctx context.Context, f *model.Folder) error

	// Delete removes a folder row (its membership rows cascade).
	Delete(ctx context.Context, id vo.Id) error
}

// FolderMembership is the folder/account join-table surface. Consumed by
// CreateAccount (place the new account), OrderAccountList (move an account
// between folders), ReplaceFolder (move accounts off a deleted folder),
// VisibleAccountIDs (read.go), and buildAccountList (usecase.go, the
// folderId embed).
type FolderMembership interface {
	// MembershipsByUser returns folderID -> []accountID for the user's folders.
	MembershipsByUser(ctx context.Context, userID vo.Id) (map[string][]string, error)

	// FolderAccountIDs returns the account ids in a folder.
	FolderAccountIDs(ctx context.Context, folderID vo.Id) ([]string, error)

	// AddAccount adds an account to a folder (idempotent).
	AddAccount(ctx context.Context, folderID, accountID vo.Id) error

	// RemoveAccount removes an account from a folder.
	RemoveAccount(ctx context.Context, folderID, accountID vo.Id) error
}

// PlacementStore is the per-user order of the embedded apps (app_placements) and
// the mark of the folder new apps go to. Apps are opaque ids here: whether one
// is installed is not this store's concern, so rows of uninstalled apps are
// listed too.
type PlacementStore interface {
	PlacementsByUser(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error)

	SavePlacement(ctx context.Context, userID vo.Id, p model.AppPlacement, now time.Time) error

	// SavePlacementKey writes the key alone, so a repair never touches the folder.
	// An app without a placement is left without one.
	SavePlacementKey(ctx context.Context, userID, appID vo.Id, key sortkey.Key, now time.Time) error

	MovePlacements(ctx context.Context, fromFolderID, toFolderID vo.Id, now time.Time) error

	// SetAppsFolder moves the mark to folderID. Two statements, in this order
	// because the unique index refuses a second marked folder: call it inside a
	// transaction. An *errs.NotFoundError when the user has no such folder; the old
	// mark is gone by then, so the transaction must roll back.
	SetAppsFolder(ctx context.Context, userID, folderID vo.Id) error
}

// FolderRepository is the folder aggregate's full persistence port — the
// composite of FolderStore, FolderMembership and PlacementStore. It exists for
// wiring (one constructor param in server.go); consumers depend on the narrowest
// role they actually use.
type FolderRepository interface {
	FolderStore
	FolderMembership
	PlacementStore
}

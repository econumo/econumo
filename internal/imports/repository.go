package imports

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type Repository interface {
	InsertSource(ctx context.Context, s *model.ImportSource) error
	GetSource(ctx context.Context, id vo.Id) (*model.ImportSource, error)
	GetSourceByUserProvider(ctx context.Context, userID vo.Id, provider string) (*model.ImportSource, error)
	ListSourcesByUser(ctx context.Context, userID vo.Id) ([]model.ImportSource, error)
	// MarkSourceSynced writes last_synced_at and updated_at, TouchSource
	// updated_at alone, ReconnectSource the name and credential: each leaves
	// the others' columns to a concurrent writer.
	MarkSourceSynced(ctx context.Context, id vo.Id, at time.Time) error
	TouchSource(ctx context.Context, id vo.Id, at time.Time) error
	ReconnectSource(ctx context.Context, id vo.Id, name, credentialCiphertext string, at time.Time) error
	// SetSourceLogin records a successful sign-in at a bridge and the
	// service's current name, unless the connection's number has moved on.
	SetSourceLogin(ctx context.Context, id vo.Id, number int64, loginID, name string, at time.Time) (current bool, err error)
	// EndSourceConnection raises the number, empties the login id and deletes
	// the stored connection.
	EndSourceConnection(ctx context.Context, id vo.Id, at time.Time) error
	// PutBridgeConnection stores the encrypted connection of a source and
	// returns its new revision; GetBridgeConnection returns (nil, nil) for none.
	PutBridgeConnection(ctx context.Context, sourceID vo.Id, connectionID, ciphertext string, at time.Time) (revision int64, err error)
	GetBridgeConnection(ctx context.Context, sourceID vo.Id) (*model.EBridgeConnection, error)
	ListBridgeConnectionSources(ctx context.Context, userID vo.Id) ([]vo.Id, error)
	// PutBridgeTicket keeps the newest ticket of a connection. A due ticket is
	// one whose connection is no longer stored; claiming it moves its next
	// attempt, and false means that another pass was faster.
	PutBridgeTicket(ctx context.Context, connectionID, provider, ticket string, at time.Time) error
	ListDueBridgeTickets(ctx context.Context, at time.Time) ([]model.EBridgeTicket, error)
	ClaimBridgeTicket(ctx context.Context, t model.EBridgeTicket, next time.Time) (claimed bool, err error)
	PostponeBridgeTicket(ctx context.Context, t model.EBridgeTicket, next time.Time) error
	DeleteBridgeTicket(ctx context.Context, t model.EBridgeTicket) error
	// ListRemovedEBridgeConnections are the stored connections of bridges the
	// operator removed, ListUnfinishedEBridgeSources the sources no account
	// ever came through.
	ListRemovedEBridgeConnections(ctx context.Context) ([]model.ImportSourceRef, error)
	ListUnfinishedEBridgeSources(ctx context.Context, before time.Time) ([]model.ImportSourceRef, error)
	// ForgetRemovedEBridges empties the secret of bridges removed before the
	// time that have nothing left to be told.
	ForgetRemovedEBridges(ctx context.Context, before time.Time) error
	SetSourcePendingEnabled(ctx context.Context, id vo.Id, enabled bool, at time.Time) error
	SetSourceSyncInterval(ctx context.Context, id vo.Id, hours int, at time.Time) error
	DeleteSource(ctx context.Context, id vo.Id) error

	// UpsertCredentialKey/GetCredentialKey/DeleteCredentialKey manage the
	// single wrapped data-encryption key per user; GetCredentialKey returns
	// (nil, nil) when the user has none yet.
	UpsertCredentialKey(ctx context.Context, k *model.ImportCredentialKey) error
	GetCredentialKey(ctx context.Context, userID vo.Id) (*model.ImportCredentialKey, error)
	DeleteCredentialKey(ctx context.Context, userID vo.Id) error

	InsertAccountLink(ctx context.Context, l *model.ImportAccountLink) error
	UpdateAccountLink(ctx context.Context, l *model.ImportAccountLink) error
	DeleteAccountLink(ctx context.Context, id vo.Id) error
	GetAccountLink(ctx context.Context, id vo.Id) (*model.ImportAccountLink, error)
	ListAccountLinksBySource(ctx context.Context, sourceID vo.Id) ([]model.ImportAccountLink, error)

	// InsertEvent is the inbox dedupe point: a payload already stored for the
	// source (same hash) is dropped and inserted=false is returned.
	InsertEvent(ctx context.Context, e *model.ImportEvent) (inserted bool, err error)
	GetEvent(ctx context.Context, id vo.Id) (*model.ImportEvent, error)
	UpdateEventStatus(ctx context.Context, id vo.Id, status string, parseError *string) error
	DeleteEvent(ctx context.Context, id vo.Id) error
	ListEventsBySourceStatus(ctx context.Context, sourceID vo.Id, status string) ([]model.ImportEvent, error)

	InsertRun(ctx context.Context, r *model.ImportRun) error
	GetRun(ctx context.Context, id vo.Id) (*model.ImportRun, error)
	UpdateRun(ctx context.Context, r *model.ImportRun) error
	// ListRunsByUser returns newest first; sourceID nil lists every run for
	// the user, else only runs for that source.
	ListRunsByUser(ctx context.Context, userID vo.Id, sourceID *vo.Id, limit int) ([]model.ImportRun, error)

	InsertLink(ctx context.Context, l *model.ImportTransactionLink) error
	GetLink(ctx context.Context, id vo.Id) (*model.ImportTransactionLink, error)
	// LockLink takes the link's row lock in the caller's transaction; read
	// the link again after it, before deciding anything from its status.
	LockLink(ctx context.Context, id vo.Id) error
	UpdateLink(ctx context.Context, l *model.ImportTransactionLink) error
	ClearSiblingAIMarks(ctx context.Context, transactionID, keepLinkID vo.Id) error
	DeleteLink(ctx context.Context, id vo.Id) error
	GetLinkByExternalKey(ctx context.Context, sourceID vo.Id, externalAccountID, externalTransactionID string) (*model.ImportTransactionLink, error)
	ListLinksByTransaction(ctx context.Context, transactionID vo.Id) ([]model.ImportTransactionLink, error)
	ListLinksBySource(ctx context.Context, sourceID vo.Id) ([]model.ImportTransactionLink, error)
	// ListLinksBySourcePage is the history page: newest tap first.
	ListLinksBySourcePage(ctx context.Context, sourceID vo.Id, limit, offset int) ([]model.ImportTransactionLink, error)
	ListLinksByRun(ctx context.Context, runID vo.Id) ([]model.ImportTransactionLink, error)
	// DeleteQueuedLinksByExternalAccount purges only queued rows: seen rows
	// (linked/skipped/tombstone) are the dedupe memory and must survive.
	DeleteQueuedLinksByExternalAccount(ctx context.Context, sourceID vo.Id, externalAccountID string) error

	// rules
	InsertRule(ctx context.Context, r *model.ImportRule) error
	UpdateRule(ctx context.Context, r *model.ImportRule) error
	DeleteRule(ctx context.Context, id vo.Id) error
	GetRule(ctx context.Context, id vo.Id) (*model.ImportRule, error)
	ListRulesByUser(ctx context.Context, userID vo.Id) ([]model.ImportRule, error)
	// applied-label snapshot on ledger rows
	ReplaceLinkAppliedLabels(ctx context.Context, linkID vo.Id, labelIDs []vo.Id) error
	ListLinkAppliedLabels(ctx context.Context, linkID vo.Id) ([]vo.Id, error)
	// AI rule suggestions
	InsertSuggestion(ctx context.Context, s *model.ImportSuggestion) error
	AddSuggestionLinks(ctx context.Context, suggestionID vo.Id, linkIDs []vo.Id, now time.Time) (bool, error)
	ExistingLinkIDs(ctx context.Context, linkIDs []vo.Id) ([]vo.Id, error)
	GetSuggestion(ctx context.Context, id vo.Id) (*model.ImportSuggestion, error)
	// LockSuggestion takes the suggestion's row lock in the caller's
	// transaction and reads it again with its links (NotFound once deleted).
	LockSuggestion(ctx context.Context, id vo.Id) (*model.ImportSuggestion, error)
	ListOpenSuggestionsByUser(ctx context.Context, userID vo.Id) ([]model.ImportSuggestion, error)
	DeleteSuggestion(ctx context.Context, id vo.Id) error
	ReleaseSuggestionLinks(ctx context.Context, id vo.Id, linkIDs []vo.Id) (bool, error)

	// LockTransactionRow takes the transaction's row lock in the caller's
	// transaction; a missing row is not an error.
	LockTransactionRow(ctx context.Context, transactionID vo.Id) error
	// scope=all for preview/apply
	ListLinksByUser(ctx context.Context, userID vo.Id) ([]model.ImportTransactionLink, error)
	ListLinksIntoUserAccounts(ctx context.Context, userID vo.Id) ([]model.ImportTransactionLink, error)

	// NextPendingFetchSeq increments the source's fetch counter in ONE statement
	// and returns the new value; run outside any transaction, before the fetch is
	// sent.
	NextPendingFetchSeq(ctx context.Context, sourceID vo.Id) (int64, error)
	// LockSourceForPending takes the source row lock (FOR NO KEY UPDATE on
	// PostgreSQL) and returns its ciphertext (nil when none) and its current
	// pending_fetch_seq; errs.NotFound when the source is gone.
	LockSourceForPending(ctx context.Context, sourceID vo.Id) (credential *string, fetchSeq int64, err error)
	// KeyShareUser / KeyShareAccount take FOR KEY SHARE on the users / accounts
	// row (a plain read on SQLite); errs.NotFound when the row is gone.
	KeyShareUser(ctx context.Context, userID vo.Id) error
	KeyShareAccount(ctx context.Context, accountID vo.Id) error
	// LockAccountLink takes the link's row lock (FOR UPDATE on PostgreSQL) and
	// returns the full current row; errs.NotFound when gone.
	LockAccountLink(ctx context.Context, linkID vo.Id) (*model.ImportAccountLink, error)
	SetAccountLinkPendingAppliedSeq(ctx context.Context, linkID vo.Id, seq int64) error
	SetAccountLinkPendingFetchedAt(ctx context.Context, linkID vo.Id, at time.Time) error
	SetAccountLinkPendingCheckedAt(ctx context.Context, linkID vo.Id, at time.Time) error
	// UpsertPendingTransaction keys on (account link, external id): an existing
	// row keeps its id and first_seen_at; every other column is replaced.
	UpsertPendingTransaction(ctx context.Context, p *model.ImportPendingTransaction) error
	ListPendingByAccountLink(ctx context.Context, linkID vo.Id) ([]model.ImportPendingTransaction, error)
	DeletePendingTransaction(ctx context.Context, id vo.Id) error
	// ClearPendingByAccountLink deletes the link's rows and sets its
	// pending_checked_at NULL (pending_applied_seq is kept).
	ClearPendingByAccountLink(ctx context.Context, linkID vo.Id) error
	// ClearPendingBySource does the same for every link of the source.
	ClearPendingBySource(ctx context.Context, sourceID vo.Id) error
	// ListPendingByAccount returns the rows of every link (any mode) whose
	// account_id is accountID.
	ListPendingByAccount(ctx context.Context, accountID vo.Id) ([]model.ImportPendingView, error)
}

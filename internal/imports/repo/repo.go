package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/infra/txrevision"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type (
	sourceRow                 = sqlitegen.ImportSource
	eventRow                  = sqlitegen.ImportEvent
	runRow                    = sqlitegen.GetImportRunByIDRow
	linkRow                   = sqlitegen.ImportTransactionLink
	insertSourceParams        = sqlitegen.InsertImportSourceParams
	insertEventParams         = sqlitegen.InsertImportEventParams
	updateEventParams         = sqlitegen.UpdateImportEventStatusParams
	insertRunParams           = sqlitegen.InsertImportRunParams
	updateRunParams           = sqlitegen.UpdateImportRunParams
	insertLinkParams          = sqlitegen.InsertImportTransactionLinkParams
	linkByExternalKeyPs       = sqlitegen.GetImportTransactionLinkByExternalKeyParams
	siblingLinksAIPs          = sqlitegen.ClearImportTransactionSiblingLinksAIParams
	accountLinkRow            = sqlitegen.ImportAccountLink
	insertAccountLinkParams   = sqlitegen.InsertImportAccountLinkParams
	updateAccountLinkParams   = sqlitegen.UpdateImportAccountLinkParams
	sourceByUserProviderPs    = sqlitegen.GetImportSourceByUserProviderParams
	eventsBySourceStatusPs    = sqlitegen.ListImportEventsBySourceStatusParams
	updateLinkParams          = sqlitegen.UpdateImportTransactionLinkParams
	purgeQueuedLinksParams    = sqlitegen.DeleteQueuedImportTransactionLinksByExternalAccountParams
	markSourceSyncedParams    = sqlitegen.MarkImportSourceSyncedParams
	touchSourceParams         = sqlitegen.TouchImportSourceParams
	reconnectSourceParams     = sqlitegen.ReconnectImportSourceParams
	setSourcePendingParams    = sqlitegen.SetImportSourcePendingEnabledParams
	setSyncIntervalParams     = sqlitegen.SetImportSourceSyncIntervalParams
	bridgeConnectionsRow      = sqlitegen.ListImportBridgeConnectionsRow
	renameSourcesProviderPs   = sqlitegen.RenameImportSourcesProviderParams
	renameRunsProviderPs      = sqlitegen.RenameImportRunsProviderParams
	credentialKeyRow          = sqlitegen.ImportCredentialKey
	upsertCredentialKeyParams = sqlitegen.UpsertImportCredentialKeyParams
	runsByUserParams          = sqlitegen.ListImportRunsByUserParams
	runsBySourceParams        = sqlitegen.ListImportRunsBySourceParams
	linksPageParams           = sqlitegen.ListImportTransactionLinksBySourcePageParams
	ruleRow                   = sqlitegen.ImportRule
	insertRuleParams          = sqlitegen.InsertImportRuleParams
	updateRuleParams          = sqlitegen.UpdateImportRuleParams
	ruleLabelRow              = sqlitegen.ImportRuleLabel
	insertRuleLabelParams     = sqlitegen.InsertImportRuleLabelParams
	linkAppliedLabelRow       = sqlitegen.ImportLinkAppliedLabel
	insertLinkAppliedParams   = sqlitegen.InsertImportLinkAppliedLabelParams
	suggestionRow             = sqlitegen.ImportSuggestion
	suggestionLinkRow         = sqlitegen.ImportSuggestionLink
	insertSuggestionParams    = sqlitegen.InsertImportSuggestionParams
	insertSuggestionLinkPs    = sqlitegen.InsertImportSuggestionLinkParams
	touchSuggestionParams     = sqlitegen.TouchOpenImportSuggestionParams
	deleteSuggestionLinkPs    = sqlitegen.DeleteImportSuggestionLinkParams
	pendingRow                = sqlitegen.ImportPendingTransaction
	pendingViewRow            = sqlitegen.ListImportPendingTransactionsByAccountRow
	upsertPendingParams       = sqlitegen.UpsertImportPendingTransactionParams
	sourcePendingLockRow      = sqlitegen.LockImportSourceForPendingRow
	linkAppliedSeqParams      = sqlitegen.SetImportAccountLinkPendingAppliedSeqParams
	linkCheckedAtParams       = sqlitegen.SetImportAccountLinkPendingCheckedAtParams
	ebridgeRow                = sqlitegen.ImportBridge
	upsertEBridgeParams       = sqlitegen.UpsertImportBridgeParams
	removeEBridgeParams       = sqlitegen.RemoveImportBridgeParams
	ebridgeConnectionsRow     = sqlitegen.ListImportEBridgeConnectionsRow
	setSourceLoginParams      = sqlitegen.SetImportSourceLoginParams
	endConnectionParams       = sqlitegen.EndImportSourceConnectionParams
	putConnectionParams       = sqlitegen.PutImportBridgeConnectionParams
	putTicketParams           = sqlitegen.PutImportBridgeTicketParams
	ticketRow                 = sqlitegen.ImportBridgeTicket
	claimTicketParams         = sqlitegen.ClaimImportBridgeTicketParams
	postponeTicketParams      = sqlitegen.PostponeImportBridgeTicketParams
	deleteTicketParams        = sqlitegen.DeleteImportBridgeTicketParams
	countTicketsRow           = sqlitegen.CountImportBridgeTicketsRow
	removedConnectionRow      = sqlitegen.ListConnectionsOfRemovedImportBridgesRow
	unfinishedSourceRow       = sqlitegen.ListUnfinishedImportBridgeSourcesRow
	bridgeConnectionRow       = sqlitegen.ImportBridgeConnection
	linkFetchedAtParams       = sqlitegen.SetImportAccountLinkPendingFetchedAtParams
)

// querier method signatures mirror the sqlc-generated ones exactly, including
// *string for ListImportTransactionLinksByTransaction's parameter: sqlc infers
// a pointer there because transaction_id is a nullable column, even though the
// query only ever binds a non-NULL id.
type querier interface {
	InsertImportSource(ctx context.Context, db backend.DBTX, p insertSourceParams) error
	GetImportSourceByID(ctx context.Context, db backend.DBTX, id string) (sourceRow, error)
	InsertImportEvent(ctx context.Context, db backend.DBTX, p insertEventParams) (int64, error)
	GetImportEventByID(ctx context.Context, db backend.DBTX, id string) (eventRow, error)
	UpdateImportEventStatus(ctx context.Context, db backend.DBTX, p updateEventParams) error
	InsertImportRun(ctx context.Context, db backend.DBTX, p insertRunParams) error
	GetImportRunByID(ctx context.Context, db backend.DBTX, id string) (runRow, error)
	UpdateImportRun(ctx context.Context, db backend.DBTX, p updateRunParams) error
	InsertImportTransactionLink(ctx context.Context, db backend.DBTX, p insertLinkParams) error
	GetImportTransactionLinkByExternalKey(ctx context.Context, db backend.DBTX, p linkByExternalKeyPs) (linkRow, error)
	ListImportTransactionLinksByTransaction(ctx context.Context, db backend.DBTX, transactionID *string) ([]linkRow, error)
	ClearImportTransactionLinksAssignedBy(ctx context.Context, db backend.DBTX, transactionID *string) error
	ClearImportTransactionSiblingLinksAI(ctx context.Context, db backend.DBTX, p siblingLinksAIPs) error

	GetImportSourceByUserProvider(ctx context.Context, db backend.DBTX, p sourceByUserProviderPs) (sourceRow, error)
	ListImportSourcesByUser(ctx context.Context, db backend.DBTX, userID string) ([]sourceRow, error)
	DeleteImportSource(ctx context.Context, db backend.DBTX, id string) error
	InsertImportAccountLink(ctx context.Context, db backend.DBTX, p insertAccountLinkParams) error
	UpdateImportAccountLink(ctx context.Context, db backend.DBTX, p updateAccountLinkParams) error
	DeleteImportAccountLink(ctx context.Context, db backend.DBTX, id string) error
	GetImportAccountLinkByID(ctx context.Context, db backend.DBTX, id string) (accountLinkRow, error)
	ListImportAccountLinksBySource(ctx context.Context, db backend.DBTX, sourceID string) ([]accountLinkRow, error)
	DeleteImportEvent(ctx context.Context, db backend.DBTX, id string) error
	DeleteImportTransactionLink(ctx context.Context, db backend.DBTX, id string) error
	ListImportEventsBySourceStatus(ctx context.Context, db backend.DBTX, p eventsBySourceStatusPs) ([]eventRow, error)
	GetImportTransactionLinkByID(ctx context.Context, db backend.DBTX, id string) (linkRow, error)
	LockImportLink(ctx context.Context, db backend.DBTX, id string) error
	UpdateImportTransactionLink(ctx context.Context, db backend.DBTX, p updateLinkParams) error
	ListImportTransactionLinksBySource(ctx context.Context, db backend.DBTX, sourceID string) ([]linkRow, error)
	ListImportTransactionLinksBySourcePage(ctx context.Context, db backend.DBTX, p linksPageParams) ([]linkRow, error)
	DeleteQueuedImportTransactionLinksByExternalAccount(ctx context.Context, db backend.DBTX, p purgeQueuedLinksParams) error

	MarkImportSourceSynced(ctx context.Context, db backend.DBTX, p markSourceSyncedParams) error
	TouchImportSource(ctx context.Context, db backend.DBTX, p touchSourceParams) error
	ReconnectImportSource(ctx context.Context, db backend.DBTX, p reconnectSourceParams) error
	SetImportSourcePendingEnabled(ctx context.Context, db backend.DBTX, p setSourcePendingParams) error
	SetImportSourceSyncInterval(ctx context.Context, db backend.DBTX, p setSyncIntervalParams) error
	ListImportBridgeConnections(ctx context.Context, db backend.DBTX) ([]bridgeConnectionsRow, error)
	ListImportSourceIDsByProvider(ctx context.Context, db backend.DBTX, provider string) ([]string, error)
	ListImportBridges(ctx context.Context, db backend.DBTX) ([]ebridgeRow, error)
	UpsertImportBridge(ctx context.Context, db backend.DBTX, p upsertEBridgeParams) error
	RemoveImportBridge(ctx context.Context, db backend.DBTX, p removeEBridgeParams) (int64, error)
	MarkImportBridgeAnswerKeySeen(ctx context.Context, db backend.DBTX, id string) error
	ListImportEBridgeConnections(ctx context.Context, db backend.DBTX) ([]ebridgeConnectionsRow, error)
	SetImportSourceLogin(ctx context.Context, db backend.DBTX, p setSourceLoginParams) (int64, error)
	EndImportSourceConnection(ctx context.Context, db backend.DBTX, p endConnectionParams) error
	PutImportBridgeConnection(ctx context.Context, db backend.DBTX, p putConnectionParams) (int64, error)
	GetImportBridgeConnection(ctx context.Context, db backend.DBTX, sourceID string) (bridgeConnectionRow, error)
	DeleteImportBridgeConnection(ctx context.Context, db backend.DBTX, sourceID string) error
	ListImportBridgeConnectionSources(ctx context.Context, db backend.DBTX, userID string) ([]string, error)
	PutImportBridgeTicket(ctx context.Context, db backend.DBTX, p putTicketParams) error
	ListDueImportBridgeTickets(ctx context.Context, db backend.DBTX, at time.Time) ([]ticketRow, error)
	ClaimImportBridgeTicket(ctx context.Context, db backend.DBTX, p claimTicketParams) (int64, error)
	PostponeImportBridgeTicket(ctx context.Context, db backend.DBTX, p postponeTicketParams) error
	DeleteImportBridgeTicket(ctx context.Context, db backend.DBTX, p deleteTicketParams) error
	CountImportBridgeTickets(ctx context.Context, db backend.DBTX) ([]countTicketsRow, error)
	GetImportBridge(ctx context.Context, db backend.DBTX, id string) (ebridgeRow, error)
	ListConnectionsOfRemovedImportBridges(ctx context.Context, db backend.DBTX) ([]removedConnectionRow, error)
	ListUnfinishedImportBridgeSources(ctx context.Context, db backend.DBTX, before time.Time) ([]unfinishedSourceRow, error)
	ForgetRemovedImportBridges(ctx context.Context, db backend.DBTX, before *time.Time) error
	SetImportAccountLinkPendingFetchedAt(ctx context.Context, db backend.DBTX, p linkFetchedAtParams) error
	RenameImportSourcesProvider(ctx context.Context, db backend.DBTX, p renameSourcesProviderPs) (int64, error)
	RenameImportRunsProvider(ctx context.Context, db backend.DBTX, p renameRunsProviderPs) error
	UpsertImportCredentialKey(ctx context.Context, db backend.DBTX, p upsertCredentialKeyParams) error
	GetImportCredentialKey(ctx context.Context, db backend.DBTX, userID string) (credentialKeyRow, error)
	DeleteImportCredentialKey(ctx context.Context, db backend.DBTX, userID string) error
	ListImportRunsByUser(ctx context.Context, db backend.DBTX, p runsByUserParams) ([]runRow, error)
	ListImportRunsBySource(ctx context.Context, db backend.DBTX, p runsBySourceParams) ([]runRow, error)
	ListImportTransactionLinksByRun(ctx context.Context, db backend.DBTX, runID *string) ([]linkRow, error)

	InsertImportRule(ctx context.Context, db backend.DBTX, p insertRuleParams) error
	UpdateImportRule(ctx context.Context, db backend.DBTX, p updateRuleParams) error
	DeleteImportRule(ctx context.Context, db backend.DBTX, id string) error
	GetImportRuleByID(ctx context.Context, db backend.DBTX, id string) (ruleRow, error)
	ListImportRulesByUser(ctx context.Context, db backend.DBTX, userID string) ([]ruleRow, error)
	DeleteImportRuleLabels(ctx context.Context, db backend.DBTX, ruleID string) error
	InsertImportRuleLabel(ctx context.Context, db backend.DBTX, p insertRuleLabelParams) error
	ListImportRuleLabels(ctx context.Context, db backend.DBTX, ruleID string) ([]ruleLabelRow, error)
	ListImportRuleLabelsByUser(ctx context.Context, db backend.DBTX, userID string) ([]ruleLabelRow, error)
	DeleteImportLinkAppliedLabels(ctx context.Context, db backend.DBTX, linkID string) error
	InsertImportLinkAppliedLabel(ctx context.Context, db backend.DBTX, p insertLinkAppliedParams) error
	ListImportLinkAppliedLabels(ctx context.Context, db backend.DBTX, linkID string) ([]linkAppliedLabelRow, error)
	InsertImportSuggestion(ctx context.Context, db backend.DBTX, p insertSuggestionParams) error
	InsertImportSuggestionLink(ctx context.Context, db backend.DBTX, p insertSuggestionLinkPs) error
	TouchOpenImportSuggestion(ctx context.Context, db backend.DBTX, p touchSuggestionParams) (int64, error)
	LockImportSuggestion(ctx context.Context, db backend.DBTX, id string) (int64, error)
	DeleteImportSuggestionLink(ctx context.Context, db backend.DBTX, p deleteSuggestionLinkPs) error
	GetImportSuggestionByID(ctx context.Context, db backend.DBTX, id string) (suggestionRow, error)
	ListOpenImportSuggestionsByUser(ctx context.Context, db backend.DBTX, userID string) ([]suggestionRow, error)
	ListImportSuggestionLinks(ctx context.Context, db backend.DBTX, suggestionID string) ([]suggestionLinkRow, error)
	ListOpenImportSuggestionLinksByUser(ctx context.Context, db backend.DBTX, userID string) ([]suggestionLinkRow, error)
	DeleteImportSuggestion(ctx context.Context, db backend.DBTX, id string) error
	LockImportTransactionRow(ctx context.Context, db backend.DBTX, transactionID string) error
	ListImportTransactionLinksByUser(ctx context.Context, db backend.DBTX, userID string) ([]linkRow, error)
	ListImportTransactionLinksIntoUserAccounts(ctx context.Context, db backend.DBTX, userID string) ([]linkRow, error)
	ClearImportLinkAppliedCategoryOfUser(ctx context.Context, db backend.DBTX, userID string) error
	ClearImportLinkAppliedPayeeOfUser(ctx context.Context, db backend.DBTX, userID string) error
	ClearImportLinkAppliedTagOfUser(ctx context.Context, db backend.DBTX, userID string) error
	ClearImportLinkAppliedRuleOfUser(ctx context.Context, db backend.DBTX, userID string) error

	NextImportSourcePendingFetchSeq(ctx context.Context, db backend.DBTX, id string) (int64, error)
	LockImportSourceForPending(ctx context.Context, db backend.DBTX, id string) (sourcePendingLockRow, error)
	KeyShareImportUser(ctx context.Context, db backend.DBTX, id string) (string, error)
	KeyShareImportAccount(ctx context.Context, db backend.DBTX, id string) (string, error)
	LockImportAccountLink(ctx context.Context, db backend.DBTX, id string) (accountLinkRow, error)
	SetImportAccountLinkPendingAppliedSeq(ctx context.Context, db backend.DBTX, p linkAppliedSeqParams) error
	SetImportAccountLinkPendingCheckedAt(ctx context.Context, db backend.DBTX, p linkCheckedAtParams) error
	UpsertImportPendingTransaction(ctx context.Context, db backend.DBTX, p upsertPendingParams) error
	ListImportPendingTransactionsByAccountLink(ctx context.Context, db backend.DBTX, accountLinkID string) ([]pendingRow, error)
	DeleteImportPendingTransaction(ctx context.Context, db backend.DBTX, id string) error
	DeleteImportPendingTransactionsByAccountLink(ctx context.Context, db backend.DBTX, accountLinkID string) error
	ClearImportAccountLinkPendingCheckedAt(ctx context.Context, db backend.DBTX, id string) error
	DeleteImportPendingTransactionsBySource(ctx context.Context, db backend.DBTX, sourceID string) error
	ClearImportAccountLinksPendingCheckedAtBySource(ctx context.Context, db backend.DBTX, sourceID string) error
	ListImportPendingTransactionsByAccount(ctx context.Context, db backend.DBTX, accountID *string) ([]pendingViewRow, error)
}

type Repo struct {
	tx     *backend.TxManager
	q      querier
	rev    *txrevision.Bumper
	driver string
}

var _ imports.Repository = (*Repo)(nil)

func NewRepo(driver string, tx *backend.TxManager) *Repo {
	switch driver {
	case "sqlite":
		return &Repo{tx: tx, q: sqliteQuerier{}, rev: txrevision.New(driver, tx), driver: driver}
	case "postgresql":
		return &Repo{tx: tx, q: pgsqlQuerier{}, rev: txrevision.New(driver, tx), driver: driver}
	default:
		panic("importsrepo: unknown database driver " + driver)
	}
}

func (r *Repo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *Repo) InsertSource(ctx context.Context, s *model.ImportSource) error {
	return r.q.InsertImportSource(ctx, r.db(ctx), insertSourceParams{
		ID: s.ID.String(), UserID: s.UserID.String(), Provider: s.Provider, Name: s.Name,
		CredentialCiphertext: s.CredentialCiphertext, Status: s.Status, LastSyncedAt: s.LastSyncedAt,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	})
}

func (r *Repo) GetSource(ctx context.Context, id vo.Id) (*model.ImportSource, error) {
	row, err := r.q.GetImportSourceByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Import source not found")
		}
		return nil, err
	}
	return sourceFromRow(row)
}

func sourceFromRow(row sourceRow) (*model.ImportSource, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	s := &model.ImportSource{
		ID: id, UserID: userID, Provider: row.Provider, Name: row.Name,
		CredentialCiphertext: row.CredentialCiphertext, Status: row.Status, LastSyncedAt: row.LastSyncedAt,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, PendingEnabled: row.PendingEnabled,
		ConnectionNumber: row.ConnectionNumber, SyncIntervalHours: int(row.SyncIntervalHours),
	}
	if row.LoginID != nil {
		s.LoginID, s.Connected = *row.LoginID, true
	}
	return s, nil
}

func (r *Repo) InsertEvent(ctx context.Context, e *model.ImportEvent) (bool, error) {
	n, err := r.q.InsertImportEvent(ctx, r.db(ctx), insertEventParams{
		ID: e.ID.String(), SourceID: e.SourceID.String(), RunID: optionalID(e.RunID),
		Payload: e.Payload, PayloadHash: e.PayloadHash, Status: e.Status, ParseError: e.ParseError,
		ReceivedAt: e.ReceivedAt,
	})
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (r *Repo) GetEvent(ctx context.Context, id vo.Id) (*model.ImportEvent, error) {
	row, err := r.q.GetImportEventByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Import event not found")
		}
		return nil, err
	}
	return eventFromRow(row)
}

func (r *Repo) UpdateEventStatus(ctx context.Context, id vo.Id, status string, parseError *string) error {
	// run_id is left as-is by passing the stored value back: read first so a
	// status update never detaches an event from its run.
	cur, err := r.q.GetImportEventByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errs.NewNotFound("Import event not found")
		}
		return err
	}
	return r.q.UpdateImportEventStatus(ctx, r.db(ctx), updateEventParams{
		Status: status, ParseError: parseError, RunID: cur.RunID, ID: id.String(),
	})
}

func eventFromRow(row eventRow) (*model.ImportEvent, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	sourceID, err := vo.ParseId(row.SourceID)
	if err != nil {
		return nil, err
	}
	runID, err := parseOptionalID(row.RunID)
	if err != nil {
		return nil, err
	}
	return &model.ImportEvent{
		ID: id, SourceID: sourceID, RunID: runID, Payload: row.Payload, PayloadHash: row.PayloadHash,
		Status: row.Status, ParseError: row.ParseError, ReceivedAt: row.ReceivedAt,
	}, nil
}

func optionalID(id *vo.Id) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func parseOptionalID(s *string) (*vo.Id, error) {
	if s == nil {
		return nil, nil
	}
	id, err := vo.ParseId(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func (r *Repo) InsertRun(ctx context.Context, run *model.ImportRun) error {
	if run.Trigger == "" {
		run.Trigger = model.ImportRunTriggerManual
	}
	return r.q.InsertImportRun(ctx, r.db(ctx), insertRunParams{
		ID: run.ID.String(), UserID: run.UserID.String(), SourceID: run.SourceID.String(), Provider: run.Provider,
		Params: run.Params, Status: run.Status,
		ImportedCount: int64(run.ImportedCount), MatchedCount: int64(run.MatchedCount),
		SkippedCount: int64(run.SkippedCount), FailedCount: int64(run.FailedCount),
		QueuedCount: int64(run.QueuedCount), AmountsUpdatedCount: int64(run.AmountsUpdatedCount),
		Trigger: run.Trigger, Errors: encodeRunErrors(run.Errors),
		StartedAt: run.StartedAt, FinishedAt: run.FinishedAt,
	})
}

func (r *Repo) GetRun(ctx context.Context, id vo.Id) (*model.ImportRun, error) {
	row, err := r.q.GetImportRunByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Import run not found")
		}
		return nil, err
	}
	return runFromRow(row)
}

func (r *Repo) UpdateRun(ctx context.Context, run *model.ImportRun) error {
	return r.q.UpdateImportRun(ctx, r.db(ctx), updateRunParams{
		Status:        run.Status,
		ImportedCount: int64(run.ImportedCount), MatchedCount: int64(run.MatchedCount),
		SkippedCount: int64(run.SkippedCount), FailedCount: int64(run.FailedCount),
		QueuedCount: int64(run.QueuedCount), AmountsUpdatedCount: int64(run.AmountsUpdatedCount),
		Errors:     encodeRunErrors(run.Errors),
		FinishedAt: run.FinishedAt, ID: run.ID.String(),
	})
}

func encodeRunErrors(errs []model.ImportRunError) string {
	if len(errs) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(errs)
	return string(b)
}

func decodeRunErrors(raw string) ([]model.ImportRunError, error) {
	out := []model.ImportRunError{}
	if raw == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func runFromRow(row runRow) (*model.ImportRun, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	sourceID, err := vo.ParseId(row.SourceID)
	if err != nil {
		return nil, err
	}
	errsList, err := decodeRunErrors(row.Errors)
	if err != nil {
		return nil, err
	}
	return &model.ImportRun{
		ID: id, UserID: userID, SourceID: sourceID, Provider: row.Provider, Params: row.Params, Status: row.Status,
		ImportedCount: int(row.ImportedCount), MatchedCount: int(row.MatchedCount),
		SkippedCount: int(row.SkippedCount), FailedCount: int(row.FailedCount),
		QueuedCount: int(row.QueuedCount), AmountsUpdatedCount: int(row.AmountsUpdatedCount),
		Trigger: row.Trigger, Errors: errsList,
		StartedAt: row.StartedAt, FinishedAt: row.FinishedAt,
	}, nil
}

func (r *Repo) InsertLink(ctx context.Context, l *model.ImportTransactionLink) error {
	if l.TransactionID != nil {
		if err := r.rev.BumpWhere(ctx, "id = ?", l.TransactionID.String()); err != nil {
			return err
		}
	}
	return r.q.InsertImportTransactionLink(ctx, r.db(ctx), insertLinkParams{
		ID: l.ID.String(), SourceID: l.SourceID.String(), RunID: optionalID(l.RunID), EventID: optionalID(l.EventID),
		ExternalAccountID: l.ExternalAccountID, ExternalTransactionID: l.ExternalTransactionID,
		TransactionID: optionalID(l.TransactionID), Status: l.Status,
		ExternalPayee: l.ExternalPayee, ExternalDescription: l.ExternalDescription,
		ExternalAmount: l.ExternalAmount, ExternalCurrency: l.ExternalCurrency, ExternalPostedAt: l.ExternalPostedAt,
		AppliedCategoryID: optionalID(l.AppliedCategoryID), AppliedPayeeID: optionalID(l.AppliedPayeeID),
		AppliedTagID: optionalID(l.AppliedTagID), AppliedRuleID: optionalID(l.AppliedRuleID),
		ImportedAt: l.ImportedAt, AssignedBy: assignedByColumn(l.AssignedBy),
	})
}

func (r *Repo) GetLinkByExternalKey(ctx context.Context, sourceID vo.Id, externalAccountID, externalTransactionID string) (*model.ImportTransactionLink, error) {
	row, err := r.q.GetImportTransactionLinkByExternalKey(ctx, r.db(ctx), linkByExternalKeyPs{
		SourceID: sourceID.String(), ExternalAccountID: externalAccountID, ExternalTransactionID: externalTransactionID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Import link not found")
		}
		return nil, err
	}
	return linkFromRow(row)
}

// ClearAssignedByTransaction forgets who classified every link of the
// transaction: the user has just edited it by hand.
func (r *Repo) ClearAssignedByTransaction(ctx context.Context, transactionID vo.Id) error {
	id := transactionID.String()
	if err := r.rev.BumpWhere(ctx, "id = ? AND EXISTS (SELECT 1 FROM import_transaction_links WHERE transaction_id = transactions.id AND assigned_by = 'ai')", id); err != nil {
		return err
	}
	return r.q.ClearImportTransactionLinksAssignedBy(ctx, r.db(ctx), &id)
}

// ClearSiblingAIMarks drops the 'ai' marker from the transaction's other
// links: a rule has just written its classification through keepLinkID.
func (r *Repo) ClearSiblingAIMarks(ctx context.Context, transactionID, keepLinkID vo.Id) error {
	id, keep := transactionID.String(), keepLinkID.String()
	if err := r.rev.BumpWhere(ctx, "id = ? AND EXISTS (SELECT 1 FROM import_transaction_links WHERE transaction_id = transactions.id AND id <> ? AND assigned_by = 'ai')", id, keep); err != nil {
		return err
	}
	return r.q.ClearImportTransactionSiblingLinksAI(ctx, r.db(ctx), siblingLinksAIPs{TransactionID: &id, ID: keep})
}

func (r *Repo) ListLinksByTransaction(ctx context.Context, transactionID vo.Id) ([]model.ImportTransactionLink, error) {
	id := transactionID.String()
	rows, err := r.q.ListImportTransactionLinksByTransaction(ctx, r.db(ctx), &id)
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportTransactionLink, 0, len(rows))
	for _, row := range rows {
		l, err := linkFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, nil
}

func linkFromRow(row linkRow) (*model.ImportTransactionLink, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	sourceID, err := vo.ParseId(row.SourceID)
	if err != nil {
		return nil, err
	}
	l := &model.ImportTransactionLink{
		ID: id, SourceID: sourceID,
		ExternalAccountID: row.ExternalAccountID, ExternalTransactionID: row.ExternalTransactionID, Status: row.Status,
		ExternalPayee: row.ExternalPayee, ExternalDescription: row.ExternalDescription,
		ExternalAmount: vo.NewDecimal(row.ExternalAmount).String(), ExternalCurrency: row.ExternalCurrency,
		ExternalPostedAt: row.ExternalPostedAt, ImportedAt: row.ImportedAt,
	}
	if row.AssignedBy != nil {
		l.AssignedBy = model.ImportAssignedBy(*row.AssignedBy)
	}
	for _, f := range []struct {
		src *string
		dst **vo.Id
	}{
		{row.RunID, &l.RunID}, {row.EventID, &l.EventID}, {row.TransactionID, &l.TransactionID},
		{row.AppliedCategoryID, &l.AppliedCategoryID}, {row.AppliedPayeeID, &l.AppliedPayeeID},
		{row.AppliedTagID, &l.AppliedTagID}, {row.AppliedRuleID, &l.AppliedRuleID},
	} {
		v, err := parseOptionalID(f.src)
		if err != nil {
			return nil, err
		}
		*f.dst = v
	}
	return l, nil
}

func (r *Repo) GetSourceByUserProvider(ctx context.Context, userID vo.Id, provider string) (*model.ImportSource, error) {
	row, err := r.q.GetImportSourceByUserProvider(ctx, r.db(ctx), sourceByUserProviderPs{UserID: userID.String(), Provider: provider})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Import source not found")
		}
		return nil, err
	}
	return sourceFromRow(row)
}

func (r *Repo) ListSourcesByUser(ctx context.Context, userID vo.Id) ([]model.ImportSource, error) {
	rows, err := r.q.ListImportSourcesByUser(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportSource, 0, len(rows))
	for _, row := range rows {
		s, err := sourceFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, nil
}

func (r *Repo) DeleteSource(ctx context.Context, id vo.Id) error {
	if err := r.rev.BumpWhere(ctx, "id IN (SELECT transaction_id FROM import_transaction_links WHERE source_id = ?)", id.String()); err != nil {
		return err
	}
	return r.q.DeleteImportSource(ctx, r.db(ctx), id.String())
}

func (r *Repo) InsertAccountLink(ctx context.Context, l *model.ImportAccountLink) error {
	return r.q.InsertImportAccountLink(ctx, r.db(ctx), insertAccountLinkParams{
		ID: l.ID.String(), SourceID: l.SourceID.String(), ExternalAccountID: l.ExternalAccountID, ExternalName: l.ExternalName,
		ExternalCurrency: l.ExternalCurrency, AccountID: optionalID(l.AccountID), Mode: l.Mode, CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
	})
}

func (r *Repo) UpdateAccountLink(ctx context.Context, l *model.ImportAccountLink) error {
	return r.q.UpdateImportAccountLink(ctx, r.db(ctx), updateAccountLinkParams{
		ExternalCurrency: l.ExternalCurrency, AccountID: optionalID(l.AccountID), Mode: l.Mode, UpdatedAt: l.UpdatedAt, ID: l.ID.String(),
	})
}

func (r *Repo) DeleteAccountLink(ctx context.Context, id vo.Id) error {
	return r.q.DeleteImportAccountLink(ctx, r.db(ctx), id.String())
}

func (r *Repo) GetAccountLink(ctx context.Context, id vo.Id) (*model.ImportAccountLink, error) {
	row, err := r.q.GetImportAccountLinkByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Import account link not found")
		}
		return nil, err
	}
	return accountLinkFromRow(row)
}

func (r *Repo) ListAccountLinksBySource(ctx context.Context, sourceID vo.Id) ([]model.ImportAccountLink, error) {
	rows, err := r.q.ListImportAccountLinksBySource(ctx, r.db(ctx), sourceID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportAccountLink, 0, len(rows))
	for _, row := range rows {
		l, err := accountLinkFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, nil
}

func accountLinkFromRow(row accountLinkRow) (*model.ImportAccountLink, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	sourceID, err := vo.ParseId(row.SourceID)
	if err != nil {
		return nil, err
	}
	accountID, err := parseOptionalID(row.AccountID)
	if err != nil {
		return nil, err
	}
	return &model.ImportAccountLink{
		ID: id, SourceID: sourceID, ExternalAccountID: row.ExternalAccountID, ExternalName: row.ExternalName,
		ExternalCurrency: row.ExternalCurrency, AccountID: accountID, Mode: row.Mode, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		PendingCheckedAt: row.PendingCheckedAt, PendingAppliedSeq: row.PendingAppliedSeq, PendingFetchedAt: row.PendingFetchedAt,
	}, nil
}

func (r *Repo) DeleteEvent(ctx context.Context, id vo.Id) error {
	return r.q.DeleteImportEvent(ctx, r.db(ctx), id.String())
}

func (r *Repo) DeleteLink(ctx context.Context, id vo.Id) error {
	return r.q.DeleteImportTransactionLink(ctx, r.db(ctx), id.String())
}

func (r *Repo) ListEventsBySourceStatus(ctx context.Context, sourceID vo.Id, status string) ([]model.ImportEvent, error) {
	rows, err := r.q.ListImportEventsBySourceStatus(ctx, r.db(ctx), eventsBySourceStatusPs{SourceID: sourceID.String(), Status: status})
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportEvent, 0, len(rows))
	for _, row := range rows {
		e, err := eventFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, nil
}

func (r *Repo) GetLink(ctx context.Context, id vo.Id) (*model.ImportTransactionLink, error) {
	row, err := r.q.GetImportTransactionLinkByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Import link not found")
		}
		return nil, err
	}
	return linkFromRow(row)
}

func (r *Repo) LockLink(ctx context.Context, id vo.Id) error {
	err := r.q.LockImportLink(ctx, r.db(ctx), id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return errs.NewNotFound("Import link not found")
	}
	return err
}

// UpdateLink moves isImported only when the link points at another
// transaction, and isAiAssigned when the link gains or loses the 'ai' marker,
// which a rule re-stamp does without touching the transaction.
func (r *Repo) UpdateLink(ctx context.Context, l *model.ImportTransactionLink) error {
	stored, err := r.q.GetImportTransactionLinkByID(ctx, r.db(ctx), l.ID.String())
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	newTx := optionalID(l.TransactionID)
	switch {
	case !sameID(stored.TransactionID, newTx):
		for _, id := range []*string{stored.TransactionID, newTx} {
			if id == nil {
				continue
			}
			if err := r.rev.BumpWhere(ctx, "id = ?", *id); err != nil {
				return err
			}
		}
	case newTx != nil && isAI(stored.AssignedBy) != (l.AssignedBy == model.ImportAssignedByAI):
		if err := r.rev.BumpWhere(ctx, "id = ?", *newTx); err != nil {
			return err
		}
	}
	return r.q.UpdateImportTransactionLink(ctx, r.db(ctx), updateLinkParams{
		RunID: optionalID(l.RunID), TransactionID: optionalID(l.TransactionID), Status: l.Status,
		ExternalAmount: l.ExternalAmount, ExternalCurrency: l.ExternalCurrency,
		AppliedCategoryID: optionalID(l.AppliedCategoryID), AppliedPayeeID: optionalID(l.AppliedPayeeID),
		AppliedTagID: optionalID(l.AppliedTagID), AppliedRuleID: optionalID(l.AppliedRuleID), AssignedBy: assignedByColumn(l.AssignedBy),
		ID: l.ID.String(),
	})
}

func isAI(column *string) bool {
	return column != nil && model.ImportAssignedBy(*column) == model.ImportAssignedByAI
}

func assignedByColumn(a model.ImportAssignedBy) *string {
	if a == model.ImportAssignedByNone {
		return nil
	}
	s := string(a)
	return &s
}

func (r *Repo) ListLinksBySource(ctx context.Context, sourceID vo.Id) ([]model.ImportTransactionLink, error) {
	rows, err := r.q.ListImportTransactionLinksBySource(ctx, r.db(ctx), sourceID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportTransactionLink, 0, len(rows))
	for _, row := range rows {
		l, err := linkFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, nil
}

func (r *Repo) ListLinksBySourcePage(ctx context.Context, sourceID vo.Id, limit, offset int) ([]model.ImportTransactionLink, error) {
	rows, err := r.q.ListImportTransactionLinksBySourcePage(ctx, r.db(ctx), linksPageParams{SourceID: sourceID.String(), Limit: int64(limit), Offset: int64(offset)})
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportTransactionLink, 0, len(rows))
	for _, row := range rows {
		l, err := linkFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, nil
}

func (r *Repo) DeleteQueuedLinksByExternalAccount(ctx context.Context, sourceID vo.Id, externalAccountID string) error {
	return r.q.DeleteQueuedImportTransactionLinksByExternalAccount(ctx, r.db(ctx), purgeQueuedLinksParams{SourceID: sourceID.String(), ExternalAccountID: externalAccountID})
}

func (r *Repo) MarkSourceSynced(ctx context.Context, id vo.Id, at time.Time) error {
	return r.q.MarkImportSourceSynced(ctx, r.db(ctx), markSourceSyncedParams{LastSyncedAt: &at, UpdatedAt: at, ID: id.String()})
}

func (r *Repo) TouchSource(ctx context.Context, id vo.Id, at time.Time) error {
	return r.q.TouchImportSource(ctx, r.db(ctx), touchSourceParams{UpdatedAt: at, ID: id.String()})
}

func (r *Repo) ReconnectSource(ctx context.Context, id vo.Id, name, credentialCiphertext string, at time.Time) error {
	return r.q.ReconnectImportSource(ctx, r.db(ctx), reconnectSourceParams{
		Name: name, CredentialCiphertext: &credentialCiphertext, UpdatedAt: at, ID: id.String(),
	})
}

func (r *Repo) SetSourceSyncInterval(ctx context.Context, id vo.Id, hours int, at time.Time) error {
	return r.q.SetImportSourceSyncInterval(ctx, r.db(ctx), setSyncIntervalParams{SyncIntervalHours: int64(hours), UpdatedAt: at, ID: id.String()})
}

func (r *Repo) SetSourcePendingEnabled(ctx context.Context, id vo.Id, enabled bool, at time.Time) error {
	return r.q.SetImportSourcePendingEnabled(ctx, r.db(ctx), setSourcePendingParams{PendingEnabled: enabled, UpdatedAt: at, ID: id.String()})
}

func (r *Repo) UpsertCredentialKey(ctx context.Context, k *model.ImportCredentialKey) error {
	return r.q.UpsertImportCredentialKey(ctx, r.db(ctx), upsertCredentialKeyParams{
		UserID: k.UserID.String(), WrappedDataKey: k.WrappedDataKey, Kdf: k.KDF, Revision: k.Revision,
		PublicKey: k.PublicKey, PrivateKeyCiphertext: k.PrivateKeyCiphertext, CreatedAt: k.CreatedAt, UpdatedAt: k.UpdatedAt,
	})
}

func (r *Repo) GetCredentialKey(ctx context.Context, userID vo.Id) (*model.ImportCredentialKey, error) {
	row, err := r.q.GetImportCredentialKey(ctx, r.db(ctx), userID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &model.ImportCredentialKey{
		UserID: userID, WrappedDataKey: row.WrappedDataKey, KDF: row.Kdf, Revision: row.Revision,
		PublicKey: row.PublicKey, PrivateKeyCiphertext: row.PrivateKeyCiphertext, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, nil
}

func (r *Repo) DeleteCredentialKey(ctx context.Context, userID vo.Id) error {
	return r.q.DeleteImportCredentialKey(ctx, r.db(ctx), userID.String())
}

func (r *Repo) ListRunsByUser(ctx context.Context, userID vo.Id, sourceID *vo.Id, limit int) ([]model.ImportRun, error) {
	var rows []runRow
	var err error
	if sourceID == nil {
		rows, err = r.q.ListImportRunsByUser(ctx, r.db(ctx), runsByUserParams{UserID: userID.String(), Limit: int64(limit)})
	} else {
		rows, err = r.q.ListImportRunsBySource(ctx, r.db(ctx), runsBySourceParams{UserID: userID.String(), SourceID: sourceID.String(), Limit: int64(limit)})
	}
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportRun, 0, len(rows))
	for _, row := range rows {
		run, err := runFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *run)
	}
	return out, nil
}

func (r *Repo) ListLinksByRun(ctx context.Context, runID vo.Id) ([]model.ImportTransactionLink, error) {
	id := runID.String()
	rows, err := r.q.ListImportTransactionLinksByRun(ctx, r.db(ctx), &id)
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportTransactionLink, 0, len(rows))
	for _, row := range rows {
		l, err := linkFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, nil
}

func sameID(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

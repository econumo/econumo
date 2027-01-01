package repo

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
)

type sqliteQuerier struct{}

var _ querier = sqliteQuerier{}

func (sqliteQuerier) InsertImportSource(ctx context.Context, db backend.DBTX, p insertSourceParams) error {
	return sqlitegen.New(db).InsertImportSource(ctx, p)
}

func (sqliteQuerier) GetImportSourceByID(ctx context.Context, db backend.DBTX, id string) (sourceRow, error) {
	return sqlitegen.New(db).GetImportSourceByID(ctx, id)
}

func (sqliteQuerier) InsertImportEvent(ctx context.Context, db backend.DBTX, p insertEventParams) (int64, error) {
	return sqlitegen.New(db).InsertImportEvent(ctx, p)
}

func (sqliteQuerier) GetImportEventByID(ctx context.Context, db backend.DBTX, id string) (eventRow, error) {
	return sqlitegen.New(db).GetImportEventByID(ctx, id)
}

func (sqliteQuerier) UpdateImportEventStatus(ctx context.Context, db backend.DBTX, p updateEventParams) error {
	return sqlitegen.New(db).UpdateImportEventStatus(ctx, p)
}

func (sqliteQuerier) InsertImportRun(ctx context.Context, db backend.DBTX, p insertRunParams) error {
	return sqlitegen.New(db).InsertImportRun(ctx, p)
}

func (sqliteQuerier) GetImportRunByID(ctx context.Context, db backend.DBTX, id string) (runRow, error) {
	return sqlitegen.New(db).GetImportRunByID(ctx, id)
}

func (sqliteQuerier) UpdateImportRun(ctx context.Context, db backend.DBTX, p updateRunParams) error {
	return sqlitegen.New(db).UpdateImportRun(ctx, p)
}

func (sqliteQuerier) InsertImportTransactionLink(ctx context.Context, db backend.DBTX, p insertLinkParams) error {
	return sqlitegen.New(db).InsertImportTransactionLink(ctx, p)
}

func (sqliteQuerier) GetImportTransactionLinkByExternalKey(ctx context.Context, db backend.DBTX, p linkByExternalKeyPs) (linkRow, error) {
	return sqlitegen.New(db).GetImportTransactionLinkByExternalKey(ctx, p)
}

func (sqliteQuerier) ClearImportTransactionLinksAssignedBy(ctx context.Context, db backend.DBTX, transactionID *string) error {
	return sqlitegen.New(db).ClearImportTransactionLinksAssignedBy(ctx, transactionID)
}

func (sqliteQuerier) ClearImportTransactionSiblingLinksAI(ctx context.Context, db backend.DBTX, p siblingLinksAIPs) error {
	return sqlitegen.New(db).ClearImportTransactionSiblingLinksAI(ctx, p)
}

func (sqliteQuerier) ListImportTransactionLinksByTransaction(ctx context.Context, db backend.DBTX, transactionID *string) ([]linkRow, error) {
	return sqlitegen.New(db).ListImportTransactionLinksByTransaction(ctx, transactionID)
}

func (sqliteQuerier) GetImportSourceByUserProvider(ctx context.Context, db backend.DBTX, p sourceByUserProviderPs) (sourceRow, error) {
	return sqlitegen.New(db).GetImportSourceByUserProvider(ctx, p)
}

func (sqliteQuerier) ListImportSourcesByUser(ctx context.Context, db backend.DBTX, userID string) ([]sourceRow, error) {
	return sqlitegen.New(db).ListImportSourcesByUser(ctx, userID)
}

func (sqliteQuerier) DeleteImportSource(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).DeleteImportSource(ctx, id)
}

func (sqliteQuerier) InsertImportAccountLink(ctx context.Context, db backend.DBTX, p insertAccountLinkParams) error {
	return sqlitegen.New(db).InsertImportAccountLink(ctx, p)
}

func (sqliteQuerier) UpdateImportAccountLink(ctx context.Context, db backend.DBTX, p updateAccountLinkParams) error {
	return sqlitegen.New(db).UpdateImportAccountLink(ctx, p)
}

func (sqliteQuerier) DeleteImportAccountLink(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).DeleteImportAccountLink(ctx, id)
}

func (sqliteQuerier) GetImportAccountLinkByID(ctx context.Context, db backend.DBTX, id string) (accountLinkRow, error) {
	return sqlitegen.New(db).GetImportAccountLinkByID(ctx, id)
}

func (sqliteQuerier) ListImportAccountLinksBySource(ctx context.Context, db backend.DBTX, sourceID string) ([]accountLinkRow, error) {
	return sqlitegen.New(db).ListImportAccountLinksBySource(ctx, sourceID)
}

func (sqliteQuerier) DeleteImportEvent(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).DeleteImportEvent(ctx, id)
}

func (sqliteQuerier) DeleteImportTransactionLink(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).DeleteImportTransactionLink(ctx, id)
}

func (sqliteQuerier) ListImportEventsBySourceStatus(ctx context.Context, db backend.DBTX, p eventsBySourceStatusPs) ([]eventRow, error) {
	return sqlitegen.New(db).ListImportEventsBySourceStatus(ctx, p)
}

func (sqliteQuerier) GetImportTransactionLinkByID(ctx context.Context, db backend.DBTX, id string) (linkRow, error) {
	return sqlitegen.New(db).GetImportTransactionLinkByID(ctx, id)
}

func (sqliteQuerier) LockImportLink(ctx context.Context, db backend.DBTX, id string) error {
	_, err := sqlitegen.New(db).LockImportLink(ctx, id)
	return err
}

func (sqliteQuerier) UpdateImportTransactionLink(ctx context.Context, db backend.DBTX, p updateLinkParams) error {
	return sqlitegen.New(db).UpdateImportTransactionLink(ctx, p)
}

func (sqliteQuerier) ListImportTransactionLinksBySource(ctx context.Context, db backend.DBTX, sourceID string) ([]linkRow, error) {
	return sqlitegen.New(db).ListImportTransactionLinksBySource(ctx, sourceID)
}

func (sqliteQuerier) DeleteQueuedImportTransactionLinksByExternalAccount(ctx context.Context, db backend.DBTX, p purgeQueuedLinksParams) error {
	return sqlitegen.New(db).DeleteQueuedImportTransactionLinksByExternalAccount(ctx, p)
}

func (sqliteQuerier) MarkImportSourceSynced(ctx context.Context, db backend.DBTX, p markSourceSyncedParams) error {
	return sqlitegen.New(db).MarkImportSourceSynced(ctx, p)
}

func (sqliteQuerier) TouchImportSource(ctx context.Context, db backend.DBTX, p touchSourceParams) error {
	return sqlitegen.New(db).TouchImportSource(ctx, p)
}

func (sqliteQuerier) SetImportSourceSyncInterval(ctx context.Context, db backend.DBTX, p setSyncIntervalParams) error {
	return sqlitegen.New(db).SetImportSourceSyncInterval(ctx, p)
}

func (sqliteQuerier) SetImportSourcePendingEnabled(ctx context.Context, db backend.DBTX, p setSourcePendingParams) error {
	return sqlitegen.New(db).SetImportSourcePendingEnabled(ctx, p)
}

func (sqliteQuerier) ReconnectImportSource(ctx context.Context, db backend.DBTX, p reconnectSourceParams) error {
	return sqlitegen.New(db).ReconnectImportSource(ctx, p)
}

func (sqliteQuerier) ListImportBridgeConnections(ctx context.Context, db backend.DBTX) ([]bridgeConnectionsRow, error) {
	return sqlitegen.New(db).ListImportBridgeConnections(ctx)
}

func (sqliteQuerier) ListImportSourceIDsByProvider(ctx context.Context, db backend.DBTX, provider string) ([]string, error) {
	return sqlitegen.New(db).ListImportSourceIDsByProvider(ctx, provider)
}

func (sqliteQuerier) RenameImportSourcesProvider(ctx context.Context, db backend.DBTX, p renameSourcesProviderPs) (int64, error) {
	return sqlitegen.New(db).RenameImportSourcesProvider(ctx, p)
}

func (sqliteQuerier) RenameImportRunsProvider(ctx context.Context, db backend.DBTX, p renameRunsProviderPs) error {
	return sqlitegen.New(db).RenameImportRunsProvider(ctx, p)
}

func (sqliteQuerier) UpsertImportCredentialKey(ctx context.Context, db backend.DBTX, p upsertCredentialKeyParams) error {
	return sqlitegen.New(db).UpsertImportCredentialKey(ctx, p)
}

func (sqliteQuerier) GetImportCredentialKey(ctx context.Context, db backend.DBTX, userID string) (credentialKeyRow, error) {
	return sqlitegen.New(db).GetImportCredentialKey(ctx, userID)
}

func (sqliteQuerier) DeleteImportCredentialKey(ctx context.Context, db backend.DBTX, userID string) error {
	return sqlitegen.New(db).DeleteImportCredentialKey(ctx, userID)
}

func (sqliteQuerier) ListImportRunsByUser(ctx context.Context, db backend.DBTX, p runsByUserParams) ([]runRow, error) {
	rows, err := sqlitegen.New(db).ListImportRunsByUser(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]runRow, len(rows))
	for i, row := range rows {
		out[i] = runRow(row)
	}
	return out, nil
}

func (sqliteQuerier) ListImportTransactionLinksBySourcePage(ctx context.Context, db backend.DBTX, p linksPageParams) ([]linkRow, error) {
	return sqlitegen.New(db).ListImportTransactionLinksBySourcePage(ctx, p)
}

func (sqliteQuerier) ListImportRunsBySource(ctx context.Context, db backend.DBTX, p runsBySourceParams) ([]runRow, error) {
	rows, err := sqlitegen.New(db).ListImportRunsBySource(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]runRow, len(rows))
	for i, row := range rows {
		out[i] = runRow(row)
	}
	return out, nil
}

func (sqliteQuerier) ListImportTransactionLinksByRun(ctx context.Context, db backend.DBTX, runID *string) ([]linkRow, error) {
	return sqlitegen.New(db).ListImportTransactionLinksByRun(ctx, runID)
}

func (sqliteQuerier) InsertImportRule(ctx context.Context, db backend.DBTX, p insertRuleParams) error {
	return sqlitegen.New(db).InsertImportRule(ctx, p)
}

func (sqliteQuerier) UpdateImportRule(ctx context.Context, db backend.DBTX, p updateRuleParams) error {
	return sqlitegen.New(db).UpdateImportRule(ctx, p)
}

func (sqliteQuerier) DeleteImportRule(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).DeleteImportRule(ctx, id)
}

func (sqliteQuerier) GetImportRuleByID(ctx context.Context, db backend.DBTX, id string) (ruleRow, error) {
	return sqlitegen.New(db).GetImportRuleByID(ctx, id)
}

func (sqliteQuerier) ListImportRulesByUser(ctx context.Context, db backend.DBTX, userID string) ([]ruleRow, error) {
	return sqlitegen.New(db).ListImportRulesByUser(ctx, userID)
}

func (sqliteQuerier) DeleteImportRuleLabels(ctx context.Context, db backend.DBTX, ruleID string) error {
	return sqlitegen.New(db).DeleteImportRuleLabels(ctx, ruleID)
}

func (sqliteQuerier) InsertImportRuleLabel(ctx context.Context, db backend.DBTX, p insertRuleLabelParams) error {
	return sqlitegen.New(db).InsertImportRuleLabel(ctx, p)
}

func (sqliteQuerier) ListImportRuleLabels(ctx context.Context, db backend.DBTX, ruleID string) ([]ruleLabelRow, error) {
	return sqlitegen.New(db).ListImportRuleLabels(ctx, ruleID)
}

func (sqliteQuerier) ListImportRuleLabelsByUser(ctx context.Context, db backend.DBTX, userID string) ([]ruleLabelRow, error) {
	return sqlitegen.New(db).ListImportRuleLabelsByUser(ctx, userID)
}

func (sqliteQuerier) DeleteImportLinkAppliedLabels(ctx context.Context, db backend.DBTX, linkID string) error {
	return sqlitegen.New(db).DeleteImportLinkAppliedLabels(ctx, linkID)
}

func (sqliteQuerier) InsertImportLinkAppliedLabel(ctx context.Context, db backend.DBTX, p insertLinkAppliedParams) error {
	return sqlitegen.New(db).InsertImportLinkAppliedLabel(ctx, p)
}

func (sqliteQuerier) ListImportLinkAppliedLabels(ctx context.Context, db backend.DBTX, linkID string) ([]linkAppliedLabelRow, error) {
	return sqlitegen.New(db).ListImportLinkAppliedLabels(ctx, linkID)
}

func (sqliteQuerier) ListImportTransactionLinksByUser(ctx context.Context, db backend.DBTX, userID string) ([]linkRow, error) {
	return sqlitegen.New(db).ListImportTransactionLinksByUser(ctx, userID)
}

func (sqliteQuerier) ListImportTransactionLinksIntoUserAccounts(ctx context.Context, db backend.DBTX, userID string) ([]linkRow, error) {
	return sqlitegen.New(db).ListImportTransactionLinksIntoUserAccounts(ctx, userID)
}

func (sqliteQuerier) InsertImportSuggestion(ctx context.Context, db backend.DBTX, p insertSuggestionParams) error {
	return sqlitegen.New(db).InsertImportSuggestion(ctx, p)
}

func (sqliteQuerier) InsertImportSuggestionLink(ctx context.Context, db backend.DBTX, p insertSuggestionLinkPs) error {
	return sqlitegen.New(db).InsertImportSuggestionLink(ctx, p)
}

func (sqliteQuerier) TouchOpenImportSuggestion(ctx context.Context, db backend.DBTX, p touchSuggestionParams) (int64, error) {
	return sqlitegen.New(db).TouchOpenImportSuggestion(ctx, p)
}

func (sqliteQuerier) LockImportSuggestion(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return sqlitegen.New(db).LockImportSuggestion(ctx, id)
}

func (sqliteQuerier) DeleteImportSuggestionLink(ctx context.Context, db backend.DBTX, p deleteSuggestionLinkPs) error {
	return sqlitegen.New(db).DeleteImportSuggestionLink(ctx, p)
}

func (sqliteQuerier) GetImportSuggestionByID(ctx context.Context, db backend.DBTX, id string) (suggestionRow, error) {
	return sqlitegen.New(db).GetImportSuggestionByID(ctx, id)
}

func (sqliteQuerier) ListOpenImportSuggestionsByUser(ctx context.Context, db backend.DBTX, userID string) ([]suggestionRow, error) {
	return sqlitegen.New(db).ListOpenImportSuggestionsByUser(ctx, userID)
}

func (sqliteQuerier) ListImportSuggestionLinks(ctx context.Context, db backend.DBTX, suggestionID string) ([]suggestionLinkRow, error) {
	return sqlitegen.New(db).ListImportSuggestionLinks(ctx, suggestionID)
}

func (sqliteQuerier) ListOpenImportSuggestionLinksByUser(ctx context.Context, db backend.DBTX, userID string) ([]suggestionLinkRow, error) {
	return sqlitegen.New(db).ListOpenImportSuggestionLinksByUser(ctx, userID)
}

func (sqliteQuerier) DeleteImportSuggestion(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).DeleteImportSuggestion(ctx, id)
}

func (sqliteQuerier) ClearImportLinkAppliedCategoryOfUser(ctx context.Context, db backend.DBTX, userID string) error {
	return sqlitegen.New(db).ClearImportLinkAppliedCategoryOfUser(ctx, userID)
}

func (sqliteQuerier) ClearImportLinkAppliedPayeeOfUser(ctx context.Context, db backend.DBTX, userID string) error {
	return sqlitegen.New(db).ClearImportLinkAppliedPayeeOfUser(ctx, userID)
}

func (sqliteQuerier) ClearImportLinkAppliedTagOfUser(ctx context.Context, db backend.DBTX, userID string) error {
	return sqlitegen.New(db).ClearImportLinkAppliedTagOfUser(ctx, userID)
}

func (sqliteQuerier) ClearImportLinkAppliedRuleOfUser(ctx context.Context, db backend.DBTX, userID string) error {
	return sqlitegen.New(db).ClearImportLinkAppliedRuleOfUser(ctx, userID)
}

// SQLite has no row locks: the pool's one connection already serializes
// every transaction.
func (sqliteQuerier) LockImportTransactionRow(context.Context, backend.DBTX, string) error {
	return nil
}

func (sqliteQuerier) NextImportSourcePendingFetchSeq(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return sqlitegen.New(db).NextImportSourcePendingFetchSeq(ctx, id)
}

func (sqliteQuerier) LockImportSourceForPending(ctx context.Context, db backend.DBTX, id string) (sourcePendingLockRow, error) {
	return sqlitegen.New(db).LockImportSourceForPending(ctx, id)
}

func (sqliteQuerier) KeyShareImportUser(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return sqlitegen.New(db).KeyShareImportUser(ctx, id)
}

func (sqliteQuerier) KeyShareImportAccount(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return sqlitegen.New(db).KeyShareImportAccount(ctx, id)
}

func (sqliteQuerier) LockImportAccountLink(ctx context.Context, db backend.DBTX, id string) (accountLinkRow, error) {
	return sqlitegen.New(db).LockImportAccountLink(ctx, id)
}

func (sqliteQuerier) SetImportAccountLinkPendingAppliedSeq(ctx context.Context, db backend.DBTX, p linkAppliedSeqParams) error {
	return sqlitegen.New(db).SetImportAccountLinkPendingAppliedSeq(ctx, p)
}

func (sqliteQuerier) SetImportAccountLinkPendingCheckedAt(ctx context.Context, db backend.DBTX, p linkCheckedAtParams) error {
	return sqlitegen.New(db).SetImportAccountLinkPendingCheckedAt(ctx, p)
}

func (sqliteQuerier) UpsertImportPendingTransaction(ctx context.Context, db backend.DBTX, p upsertPendingParams) error {
	return sqlitegen.New(db).UpsertImportPendingTransaction(ctx, p)
}

func (sqliteQuerier) ListImportPendingTransactionsByAccountLink(ctx context.Context, db backend.DBTX, accountLinkID string) ([]pendingRow, error) {
	return sqlitegen.New(db).ListImportPendingTransactionsByAccountLink(ctx, accountLinkID)
}

func (sqliteQuerier) DeleteImportPendingTransaction(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).DeleteImportPendingTransaction(ctx, id)
}

func (sqliteQuerier) DeleteImportPendingTransactionsByAccountLink(ctx context.Context, db backend.DBTX, accountLinkID string) error {
	return sqlitegen.New(db).DeleteImportPendingTransactionsByAccountLink(ctx, accountLinkID)
}

func (sqliteQuerier) ClearImportAccountLinkPendingCheckedAt(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).ClearImportAccountLinkPendingCheckedAt(ctx, id)
}

func (sqliteQuerier) DeleteImportPendingTransactionsBySource(ctx context.Context, db backend.DBTX, sourceID string) error {
	return sqlitegen.New(db).DeleteImportPendingTransactionsBySource(ctx, sourceID)
}

func (sqliteQuerier) ClearImportAccountLinksPendingCheckedAtBySource(ctx context.Context, db backend.DBTX, sourceID string) error {
	return sqlitegen.New(db).ClearImportAccountLinksPendingCheckedAtBySource(ctx, sourceID)
}

func (sqliteQuerier) ListImportPendingTransactionsByAccount(ctx context.Context, db backend.DBTX, accountID *string) ([]pendingViewRow, error) {
	return sqlitegen.New(db).ListImportPendingTransactionsByAccount(ctx, accountID)
}

func (sqliteQuerier) ListImportBridges(ctx context.Context, db backend.DBTX) ([]ebridgeRow, error) {
	return sqlitegen.New(db).ListImportBridges(ctx)
}

func (sqliteQuerier) UpsertImportBridge(ctx context.Context, db backend.DBTX, p upsertEBridgeParams) error {
	return sqlitegen.New(db).UpsertImportBridge(ctx, p)
}

func (sqliteQuerier) RemoveImportBridge(ctx context.Context, db backend.DBTX, p removeEBridgeParams) (int64, error) {
	return sqlitegen.New(db).RemoveImportBridge(ctx, p)
}

func (sqliteQuerier) MarkImportBridgeAnswerKeySeen(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).MarkImportBridgeAnswerKeySeen(ctx, id)
}

func (sqliteQuerier) ListImportEBridgeConnections(ctx context.Context, db backend.DBTX) ([]ebridgeConnectionsRow, error) {
	return sqlitegen.New(db).ListImportEBridgeConnections(ctx)
}

func (sqliteQuerier) SetImportSourceLogin(ctx context.Context, db backend.DBTX, p setSourceLoginParams) (int64, error) {
	return sqlitegen.New(db).SetImportSourceLogin(ctx, p)
}

func (sqliteQuerier) EndImportSourceConnection(ctx context.Context, db backend.DBTX, p endConnectionParams) error {
	return sqlitegen.New(db).EndImportSourceConnection(ctx, p)
}

func (sqliteQuerier) SetImportAccountLinkPendingFetchedAt(ctx context.Context, db backend.DBTX, p linkFetchedAtParams) error {
	return sqlitegen.New(db).SetImportAccountLinkPendingFetchedAt(ctx, p)
}

func (sqliteQuerier) PutImportBridgeConnection(ctx context.Context, db backend.DBTX, p putConnectionParams) (int64, error) {
	return sqlitegen.New(db).PutImportBridgeConnection(ctx, p)
}

func (sqliteQuerier) GetImportBridgeConnection(ctx context.Context, db backend.DBTX, sourceID string) (bridgeConnectionRow, error) {
	return sqlitegen.New(db).GetImportBridgeConnection(ctx, sourceID)
}

func (sqliteQuerier) DeleteImportBridgeConnection(ctx context.Context, db backend.DBTX, sourceID string) error {
	return sqlitegen.New(db).DeleteImportBridgeConnection(ctx, sourceID)
}

func (sqliteQuerier) ListImportBridgeConnectionSources(ctx context.Context, db backend.DBTX, userID string) ([]string, error) {
	return sqlitegen.New(db).ListImportBridgeConnectionSources(ctx, userID)
}

func (sqliteQuerier) PutImportBridgeTicket(ctx context.Context, db backend.DBTX, p putTicketParams) error {
	return sqlitegen.New(db).PutImportBridgeTicket(ctx, p)
}

func (sqliteQuerier) ListDueImportBridgeTickets(ctx context.Context, db backend.DBTX, at time.Time) ([]ticketRow, error) {
	return sqlitegen.New(db).ListDueImportBridgeTickets(ctx, at)
}

func (sqliteQuerier) ClaimImportBridgeTicket(ctx context.Context, db backend.DBTX, p claimTicketParams) (int64, error) {
	return sqlitegen.New(db).ClaimImportBridgeTicket(ctx, p)
}

func (sqliteQuerier) PostponeImportBridgeTicket(ctx context.Context, db backend.DBTX, p postponeTicketParams) error {
	return sqlitegen.New(db).PostponeImportBridgeTicket(ctx, p)
}

func (sqliteQuerier) DeleteImportBridgeTicket(ctx context.Context, db backend.DBTX, p deleteTicketParams) error {
	return sqlitegen.New(db).DeleteImportBridgeTicket(ctx, p)
}

func (sqliteQuerier) CountImportBridgeTickets(ctx context.Context, db backend.DBTX) ([]countTicketsRow, error) {
	return sqlitegen.New(db).CountImportBridgeTickets(ctx)
}

func (sqliteQuerier) GetImportBridge(ctx context.Context, db backend.DBTX, id string) (ebridgeRow, error) {
	return sqlitegen.New(db).GetImportBridge(ctx, id)
}

func (sqliteQuerier) ListConnectionsOfRemovedImportBridges(ctx context.Context, db backend.DBTX) ([]removedConnectionRow, error) {
	return sqlitegen.New(db).ListConnectionsOfRemovedImportBridges(ctx)
}

func (sqliteQuerier) ListUnfinishedImportBridgeSources(ctx context.Context, db backend.DBTX, before time.Time) ([]unfinishedSourceRow, error) {
	return sqlitegen.New(db).ListUnfinishedImportBridgeSources(ctx, before)
}

func (sqliteQuerier) ForgetRemovedImportBridges(ctx context.Context, db backend.DBTX, before *time.Time) error {
	return sqlitegen.New(db).ForgetRemovedImportBridges(ctx, before)
}

package repo

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
)

type pgsqlQuerier struct{}

var _ querier = pgsqlQuerier{}

func (pgsqlQuerier) InsertImportSource(ctx context.Context, db backend.DBTX, p insertSourceParams) error {
	return pgsqlgen.New(db).InsertImportSource(ctx, pgsqlgen.InsertImportSourceParams(p))
}

func (pgsqlQuerier) GetImportSourceByID(ctx context.Context, db backend.DBTX, id string) (sourceRow, error) {
	s, err := pgsqlgen.New(db).GetImportSourceByID(ctx, id)
	return sourceRow(s), err
}

func (pgsqlQuerier) InsertImportEvent(ctx context.Context, db backend.DBTX, p insertEventParams) (int64, error) {
	return pgsqlgen.New(db).InsertImportEvent(ctx, pgsqlgen.InsertImportEventParams(p))
}

func (pgsqlQuerier) GetImportEventByID(ctx context.Context, db backend.DBTX, id string) (eventRow, error) {
	e, err := pgsqlgen.New(db).GetImportEventByID(ctx, id)
	return eventRow(e), err
}

func (pgsqlQuerier) UpdateImportEventStatus(ctx context.Context, db backend.DBTX, p updateEventParams) error {
	return pgsqlgen.New(db).UpdateImportEventStatus(ctx, pgsqlgen.UpdateImportEventStatusParams(p))
}

func (pgsqlQuerier) InsertImportRun(ctx context.Context, db backend.DBTX, p insertRunParams) error {
	return pgsqlgen.New(db).InsertImportRun(ctx, pgsqlgen.InsertImportRunParams(p))
}

func (pgsqlQuerier) GetImportRunByID(ctx context.Context, db backend.DBTX, id string) (runRow, error) {
	r, err := pgsqlgen.New(db).GetImportRunByID(ctx, id)
	return runRow(r), err
}

func (pgsqlQuerier) UpdateImportRun(ctx context.Context, db backend.DBTX, p updateRunParams) error {
	return pgsqlgen.New(db).UpdateImportRun(ctx, pgsqlgen.UpdateImportRunParams(p))
}

func (pgsqlQuerier) InsertImportTransactionLink(ctx context.Context, db backend.DBTX, p insertLinkParams) error {
	return pgsqlgen.New(db).InsertImportTransactionLink(ctx, pgsqlgen.InsertImportTransactionLinkParams(p))
}

func (pgsqlQuerier) GetImportTransactionLinkByExternalKey(ctx context.Context, db backend.DBTX, p linkByExternalKeyPs) (linkRow, error) {
	l, err := pgsqlgen.New(db).GetImportTransactionLinkByExternalKey(ctx, pgsqlgen.GetImportTransactionLinkByExternalKeyParams(p))
	return linkRow(l), err
}

func (pgsqlQuerier) ClearImportTransactionLinksAssignedBy(ctx context.Context, db backend.DBTX, transactionID *string) error {
	return pgsqlgen.New(db).ClearImportTransactionLinksAssignedBy(ctx, transactionID)
}

func (pgsqlQuerier) ClearImportTransactionSiblingLinksAI(ctx context.Context, db backend.DBTX, p siblingLinksAIPs) error {
	return pgsqlgen.New(db).ClearImportTransactionSiblingLinksAI(ctx, pgsqlgen.ClearImportTransactionSiblingLinksAIParams(p))
}

func (pgsqlQuerier) ListImportTransactionLinksByTransaction(ctx context.Context, db backend.DBTX, transactionID *string) ([]linkRow, error) {
	rows, err := pgsqlgen.New(db).ListImportTransactionLinksByTransaction(ctx, transactionID)
	if err != nil {
		return nil, err
	}
	out := make([]linkRow, len(rows))
	for i, row := range rows {
		out[i] = linkRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) GetImportSourceByUserProvider(ctx context.Context, db backend.DBTX, p sourceByUserProviderPs) (sourceRow, error) {
	s, err := pgsqlgen.New(db).GetImportSourceByUserProvider(ctx, pgsqlgen.GetImportSourceByUserProviderParams(p))
	return sourceRow(s), err
}

func (pgsqlQuerier) ListImportSourcesByUser(ctx context.Context, db backend.DBTX, userID string) ([]sourceRow, error) {
	rows, err := pgsqlgen.New(db).ListImportSourcesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]sourceRow, len(rows))
	for i, row := range rows {
		out[i] = sourceRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) DeleteImportSource(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).DeleteImportSource(ctx, id)
}

func (pgsqlQuerier) InsertImportAccountLink(ctx context.Context, db backend.DBTX, p insertAccountLinkParams) error {
	return pgsqlgen.New(db).InsertImportAccountLink(ctx, pgsqlgen.InsertImportAccountLinkParams(p))
}

func (pgsqlQuerier) UpdateImportAccountLink(ctx context.Context, db backend.DBTX, p updateAccountLinkParams) error {
	return pgsqlgen.New(db).UpdateImportAccountLink(ctx, pgsqlgen.UpdateImportAccountLinkParams(p))
}

func (pgsqlQuerier) DeleteImportAccountLink(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).DeleteImportAccountLink(ctx, id)
}

func (pgsqlQuerier) GetImportAccountLinkByID(ctx context.Context, db backend.DBTX, id string) (accountLinkRow, error) {
	a, err := pgsqlgen.New(db).GetImportAccountLinkByID(ctx, id)
	return accountLinkRow(a), err
}

func (pgsqlQuerier) ListImportAccountLinksBySource(ctx context.Context, db backend.DBTX, sourceID string) ([]accountLinkRow, error) {
	rows, err := pgsqlgen.New(db).ListImportAccountLinksBySource(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	out := make([]accountLinkRow, len(rows))
	for i, row := range rows {
		out[i] = accountLinkRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) DeleteImportEvent(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).DeleteImportEvent(ctx, id)
}

func (pgsqlQuerier) DeleteImportTransactionLink(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).DeleteImportTransactionLink(ctx, id)
}

func (pgsqlQuerier) ListImportEventsBySourceStatus(ctx context.Context, db backend.DBTX, p eventsBySourceStatusPs) ([]eventRow, error) {
	rows, err := pgsqlgen.New(db).ListImportEventsBySourceStatus(ctx, pgsqlgen.ListImportEventsBySourceStatusParams(p))
	if err != nil {
		return nil, err
	}
	out := make([]eventRow, len(rows))
	for i, row := range rows {
		out[i] = eventRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) LockImportLink(ctx context.Context, db backend.DBTX, id string) error {
	_, err := pgsqlgen.New(db).LockImportLink(ctx, id)
	return err
}

func (pgsqlQuerier) GetImportTransactionLinkByID(ctx context.Context, db backend.DBTX, id string) (linkRow, error) {
	l, err := pgsqlgen.New(db).GetImportTransactionLinkByID(ctx, id)
	return linkRow(l), err
}

func (pgsqlQuerier) UpdateImportTransactionLink(ctx context.Context, db backend.DBTX, p updateLinkParams) error {
	return pgsqlgen.New(db).UpdateImportTransactionLink(ctx, pgsqlgen.UpdateImportTransactionLinkParams(p))
}

func (pgsqlQuerier) ListImportTransactionLinksBySource(ctx context.Context, db backend.DBTX, sourceID string) ([]linkRow, error) {
	rows, err := pgsqlgen.New(db).ListImportTransactionLinksBySource(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	out := make([]linkRow, len(rows))
	for i, row := range rows {
		out[i] = linkRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListImportTransactionLinksBySourcePage(ctx context.Context, db backend.DBTX, p linksPageParams) ([]linkRow, error) {
	rows, err := pgsqlgen.New(db).ListImportTransactionLinksBySourcePage(ctx, pgsqlgen.ListImportTransactionLinksBySourcePageParams{SourceID: p.SourceID, Limit: p.Limit, Offset: p.Offset})
	if err != nil {
		return nil, err
	}
	out := make([]linkRow, len(rows))
	for i, row := range rows {
		out[i] = linkRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) DeleteQueuedImportTransactionLinksByExternalAccount(ctx context.Context, db backend.DBTX, p purgeQueuedLinksParams) error {
	return pgsqlgen.New(db).DeleteQueuedImportTransactionLinksByExternalAccount(ctx, pgsqlgen.DeleteQueuedImportTransactionLinksByExternalAccountParams(p))
}

func (pgsqlQuerier) MarkImportSourceSynced(ctx context.Context, db backend.DBTX, p markSourceSyncedParams) error {
	return pgsqlgen.New(db).MarkImportSourceSynced(ctx, pgsqlgen.MarkImportSourceSyncedParams(p))
}

func (pgsqlQuerier) TouchImportSource(ctx context.Context, db backend.DBTX, p touchSourceParams) error {
	return pgsqlgen.New(db).TouchImportSource(ctx, pgsqlgen.TouchImportSourceParams(p))
}

func (pgsqlQuerier) SetImportSourceSyncInterval(ctx context.Context, db backend.DBTX, p setSyncIntervalParams) error {
	return pgsqlgen.New(db).SetImportSourceSyncInterval(ctx, pgsqlgen.SetImportSourceSyncIntervalParams(p))
}

func (pgsqlQuerier) SetImportSourcePendingEnabled(ctx context.Context, db backend.DBTX, p setSourcePendingParams) error {
	return pgsqlgen.New(db).SetImportSourcePendingEnabled(ctx, pgsqlgen.SetImportSourcePendingEnabledParams(p))
}

func (pgsqlQuerier) ReconnectImportSource(ctx context.Context, db backend.DBTX, p reconnectSourceParams) error {
	return pgsqlgen.New(db).ReconnectImportSource(ctx, pgsqlgen.ReconnectImportSourceParams(p))
}

func (pgsqlQuerier) ListImportBridgeConnections(ctx context.Context, db backend.DBTX) ([]bridgeConnectionsRow, error) {
	rows, err := pgsqlgen.New(db).ListImportBridgeConnections(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]bridgeConnectionsRow, len(rows))
	for i, row := range rows {
		out[i] = bridgeConnectionsRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListImportSourceIDsByProvider(ctx context.Context, db backend.DBTX, provider string) ([]string, error) {
	return pgsqlgen.New(db).ListImportSourceIDsByProvider(ctx, provider)
}

func (pgsqlQuerier) RenameImportSourcesProvider(ctx context.Context, db backend.DBTX, p renameSourcesProviderPs) (int64, error) {
	return pgsqlgen.New(db).RenameImportSourcesProvider(ctx, pgsqlgen.RenameImportSourcesProviderParams(p))
}

func (pgsqlQuerier) RenameImportRunsProvider(ctx context.Context, db backend.DBTX, p renameRunsProviderPs) error {
	return pgsqlgen.New(db).RenameImportRunsProvider(ctx, pgsqlgen.RenameImportRunsProviderParams(p))
}

func (pgsqlQuerier) UpsertImportCredentialKey(ctx context.Context, db backend.DBTX, p upsertCredentialKeyParams) error {
	return pgsqlgen.New(db).UpsertImportCredentialKey(ctx, pgsqlgen.UpsertImportCredentialKeyParams(p))
}

func (pgsqlQuerier) GetImportCredentialKey(ctx context.Context, db backend.DBTX, userID string) (credentialKeyRow, error) {
	k, err := pgsqlgen.New(db).GetImportCredentialKey(ctx, userID)
	return credentialKeyRow(k), err
}

func (pgsqlQuerier) DeleteImportCredentialKey(ctx context.Context, db backend.DBTX, userID string) error {
	return pgsqlgen.New(db).DeleteImportCredentialKey(ctx, userID)
}

func (pgsqlQuerier) ListImportRunsByUser(ctx context.Context, db backend.DBTX, p runsByUserParams) ([]runRow, error) {
	// Limit is int64 on sqlite (SQLite has no fixed-width integer bind types)
	// but pgsql's LIMIT parameter binds int32, so this is a field-by-field
	// conversion rather than the usual whole-struct cast.
	rows, err := pgsqlgen.New(db).ListImportRunsByUser(ctx, pgsqlgen.ListImportRunsByUserParams{UserID: p.UserID, Limit: int32(p.Limit)})
	if err != nil {
		return nil, err
	}
	out := make([]runRow, len(rows))
	for i, row := range rows {
		out[i] = runRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListImportRunsBySource(ctx context.Context, db backend.DBTX, p runsBySourceParams) ([]runRow, error) {
	rows, err := pgsqlgen.New(db).ListImportRunsBySource(ctx, pgsqlgen.ListImportRunsBySourceParams{UserID: p.UserID, SourceID: p.SourceID, Limit: int32(p.Limit)})
	if err != nil {
		return nil, err
	}
	out := make([]runRow, len(rows))
	for i, row := range rows {
		out[i] = runRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListImportTransactionLinksByRun(ctx context.Context, db backend.DBTX, runID *string) ([]linkRow, error) {
	rows, err := pgsqlgen.New(db).ListImportTransactionLinksByRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	out := make([]linkRow, len(rows))
	for i, row := range rows {
		out[i] = linkRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) InsertImportRule(ctx context.Context, db backend.DBTX, p insertRuleParams) error {
	return pgsqlgen.New(db).InsertImportRule(ctx, pgsqlgen.InsertImportRuleParams(p))
}

func (pgsqlQuerier) UpdateImportRule(ctx context.Context, db backend.DBTX, p updateRuleParams) error {
	return pgsqlgen.New(db).UpdateImportRule(ctx, pgsqlgen.UpdateImportRuleParams(p))
}

func (pgsqlQuerier) DeleteImportRule(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).DeleteImportRule(ctx, id)
}

func (pgsqlQuerier) GetImportRuleByID(ctx context.Context, db backend.DBTX, id string) (ruleRow, error) {
	r, err := pgsqlgen.New(db).GetImportRuleByID(ctx, id)
	return ruleRow(r), err
}

func (pgsqlQuerier) ListImportRulesByUser(ctx context.Context, db backend.DBTX, userID string) ([]ruleRow, error) {
	rows, err := pgsqlgen.New(db).ListImportRulesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]ruleRow, len(rows))
	for i, row := range rows {
		out[i] = ruleRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) DeleteImportRuleLabels(ctx context.Context, db backend.DBTX, ruleID string) error {
	return pgsqlgen.New(db).DeleteImportRuleLabels(ctx, ruleID)
}

func (pgsqlQuerier) InsertImportRuleLabel(ctx context.Context, db backend.DBTX, p insertRuleLabelParams) error {
	return pgsqlgen.New(db).InsertImportRuleLabel(ctx, pgsqlgen.InsertImportRuleLabelParams(p))
}

func (pgsqlQuerier) ListImportRuleLabels(ctx context.Context, db backend.DBTX, ruleID string) ([]ruleLabelRow, error) {
	rows, err := pgsqlgen.New(db).ListImportRuleLabels(ctx, ruleID)
	if err != nil {
		return nil, err
	}
	out := make([]ruleLabelRow, len(rows))
	for i, row := range rows {
		out[i] = ruleLabelRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListImportRuleLabelsByUser(ctx context.Context, db backend.DBTX, userID string) ([]ruleLabelRow, error) {
	rows, err := pgsqlgen.New(db).ListImportRuleLabelsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]ruleLabelRow, len(rows))
	for i, row := range rows {
		out[i] = ruleLabelRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) DeleteImportLinkAppliedLabels(ctx context.Context, db backend.DBTX, linkID string) error {
	return pgsqlgen.New(db).DeleteImportLinkAppliedLabels(ctx, linkID)
}

func (pgsqlQuerier) InsertImportLinkAppliedLabel(ctx context.Context, db backend.DBTX, p insertLinkAppliedParams) error {
	return pgsqlgen.New(db).InsertImportLinkAppliedLabel(ctx, pgsqlgen.InsertImportLinkAppliedLabelParams(p))
}

func (pgsqlQuerier) ListImportLinkAppliedLabels(ctx context.Context, db backend.DBTX, linkID string) ([]linkAppliedLabelRow, error) {
	rows, err := pgsqlgen.New(db).ListImportLinkAppliedLabels(ctx, linkID)
	if err != nil {
		return nil, err
	}
	out := make([]linkAppliedLabelRow, len(rows))
	for i, row := range rows {
		out[i] = linkAppliedLabelRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListImportTransactionLinksByUser(ctx context.Context, db backend.DBTX, userID string) ([]linkRow, error) {
	rows, err := pgsqlgen.New(db).ListImportTransactionLinksByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]linkRow, len(rows))
	for i, row := range rows {
		out[i] = linkRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListImportTransactionLinksIntoUserAccounts(ctx context.Context, db backend.DBTX, userID string) ([]linkRow, error) {
	rows, err := pgsqlgen.New(db).ListImportTransactionLinksIntoUserAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]linkRow, len(rows))
	for i, row := range rows {
		out[i] = linkRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) InsertImportSuggestion(ctx context.Context, db backend.DBTX, p insertSuggestionParams) error {
	return pgsqlgen.New(db).InsertImportSuggestion(ctx, pgsqlgen.InsertImportSuggestionParams(p))
}

func (pgsqlQuerier) InsertImportSuggestionLink(ctx context.Context, db backend.DBTX, p insertSuggestionLinkPs) error {
	return pgsqlgen.New(db).InsertImportSuggestionLink(ctx, pgsqlgen.InsertImportSuggestionLinkParams(p))
}

func (pgsqlQuerier) TouchOpenImportSuggestion(ctx context.Context, db backend.DBTX, p touchSuggestionParams) (int64, error) {
	return pgsqlgen.New(db).TouchOpenImportSuggestion(ctx, pgsqlgen.TouchOpenImportSuggestionParams(p))
}

func (pgsqlQuerier) LockImportSuggestion(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return pgsqlgen.New(db).LockImportSuggestion(ctx, id)
}

func (pgsqlQuerier) DeleteImportSuggestionLink(ctx context.Context, db backend.DBTX, p deleteSuggestionLinkPs) error {
	return pgsqlgen.New(db).DeleteImportSuggestionLink(ctx, pgsqlgen.DeleteImportSuggestionLinkParams(p))
}

func (pgsqlQuerier) GetImportSuggestionByID(ctx context.Context, db backend.DBTX, id string) (suggestionRow, error) {
	row, err := pgsqlgen.New(db).GetImportSuggestionByID(ctx, id)
	return suggestionRow(row), err
}

func (pgsqlQuerier) ListOpenImportSuggestionsByUser(ctx context.Context, db backend.DBTX, userID string) ([]suggestionRow, error) {
	rows, err := pgsqlgen.New(db).ListOpenImportSuggestionsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]suggestionRow, len(rows))
	for i, row := range rows {
		out[i] = suggestionRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListImportSuggestionLinks(ctx context.Context, db backend.DBTX, suggestionID string) ([]suggestionLinkRow, error) {
	rows, err := pgsqlgen.New(db).ListImportSuggestionLinks(ctx, suggestionID)
	if err != nil {
		return nil, err
	}
	out := make([]suggestionLinkRow, len(rows))
	for i, row := range rows {
		out[i] = suggestionLinkRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListOpenImportSuggestionLinksByUser(ctx context.Context, db backend.DBTX, userID string) ([]suggestionLinkRow, error) {
	rows, err := pgsqlgen.New(db).ListOpenImportSuggestionLinksByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]suggestionLinkRow, len(rows))
	for i, row := range rows {
		out[i] = suggestionLinkRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) DeleteImportSuggestion(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).DeleteImportSuggestion(ctx, id)
}

func (pgsqlQuerier) ClearImportLinkAppliedCategoryOfUser(ctx context.Context, db backend.DBTX, userID string) error {
	return pgsqlgen.New(db).ClearImportLinkAppliedCategoryOfUser(ctx, userID)
}

func (pgsqlQuerier) ClearImportLinkAppliedPayeeOfUser(ctx context.Context, db backend.DBTX, userID string) error {
	return pgsqlgen.New(db).ClearImportLinkAppliedPayeeOfUser(ctx, userID)
}

func (pgsqlQuerier) ClearImportLinkAppliedTagOfUser(ctx context.Context, db backend.DBTX, userID string) error {
	return pgsqlgen.New(db).ClearImportLinkAppliedTagOfUser(ctx, userID)
}

func (pgsqlQuerier) ClearImportLinkAppliedRuleOfUser(ctx context.Context, db backend.DBTX, userID string) error {
	return pgsqlgen.New(db).ClearImportLinkAppliedRuleOfUser(ctx, userID)
}

func (pgsqlQuerier) LockImportTransactionRow(ctx context.Context, db backend.DBTX, transactionID string) error {
	return pgsqlgen.New(db).LockImportTransactionRow(ctx, transactionID)
}

func (pgsqlQuerier) NextImportSourcePendingFetchSeq(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return pgsqlgen.New(db).NextImportSourcePendingFetchSeq(ctx, id)
}

func (pgsqlQuerier) LockImportSourceForPending(ctx context.Context, db backend.DBTX, id string) (sourcePendingLockRow, error) {
	r, err := pgsqlgen.New(db).LockImportSourceForPending(ctx, id)
	return sourcePendingLockRow(r), err
}

func (pgsqlQuerier) KeyShareImportUser(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return pgsqlgen.New(db).KeyShareImportUser(ctx, id)
}

func (pgsqlQuerier) KeyShareImportAccount(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return pgsqlgen.New(db).KeyShareImportAccount(ctx, id)
}

func (pgsqlQuerier) LockImportAccountLink(ctx context.Context, db backend.DBTX, id string) (accountLinkRow, error) {
	a, err := pgsqlgen.New(db).LockImportAccountLink(ctx, id)
	return accountLinkRow(a), err
}

func (pgsqlQuerier) SetImportAccountLinkPendingAppliedSeq(ctx context.Context, db backend.DBTX, p linkAppliedSeqParams) error {
	return pgsqlgen.New(db).SetImportAccountLinkPendingAppliedSeq(ctx, pgsqlgen.SetImportAccountLinkPendingAppliedSeqParams(p))
}

func (pgsqlQuerier) SetImportAccountLinkPendingCheckedAt(ctx context.Context, db backend.DBTX, p linkCheckedAtParams) error {
	return pgsqlgen.New(db).SetImportAccountLinkPendingCheckedAt(ctx, pgsqlgen.SetImportAccountLinkPendingCheckedAtParams(p))
}

func (pgsqlQuerier) UpsertImportPendingTransaction(ctx context.Context, db backend.DBTX, p upsertPendingParams) error {
	return pgsqlgen.New(db).UpsertImportPendingTransaction(ctx, pgsqlgen.UpsertImportPendingTransactionParams(p))
}

func (pgsqlQuerier) ListImportPendingTransactionsByAccountLink(ctx context.Context, db backend.DBTX, accountLinkID string) ([]pendingRow, error) {
	rows, err := pgsqlgen.New(db).ListImportPendingTransactionsByAccountLink(ctx, accountLinkID)
	if err != nil {
		return nil, err
	}
	out := make([]pendingRow, len(rows))
	for i, row := range rows {
		out[i] = pendingRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) DeleteImportPendingTransaction(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).DeleteImportPendingTransaction(ctx, id)
}

func (pgsqlQuerier) DeleteImportPendingTransactionsByAccountLink(ctx context.Context, db backend.DBTX, accountLinkID string) error {
	return pgsqlgen.New(db).DeleteImportPendingTransactionsByAccountLink(ctx, accountLinkID)
}

func (pgsqlQuerier) ClearImportAccountLinkPendingCheckedAt(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).ClearImportAccountLinkPendingCheckedAt(ctx, id)
}

func (pgsqlQuerier) DeleteImportPendingTransactionsBySource(ctx context.Context, db backend.DBTX, sourceID string) error {
	return pgsqlgen.New(db).DeleteImportPendingTransactionsBySource(ctx, sourceID)
}

func (pgsqlQuerier) ClearImportAccountLinksPendingCheckedAtBySource(ctx context.Context, db backend.DBTX, sourceID string) error {
	return pgsqlgen.New(db).ClearImportAccountLinksPendingCheckedAtBySource(ctx, sourceID)
}

func (pgsqlQuerier) ListImportPendingTransactionsByAccount(ctx context.Context, db backend.DBTX, accountID *string) ([]pendingViewRow, error) {
	rows, err := pgsqlgen.New(db).ListImportPendingTransactionsByAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	out := make([]pendingViewRow, len(rows))
	for i, row := range rows {
		out[i] = pendingViewRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListImportBridges(ctx context.Context, db backend.DBTX) ([]ebridgeRow, error) {
	rows, err := pgsqlgen.New(db).ListImportBridges(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ebridgeRow, len(rows))
	for i, row := range rows {
		out[i] = ebridgeRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) UpsertImportBridge(ctx context.Context, db backend.DBTX, p upsertEBridgeParams) error {
	return pgsqlgen.New(db).UpsertImportBridge(ctx, pgsqlgen.UpsertImportBridgeParams(p))
}

func (pgsqlQuerier) RemoveImportBridge(ctx context.Context, db backend.DBTX, p removeEBridgeParams) (int64, error) {
	return pgsqlgen.New(db).RemoveImportBridge(ctx, pgsqlgen.RemoveImportBridgeParams(p))
}

func (pgsqlQuerier) MarkImportBridgeAnswerKeySeen(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).MarkImportBridgeAnswerKeySeen(ctx, id)
}

func (pgsqlQuerier) ListImportEBridgeConnections(ctx context.Context, db backend.DBTX) ([]ebridgeConnectionsRow, error) {
	rows, err := pgsqlgen.New(db).ListImportEBridgeConnections(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ebridgeConnectionsRow, len(rows))
	for i, row := range rows {
		out[i] = ebridgeConnectionsRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) SetImportSourceLogin(ctx context.Context, db backend.DBTX, p setSourceLoginParams) (int64, error) {
	return pgsqlgen.New(db).SetImportSourceLogin(ctx, pgsqlgen.SetImportSourceLoginParams(p))
}

func (pgsqlQuerier) EndImportSourceConnection(ctx context.Context, db backend.DBTX, p endConnectionParams) error {
	return pgsqlgen.New(db).EndImportSourceConnection(ctx, pgsqlgen.EndImportSourceConnectionParams(p))
}

func (pgsqlQuerier) SetImportAccountLinkPendingFetchedAt(ctx context.Context, db backend.DBTX, p linkFetchedAtParams) error {
	return pgsqlgen.New(db).SetImportAccountLinkPendingFetchedAt(ctx, pgsqlgen.SetImportAccountLinkPendingFetchedAtParams(p))
}

func (pgsqlQuerier) PutImportBridgeConnection(ctx context.Context, db backend.DBTX, p putConnectionParams) (int64, error) {
	return pgsqlgen.New(db).PutImportBridgeConnection(ctx, pgsqlgen.PutImportBridgeConnectionParams(p))
}

func (pgsqlQuerier) GetImportBridgeConnection(ctx context.Context, db backend.DBTX, sourceID string) (bridgeConnectionRow, error) {
	c, err := pgsqlgen.New(db).GetImportBridgeConnection(ctx, sourceID)
	return bridgeConnectionRow(c), err
}

func (pgsqlQuerier) DeleteImportBridgeConnection(ctx context.Context, db backend.DBTX, sourceID string) error {
	return pgsqlgen.New(db).DeleteImportBridgeConnection(ctx, sourceID)
}

func (pgsqlQuerier) ListImportBridgeConnectionSources(ctx context.Context, db backend.DBTX, userID string) ([]string, error) {
	return pgsqlgen.New(db).ListImportBridgeConnectionSources(ctx, userID)
}

func (pgsqlQuerier) PutImportBridgeTicket(ctx context.Context, db backend.DBTX, p putTicketParams) error {
	return pgsqlgen.New(db).PutImportBridgeTicket(ctx, pgsqlgen.PutImportBridgeTicketParams(p))
}

func (pgsqlQuerier) ListDueImportBridgeTickets(ctx context.Context, db backend.DBTX, at time.Time) ([]ticketRow, error) {
	rows, err := pgsqlgen.New(db).ListDueImportBridgeTickets(ctx, at)
	if err != nil {
		return nil, err
	}
	out := make([]ticketRow, len(rows))
	for i, row := range rows {
		out[i] = ticketRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ClaimImportBridgeTicket(ctx context.Context, db backend.DBTX, p claimTicketParams) (int64, error) {
	return pgsqlgen.New(db).ClaimImportBridgeTicket(ctx, pgsqlgen.ClaimImportBridgeTicketParams(p))
}

func (pgsqlQuerier) PostponeImportBridgeTicket(ctx context.Context, db backend.DBTX, p postponeTicketParams) error {
	return pgsqlgen.New(db).PostponeImportBridgeTicket(ctx, pgsqlgen.PostponeImportBridgeTicketParams(p))
}

func (pgsqlQuerier) DeleteImportBridgeTicket(ctx context.Context, db backend.DBTX, p deleteTicketParams) error {
	return pgsqlgen.New(db).DeleteImportBridgeTicket(ctx, pgsqlgen.DeleteImportBridgeTicketParams(p))
}

func (pgsqlQuerier) CountImportBridgeTickets(ctx context.Context, db backend.DBTX) ([]countTicketsRow, error) {
	rows, err := pgsqlgen.New(db).CountImportBridgeTickets(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]countTicketsRow, len(rows))
	for i, row := range rows {
		out[i] = countTicketsRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) GetImportBridge(ctx context.Context, db backend.DBTX, id string) (ebridgeRow, error) {
	row, err := pgsqlgen.New(db).GetImportBridge(ctx, id)
	return ebridgeRow(row), err
}

func (pgsqlQuerier) ListConnectionsOfRemovedImportBridges(ctx context.Context, db backend.DBTX) ([]removedConnectionRow, error) {
	rows, err := pgsqlgen.New(db).ListConnectionsOfRemovedImportBridges(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]removedConnectionRow, len(rows))
	for i, row := range rows {
		out[i] = removedConnectionRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ListUnfinishedImportBridgeSources(ctx context.Context, db backend.DBTX, before time.Time) ([]unfinishedSourceRow, error) {
	rows, err := pgsqlgen.New(db).ListUnfinishedImportBridgeSources(ctx, before)
	if err != nil {
		return nil, err
	}
	out := make([]unfinishedSourceRow, len(rows))
	for i, row := range rows {
		out[i] = unfinishedSourceRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) ForgetRemovedImportBridges(ctx context.Context, db backend.DBTX, before *time.Time) error {
	return pgsqlgen.New(db).ForgetRemovedImportBridges(ctx, before)
}

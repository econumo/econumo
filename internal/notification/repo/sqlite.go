package repo

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
)

type sqliteQuerier struct{}

var _ querier = sqliteQuerier{}

func (sqliteQuerier) InsertNotification(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationParams) error {
	return sqlitegen.New(db).InsertNotification(ctx, p)
}

func (sqliteQuerier) GetNotification(ctx context.Context, db backend.DBTX, v string) (sqlitegen.Notification, error) {
	return sqlitegen.New(db).GetNotification(ctx, v)
}

func (sqliteQuerier) ListNotificationsByUser(ctx context.Context, db backend.DBTX, v string) ([]sqlitegen.Notification, error) {
	return sqlitegen.New(db).ListNotificationsByUser(ctx, v)
}

func (sqliteQuerier) ListNotificationsByUserStates(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationsByUserStatesParams) ([]sqlitegen.Notification, error) {
	return sqlitegen.New(db).ListNotificationsByUserStates(ctx, p)
}

func (sqliteQuerier) UpdateNotification(ctx context.Context, db backend.DBTX, p sqlitegen.UpdateNotificationParams) (int64, error) {
	return sqlitegen.New(db).UpdateNotification(ctx, p)
}

func (sqliteQuerier) LockNotificationRow(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).LockNotificationRow(ctx, v)
}

func (sqliteQuerier) DeleteNotificationRekeyConflictDeliveries(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationRekeyConflictDeliveriesParams) error {
	return sqlitegen.New(db).DeleteNotificationRekeyConflictDeliveries(ctx, p)
}

func (sqliteQuerier) DeleteOrphanNotificationDeliveries(ctx context.Context, db backend.DBTX) error {
	return sqlitegen.New(db).DeleteOrphanNotificationDeliveries(ctx)
}

func (sqliteQuerier) DeleteNotificationRekeyConflict(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationRekeyConflictParams) error {
	return sqlitegen.New(db).DeleteNotificationRekeyConflict(ctx, p)
}

func (sqliteQuerier) RekeyNotification(ctx context.Context, db backend.DBTX, p sqlitegen.RekeyNotificationParams) (int64, error) {
	return sqlitegen.New(db).RekeyNotification(ctx, p)
}

func (sqliteQuerier) DeleteStaleNotificationCandidates(ctx context.Context, db backend.DBTX, v time.Time) error {
	return sqlitegen.New(db).DeleteStaleNotificationCandidates(ctx, v)
}

func (sqliteQuerier) DeleteOrphanNotifications(ctx context.Context, db backend.DBTX) error {
	return sqlitegen.New(db).DeleteOrphanNotifications(ctx)
}

func (sqliteQuerier) DeleteExpiredNotificationDeliveries(ctx context.Context, db backend.DBTX, v *time.Time) error {
	return sqlitegen.New(db).DeleteExpiredNotificationDeliveries(ctx, v)
}

func (sqliteQuerier) ClearExpiredNotificationFacts(ctx context.Context, db backend.DBTX, p sqlitegen.ClearExpiredNotificationFactsParams) error {
	return sqlitegen.New(db).ClearExpiredNotificationFacts(ctx, p)
}

func (sqliteQuerier) InsertNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationDeliveryParams) error {
	return sqlitegen.New(db).InsertNotificationDelivery(ctx, p)
}

func (sqliteQuerier) ClaimNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.ClaimNotificationDeliveryParams) (int64, error) {
	return sqlitegen.New(db).ClaimNotificationDelivery(ctx, p)
}

func (sqliteQuerier) FinishNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.FinishNotificationDeliveryParams) (int64, error) {
	return sqlitegen.New(db).FinishNotificationDelivery(ctx, p)
}

func (sqliteQuerier) ListDueNotificationDeliveries(ctx context.Context, db backend.DBTX, p sqlitegen.ListDueNotificationDeliveriesParams) ([]sqlitegen.NotificationDelivery, error) {
	return sqlitegen.New(db).ListDueNotificationDeliveries(ctx, p)
}

func (sqliteQuerier) ExpireNotificationClaims(ctx context.Context, db backend.DBTX, v *time.Time) error {
	return sqlitegen.New(db).ExpireNotificationClaims(ctx, v)
}

func (sqliteQuerier) DeleteNotificationCandidate(ctx context.Context, db backend.DBTX, v string) (int64, error) {
	return sqlitegen.New(db).DeleteNotificationCandidate(ctx, v)
}

func (sqliteQuerier) ListUserIDsWithOpenNotifications(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListUserIDsWithOpenNotifications(ctx)
}

func (sqliteQuerier) ListNotificationDeliveries(ctx context.Context, db backend.DBTX, v string) ([]sqlitegen.NotificationDelivery, error) {
	return sqlitegen.New(db).ListNotificationDeliveries(ctx, v)
}

func (sqliteQuerier) SkipPendingDeliveriesForLink(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).SkipPendingDeliveriesForLink(ctx, v)
}

func (sqliteQuerier) AcquireNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.AcquireNotificationLeaseParams) (int64, error) {
	return sqlitegen.New(db).AcquireNotificationLease(ctx, p)
}

func (sqliteQuerier) RenewNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.RenewNotificationLeaseParams) (int64, error) {
	return sqlitegen.New(db).RenewNotificationLease(ctx, p)
}

func (sqliteQuerier) FenceNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.FenceNotificationLeaseParams) (int64, error) {
	return sqlitegen.New(db).FenceNotificationLease(ctx, p)
}

func (sqliteQuerier) GetTelegramLinkByUser(ctx context.Context, db backend.DBTX, v string) (sqlitegen.TelegramLink, error) {
	return sqlitegen.New(db).GetTelegramLinkByUser(ctx, v)
}

func (sqliteQuerier) GetTelegramLinkByChat(ctx context.Context, db backend.DBTX, p sqlitegen.GetTelegramLinkByChatParams) (sqlitegen.TelegramLink, error) {
	return sqlitegen.New(db).GetTelegramLinkByChat(ctx, p)
}

func (sqliteQuerier) InsertTelegramLink(ctx context.Context, db backend.DBTX, p sqlitegen.InsertTelegramLinkParams) error {
	return sqlitegen.New(db).InsertTelegramLink(ctx, p)
}

func (sqliteQuerier) DeleteTelegramLinkByUser(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteTelegramLinkByUser(ctx, v)
}

func (sqliteQuerier) DeleteTelegramLinkByChat(ctx context.Context, db backend.DBTX, v int64) error {
	return sqlitegen.New(db).DeleteTelegramLinkByChat(ctx, v)
}

func (sqliteQuerier) DeleteTelegramLink(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteTelegramLink(ctx, v)
}

func (sqliteQuerier) PutTelegramLinkCode(ctx context.Context, db backend.DBTX, p sqlitegen.PutTelegramLinkCodeParams) error {
	return sqlitegen.New(db).PutTelegramLinkCode(ctx, p)
}

func (sqliteQuerier) ConsumeTelegramLinkCode(ctx context.Context, db backend.DBTX, p sqlitegen.ConsumeTelegramLinkCodeParams) (sqlitegen.ConsumeTelegramLinkCodeRow, error) {
	return sqlitegen.New(db).ConsumeTelegramLinkCode(ctx, p)
}

func (sqliteQuerier) DeleteTelegramLinkCodeByUser(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteTelegramLinkCodeByUser(ctx, v)
}

func (sqliteQuerier) DeleteExpiredTelegramLinkCodes(ctx context.Context, db backend.DBTX, v time.Time) error {
	return sqlitegen.New(db).DeleteExpiredTelegramLinkCodes(ctx, v)
}

func (sqliteQuerier) PutTelegramPairing(ctx context.Context, db backend.DBTX, p sqlitegen.PutTelegramPairingParams) error {
	return sqlitegen.New(db).PutTelegramPairing(ctx, p)
}

func (sqliteQuerier) GetTelegramPairingByUser(ctx context.Context, db backend.DBTX, v string) (sqlitegen.TelegramPairing, error) {
	return sqlitegen.New(db).GetTelegramPairingByUser(ctx, v)
}

func (sqliteQuerier) DeleteTelegramPairing(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteTelegramPairing(ctx, v)
}

func (sqliteQuerier) DeleteTelegramPairingsForChat(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteTelegramPairingsForChatParams) error {
	return sqlitegen.New(db).DeleteTelegramPairingsForChat(ctx, p)
}

func (sqliteQuerier) DeleteTelegramPairingByUser(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteTelegramPairingByUser(ctx, v)
}

func (sqliteQuerier) BumpTelegramPairingAttempts(ctx context.Context, db backend.DBTX, v string) (int16, error) {
	return sqlitegen.New(db).BumpTelegramPairingAttempts(ctx, v)
}

func (sqliteQuerier) DeleteExpiredTelegramPairings(ctx context.Context, db backend.DBTX, v time.Time) error {
	return sqlitegen.New(db).DeleteExpiredTelegramPairings(ctx, v)
}

func (sqliteQuerier) GetTelegramBotState(ctx context.Context, db backend.DBTX, v int64) (sqlitegen.TelegramBotState, error) {
	return sqlitegen.New(db).GetTelegramBotState(ctx, v)
}

func (sqliteQuerier) PutTelegramBotState(ctx context.Context, db backend.DBTX, p sqlitegen.PutTelegramBotStateParams) error {
	return sqlitegen.New(db).PutTelegramBotState(ctx, p)
}

func (sqliteQuerier) DeleteTelegramBotState(ctx context.Context, db backend.DBTX, v int64) error {
	return sqlitegen.New(db).DeleteTelegramBotState(ctx, v)
}

func (sqliteQuerier) ListTelegramLinkIDsByUserOrChat(ctx context.Context, db backend.DBTX, p sqlitegen.ListTelegramLinkIDsByUserOrChatParams) ([]string, error) {
	return sqlitegen.New(db).ListTelegramLinkIDsByUserOrChat(ctx, p)
}

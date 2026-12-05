package repo

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
)

type pgsqlQuerier struct{}

var _ querier = pgsqlQuerier{}

func (pgsqlQuerier) InsertNotification(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationParams) error {
	return pgsqlgen.New(db).InsertNotification(ctx, pgsqlgen.InsertNotificationParams(p))
}

func (pgsqlQuerier) GetNotification(ctx context.Context, db backend.DBTX, v string) (sqlitegen.Notification, error) {
	x, err := pgsqlgen.New(db).GetNotification(ctx, v)
	return sqlitegen.Notification(x), err
}

func (pgsqlQuerier) ListNotificationsByUser(ctx context.Context, db backend.DBTX, v string) ([]sqlitegen.Notification, error) {
	rows, err := pgsqlgen.New(db).ListNotificationsByUser(ctx, v)
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.Notification, len(rows))
	for i, x := range rows {
		out[i] = sqlitegen.Notification(x)
	}
	return out, nil
}

func (pgsqlQuerier) ListNotificationsByUserStates(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationsByUserStatesParams) ([]sqlitegen.Notification, error) {
	rows, err := pgsqlgen.New(db).ListNotificationsByUserStates(ctx, pgsqlgen.ListNotificationsByUserStatesParams(p))
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.Notification, len(rows))
	for i, x := range rows {
		out[i] = sqlitegen.Notification(x)
	}
	return out, nil
}

func (pgsqlQuerier) UpdateNotification(ctx context.Context, db backend.DBTX, p sqlitegen.UpdateNotificationParams) (int64, error) {
	return pgsqlgen.New(db).UpdateNotification(ctx, pgsqlgen.UpdateNotificationParams(p))
}

func (pgsqlQuerier) LockNotificationRow(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).LockNotificationRow(ctx, v)
}

func (pgsqlQuerier) DeleteNotificationRekeyConflictDeliveries(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationRekeyConflictDeliveriesParams) error {
	return pgsqlgen.New(db).DeleteNotificationRekeyConflictDeliveries(ctx, pgsqlgen.DeleteNotificationRekeyConflictDeliveriesParams(p))
}

func (pgsqlQuerier) DeleteOrphanNotificationDeliveries(ctx context.Context, db backend.DBTX) error {
	return pgsqlgen.New(db).DeleteOrphanNotificationDeliveries(ctx)
}

func (pgsqlQuerier) DeleteNotificationRekeyConflict(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationRekeyConflictParams) error {
	return pgsqlgen.New(db).DeleteNotificationRekeyConflict(ctx, pgsqlgen.DeleteNotificationRekeyConflictParams(p))
}

func (pgsqlQuerier) RekeyNotification(ctx context.Context, db backend.DBTX, p sqlitegen.RekeyNotificationParams) (int64, error) {
	return pgsqlgen.New(db).RekeyNotification(ctx, pgsqlgen.RekeyNotificationParams(p))
}

func (pgsqlQuerier) DeleteStaleNotificationCandidates(ctx context.Context, db backend.DBTX, v time.Time) error {
	return pgsqlgen.New(db).DeleteStaleNotificationCandidates(ctx, v)
}

func (pgsqlQuerier) DeleteOrphanNotifications(ctx context.Context, db backend.DBTX) error {
	return pgsqlgen.New(db).DeleteOrphanNotifications(ctx)
}

func (pgsqlQuerier) DeleteExpiredNotificationDeliveries(ctx context.Context, db backend.DBTX, v *time.Time) error {
	return pgsqlgen.New(db).DeleteExpiredNotificationDeliveries(ctx, v)
}

func (pgsqlQuerier) ClearExpiredNotificationFacts(ctx context.Context, db backend.DBTX, p sqlitegen.ClearExpiredNotificationFactsParams) error {
	return pgsqlgen.New(db).ClearExpiredNotificationFacts(ctx, pgsqlgen.ClearExpiredNotificationFactsParams(p))
}

func (pgsqlQuerier) InsertNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationDeliveryParams) error {
	return pgsqlgen.New(db).InsertNotificationDelivery(ctx, pgsqlgen.InsertNotificationDeliveryParams(p))
}

func (pgsqlQuerier) ClaimNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.ClaimNotificationDeliveryParams) (int64, error) {
	return pgsqlgen.New(db).ClaimNotificationDelivery(ctx, pgsqlgen.ClaimNotificationDeliveryParams(p))
}

func (pgsqlQuerier) FinishNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.FinishNotificationDeliveryParams) (int64, error) {
	return pgsqlgen.New(db).FinishNotificationDelivery(ctx, pgsqlgen.FinishNotificationDeliveryParams(p))
}

func (pgsqlQuerier) ListDueNotificationDeliveries(ctx context.Context, db backend.DBTX, p sqlitegen.ListDueNotificationDeliveriesParams) ([]sqlitegen.NotificationDelivery, error) {
	rows, err := pgsqlgen.New(db).ListDueNotificationDeliveries(ctx, pgsqlgen.ListDueNotificationDeliveriesParams{NextAttemptAt: p.NextAttemptAt, Limit: int32(p.Limit)})
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.NotificationDelivery, len(rows))
	for i, x := range rows {
		out[i] = sqlitegen.NotificationDelivery(x)
	}
	return out, nil
}

func (pgsqlQuerier) ExpireNotificationClaims(ctx context.Context, db backend.DBTX, v *time.Time) error {
	return pgsqlgen.New(db).ExpireNotificationClaims(ctx, v)
}

func (pgsqlQuerier) DeleteNotificationCandidate(ctx context.Context, db backend.DBTX, v string) (int64, error) {
	return pgsqlgen.New(db).DeleteNotificationCandidate(ctx, v)
}

func (pgsqlQuerier) ListUserIDsWithOpenNotifications(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListUserIDsWithOpenNotifications(ctx)
}

func (pgsqlQuerier) ListNotificationDeliveries(ctx context.Context, db backend.DBTX, v string) ([]sqlitegen.NotificationDelivery, error) {
	rows, err := pgsqlgen.New(db).ListNotificationDeliveries(ctx, v)
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.NotificationDelivery, len(rows))
	for i, x := range rows {
		out[i] = sqlitegen.NotificationDelivery(x)
	}
	return out, nil
}

func (pgsqlQuerier) SkipPendingDeliveriesForLink(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).SkipPendingDeliveriesForLink(ctx, v)
}

func (pgsqlQuerier) AcquireNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.AcquireNotificationLeaseParams) (int64, error) {
	return pgsqlgen.New(db).AcquireNotificationLease(ctx, pgsqlgen.AcquireNotificationLeaseParams(p))
}

func (pgsqlQuerier) RenewNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.RenewNotificationLeaseParams) (int64, error) {
	return pgsqlgen.New(db).RenewNotificationLease(ctx, pgsqlgen.RenewNotificationLeaseParams(p))
}

func (pgsqlQuerier) FenceNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.FenceNotificationLeaseParams) (int64, error) {
	return pgsqlgen.New(db).FenceNotificationLease(ctx, pgsqlgen.FenceNotificationLeaseParams(p))
}

func (pgsqlQuerier) GetTelegramLinkByUser(ctx context.Context, db backend.DBTX, v string) (sqlitegen.TelegramLink, error) {
	x, err := pgsqlgen.New(db).GetTelegramLinkByUser(ctx, v)
	return sqlitegen.TelegramLink(x), err
}

func (pgsqlQuerier) GetTelegramLinkByChat(ctx context.Context, db backend.DBTX, p sqlitegen.GetTelegramLinkByChatParams) (sqlitegen.TelegramLink, error) {
	x, err := pgsqlgen.New(db).GetTelegramLinkByChat(ctx, pgsqlgen.GetTelegramLinkByChatParams(p))
	return sqlitegen.TelegramLink(x), err
}

func (pgsqlQuerier) InsertTelegramLink(ctx context.Context, db backend.DBTX, p sqlitegen.InsertTelegramLinkParams) error {
	return pgsqlgen.New(db).InsertTelegramLink(ctx, pgsqlgen.InsertTelegramLinkParams(p))
}

func (pgsqlQuerier) DeleteTelegramLinkByUser(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteTelegramLinkByUser(ctx, v)
}

func (pgsqlQuerier) DeleteTelegramLinkByChat(ctx context.Context, db backend.DBTX, v int64) error {
	return pgsqlgen.New(db).DeleteTelegramLinkByChat(ctx, v)
}

func (pgsqlQuerier) DeleteTelegramLink(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteTelegramLink(ctx, v)
}

func (pgsqlQuerier) PutTelegramLinkCode(ctx context.Context, db backend.DBTX, p sqlitegen.PutTelegramLinkCodeParams) error {
	return pgsqlgen.New(db).PutTelegramLinkCode(ctx, pgsqlgen.PutTelegramLinkCodeParams(p))
}

func (pgsqlQuerier) ConsumeTelegramLinkCode(ctx context.Context, db backend.DBTX, p sqlitegen.ConsumeTelegramLinkCodeParams) (sqlitegen.ConsumeTelegramLinkCodeRow, error) {
	x, err := pgsqlgen.New(db).ConsumeTelegramLinkCode(ctx, pgsqlgen.ConsumeTelegramLinkCodeParams(p))
	return sqlitegen.ConsumeTelegramLinkCodeRow(x), err
}

func (pgsqlQuerier) DeleteTelegramLinkCodeByUser(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteTelegramLinkCodeByUser(ctx, v)
}

func (pgsqlQuerier) DeleteExpiredTelegramLinkCodes(ctx context.Context, db backend.DBTX, v time.Time) error {
	return pgsqlgen.New(db).DeleteExpiredTelegramLinkCodes(ctx, v)
}

func (pgsqlQuerier) PutTelegramPairing(ctx context.Context, db backend.DBTX, p sqlitegen.PutTelegramPairingParams) error {
	return pgsqlgen.New(db).PutTelegramPairing(ctx, pgsqlgen.PutTelegramPairingParams(p))
}

func (pgsqlQuerier) GetTelegramPairingByUser(ctx context.Context, db backend.DBTX, v string) (sqlitegen.TelegramPairing, error) {
	x, err := pgsqlgen.New(db).GetTelegramPairingByUser(ctx, v)
	return sqlitegen.TelegramPairing(x), err
}

func (pgsqlQuerier) DeleteTelegramPairing(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteTelegramPairing(ctx, v)
}

func (pgsqlQuerier) DeleteTelegramPairingsForChat(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteTelegramPairingsForChatParams) error {
	return pgsqlgen.New(db).DeleteTelegramPairingsForChat(ctx, pgsqlgen.DeleteTelegramPairingsForChatParams(p))
}

func (pgsqlQuerier) DeleteTelegramPairingByUser(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteTelegramPairingByUser(ctx, v)
}

func (pgsqlQuerier) BumpTelegramPairingAttempts(ctx context.Context, db backend.DBTX, v string) (int16, error) {
	return pgsqlgen.New(db).BumpTelegramPairingAttempts(ctx, v)
}

func (pgsqlQuerier) DeleteExpiredTelegramPairings(ctx context.Context, db backend.DBTX, v time.Time) error {
	return pgsqlgen.New(db).DeleteExpiredTelegramPairings(ctx, v)
}

func (pgsqlQuerier) GetTelegramBotState(ctx context.Context, db backend.DBTX, v int64) (sqlitegen.TelegramBotState, error) {
	x, err := pgsqlgen.New(db).GetTelegramBotState(ctx, v)
	return sqlitegen.TelegramBotState(x), err
}

func (pgsqlQuerier) PutTelegramBotState(ctx context.Context, db backend.DBTX, p sqlitegen.PutTelegramBotStateParams) error {
	return pgsqlgen.New(db).PutTelegramBotState(ctx, pgsqlgen.PutTelegramBotStateParams(p))
}

func (pgsqlQuerier) DeleteTelegramBotState(ctx context.Context, db backend.DBTX, v int64) error {
	return pgsqlgen.New(db).DeleteTelegramBotState(ctx, v)
}

func (pgsqlQuerier) ListTelegramLinkIDsByUserOrChat(ctx context.Context, db backend.DBTX, p sqlitegen.ListTelegramLinkIDsByUserOrChatParams) ([]string, error) {
	return pgsqlgen.New(db).ListTelegramLinkIDsByUserOrChat(ctx, pgsqlgen.ListTelegramLinkIDsByUserOrChatParams(p))
}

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

func (pgsqlQuerier) DismissNotification(ctx context.Context, db backend.DBTX, p sqlitegen.DismissNotificationParams) (int64, error) {
	return pgsqlgen.New(db).DismissNotification(ctx, pgsqlgen.DismissNotificationParams(p))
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

func (pgsqlQuerier) HoldNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.HoldNotificationDeliveryParams) error {
	return pgsqlgen.New(db).HoldNotificationDelivery(ctx, pgsqlgen.HoldNotificationDeliveryParams(p))
}

func (pgsqlQuerier) ListDueNotificationDeliveries(ctx context.Context, db backend.DBTX, p sqlitegen.ListDueNotificationDeliveriesParams) ([]sqlitegen.NotificationDelivery, error) {
	rows, err := pgsqlgen.New(db).ListDueNotificationDeliveries(ctx, pgsqlgen.ListDueNotificationDeliveriesParams{Provider: p.Provider, NextAttemptAt: p.NextAttemptAt, Limit: int32(p.Limit)})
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

func (pgsqlQuerier) SkipPendingDeliveriesForDestination(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).SkipPendingDeliveriesForDestination(ctx, v)
}

func (pgsqlQuerier) AcquireNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.AcquireNotificationLeaseParams) (int64, error) {
	return pgsqlgen.New(db).AcquireNotificationLease(ctx, pgsqlgen.AcquireNotificationLeaseParams(p))
}

func (pgsqlQuerier) RenewNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.RenewNotificationLeaseParams) (int64, error) {
	return pgsqlgen.New(db).RenewNotificationLease(ctx, pgsqlgen.RenewNotificationLeaseParams(p))
}

func (pgsqlQuerier) ReleaseNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.ReleaseNotificationLeaseParams) (int64, error) {
	return pgsqlgen.New(db).ReleaseNotificationLease(ctx, pgsqlgen.ReleaseNotificationLeaseParams(p))
}

func (pgsqlQuerier) FenceNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.FenceNotificationLeaseParams) (int64, error) {
	return pgsqlgen.New(db).FenceNotificationLease(ctx, pgsqlgen.FenceNotificationLeaseParams(p))
}

func (pgsqlQuerier) ListNotificationDestinationsByUser(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationDestinationsByUserParams) ([]sqlitegen.NotificationDestination, error) {
	xs, err := pgsqlgen.New(db).ListNotificationDestinationsByUser(ctx, pgsqlgen.ListNotificationDestinationsByUserParams(p))
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.NotificationDestination, len(xs))
	for i, x := range xs {
		out[i] = sqlitegen.NotificationDestination(x)
	}
	return out, nil
}

func (pgsqlQuerier) ListNotificationDestinationRefsByUser(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationDestinationRefsByUserParams) ([]sqlitegen.ListNotificationDestinationRefsByUserRow, error) {
	xs, err := pgsqlgen.New(db).ListNotificationDestinationRefsByUser(ctx, pgsqlgen.ListNotificationDestinationRefsByUserParams(p))
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.ListNotificationDestinationRefsByUserRow, len(xs))
	for i, x := range xs {
		out[i] = sqlitegen.ListNotificationDestinationRefsByUserRow(x)
	}
	return out, nil
}

func (pgsqlQuerier) GetNotificationDestination(ctx context.Context, db backend.DBTX, v string) (sqlitegen.NotificationDestination, error) {
	x, err := pgsqlgen.New(db).GetNotificationDestination(ctx, v)
	return sqlitegen.NotificationDestination(x), err
}

func (pgsqlQuerier) GetNotificationDestinationByAddress(ctx context.Context, db backend.DBTX, p sqlitegen.GetNotificationDestinationByAddressParams) (sqlitegen.NotificationDestination, error) {
	x, err := pgsqlgen.New(db).GetNotificationDestinationByAddress(ctx, pgsqlgen.GetNotificationDestinationByAddressParams(p))
	return sqlitegen.NotificationDestination(x), err
}

func (pgsqlQuerier) ListNotificationDestinationIDsByAddress(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationDestinationIDsByAddressParams) ([]string, error) {
	return pgsqlgen.New(db).ListNotificationDestinationIDsByAddress(ctx, pgsqlgen.ListNotificationDestinationIDsByAddressParams(p))
}

func (pgsqlQuerier) InsertNotificationDestination(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationDestinationParams) error {
	return pgsqlgen.New(db).InsertNotificationDestination(ctx, pgsqlgen.InsertNotificationDestinationParams(p))
}

func (pgsqlQuerier) UpdateNotificationDestinationData(ctx context.Context, db backend.DBTX, p sqlitegen.UpdateNotificationDestinationDataParams) (int64, error) {
	return pgsqlgen.New(db).UpdateNotificationDestinationData(ctx, pgsqlgen.UpdateNotificationDestinationDataParams(p))
}

func (pgsqlQuerier) DeleteNotificationDestination(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteNotificationDestination(ctx, v)
}

func (pgsqlQuerier) ListNotificationDestinationsByProvider(ctx context.Context, db backend.DBTX, provider string) ([]sqlitegen.NotificationDestination, error) {
	xs, err := pgsqlgen.New(db).ListNotificationDestinationsByProvider(ctx, provider)
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.NotificationDestination, len(xs))
	for i, x := range xs {
		out[i] = sqlitegen.NotificationDestination(x)
	}
	return out, nil
}

func (pgsqlQuerier) DeleteNotificationDestinationIfData(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationDestinationIfDataParams) (int64, error) {
	return pgsqlgen.New(db).DeleteNotificationDestinationIfData(ctx, pgsqlgen.DeleteNotificationDestinationIfDataParams(p))
}

func (pgsqlQuerier) DeleteNotificationDestinationsByUser(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteNotificationDestinationsByUser(ctx, v)
}

func (pgsqlQuerier) DeleteNotificationVerificationByStage(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationVerificationByStageParams) error {
	return pgsqlgen.New(db).DeleteNotificationVerificationByStage(ctx, pgsqlgen.DeleteNotificationVerificationByStageParams(p))
}

func (pgsqlQuerier) InsertNotificationVerification(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationVerificationParams) error {
	return pgsqlgen.New(db).InsertNotificationVerification(ctx, pgsqlgen.InsertNotificationVerificationParams(p))
}

func (pgsqlQuerier) GetNotificationVerificationByStage(ctx context.Context, db backend.DBTX, p sqlitegen.GetNotificationVerificationByStageParams) (sqlitegen.NotificationVerification, error) {
	x, err := pgsqlgen.New(db).GetNotificationVerificationByStage(ctx, pgsqlgen.GetNotificationVerificationByStageParams(p))
	return sqlitegen.NotificationVerification(x), err
}

func (pgsqlQuerier) ConsumeNotificationToken(ctx context.Context, db backend.DBTX, p sqlitegen.ConsumeNotificationTokenParams) (sqlitegen.ConsumeNotificationTokenRow, error) {
	x, err := pgsqlgen.New(db).ConsumeNotificationToken(ctx, pgsqlgen.ConsumeNotificationTokenParams(p))
	return sqlitegen.ConsumeNotificationTokenRow(x), err
}

func (pgsqlQuerier) DeleteNotificationVerification(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationVerificationParams) error {
	return pgsqlgen.New(db).DeleteNotificationVerification(ctx, pgsqlgen.DeleteNotificationVerificationParams(p))
}

func (pgsqlQuerier) BumpNotificationChallengeAttempts(ctx context.Context, db backend.DBTX, p sqlitegen.BumpNotificationChallengeAttemptsParams) (int16, error) {
	return pgsqlgen.New(db).BumpNotificationChallengeAttempts(ctx, pgsqlgen.BumpNotificationChallengeAttemptsParams(p))
}

func (pgsqlQuerier) DeleteNotificationChallengesForAddress(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationChallengesForAddressParams) error {
	return pgsqlgen.New(db).DeleteNotificationChallengesForAddress(ctx, pgsqlgen.DeleteNotificationChallengesForAddressParams(p))
}

func (pgsqlQuerier) DeleteNotificationVerificationsByUser(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteNotificationVerificationsByUser(ctx, v)
}

func (pgsqlQuerier) DeleteExpiredNotificationVerifications(ctx context.Context, db backend.DBTX, v time.Time) error {
	return pgsqlgen.New(db).DeleteExpiredNotificationVerifications(ctx, v)
}

func (pgsqlQuerier) GetNotificationCursor(ctx context.Context, db backend.DBTX, p sqlitegen.GetNotificationCursorParams) (sqlitegen.NotificationCursor, error) {
	x, err := pgsqlgen.New(db).GetNotificationCursor(ctx, pgsqlgen.GetNotificationCursorParams(p))
	return sqlitegen.NotificationCursor(x), err
}

func (pgsqlQuerier) PutNotificationCursor(ctx context.Context, db backend.DBTX, p sqlitegen.PutNotificationCursorParams) error {
	return pgsqlgen.New(db).PutNotificationCursor(ctx, pgsqlgen.PutNotificationCursorParams(p))
}

func (pgsqlQuerier) DeleteNotificationCursor(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationCursorParams) error {
	return pgsqlgen.New(db).DeleteNotificationCursor(ctx, pgsqlgen.DeleteNotificationCursorParams(p))
}

func (pgsqlQuerier) SkipPendingDeliveriesForUserDestinations(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).SkipPendingDeliveriesForUserDestinations(ctx, v)
}

func (pgsqlQuerier) GetPushDestinationByAddress(ctx context.Context, db backend.DBTX, address string) (sqlitegen.NotificationDestination, error) {
	x, err := pgsqlgen.New(db).GetPushDestinationByAddress(ctx, address)
	return sqlitegen.NotificationDestination(x), err
}

func (pgsqlQuerier) InsertNotificationDestinationIfAbsent(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationDestinationIfAbsentParams) (string, error) {
	return pgsqlgen.New(db).InsertNotificationDestinationIfAbsent(ctx, pgsqlgen.InsertNotificationDestinationIfAbsentParams(p))
}

func (pgsqlQuerier) SkipPendingDeliveriesForUserDestination(ctx context.Context, db backend.DBTX, p sqlitegen.SkipPendingDeliveriesForUserDestinationParams) error {
	return pgsqlgen.New(db).SkipPendingDeliveriesForUserDestination(ctx, pgsqlgen.SkipPendingDeliveriesForUserDestinationParams(p))
}

func (pgsqlQuerier) DeleteNotificationDestinationOfUser(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationDestinationOfUserParams) error {
	return pgsqlgen.New(db).DeleteNotificationDestinationOfUser(ctx, pgsqlgen.DeleteNotificationDestinationOfUserParams(p))
}

func (pgsqlQuerier) SkipPendingDeliveriesForUserProvider(ctx context.Context, db backend.DBTX, p sqlitegen.SkipPendingDeliveriesForUserProviderParams) error {
	return pgsqlgen.New(db).SkipPendingDeliveriesForUserProvider(ctx, pgsqlgen.SkipPendingDeliveriesForUserProviderParams(p))
}

func (pgsqlQuerier) DeleteNotificationDestinationsOfUserProvider(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationDestinationsOfUserProviderParams) error {
	return pgsqlgen.New(db).DeleteNotificationDestinationsOfUserProvider(ctx, pgsqlgen.DeleteNotificationDestinationsOfUserProviderParams(p))
}

func (pgsqlQuerier) CountNotificationDestinationsOfUser(ctx context.Context, db backend.DBTX, p sqlitegen.CountNotificationDestinationsOfUserParams) (int64, error) {
	return pgsqlgen.New(db).CountNotificationDestinationsOfUser(ctx, pgsqlgen.CountNotificationDestinationsOfUserParams(p))
}

func (pgsqlQuerier) ListOldestNotificationDestinationIDs(ctx context.Context, db backend.DBTX, p sqlitegen.ListOldestNotificationDestinationIDsParams) ([]string, error) {
	return pgsqlgen.New(db).ListOldestNotificationDestinationIDs(ctx, pgsqlgen.ListOldestNotificationDestinationIDsParams{
		UserID: p.UserID, Provider: p.Provider, ExceptID: p.ExceptID, N: int32(p.N),
	})
}

func (pgsqlQuerier) GetAppNotification(ctx context.Context, db backend.DBTX, p sqlitegen.GetAppNotificationParams) (sqlitegen.Notification, error) {
	x, err := pgsqlgen.New(db).GetAppNotification(ctx, pgsqlgen.GetAppNotificationParams(p))
	return sqlitegen.Notification(x), err
}

func (pgsqlQuerier) InsertAppNotification(ctx context.Context, db backend.DBTX, p sqlitegen.InsertAppNotificationParams) error {
	return pgsqlgen.New(db).InsertAppNotification(ctx, pgsqlgen.InsertAppNotificationParams(p))
}

func (pgsqlQuerier) UpdateActiveAppNotification(ctx context.Context, db backend.DBTX, p sqlitegen.UpdateActiveAppNotificationParams) (int64, error) {
	return pgsqlgen.New(db).UpdateActiveAppNotification(ctx, pgsqlgen.UpdateActiveAppNotificationParams(p))
}

func (pgsqlQuerier) ListActiveAppNotificationIDs(ctx context.Context, db backend.DBTX, p sqlitegen.ListActiveAppNotificationIDsParams) ([]string, error) {
	return pgsqlgen.New(db).ListActiveAppNotificationIDs(ctx, pgsqlgen.ListActiveAppNotificationIDsParams(p))
}

func (pgsqlQuerier) DeleteAppDeliveriesOfNotification(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteAppDeliveriesOfNotification(ctx, v)
}

func (pgsqlQuerier) DeleteAppNotification(ctx context.Context, db backend.DBTX, v string) (int64, error) {
	return pgsqlgen.New(db).DeleteAppNotification(ctx, v)
}

func (pgsqlQuerier) DeleteAppDeliveriesByClient(ctx context.Context, db backend.DBTX, v *string) error {
	return pgsqlgen.New(db).DeleteAppDeliveriesByClient(ctx, v)
}

func (pgsqlQuerier) DeleteAppNotificationsByClient(ctx context.Context, db backend.DBTX, v *string) (int64, error) {
	return pgsqlgen.New(db).DeleteAppNotificationsByClient(ctx, v)
}

func (pgsqlQuerier) DeleteAppDeliveriesByClientUser(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteAppDeliveriesByClientUserParams) error {
	return pgsqlgen.New(db).DeleteAppDeliveriesByClientUser(ctx, pgsqlgen.DeleteAppDeliveriesByClientUserParams(p))
}

func (pgsqlQuerier) DeleteAppNotificationsByClientUser(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteAppNotificationsByClientUserParams) (int64, error) {
	return pgsqlgen.New(db).DeleteAppNotificationsByClientUser(ctx, pgsqlgen.DeleteAppNotificationsByClientUserParams(p))
}

func (pgsqlQuerier) DeleteAppDeliveriesByUser(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).DeleteAppDeliveriesByUser(ctx, v)
}

func (pgsqlQuerier) DeleteAppNotificationsByUser(ctx context.Context, db backend.DBTX, v string) (int64, error) {
	return pgsqlgen.New(db).DeleteAppNotificationsByUser(ctx, v)
}

func (pgsqlQuerier) DeleteExpiredAppDeliveriesOf(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteExpiredAppDeliveriesOfParams) error {
	return pgsqlgen.New(db).DeleteExpiredAppDeliveriesOf(ctx, pgsqlgen.DeleteExpiredAppDeliveriesOfParams(p))
}

func (pgsqlQuerier) DeleteExpiredAppNotificationsOf(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteExpiredAppNotificationsOfParams) (int64, error) {
	return pgsqlgen.New(db).DeleteExpiredAppNotificationsOf(ctx, pgsqlgen.DeleteExpiredAppNotificationsOfParams(p))
}

func (pgsqlQuerier) ListAppNotificationsByUser(ctx context.Context, db backend.DBTX, p sqlitegen.ListAppNotificationsByUserParams) ([]sqlitegen.Notification, error) {
	rows, err := pgsqlgen.New(db).ListAppNotificationsByUser(ctx, pgsqlgen.ListAppNotificationsByUserParams(p))
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.Notification, len(rows))
	for i, x := range rows {
		out[i] = sqlitegen.Notification(x)
	}
	return out, nil
}

func (pgsqlQuerier) ListWaitingAppNotificationPairs(ctx context.Context, db backend.DBTX, p sqlitegen.ListWaitingAppNotificationPairsParams) ([]sqlitegen.ListWaitingAppNotificationPairsRow, error) {
	rows, err := pgsqlgen.New(db).ListWaitingAppNotificationPairs(ctx, pgsqlgen.ListWaitingAppNotificationPairsParams(p))
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.ListWaitingAppNotificationPairsRow, len(rows))
	for i, x := range rows {
		out[i] = sqlitegen.ListWaitingAppNotificationPairsRow(x)
	}
	return out, nil
}

func (pgsqlQuerier) ListExpiredAppNotifications(ctx context.Context, db backend.DBTX, v *time.Time) ([]sqlitegen.ListExpiredAppNotificationsRow, error) {
	rows, err := pgsqlgen.New(db).ListExpiredAppNotifications(ctx, v)
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.ListExpiredAppNotificationsRow, len(rows))
	for i, x := range rows {
		out[i] = sqlitegen.ListExpiredAppNotificationsRow(x)
	}
	return out, nil
}

func (pgsqlQuerier) SkipPendingDeliveriesForApp(ctx context.Context, db backend.DBTX, p sqlitegen.SkipPendingDeliveriesForAppParams) error {
	return pgsqlgen.New(db).SkipPendingDeliveriesForApp(ctx, pgsqlgen.SkipPendingDeliveriesForAppParams(p))
}

func (pgsqlQuerier) DeleteNotificationDeliveriesForUserWipe(ctx context.Context, db backend.DBTX, userID string) error {
	return pgsqlgen.New(db).DeleteNotificationDeliveriesForUserWipe(ctx, userID)
}

func (pgsqlQuerier) DeleteNotificationsForUserWipe(ctx context.Context, db backend.DBTX, userID string) error {
	return pgsqlgen.New(db).DeleteNotificationsForUserWipe(ctx, userID)
}

func (pgsqlQuerier) ShareLockNotificationRecipient(ctx context.Context, db backend.DBTX, id string) ([]string, error) {
	return pgsqlgen.New(db).ShareLockNotificationRecipient(ctx, id)
}

func (pgsqlQuerier) ShareLockNotificationAccount(ctx context.Context, db backend.DBTX, id string) ([]string, error) {
	return pgsqlgen.New(db).ShareLockNotificationAccount(ctx, id)
}

func (pgsqlQuerier) InsertDailyReminder(ctx context.Context, db backend.DBTX, p sqlitegen.InsertDailyReminderParams) (int64, error) {
	return pgsqlgen.New(db).InsertDailyReminder(ctx, pgsqlgen.InsertDailyReminderParams(p))
}

func (pgsqlQuerier) CountDailyRemindersForDate(ctx context.Context, db backend.DBTX, p sqlitegen.CountDailyRemindersForDateParams) (int64, error) {
	return pgsqlgen.New(db).CountDailyRemindersForDate(ctx, pgsqlgen.CountDailyRemindersForDateParams(p))
}

func (pgsqlQuerier) ListOpenDailyReminders(ctx context.Context, db backend.DBTX, v string) ([]sqlitegen.Notification, error) {
	rows, err := pgsqlgen.New(db).ListOpenDailyReminders(ctx, v)
	if err != nil {
		return nil, err
	}
	out := make([]sqlitegen.Notification, len(rows))
	for i, x := range rows {
		out[i] = sqlitegen.Notification(x)
	}
	return out, nil
}

func (pgsqlQuerier) ListUserIDsWithOpenDailyReminders(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListUserIDsWithOpenDailyReminders(ctx)
}

func (pgsqlQuerier) SkipPendingDeliveriesForNotification(ctx context.Context, db backend.DBTX, v string) error {
	return pgsqlgen.New(db).SkipPendingDeliveriesForNotification(ctx, v)
}

func (pgsqlQuerier) ResolveDailyReminder(ctx context.Context, db backend.DBTX, p sqlitegen.ResolveDailyReminderParams) (int64, error) {
	return pgsqlgen.New(db).ResolveDailyReminder(ctx, pgsqlgen.ResolveDailyReminderParams(p))
}

func (pgsqlQuerier) DeleteExpiredReminderDeliveries(ctx context.Context, db backend.DBTX, v time.Time) error {
	return pgsqlgen.New(db).DeleteExpiredReminderDeliveries(ctx, v)
}

func (pgsqlQuerier) DeleteExpiredReminders(ctx context.Context, db backend.DBTX, v time.Time) error {
	return pgsqlgen.New(db).DeleteExpiredReminders(ctx, v)
}

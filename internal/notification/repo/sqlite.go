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

func (sqliteQuerier) DismissNotification(ctx context.Context, db backend.DBTX, p sqlitegen.DismissNotificationParams) (int64, error) {
	return sqlitegen.New(db).DismissNotification(ctx, p)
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

func (sqliteQuerier) HoldNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.HoldNotificationDeliveryParams) error {
	return sqlitegen.New(db).HoldNotificationDelivery(ctx, p)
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

func (sqliteQuerier) SkipPendingDeliveriesForDestination(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).SkipPendingDeliveriesForDestination(ctx, v)
}

func (sqliteQuerier) AcquireNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.AcquireNotificationLeaseParams) (int64, error) {
	return sqlitegen.New(db).AcquireNotificationLease(ctx, p)
}

func (sqliteQuerier) RenewNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.RenewNotificationLeaseParams) (int64, error) {
	return sqlitegen.New(db).RenewNotificationLease(ctx, p)
}

func (sqliteQuerier) ReleaseNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.ReleaseNotificationLeaseParams) (int64, error) {
	return sqlitegen.New(db).ReleaseNotificationLease(ctx, p)
}

func (sqliteQuerier) FenceNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.FenceNotificationLeaseParams) (int64, error) {
	return sqlitegen.New(db).FenceNotificationLease(ctx, p)
}

func (sqliteQuerier) ListNotificationDestinationsByUser(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationDestinationsByUserParams) ([]sqlitegen.NotificationDestination, error) {
	return sqlitegen.New(db).ListNotificationDestinationsByUser(ctx, p)
}

func (sqliteQuerier) ListNotificationDestinationRefsByUser(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationDestinationRefsByUserParams) ([]sqlitegen.ListNotificationDestinationRefsByUserRow, error) {
	return sqlitegen.New(db).ListNotificationDestinationRefsByUser(ctx, p)
}

func (sqliteQuerier) GetNotificationDestination(ctx context.Context, db backend.DBTX, v string) (sqlitegen.NotificationDestination, error) {
	return sqlitegen.New(db).GetNotificationDestination(ctx, v)
}

func (sqliteQuerier) GetNotificationDestinationByAddress(ctx context.Context, db backend.DBTX, p sqlitegen.GetNotificationDestinationByAddressParams) (sqlitegen.NotificationDestination, error) {
	return sqlitegen.New(db).GetNotificationDestinationByAddress(ctx, p)
}

func (sqliteQuerier) ListNotificationDestinationIDsByAddress(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationDestinationIDsByAddressParams) ([]string, error) {
	return sqlitegen.New(db).ListNotificationDestinationIDsByAddress(ctx, p)
}

func (sqliteQuerier) InsertNotificationDestination(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationDestinationParams) error {
	return sqlitegen.New(db).InsertNotificationDestination(ctx, p)
}

func (sqliteQuerier) UpdateNotificationDestinationData(ctx context.Context, db backend.DBTX, p sqlitegen.UpdateNotificationDestinationDataParams) (int64, error) {
	return sqlitegen.New(db).UpdateNotificationDestinationData(ctx, p)
}

func (sqliteQuerier) DeleteNotificationDestination(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteNotificationDestination(ctx, v)
}

func (sqliteQuerier) ListNotificationDestinationsByProvider(ctx context.Context, db backend.DBTX, provider string) ([]sqlitegen.NotificationDestination, error) {
	return sqlitegen.New(db).ListNotificationDestinationsByProvider(ctx, provider)
}

func (sqliteQuerier) DeleteNotificationDestinationIfData(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationDestinationIfDataParams) (int64, error) {
	return sqlitegen.New(db).DeleteNotificationDestinationIfData(ctx, p)
}

func (sqliteQuerier) DeleteNotificationDestinationsByUser(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteNotificationDestinationsByUser(ctx, v)
}

func (sqliteQuerier) DeleteNotificationVerificationByStage(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationVerificationByStageParams) error {
	return sqlitegen.New(db).DeleteNotificationVerificationByStage(ctx, p)
}

func (sqliteQuerier) InsertNotificationVerification(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationVerificationParams) error {
	return sqlitegen.New(db).InsertNotificationVerification(ctx, p)
}

func (sqliteQuerier) GetNotificationVerificationByStage(ctx context.Context, db backend.DBTX, p sqlitegen.GetNotificationVerificationByStageParams) (sqlitegen.NotificationVerification, error) {
	return sqlitegen.New(db).GetNotificationVerificationByStage(ctx, p)
}

func (sqliteQuerier) ConsumeNotificationToken(ctx context.Context, db backend.DBTX, p sqlitegen.ConsumeNotificationTokenParams) (sqlitegen.ConsumeNotificationTokenRow, error) {
	return sqlitegen.New(db).ConsumeNotificationToken(ctx, p)
}

func (sqliteQuerier) DeleteNotificationVerification(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationVerificationParams) error {
	return sqlitegen.New(db).DeleteNotificationVerification(ctx, p)
}

func (sqliteQuerier) BumpNotificationChallengeAttempts(ctx context.Context, db backend.DBTX, p sqlitegen.BumpNotificationChallengeAttemptsParams) (int16, error) {
	return sqlitegen.New(db).BumpNotificationChallengeAttempts(ctx, p)
}

func (sqliteQuerier) DeleteNotificationChallengesForAddress(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationChallengesForAddressParams) error {
	return sqlitegen.New(db).DeleteNotificationChallengesForAddress(ctx, p)
}

func (sqliteQuerier) DeleteNotificationVerificationsByUser(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteNotificationVerificationsByUser(ctx, v)
}

func (sqliteQuerier) DeleteExpiredNotificationVerifications(ctx context.Context, db backend.DBTX, v time.Time) error {
	return sqlitegen.New(db).DeleteExpiredNotificationVerifications(ctx, v)
}

func (sqliteQuerier) GetNotificationCursor(ctx context.Context, db backend.DBTX, p sqlitegen.GetNotificationCursorParams) (sqlitegen.NotificationCursor, error) {
	return sqlitegen.New(db).GetNotificationCursor(ctx, p)
}

func (sqliteQuerier) PutNotificationCursor(ctx context.Context, db backend.DBTX, p sqlitegen.PutNotificationCursorParams) error {
	return sqlitegen.New(db).PutNotificationCursor(ctx, p)
}

func (sqliteQuerier) DeleteNotificationCursor(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationCursorParams) error {
	return sqlitegen.New(db).DeleteNotificationCursor(ctx, p)
}

func (sqliteQuerier) SkipPendingDeliveriesForUserDestinations(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).SkipPendingDeliveriesForUserDestinations(ctx, v)
}

func (sqliteQuerier) GetPushDestinationByAddress(ctx context.Context, db backend.DBTX, address string) (sqlitegen.NotificationDestination, error) {
	return sqlitegen.New(db).GetPushDestinationByAddress(ctx, address)
}

func (sqliteQuerier) InsertNotificationDestinationIfAbsent(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationDestinationIfAbsentParams) (string, error) {
	return sqlitegen.New(db).InsertNotificationDestinationIfAbsent(ctx, p)
}

func (sqliteQuerier) SkipPendingDeliveriesForUserDestination(ctx context.Context, db backend.DBTX, p sqlitegen.SkipPendingDeliveriesForUserDestinationParams) error {
	return sqlitegen.New(db).SkipPendingDeliveriesForUserDestination(ctx, p)
}

func (sqliteQuerier) DeleteNotificationDestinationOfUser(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationDestinationOfUserParams) error {
	return sqlitegen.New(db).DeleteNotificationDestinationOfUser(ctx, p)
}

func (sqliteQuerier) SkipPendingDeliveriesForUserProvider(ctx context.Context, db backend.DBTX, p sqlitegen.SkipPendingDeliveriesForUserProviderParams) error {
	return sqlitegen.New(db).SkipPendingDeliveriesForUserProvider(ctx, p)
}

func (sqliteQuerier) DeleteNotificationDestinationsOfUserProvider(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationDestinationsOfUserProviderParams) error {
	return sqlitegen.New(db).DeleteNotificationDestinationsOfUserProvider(ctx, p)
}

func (sqliteQuerier) CountNotificationDestinationsOfUser(ctx context.Context, db backend.DBTX, p sqlitegen.CountNotificationDestinationsOfUserParams) (int64, error) {
	return sqlitegen.New(db).CountNotificationDestinationsOfUser(ctx, p)
}

func (sqliteQuerier) ListOldestNotificationDestinationIDs(ctx context.Context, db backend.DBTX, p sqlitegen.ListOldestNotificationDestinationIDsParams) ([]string, error) {
	return sqlitegen.New(db).ListOldestNotificationDestinationIDs(ctx, p)
}

func (sqliteQuerier) GetAppNotification(ctx context.Context, db backend.DBTX, p sqlitegen.GetAppNotificationParams) (sqlitegen.Notification, error) {
	return sqlitegen.New(db).GetAppNotification(ctx, p)
}

func (sqliteQuerier) InsertAppNotification(ctx context.Context, db backend.DBTX, p sqlitegen.InsertAppNotificationParams) error {
	return sqlitegen.New(db).InsertAppNotification(ctx, p)
}

func (sqliteQuerier) UpdateActiveAppNotification(ctx context.Context, db backend.DBTX, p sqlitegen.UpdateActiveAppNotificationParams) (int64, error) {
	return sqlitegen.New(db).UpdateActiveAppNotification(ctx, p)
}

func (sqliteQuerier) ListActiveAppNotificationIDs(ctx context.Context, db backend.DBTX, p sqlitegen.ListActiveAppNotificationIDsParams) ([]string, error) {
	return sqlitegen.New(db).ListActiveAppNotificationIDs(ctx, p)
}

func (sqliteQuerier) DeleteAppDeliveriesOfNotification(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteAppDeliveriesOfNotification(ctx, v)
}

func (sqliteQuerier) DeleteAppNotification(ctx context.Context, db backend.DBTX, v string) (int64, error) {
	return sqlitegen.New(db).DeleteAppNotification(ctx, v)
}

func (sqliteQuerier) DeleteAppDeliveriesByClient(ctx context.Context, db backend.DBTX, v *string) error {
	return sqlitegen.New(db).DeleteAppDeliveriesByClient(ctx, v)
}

func (sqliteQuerier) DeleteAppNotificationsByClient(ctx context.Context, db backend.DBTX, v *string) (int64, error) {
	return sqlitegen.New(db).DeleteAppNotificationsByClient(ctx, v)
}

func (sqliteQuerier) DeleteAppDeliveriesByClientUser(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteAppDeliveriesByClientUserParams) error {
	return sqlitegen.New(db).DeleteAppDeliveriesByClientUser(ctx, p)
}

func (sqliteQuerier) DeleteAppNotificationsByClientUser(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteAppNotificationsByClientUserParams) (int64, error) {
	return sqlitegen.New(db).DeleteAppNotificationsByClientUser(ctx, p)
}

func (sqliteQuerier) DeleteAppDeliveriesByUser(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).DeleteAppDeliveriesByUser(ctx, v)
}

func (sqliteQuerier) DeleteAppNotificationsByUser(ctx context.Context, db backend.DBTX, v string) (int64, error) {
	return sqlitegen.New(db).DeleteAppNotificationsByUser(ctx, v)
}

func (sqliteQuerier) DeleteExpiredAppDeliveriesOf(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteExpiredAppDeliveriesOfParams) error {
	return sqlitegen.New(db).DeleteExpiredAppDeliveriesOf(ctx, p)
}

func (sqliteQuerier) DeleteExpiredAppNotificationsOf(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteExpiredAppNotificationsOfParams) (int64, error) {
	return sqlitegen.New(db).DeleteExpiredAppNotificationsOf(ctx, p)
}

func (sqliteQuerier) ListAppNotificationsByUser(ctx context.Context, db backend.DBTX, p sqlitegen.ListAppNotificationsByUserParams) ([]sqlitegen.Notification, error) {
	return sqlitegen.New(db).ListAppNotificationsByUser(ctx, p)
}

func (sqliteQuerier) ListWaitingAppNotificationPairs(ctx context.Context, db backend.DBTX, p sqlitegen.ListWaitingAppNotificationPairsParams) ([]sqlitegen.ListWaitingAppNotificationPairsRow, error) {
	return sqlitegen.New(db).ListWaitingAppNotificationPairs(ctx, p)
}

func (sqliteQuerier) ListExpiredAppNotifications(ctx context.Context, db backend.DBTX, v *time.Time) ([]sqlitegen.ListExpiredAppNotificationsRow, error) {
	return sqlitegen.New(db).ListExpiredAppNotifications(ctx, v)
}

func (sqliteQuerier) SkipPendingDeliveriesForApp(ctx context.Context, db backend.DBTX, p sqlitegen.SkipPendingDeliveriesForAppParams) error {
	return sqlitegen.New(db).SkipPendingDeliveriesForApp(ctx, p)
}

func (sqliteQuerier) DeleteNotificationDeliveriesForUserWipe(ctx context.Context, db backend.DBTX, userID string) error {
	return sqlitegen.New(db).DeleteNotificationDeliveriesForUserWipe(ctx, userID)
}

func (sqliteQuerier) DeleteNotificationsForUserWipe(ctx context.Context, db backend.DBTX, userID string) error {
	return sqlitegen.New(db).DeleteNotificationsForUserWipe(ctx, userID)
}

func (sqliteQuerier) ShareLockNotificationRecipient(ctx context.Context, db backend.DBTX, id string) ([]string, error) {
	return sqlitegen.New(db).ShareLockNotificationRecipient(ctx, id)
}

func (sqliteQuerier) ShareLockNotificationAccount(ctx context.Context, db backend.DBTX, id string) ([]string, error) {
	return sqlitegen.New(db).ShareLockNotificationAccount(ctx, id)
}

func (sqliteQuerier) InsertDailyReminder(ctx context.Context, db backend.DBTX, p sqlitegen.InsertDailyReminderParams) (int64, error) {
	return sqlitegen.New(db).InsertDailyReminder(ctx, p)
}

func (sqliteQuerier) CountDailyRemindersForDate(ctx context.Context, db backend.DBTX, p sqlitegen.CountDailyRemindersForDateParams) (int64, error) {
	return sqlitegen.New(db).CountDailyRemindersForDate(ctx, p)
}

func (sqliteQuerier) ListOpenDailyReminders(ctx context.Context, db backend.DBTX, v string) ([]sqlitegen.Notification, error) {
	return sqlitegen.New(db).ListOpenDailyReminders(ctx, v)
}

func (sqliteQuerier) ListUserIDsWithOpenDailyReminders(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListUserIDsWithOpenDailyReminders(ctx)
}

func (sqliteQuerier) SkipPendingDeliveriesForNotification(ctx context.Context, db backend.DBTX, v string) error {
	return sqlitegen.New(db).SkipPendingDeliveriesForNotification(ctx, v)
}

func (sqliteQuerier) ResolveDailyReminder(ctx context.Context, db backend.DBTX, p sqlitegen.ResolveDailyReminderParams) (int64, error) {
	return sqlitegen.New(db).ResolveDailyReminder(ctx, p)
}

func (sqliteQuerier) DeleteExpiredReminderDeliveries(ctx context.Context, db backend.DBTX, v time.Time) error {
	return sqlitegen.New(db).DeleteExpiredReminderDeliveries(ctx, v)
}

func (sqliteQuerier) DeleteExpiredReminders(ctx context.Context, db backend.DBTX, v time.Time) error {
	return sqlitegen.New(db).DeleteExpiredReminders(ctx, v)
}

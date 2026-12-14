// Package repo implements the notification feature's repositories and the
// worker lease.
package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	retention     = 90 * 24 * time.Hour
	candidateLife = 24 * time.Hour
	// A reminder is about one day, so its history is not worth the 90 days of a warning.
	reminderRetention = 7 * 24 * time.Hour
)

type querier interface {
	InsertNotification(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationParams) error
	GetNotification(ctx context.Context, db backend.DBTX, v string) (sqlitegen.Notification, error)
	ListNotificationsByUser(ctx context.Context, db backend.DBTX, v string) ([]sqlitegen.Notification, error)
	ListNotificationsByUserStates(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationsByUserStatesParams) ([]sqlitegen.Notification, error)
	UpdateNotification(ctx context.Context, db backend.DBTX, p sqlitegen.UpdateNotificationParams) (int64, error)
	DismissNotification(ctx context.Context, db backend.DBTX, p sqlitegen.DismissNotificationParams) (int64, error)
	LockNotificationRow(ctx context.Context, db backend.DBTX, v string) error
	DeleteNotificationRekeyConflictDeliveries(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationRekeyConflictDeliveriesParams) error
	DeleteNotificationRekeyConflict(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationRekeyConflictParams) error
	RekeyNotification(ctx context.Context, db backend.DBTX, p sqlitegen.RekeyNotificationParams) (int64, error)
	DeleteStaleNotificationCandidates(ctx context.Context, db backend.DBTX, v time.Time) error
	DeleteOrphanNotificationDeliveries(ctx context.Context, db backend.DBTX) error
	DeleteOrphanNotifications(ctx context.Context, db backend.DBTX) error
	DeleteExpiredNotificationDeliveries(ctx context.Context, db backend.DBTX, v *time.Time) error
	DeleteNotificationDeliveriesForUserWipe(ctx context.Context, db backend.DBTX, userID string) error
	DeleteNotificationsForUserWipe(ctx context.Context, db backend.DBTX, userID string) error
	ShareLockNotificationRecipient(ctx context.Context, db backend.DBTX, id string) ([]string, error)
	ShareLockNotificationAccount(ctx context.Context, db backend.DBTX, id string) ([]string, error)
	ClearExpiredNotificationFacts(ctx context.Context, db backend.DBTX, p sqlitegen.ClearExpiredNotificationFactsParams) error
	InsertNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationDeliveryParams) error
	ClaimNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.ClaimNotificationDeliveryParams) (int64, error)
	FinishNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.FinishNotificationDeliveryParams) (int64, error)
	HoldNotificationDelivery(ctx context.Context, db backend.DBTX, p sqlitegen.HoldNotificationDeliveryParams) error
	ListDueNotificationDeliveries(ctx context.Context, db backend.DBTX, p sqlitegen.ListDueNotificationDeliveriesParams) ([]sqlitegen.NotificationDelivery, error)
	ExpireNotificationClaims(ctx context.Context, db backend.DBTX, v *time.Time) error
	SkipPendingDeliveriesForDestination(ctx context.Context, db backend.DBTX, v string) error
	DeleteNotificationCandidate(ctx context.Context, db backend.DBTX, v string) (int64, error)
	ListUserIDsWithOpenNotifications(ctx context.Context, db backend.DBTX) ([]string, error)
	ListNotificationDeliveries(ctx context.Context, db backend.DBTX, v string) ([]sqlitegen.NotificationDelivery, error)
	AcquireNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.AcquireNotificationLeaseParams) (int64, error)
	RenewNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.RenewNotificationLeaseParams) (int64, error)
	FenceNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.FenceNotificationLeaseParams) (int64, error)
	ReleaseNotificationLease(ctx context.Context, db backend.DBTX, p sqlitegen.ReleaseNotificationLeaseParams) (int64, error)
	ListNotificationDestinationsByUser(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationDestinationsByUserParams) ([]sqlitegen.NotificationDestination, error)
	ListNotificationDestinationRefsByUser(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationDestinationRefsByUserParams) ([]sqlitegen.ListNotificationDestinationRefsByUserRow, error)
	GetNotificationDestination(ctx context.Context, db backend.DBTX, v string) (sqlitegen.NotificationDestination, error)
	GetNotificationDestinationByAddress(ctx context.Context, db backend.DBTX, p sqlitegen.GetNotificationDestinationByAddressParams) (sqlitegen.NotificationDestination, error)
	ListNotificationDestinationIDsByAddress(ctx context.Context, db backend.DBTX, p sqlitegen.ListNotificationDestinationIDsByAddressParams) ([]string, error)
	InsertNotificationDestination(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationDestinationParams) error
	UpdateNotificationDestinationData(ctx context.Context, db backend.DBTX, p sqlitegen.UpdateNotificationDestinationDataParams) (int64, error)
	DeleteNotificationDestination(ctx context.Context, db backend.DBTX, v string) error
	ListNotificationDestinationsByProvider(ctx context.Context, db backend.DBTX, provider string) ([]sqlitegen.NotificationDestination, error)
	DeleteNotificationDestinationIfData(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationDestinationIfDataParams) (int64, error)
	GetPushDestinationByAddress(ctx context.Context, db backend.DBTX, address string) (sqlitegen.NotificationDestination, error)
	InsertNotificationDestinationIfAbsent(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationDestinationIfAbsentParams) (string, error)
	SkipPendingDeliveriesForUserDestination(ctx context.Context, db backend.DBTX, p sqlitegen.SkipPendingDeliveriesForUserDestinationParams) error
	DeleteNotificationDestinationOfUser(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationDestinationOfUserParams) error
	SkipPendingDeliveriesForUserProvider(ctx context.Context, db backend.DBTX, p sqlitegen.SkipPendingDeliveriesForUserProviderParams) error
	DeleteNotificationDestinationsOfUserProvider(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationDestinationsOfUserProviderParams) error
	CountNotificationDestinationsOfUser(ctx context.Context, db backend.DBTX, p sqlitegen.CountNotificationDestinationsOfUserParams) (int64, error)
	ListOldestNotificationDestinationIDs(ctx context.Context, db backend.DBTX, p sqlitegen.ListOldestNotificationDestinationIDsParams) ([]string, error)
	DeleteNotificationDestinationsByUser(ctx context.Context, db backend.DBTX, v string) error
	DeleteNotificationVerificationByStage(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationVerificationByStageParams) error
	InsertNotificationVerification(ctx context.Context, db backend.DBTX, p sqlitegen.InsertNotificationVerificationParams) error
	GetNotificationVerificationByStage(ctx context.Context, db backend.DBTX, p sqlitegen.GetNotificationVerificationByStageParams) (sqlitegen.NotificationVerification, error)
	ConsumeNotificationToken(ctx context.Context, db backend.DBTX, p sqlitegen.ConsumeNotificationTokenParams) (sqlitegen.ConsumeNotificationTokenRow, error)
	DeleteNotificationVerification(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationVerificationParams) error
	BumpNotificationChallengeAttempts(ctx context.Context, db backend.DBTX, p sqlitegen.BumpNotificationChallengeAttemptsParams) (int16, error)
	DeleteNotificationChallengesForAddress(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationChallengesForAddressParams) error
	DeleteNotificationVerificationsByUser(ctx context.Context, db backend.DBTX, v string) error
	DeleteExpiredNotificationVerifications(ctx context.Context, db backend.DBTX, v time.Time) error
	GetNotificationCursor(ctx context.Context, db backend.DBTX, p sqlitegen.GetNotificationCursorParams) (sqlitegen.NotificationCursor, error)
	PutNotificationCursor(ctx context.Context, db backend.DBTX, p sqlitegen.PutNotificationCursorParams) error
	DeleteNotificationCursor(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteNotificationCursorParams) error
	SkipPendingDeliveriesForUserDestinations(ctx context.Context, db backend.DBTX, v string) error
	GetAppNotification(ctx context.Context, db backend.DBTX, p sqlitegen.GetAppNotificationParams) (sqlitegen.Notification, error)
	InsertAppNotification(ctx context.Context, db backend.DBTX, p sqlitegen.InsertAppNotificationParams) error
	UpdateActiveAppNotification(ctx context.Context, db backend.DBTX, p sqlitegen.UpdateActiveAppNotificationParams) (int64, error)
	ListActiveAppNotificationIDs(ctx context.Context, db backend.DBTX, p sqlitegen.ListActiveAppNotificationIDsParams) ([]string, error)
	DeleteAppDeliveriesOfNotification(ctx context.Context, db backend.DBTX, v string) error
	DeleteAppNotification(ctx context.Context, db backend.DBTX, v string) (int64, error)
	DeleteAppDeliveriesByClient(ctx context.Context, db backend.DBTX, v *string) error
	DeleteAppNotificationsByClient(ctx context.Context, db backend.DBTX, v *string) (int64, error)
	DeleteAppDeliveriesByClientUser(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteAppDeliveriesByClientUserParams) error
	DeleteAppNotificationsByClientUser(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteAppNotificationsByClientUserParams) (int64, error)
	DeleteAppDeliveriesByUser(ctx context.Context, db backend.DBTX, v string) error
	DeleteAppNotificationsByUser(ctx context.Context, db backend.DBTX, v string) (int64, error)
	DeleteExpiredAppDeliveriesOf(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteExpiredAppDeliveriesOfParams) error
	DeleteExpiredAppNotificationsOf(ctx context.Context, db backend.DBTX, p sqlitegen.DeleteExpiredAppNotificationsOfParams) (int64, error)
	ListAppNotificationsByUser(ctx context.Context, db backend.DBTX, p sqlitegen.ListAppNotificationsByUserParams) ([]sqlitegen.Notification, error)
	ListWaitingAppNotificationPairs(ctx context.Context, db backend.DBTX, p sqlitegen.ListWaitingAppNotificationPairsParams) ([]sqlitegen.ListWaitingAppNotificationPairsRow, error)
	ListExpiredAppNotifications(ctx context.Context, db backend.DBTX, v *time.Time) ([]sqlitegen.ListExpiredAppNotificationsRow, error)
	SkipPendingDeliveriesForApp(ctx context.Context, db backend.DBTX, p sqlitegen.SkipPendingDeliveriesForAppParams) error
	InsertDailyReminder(ctx context.Context, db backend.DBTX, p sqlitegen.InsertDailyReminderParams) (int64, error)
	CountDailyRemindersForDate(ctx context.Context, db backend.DBTX, p sqlitegen.CountDailyRemindersForDateParams) (int64, error)
	ListOpenDailyReminders(ctx context.Context, db backend.DBTX, v string) ([]sqlitegen.Notification, error)
	ListUserIDsWithOpenDailyReminders(ctx context.Context, db backend.DBTX) ([]string, error)
	SkipPendingDeliveriesForNotification(ctx context.Context, db backend.DBTX, v string) error
	ResolveDailyReminder(ctx context.Context, db backend.DBTX, p sqlitegen.ResolveDailyReminderParams) (int64, error)
	DeleteExpiredReminderDeliveries(ctx context.Context, db backend.DBTX, v time.Time) error
	DeleteExpiredReminders(ctx context.Context, db backend.DBTX, v time.Time) error
}

func querierFor(driver string) querier {
	switch driver {
	case "sqlite":
		return sqliteQuerier{}
	case "postgresql":
		return pgsqlQuerier{}
	default:
		panic("notificationrepo: unknown database driver " + driver)
	}
}

type Repo struct {
	tx *backend.TxManager
	q  querier
}

var _ notification.Repository = (*Repo)(nil)

func NewRepo(driver string, tx *backend.TxManager) *Repo {
	return &Repo{tx: tx, q: querierFor(driver)}
}

func (r *Repo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *Repo) ListLowBalance(ctx context.Context, userID vo.Id, states ...model.NotificationState) ([]*model.Notification, error) {
	var rows []sqlitegen.Notification
	var err error
	if len(states) == 0 {
		rows, err = r.q.ListNotificationsByUser(ctx, r.db(ctx), userID.String())
	} else {
		raw, merr := json.Marshal(states)
		if merr != nil {
			return nil, merr
		}
		rows, err = r.q.ListNotificationsByUserStates(ctx, r.db(ctx), sqlitegen.ListNotificationsByUserStatesParams{
			UserID: userID.String(),
			States: string(raw),
		})
	}
	if err != nil {
		return nil, err
	}
	return hydrateNotifications(rows)
}

func hydrateNotifications(rows []sqlitegen.Notification) ([]*model.Notification, error) {
	out := make([]*model.Notification, 0, len(rows))
	for _, row := range rows {
		n, herr := hydrateNotification(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, n)
	}
	return out, nil
}

func parseIds(raw []string) ([]vo.Id, error) {
	out := make([]vo.Id, 0, len(raw))
	for _, s := range raw {
		id, err := vo.ParseId(s)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

func (r *Repo) Get(ctx context.Context, id vo.Id) (*model.Notification, error) {
	row, err := r.q.GetNotification(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Notification not found")
		}
		return nil, err
	}
	return hydrateNotification(row)
}

func (r *Repo) Insert(ctx context.Context, n *model.Notification) error {
	if n.Kind == model.NotificationKindApp {
		return notification.ErrNotLowBalance
	}
	return r.q.InsertNotification(ctx, r.db(ctx), sqlitegen.InsertNotificationParams{
		ID:          n.ID.String(),
		UserID:      n.UserID.String(),
		Kind:        string(n.Kind),
		State:       string(n.State),
		AccountID:   idPtr(n.AccountID),
		PaymentKind: kindPtr(n.PaymentKind),
		PaymentID:   idPtr(n.PaymentID),
		DueAtKey:    n.DueAtKey,
		PaymentDate: n.PaymentDate,
		Amount:      decimalText(n.Amount),
		Needed:      decimalText(n.Needed),
		FirstSeenAt: n.FirstSeenAt,
		ActivatedAt: n.ActivatedAt,
		ResolvedAt:  n.ResolvedAt,
		UpdatedAt:   n.UpdatedAt,
		ExpiresAt:   n.ExpiresAt,
	})
}

func (r *Repo) Save(ctx context.Context, n *model.Notification) error {
	if n.Kind == model.NotificationKindApp {
		return notification.ErrNotLowBalance
	}
	affected, err := r.q.UpdateNotification(ctx, r.db(ctx), sqlitegen.UpdateNotificationParams{
		Kind:        string(n.Kind),
		State:       string(n.State),
		AccountID:   idPtr(n.AccountID),
		PaymentKind: kindPtr(n.PaymentKind),
		PaymentID:   idPtr(n.PaymentID),
		DueAtKey:    n.DueAtKey,
		PaymentDate: n.PaymentDate,
		Amount:      decimalText(n.Amount),
		Needed:      decimalText(n.Needed),
		FirstSeenAt: n.FirstSeenAt,
		ActivatedAt: n.ActivatedAt,
		ResolvedAt:  n.ResolvedAt,
		UpdatedAt:   n.UpdatedAt,
		ExpiresAt:   n.ExpiresAt,
		ID:          n.ID.String(),
	})
	if err != nil {
		return err
	}
	if affected == 0 {
		return errs.NewNotFound("Notification not found")
	}
	return nil
}

// Dismiss changes the state only, whatever the kind.
func (r *Repo) Dismiss(ctx context.Context, id vo.Id, now time.Time) error {
	affected, err := r.q.DismissNotification(ctx, r.db(ctx), sqlitegen.DismissNotificationParams{UpdatedAt: second(now), ID: id.String()})
	if err != nil {
		return err
	}
	if affected == 0 {
		return errs.NewNotFound("Notification not found")
	}
	return nil
}

// InsertReminder inserts the reminder unless the user already has one for its
// DueAtKey day; inserted is false then.
func (r *Repo) InsertReminder(ctx context.Context, n *model.Notification) (bool, error) {
	affected, err := r.q.InsertDailyReminder(ctx, r.db(ctx), sqlitegen.InsertDailyReminderParams{
		ID:          n.ID.String(),
		UserID:      n.UserID.String(),
		DueAtKey:    n.DueAtKey,
		FirstSeenAt: n.FirstSeenAt,
		ActivatedAt: n.ActivatedAt,
		UpdatedAt:   n.UpdatedAt,
		ExpiresAt:   n.ExpiresAt,
	})
	return affected == 1, err
}

// HasReminder reports a reminder of any state for the local day (Y-m-d).
func (r *Repo) HasReminder(ctx context.Context, userID vo.Id, date string) (bool, error) {
	n, err := r.q.CountDailyRemindersForDate(ctx, r.db(ctx), sqlitegen.CountDailyRemindersForDateParams{UserID: userID.String(), DueAtKey: date})
	return n > 0, err
}

func (r *Repo) OpenReminders(ctx context.Context, userID vo.Id) ([]*model.Notification, error) {
	rows, err := r.q.ListOpenDailyReminders(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	return hydrateNotifications(rows)
}

func (r *Repo) UsersWithOpenReminders(ctx context.Context) ([]vo.Id, error) {
	raw, err := r.q.ListUserIDsWithOpenDailyReminders(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	return parseIds(raw)
}

// ResolveReminderTx runs inside the caller's transaction, after the caller
// took the user row lock: deliveries are skipped before the row changes, the
// dispatcher's lock order. false means the row was no longer an active reminder.
func (r *Repo) ResolveReminderTx(ctx context.Context, id vo.Id, now time.Time) (bool, error) {
	if err := r.q.SkipPendingDeliveriesForNotification(ctx, r.db(ctx), id.String()); err != nil {
		return false, err
	}
	at := now
	affected, err := r.q.ResolveDailyReminder(ctx, r.db(ctx), sqlitegen.ResolveDailyReminderParams{ResolvedAt: &at, UpdatedAt: now, ID: id.String()})
	return affected == 1, err
}

func (r *Repo) LockRow(ctx context.Context, id vo.Id) error {
	return r.q.LockNotificationRow(ctx, r.db(ctx), id.String())
}

func (r *Repo) Rekey(ctx context.Context, templateID vo.Id, dueAtKey string, txID vo.Id, now time.Time) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := r.q.DeleteNotificationRekeyConflictDeliveries(ctx, r.db(ctx), sqlitegen.DeleteNotificationRekeyConflictDeliveriesParams{
			PaymentID:   idPtr(txID),
			PaymentID_2: idPtr(templateID),
			DueAtKey:    dueAtKey,
		}); err != nil {
			return err
		}
		if err := r.q.DeleteNotificationRekeyConflict(ctx, r.db(ctx), sqlitegen.DeleteNotificationRekeyConflictParams{
			PaymentID:   idPtr(txID),
			PaymentID_2: idPtr(templateID),
			DueAtKey:    dueAtKey,
		}); err != nil {
			return err
		}
		_, err := r.q.RekeyNotification(ctx, r.db(ctx), sqlitegen.RekeyNotificationParams{
			PaymentID:   idPtr(txID),
			UpdatedAt:   now.UTC().Truncate(time.Second),
			PaymentID_2: idPtr(templateID),
			DueAtKey:    dueAtKey,
		})
		return err
	})
}

func (r *Repo) Purge(ctx context.Context, now time.Time) error {
	cutoff := now.Add(-retention)
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		if err := r.q.DeleteStaleNotificationCandidates(ctx, db, now.Add(-candidateLife)); err != nil {
			return err
		}
		// Deliveries before their notifications, the dispatcher's lock order:
		// the cascade alone would lock the notification first and deadlock.
		if err := r.q.DeleteOrphanNotificationDeliveries(ctx, db); err != nil {
			return err
		}
		if err := r.q.DeleteOrphanNotifications(ctx, db); err != nil {
			return err
		}
		if err := r.q.DeleteExpiredNotificationDeliveries(ctx, db, &cutoff); err != nil {
			return err
		}
		if err := r.q.ClearExpiredNotificationFacts(ctx, db, sqlitegen.ClearExpiredNotificationFactsParams{
			UpdatedAt:   now,
			PaymentDate: &cutoff,
		}); err != nil {
			return err
		}
		reminderCutoff := now.Add(-reminderRetention)
		if err := r.q.DeleteExpiredReminderDeliveries(ctx, db, reminderCutoff); err != nil {
			return err
		}
		if err := r.q.DeleteExpiredReminders(ctx, db, reminderCutoff); err != nil {
			return err
		}
		return r.q.DeleteExpiredNotificationVerifications(ctx, db, now)
	})
}

// DeleteForUserWipe deletes the user's warnings and every warning about an
// account the user owns, whoever receives it.
func (r *Repo) DeleteForUserWipe(ctx context.Context, userID vo.Id) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		// Deliveries first, the dispatcher's lock order: the cascade from the
		// users or accounts row would lock the notification first and deadlock.
		if err := r.q.DeleteNotificationDeliveriesForUserWipe(ctx, r.db(ctx), userID.String()); err != nil {
			return err
		}
		return r.q.DeleteNotificationsForUserWipe(ctx, r.db(ctx), userID.String())
	})
}

func (r *Repo) ShareLockRecipient(ctx context.Context, userID vo.Id) (bool, error) {
	rows, err := r.q.ShareLockNotificationRecipient(ctx, r.db(ctx), userID.String())
	return len(rows) > 0, err
}

// ShareLockAccounts locks in id order, so every reconcile takes them alike.
func (r *Repo) ShareLockAccounts(ctx context.Context, ids []vo.Id) (map[string]bool, error) {
	sorted := make([]string, 0, len(ids))
	for _, id := range ids {
		sorted = append(sorted, id.String())
	}
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	present := make(map[string]bool, len(sorted))
	for _, id := range sorted {
		rows, err := r.q.ShareLockNotificationAccount(ctx, r.db(ctx), id)
		if err != nil {
			return nil, err
		}
		present[id] = len(rows) > 0
	}
	return present, nil
}

func (r *Repo) InsertDelivery(ctx context.Context, d model.Delivery) error {
	return r.q.InsertNotificationDelivery(ctx, r.db(ctx), sqlitegen.InsertNotificationDeliveryParams{
		NotificationID: d.NotificationID.String(),
		DestinationID:  d.DestinationID.String(),
		Provider:       d.Provider,
		Status:         string(d.Status),
		Attempts:       int16(d.Attempts),
		NextAttemptAt:  d.NextAttemptAt,
		ClaimID:        d.ClaimID,
		ClaimUntil:     d.ClaimUntil,
		ErrorKind:      d.ErrorKind,
		SentAt:         d.SentAt,
	})
}

func (r *Repo) ClaimDelivery(ctx context.Context, notificationID, destinationID vo.Id, claimID string, now, until time.Time) (bool, error) {
	affected, err := r.q.ClaimNotificationDelivery(ctx, r.db(ctx), sqlitegen.ClaimNotificationDeliveryParams{
		ClaimID:        claimID,
		ClaimUntil:     &until,
		NotificationID: notificationID.String(),
		DestinationID:  destinationID.String(),
		NextAttemptAt:  now,
	})
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

func (r *Repo) FinishDelivery(ctx context.Context, d model.Delivery) error {
	affected, err := r.q.FinishNotificationDelivery(ctx, r.db(ctx), sqlitegen.FinishNotificationDeliveryParams{
		Status:         string(d.Status),
		Attempts:       int16(d.Attempts),
		NextAttemptAt:  d.NextAttemptAt,
		ErrorKind:      d.ErrorKind,
		SentAt:         d.SentAt,
		NotificationID: d.NotificationID.String(),
		DestinationID:  d.DestinationID.String(),
		ClaimID:        d.ClaimID,
	})
	if err != nil {
		return err
	}
	if affected == 0 {
		return notification.ErrClaimLost
	}
	return nil
}

func (r *Repo) HoldDelivery(ctx context.Context, notificationID, destinationID vo.Id, now, until time.Time) error {
	return r.q.HoldNotificationDelivery(ctx, r.db(ctx), sqlitegen.HoldNotificationDeliveryParams{
		NextAttemptAt:   until,
		NotificationID:  notificationID.String(),
		DestinationID:   destinationID.String(),
		NextAttemptAt_2: now,
	})
}

func (r *Repo) DueDeliveries(ctx context.Context, provider string, now time.Time, limit int) ([]model.Delivery, error) {
	rows, err := r.q.ListDueNotificationDeliveries(ctx, r.db(ctx), sqlitegen.ListDueNotificationDeliveriesParams{
		Provider:      provider,
		NextAttemptAt: now,
		Limit:         int64(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]model.Delivery, 0, len(rows))
	for _, row := range rows {
		d, herr := hydrateDelivery(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, d)
	}
	return out, nil
}

func (r *Repo) ExpireClaims(ctx context.Context, now time.Time) error {
	return r.q.ExpireNotificationClaims(ctx, r.db(ctx), &now)
}

func (r *Repo) SkipPendingForDestination(ctx context.Context, destinationID vo.Id) error {
	return r.q.SkipPendingDeliveriesForDestination(ctx, r.db(ctx), destinationID.String())
}

// DeleteCandidate removes the row only while it is still a candidate.
func (r *Repo) DeleteCandidate(ctx context.Context, id vo.Id) error {
	_, err := r.q.DeleteNotificationCandidate(ctx, r.db(ctx), id.String())
	return err
}

func (r *Repo) UsersWithOpenLowBalance(ctx context.Context) ([]vo.Id, error) {
	raw, err := r.q.ListUserIDsWithOpenNotifications(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	return parseIds(raw)
}

func (r *Repo) Deliveries(ctx context.Context, notificationID vo.Id) ([]model.Delivery, error) {
	rows, err := r.q.ListNotificationDeliveries(ctx, r.db(ctx), notificationID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.Delivery, 0, len(rows))
	for _, row := range rows {
		d, herr := hydrateDelivery(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, d)
	}
	return out, nil
}

func (r *Repo) GetApp(ctx context.Context, userID, clientID vo.Id, key string) (*model.Notification, error) {
	row, err := r.q.GetAppNotification(ctx, r.db(ctx), sqlitegen.GetAppNotificationParams{
		UserID:            userID.String(),
		ClientID:          ptr(clientID.String()),
		AppNotificationID: &key,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Notification not found")
		}
		return nil, err
	}
	return hydrateNotification(row)
}

func (r *Repo) InsertApp(ctx context.Context, n *model.Notification) error {
	if n.Kind != model.NotificationKindApp || n.App == nil || n.ActivatedAt == nil {
		return notification.ErrNotApp
	}
	activated := second(*n.ActivatedAt)
	expires := second(n.App.ExpiresAt)
	return r.q.InsertAppNotification(ctx, r.db(ctx), sqlitegen.InsertAppNotificationParams{
		ID:                n.ID.String(),
		UserID:            n.UserID.String(),
		FirstSeenAt:       second(n.FirstSeenAt),
		ActivatedAt:       &activated,
		UpdatedAt:         second(n.UpdatedAt),
		ClientID:          ptr(n.App.ClientID.String()),
		ApprovalID:        ptr(n.App.ApprovalID.String()),
		AppNotificationID: ptr(n.App.Key),
		AppText:           ptr(n.App.Text),
		AppPath:           pathText(n.App.Path),
		ExpiresAt:         &expires,
	})
}

func (r *Repo) UpdateActiveApp(ctx context.Context, id vo.Id, text, path string, expiresAt, now time.Time) (int64, error) {
	expires := second(expiresAt)
	return r.q.UpdateActiveAppNotification(ctx, r.db(ctx), sqlitegen.UpdateActiveAppNotificationParams{
		AppText:   &text,
		AppPath:   pathText(path),
		ExpiresAt: &expires,
		UpdatedAt: second(now),
		ID:        id.String(),
	})
}

func (r *Repo) ListActiveAppIDs(ctx context.Context, userID, clientID vo.Id) ([]vo.Id, error) {
	raw, err := r.q.ListActiveAppNotificationIDs(ctx, r.db(ctx), sqlitegen.ListActiveAppNotificationIDsParams{
		UserID:   userID.String(),
		ClientID: ptr(clientID.String()),
	})
	if err != nil {
		return nil, err
	}
	return parseIds(raw)
}

func (r *Repo) DeleteApp(ctx context.Context, id vo.Id) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := r.q.DeleteAppDeliveriesOfNotification(ctx, r.db(ctx), id.String()); err != nil {
			return err
		}
		_, err := r.q.DeleteAppNotification(ctx, r.db(ctx), id.String())
		return err
	})
}

func (r *Repo) DeleteAppByClient(ctx context.Context, clientID vo.Id, userID *vo.Id) error {
	client := ptr(clientID.String())
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		if userID == nil {
			if err := r.q.DeleteAppDeliveriesByClient(ctx, db, client); err != nil {
				return err
			}
			_, err := r.q.DeleteAppNotificationsByClient(ctx, db, client)
			return err
		}
		if err := r.q.DeleteAppDeliveriesByClientUser(ctx, db, sqlitegen.DeleteAppDeliveriesByClientUserParams{ClientID: client, UserID: userID.String()}); err != nil {
			return err
		}
		_, err := r.q.DeleteAppNotificationsByClientUser(ctx, db, sqlitegen.DeleteAppNotificationsByClientUserParams{ClientID: client, UserID: userID.String()})
		return err
	})
}

func (r *Repo) DeleteAppByUser(ctx context.Context, userID vo.Id) error {
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := r.q.DeleteAppDeliveriesByUser(ctx, r.db(ctx), userID.String()); err != nil {
			return err
		}
		_, err := r.q.DeleteAppNotificationsByUser(ctx, r.db(ctx), userID.String())
		return err
	})
}

func (r *Repo) ListActiveApp(ctx context.Context, userID vo.Id, now time.Time) ([]model.Notification, error) {
	rows, err := r.q.ListAppNotificationsByUser(ctx, r.db(ctx), sqlitegen.ListAppNotificationsByUserParams{
		UserID:    userID.String(),
		ExpiresAt: &now,
	})
	if err != nil {
		return nil, err
	}
	out := make([]model.Notification, 0, len(rows))
	for _, row := range rows {
		n, herr := hydrateNotification(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, *n)
	}
	return out, nil
}

func (r *Repo) ListWaitingAppPairs(ctx context.Context, userID vo.Id, now time.Time) ([]model.AppNotificationPair, error) {
	rows, err := r.q.ListWaitingAppNotificationPairs(ctx, r.db(ctx), sqlitegen.ListWaitingAppNotificationPairsParams{
		UserID:    userID.String(),
		ExpiresAt: &now,
	})
	if err != nil {
		return nil, err
	}
	out := make([]model.AppNotificationPair, 0, len(rows))
	for _, row := range rows {
		if row.ClientID == nil || row.ApprovalID == nil {
			return nil, errors.New("app notification row without its app")
		}
		client, perr := vo.ParseId(*row.ClientID)
		if perr != nil {
			return nil, perr
		}
		approval, perr := vo.ParseId(*row.ApprovalID)
		if perr != nil {
			return nil, perr
		}
		out = append(out, model.AppNotificationPair{ClientID: client, ApprovalID: approval})
	}
	return out, nil
}

func (r *Repo) ListExpiredApp(ctx context.Context, now time.Time) ([]notification.ExpiredApp, error) {
	rows, err := r.q.ListExpiredAppNotifications(ctx, r.db(ctx), &now)
	if err != nil {
		return nil, err
	}
	out := make([]notification.ExpiredApp, 0, len(rows))
	for _, row := range rows {
		id, perr := vo.ParseId(row.ID)
		if perr != nil {
			return nil, perr
		}
		userID, perr := vo.ParseId(row.UserID)
		if perr != nil {
			return nil, perr
		}
		out = append(out, notification.ExpiredApp{ID: id, UserID: userID})
	}
	return out, nil
}

func (r *Repo) SkipPendingForApp(ctx context.Context, userID, clientID vo.Id) error {
	return r.q.SkipPendingDeliveriesForApp(ctx, r.db(ctx), sqlitegen.SkipPendingDeliveriesForAppParams{
		UserID:   userID.String(),
		ClientID: ptr(clientID.String()),
	})
}

func (r *Repo) DeleteExpiredAppOf(ctx context.Context, userID, clientID vo.Id, now time.Time) error {
	client := ptr(clientID.String())
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		db := r.db(ctx)
		if err := r.q.DeleteExpiredAppDeliveriesOf(ctx, db, sqlitegen.DeleteExpiredAppDeliveriesOfParams{UserID: userID.String(), ClientID: client, ExpiresAt: &now}); err != nil {
			return err
		}
		_, err := r.q.DeleteExpiredAppNotificationsOf(ctx, db, sqlitegen.DeleteExpiredAppNotificationsOfParams{UserID: userID.String(), ClientID: client, ExpiresAt: &now})
		return err
	})
}

// second keeps written times whole seconds: PostgreSQL's TIMESTAMP(0) would
// round a fraction, up half the time, where SQLite drops it.
func second(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

func pathText(path string) *string {
	if path == "" {
		return nil
	}
	return &path
}

// idPtr writes a zero id as NULL: a reminder has no account or payment.
func idPtr(id vo.Id) *string {
	if id.IsZero() {
		return nil
	}
	s := id.String()
	return &s
}

func kindPtr(k model.PaymentKind) *string {
	if k == "" {
		return nil
	}
	s := string(k)
	return &s
}

func parseOptionalId(s *string) (vo.Id, error) {
	if s == nil {
		return vo.Id{}, nil
	}
	return vo.ParseId(*s)
}

func decimalText(d *vo.DecimalNumber) *string {
	if d == nil {
		return nil
	}
	s := d.String()
	return &s
}

func decimalPtr(s *string) *vo.DecimalNumber {
	if s == nil {
		return nil
	}
	d := vo.NewDecimal(*s)
	return &d
}

func ptr(s string) *string { return &s }

func hydrateNotification(row sqlitegen.Notification) (*model.Notification, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	accountID, err := parseOptionalId(row.AccountID)
	if err != nil {
		return nil, err
	}
	paymentID, err := parseOptionalId(row.PaymentID)
	if err != nil {
		return nil, err
	}
	var paymentKind model.PaymentKind
	if row.PaymentKind != nil {
		paymentKind = model.PaymentKind(*row.PaymentKind)
	}
	n := &model.Notification{
		ID:          id,
		UserID:      userID,
		Kind:        model.NotificationKind(row.Kind),
		State:       model.NotificationState(row.State),
		AccountID:   accountID,
		PaymentKind: paymentKind,
		PaymentID:   paymentID,
		DueAtKey:    row.DueAtKey,
		PaymentDate: row.PaymentDate,
		Amount:      decimalPtr(row.Amount),
		Needed:      decimalPtr(row.Needed),
		FirstSeenAt: row.FirstSeenAt,
		ActivatedAt: row.ActivatedAt,
		ResolvedAt:  row.ResolvedAt,
		UpdatedAt:   row.UpdatedAt,
		ExpiresAt:   row.ExpiresAt,
	}
	if n.Kind == model.NotificationKindApp {
		return hydrateApp(n, row)
	}
	return n, nil
}

func hydrateApp(n *model.Notification, row sqlitegen.Notification) (*model.Notification, error) {
	if row.ClientID == nil || row.ApprovalID == nil || row.AppNotificationID == nil || row.AppText == nil || row.ExpiresAt == nil {
		return nil, errors.New("notification row without its app facts")
	}
	client, err := vo.ParseId(*row.ClientID)
	if err != nil {
		return nil, err
	}
	approval, err := vo.ParseId(*row.ApprovalID)
	if err != nil {
		return nil, err
	}
	n.App = &model.AppNotificationFacts{
		ClientID:   client,
		ApprovalID: approval,
		Key:        *row.AppNotificationID,
		Text:       *row.AppText,
		ExpiresAt:  *row.ExpiresAt,
	}
	if row.AppPath != nil {
		n.App.Path = *row.AppPath
	}
	return n, nil
}

func hydrateDelivery(row sqlitegen.NotificationDelivery) (model.Delivery, error) {
	nid, err := vo.ParseId(row.NotificationID)
	if err != nil {
		return model.Delivery{}, err
	}
	destinationID, err := vo.ParseId(row.DestinationID)
	if err != nil {
		return model.Delivery{}, err
	}
	return model.Delivery{
		NotificationID: nid,
		DestinationID:  destinationID,
		Provider:       row.Provider,
		Status:         model.DeliveryStatus(row.Status),
		Attempts:       int(row.Attempts),
		NextAttemptAt:  row.NextAttemptAt,
		ClaimID:        row.ClaimID,
		ClaimUntil:     row.ClaimUntil,
		ErrorKind:      row.ErrorKind,
		SentAt:         row.SentAt,
	}, nil
}

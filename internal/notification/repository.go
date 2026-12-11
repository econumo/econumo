package notification

import (
	"context"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

const LeaseDuration = 2 * time.Minute

// ErrNotLowBalance: Insert or Save was given an app row, which only the app
// methods write.
var ErrNotLowBalance = errors.New("notification is not a low balance warning")

// ErrNotApp: an app notification write was given a row of another kind.
var ErrNotApp = errors.New("notification is not an app notification")

type ExpiredApp struct{ ID, UserID vo.Id }

type Repository interface {
	// ListLowBalance lists the user's low-balance rows only, never a reminder.
	ListLowBalance(ctx context.Context, userID vo.Id, states ...model.NotificationState) ([]*model.Notification, error)
	Get(ctx context.Context, id vo.Id) (*model.Notification, error)
	Insert(ctx context.Context, n *model.Notification) error
	Save(ctx context.Context, n *model.Notification) error
	// DeleteCandidate removes the row only while it is still a candidate.
	DeleteCandidate(ctx context.Context, id vo.Id) error
	// UsersWithOpenLowBalance lists the users holding candidate or active low-balance rows.
	UsersWithOpenLowBalance(ctx context.Context) ([]vo.Id, error)
	LockRow(ctx context.Context, id vo.Id) error
	// Dismiss changes the state only, whatever the kind.
	Dismiss(ctx context.Context, id vo.Id, now time.Time) error
	// InsertReminder inserts a daily reminder unless the user already has one
	// for its DueAtKey day, whatever its state.
	InsertReminder(ctx context.Context, n *model.Notification) (inserted bool, err error)
	// HasReminder reports a reminder of any state for the local day (Y-m-d).
	HasReminder(ctx context.Context, userID vo.Id, date string) (bool, error)
	OpenReminders(ctx context.Context, userID vo.Id) ([]*model.Notification, error)
	UsersWithOpenReminders(ctx context.Context) ([]vo.Id, error)
	// ResolveReminderTx skips the row's pending deliveries, then resolves it
	// while it is active. It runs inside the caller's transaction, after the
	// caller took the user row lock; false means it was no longer active.
	ResolveReminderTx(ctx context.Context, id vo.Id, now time.Time) (bool, error)
	// ShareLockRecipient and ShareLockAccounts come first in a reconcile write,
	// before any notification row (FOR KEY SHARE on PostgreSQL, a plain read on
	// SQLite): a wipe holds those rows FOR UPDATE before it deletes warnings, so
	// the reconcile waits for it and then finds the rows gone. Both answer
	// which rows still exist.
	ShareLockRecipient(ctx context.Context, userID vo.Id) (bool, error)
	ShareLockAccounts(ctx context.Context, ids []vo.Id) (map[string]bool, error)
	Rekey(ctx context.Context, templateID vo.Id, dueAtKey string, txID vo.Id, now time.Time) error
	Purge(ctx context.Context, now time.Time) error
	InsertDelivery(ctx context.Context, d model.Delivery) error
	Deliveries(ctx context.Context, notificationID vo.Id) ([]model.Delivery, error)
	ClaimDelivery(ctx context.Context, notificationID, destinationID vo.Id, claimID string, now, until time.Time) (bool, error)
	FinishDelivery(ctx context.Context, d model.Delivery) error
	// HoldDelivery moves a still-due pending delivery to until and changes
	// nothing else on it.
	HoldDelivery(ctx context.Context, notificationID, destinationID vo.Id, now, until time.Time) error
	// DueDeliveries lists only the given provider's deliveries, so another
	// provider's rows never fill the batch.
	DueDeliveries(ctx context.Context, provider string, now time.Time, limit int) ([]model.Delivery, error)
	ExpireClaims(ctx context.Context, now time.Time) error
	SkipPendingForDestination(ctx context.Context, destinationID vo.Id) error

	// GetApp answers errs.NotFound when the user has no row of the app under key.
	GetApp(ctx context.Context, userID, clientID vo.Id, key string) (*model.Notification, error)
	// InsertApp stores n active; n.Kind is app and n.App is set.
	InsertApp(ctx context.Context, n *model.Notification) error
	// UpdateActiveApp rewrites only an active row and answers how many it changed.
	UpdateActiveApp(ctx context.Context, id vo.Id, text, path string, expiresAt, now time.Time) (int64, error)
	// ListActiveAppIDs is oldest first, by (first_seen_at, id).
	ListActiveAppIDs(ctx context.Context, userID, clientID vo.Id) ([]vo.Id, error)
	// DeleteApp deletes the deliveries of id, then the row if it is an app
	// notification: id must be one.
	DeleteApp(ctx context.Context, id vo.Id) error
	// DeleteAppByClient deletes the deliveries, then the rows, of the app for
	// every user, or for userID alone when it is set.
	DeleteAppByClient(ctx context.Context, clientID vo.Id, userID *vo.Id) error
	DeleteAppByUser(ctx context.Context, userID vo.Id) error
	// ListActiveApp lists the unexpired active rows, newest activation first, then id.
	ListActiveApp(ctx context.Context, userID vo.Id, now time.Time) ([]model.Notification, error)
	ListWaitingAppPairs(ctx context.Context, userID vo.Id, now time.Time) ([]model.AppNotificationPair, error)
	// ListExpiredApp lists at most 100 expired rows of every state, by (expires_at, id).
	ListExpiredApp(ctx context.Context, now time.Time) ([]ExpiredApp, error)
	SkipPendingForApp(ctx context.Context, userID, clientID vo.Id) error
	// DeleteExpiredAppOf deletes the deliveries, then the rows of every state,
	// of the user's app rows with expires_at <= now.
	DeleteExpiredAppOf(ctx context.Context, userID, clientID vo.Id, now time.Time) error
}

// DestinationRepository stores verified destinations, the verifications that
// lead to them and each sender instance's update cursor. Every method that
// removes a destination first skips its pending deliveries.
type DestinationRepository interface {
	Destinations(ctx context.Context, userID vo.Id, provider string) ([]model.Destination, error)
	// DestinationRefs lists the user's destinations of the providers without
	// decoding their data, so an unreadable row never fails a promotion.
	DestinationRefs(ctx context.Context, userID vo.Id, providers []string) ([]DestinationRef, error)
	// Destination answers nil when the id is gone.
	Destination(ctx context.Context, id vo.Id) (*model.Destination, error)
	DestinationByAddress(ctx context.Context, provider, senderInstanceID, address string) (*model.Destination, error)
	// ConnectDestination removes the displaced destinations and every
	// destination of the same provider and address (whatever its sender
	// instance or user), then inserts d, all in one transaction.
	ConnectDestination(ctx context.Context, d model.Destination, displaced []vo.Id) error
	RemoveDestination(ctx context.Context, id vo.Id) error
	// PushDestinationByAddress answers the web push destination of the
	// endpoint under any sender instance, nil when there is none.
	PushDestinationByAddress(ctx context.Context, address string) (*model.Destination, error)
	// InsertDestinationIfAbsent inserts d unless its provider and address
	// already belong to a destination; inserted is false then.
	InsertDestinationIfAbsent(ctx context.Context, d model.Destination) (inserted bool, err error)
	// RemoveDestinationOfUser removes the destination only while it is the
	// user's and of the provider; any other id touches nothing.
	RemoveDestinationOfUser(ctx context.Context, userID vo.Id, provider string, id vo.Id) error
	RemoveDestinationsOfUser(ctx context.Context, userID vo.Id, provider string) error
	CountDestinations(ctx context.Context, userID vo.Id, provider string) (int, error)
	// OldestDestinations lists up to n of the user's destinations of the
	// provider, least recently connected first, leaving out except.
	OldestDestinations(ctx context.Context, userID vo.Id, provider string, except vo.Id, n int) ([]vo.Id, error)
	// UpdateDestinationData rewrites the data (and, with a label, the display
	// name) of the destination from fn's answer to the stored row, as a
	// compare-and-set retried a few times against a newer value. fn gets a
	// zero value and corrupt=true for data that does not decode; write=false
	// writes nothing. updated is false when the row is gone or nothing was
	// written.
	UpdateDestinationData(ctx context.Context, id vo.Id, fn func(d model.DestinationData, corrupt bool) (next model.DestinationData, label *string, write bool)) (updated bool, err error)
	// ListDestinationsByProvider lists every user's destinations of the
	// provider with their data as stored; a web push row whose data does not
	// decode is listed Corrupt.
	ListDestinationsByProvider(ctx context.Context, provider string) ([]StoredDestination, error)
	// StoredDestination answers nil when the id is gone.
	StoredDestination(ctx context.Context, id vo.Id) (*StoredDestination, error)
	// DeleteDestinationIfData skips the destination's pending deliveries and
	// deletes it only while its data is still rawData; otherwise both are
	// rolled back and deleted is false.
	DeleteDestinationIfData(ctx context.Context, id vo.Id, rawData string) (deleted bool, err error)
	// PutVerification replaces the user's verification of the same provider
	// and stage only.
	PutVerification(ctx context.Context, v model.Verification) error
	Verification(ctx context.Context, userID vo.Id, provider string, stage model.VerificationStage) (*model.Verification, error)
	ConsumeToken(ctx context.Context, provider, secretHash string, now time.Time) (userID vo.Id, generation int64, ok bool, err error)
	DeleteVerification(ctx context.Context, v model.Verification) error
	BumpChallengeAttempts(ctx context.Context, v model.Verification) (int, error)
	DeleteChallengesForAddress(ctx context.Context, provider, senderInstanceID, address string) error
	Cursor(ctx context.Context, provider, senderInstanceID string) (offset int64, updatedAt time.Time, err error)
	SetCursor(ctx context.Context, provider, senderInstanceID string, offset int64, now time.Time) error
	ClearCursor(ctx context.Context, provider, senderInstanceID string) error
	// RevokeUser skips the pending deliveries of all the user's destinations
	// and deletes those destinations and every verification of the user.
	RevokeUser(ctx context.Context, userID vo.Id) error
}

// StoredDestination carries the data column as stored, for a delete
// conditioned on it.
type StoredDestination struct {
	model.Destination
	RawData string
}

type DestinationRef struct {
	ID       vo.Id
	Provider string
}

type Lease interface {
	Acquire(ctx context.Context, owner string, now time.Time) (generation int64, ok bool, err error)
	Renew(ctx context.Context, owner string, generation int64, now time.Time) (bool, error)
	// Release expires the lease at once if owner still holds this generation.
	Release(ctx context.Context, owner string, generation int64) error
	// Fence runs inside the caller's write transaction and holds the lease row
	// until COMMIT, so a takeover cannot land between the check and the writes.
	Fence(ctx context.Context, owner string, generation int64, now time.Time) error
}

// LeaseHold is the lease this process holds: Fence checks it inside a write
// transaction, Generation tells outcomes produced under it from older ones.
type LeaseHold struct {
	Generation int64
	Fence      func(context.Context) error
}

var ErrLeaseLost = errors.New("notification worker lease lost")

// ErrClaimLost: the delivery was re-claimed after this claim expired, so this
// sender's outcome is not recorded.
var ErrClaimLost = errors.New("notification delivery claim lost")

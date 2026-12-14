package notification

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/moneyfmt"
	"github.com/econumo/econumo/internal/shared/vo"
)

type UserFacts interface {
	NotifySettings(ctx context.Context, userID vo.Id) (model.NotifySettings, error)
	// UpdateNotifySettings takes the user row lock, reads the stored settings,
	// lets apply derive the new ones and writes them. It must run inside the
	// caller's transaction.
	UpdateNotifySettings(ctx context.Context, userID vo.Id, apply func(model.NotifySettings) model.NotifySettings) (before, after model.NotifySettings, err error)
	// Location is the stored timezone, UTC when none is stored.
	Location(ctx context.Context, userID vo.Id) (*time.Location, error)
	Language(ctx context.Context, userID vo.Id) (string, error)
	// NumberFormat is the stored recipe; ok is false when none is stored.
	NumberFormat(ctx context.Context, userID vo.Id) (r moneyfmt.Recipe, ok bool, err error)
	LockRow(ctx context.Context, userID vo.Id) error
	Generation(ctx context.Context, userID vo.Id) (int64, error)
	IsActive(ctx context.Context, userID vo.Id) (bool, error)
	PresenterIsLiveSession(ctx context.Context, userID, tokenID vo.Id) (bool, error)
	// UsersToReconcile lists the active users who can write to a non-deleted
	// account (owner, or an accepted admin/user grant) and have not turned
	// low balance warnings off.
	UsersToReconcile(ctx context.Context) ([]vo.Id, error)
	// WriteAccess: the user is active and holds full access at now.
	WriteAccess(ctx context.Context, userID vo.Id, now time.Time) (bool, error)
	// HasWritableAccount: the user owns a live account or holds an accepted
	// admin or user grant on one.
	HasWritableAccount(ctx context.Context, userID vo.Id) (bool, error)
	// ReminderCandidates lists the active users who opted in to the daily
	// reminder.
	ReminderCandidates(ctx context.Context) ([]model.ReminderCandidate, error)
}

type AccountFacts interface {
	// WatchedAccounts lists the non-deleted accounts the user can write to
	// (owner, or an accepted admin/user grant) outside their hidden folders.
	WatchedAccounts(ctx context.Context, userID vo.Id) ([]WatchedAccount, error)
	OpeningBalance(ctx context.Context, accountID vo.Id, before time.Time) (vo.DecimalNumber, error)
	AccountName(ctx context.Context, viewerID, accountID vo.Id) (name string, visible bool, err error)
	Currency(ctx context.Context, accountID vo.Id) (CurrencyInfo, error)
}

type CurrencyInfo struct {
	Code, Symbol   string
	FractionDigits int
}

type WatchedAccount struct {
	ID            vo.Id
	Name          string
	CurrencyID    vo.Id
	Kind          model.AccountKind
	NegativeLimit *vo.DecimalNumber
}

type NameKind string

const (
	NameKindPayment  NameKind = "payment"
	NameKindTransfer NameKind = "transfer"
)

// PaymentLabel names a payment the way the Inbox does. A payment is named by
// its payee, else category, else description (Name may be empty). A transfer
// carries its recipient account's name when the viewer sees that account,
// else a nil Name ("Transfer"). Names are cut to 64 runes plus an ellipsis.
type PaymentLabel struct {
	Kind NameKind
	Name *string
}

type TransactionFacts interface {
	InWindow(ctx context.Context, accountID vo.Id, from, until time.Time) ([]RealTx, error)
	PaymentName(ctx context.Context, viewerID, txID vo.Id) (PaymentLabel, error)
	// LoggedBetween reports whether a row was created in [from, until) (UTC
	// bounds) that the user wrote or that sits on either side of an account
	// the user owns.
	LoggedBetween(ctx context.Context, userID vo.Id, from, until time.Time) (bool, error)
}

type RecurringFacts interface {
	// OutgoingTemplates lists the active templates taking money from the
	// account, whoever owns them.
	OutgoingTemplates(ctx context.Context, accountID vo.Id) ([]*model.RecurringTransaction, error)
	TemplateName(ctx context.Context, viewerID, templateID vo.Id) (PaymentLabel, error)
}

// AttemptLimiter caps the test sends per user. A nil limiter disables the cap
// (tests).
type AttemptLimiter interface {
	Allow(ctx context.Context, scope, key string) error
	Reserve(scope, key string) error
}

// AppFacts is what authserver knows about an app's right to notify.
type AppFacts interface {
	// LockForNotify runs in the caller's transaction with the user's row
	// already locked. It takes the client share lock and re-checks the
	// presenting token, the app and the install.
	LockForNotify(ctx context.Context, userID, clientID, tokenID vo.Id) (model.AppNotifyAccess, error)
	// LockForDismiss takes the client share lock alone; errs.NotFound when the client is gone.
	LockForDismiss(ctx context.Context, userID, clientID vo.Id) error
	// NotifyEligibility takes no lock.
	NotifyEligibility(ctx context.Context, userID, clientID vo.Id, lang string) (model.AppNotifyEligibility, error)
	// NotifyingApps lists the user's apps that may notify right now (approved,
	// the stored snapshot has notifications, not inert); empty while apps are off.
	NotifyingApps(ctx context.Context, userID vo.Id, lang string) ([]model.AppNotifyFacts, error)
}

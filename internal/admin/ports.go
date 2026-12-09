// Package admin serves the private listener the payment portal talks to. It
// never imports another feature: the user and connection capabilities it needs
// are declared here and wired by internal/server.
package admin

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// UserRecord is the neutral shape this package works in — raw columns, not yet
// collapsed against a clock, so the effective level is derived in exactly one
// place (Service.view).
type UserRecord struct {
	ID            string
	Name          string
	Email         string
	Avatar        string
	AccessLevel   model.AccessLevel
	AccessUntil   *time.Time
	Affiliate     string
	AffiliateCode string
}

type UserLookup interface {
	GetUser(ctx context.Context, id vo.Id) (UserRecord, error)
	// SetAccess returns the record as written, so the caller's response cannot
	// diverge from the write under a concurrent update.
	SetAccess(ctx context.Context, id vo.Id, level model.AccessLevel, until *time.Time) (UserRecord, error)
}

// AffiliateLister reads referral attributions for the billing poller.
type AffiliateLister interface {
	ListAffiliateUsers(ctx context.Context, program string, since time.Time, afterUserID string, limit int) ([]model.AdminAffiliateUser, error)
}

// DeletedUserLister reads the users_audit rows the billing poller pages through.
type DeletedUserLister interface {
	ListByEvent(ctx context.Context, event string, since time.Time, afterID string, limit int) ([]model.UserAuditEvent, error)
}

// DeletionStateReader returns *errs.NotFoundError once the user row is gone.
type DeletionStateReader interface {
	GetState(ctx context.Context, userID vo.Id) (model.DeletionState, error)
}

// MarketingLister pages through every user, ordered by id, for the marketing
// contacts sync.
type MarketingLister interface {
	ListMarketingUsers(ctx context.Context, afterUserID string, limit int) ([]model.AdminMarketingUserRecord, error)
}

type ConnectionLookup interface {
	ConnectedUserIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
}

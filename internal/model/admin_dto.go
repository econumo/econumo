// This file holds the admin listener's request/result DTOs. The listener is
// private, unversioned, and single-consumer (the payment portal), so these are
// not part of the frozen public wire contract.
package model

import (
	"time"

	"github.com/econumo/econumo/internal/shared/errs"
)

// AdminSetAccessRequest addresses a user by id only: every purchase originates
// from a handoff link, so the portal holds the id before checkout. Until is a
// pointer so an explicit JSON null is distinguishable from an absent field;
// both mean "no expiry".
type AdminSetAccessRequest struct {
	UserId string  `json:"userId"`
	Level  string  `json:"level"`
	Until  *string `json:"until"`
}

// Validate checks presence only. Format checks on level and until live in
// admin.SetAccess, which needs the parsed values anyway — a single parse site
// keeps validation and use from drifting apart.
func (r AdminSetAccessRequest) Validate() error {
	if r.UserId == "" {
		return errs.NewValidation("Form validation error",
			errs.FieldError{Key: "userId", Message: "This value should not be blank."})
	}
	return nil
}

// AdminUserView carries the stored access columns AND the effective level. The
// portal needs the raw level to tell a LAPSED user (offer a purchase) from a
// MANUALLY RESTRICTED one (do not), and the effective level to answer "can this
// person write right now" without re-implementing the collapse rule.
type AdminUserView struct {
	Id                   string `json:"id"`
	Name                 string `json:"name"`
	Email                string `json:"email"`
	Avatar               string `json:"avatar"`
	AccessLevel          string `json:"accessLevel"`
	AccessUntil          string `json:"accessUntil"`
	EffectiveAccessLevel string `json:"effectiveAccessLevel"`
	Affiliate            string `json:"affiliate"`
	AffiliateCode        string `json:"affiliateCode"`
	// DeletionMarkedAt is "" for an unmarked user; DeletionReason is then "" too.
	DeletionMarkedAt string `json:"deletionMarkedAt"`
	DeletionReason   string `json:"deletionReason"`
}

type AdminUserContextResult struct {
	User        AdminUserView   `json:"user"`
	Connections []AdminUserView `json:"connections"`
}

// AdminAffiliateUser is one referred user; CreatedAt is when the attribution
// was recorded (the signup), in the frozen datetime layout.
type AdminAffiliateUser struct {
	UserId        string `json:"userId"`
	Affiliate     string `json:"affiliate"`
	AffiliateCode string `json:"affiliateCode"`
	CreatedAt     string `json:"createdAt"`
}

// AdminDeletedUser is one wiped user: Id is the users_audit row id (the
// poller's cursor), DeletedAt the wipe time in the frozen datetime layout.
type AdminDeletedUser struct {
	Id             string `json:"id"`
	UserId         string `json:"userId"`
	DeletedAt      string `json:"deletedAt"`
	Reason         string `json:"reason"`
	LifetimeAccess bool   `json:"lifetimeAccess"`
}

// AdminMarketingUserRecord is a users row as stored, before the access level is
// collapsed against a clock. LastActiveAt is users.last_active_at, else the
// newest session's last use.
type AdminMarketingUserRecord struct {
	ID            string
	Email         string
	Name          string
	Language      string
	IsActive      bool
	EmailVerified bool
	AccessLevel   AccessLevel
	AccessUntil   *time.Time
	CreatedAt     time.Time
	LastActiveAt  *time.Time
	Onboarding    string
}

// AdminMarketingUser is one contact for the marketing sync. AccessLevel is the
// EFFECTIVE level; Onboarding is "completed", "in_progress", or "" for an
// account that predates onboarding.
type AdminMarketingUser struct {
	UserId        string `json:"userId"`
	Email         string `json:"email"`
	Name          string `json:"name"`
	Language      string `json:"language"`
	IsActive      int    `json:"isActive"`
	EmailVerified int    `json:"emailVerified"`
	AccessLevel   string `json:"accessLevel"`
	AccessUntil   string `json:"accessUntil"`
	CreatedAt     string `json:"createdAt"`
	LastActiveAt  string `json:"lastActiveAt"`
	Onboarding    string `json:"onboarding"`
}

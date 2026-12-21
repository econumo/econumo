// Ports: the consumer-side interfaces this feature declares for capabilities
// other features provide. Implementations are wired in internal/server —
// features never import each other (enforced by internal/test/archtest).
package user

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

// CurrencyLookup resolves a currency code to its currency-id (the synthetic
// currency_id option in CurrentUserResult). DefaultCode returns the fallback
// used when the user's code can't be resolved.
type CurrencyLookup interface {
	// GetIDByCode returns the currency uuid for the given code (global
	// first, then the user's own custom), or an error if not found. The service falls back
	// to DefaultCode on error.
	GetIDByCode(ctx context.Context, userID, code string) (string, error)
	// DefaultCode returns the fallback currency code (USD).
	DefaultCode() string
	// EnsureUsable confirms the user may pick the currency: a global, or their own live custom.
	EnsureUsable(ctx context.Context, userID, currencyID string) error
	// CodeByID maps a stored currency id back to its code (the options wire
	// is frozen to show codes). Missing ids error; callers apply the fallback.
	CodeByID(ctx context.Context, id string) (string, error)
}

// UserConnector creates the symmetric connection between two users, idempotent.
type UserConnector interface {
	ConnectUsers(ctx context.Context, a, b vo.Id) error
}

// BudgetAccess is the minimal budget lookup the update-budget use case needs:
// confirm the caller may use a budget before setting it as their default. Access
// means the caller owns the budget OR holds an accepted share on it; anything
// else (including a nonexistent budget) maps to the "Plan not found" validation
// error, so a foreign budget id cannot be stashed as a user's default. The full
// budget module owns the table; this is the read-only port the user service
// depends on.
type BudgetAccess interface {
	// HasAccess reports whether the user owns or has an accepted share on the
	// budget.
	HasAccess(ctx context.Context, userID vo.Id, budgetID string) (bool, error)
}

// AvatarPicker supplies the avatar value for newly created users. Production
// wiring picks randomly (RandomAvatarPicker); test harnesses pin a fixed value
// (FixedAvatarPicker) so golden responses stay deterministic.
type AvatarPicker interface {
	Pick() string
}

// AttemptLimiter is the brute-force-protection seam for the public auth use
// cases. Keys are the submitted username/email through model.NormalizeEmail; scopes are
// the RateScope* constants. A nil limiter disables protection (CLI, tests).
type AttemptLimiter interface {
	// Allow reports whether another attempt may proceed; over-limit yields an
	// *errs.TooManyRequestsError (HTTP 429).
	Allow(ctx context.Context, scope, key string) error
	// Reserve checks the limit and counts the attempt in one step, without the IP
	// cap, so that attempts arriving together see each other.
	Reserve(scope, key string) error
	// Release gives back an attempt Reserve counted that was not a failure.
	Release(scope, key string)
	// Clear wipes the key's failure counter after a successful attempt.
	Clear(scope, key string)
	// Mark records an event timestamp for the key with no cap check, for scopes
	// used as a per-key clock rather than a limit.
	Mark(scope, key string)
	// LastAttempt reports when the key last recorded an attempt, and whether
	// any is on record. It answers identically for existing and unknown keys,
	// which is what lets a cooldown be reported without leaking existence.
	LastAttempt(scope, key string) (time.Time, bool)
}

// Rate-limit scopes; the same strings key the limiter config in internal/server.
const (
	RateScopeLogin        = "login"
	RateScopeReset        = "reset"
	RateScopeRemind       = "remind"
	RateScopeRegister     = "register"
	RateScopeVerifyEmail  = "verify-email"
	RateScopeConfirmEmail = "confirm-email"
	// RateScopeOpenProfile counts wrong passwords per desktop profile id. Every
	// desktop caller is loopback, so neither the client IP nor an email ceiling
	// would separate anyone.
	RateScopeOpenProfile = "open-profile"
	// RateScopeVerifySent is a timestamp channel, not a cap: it records when a
	// verification code was last EMAILED for a username, so the resend cooldown
	// can be reported identically for real and unknown usernames. It carries no
	// configured limit, so it never rejects anything itself.
	RateScopeVerifySent = "verify-email-sent"

	// EmailCeilingScopeSuffix names the per-address ceiling of an email-keyed
	// scope (see reserveEmailAttempt): RateScopeLogin+EmailCeilingScopeSuffix.
	EmailCeilingScopeSuffix = "-email-ceiling"
	// UnknownEmailCeilingScopeSuffix is the same ceiling for addresses with no
	// account, kept apart so invented ones cannot crowd out the real ones.
	UnknownEmailCeilingScopeSuffix = "-unknown-email-ceiling"

	RateScopeRequestEmailChange = "request-email-change"
	RateScopeConfirmEmailChange = "confirm-email-change"
	// RateScopeEmailChangeSent is a timestamp channel (like RateScopeVerifySent),
	// not a cap: it records the last change-email code send per user for the
	// resend cooldown. It carries no configured limit.
	RateScopeEmailChangeSent = "email-change-sent"

	RateScopeRequestUserDeletion = "request-user-deletion"
	RateScopeConfirmUserDeletion = "confirm-user-deletion"
	// RateScopeScheduleUserDeletion carries only the per-IP cap, which is per
	// endpoint; its wrong codes count under RateScopeConfirmUserDeletion.
	RateScopeScheduleUserDeletion = "schedule-user-deletion"
)

// OAuthReclaimer is the oauth feature's side of an account reclaim. Completing
// a password reset proves control of the mailbox, so it must also take away
// every way in that never proved it: otherwise someone who registered the
// address before its owner keeps their own linked provider account — or simply
// holds an unredeemed sign-in code minted moments earlier — and walks back in
// after the reclaim. The operator's user:change-password reclaims the same way.
// nil disables the step (tests).
type OAuthReclaimer interface {
	// ReclaimAccount removes the identities whose provider does NOT vouch for
	// provenEmail plus every pending grant of the user (unredeemed handoffs and
	// in-flight link requests), reporting the two counts. An identity claiming
	// that same address survives: only the mailbox owner could have obtained one.
	ReclaimAccount(ctx context.Context, userID vo.Id, provenEmail string) (identities, grants int64, err error)
}

// MCPGrantRevoker is the MCP OAuth server's side of an account reclaim or
// deactivation: it ends every authorization grant the user gave an MCP client
// (grant rows and their refresh tokens), reporting how many it revoked. The
// grants' access tokens are revoked by the user feature itself. nil disables
// the step (builds without the OAuth server, tests).
type MCPGrantRevoker interface {
	RevokeAllForUser(ctx context.Context, userID vo.Id) (int64, error)
}

// NotificationChannels is the notification feature's side of an account
// reclaim or deactivation: it drops the user's Telegram link, link codes and
// pending pairings and skips their unsent deliveries, in the caller's
// transaction, so no warning reaches a chat the new owner never confirmed.
// nil disables the step (tests).
type NotificationChannels interface {
	RevokeAllForUser(ctx context.Context, userID vo.Id) error
}

// IdentityEmailLister is the oauth feature's list of addresses the user's
// linked providers vouched for. The change-email NOTICE is copied to them so a
// change requested without the owner's knowledge is noticeable even when their
// primary mailbox is not the one they read; the change-email CODE is not, since
// it exists to prove control of the proposed new address. nil disables the copy
// (CLI, tests).
type IdentityEmailLister interface {
	ListEmails(ctx context.Context, userID vo.Id) ([]string, error)
}

// AISuggestionClearer is the imports feature's removal of the user's open AI
// import suggestions, called when they turn AI off. nil disables it (CLI, tests).
type AISuggestionClearer interface {
	ClearSuggestions(ctx context.Context, userID vo.Id) error
}

// LogoutURLBuilder is the oauth feature's end-session capability, consumed by
// Logout for sessions minted through the custom OIDC slot. nil disables it.
type LogoutURLBuilder interface {
	// EndSessionURL returns the IdP end-session URL for a session minted through
	// provider with the given ID token, or "" when the provider supports none.
	EndSessionURL(ctx context.Context, provider, idToken string) (string, error)
}

// DataWiper is everything a wipe does outside the user feature.
type DataWiper interface {
	// LockBudgets locks, in id order, every budget the wipe will touch. First in the transaction.
	LockBudgets(ctx context.Context, userID vo.Id) error
	// Erase runs after the user row is locked and leaves only the users row to delete.
	Erase(ctx context.Context, userID vo.Id) error
}

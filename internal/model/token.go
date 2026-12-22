package model

import (
	"time"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Access-token kinds: a login session (sliding expiry), a personal access
// token (fixed or no expiry, created explicitly by the user for integrations),
// or an OAuth access token issued to an MCP client (short-lived, tied to a grant).
const (
	TokenKindSession  = "session"
	TokenKindPersonal = "personal"
	TokenKindOAuth    = "oauth"
)

// TokenScope narrows what a bearer token may call. Sessions and ordinary PATs
// are full; an ingest PAT exists so a phone Shortcut can hold a credential that
// can push transactions and do nothing else. An mcp token is issued by the
// OAuth server for the /mcp resource only. A read token is issued by the
// redirect consent flow; an app token to an embedded app, reaching what its
// grant's current approval grants. An app_mcp token is for an app's own MCP
// server and reaches nothing in Econumo.
type TokenScope string

const (
	TokenScopeFull   TokenScope = "full"
	TokenScopeIngest TokenScope = "ingest"
	TokenScopeMCP    TokenScope = "mcp"
	TokenScopeRead   TokenScope = "read"
	TokenScopeApp    TokenScope = "app"
	TokenScopeAppMCP TokenScope = "app_mcp"
)

// ParseTokenScope fails closed: anything but the two user-selectable values is
// an error, so the mcp scope can never be minted through a user-supplied field.
func ParseTokenScope(s string) (TokenScope, error) {
	switch TokenScope(s) {
	case TokenScopeFull, TokenScopeIngest:
		return TokenScope(s), nil
	}
	return "", errs.NewValidation("Validation failed", errs.FieldError{
		Key: "scope", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice,
	})
}

// Principal is what a bearer token resolves to: who is calling, through which
// token row, with what access level and scope.
type Principal struct {
	UserID  vo.Id
	TokenID vo.Id
	Level   AccessLevel
	Scope   TokenScope
	GrantID *vo.Id
	// ClientID and AppOrigin are resolved by the server's authenticator
	// decorator; AppOrigin is "" when the client is not embeddable.
	ClientID  *vo.Id
	AppOrigin string
	// AppName is the grant's app name for the audit log (model.AuditAppName).
	AppName string
	// TokenKind is the row's kind; TokenName is a personal token's label ("" for
	// any other kind), the name its requests carry in the audit log.
	TokenKind string
	TokenName string
	// Permissions is what an admitted app token's approval grants; "" for
	// every other token.
	Permissions PermissionSet
}

// AccessToken is one opaque bearer credential. Only the sha256 hash of the
// token string is stored; the raw token exists client-side only.
type AccessToken struct {
	ID         vo.Id
	UserID     vo.Id
	Kind       string
	TokenHash  string
	Scope      TokenScope
	Name       *string // PAT only: the user-given label
	UserAgent  *string // session only: User-Agent captured at login
	CreatedAt  time.Time
	LastUsedAt time.Time
	ExpiresAt  *time.Time // nil = never expires (PAT); sessions always have one
	RevokedAt  *time.Time
	// Provider is the OAuth provider id a session was minted through ("" or nil
	// for password logins); IDToken is kept only for the custom OIDC slot so
	// logout can send id_token_hint. Both nil for PATs.
	Provider *string
	IDToken  *string
	// GrantID links an oauth token to the grant it was issued under, so revoking
	// the grant revokes its access tokens.
	GrantID *vo.Id
}

func (t *AccessToken) IsLive(now time.Time) bool {
	if t.RevokedAt != nil {
		return false
	}
	return t.ExpiresAt == nil || t.ExpiresAt.After(now)
}

// TouchInterval throttles last-used persistence of tokens and grants so
// single-writer SQLite stays off the hot path ("last active" is accurate to
// ±5 minutes).
const TouchInterval = 5 * time.Minute

// NeedsTouch reports whether the last-used stamp is stale enough to persist —
// the write-throttle that keeps single-writer SQLite off the hot path.
func (t *AccessToken) NeedsTouch(now time.Time, interval time.Duration) bool {
	return now.Sub(t.LastUsedAt) >= interval
}

// Touch advances the last-used stamp; sessions also slide their expiry window
// (a PAT's expiry is a promise made at creation and never moves).
func (t *AccessToken) Touch(now time.Time, sessionTTL time.Duration) {
	t.LastUsedAt = now
	if t.Kind == TokenKindSession {
		exp := now.Add(sessionTTL)
		t.ExpiresAt = &exp
	}
}

// IsDead reports whether the row has been expired/revoked for longer than the
// retention window and can be purged.
func (t *AccessToken) IsDead(now time.Time, retention time.Duration) bool {
	if t.RevokedAt != nil && now.Sub(*t.RevokedAt) > retention {
		return true
	}
	if t.ExpiresAt != nil && now.Sub(*t.ExpiresAt) > retention {
		return true
	}
	return false
}

// OAuthTokenInfo is a live OAuth access token, as an introspection reads it.
type OAuthTokenInfo struct {
	TokenID, UserID, GrantID vo.Id
	Scope                    TokenScope
	LastUsedAt, ExpiresAt    time.Time
}

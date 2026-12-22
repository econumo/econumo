package model

import (
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

type OAuthClient struct {
	ID           vo.Id
	Name         string
	RedirectURIs []string
	SecretHash   *string
	CreatedAt    time.Time
	LastUsedAt   *time.Time
	OwnerUserID  *vo.Id
	IsGlobal     bool
	App          *OAuthClientApp // nil = not embeddable
}

// OAuthApp is a client with its live grants, for the operator commands.
type OAuthApp struct {
	Client OAuthClient
	Grants []OAuthGrant
}

type OAuthAuthorizationCode struct {
	CodeHash              string
	ClientID, UserID      vo.Id
	RedirectURI           string
	CodeChallenge         string
	Resource              string
	CredentialsGeneration int64
	CreatedAt, ExpiresAt  time.Time
	Scope                 TokenScope
	// ApprovalID is the app approval the code was issued under; the exchange
	// refuses it once that approval is no longer current.
	ApprovalID *vo.Id
	// ResourceClientID is the app whose MCP server the code is for, and
	// ResourceApprovalID the user's approval of that app at consent. Both are
	// set exactly when Scope is TokenScopeAppMCP.
	ResourceClientID, ResourceApprovalID *vo.Id
}

// OAuthGrant is one user approval of one client; it holds the rotating refresh
// token. PrevRefreshTokenHash/RotatedAt remember the token rotated away from so
// a duplicate refresh inside the grace window is told apart from a replay.
type OAuthGrant struct {
	ID, UserID, ClientID  vo.Id
	RefreshTokenHash      string
	PrevRefreshTokenHash  *string
	RotatedAt             *time.Time
	CreatedAt, LastUsedAt time.Time
	ExpiresAt             time.Time
	RevokedAt             *time.Time
	Scope                 TokenScope
	// ApprovalID is the app approval the grant was issued under, set exactly
	// when Scope is TokenScopeApp; its tokens reach nothing once the install's
	// approval id differs.
	ApprovalID *vo.Id
	// Resource is the address of the app's MCP server the grant is for, ""
	// for Econumo's own /mcp.
	Resource string
	// ResourceClientID is that app and ResourceApprovalID the user's approval
	// of it at consent. Both are set exactly when Scope is TokenScopeAppMCP.
	ResourceClientID, ResourceApprovalID *vo.Id
}

func (g *OAuthGrant) IsLive(now time.Time) bool { return g.RevokedAt == nil && g.ExpiresAt.After(now) }

// IsFor reports whether the grant is an assistant's for the app's MCP server.
func (g *OAuthGrant) IsFor(appID vo.Id) bool {
	return g.ResourceClientID != nil && g.ResourceClientID.Equal(appID)
}

// ConnectedGrant is a grant joined with its client, for the Settings list.
type ConnectedGrant struct {
	Grant              OAuthGrant
	ClientName         string
	RedirectURIs       []string
	ClientIsGlobal     bool
	ClientIsEmbeddable bool
	// ResourceName is the name of the app the grant is for, "" for Econumo itself.
	ResourceName string
}

package authserver

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Credentials is the slice of the user feature the authorization server
// needs; internal/server wires *user.Service in.
type Credentials interface {
	LockForOAuth(ctx context.Context, userID vo.Id) (int64, error)
	IsTokenLive(ctx context.Context, userID, tokenID vo.Id) (bool, error)
	// IsLiveSession is false for a personal or OAuth token, unlike IsTokenLive.
	IsLiveSession(ctx context.Context, userID, tokenID vo.Id) (bool, error)
	// OAuthTokenGrant returns the grant of the user's live OAuth access token;
	// ok is false when the token is not the user's, not live or not an OAuth token.
	OAuthTokenGrant(ctx context.Context, userID, tokenID vo.Id) (grantID vo.Id, ok bool, err error)
	IssueOAuthAccessToken(ctx context.Context, userID, grantID vo.Id, name string, scope model.TokenScope, generation int64, ttl time.Duration) (string, bool, error)
	RevokeOAuthGrantTokens(ctx context.Context, grantID vo.Id) error
	PurgeDeadOAuthTokens(ctx context.Context, cutoff time.Time) (int64, error)
}

// AppNotifications is what the notification feature does for an app's rows.
// Every method runs in the caller's transaction and deletes deliveries first.
type AppNotifications interface {
	DeleteForClient(ctx context.Context, clientID vo.Id, userID *vo.Id) error
	DeleteForUser(ctx context.Context, userID vo.Id) error
	SkipPending(ctx context.Context, clientID, userID vo.Id) error
	Waiting(ctx context.Context, userID vo.Id, now time.Time) ([]model.AppNotificationPair, error)
}

type Limiter interface {
	Allow(ctx context.Context, scope, key string) error
	// Reserve counts an attempt against the per-key limit; Allow only reads it.
	Reserve(scope, key string) error
}

// AppOrderStore keeps the order of a user's app launcher; internal/server
// wires *user.Service in.
type AppOrderStore interface {
	GetAppOrder(ctx context.Context, userID vo.Id) ([]string, error)
	SetAppOrder(ctx context.Context, userID vo.Id, ids []string) error
}

const (
	RateScopeRegister    = "oauth-register"
	RateScopeAppInstall  = "app-install"
	RateScopeAppCode     = "app-code"
	RateScopeAppLauncher = "app-launcher"
)

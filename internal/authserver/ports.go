package authserver

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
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
	// LookupOAuthToken reads a live OAuth access token by its raw value and
	// writes nothing; ok is false for any other string.
	LookupOAuthToken(ctx context.Context, raw string) (info model.OAuthTokenInfo, ok bool, err error)
	// TouchOAuthToken records a use of the token and its user's activity;
	// live is false when a revocation came first.
	TouchOAuthToken(ctx context.Context, info model.OAuthTokenInfo) (live bool, err error)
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

// AppOrderStore reads the launcher order users saved before apps stood in the
// account folders; internal/server wires *user.Service in.
type AppOrderStore interface {
	GetAppOrder(ctx context.Context, userID vo.Id) ([]string, error)
}

// AppPlacer keeps where a user's apps stand among their accounts;
// internal/server wires the account feature in. It does not know which apps are
// installed: installed names them, and the other methods trust the caller.
// The writes join the caller's transaction.
type AppPlacer interface {
	PlaceApp(ctx context.Context, userID, appID vo.Id, installed []vo.Id) error
	MoveApp(ctx context.Context, userID, appID vo.Id, afterID string, folderID vo.Id) error
	ReorderApps(ctx context.Context, userID vo.Id, ids []vo.Id) error
	AppPlacements(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error)
}

// AppAsker is the provider an app's ask-ai reaches: one request, no retry, a
// schema enforced or refused, never dropped.
type AppAsker interface {
	AskStrict(ctx context.Context, userID, system, user string, schema *ai.Schema, maxTokens int) (string, error)
}

type AppDecider interface {
	Decide(ctx context.Context, userID string, req ai.DecisionRequest) (map[string]ai.Answer, error)
}

// UserAI tells whether the user's AI is active (their option on, with full
// access). AIActive runs in the caller's transaction.
type UserAI interface {
	AIActive(ctx context.Context, userID vo.Id) (bool, error)
}

// AICharger counts an app's AI calls; Release gives back the newest attempt
// Reserve counted.
type AICharger interface {
	Reserve(scope, key string) error
	Release(scope, key string)
}

// AppAI is what the app AI routes need. A nil Asker or Decider answers
// app_ai_unavailable for that kind of call, as does a nil Users; Schemas is
// whether the asker can enforce a reply schema. Nil chargers allow.
type AppAI struct {
	Asker       AppAsker
	Decider     AppDecider
	Schemas     bool
	Users       UserAI
	Minute, Day AICharger
}

const (
	RateScopeRegister    = "oauth-register"
	RateScopeAppInstall  = "app-install"
	RateScopeAppCode     = "app-code"
	RateScopeAppLauncher = "app-launcher"
	RateScopeAppAI       = "app-ai"
)

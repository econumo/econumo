// Package oauth is the OAuth/OIDC login feature: linking external identities
// to users and mediating the authorization-code exchange (states, handoffs).
package oauth

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Identities persists users_identities. Lookups on a missing row return
// *errs.NotFoundError.
type Identities interface {
	NextIdentity() vo.Id
	GetByProviderSubject(ctx context.Context, provider, issuer, subject string) (*model.Identity, error)
	GetByUserProvider(ctx context.Context, userID vo.Id, provider string) (*model.Identity, error)
	ListByUser(ctx context.Context, userID vo.Id) ([]model.Identity, error)
	CountByUser(ctx context.Context, userID vo.Id) (int64, error)
	// InsertIfCurrent writes a NEW identity only while the owner's credentials
	// generation still matches the one the flow resolved them under, reporting
	// the rows written (0 = an account reclaim landed mid-flow). Never an
	// upsert: a row the reclaim deleted must not come back.
	InsertIfCurrent(ctx context.Context, i *model.Identity, generation int64) (int64, error)
	// UpdateIfCurrent rewrites issuer/subject/email of an EXISTING identity
	// under the same fence; 0 rows means the row is gone or the generation moved.
	UpdateIfCurrent(ctx context.Context, i *model.Identity, generation int64) (int64, error)
	// GetRefreshToken returns the (user, provider) identity's sealed refresh
	// token (Sealed "" when none is stored). Only the account wipe reads it.
	GetRefreshToken(ctx context.Context, userID vo.Id, provider string) (*model.IdentityRefreshToken, error)
	// ClearRefreshToken drops the identity's stored refresh token: a repoint
	// to another provider account that issued none.
	ClearRefreshToken(ctx context.Context, id vo.Id) error
	Exists(ctx context.Context, id vo.Id) (bool, error)
	DeleteByUserProvider(ctx context.Context, userID vo.Id, provider string) (int64, error)
}

// States persists in-flight authorization requests (oauth_states).
type States interface {
	Insert(ctx context.Context, s *model.OAuthState) error
	Get(ctx context.Context, stateHash string) (*model.OAuthState, error)
	// Delete returns the number of rows removed, so a caller can tell a real
	// delete from a concurrent replay that found the row already gone.
	Delete(ctx context.Context, stateHash string) (int64, error)
	// DeleteByLinkUser drops the in-flight link requests naming a user, so a
	// consent begun before an account reclaim cannot land after it.
	DeleteByLinkUser(ctx context.Context, userID vo.Id) (int64, error)
	DeleteExpired(ctx context.Context, cutoff time.Time) (int64, error)
}

// Handoffs persists the one-shot codes exchanged for a session (oauth_handoffs).
type Handoffs interface {
	Insert(ctx context.Context, h *model.OAuthHandoff) error
	Get(ctx context.Context, codeHash string) (*model.OAuthHandoff, error)
	// Delete returns the number of rows removed, so a caller can tell a real
	// delete from a concurrent replay that found the row already gone.
	Delete(ctx context.Context, codeHash string) (int64, error)
	// DeleteByUser drops every unredeemed code minted for a user: a handoff is a
	// session in waiting, so it must not survive an account reclaim.
	DeleteByUser(ctx context.Context, userID vo.Id) (int64, error)
	// DeleteByUserProvider is the same for one provider only: unlinking it must
	// take the sign-ins it already authorized with it.
	DeleteByUserProvider(ctx context.Context, userID vo.Id, provider string) (int64, error)
	DeleteExpired(ctx context.Context, cutoff time.Time) (int64, error)
}

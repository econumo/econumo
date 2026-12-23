// Tokens the MCP OAuth server mints. They live in access_tokens so the
// per-request authenticator and every revocation cascade see them, but only
// the /mcp edge admits their scope (see middleware.Auth). Those of scope
// app_mcp are for an app's own MCP server, which asks about them through
// authserver.Introspect.
package user

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// LockForOAuth takes the user row lock in the caller's transaction and returns
// the credentials generation as read under it, so a grant approval or refresh
// can fence its token mint against a concurrent reclaim.
func (s *Service) LockForOAuth(ctx context.Context, userID vo.Id) (int64, error) {
	if err := s.repo.LockRow(ctx, userID); err != nil {
		return 0, err
	}
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return 0, err
	}
	return u.CredentialsGeneration, nil
}

// IsTokenLive reports whether the user's access token is still unrevoked and
// unexpired. Called under LockForOAuth, it tells an approval whether a
// reclaim revoked the presenting session after the auth middleware accepted it.
func (s *Service) IsTokenLive(ctx context.Context, userID, tokenID vo.Id) (bool, error) {
	t, err := s.tokens.GetByID(ctx, tokenID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return false, nil
		}
		return false, err
	}
	return t.UserID.Equal(userID) && t.IsLive(s.clock.Now()), nil
}

// OAuthTokenGrant returns the grant of the user's live OAuth access token; ok
// is false when the token is not the user's, not live or not an OAuth token.
func (s *Service) OAuthTokenGrant(ctx context.Context, userID, tokenID vo.Id) (vo.Id, bool, error) {
	if tokenID.IsZero() {
		return vo.Id{}, false, nil
	}
	t, err := s.tokens.GetByID(ctx, tokenID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return vo.Id{}, false, nil
		}
		return vo.Id{}, false, err
	}
	if !t.UserID.Equal(userID) || t.Kind != model.TokenKindOAuth || t.GrantID == nil || !t.IsLive(s.clock.Now()) {
		return vo.Id{}, false, nil
	}
	return *t.GrantID, true, nil
}

// LookupOAuthToken reads a live OAuth access token by its raw value, under
// Authenticate's checks but writing nothing; ok is false for anything else.
func (s *Service) LookupOAuthToken(ctx context.Context, raw string) (model.OAuthTokenInfo, bool, error) {
	t, _, _, err := s.liveToken(ctx, raw, s.clock.Now())
	if _, ok := errs.AsUnauthorized(err); ok {
		return model.OAuthTokenInfo{}, false, nil
	}
	if err != nil {
		return model.OAuthTokenInfo{}, false, err
	}
	if t.Kind != model.TokenKindOAuth || t.GrantID == nil || t.ExpiresAt == nil {
		return model.OAuthTokenInfo{}, false, nil
	}
	return model.OAuthTokenInfo{TokenID: t.ID, UserID: t.UserID, GrantID: *t.GrantID, Scope: t.Scope,
		LastUsedAt: t.LastUsedAt, ExpiresAt: *t.ExpiresAt}, true, nil
}

// TouchOAuthToken records a use of the token as Authenticate does; live is
// false when a revocation came first.
func (s *Service) TouchOAuthToken(ctx context.Context, info model.OAuthTokenInfo) (live bool, err error) {
	return s.touchToken(ctx, &model.AccessToken{ID: info.TokenID, UserID: info.UserID, Kind: model.TokenKindOAuth,
		LastUsedAt: info.LastUsedAt, ExpiresAt: &info.ExpiresAt}, s.clock.Now())
}

// IssueOAuthAccessToken mints an eco_oat_ token for the grant. The expiry is
// fixed at ttl (Touch slides sessions only). ok=false means the generation
// fence matched no row: a reclaim landed after the caller read its evidence.
func (s *Service) IssueOAuthAccessToken(ctx context.Context, userID, grantID vo.Id, name string, scope model.TokenScope, generation int64, ttl time.Duration) (string, bool, error) {
	raw, hash, err := generateAccessToken(model.TokenKindOAuth)
	if err != nil {
		return "", false, err
	}
	now := s.clock.Now()
	exp := now.Add(ttl)
	t := &model.AccessToken{
		ID: vo.NewId(), UserID: userID, Kind: model.TokenKindOAuth, TokenHash: hash,
		Scope: scope, Name: &name, CreatedAt: now, LastUsedAt: now, ExpiresAt: &exp, GrantID: &grantID,
	}
	n, err := s.tokens.InsertOAuthIfGeneration(ctx, t, generation)
	if err != nil {
		return "", false, err
	}
	if n != 1 {
		return "", false, nil
	}
	if err := s.stampActive(ctx, userID, now); err != nil {
		return "", false, err
	}
	return raw, true, nil
}

// RevokeOAuthGrantTokens revokes every live access token minted for the grant.
func (s *Service) RevokeOAuthGrantTokens(ctx context.Context, grantID vo.Id) error {
	return s.tokens.RevokeByGrant(ctx, grantID, s.clock.Now())
}

// PurgeDeadOAuthTokens deletes oauth access tokens revoked or expired before
// cutoff. They expire within the hour, so the login-path purge, which walks
// rows one by one, is not where they go.
func (s *Service) PurgeDeadOAuthTokens(ctx context.Context, cutoff time.Time) (int64, error) {
	return s.tokens.DeleteDeadOAuth(ctx, cutoff)
}

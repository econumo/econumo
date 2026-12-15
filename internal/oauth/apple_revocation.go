package oauth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/oidc"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// TokenSealer encrypts a provider token at rest, bound to the row that holds it.
type TokenSealer interface {
	Seal(token, additionalData string) (string, error)
	Open(sealed, additionalData string) (string, error)
}

// TokenRevoker revokes a Sign in with Apple refresh token at Apple.
type TokenRevoker interface {
	Revoke(ctx context.Context, refreshToken string, now time.Time) error
}

// AfterCommitter runs work once the caller's outermost transaction has
// committed and never when it rolls back (the storage TxManager).
type AfterCommitter interface {
	AfterCommit(ctx context.Context, key any, fn func(ctx context.Context)) bool
}

const appleRevokeTimeout = 5 * time.Second

// AppleRevocationFromConfig builds the sealer and the revoke client when both
// the Apple slot and ECONUMO_OAUTH_APPLE_TOKEN_KEY are configured; otherwise
// both are nil and Apple tokens are neither kept nor revoked.
func AppleRevocationFromConfig(cfg config.Config, hc *http.Client) (TokenSealer, TokenRevoker, error) {
	if !cfg.OAuthAppleEnabled() || cfg.OAuthAppleTokenKey == nil {
		return nil, nil, nil
	}
	sealer, err := oidc.NewTokenSealer(cfg.OAuthAppleTokenKey)
	if err != nil {
		return nil, nil, fmt.Errorf("ECONUMO_OAUTH_APPLE_TOKEN_KEY: %w", err)
	}
	key, err := oidc.ParseApplePrivateKey(cfg.OAuthApplePrivateKey)
	if err != nil {
		return nil, nil, fmt.Errorf("ECONUMO_OAUTH_APPLE_PRIVATE_KEY: %w", err)
	}
	if hc == nil {
		hc = &http.Client{Timeout: appleRevokeTimeout}
	}
	teamID, clientID, keyID := cfg.OAuthAppleTeamID, cfg.OAuthAppleClientID, cfg.OAuthAppleKeyID
	revoker := oidc.NewRevoker(oidc.AppleIssuerURL, clientID,
		func(now time.Time) (string, error) { return oidc.AppleClientSecret(teamID, clientID, keyID, key, now) }, hc)
	return sealer, revoker, nil
}

// EnableAppleRevocation keeps each Apple identity's refresh token, sealed, and
// revokes it at Apple after an account wipe commits.
func (s *Service) EnableAppleRevocation(sealer TokenSealer, revoker TokenRevoker, after AfterCommitter) {
	s.sealer, s.revoker, s.after = sealer, revoker, after
}

// sealToken returns the token sealed for the identity row, or nil when it is
// not to be kept (another provider, no key, an empty token, a sealing failure).
func (s *Service) sealToken(ctx context.Context, provider, token string, identityID vo.Id) *string {
	if provider != model.OAuthProviderApple || s.sealer == nil || token == "" {
		return nil
	}
	sealed, err := s.sealer.Seal(token, identityID.String())
	if err != nil {
		slog.WarnContext(ctx, "oauth apple token not kept", "err_type", fmt.Sprintf("%T", err))
		return nil
	}
	return &sealed
}

type appleRevokeKey struct{ identityID string }

// RevokeAppleTokenOnCommit is the account wipe's step. The identity goes with
// the user row by cascade, so its token is read here, inside the wipe's
// transaction, and revoked inline once that transaction commits; a rollback
// revokes nothing. Unlink, the reclaim and a repoint revoke nothing: Apple
// requires revocation on account deletion only.
func (s *Service) RevokeAppleTokenOnCommit(ctx context.Context, userID vo.Id) error {
	if s.sealer == nil || s.revoker == nil || s.after == nil {
		return nil
	}
	t, err := s.identities.GetRefreshToken(ctx, userID, model.OAuthProviderApple)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return nil
		}
		return err
	}
	if t.Sealed == "" {
		return nil
	}
	// Outside a transaction there is no commit to wait for and the row is not
	// deleted yet, so nothing is revoked.
	s.after.AfterCommit(ctx, appleRevokeKey{identityID: t.ID.String()}, func(ctx context.Context) {
		s.revokeApple(ctx, t.ID, t.Sealed)
	})
	return nil
}

// revokeApple runs after the wipe commits: one attempt, a short timeout, and a
// failure only logs.
func (s *Service) revokeApple(ctx context.Context, identityID vo.Id, sealed string) {
	defer func() {
		if r := recover(); r != nil {
			slog.WarnContext(ctx, "oauth apple revoke failed", "identity_id", identityID.String(), "err_type", fmt.Sprintf("panic:%T", r))
		}
	}()
	// AfterCommit fires on the outermost COMMIT even when the savepoint that
	// wiped the account rolled back; a surviving row means nothing was deleted.
	exists, err := s.identities.Exists(ctx, identityID)
	if err != nil {
		slog.WarnContext(ctx, "oauth apple revoke failed", "identity_id", identityID.String(), "err_type", fmt.Sprintf("%T", err))
		return
	}
	if exists {
		slog.WarnContext(ctx, "oauth apple revoke skipped", "identity_id", identityID.String(), "err_type", "identity_kept")
		return
	}
	token, err := s.sealer.Open(sealed, identityID.String())
	if err != nil {
		slog.WarnContext(ctx, "oauth apple revoke failed", "identity_id", identityID.String(), "err_type", "undecryptable")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appleRevokeTimeout)
	defer cancel()
	if err := s.revoker.Revoke(ctx, token, s.clock.Now()); err != nil {
		slog.WarnContext(ctx, "oauth apple revoke failed", "identity_id", identityID.String(), "err_type", revokeErrType(err))
	}
}

func revokeErrType(err error) string {
	var st *oidc.RevokeStatusError
	switch {
	case errors.As(err, &st):
		return fmt.Sprintf("status_%d", st.Status)
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return fmt.Sprintf("%T", err)
	}
}

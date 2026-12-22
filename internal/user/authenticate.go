// Authenticate verifies an opaque bearer token against the access_tokens
// store; it is the hot path behind every authenticated request.
package user

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
)

func (s *Service) Authenticate(ctx context.Context, raw string) (model.Principal, error) {
	now := s.clock.Now()
	t, level, until, err := s.liveToken(ctx, raw, now)
	if err != nil {
		return model.Principal{}, err
	}
	// The app that receives an assistant's token must not act on Econumo with
	// it. Refused here, before anything is written, because the decorators
	// around this method act on every principal they are given.
	if t.Scope == model.TokenScopeAppMCP {
		return model.Principal{}, errInvalidAccessToken()
	}
	live, err := s.touchToken(ctx, t, now)
	if err != nil {
		return model.Principal{}, err
	}
	if !live {
		return model.Principal{}, errInvalidAccessToken()
	}
	u := model.User{AccessLevel: level, AccessUntil: until}
	p := model.Principal{UserID: t.UserID, TokenID: t.ID, Level: u.EffectiveAccessLevel(now), Scope: t.Scope, GrantID: t.GrantID, TokenKind: t.Kind}
	if t.Kind == model.TokenKindPersonal && t.Name != nil {
		p.TokenName = *t.Name
	}
	return p, nil
}

func errInvalidAccessToken() error { return errs.NewUnauthorized("Invalid access token") }

// liveToken reads the token and its user's stored access without writing;
// errInvalidAccessToken for one that is unknown, expired or revoked.
func (s *Service) liveToken(ctx context.Context, raw string, now time.Time) (*model.AccessToken, model.AccessLevel, *time.Time, error) {
	t, level, until, err := s.tokens.GetByHash(ctx, HashAccessToken(raw))
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			err = errInvalidAccessToken()
		}
		return nil, "", nil, err
	}
	if !t.IsLive(now) {
		return nil, "", nil, errInvalidAccessToken()
	}
	return t, level, until, nil
}

// touchToken records a use of the token and its user's activity, once per
// model.TouchInterval.
func (s *Service) touchToken(ctx context.Context, t *model.AccessToken, now time.Time) (live bool, err error) {
	if !t.NeedsTouch(now, model.TouchInterval) {
		return true, nil
	}
	// The stamp goes first: an inactivity mark holds the user row lock for
	// its whole transaction, so the stamp either lands before the mark's
	// re-check (and prevents it) or waits behind it, after which the touch
	// below matches the revoked token and the request is refused. A stamp
	// failure must not sign the user out.
	if err := s.stampActive(ctx, t.UserID, now); err != nil {
		slog.WarnContext(ctx, "activity stamp failed", "user_id", t.UserID.String(), "err_type", fmt.Sprintf("%T", err))
	}
	t.Touch(now, SessionTTL)
	n, err := s.tokens.Touch(ctx, t.ID, t.LastUsedAt, t.ExpiresAt)
	// The touch only matches an unrevoked row, so zero rows means a reclaim
	// revoked (or purged) this credential between the read and the write: the
	// request is holding a token that no longer authenticates.
	return n != 0, err
}

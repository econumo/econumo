package authserver

import (
	"context"
	"errors"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
)

// Introspect tells an official app whose token its MCP server received (RFC
// 7662). A token that is not for that app now is inactive, with no reason; any
// failure to find out is an error, which the app must not read as a refusal.
func (s *Service) Introspect(ctx context.Context, clientID, clientSecret, token string) (model.Introspection, error) {
	if !s.Enabled() {
		return model.Introspection{}, &OAuthError{404, "invalid_request", "not available"}
	}
	app, err := s.authenticateClient(ctx, clientID, clientSecret)
	if err != nil {
		return model.Introspection{}, err
	}
	// authenticateClient lets a public client in without a secret.
	if app.App == nil || !app.IsGlobal || app.SecretHash == nil {
		return model.Introspection{}, errBadClient
	}
	// A mistake of the app, such as a JSON body, not a verdict on a token.
	if token == "" {
		return model.Introspection{}, missingParam("token")
	}
	reqctx.AddLogAttr(ctx, "client_id", app.ID.String())
	info, g, err := s.activeGrant(ctx, app, token)
	if errors.Is(err, errInvalidGrant) || isNotFound(err) {
		reqctx.AddLogAttr(ctx, "active", false)
		return model.Introspection{}, nil
	}
	if err != nil {
		return model.Introspection{}, err
	}
	reqctx.AddLogAttr(ctx, "active", true)
	reqctx.AddLogAttr(ctx, "grant_id", g.ID.String())
	reqctx.AddLogAttr(ctx, "user_id", g.UserID.String())
	return model.Introspection{
		Active: true, Scope: string(info.Scope), TokenType: "Bearer", ClientID: g.ClientID.String(), Subject: g.UserID.String(),
		Audience: g.Resource, Issuer: s.Issuer(), ExpiresAt: info.ExpiresAt.Unix(),
	}, nil
}

// activeGrant is the token and its grant when they are good for the app's MCP
// server now, with this use recorded; errInvalidGrant or a missing row
// otherwise.
func (s *Service) activeGrant(ctx context.Context, app *model.OAuthClient, token string) (model.OAuthTokenInfo, *model.OAuthGrant, error) {
	info, ok, err := s.creds.LookupOAuthToken(ctx, token)
	if err != nil {
		return info, nil, err
	}
	if !ok || info.Scope != model.TokenScopeAppMCP {
		return info, nil, errInvalidGrant
	}
	now := s.clock.Now()
	g, err := s.repo.GetGrant(ctx, info.GrantID)
	if err != nil {
		return info, nil, err
	}
	if !g.IsLive(now) || !g.UserID.Equal(info.UserID) || !g.IsFor(app.ID) {
		return info, nil, errInvalidGrant
	}
	assistant, err := s.repo.GetClient(ctx, g.ClientID)
	if err != nil {
		return info, nil, err
	}
	if err := s.appStillReady(ctx, g.UserID, assistant, g.Resource, *g.ResourceClientID, *g.ResourceApprovalID); err != nil {
		return info, nil, err
	}
	// Separate statements, not one transaction: it would hold the token and
	// the grant without the user lock, and revocations lock them in either
	// order. No row means that a revocation came first.
	live, err := s.creds.TouchOAuthToken(ctx, info)
	if err != nil {
		return info, nil, err
	}
	if !live {
		return info, nil, errInvalidGrant
	}
	if now.Sub(g.LastUsedAt) >= model.TouchInterval {
		n, err := s.repo.TouchGrant(ctx, g.ID, now)
		if err != nil {
			return info, nil, err
		}
		if n == 0 {
			return info, nil, errInvalidGrant
		}
	}
	return info, g, nil
}

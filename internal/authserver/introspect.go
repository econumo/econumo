package authserver

import (
	"context"
	"errors"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
)

// Introspect tells an app whose token its MCP server received (RFC 7662). A
// token that is not for that app now is inactive, with no reason; any failure
// to find out is an error, which the app must not read as a refusal.
//
// An app without a secret may ask with no client id: one installed by address
// has a client per user, and learns the user only from the answer. It names its
// own address as resource instead, so that a token another app received is
// refused.
func (s *Service) Introspect(ctx context.Context, clientID, clientSecret, token, resource string) (model.Introspection, error) {
	if !s.Enabled() {
		return model.Introspection{}, &OAuthError{404, "invalid_request", "not available"}
	}
	q := introspectQuery{token: token, resource: resource}
	if clientID != "" || clientSecret != "" {
		app, err := s.authenticateClient(ctx, clientID, clientSecret)
		if err != nil {
			return model.Introspection{}, err
		}
		if app.App == nil {
			return model.Introspection{}, errBadClient
		}
		// authenticateClient lets a client without a secret in, whatever it sent.
		q.app, q.proven = app, app.SecretHash != nil
		reqctx.AddLogAttr(ctx, "client_id", app.ID.String())
	}
	// A mistake of the app, such as a JSON body, not a verdict on a token.
	if token == "" {
		return model.Introspection{}, missingParam("token")
	}
	if resource == "" && !q.proven {
		return model.Introspection{}, missingParam("resource")
	}
	info, g, err := s.activeGrant(ctx, q)
	if errors.Is(err, errInvalidGrant) || isNotFound(err) {
		reqctx.AddLogAttr(ctx, "active", false)
		return model.Introspection{}, nil
	}
	if err != nil {
		return model.Introspection{}, err
	}
	if q.app == nil {
		reqctx.AddLogAttr(ctx, "client_id", g.ResourceClientID.String())
	}
	reqctx.AddLogAttr(ctx, "active", true)
	reqctx.AddLogAttr(ctx, "grant_id", g.ID.String())
	reqctx.AddLogAttr(ctx, "user_id", g.UserID.String())
	return model.Introspection{
		Active: true, Scope: string(info.Scope), TokenType: "Bearer", ClientID: g.ClientID.String(), Subject: g.UserID.String(),
		Audience: g.Resource, Issuer: s.Issuer(), ExpiresAt: info.ExpiresAt.Unix(),
	}, nil
}

// introspectQuery is a question about token: app is the client that asked, nil
// when it named none, and proven whether it showed its secret.
type introspectQuery struct {
	token, resource string
	app             *model.OAuthClient
	proven          bool
}

// activeGrant is the token and its grant when they are good for the app's MCP
// server now, with this use recorded; errInvalidGrant or a missing row
// otherwise, and errBadClient when the app has a secret that was not shown.
func (s *Service) activeGrant(ctx context.Context, q introspectQuery) (model.OAuthTokenInfo, *model.OAuthGrant, error) {
	info, ok, err := s.creds.LookupOAuthToken(ctx, q.token)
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
	if !g.IsLive(now) || !g.UserID.Equal(info.UserID) || g.ResourceClientID == nil {
		return info, nil, errInvalidGrant
	}
	if q.app != nil && !g.IsFor(q.app.ID) || q.resource != "" && q.resource != g.Resource {
		return info, nil, errInvalidGrant
	}
	if !q.proven {
		// Whoever stole a token of an app with a secret must not learn from it
		// here, and a server that forgot its secret needs an error, not a verdict.
		app, err := s.repo.GetClient(ctx, *g.ResourceClientID)
		if err != nil {
			return info, nil, err
		}
		if app.SecretHash != nil {
			return info, nil, errBadClient
		}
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

package authserver

import "github.com/econumo/econumo/internal/model"

// appAddress is the address of an app's own MCP server, "" when it has none.
// It is the app's identity as an OAuth resource, so it does not depend on
// whether the app can be used now. Only an official app with a secret has one:
// its server must prove who is asking about a token.
func appAddress(c *model.OAuthClient) string {
	if c.App == nil || !c.IsGlobal || c.SecretHash == nil || c.App.Manifest.MCP == "" {
		return ""
	}
	// https, or http on a loopback host, whatever ECONUMO_APPS_ALLOW_HTTP
	// says: a reusable token travels to this address.
	if _, err := model.NormalizeAppOrigin(c.App.Origin); err != nil {
		return ""
	}
	return c.App.Origin + c.App.Manifest.MCP
}

// appResource is appAddress for display: "" also while the app is unavailable.
func (s *Service) appResource(c *model.OAuthClient) string {
	if !s.Enabled() || s.inert(c) || s.excluded(c) {
		return ""
	}
	return appAddress(c)
}

// AppMCPAddress is appResource for the operator's commands.
func (s *Service) AppMCPAddress(c model.OAuthClient) string { return s.appResource(&c) }

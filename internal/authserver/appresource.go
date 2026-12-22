package authserver

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func appMCPNotReady() error {
	return coded("Open the app in Econumo first, then connect the assistant again.", errs.CodeAuthServerAppMCPNotReady)
}

// appAddress is the address of an app's own MCP server, "" when it has none.
// It is the app's identity as an OAuth resource, so it does not depend on
// whether the app can be used now.
func appAddress(c *model.OAuthClient) string {
	if c.App == nil || c.App.Manifest.MCP == "" {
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

// target is what one resource and scope resolve to.
type target struct {
	resource string // "" for Econumo's own /mcp
	scope    model.TokenScope
	app      *model.OAuthClient // nil for Econumo's own
}

func unknownResource() *redirectErr {
	return &redirectErr{code: "invalid_target", desc: "unknown resource"}
}

// resolveTarget decides what a token userID asked for with resource and scope
// is for. An app that cannot be used now still resolves: that is appReady's
// answer.
func (s *Service) resolveTarget(ctx context.Context, userID vo.Id, client *model.OAuthClient, resource, scope string) (target, *redirectErr, error) {
	asked := strings.Fields(scope)
	asksApp := slices.Contains(asked, string(model.TokenScopeAppMCP))
	if s.resourceOK(resource) {
		switch {
		case asksApp:
			// The client took the scope from an app's challenge but dropped the
			// resource: it must not end up with a token for all Econumo data.
			return target{}, &redirectErr{code: "invalid_target", desc: "app_mcp needs the app's resource"}, nil
		case appOnlyScope(scope):
			return target{}, &redirectErr{code: "invalid_scope", desc: "app permissions are granted only to embedded apps"}, nil
		}
		return target{scope: grantedScope(scope)}, nil, nil
	}
	if client.App != nil {
		return target{}, unknownResource(), nil
	}
	app, err := s.appAt(ctx, userID, resource)
	if err != nil {
		return target{}, nil, err
	}
	if app == nil {
		return target{}, unknownResource(), nil
	}
	if len(asked) > 0 && !asksApp {
		return target{}, &redirectErr{code: "invalid_scope", desc: "an app's resource needs the scope app_mcp"}, nil
	}
	return target{resource: resource, scope: model.TokenScopeAppMCP, app: app}, nil, nil
}

// appAt is the app whose address is exactly resource for userID: the official
// one, else the one they installed by address, as elsewhere for an address. nil
// when there is none, or two of the kind that decides.
// model.ErrStoredClientUnreadable means that this cannot be told: sign-in and
// the token endpoint refuse then, an introspection fails.
func (s *Service) appAt(ctx context.Context, userID vo.Id, resource string) (*model.OAuthClient, error) {
	scheme, rest, _ := strings.Cut(resource, "://")
	host, _, _ := strings.Cut(rest, "/")
	origin := scheme + "://" + host
	// Also keeps text a database refuses, such as a NUL, out of the query.
	if norm, err := model.NormalizeAppOrigin(origin); err != nil || norm != origin {
		return nil, nil
	}
	apps, err := s.repo.FindAppsByOrigin(ctx, userID, origin)
	if err != nil {
		return nil, err
	}
	var official, own []*model.OAuthClient
	for i := range apps {
		switch c := &apps[i]; {
		case appAddress(c) != resource:
		case c.IsGlobal:
			official = append(official, c)
		default:
			own = append(own, c)
		}
	}
	matches := official
	if len(official) == 0 {
		matches = own
	}
	if len(matches) != 1 {
		return nil, nil
	}
	return matches[0], nil
}

// appReady returns the user's current approval of the app, or ok=false when
// they cannot connect an assistant to it now. The app must have signed the user
// in at its current origin: a data deletion request is sent only then, so data
// an assistant made before that would outlive an uninstall.
func (s *Service) appReady(ctx context.Context, userID vo.Id, app *model.OAuthClient) (*model.OAuthAppInstall, bool, error) {
	if s.inert(app) || s.excluded(app) {
		return nil, false, nil
	}
	in, err := s.repo.GetInstall(ctx, userID, app.ID)
	if isNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if in.ApprovalID == nil || !in.Covers(app.App.Manifest.Asks(app.App.Origin)) || in.ConnectedOrigin != app.App.Origin {
		return nil, false, nil
	}
	pending, err := s.repo.HasOpenDataDeletion(ctx, userID, app.App.Origin)
	if err != nil || pending {
		return nil, false, err
	}
	return in, true, nil
}

// sameResource reports whether a token request's resource names what its code
// or grant is for. A client may leave it out. Every grant for Econumo itself
// stores "", and its client may send any form of Econumo's own address.
func (s *Service) sameResource(stored, presented string) bool {
	if presented == "" {
		return true
	}
	if stored == "" || stored == s.ResourceURL() {
		return s.resourceOK(presented)
	}
	return stored == presented
}

// appStillReady refuses a code or grant for an app's own MCP server unless its
// address still names that app and the app is usable under the approval of the
// consent. A caller that writes holds the user lock and share locks on both
// clients, and reads the client under them; an introspection holds none.
func (s *Service) appStillReady(ctx context.Context, userID vo.Id, client *model.OAuthClient, resource string, appID, approvalID vo.Id) error {
	t, re, err := s.resolveTarget(ctx, userID, client, resource, string(model.TokenScopeAppMCP))
	if err != nil {
		return err
	}
	if re != nil || !t.app.ID.Equal(appID) {
		return errInvalidGrant
	}
	in, ready, err := s.appReady(ctx, userID, t.app)
	if err != nil {
		return err
	}
	if !ready || !in.ApprovalID.Equal(approvalID) {
		return errInvalidGrant
	}
	return nil
}

// appStillReadyForToken is appStillReady for the token endpoint, which refuses
// when an unreadable client leaves the answer open.
func (s *Service) appStillReadyForToken(ctx context.Context, userID vo.Id, client *model.OAuthClient, resource string, appID, approvalID vo.Id) error {
	err := s.appStillReady(ctx, userID, client, resource, appID, approvalID)
	if errors.Is(err, model.ErrStoredClientUnreadable) {
		warnUnreadableResource(ctx, err)
		return errInvalidGrant
	}
	return err
}

func warnUnreadableResource(ctx context.Context, err error) {
	slog.WarnContext(ctx, "oauth resource refused for an unreadable client", "err", err)
}

// lockClients locks each client once, in id order; one in both lists is locked
// exclusively, since upgrading a share lock would deadlock two callers.
func (s *Service) lockClients(ctx context.Context, exclusive, shared []vo.Id) error {
	for _, id := range addUsers(addUsers(nil, exclusive...), shared...) {
		lock := s.repo.ShareLockClient
		if slices.ContainsFunc(exclusive, id.Equal) {
			lock = s.repo.LockClient
		}
		if err := lock(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

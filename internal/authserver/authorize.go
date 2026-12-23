package authserver

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

const maxState = 1024

// redirectErr marks a bad request whose redirect target is verified, so the
// error goes back to the client; any other validation error must be shown to
// the user and never redirected. dropState keeps a rejected state value out of
// the redirect.
type redirectErr struct {
	code, desc string
	dropState  bool
}

func clientNotFound() error {
	return &errs.ValidationError{Msg: "This app's registration has expired or is unknown. Remove Econumo from the app and add it again.", MsgCode: errs.CodeAuthServerClientNotFound}
}

// appNotYours must never name, hint at or confirm who owns the app.
func appNotYours() error {
	return &errs.ValidationError{Msg: "This app is connected to a different Econumo account. Remove Econumo from the app and add it again.", MsgCode: errs.CodeAuthServerAppNotYours}
}

func ownedByOther(c *model.OAuthClient, userID vo.Id) bool {
	return !c.IsGlobal && c.OwnerUserID != nil && !c.OwnerUserID.Equal(userID)
}

func (s *Service) validate(ctx context.Context, userID vo.Id, req model.AuthorizationRequest) (*model.OAuthClient, target, *redirectErr, error) {
	if !s.Enabled() {
		return nil, target{}, nil, &errs.ValidationError{Msg: "Connecting apps is not available on this server.", MsgCode: errs.CodeAuthServerDisabled}
	}
	id, err := vo.ParseId(req.ClientID)
	if err != nil {
		return nil, target{}, nil, clientNotFound()
	}
	c, err := s.repo.GetClient(ctx, id)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return nil, target{}, nil, clientNotFound()
		}
		return nil, target{}, nil, err
	}
	// Before the redirect check, so a stranger cannot probe the registered URIs.
	if ownedByOther(c, userID) {
		return nil, target{}, nil, appNotYours()
	}
	// Its code would only be refused at the token endpoint.
	if s.inert(c) {
		return nil, target{}, nil, clientNotFound()
	}
	if s.excluded(c) {
		return nil, target{}, nil, appNotForServer()
	}
	if !MatchRedirectURI(c.RedirectURIs, req.RedirectURI) {
		return nil, target{}, nil, &errs.ValidationError{Msg: "This sign-in link is not valid for this app. Start the connection again from the app.", MsgCode: errs.CodeAuthServerRedirectMismatch}
	}
	// A refused request keeps the scope it would have had, for the read-only
	// check and the answer.
	refused := target{scope: grantedScope(req.Scope)}
	switch {
	case req.ResponseType != "code":
		return c, refused, &redirectErr{code: "unsupported_response_type", desc: "response_type must be code"}, nil
	case req.CodeChallengeMethod != "S256" || !validChallenge(req.CodeChallenge):
		return c, refused, &redirectErr{code: "invalid_request", desc: "PKCE with S256 is required"}, nil
	case len(req.State) > maxState:
		return c, refused, &redirectErr{code: "invalid_request", desc: "state is too long", dropState: true}, nil
	}
	t, re, err := s.resolveTarget(ctx, userID, c, req.Resource, req.Scope)
	if errors.Is(err, model.ErrStoredClientUnreadable) {
		warnUnreadableResource(ctx, err)
		return c, refused, unknownResource(), nil
	}
	if err != nil {
		return nil, target{}, nil, err
	}
	if re != nil {
		return c, refused, re, nil
	}
	return c, t, nil, nil
}

// An S256 challenge is the unpadded base64url of a SHA-256 digest: 43 characters.
func validChallenge(c string) bool {
	if len(c) != 43 {
		return false
	}
	for i := 0; i < len(c); i++ {
		b := c[i]
		if !(b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '-' || b == '_') {
			return false
		}
	}
	return true
}

func (s *Service) resourceOK(r string) bool {
	return r == "" || strings.TrimRight(r, "/") == s.ResourceURL()
}

func (s *Service) redirectWith(base string, params url.Values) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	q.Set("iss", s.issuer)
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Service) errorRedirect(req model.AuthorizationRequest, re redirectErr) string {
	p := url.Values{"error": {re.code}}
	if re.desc != "" {
		p.Set("error_description", re.desc)
	}
	if req.State != "" && !re.dropState {
		p.Set("state", req.State)
	}
	return s.redirectWith(req.RedirectURI, p)
}

func (s *Service) DescribeAuthorization(ctx context.Context, userID vo.Id, req model.AuthorizationRequest) (model.AuthorizationRequestResult, error) {
	c, t, re, err := s.validate(ctx, userID, req)
	if err != nil {
		return model.AuthorizationRequestResult{}, err
	}
	host, loopback := RedirectHost(req.RedirectURI)
	res := model.AuthorizationRequestResult{ClientName: c.Name, RedirectHost: host, IsLoopback: loopback,
		IsGlobal: c.IsGlobal, Scope: string(t.scope), AppPermissions: []string{}, AppReady: true}
	if re != nil {
		res.ErrorRedirectURL = s.errorRedirect(req, *re)
	}
	if t.app == nil {
		return res, nil
	}
	in, ready, err := s.appReady(ctx, userID, t.app)
	if err != nil {
		return model.AuthorizationRequestResult{}, err
	}
	res.AppName, res.AppID, res.AppReady = t.app.App.Manifest.LocalizedName(reqctx.Language(ctx)), t.app.ID.String(), ready
	if !t.app.IsGlobal {
		// The app chose its own name, which may be another app's.
		res.AppHost = originHost(t.app.App.Origin)
	}
	if ready {
		res.AppPermissions, res.AppApproval = in.Granted.Names(), in.ApprovalID.String()
	}
	return res, nil
}

// originHost is the host, with its port, of a stored canonical origin.
func originHost(origin string) string {
	_, host, _ := strings.Cut(origin, "://")
	return host
}

// The generation is read under the user row lock, together with a check that
// the presenting session is still live: a reclaim that committed after the
// auth middleware accepted the session has revoked it, so no code is issued.
func (s *Service) ApproveAuthorization(ctx context.Context, userID, tokenID vo.Id, fullAccess bool, req model.AuthorizationRequest) (model.AuthorizationDecisionResult, error) {
	c, t, re, err := s.validate(ctx, userID, req)
	if err != nil {
		return model.AuthorizationDecisionResult{}, err
	}
	// A refused request for an app (it was uninstalled since, say) has nothing
	// to do with the access level.
	if re != nil && !s.resourceOK(req.Resource) {
		return model.AuthorizationDecisionResult{RedirectURL: s.errorRedirect(req, *re)}, nil
	}
	// A token for an app writes nothing in Econumo.
	if !fullAccess && t.scope == model.TokenScopeMCP {
		return model.AuthorizationDecisionResult{}, &errs.PaymentRequiredError{Msg: "Read-only access. Write operations are disabled.", Code: errs.CodeReadonlyAccess}
	}
	if re != nil {
		return model.AuthorizationDecisionResult{RedirectURL: s.errorRedirect(req, *re)}, nil
	}
	raw, hash, err := newSecret()
	if err != nil {
		return model.AuthorizationDecisionResult{}, err
	}
	now := s.clock.Now().UTC()
	codeInsertFailed := false
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		gen, err := s.creds.LockForOAuth(ctx, userID)
		if err != nil {
			return err
		}
		live, err := s.creds.IsTokenLive(ctx, userID, tokenID)
		if err != nil {
			return err
		}
		if !live {
			return errs.NewUnauthorized("Invalid access token")
		}
		var in *model.OAuthAppInstall
		if t.app != nil {
			if in, err = s.lockShownApp(ctx, userID, c.ID, t.app.ID, req); err != nil {
				return err
			}
		}
		if err := s.claim(ctx, c, userID); err != nil {
			return err
		}
		code := &model.OAuthAuthorizationCode{
			CodeHash: hash, ClientID: c.ID, UserID: userID,
			RedirectURI: req.RedirectURI, CodeChallenge: req.CodeChallenge, Resource: s.ResourceURL(),
			Scope: t.scope, CredentialsGeneration: gen, CreatedAt: now, ExpiresAt: now.Add(CodeTTL),
		}
		if t.app != nil {
			code.Resource, code.ResourceClientID, code.ResourceApprovalID = t.resource, &t.app.ID, in.ApprovalID
		}
		if err := s.repo.InsertCode(ctx, code); err != nil {
			codeInsertFailed = true
			return err
		}
		return s.repo.MarkClientUsed(ctx, c.ID, now)
	})
	if err != nil {
		// app:delete removing the client after validate makes the code INSERT
		// fail its foreign key. Checked after the rollback: an aborted
		// PostgreSQL transaction runs no further statements.
		if codeInsertFailed && s.clientGone(ctx, c.ID) {
			return model.AuthorizationDecisionResult{}, clientNotFound()
		}
		return model.AuthorizationDecisionResult{}, err
	}
	reqctx.AddLogAttr(ctx, "client_id", c.ID.String())
	p := url.Values{"code": {raw}}
	if req.State != "" {
		p.Set("state", req.State)
	}
	return model.AuthorizationDecisionResult{RedirectURL: s.redirectWith(req.RedirectURI, p)}, nil
}

// lockShownApp locks both clients and checks the whole request again, so the
// user never consents to an app or an approval other than the one the page
// showed. The assistant's row is locked exclusively from the start, since the
// approval goes on to update it.
func (s *Service) lockShownApp(ctx context.Context, userID, clientID, appID vo.Id, req model.AuthorizationRequest) (*model.OAuthAppInstall, error) {
	// A client deleted meanwhile is left to validate, which tells which one it was.
	if err := s.lockClients(ctx, []vo.Id{clientID}, []vo.Id{appID}); err != nil && !isNotFound(err) {
		return nil, err
	}
	_, t, re, err := s.validate(ctx, userID, req)
	if err != nil {
		return nil, err
	}
	if re != nil || t.app == nil || !t.app.ID.Equal(appID) {
		return nil, appMCPNotReady()
	}
	in, ready, err := s.appReady(ctx, userID, t.app)
	if err != nil {
		return nil, err
	}
	if !ready || in.ApprovalID.String() != req.AppApproval {
		return nil, appMCPNotReady()
	}
	return in, nil
}

// claim makes the first approver the owner of a user app. A claim that matches
// no row lost a race (or the app changed since validate), so the client is
// re-read in this transaction to tell the cases apart.
func (s *Service) claim(ctx context.Context, c *model.OAuthClient, userID vo.Id) error {
	if c.IsGlobal || c.OwnerUserID != nil {
		return nil
	}
	n, err := s.repo.ClaimClient(ctx, c.ID, userID)
	if err != nil || n == 1 {
		return err
	}
	cur, err := s.repo.GetClient(ctx, c.ID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return clientNotFound()
		}
		return err
	}
	if cur.IsGlobal || cur.OwnerUserID != nil && cur.OwnerUserID.Equal(userID) {
		return nil
	}
	return appNotYours()
}

func (s *Service) DeclineAuthorization(ctx context.Context, userID vo.Id, req model.AuthorizationRequest) (model.AuthorizationDecisionResult, error) {
	_, _, re, err := s.validate(ctx, userID, req)
	if err != nil {
		return model.AuthorizationDecisionResult{}, err
	}
	if re != nil {
		return model.AuthorizationDecisionResult{RedirectURL: s.errorRedirect(req, *re)}, nil
	}
	return model.AuthorizationDecisionResult{RedirectURL: s.errorRedirect(req, redirectErr{code: "access_denied"})}, nil
}

// appOnlyScope reports a request naming an app permission other than read, or
// app itself: before scope app existed such a name fell through to mcp, and
// write alone silently granted full MCP access.
func appOnlyScope(requested string) bool {
	for _, f := range strings.Fields(requested) {
		if f == string(model.TokenScopeApp) || f != ScopeRead && slices.Contains(model.AppPermissionNames, model.Permission(f)) {
			return true
		}
	}
	return false
}

// A client asking for mcp, alone or next to read, keeps full access, so a client
// that requests everything the discovery document lists still reaches /mcp.
func grantedScope(requested string) model.TokenScope {
	fields := strings.Fields(requested)
	if !slices.Contains(fields, ScopeRead) || slices.Contains(fields, Scope) {
		return model.TokenScopeMCP
	}
	return model.TokenScopeRead
}

package authserver

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

var (
	errInvalidGrant  = &OAuthError{400, "invalid_grant", "the grant is invalid, expired or revoked"}
	errWrongResource = &OAuthError{400, "invalid_target", "unknown resource"}
)

func (s *Service) Token(ctx context.Context, req model.TokenRequest) (model.TokenResponse, error) {
	if !s.Enabled() {
		return model.TokenResponse{}, &OAuthError{404, "invalid_request", "not available"}
	}
	switch req.GrantType {
	case "authorization_code":
		return s.exchange(ctx, req)
	case "refresh_token":
		return s.refresh(ctx, req)
	}
	return model.TokenResponse{}, &OAuthError{400, "unsupported_grant_type", "unsupported grant_type"}
}

// A confidential client must present its secret (constant-time compare of
// hashes); a public client has none to present.
func (s *Service) authenticateClient(ctx context.Context, clientID, secret string) (*model.OAuthClient, error) {
	bad := errBadClient
	id, err := vo.ParseId(clientID)
	if err != nil {
		return nil, bad
	}
	c, err := s.repo.GetClient(ctx, id)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return nil, bad
		}
		return nil, err
	}
	if c.SecretHash != nil && subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(*c.SecretHash)) != 1 {
		return nil, bad
	}
	return c, nil
}

var errBadClient = &OAuthError{401, "invalid_client", "client authentication failed"}

func missingParam(name string) *OAuthError {
	return &OAuthError{400, "invalid_request", name + " is required"}
}

func (s *Service) exchange(ctx context.Context, req model.TokenRequest) (model.TokenResponse, error) {
	if req.ClientID == "" {
		return model.TokenResponse{}, errBadClient
	}
	switch {
	case req.Code == "":
		return model.TokenResponse{}, missingParam("code")
	case req.RedirectURI == "":
		return model.TokenResponse{}, missingParam("redirect_uri")
	case req.CodeVerifier == "":
		return model.TokenResponse{}, missingParam("code_verifier")
	}
	c, err := s.authenticateClient(ctx, req.ClientID, req.ClientSecret)
	if err != nil {
		return model.TokenResponse{}, err
	}
	// Refused before the code is read, so the code is not burnt and works
	// again if the switch is turned back on within its lifetime.
	if s.inert(c) || s.excluded(c) {
		return model.TokenResponse{}, errInvalidGrant
	}
	now := s.clock.Now()
	hash := hashSecret(req.Code)
	// The code is read here only to learn whose row lock to take; it is
	// consumed under that lock and the client lock below. A row never changes,
	// so checking the copy read here is checking the one consumed.
	code, err := s.repo.GetCode(ctx, hash)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return model.TokenResponse{}, errInvalidGrant
		}
		return model.TokenResponse{}, err
	}
	var bad error
	if !now.Before(code.ExpiresAt) || !code.ClientID.Equal(c.ID) || code.RedirectURI != req.RedirectURI || !VerifyPKCE(req.CodeVerifier, code.CodeChallenge) {
		bad = errInvalidGrant
	} else if !s.sameResource(code.Resource, req.Resource) {
		bad = errWrongResource
	}
	if bad != nil {
		// A failed attempt burns the code too, in its own statement.
		if _, err := s.repo.ConsumeCode(ctx, hash); err != nil {
			if _, ok := errs.AsNotFound(err); !ok {
				return model.TokenResponse{}, err
			}
		}
		return model.TokenResponse{}, bad
	}
	var resp model.TokenResponse
	grantInsertFailed := false
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.creds.LockForOAuth(ctx, code.UserID); err != nil {
			return err
		}
		// Consumed under the client lock, which app:disconnect and app:delete
		// hold while they drop codes and revoke grants: either they took the
		// code first, or the grant below commits before they read the grants.
		clients := []vo.Id{c.ID}
		if code.ResourceClientID != nil {
			clients = append(clients, *code.ResourceClientID)
		}
		if err := s.lockClients(ctx, nil, clients); err != nil {
			if isNotFound(err) {
				return errInvalidGrant
			}
			return err
		}
		if _, err := s.repo.ConsumeCode(ctx, hash); err != nil {
			if _, ok := errs.AsNotFound(err); ok {
				return errInvalidGrant
			}
			return err
		}
		cur, err := s.repo.GetClient(ctx, c.ID)
		if err != nil {
			if isNotFound(err) {
				return errInvalidGrant
			}
			return err
		}
		if code.ApprovalID != nil {
			// The rollback puts the code back, but it can never pass this again:
			// approval ids never repeat, and it expires with CodeTTL.
			ok, err := s.approvalCurrent(ctx, code, cur)
			if err != nil {
				return err
			}
			if !ok {
				return errInvalidGrant
			}
		}
		if code.ResourceClientID != nil {
			// The rollback keeps the code, usable within CodeTTL if the app is
			// ready again.
			if err := s.appStillReadyForToken(ctx, code.UserID, cur, code.Resource, *code.ResourceClientID, *code.ResourceApprovalID); err != nil {
				return err
			}
		}
		// A code issued before an uninstall of another client at this origin
		// must not sign the user in while that deletion is open, a
		// redirect-flow code of an app client included: it reaches the same
		// app server. The rollback keeps the code, usable once the request ends.
		var origins []string
		if code.ApprovalID != nil {
			origins = append(origins, code.RedirectURI)
		}
		if cur.App != nil && !slices.Contains(origins, cur.App.Origin) {
			origins = append(origins, cur.App.Origin)
		}
		for _, o := range origins {
			pending, err := s.repo.HasOpenDataDeletion(ctx, code.UserID, o)
			if err != nil {
				return err
			}
			if pending {
				return errInvalidGrant
			}
		}
		rawRefresh, refreshHash, err := newSecret()
		if err != nil {
			return err
		}
		g := &model.OAuthGrant{ID: vo.NewId(), UserID: code.UserID, ClientID: c.ID, RefreshTokenHash: refreshHash, Scope: code.Scope,
			ApprovalID: code.ApprovalID, CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(GrantIdleTTL)}
		if code.ResourceClientID != nil {
			// Only here: every other grant holds "", as those stored before
			// apps had addresses do, so that both count as one kind.
			g.Resource, g.ResourceClientID, g.ResourceApprovalID = code.Resource, code.ResourceClientID, code.ResourceApprovalID
		}
		if err := s.repo.InsertGrant(ctx, g); err != nil {
			grantInsertFailed = true
			return err
		}
		if code.ApprovalID != nil {
			// approvalCurrent checked that the code's origin is the approved
			// one and the app's current one.
			if err := s.repo.SetConnectedOrigin(ctx, code.UserID, c.ID, code.RedirectURI); err != nil {
				return err
			}
		}
		// The generation captured at approval, not the current one: a reclaim
		// that landed since then must make this write nothing.
		access, ok, err := s.creds.IssueOAuthAccessToken(ctx, code.UserID, g.ID, c.Name, code.Scope, code.CredentialsGeneration, AccessTokenTTL)
		if err != nil {
			return err
		}
		if !ok {
			return errInvalidGrant
		}
		// Re-authorizing a user app replaces the user's earlier connection to
		// it. A global app's client id is shared by every installation, so
		// one user's connections from two of them (two Claude accounts) are
		// separate and stay, up to MaxGlobalGrantsPerUser; so are an embedded
		// app's, one per device it is open on. Either way only connections to
		// the same resource count: an assistant may use one registration for
		// Econumo and for apps.
		var replaced []vo.Id
		if cur.IsGlobal || cur.App != nil {
			replaced, err = s.retireExcessGrants(ctx, code.UserID, c.ID, g.ID, g.Resource, now)
		} else {
			replaced, err = s.repo.RevokeOtherGrants(ctx, code.UserID, c.ID, g.ID, g.Resource, now)
		}
		if err != nil {
			return err
		}
		for _, id := range replaced {
			if err := s.creds.RevokeOAuthGrantTokens(ctx, id); err != nil {
				return err
			}
		}
		resp = tokenResponse(access, rawRefresh, string(code.Scope))
		reqctx.AddLogAttr(ctx, "grant_id", g.ID.String())
		reqctx.AddLogAttr(ctx, "user_id", code.UserID.String())
		return nil
	})
	if err != nil {
		// app:delete removing the client after authentication makes the grant
		// INSERT fail its foreign key. Checked after the rollback: an aborted
		// PostgreSQL transaction runs no further statements.
		if grantInsertFailed && s.clientGone(ctx, c.ID) {
			return model.TokenResponse{}, errInvalidGrant
		}
		return model.TokenResponse{}, err
	}
	reqctx.AddLogAttr(ctx, "client_id", c.ID.String())
	s.housekeeping(ctx, now)
	return resp, nil
}

func (s *Service) approvalCurrent(ctx context.Context, code *model.OAuthAuthorizationCode, c *model.OAuthClient) (bool, error) {
	if c.App == nil || c.App.Origin != code.RedirectURI {
		return false, nil
	}
	in, err := s.repo.GetInstall(ctx, code.UserID, c.ID)
	if isNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return in.State == model.AppInstallApproved && in.ApprovalID != nil && in.ApprovalID.Equal(*code.ApprovalID), nil
}

// approvalStillCurrent refuses an app grant's refresh once its approval was
// replaced or taken away. Called under the user lock; the client share lock
// orders it against an invalidation, which holds the client exclusively.
func (s *Service) approvalStillCurrent(ctx context.Context, g *model.OAuthGrant) error {
	if err := s.repo.ShareLockClient(ctx, g.ClientID); err != nil {
		if isNotFound(err) {
			return errInvalidGrant
		}
		return err
	}
	in, err := s.repo.GetInstall(ctx, g.UserID, g.ClientID)
	if isNotFound(err) {
		return errInvalidGrant
	}
	if err != nil {
		return err
	}
	if in.State != model.AppInstallApproved || in.ApprovalID == nil || !in.ApprovalID.Equal(*g.ApprovalID) {
		return errInvalidGrant
	}
	return nil
}

// resourceStillReady is approvalStillCurrent for an assistant's grant for an
// app. A refusal rotates and revokes nothing, so the connection works again
// once the app does.
func (s *Service) resourceStillReady(ctx context.Context, g *model.OAuthGrant) error {
	err := s.lockClients(ctx, nil, []vo.Id{g.ClientID, *g.ResourceClientID})
	if isNotFound(err) {
		return errInvalidGrant
	}
	if err != nil {
		return err
	}
	client, err := s.repo.GetClient(ctx, g.ClientID)
	if err != nil {
		return err
	}
	return s.appStillReadyForToken(ctx, g.UserID, client, g.Resource, *g.ResourceClientID, *g.ResourceApprovalID)
}

// retireExcessGrants keeps the user's connections of a global app to one
// resource within MaxGlobalGrantsPerUser by revoking the least recently used
// ones, never keepID. It runs under the user row lock, so two exchanges of one
// user cannot both count below the cap.
func (s *Service) retireExcessGrants(ctx context.Context, userID, clientID, keepID vo.Id, resource string, now time.Time) ([]vo.Id, error) {
	all, err := s.repo.ListUnrevokedGrants(ctx, userID)
	if err != nil {
		return nil, err
	}
	var others []model.OAuthGrant
	for _, r := range all {
		if r.Grant.ClientID.Equal(clientID) && r.Grant.Resource == resource && !r.Grant.ID.Equal(keepID) {
			others = append(others, r.Grant)
		}
	}
	excess := len(others) - (MaxGlobalGrantsPerUser - 1)
	if excess <= 0 {
		return nil, nil
	}
	slices.SortStableFunc(others, func(a, b model.OAuthGrant) int { return a.LastUsedAt.Compare(b.LastUsedAt) })
	var retired []vo.Id
	for _, g := range others[:excess] {
		if _, err := s.repo.RevokeGrant(ctx, g.ID, now); err != nil {
			return nil, err
		}
		retired = append(retired, g.ID)
	}
	return retired, nil
}

func tokenResponse(access, refresh, scope string) model.TokenResponse {
	return model.TokenResponse{AccessToken: access, TokenType: "Bearer", ExpiresIn: int(AccessTokenTTL / time.Second), RefreshToken: refresh, Scope: scope}
}

// housekeepingDue elects at most one caller per HousekeepingInterval; the
// first call after start always wins, and a clock stepped backwards counts as
// due so the throttle cannot stall until the old time is reached again.
func (s *Service) housekeepingDue(now time.Time) bool {
	s.hkMu.Lock()
	defer s.hkMu.Unlock()
	if !s.hkLast.IsZero() && !now.Before(s.hkLast) && now.Sub(s.hkLast) < HousekeepingInterval {
		return false
	}
	s.hkLast = now
	return true
}

func (s *Service) housekeeping(ctx context.Context, now time.Time) {
	if !s.housekeepingDue(now) {
		return
	}
	if _, err := s.repo.PurgeExpiredCodes(ctx, now, codePurgeBatch); err != nil {
		slog.WarnContext(ctx, "oauth code purge failed", "err", err)
	}
	if _, err := s.repo.DeleteDeadGrants(ctx, now.Add(-DeadRetention)); err != nil {
		slog.WarnContext(ctx, "oauth grant purge failed", "err", err)
	}
	if _, err := s.creds.PurgeDeadOAuthTokens(ctx, now.Add(-DeadRetention)); err != nil {
		slog.WarnContext(ctx, "oauth access token purge failed", "err", err)
	}
}

func (s *Service) refresh(ctx context.Context, req model.TokenRequest) (model.TokenResponse, error) {
	if req.ClientID == "" {
		return model.TokenResponse{}, errBadClient
	}
	if req.RefreshToken == "" {
		return model.TokenResponse{}, missingParam("refresh_token")
	}
	c, err := s.authenticateClient(ctx, req.ClientID, req.ClientSecret)
	if err != nil {
		return model.TokenResponse{}, err
	}
	// Before the spent-token check, which would revoke the grant on a replay.
	if s.inert(c) || s.excluded(c) {
		return model.TokenResponse{}, errInvalidGrant
	}
	now := s.clock.Now()
	hash := hashSecret(req.RefreshToken)
	g, err := s.repo.GetGrantByRefreshHash(ctx, hash)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return model.TokenResponse{}, s.handleRotatedRefresh(ctx, hash, c.ID, req.Resource, now)
		}
		return model.TokenResponse{}, err
	}
	if !g.ClientID.Equal(c.ID) || !g.IsLive(now) {
		return model.TokenResponse{}, errInvalidGrant
	}
	if !s.sameResource(g.Resource, req.Resource) {
		return model.TokenResponse{}, errWrongResource
	}
	var resp model.TokenResponse
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		gen, err := s.creds.LockForOAuth(ctx, g.UserID)
		if err != nil {
			return err
		}
		if g.ApprovalID != nil {
			if err := s.approvalStillCurrent(ctx, g); err != nil {
				return err
			}
		}
		if g.ResourceClientID != nil {
			if err := s.resourceStillReady(ctx, g); err != nil {
				return err
			}
		}
		rawRefresh, newHash, err := newSecret()
		if err != nil {
			return err
		}
		// Conditional on the presented hash still being current and the grant
		// unrevoked: a concurrent refresh, or a reclaim that won the lock first,
		// makes this match nothing.
		n, err := s.repo.RotateGrant(ctx, g.ID, hash, newHash, now, now.Add(GrantIdleTTL))
		if err != nil {
			return err
		}
		if n == 0 {
			return errInvalidGrant
		}
		if err := s.repo.InsertSpentRefreshHash(ctx, g.ID, hash, now); err != nil {
			return err
		}
		access, ok, err := s.creds.IssueOAuthAccessToken(ctx, g.UserID, g.ID, c.Name, g.Scope, gen, AccessTokenTTL)
		if err != nil {
			return err
		}
		if !ok {
			return errInvalidGrant
		}
		resp = tokenResponse(access, rawRefresh, string(g.Scope))
		return nil
	})
	if err != nil {
		return model.TokenResponse{}, err
	}
	reqctx.AddLogAttr(ctx, "client_id", c.ID.String())
	reqctx.AddLogAttr(ctx, "grant_id", g.ID.String())
	reqctx.AddLogAttr(ctx, "user_id", g.UserID.String())
	s.housekeeping(ctx, now)
	return resp, nil
}

// A refresh token already rotated away, found in the spent table however many
// rotations ago. Only the token rotated away MOST RECENTLY, and only inside
// the grace window, is a concurrent refresh (two processes sharing stored
// credentials) or a retry whose response was lost, so it is only refused.
// Any other spent token, at any age, is circulating somewhere it should not
// (a thief can rotate more than once before the legitimate client retries),
// so the whole grant goes. A request for another resource is refused for that
// alone, as it is with a current token.
func (s *Service) handleRotatedRefresh(ctx context.Context, hash string, clientID vo.Id, resource string, now time.Time) error {
	g, err := s.repo.GetGrantBySpentRefreshHash(ctx, hash)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return errInvalidGrant
		}
		return err
	}
	if !g.ClientID.Equal(clientID) || g.RevokedAt != nil {
		return errInvalidGrant
	}
	if !s.sameResource(g.Resource, resource) {
		return errWrongResource
	}
	latest := g.PrevRefreshTokenHash != nil && *g.PrevRefreshTokenHash == hash
	// Absolute: instance clocks may differ slightly, but a large backward step
	// must not stretch the window and suppress revocation.
	var elapsed time.Duration
	if g.RotatedAt != nil {
		elapsed = now.Sub(*g.RotatedAt)
		if elapsed < 0 {
			elapsed = -elapsed
		}
	}
	if latest && g.RotatedAt != nil && elapsed <= RefreshGrace {
		slog.WarnContext(ctx, "oauth-refresh-reuse", "grant_id", g.ID.String(), "revoked", false)
		return errInvalidGrant
	}
	// Kept while its app is unavailable, as refresh does for the app's own grants.
	if g.ResourceClientID != nil {
		app, err := s.repo.GetClient(ctx, *g.ResourceClientID)
		if errors.Is(err, model.ErrStoredClientUnreadable) {
			slog.WarnContext(ctx, "oauth refresh refused for an unreadable client", "grant_id", g.ID.String(), "err", err)
			return errInvalidGrant
		}
		if isNotFound(err) {
			return errInvalidGrant
		}
		if err != nil {
			return err
		}
		if s.inert(app) || s.excluded(app) {
			return errInvalidGrant
		}
	}
	if _, err := s.revokeGrant(ctx, g.UserID, g.ID, now); err != nil {
		return err
	}
	slog.WarnContext(ctx, "oauth-refresh-reuse", "grant_id", g.ID.String(), "revoked", true)
	return errInvalidGrant
}

func (s *Service) clientGone(ctx context.Context, id vo.Id) bool {
	_, err := s.repo.GetClient(ctx, id)
	_, ok := errs.AsNotFound(err)
	return ok
}

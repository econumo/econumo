package authserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"

func approve(t *testing.T, s *Service, user vo.Id) (clientID, code string) {
	t.Helper()
	c, err := s.Register(ctx, model.ClientRegistrationRequest{ClientName: "Claude", RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.ApproveAuthorization(ctx, user, session, true, authReq(c.ClientID))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(res.RedirectURL)
	return c.ClientID, u.Query().Get("code")
}

func exchange(s *Service, clientID, code string) (model.TokenResponse, error) {
	return s.Token(ctx, model.TokenRequest{GrantType: "authorization_code", ClientID: clientID, Code: code,
		RedirectURI: "https://claude.ai/api/mcp/auth_callback", CodeVerifier: verifier, Resource: testURL + "/mcp"})
}

func wantOAuth(t *testing.T, err error, code string) {
	t.Helper()
	var oe *OAuthError
	if !errors.As(err, &oe) || oe.Code != code {
		t.Fatalf("err = %v, want %s", err, code)
	}
}

func TestExchange(t *testing.T) {
	s, creds, _, user := newTestService(t)
	cid, code := approve(t, s, user)
	tr, err := exchange(s, cid, code)
	if err != nil || tr.AccessToken == "" || tr.RefreshToken == "" || tr.TokenType != "Bearer" || tr.ExpiresIn != 3600 || tr.Scope != "mcp" {
		t.Fatalf("%+v %v", tr, err)
	}
	_, err = exchange(s, cid, code)
	wantOAuth(t, err, "invalid_grant") // single use
	if creds.issued != 1 {
		t.Fatal("reuse must not mint")
	}
}

func TestExchange_Rejections(t *testing.T) {
	s, creds, clock, user := newTestService(t)
	cases := []struct {
		name string
		mut  func(*model.TokenRequest)
		want string
	}{
		{"wrong verifier", func(r *model.TokenRequest) { r.CodeVerifier = strings.Repeat("a", 43) }, "invalid_grant"},
		{"wrong redirect", func(r *model.TokenRequest) { r.RedirectURI = "http://localhost/cb" }, "invalid_grant"},
		{"wrong resource", func(r *model.TokenRequest) { r.Resource = "https://other.test/mcp" }, "invalid_target"},
		{"wrong client", func(r *model.TokenRequest) {
			// Registered, so it authenticates and consumes the code; an unknown id
			// would fail before the code is touched.
			c, err := s.Register(ctx, model.ClientRegistrationRequest{RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"}})
			if err != nil {
				t.Fatal(err)
			}
			r.ClientID = c.ClientID
		}, "invalid_grant"},
	}
	for _, tc := range cases {
		cid, code := approve(t, s, user)
		req := model.TokenRequest{GrantType: "authorization_code", ClientID: cid, Code: code, RedirectURI: "https://claude.ai/api/mcp/auth_callback", CodeVerifier: verifier}
		tc.mut(&req)
		_, err := s.Token(ctx, req)
		if oe := new(OAuthError); !errors.As(err, &oe) || oe.Code != tc.want {
			t.Errorf("%s: %v, want %s", tc.name, err, tc.want)
		}
		if _, err := exchange(s, cid, code); err == nil {
			t.Errorf("%s: a failed attempt must burn the code", tc.name)
		}
	}
	cid, code := approve(t, s, user)
	clock.Advance(CodeTTL + time.Second)
	_, err := exchange(s, cid, code)
	wantOAuth(t, err, "invalid_grant") // expired
	clock.Advance(-CodeTTL - time.Second)
	cid, code = approve(t, s, user)
	creds.gen++ // a reclaim landed between approval and exchange
	_, err = exchange(s, cid, code)
	wantOAuth(t, err, "invalid_grant")
	if list, _ := s.ListConnectedApps(ctx, user); len(list) != 0 {
		t.Fatal("a fenced exchange must not leave a grant")
	}
}

func TestRefresh_RotationGraceAndTheft(t *testing.T) {
	s, creds, clock, user := newTestService(t)
	cid, code := approve(t, s, user)
	first, _ := exchange(s, cid, code)
	refresh := func(rt string) (model.TokenResponse, error) {
		return s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: rt})
	}
	second, err := refresh(first.RefreshToken)
	if err != nil || second.RefreshToken == first.RefreshToken || second.AccessToken == "" {
		t.Fatalf("%+v %v", second, err)
	}
	// concurrent loser within the grace window: rejected, grant survives
	clock.Advance(10 * time.Second)
	_, err = refresh(first.RefreshToken)
	wantOAuth(t, err, "invalid_grant")
	if _, err := refresh(second.RefreshToken); err != nil {
		t.Fatalf("grant must survive a grace-window replay: %v", err)
	}
	// replay after the grace window: theft -> grant revoked with its tokens
	list, _ := s.ListConnectedApps(ctx, user)
	clock.Advance(RefreshGrace + time.Second)
	creds.locked = nil
	_, err = refresh(second.RefreshToken) // second was rotated away by the refresh above
	wantOAuth(t, err, "invalid_grant")
	if l, _ := s.ListConnectedApps(ctx, user); len(l) != 0 {
		t.Fatal("theft must revoke the grant")
	}
	if len(creds.revoked) != 1 || creds.revoked[0].String() != list[0].ID {
		t.Fatalf("revoked tokens of %v", creds.revoked)
	}
	if len(creds.locked) != 1 || !creds.locked[0].Equal(user) {
		t.Fatalf("theft revoke must take the user row lock first: %v", creds.locked)
	}
}

func TestRefresh_ReplayOfOlderTokenRevokesAtAnyAge(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after time.Duration
	}{{"inside grace", 10 * time.Second}, {"after grace", RefreshGrace + time.Second}} {
		t.Run(tc.name, func(t *testing.T) {
			s, creds, clock, user := newTestService(t)
			cid, code := approve(t, s, user)
			r0, _ := exchange(s, cid, code)
			refresh := func(rt string) (model.TokenResponse, error) {
				return s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: rt})
			}
			r1, err := refresh(r0.RefreshToken)
			if err != nil {
				t.Fatal(err)
			}
			r2, err := refresh(r1.RefreshToken)
			if err != nil {
				t.Fatal(err)
			}
			list, _ := s.ListConnectedApps(ctx, user)
			clock.Advance(tc.after)
			creds.locked = nil
			_, err = refresh(r0.RefreshToken)
			wantOAuth(t, err, "invalid_grant")
			if l, _ := s.ListConnectedApps(ctx, user); len(l) != 0 {
				t.Fatal("replay of a token two rotations old must revoke the grant")
			}
			if len(creds.revoked) != 1 || creds.revoked[0].String() != list[0].ID {
				t.Fatalf("revoked tokens of %v", creds.revoked)
			}
			if len(creds.locked) != 1 || !creds.locked[0].Equal(user) {
				t.Fatalf("revoke must take the user row lock first: %v", creds.locked)
			}
			_, err = refresh(r2.RefreshToken)
			wantOAuth(t, err, "invalid_grant")
		})
	}
}

func TestRefresh_GraceOnlyForTheLatestRotatedToken(t *testing.T) {
	s, creds, clock, user := newTestService(t)
	cid, code := approve(t, s, user)
	r0, _ := exchange(s, cid, code)
	refresh := func(rt string) (model.TokenResponse, error) {
		return s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: rt})
	}
	r1, err := refresh(r0.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(10 * time.Second)
	_, err = refresh(r0.RefreshToken)
	wantOAuth(t, err, "invalid_grant")
	if len(creds.revoked) != 0 {
		t.Fatal("a grace-window replay of the latest rotated token must not revoke")
	}
	if _, err := refresh(r1.RefreshToken); err != nil {
		t.Fatalf("grant must survive a grace-window replay: %v", err)
	}
}

func TestRefresh_ReplayAfterBackwardClockStep(t *testing.T) {
	for _, tc := range []struct {
		name    string
		back    time.Duration
		revoked bool
	}{{"back 10 minutes", 10 * time.Minute, true}, {"back 10 seconds", 10 * time.Second, false}} {
		t.Run(tc.name, func(t *testing.T) {
			s, creds, clock, user := newTestService(t)
			cid, code := approve(t, s, user)
			r0, _ := exchange(s, cid, code)
			refresh := func(rt string) (model.TokenResponse, error) {
				return s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: rt})
			}
			r1, err := refresh(r0.RefreshToken)
			if err != nil {
				t.Fatal(err)
			}
			clock.Advance(-tc.back)
			_, err = refresh(r0.RefreshToken)
			wantOAuth(t, err, "invalid_grant")
			list, _ := s.ListConnectedApps(ctx, user)
			if tc.revoked {
				if len(list) != 0 || len(creds.revoked) != 1 {
					t.Fatalf("a replay after a large backward clock step must revoke the grant: %v %v", list, creds.revoked)
				}
				return
			}
			if len(list) != 1 || len(creds.revoked) != 0 {
				t.Fatal("a small backward step stays inside the grace window")
			}
			if _, err := refresh(r1.RefreshToken); err != nil {
				t.Fatalf("grant must survive: %v", err)
			}
		})
	}
}

func TestRefresh_ExpiryAndClientBinding(t *testing.T) {
	s, _, clock, user := newTestService(t)
	cid, code := approve(t, s, user)
	tr, _ := exchange(s, cid, code)
	other, _ := s.Register(ctx, model.ClientRegistrationRequest{RedirectURIs: []string{"https://a.test/cb"}})
	_, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: other.ClientID, RefreshToken: tr.RefreshToken})
	wantOAuth(t, err, "invalid_grant")
	clock.Advance(GrantIdleTTL + time.Hour)
	_, err = s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: tr.RefreshToken})
	wantOAuth(t, err, "invalid_grant")
}

func TestToken_ClientAuth(t *testing.T) {
	s, _, _, user := newTestService(t)
	c, _ := s.Register(ctx, model.ClientRegistrationRequest{RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"}, TokenEndpointAuthMethod: "client_secret_post"})
	res, _ := s.ApproveAuthorization(ctx, user, session, true, authReq(c.ClientID))
	u, _ := url.Parse(res.RedirectURL)
	req := model.TokenRequest{GrantType: "authorization_code", ClientID: c.ClientID, Code: u.Query().Get("code"),
		RedirectURI: "https://claude.ai/api/mcp/auth_callback", CodeVerifier: verifier, ClientSecret: "nope"}
	_, err := s.Token(ctx, req)
	wantOAuth(t, err, "invalid_client")
	var oe *OAuthError
	errors.As(err, &oe)
	if oe.Status != 401 {
		t.Fatal("invalid_client is 401")
	}
	_, err = s.Token(ctx, model.TokenRequest{GrantType: "password"})
	wantOAuth(t, err, "unsupported_grant_type")
}

func TestToken_ConfidentialClientSucceeds(t *testing.T) {
	s, _, _, user := newTestService(t)
	c, err := s.Register(ctx, model.ClientRegistrationRequest{RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"}, TokenEndpointAuthMethod: "client_secret_post"})
	if err != nil || c.ClientSecret == "" {
		t.Fatalf("%+v %v", c, err)
	}
	res, _ := s.ApproveAuthorization(ctx, user, session, true, authReq(c.ClientID))
	u, _ := url.Parse(res.RedirectURL)
	tr, err := s.Token(ctx, model.TokenRequest{GrantType: "authorization_code", ClientID: c.ClientID, ClientSecret: c.ClientSecret,
		Code: u.Query().Get("code"), RedirectURI: "https://claude.ai/api/mcp/auth_callback", CodeVerifier: verifier})
	if err != nil || tr.RefreshToken == "" {
		t.Fatalf("%+v %v", tr, err)
	}
	_, err = s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: c.ClientID, RefreshToken: tr.RefreshToken})
	wantOAuth(t, err, "invalid_client") // refresh needs the secret too
	if _, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: c.ClientID, ClientSecret: c.ClientSecret, RefreshToken: tr.RefreshToken}); err != nil {
		t.Fatal(err)
	}
}

func TestToken_ParameterErrors(t *testing.T) {
	s, _, _, user := newTestService(t)
	cid, code := approve(t, s, user)
	full := model.TokenRequest{GrantType: "authorization_code", ClientID: cid, Code: code, RedirectURI: "https://claude.ai/api/mcp/auth_callback", CodeVerifier: verifier}
	for name, m := range map[string]func(*model.TokenRequest){
		"code":          func(r *model.TokenRequest) { r.Code = "" },
		"redirect_uri":  func(r *model.TokenRequest) { r.RedirectURI = "" },
		"code_verifier": func(r *model.TokenRequest) { r.CodeVerifier = "" },
	} {
		req := full
		m(&req)
		_, err := s.Token(ctx, req)
		wantOAuth(t, err, "invalid_request")
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// None of the rejections above touched the store: the code is still good.
	if _, err := s.Token(ctx, full); err != nil {
		t.Fatalf("a malformed request must not burn the code: %v", err)
	}
	req := full
	req.ClientID = ""
	_, err := s.Token(ctx, req)
	wantOAuth(t, err, "invalid_client")
	_, err = s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid})
	wantOAuth(t, err, "invalid_request")
}

func TestRefresh_ResourceAndScope(t *testing.T) {
	s, _, _, user := newTestService(t)
	cid, code := approve(t, s, user)
	tr, _ := exchange(s, cid, code)
	_, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: tr.RefreshToken, Resource: "https://other.test/mcp"})
	wantOAuth(t, err, "invalid_target")
	// The refusal above leaves the token usable; any requested scope is
	// tolerated and the grant stays mcp.
	tr, err = s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: tr.RefreshToken, Resource: testURL + "/mcp/", Scope: "admin"})
	if err != nil || tr.Scope != "mcp" {
		t.Fatalf("%+v %v", tr, err)
	}
	if _, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: tr.RefreshToken, Scope: "mcp"}); err != nil {
		t.Fatal(err)
	}
}

func TestExchange_ReplacesEarlierGrantForSameClient(t *testing.T) {
	s, creds, _, user := newTestService(t)
	cid, code := approve(t, s, user)
	first, err := exchange(s, cid, code)
	if err != nil {
		t.Fatal(err)
	}
	other, otherCode := approve(t, s, user)
	if _, err := exchange(s, other, otherCode); err != nil {
		t.Fatal(err)
	}
	before, _ := s.repo.ListUnrevokedGrants(ctx, user)
	if len(before) != 2 {
		t.Fatalf("two clients, two grants: %d", len(before))
	}
	firstGrant := before[0].Grant.ID
	if !before[0].Grant.ClientID.Equal(vo.MustParseId(cid)) {
		firstGrant = before[1].Grant.ID
	}

	res, err := s.ApproveAuthorization(ctx, user, session, true, authReq(cid))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(res.RedirectURL)
	if _, err := exchange(s, cid, u.Query().Get("code")); err != nil {
		t.Fatal(err)
	}
	after, _ := s.repo.ListUnrevokedGrants(ctx, user)
	if len(after) != 2 {
		t.Fatalf("re-authorizing must replace, not add: %d grants", len(after))
	}
	for _, g := range after {
		if g.Grant.ID.Equal(firstGrant) {
			t.Fatal("the earlier grant for the same client must be revoked")
		}
	}
	if len(creds.revoked) != 1 || !creds.revoked[0].Equal(firstGrant) {
		t.Fatalf("the replaced grant's access tokens must be revoked: %v", creds.revoked)
	}
	_, err = s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: first.RefreshToken})
	wantOAuth(t, err, "invalid_grant")
}

func TestExchange_GlobalAppKeepsEarlierGrant(t *testing.T) {
	s, creds, clock, user := newTestService(t)
	cid := insertGlobalClient(t, s, clock.Now(), "https://claude.ai/api/mcp/auth_callback").String()
	var tokens []model.TokenResponse
	for range 2 {
		res, err := s.ApproveAuthorization(ctx, user, session, true, authReq(cid))
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(res.RedirectURL)
		tr, err := exchange(s, cid, u.Query().Get("code"))
		if err != nil {
			t.Fatal(err)
		}
		tokens = append(tokens, tr)
	}
	grants, _ := s.repo.ListUnrevokedGrants(ctx, user)
	if len(grants) != 2 {
		t.Fatalf("a global app keeps both connections: %d grants", len(grants))
	}
	if len(creds.revoked) != 0 {
		t.Fatalf("no access tokens may be revoked: %v", creds.revoked)
	}
	for _, tr := range tokens {
		if _, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: tr.RefreshToken}); err != nil {
			t.Fatalf("both connections must keep refreshing: %v", err)
		}
	}
	apps, err := s.ListConnectedApps(ctx, user)
	if err != nil || len(apps) != 2 {
		t.Fatalf("Connected apps lists each connection: %d %v", len(apps), err)
	}
}

func TestExchange_GlobalAppCapsGrantsPerUser(t *testing.T) {
	s, creds, clock, user := newTestService(t)
	cid := insertGlobalClient(t, s, clock.Now(), "https://claude.ai/api/mcp/auth_callback").String()
	connect := func() model.TokenResponse {
		t.Helper()
		res, err := s.ApproveAuthorization(ctx, user, session, true, authReq(cid))
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(res.RedirectURL)
		tr, err := exchange(s, cid, u.Query().Get("code"))
		if err != nil {
			t.Fatal(err)
		}
		clock.Advance(time.Minute)
		return tr
	}
	first := connect()
	second := connect()
	for range MaxGlobalGrantsPerUser - 2 {
		connect()
	}
	// The first connection is used again, so the second is now the stalest.
	first, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: first.RefreshToken})
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Minute)
	connect()

	grants, _ := s.repo.ListUnrevokedGrants(ctx, user)
	if len(grants) != MaxGlobalGrantsPerUser {
		t.Fatalf("grants = %d, want the cap %d", len(grants), MaxGlobalGrantsPerUser)
	}
	if len(creds.revoked) != 1 {
		t.Fatalf("exactly the retired grant's tokens are revoked: %v", creds.revoked)
	}
	_, err = s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: second.RefreshToken})
	wantOAuth(t, err, "invalid_grant")
	if _, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: first.RefreshToken}); err != nil {
		t.Fatalf("the recently used connection must survive: %v", err)
	}
}

func TestExchange_HousekeepingPurgesDeadOAuthTokens(t *testing.T) {
	s, creds, clock, user := newTestService(t)
	cid, code := approve(t, s, user)
	if _, err := exchange(s, cid, code); err != nil {
		t.Fatal(err)
	}
	if len(creds.purged) != 1 || !creds.purged[0].Equal(clock.Now().Add(-DeadRetention)) {
		t.Fatalf("purge cutoff = %v", creds.purged)
	}
}

func refreshWith(s *Service, clientID, refresh string) (model.TokenResponse, error) {
	return s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: clientID, RefreshToken: refresh})
}

func TestRefresh_HousekeepingPurgesDeadRows(t *testing.T) {
	s, creds, clock, user := newTestService(t)
	cid, code := approve(t, s, user)
	tr, err := exchange(s, cid, code)
	if err != nil {
		t.Fatal(err)
	}
	clientID := vo.MustParseId(cid)
	old := clock.Now().Add(-60 * 24 * time.Hour)
	dead := &model.OAuthGrant{ID: vo.NewId(), UserID: user, ClientID: clientID, RefreshTokenHash: "dead-hash",
		CreatedAt: old, LastUsedAt: old, ExpiresAt: old, RevokedAt: &old, Scope: model.TokenScopeMCP}
	if err := s.repo.InsertGrant(ctx, dead); err != nil {
		t.Fatal(err)
	}
	if err := s.repo.InsertCode(ctx, &model.OAuthAuthorizationCode{CodeHash: "stale-code", ClientID: clientID, UserID: user,
		RedirectURI: "x", CodeChallenge: "c", Resource: "r", Scope: model.TokenScopeMCP, CreatedAt: old, ExpiresAt: old}); err != nil {
		t.Fatal(err)
	}
	clock.Advance(HousekeepingInterval)
	purged := len(creds.purged)
	if _, err := refreshWith(s, cid, tr.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if len(creds.purged) != purged+1 || !creds.purged[purged].Equal(clock.Now().Add(-DeadRetention)) {
		t.Fatalf("a refresh must purge dead oauth tokens: %v", creds.purged)
	}
	if _, err := s.repo.GetGrant(ctx, dead.ID); err == nil {
		t.Fatal("a refresh must purge long-dead grants")
	}
	if _, err := s.repo.ConsumeCode(ctx, "stale-code"); err == nil {
		t.Fatal("a refresh must purge expired codes")
	}
}

func TestHousekeeping_ThrottledToOncePerInterval(t *testing.T) {
	s, creds, clock, user := newTestService(t)
	cid, code := approve(t, s, user)
	tr, err := exchange(s, cid, code)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds.purged) != 1 {
		t.Fatalf("the first call always runs: %d", len(creds.purged))
	}
	clock.Advance(HousekeepingInterval - time.Second)
	tr, err = refreshWith(s, cid, tr.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds.purged) != 1 {
		t.Fatalf("a refresh inside the interval must not run housekeeping again: %d", len(creds.purged))
	}
	clock.Advance(time.Second)
	if _, err := refreshWith(s, cid, tr.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if len(creds.purged) != 2 {
		t.Fatalf("a refresh after the interval must run housekeeping: %d", len(creds.purged))
	}
}

func TestHousekeepingDue_RaceFree(t *testing.T) {
	s, _, clock, _ := newTestService(t)
	var wg sync.WaitGroup
	var ran atomic.Int64
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.housekeepingDue(clock.Now()) {
				ran.Add(1)
			}
		}()
	}
	wg.Wait()
	if ran.Load() != 1 {
		t.Fatalf("concurrent callers inside one interval must elect exactly one runner, got %d", ran.Load())
	}
}

func TestHousekeepingDue_ClockStepBackwards(t *testing.T) {
	s, _, clock, _ := newTestService(t)
	if !s.housekeepingDue(clock.Now()) {
		t.Fatal("first call must run")
	}
	clock.Advance(-time.Hour)
	if !s.housekeepingDue(clock.Now()) {
		t.Fatal("a clock stepped backwards must count as due")
	}
	clock.Advance(time.Minute)
	if s.housekeepingDue(clock.Now()) {
		t.Fatal("the throttle must restart from the stepped-back time")
	}
}

func TestRefresh_RevokedByReclaim(t *testing.T) {
	s, _, _, user := newTestService(t)
	cid, code := approve(t, s, user)
	tr, _ := exchange(s, cid, code)
	if n, err := s.RevokeAllForUser(ctx, user); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	_, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: tr.RefreshToken})
	wantOAuth(t, err, "invalid_grant")
}

func TestRefresh_FenceMissLeavesGrantUnrotated(t *testing.T) {
	s, creds, _, user := newTestService(t)
	cid, code := approve(t, s, user)
	tr, _ := exchange(s, cid, code)
	issued := creds.issued
	creds.failFence = true // a reclaim landed after the grant was read
	_, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: tr.RefreshToken})
	wantOAuth(t, err, "invalid_grant")
	if creds.issued != issued {
		t.Fatal("a fenced refresh must not mint")
	}
	creds.failFence = false
	// The failed attempt rolled back its rotation: the presented token is still current.
	if _, err := s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: cid, RefreshToken: tr.RefreshToken}); err != nil {
		t.Fatalf("grant must not have been rotated: %v", err)
	}
}

// The ownership backfill gives an app to its earliest approver; any other user
// who had connected it before keeps a working grant, because exchange and
// refresh never check the owner. Only a new consent is refused.
func TestRefresh_NonOwnerGrantFromBeforeTheMigration(t *testing.T) {
	s, _, clock, db := newTestServiceDB(t)
	a := newUser(t, db, fixture.User{})
	b := newUser(t, db, fixture.User{})
	cid, _ := approve(t, s, a)
	raw, hash, err := newSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := clock.Now()
	if err := s.repo.InsertGrant(ctx, &model.OAuthGrant{ID: vo.NewId(), UserID: b, ClientID: vo.MustParseId(cid),
		RefreshTokenHash: hash, CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(24 * time.Hour), Scope: model.TokenScopeMCP}); err != nil {
		t.Fatal(err)
	}
	tr, err := refreshWith(s, cid, raw)
	if err != nil || tr.RefreshToken == "" || tr.RefreshToken == raw {
		t.Fatalf("a pre-existing non-owner grant must keep refreshing: %+v %v", tr, err)
	}
	if _, err := s.DescribeAuthorization(ctx, b, authReq(cid)); !hasCode(err, errs.CodeAuthServerAppNotYours) {
		t.Fatalf("a new consent by the non-owner must be refused: %v", err)
	}
}

// deletingRepo has app:delete land between client authentication and the grant
// INSERT. On SQLite the test cannot commit the DELETE from another connection,
// so it runs inside the exchange's transaction (giving a real foreign-key
// failure) and GetClient then reports what the committed DELETE would show.
type deletingRepo struct {
	Repository
	commitDelete bool
	gone         bool
}

func (r *deletingRepo) InsertGrant(ctx context.Context, g *model.OAuthGrant) error {
	if _, err := r.Repository.DeleteClient(ctx, g.ClientID); err != nil {
		return err
	}
	r.gone = r.commitDelete
	return r.Repository.InsertGrant(ctx, g)
}

func (r *deletingRepo) GetClient(ctx context.Context, id vo.Id) (*model.OAuthClient, error) {
	if r.gone {
		return nil, errs.NewNotFound("OAuth client not found")
	}
	return r.Repository.GetClient(ctx, id)
}

func TestExchange_ClientDeletedMidExchange(t *testing.T) {
	for _, committed := range []bool{true, false} {
		t.Run(fmt.Sprint("committed=", committed), func(t *testing.T) {
			s, creds, clock, db := newTestServiceDB(t)
			user := newUser(t, db, fixture.User{})
			cid, code := approve(t, s, user)
			racing := NewService(&deletingRepo{Repository: s.repo, commitDelete: committed}, creds, s.tx, clock, nil, testURL)
			_, err := exchange(racing, cid, code)
			if committed {
				wantOAuth(t, err, "invalid_grant")
				return
			}
			var oe *OAuthError
			if err == nil || errors.As(err, &oe) {
				t.Fatalf("a grant INSERT failure with the client still present must surface as is: %v", err)
			}
		})
	}
}

func TestDisconnectApp_CountsOnlyGrantsItRevoked(t *testing.T) {
	s, _, clock, db := newTestServiceDB(t)
	user := newUser(t, db, fixture.User{})
	cid, code := approve(t, s, user)
	if _, err := exchange(s, cid, code); err != nil {
		t.Fatal(err)
	}
	id := vo.MustParseId(cid)
	grants, err := s.liveGrants(ctx, id)
	if err != nil || len(grants) != 1 {
		t.Fatalf("grants %v %v", grants, err)
	}
	// Revoked by a concurrent writer after DisconnectApp read the live list.
	racing := NewService(revokingRepo{Repository: s.repo, grant: grants[0].ID, now: clock.Now()}, &fakeCreds{}, s.tx, clock, nil, testURL)
	n, err := racing.DisconnectApp(ctx, id, nil)
	if err != nil || n != 0 {
		t.Fatalf("DisconnectApp = %d %v, want 0", n, err)
	}
}

type revokingRepo struct {
	Repository
	grant vo.Id
	now   time.Time
}

func (r revokingRepo) RevokeGrant(ctx context.Context, id vo.Id, now time.Time) (int64, error) {
	if _, err := r.Repository.RevokeGrant(ctx, r.grant, r.now); err != nil {
		return 0, err
	}
	return r.Repository.RevokeGrant(ctx, id, now)
}

// peekHookRepo runs after the exchange has read the code and before it takes
// its locks, where app:disconnect used to slip in between consuming the code
// and inserting the grant.
type peekHookRepo struct {
	Repository
	after func()
}

func (r peekHookRepo) GetCode(ctx context.Context, hash string) (*model.OAuthAuthorizationCode, error) {
	c, err := r.Repository.GetCode(ctx, hash)
	r.after()
	return c, err
}

func TestExchange_DisconnectAfterTheCodeIsRead(t *testing.T) {
	for _, perUser := range []bool{false, true} {
		t.Run(fmt.Sprint("perUser=", perUser), func(t *testing.T) {
			s, creds, clock, db := newTestServiceDB(t)
			user := newUser(t, db, fixture.User{})
			cid, code := approve(t, s, user)
			id := vo.MustParseId(cid)
			var only *vo.Id
			if perUser {
				only = &user
			}
			racing := NewService(peekHookRepo{Repository: s.repo, after: func() {
				if _, err := s.DisconnectApp(ctx, id, only); err != nil {
					t.Errorf("disconnect: %v", err)
				}
			}}, creds, s.tx, clock, nil, testURL)
			_, err := exchange(racing, cid, code)
			wantOAuth(t, err, "invalid_grant")
			if grants, err := s.liveGrants(ctx, id); err != nil || len(grants) != 0 {
				t.Fatalf("the app must stay disconnected: %v %v", grants, err)
			}
		})
	}
}

// An app grant refreshes only while its approval is the install's current one;
// a refused refresh rotates nothing and revokes nothing.
func TestRefresh_RefusesReplacedApproval(t *testing.T) {
	for name, replace := range map[string]func(t *testing.T, a appsFixture, notes vo.Id){
		"a new approval id": func(t *testing.T, a appsFixture, notes vo.Id) {
			if _, err := a.db.Raw.ExecContext(ctx, a.db.Rebind(`UPDATE oauth_app_installs SET approval_id = ? WHERE user_id = ? AND client_id = ?`),
				vo.NewId().String(), a.user.String(), notes.String()); err != nil {
				t.Fatal(err)
			}
		},
		"consent required": func(t *testing.T, a appsFixture, notes vo.Id) {
			if _, err := a.db.Raw.ExecContext(ctx, a.db.Rebind(`UPDATE oauth_app_installs SET state = 'consent_required', approved_origin = NULL,
				requested_permissions = NULL, granted_permissions = NULL, approval_id = NULL, approved_at = NULL, launcher_text = ''
				WHERE user_id = ? AND client_id = ?`), a.user.String(), notes.String()); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAppsFixture(t)
			notes := a.approvedNotes(t)
			tr, err := exchangeApp(a.s, notes, notesOrigin, a.issue(t, notes, notesOrigin))
			if err != nil {
				t.Fatal(err)
			}
			if tr, err = refreshWith(a.s, notes.String(), tr.RefreshToken); err != nil || tr.Scope != "app" {
				t.Fatalf("refresh under the current approval = %+v %v", tr, err)
			}
			before, err := a.s.repo.GetGrantByRefreshHash(ctx, hashSecret(tr.RefreshToken))
			if err != nil {
				t.Fatal(err)
			}
			replace(t, a, notes)
			issued := a.creds.issued
			_, err = refreshWith(a.s, notes.String(), tr.RefreshToken)
			wantOAuth(t, err, "invalid_grant")
			after, err := a.s.repo.GetGrant(ctx, before.ID)
			if err != nil || after.RefreshTokenHash != before.RefreshTokenHash || after.RevokedAt != nil || a.creds.issued != issued {
				t.Fatalf("a refused refresh changed the grant or minted a token: %+v %v", after, err)
			}
		})
	}
}

func TestSameResource(t *testing.T) {
	s, _, _, _ := newTestServiceDB(t)
	const own = testURL + "/mcp"
	for _, tc := range []struct {
		stored, presented string
		want              bool
	}{
		{"", "", true},
		{"", own, true},
		{"", own + "/", true},
		{"", checklistsAddress, false},
		{own, "", true},
		{own, own, true},
		{own, own + "/", true},
		{own, checklistsAddress, false},
		{checklistsAddress, "", true},
		{checklistsAddress, checklistsAddress, true},
		{checklistsAddress, checklistsAddress + "/", false},
		{checklistsAddress, "https://Checklists.example/mcp", false},
		{checklistsAddress, own, false},
		{checklistsAddress, notesOrigin + "/mcp", false},
	} {
		if got := s.sameResource(tc.stored, tc.presented); got != tc.want {
			t.Errorf("sameResource(%q, %q) = %v, want %v", tc.stored, tc.presented, got, tc.want)
		}
	}
}

// code is an approved code of client for resource, "" for Econumo itself.
func (f mcpFixture) code(t *testing.T, client, resource string) string {
	t.Helper()
	req := authReq(client)
	if resource != "" {
		req.Resource = resource
		res, err := f.s.DescribeAuthorization(ctx, f.user, req)
		if err != nil {
			t.Fatal(err)
		}
		req.AppApproval = res.AppApproval
	}
	res, err := f.s.ApproveAuthorization(ctx, f.user, session, true, req)
	if err != nil {
		t.Fatal(err)
	}
	return mustCode(t, res.RedirectURL)
}

func (f mcpFixture) exchange(client, code, resource string) (model.TokenResponse, error) {
	return f.s.Token(ctx, model.TokenRequest{GrantType: "authorization_code", ClientID: client, Code: code,
		RedirectURI: claudeCallback, CodeVerifier: verifier, Resource: resource})
}

func (f mcpFixture) refresh(client, token, resource string) (model.TokenResponse, error) {
	return f.s.Token(ctx, model.TokenRequest{GrantType: "refresh_token", ClientID: client, RefreshToken: token, Resource: resource})
}

// connectTo takes a new connection of client to resource and returns its
// tokens and its grant.
func (f mcpFixture) connectTo(t *testing.T, client, resource string) (model.TokenResponse, *model.OAuthGrant) {
	t.Helper()
	tr, err := f.exchange(client, f.code(t, client, resource), resource)
	if err != nil {
		t.Fatal(err)
	}
	g, err := f.s.repo.GetGrantByRefreshHash(ctx, hashSecret(tr.RefreshToken))
	if err != nil {
		t.Fatal(err)
	}
	return tr, g
}

func (f mcpFixture) grantIDs(t *testing.T) []vo.Id {
	t.Helper()
	all, err := f.s.repo.ListUnrevokedGrants(ctx, f.user)
	if err != nil {
		t.Fatal(err)
	}
	var ids []vo.Id
	for _, g := range all {
		ids = append(ids, g.Grant.ID)
	}
	return ids
}

func wantGrants(t *testing.T, f mcpFixture, want ...*model.OAuthGrant) {
	t.Helper()
	got := f.grantIDs(t)
	if len(got) != len(want) {
		t.Fatalf("%d grants, want %d", len(got), len(want))
	}
	for _, g := range want {
		if !slices.ContainsFunc(got, g.ID.Equal) {
			t.Fatalf("the grant for %q is gone", g.Resource)
		}
	}
}

// migratedGrant stores a grant as the migration left the ones issued before
// apps had addresses of their own.
func (f mcpFixture) migratedGrant(t *testing.T, client string) (string, *model.OAuthGrant) {
	t.Helper()
	raw, hash, err := newSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := f.s.clock.Now()
	g := &model.OAuthGrant{ID: vo.NewId(), UserID: f.user, ClientID: vo.MustParseId(client), RefreshTokenHash: hash,
		Scope: model.TokenScopeMCP, CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(GrantIdleTTL)}
	if err := f.s.repo.InsertGrant(ctx, g); err != nil {
		t.Fatal(err)
	}
	return raw, g
}

// addNotes registers a second official app with an MCP server and has the
// user approve and open it.
func (f mcpFixture) addNotes(t *testing.T) (address string) {
	t.Helper()
	m := notesManifest("Notes", false, false)
	m.MCP = "/mcp"
	f.f.serve(notesOrigin, m, nil)
	c, _, err := f.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := approveApp(t, f.s, f.user, session, model.ApproveAppRequest{ID: c.ID.String(), Origin: notesOrigin, Permissions: []string{"read"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.repo.SetConnectedOrigin(ctx, f.user, c.ID, notesOrigin); err != nil {
		t.Fatal(err)
	}
	return notesOrigin + "/mcp"
}

func TestToken_ForApp(t *testing.T) {
	for name, resource := range map[string]string{"with resource": checklistsAddress, "without resource": ""} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			tr, err := f.exchange(f.assistant, f.code(t, f.assistant, checklistsAddress), resource)
			if err != nil || tr.Scope != "app_mcp" || f.creds.scopes[tr.AccessToken] != model.TokenScopeAppMCP {
				t.Fatalf("exchange = %+v %v, token scope %q", tr, err, f.creds.scopes[tr.AccessToken])
			}
			g, err := f.s.repo.GetGrantByRefreshHash(ctx, hashSecret(tr.RefreshToken))
			if err != nil {
				t.Fatal(err)
			}
			if g.Scope != model.TokenScopeAppMCP || g.Resource != checklistsAddress || g.ClientID.String() != f.assistant || g.ApprovalID != nil ||
				g.ResourceClientID == nil || !g.ResourceClientID.Equal(f.app) ||
				g.ResourceApprovalID == nil || g.ResourceApprovalID.String() != f.approval(t) {
				t.Fatalf("grant = %+v", g)
			}
			tr, err = f.refresh(f.assistant, tr.RefreshToken, resource)
			if err != nil || tr.Scope != "app_mcp" || f.creds.scopes[tr.AccessToken] != model.TokenScopeAppMCP {
				t.Fatalf("refresh = %+v %v, token scope %q", tr, err, f.creds.scopes[tr.AccessToken])
			}
		})
	}
}

// A grant for Econumo itself names no resource, whatever its code held, so it
// is one kind with the grants stored before there was a resource.
func TestExchange_OnlyAppMCPGrantsHoldAResource(t *testing.T) {
	f := newMCPFixture(t)
	read := authReq(f.assistant)
	read.Scope = "read"
	res, err := f.s.ApproveAuthorization(ctx, f.user, session, true, read)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.exchange(f.assistant, mustCode(t, res.RedirectURL), testURL+"/mcp"); err != nil {
		t.Fatal(err)
	}
	f.connectTo(t, register(t, f.s, "Codex", claudeCallback).ClientID, "")
	f.connect(t, f.approvedNotes(t), notesOrigin)
	all, err := f.s.repo.ListUnrevokedGrants(ctx, f.user)
	if err != nil {
		t.Fatal(err)
	}
	var scopes []string
	for _, g := range all {
		scopes = append(scopes, string(g.Grant.Scope))
		if g.Grant.Resource != "" || g.Grant.ResourceClientID != nil || g.Grant.ResourceApprovalID != nil {
			t.Errorf("%s grant = %+v", g.Grant.Scope, g.Grant)
		}
	}
	if slices.Sort(scopes); !slices.Equal(scopes, []string{"app", "mcp", "read"}) {
		t.Fatalf("scopes = %v", scopes)
	}
}

func TestToken_WrongResource(t *testing.T) {
	for name, tc := range map[string]struct{ resource, presented string }{
		"app, Econumo's own":       {checklistsAddress, testURL + "/mcp"},
		"app, another app's":       {checklistsAddress, notesOrigin + "/mcp"},
		"app, with trailing slash": {checklistsAddress, checklistsAddress + "/"},
		"Econumo's own, an app's":  {"", checklistsAddress},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			f.addNotes(t)
			code := f.code(t, f.assistant, tc.resource)
			_, err := f.exchange(f.assistant, code, tc.presented)
			wantOAuth(t, err, "invalid_target")
			_, err = f.exchange(f.assistant, code, tc.resource)
			wantOAuth(t, err, "invalid_grant") // burnt
			if f.creds.issued != 0 {
				t.Fatal("a token was issued")
			}

			tr, g := f.connectTo(t, f.assistant, tc.resource)
			_, err = f.refresh(f.assistant, tr.RefreshToken, tc.presented)
			wantOAuth(t, err, "invalid_target")
			wantGrants(t, f, g)
			if _, err := f.refresh(f.assistant, tr.RefreshToken, tc.resource); err != nil {
				t.Fatalf("the refusal must leave the refresh token usable: %v", err)
			}
		})
	}
	t.Run("an unknown refresh token", func(t *testing.T) {
		f := newMCPFixture(t)
		_, err := f.refresh(f.assistant, "never-issued", notesOrigin+"/mcp")
		wantOAuth(t, err, "invalid_grant")
	})
}

// Clients connected before the upgrade send any of these.
func TestRefresh_MigratedGrant(t *testing.T) {
	f := newMCPFixture(t)
	token, _ := f.migratedGrant(t, f.assistant)
	for _, resource := range []string{testURL + "/mcp", testURL + "/mcp/", ""} {
		tr, err := f.refresh(f.assistant, token, resource)
		if err != nil || tr.Scope != "mcp" {
			t.Fatalf("resource %q: %+v %v", resource, tr, err)
		}
		token = tr.RefreshToken
	}
	_, err := f.refresh(f.assistant, token, checklistsAddress)
	wantOAuth(t, err, "invalid_target")
}

// appNotUsable are the ways an approved connection to the app stops being
// usable while its grant and tokens stay as they are.
func appNotUsable() map[string]func(t *testing.T, ctx context.Context, f mcpFixture) error {
	manifest := func(change func(m *model.AppManifest)) func(t *testing.T, ctx context.Context, f mcpFixture) error {
		return func(t *testing.T, ctx context.Context, f mcpFixture) error {
			f.setManifest(t, ctx, change)
			return nil
		}
	}
	return map[string]func(t *testing.T, ctx context.Context, f mcpFixture) error{
		"uninstalled": func(_ *testing.T, ctx context.Context, f mcpFixture) error {
			return f.s.repo.SetInstallUninstalled(ctx, f.user, f.app, f.s.clock.Now())
		},
		"approval replaced": func(_ *testing.T, ctx context.Context, f mcpFixture) error {
			asks := checklistsClient().App.Manifest.Asks(checklistsOrigin)
			return f.s.repo.UpsertApprovedInstall(ctx, newApproval(f.user, f.app, asks, "read", f.s.clock.Now()))
		},
		"consent required": func(_ *testing.T, ctx context.Context, f mcpFixture) error {
			_, err := f.s.repo.RequireUserConsent(ctx, f.user, f.s.clock.Now())
			return err
		},
		"not opened at its origin": func(_ *testing.T, ctx context.Context, f mcpFixture) error {
			return f.s.repo.SetConnectedOrigin(ctx, f.user, f.app, notesOrigin)
		},
		"data deletion open": func(_ *testing.T, ctx context.Context, f mcpFixture) error {
			now := f.s.clock.Now()
			return f.s.repo.InsertDataDeletion(ctx, model.AppDataDeletion{ID: vo.NewId(), ClientID: f.app, UserID: f.user, Issuer: testURL,
				Origin: checklistsOrigin, URL: checklistsOrigin + deletePath, Reason: model.AppDataDeletionUninstalled,
				NextAttemptAt: now, ClaimedUntil: now, CreatedAt: now})
		},
		"address changed":  manifest(func(m *model.AppManifest) { m.MCP = "/other" }),
		"address removed":  manifest(func(m *model.AppManifest) { m.MCP = "" }),
		"another server's": manifest(func(m *model.AppManifest) { m.Issuers = []string{otherServer} }),
		"apps off": func(_ *testing.T, _ context.Context, f mcpFixture) error {
			f.s.SetAppsEnabled(false)
			return nil
		},
		"two apps at the address": func(_ *testing.T, ctx context.Context, f mcpFixture) error {
			c, err := f.s.repo.GetClient(ctx, f.app)
			if err != nil {
				return err
			}
			c.ID = vo.NewId()
			if err := f.s.repo.InsertClient(ctx, c); err != nil {
				return err
			}
			_, err = f.s.repo.SetClientApp(ctx, c.ID, *c.App, nil, true)
			return err
		},
		"the assistant is an app now": func(_ *testing.T, ctx context.Context, f mcpFixture) error {
			app := model.OAuthClientApp{Origin: notesOrigin, Manifest: notesManifest("Notes", false, false)}
			_, err := f.s.repo.SetClientApp(ctx, vo.MustParseId(f.assistant), app, nil, true)
			return err
		},
		"app deleted": func(_ *testing.T, ctx context.Context, f mcpFixture) error {
			_, err := f.s.repo.DeleteClient(ctx, f.app)
			return err
		},
		"assistant deleted": func(_ *testing.T, ctx context.Context, f mcpFixture) error {
			_, err := f.s.repo.DeleteClient(ctx, vo.MustParseId(f.assistant))
			return err
		},
	}
}

// The app must be the one the user approved and usable, at the exchange and at
// every refresh. Each change lands just before the user lock and is undone
// with the refused transaction: the code or refresh token then works, so a
// passing condition costs the user nothing.
func TestToken_AppNotUsable(t *testing.T) {
	for name, change := range appNotUsable() {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			refused := func(call func() (model.TokenResponse, error)) model.TokenResponse {
				t.Helper()
				issued := f.creds.issued
				f.creds.onLock = func(ctx context.Context) {
					if err := change(t, ctx, f); err != nil {
						t.Error(err)
					}
				}
				_, err := call()
				wantOAuth(t, err, "invalid_grant")
				if f.creds.issued != issued || len(f.creds.revoked) != 0 {
					t.Fatalf("issued %d tokens, revoked those of %v", f.creds.issued-issued, f.creds.revoked)
				}
				f.creds.onLock = nil
				f.s.SetAppsEnabled(true)
				tr, err := call()
				if err != nil {
					t.Fatalf("once the app is usable again: %v", err)
				}
				return tr
			}
			code := f.code(t, f.assistant, checklistsAddress)
			tr := refused(func() (model.TokenResponse, error) { return f.exchange(f.assistant, code, checklistsAddress) })
			refused(func() (model.TokenResponse, error) {
				return f.refresh(f.assistant, tr.RefreshToken, checklistsAddress)
			})
		})
	}
}

// One registration serves several servers: a new connection replaces only the
// one to the same server.
func TestExchange_ReplacesPerResource(t *testing.T) {
	f := newMCPFixture(t)
	notes := f.addNotes(t)
	_, migrated := f.migratedGrant(t, f.assistant)
	_, app := f.connectTo(t, f.assistant, checklistsAddress)
	_, other := f.connectTo(t, f.assistant, notes)
	wantGrants(t, f, migrated, app, other)

	_, app2 := f.connectTo(t, f.assistant, checklistsAddress)
	wantGrants(t, f, migrated, app2, other)
	_, own := f.connectTo(t, f.assistant, "")
	wantGrants(t, f, own, app2, other)
	_, own2 := f.connectTo(t, f.assistant, testURL+"/mcp")
	wantGrants(t, f, own2, app2, other)
	if want := []vo.Id{app.ID, migrated.ID, own.ID}; !slices.EqualFunc(f.creds.revoked, want, vo.Id.Equal) {
		t.Fatalf("tokens revoked of %v, want %v", f.creds.revoked, want)
	}
}

func TestExchange_CapPerResource(t *testing.T) {
	f := newMCPFixture(t)
	clock := f.s.clock.(*fixedClock)
	global := insertGlobalClient(t, f.s, clock.Now(), claudeCallback).String()
	_, migrated := f.migratedGrant(t, global)
	clock.Advance(time.Minute)
	_, app := f.connectTo(t, global, checklistsAddress)
	for range MaxGlobalGrantsPerUser - 1 {
		clock.Advance(time.Second)
		f.connectTo(t, global, "")
		f.connectTo(t, global, checklistsAddress)
	}
	if n := len(f.grantIDs(t)); n != 2*MaxGlobalGrantsPerUser || len(f.creds.revoked) != 0 {
		t.Fatalf("%d grants, tokens revoked of %v", n, f.creds.revoked)
	}
	// The app's oldest grant is newer than Econumo's, so a shared count would
	// retire the wrong one.
	f.connectTo(t, global, checklistsAddress)
	f.connectTo(t, global, "")
	if want := []vo.Id{app.ID, migrated.ID}; !slices.EqualFunc(f.creds.revoked, want, vo.Id.Equal) {
		t.Fatalf("tokens revoked of %v, want %v", f.creds.revoked, want)
	}
	if n := len(f.grantIDs(t)); n != 2*MaxGlobalGrantsPerUser {
		t.Fatalf("%d grants", n)
	}
}

// A spent token of an app grant is a replay like any other; one sent for
// another server is refused for that before it counts as one.
func TestRefresh_SpentTokenPerResource(t *testing.T) {
	for name, tc := range map[string]struct{ resource, other string }{
		"app":           {checklistsAddress, testURL + "/mcp"},
		"Econumo's own": {"", checklistsAddress},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			first, g := f.connectTo(t, f.assistant, tc.resource)
			second, err := f.refresh(f.assistant, first.RefreshToken, tc.resource)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.refresh(f.assistant, first.RefreshToken, tc.resource)
			wantOAuth(t, err, "invalid_grant")
			wantGrants(t, f, g) // inside the grace window

			f.s.clock.(*fixedClock).Advance(RefreshGrace + time.Second)
			_, err = f.refresh(f.assistant, first.RefreshToken, tc.other)
			wantOAuth(t, err, "invalid_target")
			wantGrants(t, f, g)
			_, err = f.refresh(f.assistant, first.RefreshToken, tc.resource)
			wantOAuth(t, err, "invalid_grant")
			wantGrants(t, f)
			_, err = f.refresh(f.assistant, second.RefreshToken, tc.resource)
			wantOAuth(t, err, "invalid_grant")
		})
	}
}

// While the app is unavailable its grants are kept as they are, so a replay is
// refused but revokes nothing, as for the app's own grants.
func TestRefresh_SpentTokenWhileAppUnavailable(t *testing.T) {
	for name, set := range map[string]func(t *testing.T, f mcpFixture, available bool){
		"apps off": func(_ *testing.T, f mcpFixture, available bool) { f.s.SetAppsEnabled(available) },
		"another server's": func(t *testing.T, f mcpFixture, available bool) {
			f.setManifest(t, ctx, func(m *model.AppManifest) {
				m.Issuers = nil
				if !available {
					m.Issuers = []string{otherServer}
				}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			first, g := f.connectTo(t, f.assistant, checklistsAddress)
			if _, err := f.refresh(f.assistant, first.RefreshToken, ""); err != nil {
				t.Fatal(err)
			}
			f.s.clock.(*fixedClock).Advance(RefreshGrace + time.Second)
			set(t, f, false)
			_, err := f.refresh(f.assistant, first.RefreshToken, "")
			wantOAuth(t, err, "invalid_grant")
			wantGrants(t, f, g)
			set(t, f, true)
			_, err = f.refresh(f.assistant, first.RefreshToken, "")
			wantOAuth(t, err, "invalid_grant")
			wantGrants(t, f)
		})
	}
}

// An unreadable app is unavailable like any other: a replay is refused, revokes
// nothing and leaves a warning for the operator.
func TestRefresh_SpentTokenWhileAppUnreadable(t *testing.T) {
	f := newMCPFixture(t)
	first, g := f.connectTo(t, f.assistant, checklistsAddress)
	if _, err := f.refresh(f.assistant, first.RefreshToken, ""); err != nil {
		t.Fatal(err)
	}
	f.s.clock.(*fixedClock).Advance(RefreshGrace + time.Second)
	f.db.Exec(t, f.db.Rebind(`UPDATE oauth_apps SET manifest = '{not json' WHERE client_id = ?`), f.app.String())
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	_, err := f.refresh(f.assistant, first.RefreshToken, "")
	wantOAuth(t, err, "invalid_grant")
	wantGrants(t, f, g)
	if out := log.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, g.ID.String()) {
		t.Fatalf("log = %q", out)
	}
}

func TestToken_ForAppLocks(t *testing.T) {
	f := newMCPFixture(t)
	code := f.code(t, f.assistant, checklistsAddress)
	want := []string{"share " + f.assistant, "share " + f.app.String()}
	slices.Sort(want)
	want = append([]string{"user"}, want...)
	var locks []string
	f.s.repo = lockSpyRepo{Repository: f.s.repo, locks: &locks}
	f.creds.onLock = func(context.Context) { locks = append(locks, "user") }
	tr, err := f.exchange(f.assistant, code, checklistsAddress)
	if err != nil || !slices.Equal(locks, want) {
		t.Fatalf("exchange: %v %v, want %v", locks, err, want)
	}
	locks = nil
	if _, err := f.refresh(f.assistant, tr.RefreshToken, checklistsAddress); err != nil || !slices.Equal(locks, want) {
		t.Fatalf("refresh: %v %v, want %v", locks, err, want)
	}
}

// connected_origin says that the app itself signed the user in.
func TestExchange_ForAppLeavesConnectedOrigin(t *testing.T) {
	f := newMCPFixture(t)
	code := f.code(t, f.assistant, checklistsAddress)
	f.s.repo = noConnectRepo{Repository: f.s.repo, t: t}
	if _, err := f.exchange(f.assistant, code, checklistsAddress); err != nil {
		t.Fatal(err)
	}
}

type noConnectRepo struct {
	Repository
	t *testing.T
}

func (r noConnectRepo) SetConnectedOrigin(context.Context, vo.Id, vo.Id, string) error {
	r.t.Error("connected_origin written")
	return nil
}

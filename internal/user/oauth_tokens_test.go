package user_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	appuser "github.com/econumo/econumo/internal/user"
)

const oauthTestEmail = "auth@econumo.test"

type fakeGrantRevoker struct{ users []vo.Id }

func (f *fakeGrantRevoker) RevokeAllForUser(_ context.Context, id vo.Id) (int64, error) {
	f.users = append(f.users, id)
	return 1, nil
}

func issueOAuth(t *testing.T, svc *appuser.Service, uid, grantID vo.Id) string {
	t.Helper()
	return issueOAuthScope(t, svc, uid, grantID, model.TokenScopeMCP)
}

func issueOAuthScope(t *testing.T, svc *appuser.Service, uid, grantID vo.Id, scope model.TokenScope) string {
	t.Helper()
	ctx := context.Background()
	gen, err := svc.LockForOAuth(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	raw, ok, err := svc.IssueOAuthAccessToken(ctx, uid, grantID, "Claude", scope, gen, time.Hour)
	if err != nil || !ok {
		t.Fatalf("issue = %v %v", ok, err)
	}
	return raw
}

func TestIssueOAuthAccessToken_AuthenticatesWithMCPScope(t *testing.T) {
	svc, tokens, clk, uid := newAuthEnv(t)
	ctx := context.Background()
	grantID := vo.NewId()

	raw := issueOAuth(t, svc, uid, grantID)
	if !strings.HasPrefix(raw, "eco_oat_") {
		t.Fatalf("token prefix = %q", raw)
	}
	p, err := svc.Authenticate(ctx, raw)
	if err != nil || p.Scope != model.TokenScopeMCP || !p.UserID.Equal(uid) {
		t.Fatalf("auth = %+v %v", p, err)
	}
	rows, err := tokens.ListByUser(ctx, uid, model.TokenKindOAuth)
	if err != nil || len(rows) != 1 || rows[0].GrantID == nil || !rows[0].GrantID.Equal(grantID) {
		t.Fatalf("rows = %+v %v", rows, err)
	}

	// The expiry is fixed at issue time; use slides it for sessions only.
	clk.now = clk.now.Add(30 * time.Minute)
	if _, err := svc.Authenticate(ctx, raw); err != nil {
		t.Fatalf("token must still be live at 30m: %v", err)
	}
	clk.now = authT0.Add(61 * time.Minute)
	if _, err := svc.Authenticate(ctx, raw); err == nil {
		t.Fatal("oauth token must expire after 1h")
	}
}

func TestIssueOAuthAccessToken_FencedByGeneration(t *testing.T) {
	svc, _, _, uid := newAuthEnv(t)
	ctx := context.Background()
	gen, err := svc.LockForOAuth(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AdminChangePassword(ctx, oauthTestEmail, "n3w-Secret!"); err != nil {
		t.Fatal(err)
	}
	raw, ok, err := svc.IssueOAuthAccessToken(ctx, uid, vo.NewId(), "Claude", model.TokenScopeMCP, gen, time.Hour)
	if err != nil || ok || raw != "" {
		t.Fatalf("stale generation must mint nothing, raw=%q ok=%v err=%v", raw, ok, err)
	}
}

func TestLockForOAuth_ReturnsGenerationAndNotFound(t *testing.T) {
	svc, _, _, uid := newAuthEnv(t)
	ctx := context.Background()
	want, err := svc.LockForOAuth(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.LockForOAuth(ctx, uid)
	if err != nil || got != want {
		t.Fatalf("LockForOAuth = %d %v, want %d", got, err, want)
	}
	if _, err := svc.LockForOAuth(ctx, vo.NewId()); err == nil {
		t.Fatal("unknown user must fail")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("want NotFound, got %v", err)
	}
}

func TestRevokeOAuthGrantTokens(t *testing.T) {
	svc, _, _, uid := newAuthEnv(t)
	ctx := context.Background()
	grantID, otherGrant := vo.NewId(), vo.NewId()
	raw := issueOAuth(t, svc, uid, grantID)
	other := issueOAuth(t, svc, uid, otherGrant)

	if err := svc.RevokeOAuthGrantTokens(ctx, grantID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, raw); err == nil {
		t.Fatal("revoked grant token still authenticates")
	}
	if _, err := svc.Authenticate(ctx, other); err != nil {
		t.Fatalf("another grant's token must survive: %v", err)
	}
}

func TestReclaimAndDeactivate_RevokeOAuthCredentials(t *testing.T) {
	svc, _, _, uid := newAuthEnv(t)
	ctx := context.Background()
	rev := &fakeGrantRevoker{}
	svc.SetMCPGrantRevoker(rev)
	raw := issueOAuth(t, svc, uid, vo.NewId())

	if err := svc.AdminChangePassword(ctx, oauthTestEmail, "n3w-Secret!"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, raw); err == nil {
		t.Fatal("reclaim must revoke oauth tokens")
	}
	if len(rev.users) != 1 || !rev.users[0].Equal(uid) {
		t.Fatalf("reclaim must revoke grants, got %v", rev.users)
	}

	raw = issueOAuth(t, svc, uid, vo.NewId())
	if err := svc.AdminDeactivate(ctx, oauthTestEmail); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, raw); err == nil {
		t.Fatal("deactivate must revoke oauth tokens")
	}
	if len(rev.users) != 2 {
		t.Fatalf("deactivate must revoke grants, got %v", rev.users)
	}
}

func TestUpdatePassword_KeepsOAuthCredentials(t *testing.T) {
	svc, tokens, _, uid := newAuthEnv(t)
	ctx := context.Background()
	rev := &fakeGrantRevoker{}
	svc.SetMCPGrantRevoker(rev)
	exp := authT0.Add(appuser.SessionTTL)
	sess := seedToken(t, tokens, uid, model.TokenKindSession, "eco_ses_oauth-keep", &exp)
	raw := issueOAuth(t, svc, uid, vo.NewId())

	if _, err := svc.UpdatePassword(ctx, uid, sess, model.UpdatePasswordRequest{
		OldPassword: "secretpass", NewPassword: "next-secret",
	}); err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	if _, err := svc.Authenticate(ctx, raw); err != nil {
		t.Fatalf("update-password must keep oauth tokens: %v", err)
	}
	if len(rev.users) != 0 {
		t.Fatal("update-password must keep grants")
	}
}

func TestIsTokenLive(t *testing.T) {
	svc, tokens, clk, uid := newAuthEnv(t)
	ctx := context.Background()
	exp := authT0.Add(time.Hour)
	live := seedToken(t, tokens, uid, model.TokenKindSession, "eco_ses_live-check", &exp)
	revoked := seedToken(t, tokens, uid, model.TokenKindSession, "eco_ses_revoked-check", &exp)
	if err := tokens.Revoke(ctx, revoked, authT0); err != nil {
		t.Fatal(err)
	}
	other, err := svc.AdminCreateUser(ctx, "Other", "other-live@econumo.test", "secretpass")
	if err != nil {
		t.Fatal(err)
	}
	foreign := seedToken(t, tokens, other, model.TokenKindSession, "eco_ses_foreign-check", &exp)

	for name, tc := range map[string]struct {
		id   vo.Id
		want bool
	}{
		"live": {live, true}, "revoked": {revoked, false}, "foreign": {foreign, false}, "unknown": {vo.NewId(), false},
	} {
		got, err := svc.IsTokenLive(ctx, uid, tc.id)
		if err != nil || got != tc.want {
			t.Errorf("%s: %v %v, want %v", name, got, err, tc.want)
		}
	}
	clk.now = exp.Add(time.Second)
	if got, err := svc.IsTokenLive(ctx, uid, live); err != nil || got {
		t.Fatalf("expired: %v %v", got, err)
	}
}

func TestOAuthTokenGrant(t *testing.T) {
	svc, tokens, clk, uid := newAuthEnv(t)
	ctx := context.Background()
	oauthID := func(grant vo.Id) vo.Id {
		t.Helper()
		rows, err := tokens.ListByUser(ctx, uid, model.TokenKindOAuth)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.GrantID != nil && r.GrantID.Equal(grant) {
				return r.ID
			}
		}
		t.Fatalf("no token for grant %s", grant)
		return vo.Id{}
	}
	grant, revokedGrant := vo.NewId(), vo.NewId()
	issueOAuth(t, svc, uid, grant)
	issueOAuth(t, svc, uid, revokedGrant)
	live, revoked := oauthID(grant), oauthID(revokedGrant)
	if err := svc.RevokeOAuthGrantTokens(ctx, revokedGrant); err != nil {
		t.Fatal(err)
	}
	exp := authT0.Add(appuser.SessionTTL)
	sess := seedToken(t, tokens, uid, model.TokenKindSession, "eco_ses_grant-check", &exp)
	pat := seedToken(t, tokens, uid, model.TokenKindPersonal, "eco_pat_grant-check", &exp)
	other, err := svc.AdminCreateUser(ctx, "Other", "other-grant@econumo.test", "secretpass")
	if err != nil {
		t.Fatal(err)
	}

	got, ok, err := svc.OAuthTokenGrant(ctx, uid, live)
	if err != nil || !ok || !got.Equal(grant) {
		t.Fatalf("live: %v %v %v", got, ok, err)
	}
	for _, c := range []struct {
		name        string
		user, token vo.Id
	}{
		{"revoked", uid, revoked},
		{"another user's", other, live},
		{"a session", uid, sess},
		{"a personal token", uid, pat},
		{"unknown", uid, vo.NewId()},
		{"no token", uid, vo.Id{}},
	} {
		if got, ok, err := svc.OAuthTokenGrant(ctx, c.user, c.token); err != nil || ok || !got.IsZero() {
			t.Errorf("%s: %v %v %v", c.name, got, ok, err)
		}
	}
	clk.now = authT0.Add(61 * time.Minute)
	if _, ok, err := svc.OAuthTokenGrant(ctx, uid, live); err != nil || ok {
		t.Fatalf("expired: %v %v", ok, err)
	}
}

func TestPurgeDeadOAuthTokens(t *testing.T) {
	svc, tokens, clk, uid := newAuthEnv(t)
	ctx := context.Background()
	oldSessionExp := authT0.Add(-40 * 24 * time.Hour)
	oldSession := seedToken(t, tokens, uid, model.TokenKindSession, "eco_ses_old-dead", &oldSessionExp)
	issueOAuth(t, svc, uid, vo.NewId()) // expires authT0+1h
	revokedGrant := vo.NewId()
	issueOAuth(t, svc, uid, revokedGrant)
	if err := svc.RevokeOAuthGrantTokens(ctx, revokedGrant); err != nil {
		t.Fatal(err)
	}
	clk.now = authT0.Add(40 * 24 * time.Hour)
	fresh := issueOAuth(t, svc, uid, vo.NewId())

	n, err := svc.PurgeDeadOAuthTokens(ctx, clk.now.Add(-30*24*time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("purged %d %v, want the expired and the revoked oauth token", n, err)
	}
	rows, _ := tokens.ListByUser(ctx, uid, model.TokenKindOAuth)
	if len(rows) != 1 {
		t.Fatalf("oauth rows left = %d, want 1", len(rows))
	}
	if _, err := svc.Authenticate(ctx, fresh); err != nil {
		t.Fatalf("a live oauth token must survive: %v", err)
	}
	if _, err := tokens.GetByID(ctx, oldSession); err != nil {
		t.Fatalf("sessions are not the oauth purge's to delete: %v", err)
	}
}

func TestIssueOAuthAccessToken_ReadScope(t *testing.T) {
	svc, _, _, uid := newAuthEnv(t)
	ctx := context.Background()
	gen, err := svc.LockForOAuth(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	raw, ok, err := svc.IssueOAuthAccessToken(ctx, uid, vo.NewId(), "Share", model.TokenScopeRead, gen, time.Hour)
	if err != nil || !ok {
		t.Fatalf("issue = %v %v", ok, err)
	}
	p, err := svc.Authenticate(ctx, raw)
	if err != nil || p.Scope != model.TokenScopeRead {
		t.Fatalf("auth = %+v %v", p, err)
	}
	if _, _, err := svc.IssueOAuthAccessToken(ctx, uid, vo.NewId(), "x", model.TokenScopeFull, gen, time.Hour); err == nil {
		t.Fatal("full scope must be refused")
	}
}

func TestLookupOAuthToken(t *testing.T) {
	ctx := context.Background()
	grant := vo.NewId()
	seed := func(t *testing.T) (*deletionEnv, string) {
		t.Helper()
		e := newDeletionEnv(t)
		return e, issueOAuthScope(t, e.svc, e.uid, grant, model.TokenScopeAppMCP)
	}

	t.Run("live", func(t *testing.T) {
		e, raw := seed(t)
		rows, err := e.tokens.ListByUser(ctx, e.uid, model.TokenKindOAuth)
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows = %+v %v", rows, err)
		}
		longAgo := authT0.Add(-48 * time.Hour)
		e.setLastActive(t, longAgo)
		e.clk.now = authT0.Add(30 * time.Minute) // a use would be recorded
		info, ok, err := e.svc.LookupOAuthToken(ctx, raw)
		if err != nil || !ok || !info.TokenID.Equal(rows[0].ID) || !info.UserID.Equal(e.uid) || !info.GrantID.Equal(grant) ||
			info.Scope != model.TokenScopeAppMCP || !info.LastUsedAt.Equal(authT0) || !info.ExpiresAt.Equal(authT0.Add(time.Hour)) {
			t.Fatalf("info = %+v %v %v", info, ok, err)
		}
		after, err := e.tokens.GetByID(ctx, info.TokenID)
		if err != nil || !after.LastUsedAt.Equal(authT0) {
			t.Fatalf("a lookup wrote the token: %+v %v", after, err)
		}
		if got := e.state(t).LastActiveAt; got == nil || !got.Equal(longAgo) {
			t.Fatalf("a lookup stamped activity: %v, was %v", got, longAgo)
		}
	})

	for name, tc := range map[string]struct {
		change func(t *testing.T, e *deletionEnv)
		raw    string // "" = the issued token
	}{
		"expired": {change: func(_ *testing.T, e *deletionEnv) { e.clk.now = authT0.Add(time.Hour) }},
		"revoked": {change: func(t *testing.T, e *deletionEnv) {
			if err := e.svc.RevokeOAuthGrantTokens(ctx, grant); err != nil {
				t.Fatal(err)
			}
		}},
		"deactivated user": {change: func(t *testing.T, e *deletionEnv) {
			if err := e.svc.AdminDeactivate(ctx, oauthTestEmail); err != nil {
				t.Fatal(err)
			}
		}},
		"user marked for deletion": {change: func(t *testing.T, e *deletionEnv) {
			if err := e.svc.AdminMarkDeleted(ctx, oauthTestEmail); err != nil {
				t.Fatal(err)
			}
		}},
		"a session": {raw: "eco_ses_lookup", change: func(t *testing.T, e *deletionEnv) {
			exp := authT0.Add(appuser.SessionTTL)
			seedToken(t, e.tokens, e.uid, model.TokenKindSession, "eco_ses_lookup", &exp)
		}},
		"a personal token": {raw: "eco_pat_lookup", change: func(t *testing.T, e *deletionEnv) {
			seedToken(t, e.tokens, e.uid, model.TokenKindPersonal, "eco_pat_lookup", nil)
		}},
		"unknown": {raw: "eco_oat_unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			e, raw := seed(t)
			if tc.change != nil {
				tc.change(t, e)
			}
			if tc.raw != "" {
				raw = tc.raw
			}
			if info, ok, err := e.svc.LookupOAuthToken(ctx, raw); err != nil || ok || info != (model.OAuthTokenInfo{}) {
				t.Fatalf("info = %+v %v %v", info, ok, err)
			}
		})
	}
}

func TestTouchOAuthToken(t *testing.T) {
	ctx := context.Background()
	e := newDeletionEnv(t)
	grant := vo.NewId()
	raw := issueOAuthScope(t, e.svc, e.uid, grant, model.TokenScopeAppMCP)
	touch := func(want bool) model.OAuthTokenInfo {
		t.Helper()
		info, ok, err := e.svc.LookupOAuthToken(ctx, raw)
		if err != nil || !ok {
			t.Fatalf("lookup = %v %v", ok, err)
		}
		if !want {
			if err := e.svc.RevokeOAuthGrantTokens(ctx, grant); err != nil {
				t.Fatal(err)
			}
		}
		if live, err := e.svc.TouchOAuthToken(ctx, info); err != nil || live != want {
			t.Fatalf("live = %v %v, want %v", live, err, want)
		}
		return info
	}
	longAgo := authT0.Add(-48 * time.Hour) // activity is stamped once a day
	e.setLastActive(t, longAgo)
	wantUse := func(id vo.Id, at, active time.Time) {
		t.Helper()
		row, err := e.tokens.GetByID(ctx, id)
		if err != nil || !row.LastUsedAt.Equal(at) || row.ExpiresAt == nil || !row.ExpiresAt.Equal(authT0.Add(time.Hour)) {
			t.Fatalf("token = %+v %v, want last use %v and the first expiry", row, err, at)
		}
		if got := e.state(t).LastActiveAt; got == nil || !got.Equal(active) {
			t.Fatalf("last activity = %v, want %v", got, active)
		}
	}

	e.clk.now = authT0.Add(model.TouchInterval - time.Second)
	id := touch(true).TokenID
	wantUse(id, authT0, longAgo)
	e.clk.now = authT0.Add(model.TouchInterval)
	touch(true)
	wantUse(id, e.clk.now, e.clk.now)

	e.clk.now = e.clk.now.Add(model.TouchInterval)
	touch(false)
	if row, err := e.tokens.GetByID(ctx, id); err != nil || row.RevokedAt == nil || !row.LastUsedAt.Equal(authT0.Add(model.TouchInterval)) {
		t.Fatalf("a touch wrote the revoked token: %+v %v", row, err)
	}
}

// An app's own MCP server receives these tokens: here they must neither sign
// anyone in nor leave a trace.
func TestAuthenticate_RefusesAppMCPBeforeAnyWrite(t *testing.T) {
	ctx := context.Background()
	e := newDeletionEnv(t)
	raw := issueOAuthScope(t, e.svc, e.uid, vo.NewId(), model.TokenScopeAppMCP)
	longAgo := authT0.Add(-48 * time.Hour)
	e.setLastActive(t, longAgo)
	e.clk.now = authT0.Add(30 * time.Minute)
	if _, err := e.svc.Authenticate(ctx, raw); !isUnauthorized(err) || err.Error() != "Invalid access token" {
		t.Fatalf("err = %v", err)
	}
	rows, err := e.tokens.ListByUser(ctx, e.uid, model.TokenKindOAuth)
	if err != nil || len(rows) != 1 || !rows[0].LastUsedAt.Equal(authT0) {
		t.Fatalf("tokens = %+v %v", rows, err)
	}
	if got := e.state(t).LastActiveAt; got == nil || !got.Equal(longAgo) {
		t.Fatalf("last activity = %v, want %v", got, longAgo)
	}
}

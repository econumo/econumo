package authserver

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const appChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"

func appCodeReq(id vo.Id, origin string) model.IssueAppCodeRequest {
	return model.IssueAppCodeRequest{ID: id.String(), CodeChallenge: appChallenge, Origin: origin}
}

func (a appsFixture) approvedNotes(t *testing.T) vo.Id {
	t.Helper()
	notes := a.globalNotes(t)
	if _, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	return notes
}

func (a appsFixture) issue(t *testing.T, id vo.Id, origin string) string {
	t.Helper()
	res, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(id, origin))
	if err != nil {
		t.Fatal(err)
	}
	return res.Code
}

func exchangeApp(s *Service, id vo.Id, origin, code string) (model.TokenResponse, error) {
	return s.Token(ctx, model.TokenRequest{GrantType: "authorization_code", ClientID: id.String(), Code: code,
		RedirectURI: origin, CodeVerifier: verifier, Resource: testURL + "/mcp"})
}

func liveGrantCount(t *testing.T, s *Service, user, client vo.Id) int {
	t.Helper()
	all, err := s.repo.ListUnrevokedGrants(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range all {
		if r.Grant.ClientID.Equal(client) {
			n++
		}
	}
	return n
}

func TestIssueAppCode_IssuesBoundCodeAndExchanges(t *testing.T) {
	a := newAppsFixture(t)
	a.creds.gen = 7
	notes := a.approvedNotes(t)
	in, err := a.s.repo.GetInstall(ctx, a.user, notes)
	if err != nil {
		t.Fatal(err)
	}
	raw := a.issue(t, notes, notesOrigin)
	if len(raw) != 43 {
		t.Fatalf("code %q", raw)
	}
	code, err := a.s.repo.GetCode(ctx, hashSecret(raw))
	if err != nil {
		t.Fatal(err)
	}
	if code.RedirectURI != notesOrigin || code.Scope != model.TokenScopeApp || code.ApprovalID == nil ||
		!code.ApprovalID.Equal(*in.ApprovalID) || code.CredentialsGeneration != 7 || code.CodeChallenge != appChallenge ||
		code.Resource != testURL+"/mcp" || !code.UserID.Equal(a.user) || code.ExpiresAt.Sub(code.CreatedAt) != CodeTTL {
		t.Fatalf("%+v", code)
	}
	if c, err := a.s.repo.GetClient(ctx, notes); err != nil || c.LastUsedAt != nil {
		t.Fatalf("issue-app-code wrote the client row: %+v %v", c, err)
	}
	tr, err := exchangeApp(a.s, notes, notesOrigin, raw)
	if err != nil || tr.Scope != "app" || tr.AccessToken == "" {
		t.Fatalf("%+v %v", tr, err)
	}
	if a.creds.scopes[tr.AccessToken] != model.TokenScopeApp {
		t.Fatalf("scope %q", a.creds.scopes[tr.AccessToken])
	}
	g, err := a.s.repo.GetGrantByRefreshHash(ctx, hashSecret(tr.RefreshToken))
	if err != nil || g.Scope != model.TokenScopeApp || g.ApprovalID == nil || !g.ApprovalID.Equal(*in.ApprovalID) {
		t.Fatalf("the grant is not bound to the approval: %+v %v", g, err)
	}
}

func TestIssueAppCode_NoApproval(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	_, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("no install row: %v", err)
	}
	if err := a.s.repo.SetInstallUninstalled(ctx, a.user, notes, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, err = a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("uninstalled: %v", err)
	}
	_, err = a.s.IssueAppCode(ctx, a.user, session, appCodeReq(vo.NewId(), notesOrigin))
	if !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Fatalf("unknown app: %v", err)
	}
	if codeCount(t, a.db, a.user) != 0 {
		t.Fatal("a code was stored")
	}
}

// An approval of a snapshot that no longer matches the app is not current,
// even before the refresh's invalidation has cleared it.
func TestIssueAppCode_StaleApproval(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	now, approval := a.s.clock.Now(), vo.NewId()
	if err := a.s.repo.UpsertApprovedInstall(ctx, &model.OAuthAppInstall{UserID: a.user, ClientID: notes, State: model.AppInstallApproved,
		Approved: &model.AppPermissions{Origin: notesOrigin, Requested: "read"}, Granted: "read",
		ApprovalID: &approval, ApprovedAt: &now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	_, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if !hasCode(err, errs.CodeAuthServerAppNotApproved) || codeCount(t, a.db, a.user) != 0 {
		t.Fatalf("%v", err)
	}
}

func TestIssueAppCode_OriginMismatch(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	for _, origin := range []string{"https://notes.example.test:443", "https://NOTES.example.test", "https://other.test", notesOrigin + "/"} {
		_, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, origin))
		if !hasCode(err, errs.CodeAuthServerAppNotApproved) {
			t.Fatalf("%s: %v", origin, err)
		}
	}
	if codeCount(t, a.db, a.user) != 0 {
		t.Fatal("a code was stored")
	}
}

func TestIssueAppCode_RefusesNonSession(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	_, err := a.s.IssueAppCode(ctx, a.user, vo.NewId(), appCodeReq(notes, notesOrigin))
	if u, ok := errs.AsUnauthorized(err); !ok || u.Msg != "Invalid access token" {
		t.Fatalf("%v, want the frozen 401", err)
	}
	a.creds.onLock = func(context.Context) { delete(a.creds.liveSessions, session) }
	_, err = a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if u, ok := errs.AsUnauthorized(err); !ok || u.Msg != "Invalid access token" {
		t.Fatalf("revoked before the lock: %v, want the frozen 401", err)
	}
	if codeCount(t, a.db, a.user) != 0 {
		t.Fatal("a code was stored")
	}
}

func TestIssueAppCode_BadChallenge(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	req := appCodeReq(notes, notesOrigin)
	req.CodeChallenge = "short"
	_, err := a.s.IssueAppCode(ctx, a.user, session, req)
	v, ok := errs.AsValidation(err)
	if !ok || len(v.Fields) != 1 || v.Fields[0].Key != "codeChallenge" || v.Fields[0].Code != errs.CodeInvalidFormat ||
		v.Fields[0].Message != "This value is not valid." {
		t.Fatalf("%#v", err)
	}
	if codeCount(t, a.db, a.user) != 0 {
		t.Fatal("a code was stored")
	}
}

func TestIssueAppCode_ReplayIssuesAnotherCode(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	first, second := a.issue(t, notes, notesOrigin), a.issue(t, notes, notesOrigin)
	if first == second || codeCount(t, a.db, a.user) != 2 {
		t.Fatalf("%q %q, %d codes", first, second, codeCount(t, a.db, a.user))
	}
}

func TestIssueAppCode_ChargesTheRateLimit(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	l := &countingLimiter{}
	a.s.limiter = l
	if _, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin)); err != nil {
		t.Fatal(err)
	}
	l.allowedAndReserved(t, RateScopeAppCode+":"+a.user.String()+":"+notes.String())
}

func TestIssueAppCode_LimitIsPerApp(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	calendar := a.installCalendar(t, a.user)
	a.s.limiter = ratelimit.New(ratelimit.Config{Window: time.Minute, Limits: map[string]int{RateScopeAppCode: 1}}, a.s.clock)
	if _, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin)); err == nil {
		t.Fatal("the second code for the same app was not limited")
	}
	if _, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(calendar, calendarOrigin)); err != nil {
		t.Fatalf("another app spent the first one's budget: %v", err)
	}
}

func TestIssueAppCode_RateLimited(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	limited := errs.NewTooManyRequestsRetryAfter(ratelimit.Message, 30)
	l := &countingLimiter{err: limited}
	a.s.limiter = l
	_, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if !errors.Is(err, limited) {
		t.Fatalf("%v", err)
	}
	if len(l.calls) != 1 || l.calls[0] != RateScopeAppCode+":"+a.user.String()+":"+notes.String() {
		t.Fatalf("%v", l.calls)
	}
	if codeCount(t, a.db, a.user) != 0 {
		t.Fatal("a code was stored")
	}
}

func TestExchange_RefusesCodeAfterApprovalCleared(t *testing.T) {
	t.Run("uninstall", func(t *testing.T) {
		a := newAppsFixture(t)
		notes := a.approvedNotes(t)
		code := a.issue(t, notes, notesOrigin)
		if _, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: notes.String()}); err != nil {
			t.Fatal(err)
		}
		if codeCount(t, a.db, a.user) != 0 {
			t.Fatal("the code survived the uninstall")
		}
		_, err := exchangeApp(a.s, notes, notesOrigin, code)
		wantOAuth(t, err, "invalid_grant")
		if liveGrantCount(t, a.s, a.user, notes) != 0 {
			t.Fatal("a grant was made")
		}
	})
	t.Run("approval row gone, code left", func(t *testing.T) {
		a := newAppsFixture(t)
		notes := a.approvedNotes(t)
		code := a.issue(t, notes, notesOrigin)
		if _, err := a.s.repo.DropClientApprovals(ctx, notes, &a.user, time.Now()); err != nil {
			t.Fatal(err)
		}
		_, err := exchangeApp(a.s, notes, notesOrigin, code)
		wantOAuth(t, err, "invalid_grant")
		if liveGrantCount(t, a.s, a.user, notes) != 0 || a.creds.issued != 0 {
			t.Fatal("a grant or token was made")
		}
	})
}

func TestExchange_RefusesCodeAfterReapproval(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	old := a.issue(t, notes, notesOrigin)
	if _, err := a.s.repo.DropClientApprovals(ctx, notes, &a.user, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	_, err := exchangeApp(a.s, notes, notesOrigin, old)
	wantOAuth(t, err, "invalid_grant")
	if liveGrantCount(t, a.s, a.user, notes) != 0 {
		t.Fatal("the old approval's code made a grant")
	}
	if _, err := exchangeApp(a.s, notes, notesOrigin, a.issue(t, notes, notesOrigin)); err != nil {
		t.Fatalf("a code of the new approval: %v", err)
	}
}

func TestExchange_EmbeddableUserAppGrantsCoexist(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	clock := a.s.clock.(*fixedClock)
	var first vo.Id
	for i := range MaxGlobalGrantsPerUser + 1 {
		clock.Advance(time.Second)
		if _, err := exchangeApp(a.s, calendar, calendarOrigin, a.issue(t, calendar, calendarOrigin)); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			all, err := a.s.repo.ListUnrevokedGrants(ctx, a.user)
			if err != nil || len(all) != 1 {
				t.Fatalf("%v %v", all, err)
			}
			first = all[0].Grant.ID
		}
		if i == 1 && liveGrantCount(t, a.s, a.user, calendar) != 2 {
			t.Fatal("the second grant replaced the first")
		}
	}
	if n := liveGrantCount(t, a.s, a.user, calendar); n != MaxGlobalGrantsPerUser {
		t.Fatalf("%d live grants, want %d", n, MaxGlobalGrantsPerUser)
	}
	if !isRevoked(t, a.s, first) {
		t.Fatal("the least recently used grant was kept")
	}
}

func TestExchange_RedirectFlowCodeOfEmbeddableClientUnchanged(t *testing.T) {
	a := newAppsFixture(t)
	a.f.serve(notesOrigin, notesManifest("Notes", true, false), nil)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, []string{"https://claude.ai/api/mcp/auth_callback"}, false)
	if err != nil {
		t.Fatal(err)
	}
	other := newUser(t, a.db, fixture.User{})
	res, err := a.s.ApproveAuthorization(ctx, other, session, true, authReq(c.ID.String()))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(res.RedirectURL)
	tr, err := exchange(a.s, c.ID.String(), u.Query().Get("code"))
	if err != nil || tr.Scope != "mcp" {
		t.Fatalf("%+v %v", tr, err)
	}
	if _, err := a.s.repo.GetInstall(ctx, other, c.ID); !isNotFound(err) {
		t.Fatalf("install row: %v", err)
	}
}

func TestIssueAppCode_AnswersApproval(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	if v := a.viewOf(t, a.user, notes); v.Approval != "" {
		t.Fatalf("before the first code: %+v", v)
	}
	res, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if err != nil {
		t.Fatal(err)
	}
	in := mustInstall(t, a.s, a.user, notes)
	if res.Approval == "" || res.Approval != in.ApprovalID.String() {
		t.Fatalf("answer %q, stored %v", res.Approval, in.ApprovalID)
	}
	if v := a.viewOf(t, a.user, notes); v.Approval != res.Approval {
		t.Fatalf("list %q, code %q", v.Approval, res.Approval)
	}
	again, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if err != nil || again.Approval != res.Approval {
		t.Fatalf("repeat: %+v %v", again, err)
	}

	approved := newAppsFixture(t)
	n := approved.approvedNotes(t)
	before, err := approved.s.IssueAppCode(ctx, approved.user, session, appCodeReq(n, notesOrigin))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := approved.s.ApproveApp(ctx, approved.user, session, approveReq(n, notesApproval())); err != nil {
		t.Fatal(err)
	}
	same, err := approved.s.IssueAppCode(ctx, approved.user, session, appCodeReq(n, notesOrigin))
	if err != nil || same.Approval != before.Approval {
		t.Fatalf("the same consent changed the id: %q %q %v", same.Approval, before.Approval, err)
	}
	if _, err := approved.s.UninstallApp(ctx, approved.user, session, model.AppIDRequest{ID: n.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := approved.s.InstallApp(ctx, approved.user, session, model.InstallAppRequest{ID: n.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := approved.s.ApproveApp(ctx, approved.user, session, approveReq(n, notesApproval())); err != nil {
		t.Fatal(err)
	}
	renewed, err := approved.s.IssueAppCode(ctx, approved.user, session, appCodeReq(n, notesOrigin))
	if err != nil || renewed.Approval == "" || renewed.Approval == before.Approval {
		t.Fatalf("a new approval must change the id: %q vs %q %v", renewed.Approval, before.Approval, err)
	}
}

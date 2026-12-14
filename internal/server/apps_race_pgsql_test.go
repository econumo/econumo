//go:build enginecompare

package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	appauthserver "github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/test/dbtest"
)

// raceOutcome accepts the refusals a lost race may give and fails on
// anything else (a deadlock, ErrAppBusy, an unexpected error).
type raceOutcome struct {
	mu   sync.Mutex
	errs []error
	ok   map[string]*atomic.Int64
}

func (o *raceOutcome) record(kind string, err error) {
	if err == nil {
		o.ok[kind].Add(1)
		return
	}
	if u, isU := errs.AsUnauthorized(err); isU && u.Msg == "Invalid access token" {
		return
	}
	if v, isV := errs.AsValidation(err); isV {
		switch v.MsgCode {
		case errs.CodeAuthServerManifestChanged, errs.CodeAuthServerAppNotApproved, errs.CodeAuthServerAppNotInstalled:
			return
		}
	}
	var oe *appauthserver.OAuthError
	if errors.As(err, &oe) && oe.Code == "invalid_grant" {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.errs = append(o.errs, fmt.Errorf("%s: %w", kind, err))
}

type raceUser struct {
	email, password string
	session         string
	p               model.Principal
}

func TestAppRaces_PostgreSQL(t *testing.T) {
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("the race needs real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	// search_path is a startup parameter of every connection of this pool, so
	// more connections stay on the test's schema.
	db.Raw.SetMaxOpenConns(12)
	r := newAppRig(t, db)
	ctx := context.Background()
	a := &raceUser{email: "race-a@example.test", password: "race-password-0"}
	b := &raceUser{email: "race-b@example.test", password: "race-password-b"}
	// C is neither uninstalled nor reclaimed, so its exchanges race only the
	// refresh and can win.
	c := &raceUser{email: "race-c@example.test", password: "race-password-c"}
	for _, u := range []*raceUser{a, b, c} {
		r.register(t, u.email, u.password)
	}
	o := &raceOutcome{ok: map[string]*atomic.Int64{}}
	for _, k := range []string{"approve", "issue", "exchange", "refresh", "uninstall", "reclaim"} {
		o.ok[k] = &atomic.Int64{}
	}
	approve := func(u *raceUser) error {
		views, err := r.auth.ListUserApps(ctx, u.p.UserID, u.p.TokenID)
		if err != nil {
			return err
		}
		for _, v := range views {
			if v.ID == r.notes.String() {
				_, err = r.auth.ApproveApp(ctx, u.p.UserID, u.p.TokenID, model.ApproveAppRequest{ID: v.ID, Origin: v.Origin, Permissions: v.Permissions})
				return err
			}
		}
		return nil
	}
	issueAndExchange := func(u *raceUser) {
		res, err := r.auth.IssueAppCode(ctx, u.p.UserID, u.p.TokenID, model.IssueAppCodeRequest{ID: r.notes.String(), CodeChallenge: rigChallenge, Origin: rigNotes})
		o.record("issue", err)
		if err != nil {
			return
		}
		_, err = r.auth.Token(ctx, model.TokenRequest{GrantType: "authorization_code", ClientID: r.notes.String(), Code: res.Code,
			RedirectURI: rigNotes, CodeVerifier: rigVerifier, Resource: rigAppURL + "/mcp"})
		o.record("exchange", err)
	}

	access := []model.TokenScope{model.TokenScopeWrite, model.TokenScopeRead}
	for round := range 20 {
		for _, u := range []*raceUser{a, b, c} {
			u.session = r.login(t, u.email, u.password)
			u.p = r.principal(t, u.session)
			if _, err := r.auth.InstallApp(ctx, u.p.UserID, u.p.TokenID, model.InstallAppRequest{ID: r.notes.String()}); err != nil {
				t.Fatalf("round %d: put back: %v", round, err)
			}
			if err := approve(u); err != nil {
				t.Fatalf("round %d: approve: %v", round, err)
			}
		}
		res, err := r.auth.IssueAppCode(ctx, a.p.UserID, a.p.TokenID, model.IssueAppCodeRequest{ID: r.notes.String(), CodeChallenge: rigChallenge, Origin: rigNotes})
		if err != nil {
			t.Fatalf("round %d: issue: %v", round, err)
		}
		if _, err := r.auth.Token(ctx, model.TokenRequest{GrantType: "authorization_code", ClientID: r.notes.String(), Code: res.Code,
			RedirectURI: rigNotes, CodeVerifier: rigVerifier, Resource: rigAppURL + "/mcp"}); err != nil {
			t.Fatalf("round %d: exchange: %v", round, err)
		}
		// Every other round the refresh changes the access and invalidates
		// everything; in the rest it changes nothing, so exchanges can win.
		r.fetcher.setAccess(access[(round/2+1)%2])
		newPassword := fmt.Sprintf("race-password-%d", round+1)

		var wg sync.WaitGroup
		start := make(chan struct{})
		run := func(fn func()) {
			wg.Go(func() {
				<-start
				fn()
			})
		}
		for _, u := range []*raceUser{a, b, c} {
			run(func() { o.record("approve", approve(u)) })
			run(func() { issueAndExchange(u) })
			run(func() { issueAndExchange(u) })
		}
		run(func() {
			_, err := r.auth.RefreshApp(ctx, r.notes)
			o.record("refresh", err)
		})
		run(func() {
			_, err := r.auth.UninstallApp(ctx, b.p.UserID, b.p.TokenID, model.AppIDRequest{ID: r.notes.String()})
			o.record("uninstall", err)
		})
		run(func() {
			o.record("reclaim", r.users.AdminChangePassword(ctx, a.email, newPassword))
		})
		close(start)
		wg.Wait()
		a.password = newPassword
		if len(o.errs) > 0 {
			t.Fatalf("round %d: %v", round, o.errs)
		}

		if n := r.count(t, `SELECT COUNT(*) FROM oauth_authorization_codes c WHERE c.approval_id IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM oauth_app_installs i WHERE i.user_id = c.user_id AND i.client_id = c.client_id
			AND i.state = 'approved' AND i.approval_id = c.approval_id)`); n != 0 {
			t.Fatalf("round %d: %d codes of an approval that is not current", round, n)
		}
		if n := r.count(t, `SELECT COUNT(*) FROM access_tokens t JOIN oauth_grants g ON g.id = t.grant_id
			WHERE t.scope = 'write' AND t.revoked_at IS NULL AND g.revoked_at IS NULL AND NOT EXISTS (
			SELECT 1 FROM oauth_app_installs i WHERE i.user_id = g.user_id AND i.client_id = g.client_id
			AND i.state = 'approved' AND i.granted_permissions LIKE '%import%' AND i.granted_permissions LIKE '%write%')`); n != 0 {
			t.Fatalf("round %d: %d live write tokens without a current write approval", round, n)
		}
		if n := r.count(t, `SELECT COUNT(*) FROM oauth_grants g WHERE g.revoked_at IS NULL AND NOT EXISTS (
			SELECT 1 FROM oauth_app_installs i WHERE i.user_id = g.user_id AND i.client_id = g.client_id
			AND i.state = 'approved'
			AND CASE WHEN i.granted_permissions LIKE '%import%' AND i.granted_permissions LIKE '%write%' THEN 'write' ELSE 'read' END = g.scope)`); n != 0 {
			t.Fatalf("round %d: %d live grants without a current approval of their scope", round, n)
		}
		for what, q := range map[string]string{
			"approval":   "SELECT COUNT(*) FROM oauth_app_installs WHERE user_id = ? AND state = 'approved'",
			"code":       "SELECT COUNT(*) FROM oauth_authorization_codes WHERE user_id = ?",
			"live grant": "SELECT COUNT(*) FROM oauth_grants WHERE user_id = ? AND revoked_at IS NULL",
		} {
			if n := r.count(t, q, a.p.UserID); n != 0 {
				t.Fatalf("round %d: A kept %d %s after the reclaim", round, n, what)
			}
		}
	}
	for kind, n := range o.ok {
		t.Logf("%s succeeded %d times", kind, n.Load())
		if n.Load() == 0 {
			t.Errorf("no %s ever succeeded: the race exercised nothing", kind)
		}
	}
}

// Users of one global app mint codes concurrently while each holds the
// client's share lock; none may wait on another or fail.
func TestIssueAppCode_ConcurrentUsersOfAGlobalApp_PostgreSQL(t *testing.T) {
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("the race needs real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	const users = 20
	db.Raw.SetMaxOpenConns(users + 5)
	r := newAppRig(t, db)
	ctx := context.Background()
	principals := make([]model.Principal, users)
	for i := range principals {
		email, password := fmt.Sprintf("issue-%d@example.test", i), fmt.Sprintf("issue-password-%d", i)
		r.register(t, email, password)
		principals[i] = r.principal(t, r.login(t, email, password))
		if _, err := r.auth.ApproveApp(ctx, principals[i].UserID, principals[i].TokenID,
			model.ApproveAppRequest{ID: r.notes.String(), Origin: rigNotes, Permissions: []string{"read", "write", "import"}}); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	failures := make([]error, users)
	for i, p := range principals {
		wg.Go(func() {
			<-start
			_, failures[i] = r.auth.IssueAppCode(ctx, p.UserID, p.TokenID,
				model.IssueAppCodeRequest{ID: r.notes.String(), CodeChallenge: rigChallenge, Origin: rigNotes})
		})
	}
	close(start)
	wg.Wait()
	for i, err := range failures {
		if err != nil {
			t.Errorf("user %d: %v", i, err)
		}
	}
	if n := r.count(t, "SELECT COUNT(*) FROM oauth_authorization_codes WHERE client_id = ?", r.notes); n != users {
		t.Fatalf("%d codes, want %d", n, users)
	}
}

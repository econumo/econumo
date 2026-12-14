package authserver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const appOrigin = "https://reports.example.test"

func embeddableApp(t *testing.T, s *Service) vo.Id {
	t.Helper()
	c, _, err := s.RegisterGlobalApp(ctx, "Reports", []string{appOrigin}, true)
	if err != nil {
		t.Fatal(err)
	}
	app := model.OAuthClientApp{Origin: appOrigin, FetchedAt: s.clock.Now(),
		Manifest: model.AppManifest{Version: 1, Name: "Reports", Permissions: []string{"read"}, Page: "/"}}
	if n, err := s.repo.SetClientApp(ctx, c.ID, app, nil, false); err != nil || n != 1 {
		t.Fatalf("SetClientApp = %d %v", n, err)
	}
	return c.ID
}

func approveInstall(t *testing.T, s *Service, user, client vo.Id) vo.Id {
	t.Helper()
	now, approval := s.clock.Now(), vo.NewId()
	if err := s.repo.UpsertApprovedInstall(ctx, &model.OAuthAppInstall{UserID: user, ClientID: client, State: model.AppInstallApproved,
		Approved: &model.AppPermissions{Origin: appOrigin, Requested: "read"}, Granted: "read",
		ApprovalID: &approval, ApprovedAt: &now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return approval
}

func insertAppCode(t *testing.T, s *Service, user, client vo.Id, approval vo.Id) {
	t.Helper()
	now := s.clock.Now()
	if err := s.repo.InsertCode(ctx, &model.OAuthAuthorizationCode{CodeHash: hashSecret(vo.NewId().String()), ClientID: client, UserID: user,
		RedirectURI: appOrigin, CodeChallenge: "c", Resource: testURL + "/mcp", Scope: model.TokenScopeRead,
		CreatedAt: now, ExpiresAt: now.Add(time.Minute), ApprovalID: &approval}); err != nil {
		t.Fatal(err)
	}
}

func isApproved(t *testing.T, s *Service, user, client vo.Id) bool {
	t.Helper()
	in, err := s.repo.GetInstall(ctx, user, client)
	if _, ok := errs.AsNotFound(err); ok {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return in.State == model.AppInstallApproved
}

func isRevoked(t *testing.T, s *Service, grant vo.Id) bool {
	t.Helper()
	g, err := s.repo.GetGrant(ctx, grant)
	if err != nil {
		t.Fatal(err)
	}
	return g.RevokedAt != nil
}

func sortedIds(ids ...vo.Id) []vo.Id {
	slices.SortFunc(ids, func(a, b vo.Id) int { return strings.Compare(a.String(), b.String()) })
	return ids
}

// appFixture: user A holds an approval, a code and a grant of an embeddable
// app, and so does user B.
type appFixture struct {
	s              *Service
	creds          *fakeCreds
	db             *dbtest.DB
	client         vo.Id
	a, b           vo.Id
	grantA, grantB vo.Id
}

func newAppFixture(t *testing.T) appFixture {
	t.Helper()
	s, creds, clock, db := newTestServiceDB(t)
	f := appFixture{s: s, creds: creds, db: db, a: newUser(t, db, fixture.User{}), b: newUser(t, db, fixture.User{})}
	f.client = embeddableApp(t, s)
	insertAppCode(t, s, f.a, f.client, approveInstall(t, s, f.a, f.client))
	insertAppCode(t, s, f.b, f.client, approveInstall(t, s, f.b, f.client))
	f.grantA = insertGrant(t, s, f.a, f.client, clock.Now(), nil)
	f.grantB = insertGrant(t, s, f.b, f.client, clock.Now(), nil)
	creds.locked, creds.revoked = nil, nil
	return f
}

func (f appFixture) untouched(t *testing.T) {
	t.Helper()
	for _, u := range []vo.Id{f.a, f.b} {
		if !isApproved(t, f.s, u, f.client) || codeCount(t, f.db, u) != 1 {
			t.Fatalf("user %s lost an approval or a code", u)
		}
	}
	if isRevoked(t, f.s, f.grantA) || isRevoked(t, f.s, f.grantB) || len(f.creds.revoked) != 0 {
		t.Fatalf("grants revoked: tokens %v", f.creds.revoked)
	}
}

func TestInvalidate_LocksApprovedUsersWithoutGrants(t *testing.T) {
	s, creds, clock, db := newTestServiceDB(t)
	a, b := newUser(t, db, fixture.User{}), newUser(t, db, fixture.User{})
	client := embeddableApp(t, s)
	approveInstall(t, s, a, client)
	grantB := insertGrant(t, s, b, client, clock.Now(), nil)
	creds.locked, creds.revoked = nil, nil

	n, err := s.DisconnectApp(ctx, client, nil)
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if want := sortedIds(a, b); !slices.EqualFunc(creds.locked, want, vo.Id.Equal) {
		t.Fatalf("locked %v, want %v: a user with only an approval is locked too", creds.locked, want)
	}
	if isApproved(t, s, a, client) {
		t.Fatal("A's approval must be cleared")
	}
	if !isRevoked(t, s, grantB) || !slices.ContainsFunc(creds.revoked, grantB.Equal) {
		t.Fatal("B's grant and its tokens must be revoked")
	}
}

// approvalInjectingRepo approves the app for another user right after the
// first read of the approved users, before the invalidation takes its locks.
type approvalInjectingRepo struct {
	Repository
	afterFirst func()
	reads      int
}

func (r *approvalInjectingRepo) ListApprovedInstallUsers(ctx context.Context, id vo.Id) ([]vo.Id, error) {
	r.reads++
	users, err := r.Repository.ListApprovedInstallUsers(ctx, id)
	if r.reads == 1 {
		r.afterFirst()
	}
	return users, err
}

func TestInvalidate_RetriesWhenAnApprovalForANewUserAppears(t *testing.T) {
	s, creds, clock, db := newTestServiceDB(t)
	a, late := newUser(t, db, fixture.User{}), newUser(t, db, fixture.User{})
	client := embeddableApp(t, s)
	approveInstall(t, s, a, client)
	repo := &approvalInjectingRepo{Repository: s.repo, afterFirst: func() { approveInstall(t, s, late, client) }}
	racing := NewService(repo, creds, s.tx, clock, nil, testURL)
	creds.locked = nil

	if _, err := racing.DeleteApp(ctx, client); err != nil {
		t.Fatal(err)
	}
	if want := append([]vo.Id{a}, sortedIds(a, late)...); !slices.EqualFunc(creds.locked, want, vo.Id.Equal) {
		t.Fatalf("locked %v, want %v: the retry must lock the late user too, in id order", creds.locked, want)
	}
	if _, err := s.repo.GetClient(ctx, client); err == nil {
		t.Fatal("client still there")
	}
}

func TestInvalidate_UserScopeKeepsOtherUsers(t *testing.T) {
	f := newAppFixture(t)
	n, err := f.s.DisconnectApp(ctx, f.client, &f.a)
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if !slices.EqualFunc(f.creds.locked, []vo.Id{f.a}, vo.Id.Equal) {
		t.Fatalf("locked %v, want only A", f.creds.locked)
	}
	if isApproved(t, f.s, f.a, f.client) || codeCount(t, f.db, f.a) != 0 || !isRevoked(t, f.s, f.grantA) {
		t.Fatal("A's approval, code and grant must be gone")
	}
	if !isApproved(t, f.s, f.b, f.client) || codeCount(t, f.db, f.b) != 1 || isRevoked(t, f.s, f.grantB) {
		t.Fatal("B's approval, code and grant must stay")
	}
	if !slices.EqualFunc(f.creds.revoked, []vo.Id{f.grantA}, vo.Id.Equal) {
		t.Fatalf("tokens revoked for %v, want only A's grant", f.creds.revoked)
	}
}

func TestInvalidate_KeepsUninstalledMarks(t *testing.T) {
	f := newAppFixture(t)
	other := newUser(t, f.db, fixture.User{})
	if err := f.s.repo.SetInstallUninstalled(ctx, other, f.client, f.s.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if n, err := f.s.DisconnectApp(ctx, f.client, nil); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	in, err := f.s.repo.GetInstall(ctx, other, f.client)
	if err != nil || in.State != model.AppInstallUninstalled {
		t.Fatalf("the uninstalled mark must survive: %+v %v", in, err)
	}
	if isApproved(t, f.s, f.a, f.client) || isApproved(t, f.s, f.b, f.client) || codeCount(t, f.db, f.a)+codeCount(t, f.db, f.b) != 0 {
		t.Fatal("every approval and code must be gone")
	}
}

func TestInvalidate_BeforeErrorRollsBack(t *testing.T) {
	f := newAppFixture(t)
	errX := errors.New("x")
	afterCalled := false
	_, err := f.s.invalidateApp(ctx, f.client, invalidation{
		before: func(context.Context) error { return errX },
		after:  func(context.Context) error { afterCalled = true; return nil },
	})
	if !errors.Is(err, errX) || afterCalled {
		t.Fatalf("err %v, after called %v", err, afterCalled)
	}
	f.untouched(t)
}

func TestInvalidate_BeforeSkip(t *testing.T) {
	f := newAppFixture(t)
	afterCalled := false
	n, err := f.s.invalidateApp(ctx, f.client, invalidation{
		before: func(ctx context.Context) error {
			if _, err := f.s.repo.DeleteClientCodes(ctx, f.client, nil); err != nil {
				return err
			}
			return errSkipInvalidation
		},
		after: func(context.Context) error { afterCalled = true; return nil },
	})
	if n != 0 || !errors.Is(err, errSkipInvalidation) || afterCalled {
		t.Fatalf("%d %v, after called %v", n, err, afterCalled)
	}
	f.untouched(t)
}

func TestRevokeAllForUser_ClearsApprovalsAndCodes(t *testing.T) {
	f := newAppFixture(t)
	second := embeddableApp(t, f.s)
	approveInstall(t, f.s, f.a, second)
	third := embeddableApp(t, f.s)
	if err := f.s.repo.SetInstallUninstalled(ctx, f.a, third, f.s.clock.Now()); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := f.s.tx.WithTx(ctx, func(ctx context.Context) error {
		var err error
		n, err = f.s.RevokeAllForUser(ctx, f.a)
		return err
	}); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if isApproved(t, f.s, f.a, f.client) || isApproved(t, f.s, f.a, second) || codeCount(t, f.db, f.a) != 0 || !isRevoked(t, f.s, f.grantA) {
		t.Fatal("A's approvals, codes and grants must be gone")
	}
	if in, err := f.s.repo.GetInstall(ctx, f.a, third); err != nil || in.State != model.AppInstallUninstalled {
		t.Fatalf("the uninstalled mark must survive: %+v %v", in, err)
	}
	if !isApproved(t, f.s, f.b, f.client) || codeCount(t, f.db, f.b) != 1 || isRevoked(t, f.s, f.grantB) {
		t.Fatal("B must be untouched")
	}
}

func TestRevokeConnectedApp_EmbeddableClearsApprovalAndCodes(t *testing.T) {
	f := newAppFixture(t)
	second := insertGrant(t, f.s, f.a, f.client, f.s.clock.Now(), nil)
	if err := f.s.RevokeConnectedApp(ctx, f.a, f.grantA); err != nil {
		t.Fatal(err)
	}
	if isApproved(t, f.s, f.a, f.client) || codeCount(t, f.db, f.a) != 0 {
		t.Fatal("A's approval and codes must be gone")
	}
	for _, g := range []vo.Id{f.grantA, second} {
		if !isRevoked(t, f.s, g) || !slices.ContainsFunc(f.creds.revoked, g.Equal) {
			t.Fatalf("grant %s and its tokens must be revoked", g)
		}
	}
	if !isApproved(t, f.s, f.b, f.client) || codeCount(t, f.db, f.b) != 1 || isRevoked(t, f.s, f.grantB) {
		t.Fatal("B must be untouched")
	}
	if err := f.s.RevokeConnectedApp(ctx, f.a, f.grantA); !hasCode(err, errs.CodeAuthServerGrantNotFound) {
		t.Fatalf("again: %v", err)
	}
}

func TestRevokeConnectedApp_PlainClientUnchanged(t *testing.T) {
	s, creds, clock, user := newTestService(t)
	c, _, err := s.RegisterGlobalApp(ctx, "App", []string{appCallback}, true)
	if err != nil {
		t.Fatal(err)
	}
	first := insertGrant(t, s, user, c.ID, clock.Now(), nil)
	second := insertGrant(t, s, user, c.ID, clock.Now(), nil)
	if err := s.RevokeConnectedApp(ctx, user, first); err != nil {
		t.Fatal(err)
	}
	if !isRevoked(t, s, first) || isRevoked(t, s, second) {
		t.Fatal("only the named grant is revoked")
	}
	if !slices.EqualFunc(creds.revoked, []vo.Id{first}, vo.Id.Equal) {
		t.Fatalf("tokens revoked for %v", creds.revoked)
	}
}

// The client is made embeddable after RevokeConnectedApp first read it and
// before it holds the locks: the decision taken under the locks must see it.
func TestRevokeConnectedApp_BecomesEmbeddableBeforeTheLock(t *testing.T) {
	s, creds, clock, db := newTestServiceDB(t)
	user := newUser(t, db, fixture.User{})
	c, _, err := s.RegisterGlobalApp(ctx, "Reports", []string{appOrigin}, true)
	if err != nil {
		t.Fatal(err)
	}
	insertAppCode(t, s, user, c.ID, approveInstall(t, s, user, c.ID))
	grant := insertGrant(t, s, user, c.ID, clock.Now(), nil)
	sibling := insertGrant(t, s, user, c.ID, clock.Now(), nil)
	creds.onLock = func(ctx context.Context) {
		creds.onLock = nil
		app := model.OAuthClientApp{Origin: appOrigin, FetchedAt: clock.Now(),
			Manifest: model.AppManifest{Version: 1, Name: "Reports", Permissions: []string{"read"}, Page: "/"}}
		if n, err := s.repo.SetClientApp(ctx, c.ID, app, nil, false); err != nil || n != 1 {
			t.Errorf("SetClientApp = %d %v", n, err)
		}
	}
	if err := s.RevokeConnectedApp(ctx, user, grant); err != nil {
		t.Fatal(err)
	}
	if isApproved(t, s, user, c.ID) || codeCount(t, db, user) != 0 {
		t.Fatal("the approval and codes must be gone")
	}
	if !isRevoked(t, s, grant) || !isRevoked(t, s, sibling) {
		t.Fatal("every grant of the user for the app must be revoked")
	}
}

func TestInvalidate_DeleteAppWithUninstalledMark(t *testing.T) {
	f := newAppFixture(t)
	other := newUser(t, f.db, fixture.User{})
	if err := f.s.repo.SetInstallUninstalled(ctx, other, f.client, f.s.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if n, err := f.s.DeleteApp(ctx, f.client); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := f.s.repo.GetClient(ctx, f.client); err == nil {
		t.Fatal("client still there")
	}
	if _, err := f.s.repo.GetInstall(ctx, other, f.client); err == nil {
		t.Fatal("the uninstalled mark goes with the client")
	}
}

func TestInvalidate_LocksActorWithoutGrantOrApproval(t *testing.T) {
	f := newAppFixture(t)
	actor := newUser(t, f.db, fixture.User{})
	if _, err := f.s.invalidateApp(ctx, f.client, invalidation{actor: &actor}); err != nil {
		t.Fatal(err)
	}
	if want := sortedIds(f.a, f.b, actor); !slices.EqualFunc(f.creds.locked, want, vo.Id.Equal) {
		t.Fatalf("locked %v, want %v", f.creds.locked, want)
	}
}

// notifyCall is one delete the fake was asked for. installed is the watched
// install as it stood at the moment of the call, read in the caller's
// transaction; nil when it was gone.
type notifyCall struct {
	forUser   bool
	client    vo.Id
	user      *vo.Id
	installed *model.OAuthAppInstall
}

// recordingNotifications is the notification feature as authserver sees it.
type recordingNotifications struct {
	s             *Service
	user, client  vo.Id
	calls         []notifyCall
	failForClient error
}

func (r *recordingNotifications) install(ctx context.Context) *model.OAuthAppInstall {
	in, err := r.s.repo.GetInstall(ctx, r.user, r.client)
	if err != nil {
		return nil
	}
	return in
}

func (r *recordingNotifications) DeleteForClient(ctx context.Context, clientID vo.Id, userID *vo.Id) error {
	r.calls = append(r.calls, notifyCall{client: clientID, user: userID, installed: r.install(ctx)})
	return r.failForClient
}

func (r *recordingNotifications) DeleteForUser(ctx context.Context, userID vo.Id) error {
	r.calls = append(r.calls, notifyCall{forUser: true, user: &userID, installed: r.install(ctx)})
	return nil
}

func (r *recordingNotifications) SkipPending(context.Context, vo.Id, vo.Id) error { return nil }

func (r *recordingNotifications) Waiting(context.Context, vo.Id, time.Time) ([]model.AppNotificationPair, error) {
	return nil, nil
}

func watchNotifications(s *Service, user, client vo.Id) *recordingNotifications {
	r := &recordingNotifications{s: s, user: user, client: client}
	s.SetAppNotifications(r)
	return r
}

// wantOneCall: exactly one delete, of the client for user (every user when
// nil) or of the user's rows when forUser, made while the watched install
// still existed.
func (r *recordingNotifications) wantOneCall(t *testing.T, forUser bool, client vo.Id, user *vo.Id) *model.OAuthAppInstall {
	t.Helper()
	if len(r.calls) != 1 {
		t.Fatalf("%d deletes, want 1: %+v", len(r.calls), r.calls)
	}
	c := r.calls[0]
	sameUser := (c.user == nil) == (user == nil) && (user == nil || c.user.Equal(*user))
	if c.forUser != forUser || (!forUser && !c.client.Equal(client)) || !sameUser {
		t.Fatalf("delete %+v, want forUser=%v client %s user %v", c, forUser, client, user)
	}
	if c.installed == nil {
		t.Fatal("the install was gone when the notifications were deleted")
	}
	return c.installed
}

func TestInvalidation_DeletesNotificationsBeforeTheApproval(t *testing.T) {
	type step func(t *testing.T, n notifyFixture) (watch vo.Id, run func() error, forUser bool, client vo.Id, user *vo.Id)
	cases := []struct {
		name string
		step step
	}{
		{"uninstall a global app", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			return n.alerts, func() error {
				_, err := n.s.UninstallApp(ctx, n.user, session, model.AppIDRequest{ID: n.alerts.String()})
				return err
			}, false, n.alerts, &n.user
		}},
		{"uninstall an own app", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			ping := n.userPing(t)
			return ping, func() error {
				_, err := n.s.UninstallApp(ctx, n.user, session, model.AppIDRequest{ID: ping.String()})
				return err
			}, false, ping, nil
		}},
		{"disconnect every user", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			return n.alerts, func() error { _, err := n.s.DisconnectApp(ctx, n.alerts, nil); return err }, false, n.alerts, nil
		}},
		{"disconnect one user", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			return n.alerts, func() error { _, err := n.s.DisconnectApp(ctx, n.alerts, &n.user); return err }, false, n.alerts, &n.user
		}},
		{"delete the app", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			return n.alerts, func() error { _, err := n.s.DeleteApp(ctx, n.alerts); return err }, false, n.alerts, nil
		}},
		{"refresh with changed permissions", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			n.f.serve(alertsOrigin, notesManifest("Alerts", model.TokenScopeWrite, true), nil)
			return n.alerts, func() error {
				changed, err := n.s.RefreshApp(ctx, n.alerts)
				if err == nil && !changed {
					t.Fatal("the refresh saw no change")
				}
				return err
			}, false, n.alerts, nil
		}},
		{"clear the app URL", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			return n.alerts, func() error { _, err := n.s.ClearAppURL(ctx, n.alerts); return err }, false, n.alerts, nil
		}},
		{"revoke the embedded grant", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			return n.alerts, func() error { return n.s.RevokeConnectedApp(ctx, n.user, n.grant) }, false, n.alerts, &n.user
		}},
		{"revoke everything of the user", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			return n.alerts, func() error {
				return n.s.tx.WithTx(ctx, func(ctx context.Context) error {
					_, err := n.s.RevokeAllForUser(ctx, n.user)
					return err
				})
			}, true, vo.Id{}, &n.user
		}},
		{"install by id over an uninstalled mark", func(t *testing.T, n notifyFixture) (vo.Id, func() error, bool, vo.Id, *vo.Id) {
			if _, err := n.s.UninstallApp(ctx, n.user, session, model.AppIDRequest{ID: n.alerts.String()}); err != nil {
				t.Fatal(err)
			}
			return n.alerts, func() error {
				_, err := n.s.InstallApp(ctx, n.user, session, model.InstallAppRequest{ID: n.alerts.String()})
				return err
			}, false, n.alerts, &n.user
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := newNotifyFixture(t)
			watch, run, forUser, client, user := tc.step(t, n)
			rec := watchNotifications(n.s, n.user, watch)
			if err := run(); err != nil {
				t.Fatal(err)
			}
			rec.wantOneCall(t, forUser, client, user)
		})
	}
}

func TestInvalidation_ApproveAppReplacingAnApprovalDeletesFirst(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	if _, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, false)); err != nil {
		t.Fatal(err)
	}
	old := *mustInstall(t, a.s, a.user, alerts).ApprovalID
	rec := watchNotifications(a.s, a.user, alerts)
	if _, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, true)); err != nil {
		t.Fatal(err)
	}
	if in := rec.wantOneCall(t, false, alerts, &a.user); in.ApprovalID == nil || !in.ApprovalID.Equal(old) {
		t.Fatalf("the delete ran after the new approval was stored: %+v", in)
	}
	if now := mustInstall(t, a.s, a.user, alerts); now.ApprovalID.Equal(old) || !now.Granted.Has(model.PermissionNotifications) {
		t.Fatalf("no new approval generation: %+v", now)
	}
}

func TestInvalidation_RollsBackWhenTheDeleteFails(t *testing.T) {
	n := newNotifyFixture(t)
	rec := watchNotifications(n.s, n.user, n.alerts)
	errX := errors.New("x")
	rec.failForClient = errX
	if _, err := n.s.UninstallApp(ctx, n.user, session, model.AppIDRequest{ID: n.alerts.String()}); !errors.Is(err, errX) {
		t.Fatalf("err %v, want the port's error", err)
	}
	if !isApproved(t, n.s, n.user, n.alerts) || isRevoked(t, n.s, n.grant) || len(n.creds.revoked) != 0 {
		t.Fatal("the uninstall must roll back: the install stays approved and the grant unrevoked")
	}
}

func TestRefreshWithoutAPermissionChange_DeletesNothing(t *testing.T) {
	n := newNotifyFixture(t)
	rec := watchNotifications(n.s, n.user, n.alerts)
	n.f.serve(alertsOrigin, notesManifest("Alerts 2", model.TokenScopeRead, true), nil)
	if changed, err := n.s.RefreshApp(ctx, n.alerts); err != nil || changed {
		t.Fatalf("%v %v", changed, err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("deletes %+v", rec.calls)
	}
}

func TestInstallOfAnApprovedGlobalApp_DeletesNothing(t *testing.T) {
	n := newNotifyFixture(t)
	approval := *mustInstall(t, n.s, n.user, n.alerts).ApprovalID
	rec := watchNotifications(n.s, n.user, n.alerts)
	for range 2 {
		if _, err := n.s.InstallApp(ctx, n.user, session, model.InstallAppRequest{ID: n.alerts.String()}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := n.s.InstallApp(ctx, n.user, session, model.InstallAppRequest{URL: alertsOrigin, Permissions: []string{"read", "notifications"}, Grant: []string{"notifications"}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(rec.calls) != 0 {
		t.Fatalf("deletes %+v", rec.calls)
	}
	if in := mustInstall(t, n.s, n.user, n.alerts); !in.ApprovalID.Equal(approval) || in.State != model.AppInstallApproved {
		t.Fatalf("approval changed: %+v", in)
	}
}

// A user install stamps the client's last_used_at, and the purges take only
// clients never used, so an app that can hold notifications is never purged and
// the purges need no cleanup of their own. No token is exchanged here: the
// install alone must keep the client.
func TestPurge_NeverTakesAUserInstalledApp(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	future := a.s.clock.Now().Add(365 * 24 * time.Hour)
	if _, err := a.s.repo.PurgeUnusedClients(ctx, future); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.repo.PurgeExcessUnusedClients(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.repo.GetClient(ctx, calendar); err != nil {
		t.Fatalf("the client was purged: %v", err)
	}
}

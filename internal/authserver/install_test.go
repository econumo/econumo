package authserver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const calendarOrigin = "https://calendar.example.test"

var appLogo = &model.AppLogo{Type: model.AppLogoPNG, Data: pngLogo}

type fakeOrderStore struct {
	order map[vo.Id][]string
	set   [][]string
}

func (f *fakeOrderStore) GetAppOrder(_ context.Context, userID vo.Id) ([]string, error) {
	return f.order[userID], nil
}

func (f *fakeOrderStore) SetAppOrder(_ context.Context, userID vo.Id, ids []string) error {
	if f.order == nil {
		f.order = map[vo.Id][]string{}
	}
	f.order[userID] = ids
	f.set = append(f.set, ids)
	return nil
}

type countingLimiter struct {
	err   error
	calls []string
	seq   []string
}

func (l *countingLimiter) Allow(_ context.Context, scope, key string) error {
	l.calls = append(l.calls, scope+":"+key)
	l.seq = append(l.seq, "allow "+scope+":"+key)
	return l.err
}
func (l *countingLimiter) Reserve(scope, key string) error {
	l.seq = append(l.seq, "reserve "+scope+":"+key)
	return nil
}

// allowedAndReserved fails unless the limiter was read once and then charged
// once, both under key.
func (l *countingLimiter) allowedAndReserved(t *testing.T, key string) {
	t.Helper()
	if want := []string{"allow " + key, "reserve " + key}; !slices.Equal(l.seq, want) {
		t.Fatalf("limiter calls %v, want %v", l.seq, want)
	}
}

type appsFixture struct {
	s     *Service
	creds *fakeCreds
	f     *fakeFetcher
	order *fakeOrderStore
	db    *dbtest.DB
	user  vo.Id
}

func newAppsFixture(t *testing.T) appsFixture {
	t.Helper()
	s, creds, _, db := newTestServiceDB(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	s.SetUserInstall(true)
	order := &fakeOrderStore{}
	s.SetAppOrderStore(order)
	creds.liveSessions = map[vo.Id]bool{session: true}
	f.serve(calendarOrigin, notesManifest("Calendar", model.TokenScopeRead, false), appLogo)
	return appsFixture{s: s, creds: creds, f: f, order: order, db: db, user: newUser(t, db, fixture.User{})}
}

// globalNotes registers the operator's Notes app (access write).
func (a appsFixture) globalNotes(t *testing.T) vo.Id {
	t.Helper()
	a.f.serve(notesOrigin, notesManifest("Notes", model.TokenScopeWrite, false), appLogo)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func (a appsFixture) installCalendar(t *testing.T, user vo.Id) vo.Id {
	t.Helper()
	v, err := a.s.InstallApp(ctx, user, session, model.InstallAppRequest{URL: calendarOrigin, Access: "read"})
	if err != nil {
		t.Fatal(err)
	}
	return vo.MustParseId(v.ID)
}

func notesApproval() model.ApproveAppRequest {
	return model.ApproveAppRequest{Origin: notesOrigin, Access: "write"}
}

func approveReq(id vo.Id, r model.ApproveAppRequest) model.ApproveAppRequest {
	r.ID = id.String()
	return r
}

func clientCount(t *testing.T, db *dbtest.DB) int {
	t.Helper()
	var n int
	if err := db.Raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM oauth_clients").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func viewByID(views []model.AppView, id vo.Id) *model.AppView {
	for i := range views {
		if views[i].ID == id.String() {
			return &views[i]
		}
	}
	return nil
}

func TestAppRoutes_RefuseNonSession(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	pat := vo.NewId()
	before := clientCount(t, a.db)
	calls := map[string]func() error{
		"list": func() error { _, err := a.s.ListUserApps(ctx, a.user, pat); return err },
		"preview": func() error {
			_, err := a.s.PreviewApp(ctx, a.user, pat, model.PreviewAppRequest{URL: calendarOrigin})
			return err
		},
		"install": func() error {
			_, err := a.s.InstallApp(ctx, a.user, pat, model.InstallAppRequest{URL: calendarOrigin, Access: "read"})
			return err
		},
		"install-by-id": func() error {
			_, err := a.s.InstallApp(ctx, a.user, pat, model.InstallAppRequest{ID: notes.String()})
			return err
		},
		"update": func() error {
			_, err := a.s.UpdateUserApp(ctx, a.user, pat, model.AppIDRequest{ID: notes.String()})
			return err
		},
		"uninstall": func() error {
			_, err := a.s.UninstallApp(ctx, a.user, pat, model.AppIDRequest{ID: notes.String()})
			return err
		},
		"approve": func() error {
			_, err := a.s.ApproveApp(ctx, a.user, pat, approveReq(notes, notesApproval()))
			return err
		},
		"order": func() error {
			_, err := a.s.SetAppOrder(ctx, a.user, pat, model.SetAppOrderRequest{IDs: []string{notes.String()}})
			return err
		},
	}
	fetches := a.f.callCount()
	for name, call := range calls {
		err := call()
		u, ok := errs.AsUnauthorized(err)
		if !ok || u.Msg != "Invalid access token" {
			t.Errorf("%s: %v, want the frozen 401", name, err)
		}
	}
	if clientCount(t, a.db) != before || a.f.callCount() != fetches || len(a.order.set) != 0 {
		t.Fatal("a refused call stored or fetched something")
	}
	if _, err := a.s.repo.GetInstall(ctx, a.user, notes); !isNotFound(err) {
		t.Fatalf("install row written: %v", err)
	}
}

func TestListUserApps_LocalizedOrderedAndUninstalledListed(t *testing.T) {
	a := newAppsFixture(t)
	m := notesManifest("Notes", model.TokenScopeWrite, false)
	m.Names = map[string]string{"ru": "Заметки"}
	a.f.serve(notesOrigin, m, appLogo)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	notes := c.ID
	other := a.globalNotesAt(t, "https://other.example.test")
	calendar := a.installCalendar(t, a.user)
	if _, err := a.s.repo.SetLauncherText(ctx, a.user, calendar, "3 due", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := a.s.repo.SetInstallUninstalled(ctx, a.user, other, time.Now()); err != nil {
		t.Fatal(err)
	}
	a.order.order = map[vo.Id][]string{a.user: {calendar.String(), vo.NewId().String(), notes.String()}}

	views, err := a.s.ListUserApps(reqctx.WithLanguage(ctx, "ru"), a.user, session)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, v := range views {
		ids = append(ids, v.ID)
	}
	if want := []string{calendar.String(), notes.String(), other.String()}; !slices.Equal(ids, want) {
		t.Fatalf("order %v, want %v", ids, want)
	}
	n := views[1]
	if n.Name != "Заметки" || !n.IsGlobal || !n.IsInstalled || n.IsApproved || n.Access != "write" || n.Origin != notesOrigin || n.Page != "/" {
		t.Fatalf("notes %+v", n)
	}
	if !strings.HasPrefix(n.Logo, "data:image/png;base64,") {
		t.Fatalf("logo %q", n.Logo)
	}
	cal := views[0]
	if cal.Name != "Calendar" || cal.IsGlobal || !cal.IsInstalled || !cal.IsApproved || cal.LauncherText != "3 due" {
		t.Fatalf("calendar %+v", cal)
	}
	if o := views[2]; o.IsInstalled || o.IsApproved {
		t.Fatalf("uninstalled global %+v", o)
	}
}

func (a appsFixture) globalNotesAt(t *testing.T, origin string) vo.Id {
	t.Helper()
	a.f.serve(origin, notesManifest("Other", model.TokenScopeRead, false), nil)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Other", origin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func TestListUserApps_DisabledServerIsEmpty(t *testing.T) {
	a := newAppsFixture(t)
	a.globalNotes(t)
	a.s.issuer = ""
	views, err := a.s.ListUserApps(ctx, a.user, session)
	if err != nil || views == nil || len(views) != 0 {
		t.Fatalf("%v %v", views, err)
	}
	_, err = a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: calendarOrigin})
	if !hasCode(err, errs.CodeAuthServerDisabled) {
		t.Fatalf("preview: %v", err)
	}
	_, err = a.s.SetAppOrder(ctx, a.user, session, model.SetAppOrderRequest{})
	if !hasCode(err, errs.CodeAuthServerDisabled) {
		t.Fatalf("order: %v", err)
	}
}

func TestPreviewApp_DisabledInstall(t *testing.T) {
	a := newAppsFixture(t)
	a.s.SetUserInstall(false)
	_, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: calendarOrigin})
	if !hasCode(err, errs.CodeAuthServerAppInstallDisabled) {
		t.Fatalf("preview: %v", err)
	}
	_, err = a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: calendarOrigin, Access: "read"})
	if !hasCode(err, errs.CodeAuthServerAppInstallDisabled) {
		t.Fatalf("install: %v", err)
	}
	if a.f.callCount() != 0 {
		t.Fatal("fetched while installing by address is off")
	}
}

func TestPreviewApp_MapsFetchErrors(t *testing.T) {
	a := newAppsFixture(t)
	for _, tc := range []struct {
		err  error
		code string
	}{{ErrManifestUnavailable, errs.CodeAuthServerManifestUnavailable}, {ErrManifestInvalid, errs.CodeAuthServerManifestInvalid}} {
		a.f.err = tc.err
		_, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: "Calendar.Example.Test/path?q=1"})
		if !hasCode(err, tc.code) {
			t.Fatalf("%v: %v", tc.err, err)
		}
		if c := a.f.lastCall(); c.policy != (FetchPolicy{}) || c.origin != calendarOrigin {
			t.Fatalf("fetch %+v", c)
		}
	}
}

func TestPreviewApp_ReportsExisting(t *testing.T) {
	a := newAppsFixture(t)
	res, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: calendarOrigin})
	if err != nil || res.ExistingID != "" || res.Name != "Calendar" || res.Access != "read" || res.Origin != calendarOrigin ||
		!strings.HasPrefix(res.Logo, "data:image/png;base64,") {
		t.Fatalf("%+v %v", res, err)
	}
	if clientCount(t, a.db) != 0 {
		t.Fatal("preview stored a client")
	}
	calendar := a.installCalendar(t, a.user)
	res, err = a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: calendarOrigin})
	if err != nil || res.ExistingID != calendar.String() {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestInstallApp_ByAddressStoresClientAndApproval(t *testing.T) {
	a := newAppsFixture(t)
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: calendarOrigin, Access: "read"})
	if err != nil {
		t.Fatal(err)
	}
	if v.IsGlobal || !v.IsInstalled || !v.IsApproved || v.Name != "Calendar" || !strings.HasPrefix(v.Logo, "data:image/png;base64,") {
		t.Fatalf("%+v", v)
	}
	id := vo.MustParseId(v.ID)
	c, err := a.s.repo.GetClient(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if c.OwnerUserID == nil || !c.OwnerUserID.Equal(a.user) || c.IsGlobal || c.SecretHash != nil || c.LastUsedAt == nil ||
		!slices.Equal(c.RedirectURIs, []string{calendarOrigin}) || c.Name != "Calendar" || c.App == nil || c.App.Origin != calendarOrigin {
		t.Fatalf("%+v", c)
	}
	in, err := a.s.repo.GetInstall(ctx, a.user, id)
	if err != nil {
		t.Fatal(err)
	}
	want := model.AppPermissions{Origin: calendarOrigin, Access: model.TokenScopeRead}
	if !in.IsApprovedFor(want) || in.ApprovalID == nil {
		t.Fatalf("%+v", in)
	}
	if !slices.ContainsFunc(a.creds.locked, a.user.Equal) {
		t.Fatal("the user row was not locked")
	}
}

func TestInstallApp_SnapshotDiffers(t *testing.T) {
	a := newAppsFixture(t)
	for _, req := range []model.InstallAppRequest{
		{URL: calendarOrigin, Access: "write"},
		{URL: calendarOrigin, Access: "read", Notifications: true},
	} {
		_, err := a.s.InstallApp(ctx, a.user, session, req)
		if !hasCode(err, errs.CodeAuthServerManifestChanged) {
			t.Fatalf("%+v: %v", req, err)
		}
	}
	if clientCount(t, a.db) != 0 {
		t.Fatal("a client was stored")
	}
}

func TestInstallApp_ExistingReturnedNoSecondClient(t *testing.T) {
	a := newAppsFixture(t)
	first := a.installCalendar(t, a.user)
	second := a.installCalendar(t, a.user)
	if !first.Equal(second) || clientCount(t, a.db) != 1 {
		t.Fatalf("%s %s, %d clients", first, second, clientCount(t, a.db))
	}

	notes := a.globalNotes(t)
	if err := a.s.repo.SetInstallUninstalled(ctx, a.user, notes, time.Now()); err != nil {
		t.Fatal(err)
	}
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: notesOrigin, Access: "write"})
	if err != nil || v.ID != notes.String() || !v.IsInstalled || v.IsApproved || clientCount(t, a.db) != 2 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestInstallApp_ByIDPutsGlobalBack(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	if err := a.s.repo.SetInstallUninstalled(ctx, a.user, notes, time.Now()); err != nil {
		t.Fatal(err)
	}
	fetches := a.f.callCount()
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()})
	if err != nil || !v.IsInstalled || v.IsApproved || !v.IsGlobal {
		t.Fatalf("%+v %v", v, err)
	}
	if in, err := a.s.repo.GetInstall(ctx, a.user, notes); err != nil || in.State != model.AppInstallConsentRequired {
		t.Fatalf("a reinstalled app needs consent again: %+v %v", in, err)
	}
	if a.f.callCount() != fetches {
		t.Fatal("install by id fetched")
	}

	calendar := a.installCalendar(t, a.user)
	for _, id := range []vo.Id{calendar, vo.NewId()} {
		_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: id.String()})
		if !hasCode(err, errs.CodeAuthServerAppNotFound) {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func TestInstallApp_RateLimited(t *testing.T) {
	a := newAppsFixture(t)
	limited := errs.NewTooManyRequestsRetryAfter(ratelimit.Message, 30)
	a.s.limiter = &countingLimiter{err: limited}
	for _, call := range []func() error{
		func() error {
			_, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: calendarOrigin})
			return err
		},
		func() error {
			_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: calendarOrigin, Access: "read"})
			return err
		},
	} {
		if err := call(); !errors.Is(err, limited) {
			t.Fatalf("%v", err)
		}
	}
	if a.f.callCount() != 0 {
		t.Fatal("fetched while rate limited")
	}
	if l := a.s.limiter.(*countingLimiter); l.calls[0] != RateScopeAppInstall+":"+a.user.String() {
		t.Fatalf("%v", l.calls)
	}
}

func TestInstallApp_RealLimiterCountsAttempts(t *testing.T) {
	a := newAppsFixture(t)
	a.s.limiter = ratelimit.New(ratelimit.Config{Window: time.Hour, Limits: map[string]int{RateScopeAppInstall: 20}}, a.s.clock)
	for i := range 20 {
		if _, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: calendarOrigin}); err != nil {
			t.Fatalf("preview %d: %v", i, err)
		}
	}
	_, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: calendarOrigin})
	if _, ok := errs.AsTooManyRequests(err); !ok {
		t.Fatalf("21st preview: %v", err)
	}
}

func TestUninstallApp_GlobalRevokesOnlyThisUser(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	other := newUser(t, a.db, fixture.User{})
	now := a.s.clock.Now()
	for _, u := range []vo.Id{a.user, other} {
		if _, err := a.s.ApproveApp(ctx, u, session, approveReq(notes, notesApproval())); err != nil {
			t.Fatal(err)
		}
		in, err := a.s.repo.GetInstall(ctx, u, notes)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.s.repo.SetLauncherText(ctx, u, notes, "1", now); err != nil {
			t.Fatal(err)
		}
		insertAppCode(t, a.s, u, notes, *in.ApprovalID)
	}
	appGrant := insertGrant(t, a.s, a.user, notes, now, nil)
	redirectGrant := insertGrant(t, a.s, a.user, notes, now, nil)
	otherGrant := insertGrant(t, a.s, other, notes, now, nil)

	if _, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	in, err := a.s.repo.GetInstall(ctx, a.user, notes)
	if err != nil || in.State != model.AppInstallUninstalled || in.LauncherText != "" {
		t.Fatalf("%+v %v", in, err)
	}
	if codeCount(t, a.db, a.user) != 0 || !isRevoked(t, a.s, appGrant) || !isRevoked(t, a.s, redirectGrant) {
		t.Fatal("the user's codes and grants must go")
	}
	if !isApproved(t, a.s, other, notes) || codeCount(t, a.db, other) != 1 || isRevoked(t, a.s, otherGrant) {
		t.Fatal("the other user must keep everything")
	}
	views, err := a.s.ListUserApps(ctx, a.user, session)
	if err != nil || viewByID(views, notes) == nil || viewByID(views, notes).IsInstalled {
		t.Fatalf("%+v %v", views, err)
	}
}

func TestUninstallApp_UserAppDeletesClient(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	grant := insertGrant(t, a.s, a.user, calendar, a.s.clock.Now(), nil)
	if _, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: calendar.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.repo.GetClient(ctx, calendar); !isNotFound(err) {
		t.Fatalf("client kept: %v", err)
	}
	if !slices.ContainsFunc(a.creds.revoked, grant.Equal) {
		t.Fatal("the grant's tokens were not revoked")
	}
}

func TestUninstallApp_Foreign(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	guest := newUser(t, a.db, fixture.User{})
	for _, id := range []vo.Id{calendar, vo.NewId()} {
		_, err := a.s.UninstallApp(ctx, guest, session, model.AppIDRequest{ID: id.String()})
		if !hasCode(err, errs.CodeAuthServerAppNotFound) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if _, err := a.s.repo.GetClient(ctx, calendar); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateUserApp_GlobalRefused(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	_, err := a.s.UpdateUserApp(ctx, a.user, session, model.AppIDRequest{ID: notes.String()})
	if !hasCode(err, errs.CodeAuthServerAppGlobal) {
		t.Fatalf("%v", err)
	}
	calendar := a.installCalendar(t, a.user)
	guest := newUser(t, a.db, fixture.User{})
	if _, err := a.s.UpdateUserApp(ctx, guest, session, model.AppIDRequest{ID: calendar.String()}); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Fatalf("foreign: %v", err)
	}

	a.f.serve(calendarOrigin, notesManifest("Calendar 2", model.TokenScopeRead, false), nil)
	v, err := a.s.UpdateUserApp(ctx, a.user, session, model.AppIDRequest{ID: calendar.String()})
	if err != nil || v.Name != "Calendar 2" || !v.IsApproved {
		t.Fatalf("%+v %v", v, err)
	}
	a.f.err = ErrManifestInvalid
	if _, err := a.s.UpdateUserApp(ctx, a.user, session, model.AppIDRequest{ID: calendar.String()}); !hasCode(err, errs.CodeAuthServerManifestInvalid) {
		t.Fatalf("invalid: %v", err)
	}
}

func TestApproveApp_StoresSnapshotAndIsIdempotent(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	v, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval()))
	if err != nil || !v.IsApproved || !v.IsInstalled {
		t.Fatalf("%+v %v", v, err)
	}
	first, err := a.s.repo.GetInstall(ctx, a.user, notes)
	if err != nil || !first.IsApprovedFor(model.AppPermissions{Origin: notesOrigin, Access: model.TokenScopeWrite}) {
		t.Fatalf("%+v %v", first, err)
	}
	if _, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	second, err := a.s.repo.GetInstall(ctx, a.user, notes)
	if err != nil || !second.ApprovalID.Equal(*first.ApprovalID) {
		t.Fatalf("approval id moved: %v %v", second.ApprovalID, err)
	}
}

func TestApproveApp_SnapshotMismatch(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	for _, r := range []model.ApproveAppRequest{
		{Origin: notesOrigin, Access: "read"},
		{Origin: notesOrigin, Access: "write", Notifications: true},
		{Origin: calendarOrigin, Access: "write"},
	} {
		_, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, r))
		if !hasCode(err, errs.CodeAuthServerManifestChanged) {
			t.Fatalf("%+v: %v", r, err)
		}
	}
	if isApproved(t, a.s, a.user, notes) {
		t.Fatal("approved on a mismatch")
	}
}

func TestApproveApp_UninstalledGlobal(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	if err := a.s.repo.SetInstallUninstalled(ctx, a.user, notes, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval()))
	if !hasCode(err, errs.CodeAuthServerAppNotInstalled) {
		t.Fatalf("%v", err)
	}
	calendar := a.installCalendar(t, newUser(t, a.db, fixture.User{}))
	_, err = a.s.ApproveApp(ctx, a.user, session, model.ApproveAppRequest{ID: calendar.String(), Origin: calendarOrigin, Access: "read"})
	if !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Fatalf("foreign: %v", err)
	}
}

func TestSetAppOrder_KeepsVisibleOnly(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	own := a.installCalendar(t, a.user)
	a.f.serve("https://foreign.example.test", notesManifest("Foreign", model.TokenScopeRead, false), nil)
	fv, err := a.s.InstallApp(ctx, newUser(t, a.db, fixture.User{}), session, model.InstallAppRequest{URL: "https://foreign.example.test", Access: "read"})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{fv.ID, own.String(), vo.NewId().String(), notes.String()}
	if _, err := a.s.SetAppOrder(ctx, a.user, session, model.SetAppOrderRequest{IDs: ids}); err != nil {
		t.Fatal(err)
	}
	if got, want := a.order.set[len(a.order.set)-1], []string{own.String(), notes.String()}; !slices.Equal(got, want) {
		t.Fatalf("stored %v, want %v", got, want)
	}
}

// The session is checked again under the user row lock: a reclaim that
// commits between the first check and the lock leaves nothing written.
func TestAppWrites_RecheckSessionUnderTheLock(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	calendar := a.installCalendar(t, a.user)
	if err := a.s.repo.SetInstallUninstalled(ctx, a.user, notes, time.Now()); err != nil {
		t.Fatal(err)
	}
	other := a.globalNotesAt(t, "https://other.example.test")
	a.f.serve("https://new.example.test", notesManifest("New", model.TokenScopeRead, false), nil)
	clients := clientCount(t, a.db)
	a.creds.onLock = func(context.Context) { delete(a.creds.liveSessions, session) }
	for name, call := range map[string]func() error{
		"approve": func() error {
			_, err := a.s.ApproveApp(ctx, a.user, session, model.ApproveAppRequest{ID: other.String(), Origin: "https://other.example.test", Access: "read"})
			return err
		},
		"install-by-id": func() error {
			_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()})
			return err
		},
		"install-by-address": func() error {
			_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: "https://new.example.test", Access: "read"})
			return err
		},
		"uninstall": func() error {
			_, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: calendar.String()})
			return err
		},
	} {
		a.creds.liveSessions[session] = true
		err := call()
		if u, ok := errs.AsUnauthorized(err); !ok || u.Msg != "Invalid access token" {
			t.Errorf("%s: %v, want the frozen 401", name, err)
		}
	}
	if isApproved(t, a.s, a.user, other) {
		t.Fatal("approved")
	}
	if in, err := a.s.repo.GetInstall(ctx, a.user, notes); err != nil || in.State != model.AppInstallUninstalled {
		t.Fatalf("uninstalled mark dropped: %+v %v", in, err)
	}
	if clientCount(t, a.db) != clients || !isApproved(t, a.s, a.user, calendar) {
		t.Fatal("a client was stored or deleted, or the approval dropped")
	}
}

const alertsOrigin = "https://alerts.example.test"

// globalAlerts registers the operator's Alerts app, whose manifest asks for
// notifications (access read).
func (a appsFixture) globalAlerts(t *testing.T) vo.Id {
	t.Helper()
	a.f.serve(alertsOrigin, notesManifest("Alerts", model.TokenScopeRead, true), nil)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Alerts", alertsOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func alertsApproval(id vo.Id, acknowledged bool) model.ApproveAppRequest {
	return model.ApproveAppRequest{ID: id.String(), Origin: alertsOrigin, Access: "read", Notifications: true,
		NotificationsAcknowledged: acknowledged}
}

func mustInstall(t *testing.T, s *Service, user, client vo.Id) *model.OAuthAppInstall {
	t.Helper()
	in, err := s.repo.GetInstall(ctx, user, client)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestApproveApp_WithoutAcknowledgementNeverGrantsNotifications(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	v, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, false))
	if err != nil || v.IsApproved || !v.IsInstalled {
		t.Fatalf("%+v %v", v, err)
	}
	first := mustInstall(t, a.s, a.user, alerts)
	if first.State != model.AppInstallApproved || first.Approved == nil || first.Approved.Notifications {
		t.Fatalf("stored %+v", first)
	}
	if _, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, false)); err != nil {
		t.Fatal(err)
	}
	if again := mustInstall(t, a.s, a.user, alerts); !again.ApprovalID.Equal(*first.ApprovalID) || again.Approved.Notifications {
		t.Fatalf("a repeated unacknowledged approval wrote again: %+v", again)
	}
}

func TestApproveApp_WithAcknowledgementGrants(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	a.s.clock.(*fixedClock).Advance(700 * time.Millisecond)
	since := a.s.clock.Now().Truncate(time.Second)
	v, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, true))
	if err != nil || !v.IsApproved {
		t.Fatalf("%+v %v", v, err)
	}
	in := mustInstall(t, a.s, a.user, alerts)
	if in.Approved == nil || !in.Approved.Notifications || !in.NotifySend || !in.NotifyDot || in.NotifySendSince == nil ||
		!in.NotifySendSince.Equal(since) {
		t.Fatalf("stored %+v", in)
	}
}

func TestApproveApp_AcknowledgementAfterAPlainApprovalKeepsGrants(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	if _, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, false)); err != nil {
		t.Fatal(err)
	}
	plain := mustInstall(t, a.s, a.user, alerts)
	grant := insertGrant(t, a.s, a.user, alerts, a.s.clock.Now(), nil)
	v, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, true))
	if err != nil || !v.IsApproved {
		t.Fatalf("%+v %v", v, err)
	}
	in := mustInstall(t, a.s, a.user, alerts)
	if in.ApprovalID.Equal(*plain.ApprovalID) || !in.Approved.Notifications {
		t.Fatalf("the acknowledged approval must be a new generation: %+v", in)
	}
	if isRevoked(t, a.s, grant) {
		t.Fatal("the grant was revoked")
	}
}

func TestApproveApp_StaleTabCannotDowngradeAConsentedInstall(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	if _, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, true)); err != nil {
		t.Fatal(err)
	}
	consented := mustInstall(t, a.s, a.user, alerts)
	v, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, false))
	if err != nil || !v.IsApproved {
		t.Fatalf("%+v %v", v, err)
	}
	if in := mustInstall(t, a.s, a.user, alerts); !in.ApprovalID.Equal(*consented.ApprovalID) || !in.Approved.Notifications {
		t.Fatalf("a stale tab downgraded the install: %+v", in)
	}
}

func TestApproveApp_AcknowledgementIsIgnoredWhenTheManifestDoesNotAsk(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	req := approveReq(notes, notesApproval())
	req.NotificationsAcknowledged = true
	v, err := a.s.ApproveApp(ctx, a.user, session, req)
	if err != nil || !v.IsApproved {
		t.Fatalf("%+v %v", v, err)
	}
	if in := mustInstall(t, a.s, a.user, notes); in.Approved == nil || in.Approved.Notifications {
		t.Fatalf("stored %+v", in)
	}
}

func TestApproveApp_NotificationsMismatchIsStillManifestChanged(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	for _, ack := range []bool{false, true} {
		req := alertsApproval(alerts, ack)
		req.Notifications = false
		if _, err := a.s.ApproveApp(ctx, a.user, session, req); !hasCode(err, errs.CodeAuthServerManifestChanged) {
			t.Fatalf("acknowledged %v: %v", ack, err)
		}
	}
	if isApproved(t, a.s, a.user, alerts) {
		t.Fatal("approved on a mismatch")
	}
}

// The state the migration leaves: approved installs of apps that ask for
// notifications, the permission off, live grants. A bundle loaded before the
// deploy never sends the acknowledgement, and none of its bodies may grant.
func TestAfterTheUpgrade_OldBodiesNeverGrantNotifications(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	a.f.serve(calendarOrigin, notesManifest("Calendar", model.TokenScopeRead, true), appLogo)
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: calendarOrigin, Access: "read", Notifications: true})
	if err != nil {
		t.Fatal(err)
	}
	calendar := vo.MustParseId(v.ID)
	now := a.s.clock.Now().UTC()
	type seeded struct {
		approval, grant vo.Id
	}
	apps := map[vo.Id]seeded{}
	for _, s := range []struct {
		id     vo.Id
		origin string
	}{{alerts, alertsOrigin}, {calendar, calendarOrigin}} {
		approval := vo.NewId()
		if err := a.s.repo.UpsertApprovedInstall(ctx, &model.OAuthAppInstall{UserID: a.user, ClientID: s.id, State: model.AppInstallApproved,
			Approved:   &model.AppPermissions{Origin: s.origin, Access: model.TokenScopeRead},
			ApprovalID: &approval, ApprovedAt: &now, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		apps[s.id] = seeded{approval: approval, grant: insertGrant(t, a.s, a.user, s.id, now, nil)}
	}
	check := func(step string) {
		t.Helper()
		for id, want := range apps {
			in := mustInstall(t, a.s, a.user, id)
			if in.Approved == nil || in.Approved.Notifications || !in.ApprovalID.Equal(want.approval) {
				t.Fatalf("%s: install of %s = %+v", step, id, in)
			}
			if isRevoked(t, a.s, want.grant) {
				t.Fatalf("%s: grant of %s revoked", step, id)
			}
		}
	}
	check("seeded")
	for range 2 {
		for _, req := range []model.ApproveAppRequest{
			{ID: alerts.String(), Origin: alertsOrigin, Access: "read", Notifications: true},
			{ID: calendar.String(), Origin: calendarOrigin, Access: "read", Notifications: true},
		} {
			if _, err := a.s.ApproveApp(ctx, a.user, session, req); err != nil {
				t.Fatal(err)
			}
			check("approve-app " + req.ID)
		}
		if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: calendarOrigin, Access: "read", Notifications: true}); err != nil {
			t.Fatal(err)
		}
		check("install-app by address")
		if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: alerts.String()}); err != nil {
			t.Fatal(err)
		}
		check("install-app by id")
	}
}

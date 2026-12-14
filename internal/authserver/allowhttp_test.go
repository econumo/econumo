package authserver

import (
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	httpPrivateOrigin  = "http://192.168.1.5:8206"
	httpsPrivateOrigin = "https://192.168.1.5"
	httpPublicOrigin   = "http://notes.example.test"
	loopbackOrigin     = "http://127.0.0.1:8206"
)

var allowHTTPPolicy = FetchPolicy{AllowPrivate: true, AllowHTTP: true}

func wantURLFieldError(t *testing.T, name string, err error, key string) {
	t.Helper()
	v, ok := errs.AsValidation(err)
	if !ok || len(v.Fields) != 1 || v.Fields[0].Key != key || v.Fields[0].Code != errs.CodeInvalidFormat {
		t.Errorf("%s: err = %v, want the %s field error", name, err, key)
	}
}

// With ECONUMO_APPS_ALLOW_HTTP off an http address is refused as before the
// switch existed, and nothing is fetched.
func TestAllowHTTPOff_RefusesHTTPAddresses(t *testing.T) {
	a := newAppsFixture(t)
	for _, origin := range []string{httpPrivateOrigin, httpPublicOrigin} {
		a.f.serve(origin, notesManifest("Notes", model.TokenScopeRead, false), nil)
		calls := a.f.callCount()
		_, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: origin})
		wantURLFieldError(t, "preview "+origin, err, "url")
		_, err = a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: origin, Permissions: []string{"read"}})
		wantURLFieldError(t, "install "+origin, err, "url")
		_, err = a.s.ApproveApp(ctx, a.user, session, model.ApproveAppRequest{ID: vo.NewId().String(), Origin: origin, Permissions: []string{"read"}})
		wantURLFieldError(t, "approve "+origin, err, "origin")
		if a.f.callCount() != calls {
			t.Errorf("%s was fetched", origin)
		}
	}
}

// With the switch off an https or loopback address is fetched behind the
// private-address guard, as before the switch existed.
func TestAllowHTTPOff_FetchesBehindTheGuard(t *testing.T) {
	a := newAppsFixture(t)
	for _, origin := range []string{httpsPrivateOrigin, loopbackOrigin, calendarOrigin} {
		a.f.serve(origin, notesManifest("Notes", model.TokenScopeRead, false), nil)
		if _, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: origin}); err != nil {
			t.Fatalf("%s: %v", origin, err)
		}
		if c := a.f.lastCall(); c != (fetchCall{origin, FetchPolicy{}}) {
			t.Errorf("%s: fetch %+v, want the guarded one", origin, c)
		}
	}
}

func TestAllowHTTPOn_InstallsEveryAddressKind(t *testing.T) {
	for _, origin := range []string{httpPrivateOrigin, httpsPrivateOrigin, httpPublicOrigin, loopbackOrigin} {
		a := newAppsFixture(t)
		a.s.SetAppsAllowHTTP(true)
		a.f.serve(origin, notesManifest("Notes", model.TokenScopeRead, false), nil)
		p, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: origin + "/some/page"})
		if err != nil || p.Origin != origin {
			t.Fatalf("%s: preview %+v %v", origin, p, err)
		}
		if c := a.f.lastCall(); c != (fetchCall{origin, allowHTTPPolicy}) {
			t.Errorf("%s: fetch %+v", origin, c)
		}
		v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: origin, Permissions: []string{"read"}})
		if err != nil || !v.IsApproved {
			t.Fatalf("%s: install %+v %v", origin, v, err)
		}
		id := vo.MustParseId(v.ID)
		if _, err := a.s.ApproveApp(ctx, a.user, session, model.ApproveAppRequest{ID: v.ID, Origin: origin, Permissions: []string{"read"}}); err != nil {
			t.Errorf("%s: approve %v", origin, err)
		}
		if _, err := exchangeApp(a.s, id, origin, a.issue(t, id, origin)); err != nil {
			t.Errorf("%s: exchange %v", origin, err)
		}
		if origins, err := a.s.AppOrigins(ctx); err != nil || !slices.Contains(origins, origin) {
			t.Errorf("%s: origins %v %v", origin, origins, err)
		}
	}
}

// httpRig has the global Notes app, the Calendar app (https, public) and an
// app on a private http address, all approved and connected by the user,
// installed while ECONUMO_APPS_ALLOW_HTTP was on.
type httpRig struct {
	userInstallRig
	local      vo.Id
	localCode  string
	localGrant connected
}

func newHTTPRig(t *testing.T) httpRig {
	t.Helper()
	r := httpRig{userInstallRig: newUserInstallRig(t)}
	r.s.SetAppsAllowHTTP(true)
	r.f.serve(httpPrivateOrigin, notesManifest("Local", model.TokenScopeRead, false), nil)
	v, err := r.s.InstallApp(ctx, r.user, session, model.InstallAppRequest{URL: httpPrivateOrigin, Permissions: []string{"read"}})
	if err != nil {
		t.Fatal(err)
	}
	r.local = vo.MustParseId(v.ID)
	r.localCode = r.issue(t, r.local, httpPrivateOrigin)
	r.localGrant = r.connect(t, r.local, httpPrivateOrigin)
	return r
}

func TestAllowHTTPTurnedOff_LocalAppIsInert(t *testing.T) {
	r := newHTTPRig(t)
	r.s.SetAppsAllowHTTP(false)

	if got := r.listed(t); !slices.Equal(got, []vo.Id{r.notes, r.calendar}) {
		t.Fatalf("listed %v, want the global and the https app", got)
	}
	if _, err := r.s.IssueAppCode(ctx, r.user, session, appCodeReq(r.local, httpPrivateOrigin)); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Errorf("issue-app-code: %v", err)
	}
	fetches := r.f.callCount()
	if _, err := r.s.UpdateUserApp(ctx, r.user, session, model.AppIDRequest{ID: r.local.String()}); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Errorf("update-app: %v", err)
	}
	if r.f.callCount() != fetches {
		t.Error("update-app fetched an inert app")
	}
	if origins, err := r.s.AppOrigins(ctx); err != nil || !slices.Equal(origins, []string{calendarOrigin, notesOrigin}) {
		t.Errorf("origins %v %v", origins, err)
	}
	if _, err := r.s.GrantApp(ctx, r.localGrant.grant); !isNotFound(err) {
		t.Errorf("grant of an inert app: %v", err)
	}
	if _, err := exchangeApp(r.s, r.local, httpPrivateOrigin, r.localCode); err == nil {
		t.Error("an inert app's code was exchanged")
	} else {
		wantOAuth(t, err, "invalid_grant")
	}
	if _, err := refreshSecret(r.s, r.local.String(), "", r.localGrant.refresh); err == nil {
		t.Error("an inert app's grant was refreshed")
	} else {
		wantOAuth(t, err, "invalid_grant")
	}
	if _, err := r.s.GrantApp(ctx, r.calGrant); err != nil {
		t.Errorf("the https app: %v", err)
	}
	if _, err := r.s.GrantApp(ctx, r.notesGrant); err != nil {
		t.Errorf("the global app: %v", err)
	}

	r.clock.Advance(ManifestRefreshInterval + time.Hour)
	calls := r.f.callCount()
	if n := r.s.RefreshDueApps(ctx); n != 2 {
		t.Fatalf("refreshed %d, want the global and the https app", n)
	}
	r.f.mu.Lock()
	got := slices.Clone(r.f.calls[calls:])
	r.f.mu.Unlock()
	if len(got) != 2 || got[0] != (fetchCall{notesOrigin, globalFetchPolicy}) || got[1] != (fetchCall{calendarOrigin, FetchPolicy{}}) {
		t.Fatalf("fetches %+v", got)
	}

	if _, err := r.s.UninstallApp(ctx, r.user, session, model.AppIDRequest{ID: r.local.String()}); err != nil {
		t.Fatalf("uninstall of an inert app: %v", err)
	}
	if _, err := r.s.repo.GetClient(ctx, r.local); !isNotFound(err) {
		t.Fatalf("the inert app was not deleted: %v", err)
	}
}

func TestAllowHTTPTurnedBackOn_RestoresTheApp(t *testing.T) {
	r := newHTTPRig(t)
	r.s.SetAppsAllowHTTP(false)
	r.s.SetAppsAllowHTTP(true)
	if got := r.listed(t); !slices.Contains(got, r.local) {
		t.Fatalf("listed %v", got)
	}
	if v := viewByID(mustList(t, r.userInstallRig), r.local); v == nil || !v.IsApproved {
		t.Fatalf("the approval is gone: %+v", v)
	}
	if origins, _ := r.s.AppOrigins(ctx); !slices.Contains(origins, httpPrivateOrigin) {
		t.Errorf("origins %v", origins)
	}
	if g, err := r.s.GrantApp(ctx, r.localGrant.grant); err != nil || g.AppOrigin != httpPrivateOrigin {
		t.Errorf("grant %+v %v", g, err)
	}
	if _, err := exchangeApp(r.s, r.local, httpPrivateOrigin, r.localCode); err != nil {
		t.Errorf("the code issued before: %v", err)
	}
	if _, err := refreshSecret(r.s, r.local.String(), "", r.localGrant.refresh); err != nil {
		t.Errorf("refresh %v", err)
	}
	r.clock.Advance(ManifestRefreshInterval + time.Hour)
	r.s.RefreshDueApps(ctx)
	r.f.mu.Lock()
	calls := slices.Clone(r.f.calls)
	r.f.mu.Unlock()
	if !slices.Contains(calls, fetchCall{httpPrivateOrigin, allowHTTPPolicy}) || !slices.Contains(calls, fetchCall{notesOrigin, globalFetchPolicy}) {
		t.Errorf("refresh fetches %+v", calls)
	}
}

// The switch is about apps installed by address: a global app keeps its
// trusted fetch and is never made inert by it.
func TestAllowHTTP_GlobalAppUnaffected(t *testing.T) {
	a := newAppsFixture(t)
	a.f.serve(loopbackOrigin, notesManifest("Local", model.TokenScopeRead, false), nil)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Local", loopbackOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.f.lastCall(); got != (fetchCall{loopbackOrigin, globalFetchPolicy}) {
		t.Fatalf("fetch %+v", got)
	}
	for _, on := range []bool{false, true} {
		a.s.SetAppsAllowHTTP(on)
		if origins, _ := a.s.AppOrigins(ctx); !slices.Contains(origins, loopbackOrigin) {
			t.Errorf("allow http %v: origins %v", on, origins)
		}
		if _, err := a.s.RefreshApp(ctx, c.ID); err != nil {
			t.Fatalf("allow http %v: refresh %v", on, err)
		}
		if got := a.f.lastCall(); got != (fetchCall{loopbackOrigin, globalFetchPolicy}) {
			t.Errorf("allow http %v: fetch %+v", on, got)
		}
	}
}

// Validate leaves an http address's grant check to the service: with the
// switch on a bad grant answers the grant error, as for an https address.
func TestAllowHTTPOn_BadGrantAnswersTheGrantError(t *testing.T) {
	a := newAppsFixture(t)
	a.s.SetAppsAllowHTTP(true)
	a.f.serve(httpPrivateOrigin, notesManifest("Notes", model.TokenScopeRead, false), nil)
	calls := a.f.callCount()
	for name, call := range map[string]func() error{
		"install": func() error {
			_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: httpPrivateOrigin, Permissions: []string{"read"}, Grant: []string{"write"}})
			return err
		},
		"approve": func() error {
			_, err := a.s.ApproveApp(ctx, a.user, session, model.ApproveAppRequest{ID: vo.NewId().String(), Origin: httpPrivateOrigin, Permissions: []string{"read"}, Grant: []string{"read"}})
			return err
		},
	} {
		v, ok := errs.AsValidation(call())
		if !ok || len(v.Fields) != 1 || v.Fields[0].Key != "grant" || v.Fields[0].Code != errs.CodeInvalidChoice ||
			v.Fields[0].Message != "The value you selected is not a valid choice." {
			t.Errorf("%s: %+v, want the grant field error", name, v)
		}
	}
	if a.f.callCount() != calls {
		t.Error("a refused request fetched the app")
	}
	a.s.SetAppsAllowHTTP(false)
	_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: httpPrivateOrigin, Permissions: []string{"read"}, Grant: []string{"write"}})
	wantURLFieldError(t, "switch off", err, "url")
}

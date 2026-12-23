package authserver

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const notesOrigin = "https://notes.example.test"

type fetchCall struct {
	origin string
	policy FetchPolicy
}

// fakeFetcher answers per origin. hook, when set, runs once before the answer
// is returned, outside the mutex, so it may re-enter the fetcher.
type fakeFetcher struct {
	mu    sync.Mutex
	calls []fetchCall
	apps  map[string]model.FetchedApp
	err   error
	hook  func()
}

func newFakeFetcher() *fakeFetcher { return &fakeFetcher{apps: map[string]model.FetchedApp{}} }

func (f *fakeFetcher) serve(origin string, m model.AppManifest, logo *model.AppLogo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.apps[origin] = model.FetchedApp{Origin: origin, Manifest: m, Logo: logo}
}

// serveUnknownOffline answers m with offline: true and a reset page that gave
// no answer.
func (f *fakeFetcher) serveUnknownOffline(origin string, m model.AppManifest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m.Offline = false
	f.apps[origin] = model.FetchedApp{Origin: origin, Manifest: m, OfflineUnknown: true}
}

func (f *fakeFetcher) FetchManifest(_ context.Context, origin string, policy FetchPolicy) (model.FetchedApp, error) {
	f.mu.Lock()
	f.calls = append(f.calls, fetchCall{origin, policy})
	hook := f.hook
	f.hook = nil
	app, ok := f.apps[origin]
	err := f.err
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return model.FetchedApp{}, err
	}
	if !ok {
		return model.FetchedApp{}, ErrManifestUnavailable
	}
	return app, nil
}

func (f *fakeFetcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeFetcher) lastCall() fetchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

// notesManifest asks read for access read and read write import for access
// write, plus notifications when notifications is set.
func notesManifest(name string, write, notifications bool) model.AppManifest {
	perms := []string{"read"}
	if write {
		perms = append(perms, "write", "import")
	}
	if notifications {
		perms = append(perms, "notifications")
	}
	return model.AppManifest{Version: 1, Name: name, Permissions: perms, Page: "/"}
}

func registerNotes(t *testing.T, s *Service, f *fakeFetcher) vo.Id {
	t.Helper()
	f.serve(notesOrigin, notesManifest("Notes", false, false), nil)
	c, _, err := s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func approveNotes(t *testing.T, s *Service, user, client vo.Id) vo.Id {
	t.Helper()
	now, approval := s.clock.Now(), vo.NewId()
	if err := s.repo.UpsertApprovedInstall(ctx, &model.OAuthAppInstall{UserID: user, ClientID: client, State: model.AppInstallApproved,
		Approved: &model.AppPermissions{Origin: notesOrigin, Requested: "read"}, Granted: "read",
		ApprovalID: &approval, ApprovedAt: &now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return approval
}

type notesFixture struct {
	s       *Service
	f       *fakeFetcher
	clock   *fixedClock
	client  vo.Id
	user    vo.Id
	grant   vo.Id
	hasCode func() bool
}

func newNotesFixture(t *testing.T) notesFixture {
	t.Helper()
	s, _, clock, db := newTestServiceDB(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	user := newUser(t, db, fixture.User{})
	client := registerNotes(t, s, f)
	insertAppCode(t, s, user, client, approveNotes(t, s, user, client))
	grant := insertGrant(t, s, user, client, clock.Now(), nil)
	return notesFixture{s: s, f: f, clock: clock, client: client, user: user, grant: grant,
		hasCode: func() bool { return codeCount(t, db, user) == 1 }}
}

func (n notesFixture) stored(t *testing.T) *model.OAuthClient {
	t.Helper()
	c, err := n.s.repo.GetClient(ctx, n.client)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestRegisterEmbeddableApp_PublicWithOrigin(t *testing.T) {
	s, _, _, _ := newTestService(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	f.serve(notesOrigin, notesManifest("Notes", true, false), nil)
	c, secret, err := s.RegisterEmbeddableApp(ctx, "Notes", "notes.example.test/some/path", []string{"https://notes.example.test/cb"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if secret != "" || f.lastCall() != (fetchCall{notesOrigin, globalFetchPolicy}) {
		t.Fatalf("secret %q, fetch %+v", secret, f.lastCall())
	}
	got, err := s.repo.GetClient(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsGlobal || got.SecretHash != nil || got.App == nil || got.App.Origin != notesOrigin ||
		!slices.Equal(got.App.Manifest.Permissions, []string{"read", "write", "import"}) || got.App.CheckedAt == nil {
		t.Fatalf("stored %+v app %+v", got, got.App)
	}
	if !slices.Equal(got.RedirectURIs, []string{"https://notes.example.test/cb", notesOrigin}) {
		t.Fatalf("redirect URIs %v", got.RedirectURIs)
	}
}

func TestRegisterEmbeddableApp_Confidential(t *testing.T) {
	s, _, _, _ := newTestService(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	f.serve(notesOrigin, notesManifest("Notes", false, false), nil)
	c, secret, err := s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, true)
	if err != nil || secret == "" {
		t.Fatalf("secret %q err %v", secret, err)
	}
	got, err := s.repo.GetClient(ctx, c.ID)
	if err != nil || got.SecretHash == nil || *got.SecretHash != hashSecret(secret) {
		t.Fatalf("stored %+v err %v", got, err)
	}
}

func TestRegisterEmbeddableApp_FetchFailsStoresNothing(t *testing.T) {
	s, _, _, _ := newTestService(t)
	s.SetManifestFetcher(newFakeFetcher())
	if _, _, err := s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false); !errors.Is(err, ErrManifestUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if apps, err := s.ListApps(ctx); err != nil || len(apps) != 0 {
		t.Fatalf("apps %v err %v", apps, err)
	}
}

func TestRefreshApp_SilentChangeKeepsApprovals(t *testing.T) {
	n := newNotesFixture(t)
	n.f.serve(notesOrigin, notesManifest("Notes 2", false, false), nil)
	n.clock.Advance(time.Hour)
	changed, err := n.s.RefreshApp(ctx, n.client)
	if err != nil || changed {
		t.Fatalf("changed %v err %v", changed, err)
	}
	if !isApproved(t, n.s, n.user, n.client) || isRevoked(t, n.s, n.grant) || !n.hasCode() {
		t.Fatal("a silent change dropped an approval, a code or a grant")
	}
	c := n.stored(t)
	if c.App.Manifest.Name != "Notes 2" || !c.App.FetchedAt.Equal(n.clock.Now()) || c.App.CheckedAt == nil || !c.App.CheckedAt.Equal(n.clock.Now()) {
		t.Fatalf("stored app %+v", c.App)
	}
}

func TestRefreshApp_AccessChangeInvalidates(t *testing.T) {
	n := newNotesFixture(t)
	n.f.serve(notesOrigin, notesManifest("Notes", true, false), nil)
	changed, err := n.s.RefreshApp(ctx, n.client)
	if err != nil || !changed {
		t.Fatalf("changed %v err %v", changed, err)
	}
	if isApproved(t, n.s, n.user, n.client) || !isRevoked(t, n.s, n.grant) || n.hasCode() {
		t.Fatal("approval, code or grant survived an access change")
	}
	if c := n.stored(t); !slices.Equal(c.App.Manifest.Permissions, []string{"read", "write", "import"}) {
		t.Fatalf("stored permissions %q", c.App.Manifest.Permissions)
	}
}

func TestRefreshApp_NotificationsChangeInvalidates(t *testing.T) {
	n := newNotesFixture(t)
	n.f.serve(notesOrigin, notesManifest("Notes", false, true), nil)
	changed, err := n.s.RefreshApp(ctx, n.client)
	if err != nil || !changed {
		t.Fatalf("changed %v err %v", changed, err)
	}
	if in, err := n.s.repo.GetInstall(ctx, n.user, n.client); err != nil || in.State != model.AppInstallConsentRequired {
		t.Fatalf("the user's approval must turn into consent_required, keeping the app installed: %+v %v", in, err)
	}
	if !isRevoked(t, n.s, n.grant) {
		t.Fatal("grant survived")
	}
}

func TestRefreshApp_FailureKeepsCopyAndWarns(t *testing.T) {
	n := newNotesFixture(t)
	logs := captureWarnings(t)
	before := n.stored(t).App
	n.f.err = ErrManifestInvalid
	n.clock.Advance(time.Hour)
	if _, err := n.s.RefreshApp(ctx, n.client); !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("err = %v", err)
	}
	after := n.stored(t).App
	if after.Manifest.Name != before.Manifest.Name || !after.FetchedAt.Equal(before.FetchedAt) || after.CheckedAt == nil || !after.CheckedAt.Equal(n.clock.Now()) {
		t.Fatalf("before %+v after %+v", before, after)
	}
	if !isApproved(t, n.s, n.user, n.client) || isRevoked(t, n.s, n.grant) {
		t.Fatal("a failed refresh invalidated")
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, n.client.String()) || !strings.Contains(out, "err_type=invalid") {
		t.Fatalf("log: %s", out)
	}
	if strings.Contains(out, "notes.example.test") {
		t.Fatalf("the origin reached the log: %s", out)
	}
}

func TestRefreshApp_UserAppIsUntrusted(t *testing.T) {
	s, _, clock, db := newTestServiceDB(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	owner := newUser(t, db, fixture.User{})
	id := vo.NewId()
	if err := s.repo.InsertClient(ctx, &model.OAuthClient{ID: id, Name: "Mine", RedirectURIs: []string{notesOrigin}, CreatedAt: clock.Now(), OwnerUserID: &owner}); err != nil {
		t.Fatal(err)
	}
	now := clock.Now()
	if _, err := s.repo.SetClientApp(ctx, id, model.OAuthClientApp{Origin: notesOrigin, Manifest: notesManifest("Mine", false, false), FetchedAt: now, CheckedAt: &now}, nil, false); err != nil {
		t.Fatal(err)
	}
	f.serve(notesOrigin, notesManifest("Mine", false, false), nil)
	if _, err := s.RefreshApp(ctx, id); err != nil {
		t.Fatal(err)
	}
	if f.lastCall() != (fetchCall{notesOrigin, FetchPolicy{}}) {
		t.Fatalf("fetch %+v", f.lastCall())
	}
}

func TestRefreshApp_LogoFailureKeepsPreviousLogo(t *testing.T) {
	n := newNotesFixture(t)
	png := &model.AppLogo{Type: model.AppLogoPNG, Data: []byte("\x89PNG\r\n\x1a\nlogo")}
	n.f.serve(notesOrigin, notesManifest("Notes", false, false), png)
	if _, err := n.s.RefreshApp(ctx, n.client); err != nil {
		t.Fatal(err)
	}
	n.f.serve(notesOrigin, withLogo(notesManifest("Notes 2", false, false)), nil)
	if _, err := n.s.RefreshApp(ctx, n.client); err != nil {
		t.Fatal(err)
	}
	if logo, name := n.listedLogo(t); logo == nil || !bytes.Equal(logo.Data, png.Data) || name != "Notes 2" {
		t.Fatalf("logo %+v name %q", logo, name)
	}
}

func TestRefreshApp_DroppedLogoIsCleared(t *testing.T) {
	n := newNotesFixture(t)
	png := &model.AppLogo{Type: model.AppLogoPNG, Data: []byte("\x89PNG\r\n\x1a\nlogo")}
	n.f.serve(notesOrigin, withLogo(notesManifest("Notes", false, false)), png)
	if _, err := n.s.RefreshApp(ctx, n.client); err != nil {
		t.Fatal(err)
	}
	n.f.serve(notesOrigin, notesManifest("Notes 2", false, false), nil)
	if _, err := n.s.RefreshApp(ctx, n.client); err != nil {
		t.Fatal(err)
	}
	if logo, name := n.listedLogo(t); logo != nil || name != "Notes 2" {
		t.Fatalf("a manifest without a logo kept %+v (name %q)", logo, name)
	}
}

func TestSetAppURL_Logo(t *testing.T) {
	png := &model.AppLogo{Type: model.AppLogoPNG, Data: []byte("\x89PNG\r\n\x1a\nlogo")}
	for name, tc := range map[string]struct {
		manifest model.AppManifest
		keep     bool
	}{
		"fetch failed": {withLogo(notesManifest("Notes", false, false)), true},
		"dropped":      {notesManifest("Notes", false, false), false},
	} {
		t.Run(name, func(t *testing.T) {
			n := newNotesFixture(t)
			n.f.serve(notesOrigin, withLogo(notesManifest("Notes", false, false)), png)
			if _, err := n.s.SetAppURL(ctx, n.client, notesOrigin); err != nil {
				t.Fatal(err)
			}
			n.f.serve(notesOrigin, tc.manifest, nil)
			if _, err := n.s.SetAppURL(ctx, n.client, notesOrigin); err != nil {
				t.Fatal(err)
			}
			if logo, _ := n.listedLogo(t); (logo != nil) != tc.keep {
				t.Fatalf("logo %+v, want kept %v", logo, tc.keep)
			}
		})
	}
}

func withLogo(m model.AppManifest) model.AppManifest {
	m.Logo = "/logo.png"
	return m
}

func (n notesFixture) listedLogo(t *testing.T) (*model.AppLogo, string) {
	t.Helper()
	apps, err := n.s.repo.ListVisibleApps(ctx, n.user)
	if err != nil || len(apps) != 1 {
		t.Fatalf("apps %v err %v", apps, err)
	}
	return apps[0].Logo, apps[0].Client.App.Manifest.Name
}

func TestRefreshApp_OriginMovedMeanwhileWritesNothing(t *testing.T) {
	n := newNotesFixture(t)
	const moved = "https://moved.example.test"
	n.f.serve(moved, notesManifest("Moved", false, false), nil)
	n.f.serve(notesOrigin, notesManifest("Stale", true, false), nil)
	n.f.hook = func() {
		if _, err := n.s.SetAppURL(ctx, n.client, moved); err != nil {
			t.Error(err)
		}
	}
	changed, err := n.s.RefreshApp(ctx, n.client)
	if err != nil || changed {
		t.Fatalf("changed %v err %v", changed, err)
	}
	if c := n.stored(t); c.App.Origin != moved || c.App.Manifest.Name != "Moved" {
		t.Fatalf("stored app %+v", c.App)
	}
}

func TestRefreshApp_OlderAnswerDoesNotReplaceANewerCopy(t *testing.T) {
	n := newNotesFixture(t)
	n.f.serve(notesOrigin, notesManifest("Older", true, false), nil)
	n.f.hook = func() {
		n.f.hook = nil
		n.f.serve(notesOrigin, notesManifest("Newer", false, false), nil)
		if _, err := n.s.RefreshApp(ctx, n.client); err != nil {
			t.Error(err)
		}
		n.f.serve(notesOrigin, notesManifest("Older", true, false), nil)
	}
	changed, err := n.s.RefreshApp(ctx, n.client)
	if err != nil || changed {
		t.Fatalf("changed %v err %v", changed, err)
	}
	if c := n.stored(t); c.App.Manifest.Name != "Newer" {
		t.Fatalf("stored app %+v", c.App)
	}
	if !isApproved(t, n.s, n.user, n.client) {
		t.Fatal("an out-of-order answer dropped the approval")
	}
}

func TestSetAppURL_MovesAndInvalidates(t *testing.T) {
	n := newNotesFixture(t)
	const moved = "https://moved.example.test"
	n.f.serve(moved, notesManifest("Moved", false, false), nil)
	if revoked, err := n.s.SetAppURL(ctx, n.client, moved+"/path"); err != nil || !revoked {
		t.Fatalf("revoked %v err %v", revoked, err)
	}
	c := n.stored(t)
	if c.App.Origin != moved || c.App.Manifest.Name != "Moved" || !slices.Equal(c.RedirectURIs, []string{moved}) {
		t.Fatalf("stored %+v app %+v", c, c.App)
	}
	if f := n.f.lastCall(); f != (fetchCall{moved, globalFetchPolicy}) {
		t.Fatalf("fetch %+v", f)
	}
	if isApproved(t, n.s, n.user, n.client) || !isRevoked(t, n.s, n.grant) || n.hasCode() {
		t.Fatal("approval, code or grant survived a move")
	}
}

// A client with no app URL has no approvals: its grants come from the redirect
// consent flow and survive an app URL being attached. Moving the app later
// changes what users approved.
func TestSetAppURL_AttachingKeepsRedirectGrants(t *testing.T) {
	s, creds, clock, db := newTestServiceDB(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	user := newUser(t, db, fixture.User{})
	client := insertGlobalClient(t, s, clock.Now(), "https://claude.ai/api/mcp/auth_callback")
	insertAppCode(t, s, user, client, vo.NewId())
	grant := insertGrant(t, s, user, client, clock.Now(), nil)
	f.serve(notesOrigin, notesManifest("Notes", false, false), nil)

	revoked, err := s.SetAppURL(ctx, client, notesOrigin)
	if err != nil || revoked {
		t.Fatalf("revoked %v err %v", revoked, err)
	}
	if isRevoked(t, s, grant) || len(creds.revoked) != 0 || codeCount(t, db, user) != 1 {
		t.Fatalf("attaching an app URL invalidated: tokens %v", creds.revoked)
	}
	c, err := s.repo.GetClient(ctx, client)
	if err != nil || c.App == nil || c.App.Origin != notesOrigin ||
		!slices.Equal(c.RedirectURIs, []string{"https://claude.ai/api/mcp/auth_callback", notesOrigin}) {
		t.Fatalf("stored %+v err %v", c, err)
	}

	const moved = "https://moved.example.test"
	f.serve(moved, notesManifest("Notes", false, false), nil)
	if revoked, err := s.SetAppURL(ctx, client, moved); err != nil || !revoked {
		t.Fatalf("move: revoked %v err %v", revoked, err)
	}
	if !isRevoked(t, s, grant) || codeCount(t, db, user) != 0 || len(creds.revoked) == 0 {
		t.Fatal("moving the app kept a grant or a code")
	}
}

func TestSetAppURL_SameSnapshotKeepsApprovals(t *testing.T) {
	n := newNotesFixture(t)
	n.f.serve(notesOrigin, notesManifest("Renamed", false, false), nil)
	if revoked, err := n.s.SetAppURL(ctx, n.client, notesOrigin); err != nil || revoked {
		t.Fatalf("revoked %v err %v", revoked, err)
	}
	if !isApproved(t, n.s, n.user, n.client) || isRevoked(t, n.s, n.grant) || !n.hasCode() {
		t.Fatal("an unchanged snapshot invalidated")
	}
	if c := n.stored(t); c.App.Manifest.Name != "Renamed" {
		t.Fatalf("stored %+v", c.App)
	}
}

func TestClearAppURL_NotEmbeddableIsNoop(t *testing.T) {
	s, creds, clock, db := newTestServiceDB(t)
	s.SetManifestFetcher(newFakeFetcher())
	user := newUser(t, db, fixture.User{})
	client := insertGlobalClient(t, s, clock.Now(), "https://claude.ai/api/mcp/auth_callback")
	grant := insertGrant(t, s, user, client, clock.Now(), nil)
	if cleared, err := s.ClearAppURL(ctx, client); err != nil || cleared {
		t.Fatalf("cleared %v err %v", cleared, err)
	}
	if isRevoked(t, s, grant) || len(creds.revoked) != 0 {
		t.Fatal("clearing nothing revoked a grant")
	}
}

func TestClearAppURL_InvalidatesAndStopsEmbedding(t *testing.T) {
	n := newNotesFixture(t)
	if cleared, err := n.s.ClearAppURL(ctx, n.client); err != nil || !cleared {
		t.Fatalf("cleared %v err %v", cleared, err)
	}
	c := n.stored(t)
	if c.App != nil || !slices.Equal(c.RedirectURIs, []string{notesOrigin}) {
		t.Fatalf("stored %+v", c)
	}
	if isApproved(t, n.s, n.user, n.client) || !isRevoked(t, n.s, n.grant) {
		t.Fatal("approval or grant survived")
	}
}

func TestSetAppURL_RefusesUserApp(t *testing.T) {
	s, _, clock, db := newTestServiceDB(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	f.serve(notesOrigin, notesManifest("Notes", false, false), nil)
	owner := newUser(t, db, fixture.User{})
	id := vo.NewId()
	if err := s.repo.InsertClient(ctx, &model.OAuthClient{ID: id, Name: "Mine", RedirectURIs: []string{"https://mine.example.test/cb"}, CreatedAt: clock.Now(), OwnerUserID: &owner}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAppURL(ctx, id, notesOrigin); !errors.Is(err, ErrAppNotGlobal) {
		t.Fatalf("SetAppURL = %v", err)
	}
	if _, err := s.ClearAppURL(ctx, id); !errors.Is(err, ErrAppNotGlobal) {
		t.Fatalf("ClearAppURL = %v", err)
	}
	if f.callCount() != 0 {
		t.Fatal("a user app's address was fetched")
	}
}

func TestRefreshDueApps_OnlyDue(t *testing.T) {
	s, _, clock, _ := newTestServiceDB(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	f.serve(notesOrigin, notesManifest("Notes", false, false), nil)
	due, _, err1 := s.RegisterEmbeddableApp(ctx, "Due", notesOrigin, nil, false)
	clock.Advance(24 * time.Hour)
	fresh, _, err2 := s.RegisterEmbeddableApp(ctx, "Fresh", notesOrigin, nil, false)
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	clock.Advance(time.Hour)
	calls := f.callCount()
	if n := s.RefreshDueApps(ctx); n != 1 {
		t.Fatalf("refreshed %d", n)
	}
	if f.callCount() != calls+1 {
		t.Fatalf("fetches %d", f.callCount()-calls)
	}
	got, _ := s.repo.GetClient(ctx, due.ID)
	other, _ := s.repo.GetClient(ctx, fresh.ID)
	if !got.App.CheckedAt.Equal(clock.Now()) || other.App.CheckedAt.Equal(clock.Now()) {
		t.Fatalf("checked: due %v fresh %v", got.App.CheckedAt, other.App.CheckedAt)
	}
}

func TestRefreshDueApps_TwoProcessesFetchOnce(t *testing.T) {
	s, creds, clock, db := newTestServiceDB(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	f.serve(notesOrigin, notesManifest("Notes", false, false), nil)
	if _, _, err := s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false); err != nil {
		t.Fatal(err)
	}
	clock.Advance(25 * time.Hour)
	other := NewService(authrepo.NewRepo(db.Engine, db.TX), creds, db.TX, clock, nil, testURL)
	other.SetManifestFetcher(f)
	calls := f.callCount()
	var wg sync.WaitGroup
	for _, svc := range []*Service{s, other} {
		wg.Go(func() { svc.RefreshDueApps(ctx) })
	}
	wg.Wait()
	if got := f.callCount() - calls; got != 1 {
		t.Fatalf("fetched %d times", got)
	}
}

func offlineNotes(name string) model.AppManifest {
	m := notesManifest(name, false, false)
	m.Offline = true
	return m
}

func TestRefreshApp_UnknownOfflineKeepsTheStoredValue(t *testing.T) {
	for _, stored := range []bool{true, false} {
		n := newNotesFixture(t)
		m := notesManifest("Notes", false, false)
		m.Offline = stored
		n.f.serve(notesOrigin, m, nil)
		if _, err := n.s.RefreshApp(ctx, n.client); err != nil {
			t.Fatal(err)
		}
		n.f.serveUnknownOffline(notesOrigin, offlineNotes("Notes 2"))
		n.clock.Advance(time.Hour)
		if changed, err := n.s.RefreshApp(ctx, n.client); err != nil || changed {
			t.Fatalf("changed %v err %v", changed, err)
		}
		if c := n.stored(t); c.App.Manifest.Offline != stored || c.App.Manifest.Name != "Notes 2" {
			t.Fatalf("stored %v: stored app %+v", stored, c.App.Manifest)
		}
	}
}

func TestSetAppURL_UnknownOffline(t *testing.T) {
	n := newNotesFixture(t)
	n.f.serve(notesOrigin, offlineNotes("Notes"), nil)
	if _, err := n.s.RefreshApp(ctx, n.client); err != nil {
		t.Fatal(err)
	}
	n.f.serveUnknownOffline(notesOrigin, offlineNotes("Notes"))
	if _, err := n.s.SetAppURL(ctx, n.client, notesOrigin); err != nil {
		t.Fatal(err)
	}
	if c := n.stored(t); !c.App.Manifest.Offline {
		t.Fatal("the same address lost the stored offline")
	}
	const moved = "https://moved.example.test"
	n.f.serveUnknownOffline(moved, offlineNotes("Moved"))
	if _, err := n.s.SetAppURL(ctx, n.client, moved); err != nil {
		t.Fatal(err)
	}
	if c := n.stored(t); c.App.Origin != moved || c.App.Manifest.Offline || c.App.Manifest.Name != "Moved" {
		t.Fatalf("stored app %+v", c.App)
	}
}

func TestRegisterEmbeddableApp_UnknownOfflineIsFalse(t *testing.T) {
	s, _, _, _ := newTestServiceDB(t)
	f := newFakeFetcher()
	s.SetManifestFetcher(f)
	f.serveUnknownOffline(notesOrigin, offlineNotes("Notes"))
	c, _, err := s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := s.repo.GetClient(ctx, c.ID)
	if err != nil || stored.App.Manifest.Offline {
		t.Fatalf("stored %+v err %v", stored.App, err)
	}
}

func TestInstallApp_UnknownOfflineIsFalse(t *testing.T) {
	a := newAppsFixture(t)
	const origin = "https://offline.example.test"
	a.f.serveUnknownOffline(origin, offlineNotes("Offline"))
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: origin, Permissions: []string{"read"}})
	if err != nil || v.Offline {
		t.Fatalf("view %+v err %v", v, err)
	}
	stored, err := a.s.repo.GetClient(ctx, vo.MustParseId(v.ID))
	if err != nil || stored.App.Manifest.Offline {
		t.Fatalf("stored %+v err %v", stored.App, err)
	}
}

func TestRefreshApp_OfflineChangeKeepsApprovals(t *testing.T) {
	n := newNotesFixture(t)
	before := *mustInstall(t, n.s, n.user, n.client).ApprovalID
	for _, offline := range []bool{true, false} {
		m := notesManifest("Notes", false, false)
		m.Offline = offline
		n.f.serve(notesOrigin, m, nil)
		n.clock.Advance(time.Hour)
		if changed, err := n.s.RefreshApp(ctx, n.client); err != nil || changed {
			t.Fatalf("changed %v err %v", changed, err)
		}
		if c := n.stored(t); c.App.Manifest.Offline != offline {
			t.Fatalf("stored offline %v, want %v", c.App.Manifest.Offline, offline)
		}
		in := mustInstall(t, n.s, n.user, n.client)
		if !isApproved(t, n.s, n.user, n.client) || in.ApprovalID == nil || !in.ApprovalID.Equal(before) ||
			isRevoked(t, n.s, n.grant) || !n.hasCode() {
			t.Fatal("a change of offline alone dropped an approval, a code or a grant")
		}
	}
}

func TestAppView_Offline(t *testing.T) {
	a := newAppsFixture(t)
	const origin = "https://offline.example.test"
	a.f.serve(origin, offlineNotes("Offline"), nil)
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: origin, Permissions: []string{"read"}})
	if err != nil || !v.Offline {
		t.Fatalf("view %+v err %v", v, err)
	}
}

func TestRefreshApp_DataDeletionChangeKeepsApprovals(t *testing.T) {
	n := newNotesFixture(t)
	before := *mustInstall(t, n.s, n.user, n.client).ApprovalID
	for _, path := range []string{"/econumo/delete", ""} {
		m := notesManifest("Notes", false, false)
		m.DataDeletion = path
		n.f.serve(notesOrigin, m, nil)
		n.clock.Advance(time.Hour)
		if changed, err := n.s.RefreshApp(ctx, n.client); err != nil || changed {
			t.Fatalf("changed %v err %v", changed, err)
		}
		if c := n.stored(t); c.App.Manifest.DataDeletion != path {
			t.Fatalf("stored dataDeletion %q, want %q", c.App.Manifest.DataDeletion, path)
		}
		in := mustInstall(t, n.s, n.user, n.client)
		if !isApproved(t, n.s, n.user, n.client) || in.ApprovalID == nil || !in.ApprovalID.Equal(before) ||
			isRevoked(t, n.s, n.grant) || !n.hasCode() {
			t.Fatal("a change of dataDeletion alone dropped an approval, a code or a grant")
		}
	}
}

func TestAppView_DeletesData(t *testing.T) {
	a := newAppsFixture(t)
	const origin = "https://deletes.example.test"
	m := notesManifest("Deletes", false, false)
	m.DataDeletion = "/econumo/delete"
	a.f.serve(origin, m, nil)
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: origin, Permissions: []string{"read"}})
	if err != nil || !v.DeletesData {
		t.Fatalf("view %+v err %v", v, err)
	}
	const plain = "https://plain.example.test"
	a.f.serve(plain, notesManifest("Plain", false, false), nil)
	v, err = a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: plain, Permissions: []string{"read"}})
	if err != nil || v.DeletesData {
		t.Fatalf("view %+v err %v", v, err)
	}
}

// storeApp is each way an operator's app gets a new manifest from the address
// it already has.
var storeApp = map[string]func(f mcpFixture) (bool, error){
	"refresh": func(f mcpFixture) (bool, error) { return f.s.RefreshApp(ctx, f.app) },
	"app URL": func(f mcpFixture) (bool, error) { return f.s.SetAppURL(ctx, f.app, checklistsOrigin) },
}

func TestMCPAddressChange_EndsOnlyAssistants(t *testing.T) {
	for how, store := range storeApp {
		for name, path := range map[string]string{"changed": "/other", "removed": ""} {
			t.Run(how+", "+name, func(t *testing.T) {
				f := newMCPFixture(t)
				mine, other := f.link(t), f.second(t).link(t)
				f.creds.revoked = nil
				rec := watchNotifications(f.s, f.user, f.app)
				for _, mcp := range []string{path, "/mcp"} { // and back, which revives nothing
					f.serveChecklists(t, func(m *model.AppManifest) { m.MCP = mcp })
					if changed, err := store(f); err != nil || changed {
						t.Fatalf("mcp %q: permissions changed %v, %v", mcp, changed, err)
					}
					if c, err := f.s.repo.GetClient(ctx, f.app); err != nil || c.App.Manifest.MCP != mcp {
						t.Fatalf("stored %+v %v, want mcp %q", c, err, mcp)
					}
					for _, l := range []assistantLinks{mine, other} {
						l.want(t, false, true)
						l.wantApproval(t, true)
					}
				}
				if len(rec.calls) != 0 {
					t.Errorf("notifications deleted: %+v", rec.calls)
				}
				_, err := f.refresh(f.assistant, mine.refreshToken, checklistsAddress)
				wantOAuth(t, err, "invalid_grant")
				_, err = f.exchange(f.assistant, mine.appCode, checklistsAddress)
				wantOAuth(t, err, "invalid_grant")
			})
		}
	}
}

// The user's own update and the daily refresh of an app installed by address.
func TestMCPAddressChange_OwnApp(t *testing.T) {
	for how, store := range map[string]func(f mcpFixture) error{
		"update": func(f mcpFixture) error {
			_, err := f.s.UpdateUserApp(ctx, f.user, session, model.AppIDRequest{ID: f.app.String()})
			return err
		},
		"refresh": func(f mcpFixture) error {
			_, err := f.s.RefreshApp(ctx, f.app)
			return err
		},
	} {
		t.Run(how, func(t *testing.T) {
			f := newOwnMCPFixture(t)
			theirs := f.installOwn(t, newUser(t, f.db, fixture.User{}))
			mine, other := f.link(t), theirs.link(t)
			f.creds.revoked = nil
			for _, mcp := range []string{"/other", "/mcp"} { // and back, which revives nothing
				f.serveChecklists(t, func(m *model.AppManifest) { m.MCP = mcp })
				if err := store(f); err != nil {
					t.Fatal(err)
				}
				if c, err := f.s.repo.GetClient(ctx, f.app); err != nil || c.App.Manifest.MCP != mcp {
					t.Fatalf("stored %+v %v, want mcp %q", c, err, mcp)
				}
				mine.want(t, false, true)
				mine.wantApproval(t, true)
			}
			other.want(t, true, true) // their copy is a client of its own
			_, err := f.refresh(f.assistant, mine.refreshToken, checklistsAddress)
			wantOAuth(t, err, "invalid_grant")
		})
	}
}

func TestMCPAddressAdded_EndsNothing(t *testing.T) {
	for how, store := range storeApp {
		t.Run(how, func(t *testing.T) {
			f := newMCPFixture(t)
			f.setManifest(t, ctx, func(m *model.AppManifest) { m.MCP = "" })
			own := insertAppGrant(t, f.s, f.user, f.app)
			f.serveChecklists(t, func(m *model.AppManifest) { m.MCP = "/mcp" })
			f.creds.locked = nil
			if changed, err := store(f); err != nil || changed {
				t.Fatalf("%v %v", changed, err)
			}
			if isRevoked(t, f.s, own) || len(f.creds.locked) != 0 {
				t.Fatalf("an app without an address has no assistants to end: locked %v", f.creds.locked)
			}
		})
	}
}

func TestMCPAddressAndPermissionsChange_EndEverything(t *testing.T) {
	for how, store := range storeApp {
		t.Run(how, func(t *testing.T) {
			f := newMCPFixture(t)
			l := f.link(t)
			f.creds.revoked = nil
			f.serveChecklists(t, func(m *model.AppManifest) { m.MCP, m.Permissions = "/other", []string{"read", "write"} })
			if changed, err := store(f); err != nil || !changed {
				t.Fatalf("%v %v", changed, err)
			}
			l.want(t, false, false)
			l.wantApproval(t, false)
		})
	}
}

// What the first transaction saw is decided again under the final locks, on
// the copy a concurrent update stored between the two.
func TestSetAppURL_DecidesAgainUnderTheFinalLocks(t *testing.T) {
	for name, tc := range map[string]struct {
		served, meanwhile func(m *model.AppManifest)
		all               bool
	}{
		"path, then permissions too": {
			served:    func(m *model.AppManifest) { m.MCP = "/other" },
			meanwhile: func(m *model.AppManifest) { m.Permissions = []string{"read", "write"} },
			all:       true,
		},
		"permissions, then only the path": {
			served:    func(m *model.AppManifest) { m.MCP, m.Permissions = "/other", []string{"read", "write"} },
			meanwhile: func(m *model.AppManifest) { m.Permissions = []string{"read", "write"} },
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			l := f.link(t)
			f.creds.revoked = nil
			f.serveChecklists(t, tc.served)
			f.creds.onLock = func(ctx context.Context) {
				f.creds.onLock = nil
				f.setManifest(t, ctx, tc.meanwhile)
			}
			if all, err := f.s.SetAppURL(ctx, f.app, checklistsOrigin); err != nil || all != tc.all {
				t.Fatalf("%v %v, want %v", all, err, tc.all)
			}
			l.want(t, false, !tc.all)
			l.wantApproval(t, !tc.all)
		})
	}
}

// A refresh judges only the copy it fetched against: the update that stored a
// newer one has ended what it had to.
func TestRefreshApp_AddressChangeYieldsToANewerCopy(t *testing.T) {
	f := newMCPFixture(t)
	l := f.link(t)
	f.creds.revoked = nil
	f.serveChecklists(t, func(m *model.AppManifest) { m.MCP = "/other" })
	f.creds.onLock = func(ctx context.Context) {
		f.creds.onLock = nil
		f.setManifest(t, ctx, func(m *model.AppManifest) { m.Name = "Newer" })
	}
	if changed, err := f.s.RefreshApp(ctx, f.app); err != nil || changed {
		t.Fatalf("%v %v", changed, err)
	}
	l.want(t, true, true)
	if c, err := f.s.repo.GetClient(ctx, f.app); err != nil || c.App.Manifest.MCP != "/mcp" {
		t.Fatalf("stored %+v %v", c, err)
	}
}

func TestMCPAddressChange_IsLogged(t *testing.T) {
	const msg = "app mcp address changed, assistants disconnected"
	for how, store := range storeApp {
		t.Run(how, func(t *testing.T) {
			f := newMCPFixture(t)
			f.link(t)
			f.second(t).link(t)
			logs := captureWarnings(t)
			f.serveChecklists(t, func(m *model.AppManifest) { m.MCP = "/other" })
			if _, err := store(f); err != nil {
				t.Fatal(err)
			}
			if got := logs.String(); strings.Count(got, msg) != 1 || !strings.Contains(got, "client_id="+f.app.String()+" grants=2") {
				t.Fatalf("log: %s", got)
			}
			logs.Reset()
			f.serveChecklists(t, func(m *model.AppManifest) { m.MCP, m.Permissions = "/third", []string{"read", "write"} })
			if _, err := store(f); err != nil || strings.Contains(logs.String(), msg) {
				t.Fatalf("a permission change: %v, log: %s", err, logs.String())
			}
		})
	}
}

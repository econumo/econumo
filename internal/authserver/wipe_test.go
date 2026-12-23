package authserver

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

// newWipeService wires the real user service as Credentials, so revoking a
// grant's tokens writes access_tokens.revoked_at.
func newWipeService(t *testing.T, wrap func(Repository) Repository) (*Service, *dbtest.DB) {
	t.Helper()
	return newWipeServiceWith(t, wrap, nil)
}

func newWipeServiceWith(t *testing.T, wrap func(Repository) Repository, wrapCreds func(Credentials) Credentials) (*Service, *dbtest.DB) {
	t.Helper()
	db := dbtest.New(t)
	clock := &fixedClock{t: time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)}
	var creds Credentials = appuser.NewService(userrepo.NewRepo(db.Engine, db.TX), db.TX, nil, nil,
		userrepo.NewAccessTokenRepo(db.Engine, db.TX), nil, nil, nil, nil, nil, nil, nil, nil, nil,
		clock, nil, false, 0, false)
	if wrapCreds != nil {
		creds = wrapCreds(creds)
	}
	var repo Repository = authrepo.NewRepo(db.Engine, db.TX)
	if wrap != nil {
		repo = wrap(repo)
	}
	return NewService(repo, creds, db.TX, clock, nil, testURL), db
}

type wipeWorld struct {
	f  *fixture.Builder
	db *dbtest.DB
}

func (w *wipeWorld) app(owner string, global bool) string {
	return w.f.OAuthClient(fixture.OAuthClient{Name: "App", RedirectURIs: []string{appCallback}, OwnerUserID: owner, IsGlobal: global})
}

func (w *wipeWorld) grant(t *testing.T, user, client string) string {
	t.Helper()
	return w.f.OAuthGrant(fixture.OAuthGrant{UserID: user, ClientID: client, RefreshHash: "refresh-" + vo.NewId().String()})
}

func (w *wipeWorld) token(t *testing.T, user, grant string) string {
	t.Helper()
	id := w.f.AccessToken(fixture.AccessToken{UserID: user, Kind: "oauth", Scope: "mcp", TokenHash: "oat-" + vo.NewId().String()})
	if _, err := w.db.Raw.ExecContext(ctx, w.db.Rebind("UPDATE access_tokens SET grant_id = ? WHERE id = ?"), grant, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func tokenRevoked(t *testing.T, db *dbtest.DB, id string) bool {
	t.Helper()
	var at sql.NullTime
	if err := db.Raw.QueryRowContext(ctx, db.Rebind("SELECT revoked_at FROM access_tokens WHERE id = ?"), id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at.Valid
}

func grantRevoked(t *testing.T, db *dbtest.DB, id string) bool {
	t.Helper()
	var at sql.NullTime
	if err := db.Raw.QueryRowContext(ctx, db.Rebind("SELECT revoked_at FROM oauth_grants WHERE id = ?"), id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at.Valid
}

func clientExists(t *testing.T, s *Service, id string) bool {
	t.Helper()
	_, err := s.repo.GetClient(ctx, vo.MustParseId(id))
	if err == nil {
		return true
	}
	if _, ok := errs.AsNotFound(err); !ok {
		t.Fatal(err)
	}
	return false
}

func TestDeleteAppsOwnedBy(t *testing.T) {
	s, db := newWipeService(t, nil)
	w := &wipeWorld{f: fixture.New(t, db), db: db}
	gone := newUser(t, db, fixture.User{Email: "gone@example.test"}).String()
	other := newUser(t, db, fixture.User{Email: "other@example.test"}).String()

	owned := w.app(gone, false)
	w.grant(t, gone, owned)
	otherOnOwned := w.grant(t, other, owned)
	otherTokenOnOwned := w.token(t, other, otherOnOwned)

	global := w.app("", true)
	otherOnGlobal := w.grant(t, other, global)
	otherTokenOnGlobal := w.token(t, other, otherOnGlobal)

	othersApp := w.app(other, false)
	otherOnOwn := w.grant(t, other, othersApp)
	otherTokenOnOwn := w.token(t, other, otherOnOwn)

	if err := s.DeleteAppsOwnedBy(ctx, vo.MustParseId(gone)); err != nil {
		t.Fatalf("DeleteAppsOwnedBy: %v", err)
	}

	if clientExists(t, s, owned) {
		t.Error("the deleted user's app is still there")
	}
	if !tokenRevoked(t, db, otherTokenOnOwned) {
		t.Error("another user's token on the deleted app is still live")
	}
	for _, app := range []string{global, othersApp} {
		if !clientExists(t, s, app) {
			t.Errorf("app %s was deleted", app)
		}
	}
	for _, g := range []string{otherOnGlobal, otherOnOwn} {
		if grantRevoked(t, db, g) {
			t.Errorf("grant %s on an untouched app was revoked", g)
		}
	}
	for _, tk := range []string{otherTokenOnGlobal, otherTokenOnOwn} {
		if tokenRevoked(t, db, tk) {
			t.Errorf("token %s on an untouched app was revoked", tk)
		}
	}
}

// globalizingRepo makes one listed app global right after the owner's apps are
// listed, as an operator's app:make-global landing before the delete's lock.
type globalizingRepo struct {
	Repository
	target vo.Id
}

func (r globalizingRepo) ListClientIDsByOwner(ctx context.Context, userID vo.Id) ([]vo.Id, error) {
	ids, err := r.Repository.ListClientIDsByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	if _, err := r.Repository.MakeClientGlobal(ctx, r.target); err != nil {
		return nil, err
	}
	return ids, nil
}

func TestDeleteAppsOwnedBy_SkipsAnAppMadeGlobalMeanwhile(t *testing.T) {
	target := vo.NewId()
	s, db := newWipeService(t, func(r Repository) Repository { return globalizingRepo{Repository: r, target: target} })
	w := &wipeWorld{f: fixture.New(t, db), db: db}
	gone := newUser(t, db, fixture.User{Email: "gone@example.test"}).String()
	other := newUser(t, db, fixture.User{Email: "other@example.test"}).String()

	w.f.OAuthClient(fixture.OAuthClient{ID: target.String(), Name: "App", RedirectURIs: []string{appCallback}, OwnerUserID: gone})
	goneGrant := w.grant(t, gone, target.String())
	otherGrant := w.grant(t, other, target.String())
	otherToken := w.token(t, other, otherGrant)
	stillOwned := w.app(gone, false)

	if err := s.DeleteAppsOwnedBy(ctx, vo.MustParseId(gone)); err != nil {
		t.Fatalf("DeleteAppsOwnedBy: %v", err)
	}

	c, err := s.repo.GetClient(ctx, target)
	if err != nil {
		t.Fatalf("the app made global was deleted: %v", err)
	}
	if !c.IsGlobal || c.OwnerUserID != nil {
		t.Fatalf("app = %+v, want global with no owner", c)
	}
	for _, g := range []string{goneGrant, otherGrant} {
		if grantRevoked(t, db, g) {
			t.Errorf("grant %s on the app made global was revoked", g)
		}
	}
	if tokenRevoked(t, db, otherToken) {
		t.Error("a token on the app made global was revoked")
	}
	if clientExists(t, s, stillOwned) {
		t.Error("the user's other app must still be deleted")
	}
}

// vanishingOwnedRepo deletes one listed app right after the owner's apps are
// listed, as an operator's app:delete landing before the wipe's lock.
type vanishingOwnedRepo struct {
	Repository
	target vo.Id
}

func (r vanishingOwnedRepo) ListClientIDsByOwner(ctx context.Context, userID vo.Id) ([]vo.Id, error) {
	ids, err := r.Repository.ListClientIDsByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	if _, err := r.Repository.DeleteClient(ctx, r.target); err != nil {
		return nil, err
	}
	return ids, nil
}

func TestDeleteAppsOwnedBy_SkipsAnAppDeletedMeanwhile(t *testing.T) {
	target := vo.NewId()
	s, db := newWipeService(t, func(r Repository) Repository { return vanishingOwnedRepo{Repository: r, target: target} })
	w := &wipeWorld{f: fixture.New(t, db), db: db}
	gone := newUser(t, db, fixture.User{Email: "gone@example.test"}).String()
	other := newUser(t, db, fixture.User{Email: "other@example.test"}).String()

	w.f.OAuthClient(fixture.OAuthClient{ID: target.String(), Name: "App", RedirectURIs: []string{appCallback}, OwnerUserID: gone})
	w.grant(t, other, target.String())
	stillOwned := w.app(gone, false)
	otherGrant := w.grant(t, other, stillOwned)
	otherToken := w.token(t, other, otherGrant)

	if err := s.DeleteAppsOwnedBy(ctx, vo.MustParseId(gone)); err != nil {
		t.Fatalf("DeleteAppsOwnedBy: %v", err)
	}
	if clientExists(t, s, target.String()) {
		t.Fatal("the hook did not delete the app")
	}
	if clientExists(t, s, stillOwned) {
		t.Error("the user's other app must still be deleted")
	}
	if !tokenRevoked(t, db, otherToken) {
		t.Error("another user's token on the user's other app is still live")
	}
}

// missingUserCreds reports one user's row as gone when it is locked, as a
// grantee deleted between the grants being read and the lock.
type missingUserCreds struct {
	Credentials
	missing vo.Id
}

func (c missingUserCreds) LockForOAuth(ctx context.Context, userID vo.Id) (int64, error) {
	if userID.Equal(c.missing) {
		return 0, errs.NewNotFound("User not found")
	}
	return c.Credentials.LockForOAuth(ctx, userID)
}

func TestDeleteAppsOwnedBy_FailsWhenAGranteeIsMissing(t *testing.T) {
	missing := vo.NewId()
	s, db := newWipeServiceWith(t, nil, func(c Credentials) Credentials { return missingUserCreds{Credentials: c, missing: missing} })
	w := &wipeWorld{f: fixture.New(t, db), db: db}
	gone := newUser(t, db, fixture.User{Email: "gone@example.test"}).String()
	other := newUser(t, db, fixture.User{Email: "other@example.test"}).String()
	newUser(t, db, fixture.User{ID: missing.String(), Email: "missing@example.test"})

	owned := w.app(gone, false)
	goneGrant := w.grant(t, gone, owned)
	otherGrant := w.grant(t, other, owned)
	otherToken := w.token(t, other, otherGrant)
	missingGrant := w.grant(t, missing.String(), owned)

	err := s.DeleteAppsOwnedBy(ctx, vo.MustParseId(gone))
	if err == nil {
		t.Fatal("DeleteAppsOwnedBy skipped the app; a missing grantee must fail the wipe")
	}
	if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("err = %v, want the grantee's NotFound", err)
	}
	if !clientExists(t, s, owned) {
		t.Fatal("the app was deleted")
	}
	for _, g := range []string{goneGrant, otherGrant, missingGrant} {
		if grantRevoked(t, db, g) {
			t.Errorf("grant %s was revoked by a failed delete", g)
		}
	}
	if tokenRevoked(t, db, otherToken) {
		t.Error("a token was revoked by a failed delete")
	}
}

func installCount(t *testing.T, db *dbtest.DB, clientID string) int {
	t.Helper()
	var n int
	if err := db.Raw.QueryRowContext(ctx, db.Rebind("SELECT COUNT(*) FROM oauth_app_installs WHERE client_id = ?"), clientID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An embedded app the user installed by address goes like any other app they
// own: every user with only an approval on it is locked and loses it too.
func TestDeleteAppsOwnedBy_EmbeddedAppWithApprovals(t *testing.T) {
	s, db := newWipeService(t, nil)
	w := &wipeWorld{f: fixture.New(t, db), db: db}
	gone := newUser(t, db, fixture.User{Email: "gone@example.test"}).String()
	other := newUser(t, db, fixture.User{Email: "other@example.test"}).String()

	origin := "https://app.example.test"
	owned := w.f.OAuthClient(fixture.OAuthClient{Name: "App", RedirectURIs: []string{appCallback}, OwnerUserID: gone, AppOrigin: origin, AppManifest: "{}"})
	w.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: gone, ClientID: owned, Origin: origin, Requested: "import read write", ApprovalID: vo.NewId().String()})
	w.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: other, ClientID: owned, Origin: origin, Requested: "read", ApprovalID: vo.NewId().String()})
	goneToken := w.token(t, gone, w.grant(t, gone, owned))

	global := w.f.OAuthClient(fixture.OAuthClient{Name: "Official", RedirectURIs: []string{appCallback}, IsGlobal: true, AppOrigin: "https://official.example.test", AppManifest: "{}"})
	w.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: other, ClientID: global, Origin: "https://official.example.test", Requested: "import read write", ApprovalID: vo.NewId().String()})

	if err := s.DeleteAppsOwnedBy(ctx, vo.MustParseId(gone)); err != nil {
		t.Fatalf("DeleteAppsOwnedBy: %v", err)
	}
	if clientExists(t, s, owned) {
		t.Error("the app the user installed by address is still there")
	}
	if n := installCount(t, db, owned); n != 0 {
		t.Errorf("%d install rows survived on the deleted app", n)
	}
	if !tokenRevoked(t, db, goneToken) {
		t.Error("the user's token on the deleted app is still live")
	}
	if !clientExists(t, s, global) || installCount(t, db, global) != 1 {
		t.Error("the official app or another user's approval of it was touched")
	}
}

func TestDeleteAppsOwnedBy_KeepsOtherUsersActivityOfTheApp(t *testing.T) {
	s, db := newWipeService(t, nil)
	w := &wipeWorld{f: fixture.New(t, db), db: db}
	gone := newUser(t, db, fixture.User{Email: "gone@example.test"}).String()
	other := newUser(t, db, fixture.User{Email: "other@example.test"}).String()

	owned := w.app(gone, false)
	if _, err := db.Raw.ExecContext(ctx, db.Rebind(`INSERT INTO audit_events (id, user_id, client_id, grant_id, app_name, source, subject, verb, kind, outcome, count, occurred_at)
		VALUES (?, ?, ?, ?, 'App', 'app', 'transaction', 'read', 'read', 'ok', 1, ?)`), vo.NewId().String(), other, owned, vo.NewId().String(), time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteAppsOwnedBy(ctx, vo.MustParseId(gone)); err != nil {
		t.Fatalf("DeleteAppsOwnedBy: %v", err)
	}
	if clientExists(t, s, owned) {
		t.Fatal("the deleted user's app is still there")
	}
	var n int
	if err := db.Raw.QueryRowContext(ctx, db.Rebind("SELECT COUNT(*) FROM audit_events WHERE user_id = ? AND client_id = ?"), other, owned).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("another user's activity of the deleted app: %d rows, want 1 kept as their history", n)
	}
}

type callLog struct{ calls []string }

type recordingAppNotifications struct {
	AppNotifications
	log *callLog
}

func (r recordingAppNotifications) DeleteForClient(_ context.Context, clientID vo.Id, userID *vo.Id) error {
	call := "notifications " + clientID.String()
	if userID != nil {
		call += " for " + userID.String()
	}
	r.log.calls = append(r.log.calls, call)
	return nil
}

type recordingClientRepo struct {
	Repository
	log *callLog
}

func (r recordingClientRepo) DropClientApprovals(ctx context.Context, clientID vo.Id, userID *vo.Id, now time.Time) (int64, error) {
	r.log.calls = append(r.log.calls, "approvals "+clientID.String())
	return r.Repository.DropClientApprovals(ctx, clientID, userID, now)
}

func (r recordingClientRepo) DeleteClient(ctx context.Context, id vo.Id) (int64, error) {
	r.log.calls = append(r.log.calls, "client "+id.String())
	return r.Repository.DeleteClient(ctx, id)
}

// Every user's notifications from an app deleted with its owner go first,
// through the port that deletes deliveries before notifications: the
// cascade from the approvals or the client row would lock them the other way.
func TestDeleteAppsOwnedBy_DropsTheAppsNotificationsFirst(t *testing.T) {
	log := &callLog{}
	s, db := newWipeService(t, func(r Repository) Repository { return recordingClientRepo{Repository: r, log: log} })
	s.SetAppNotifications(recordingAppNotifications{log: log})
	w := &wipeWorld{f: fixture.New(t, db), db: db}
	gone := newUser(t, db, fixture.User{Email: "gone@example.test"}).String()
	other := newUser(t, db, fixture.User{Email: "other@example.test"}).String()
	owned := w.app(gone, false)
	w.grant(t, other, owned)

	if err := s.DeleteAppsOwnedBy(ctx, vo.MustParseId(gone)); err != nil {
		t.Fatalf("DeleteAppsOwnedBy: %v", err)
	}
	want := []string{"notifications " + owned, "approvals " + owned, "client " + owned}
	if !slices.Equal(log.calls, want) {
		t.Errorf("calls = %q, want %q", log.calls, want)
	}
}

// wipeApps runs the app steps of a wipe in one transaction, as Erase does:
// the requests first, then the user's apps; fail rolls the wipe back.
func (a appsFixture) wipeApps(t *testing.T, fail error) error {
	t.Helper()
	return a.s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := a.s.QueueDataDeletionsForWipe(ctx, a.user); err != nil {
			return err
		}
		if err := a.s.DeleteAppsOwnedBy(ctx, a.user); err != nil {
			return err
		}
		return fail
	})
}

func TestWipe_QueuesDeletionForConnectedApps(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	calendar := a.installCalendar(t, a.user)
	a.connect(t, calendar, calendarOrigin)

	if err := a.wipeApps(t, nil); err != nil {
		t.Fatal(err)
	}
	if clientExists(t, a.s, calendar.String()) {
		t.Fatal("the user's own app survived the wipe")
	}
	rows := deletionRows(t, a)
	if len(rows) != 2 {
		t.Fatalf("%d rows: %+v", len(rows), rows)
	}
	want := map[string]string{notes.String(): notesOrigin, calendar.String(): calendarOrigin}
	for _, r := range rows {
		origin, ok := want[r.clientID]
		if !ok || r.userID != a.user.String() || r.issuer != testURL || r.origin != origin || r.url != origin+deletePath ||
			r.reason != model.AppDataDeletionUserDeleted || r.tokenHash != "" || r.attempts != 0 || !r.timesEqual {
			t.Fatalf("%+v", r)
		}
		delete(want, r.clientID)
	}
	// The dispatcher's tick sends them: a wake from inside the wipe's
	// transaction could run before the commit.
	if woken(a.s) {
		t.Fatal("the wipe woke the dispatcher")
	}
}

func TestWipe_SkipsUninstalledAndNeverConnected(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.uninstall(t, notes)
	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	a.installCalendar(t, a.user)

	other := a
	other.user = newUser(t, a.db, fixture.User{})
	other.approve(t, notes)
	other.connect(t, notes, notesOrigin)

	if err := a.wipeApps(t, nil); err != nil {
		t.Fatal(err)
	}
	rows := deletionRows(t, a)
	if len(rows) != 1 || rows[0].reason != model.AppDataDeletionUninstalled {
		t.Fatalf("want only the uninstall's request: %+v", rows)
	}
	if rows := deletionRows(t, other); len(rows) != 0 {
		t.Fatalf("another user's install was asked: %+v", rows)
	}
}

// goneClientRepo answers a client deleted between the install listing and its
// read, as an operator's app:delete committing meanwhile does.
type goneClientRepo struct {
	Repository
	gone vo.Id
}

func (r goneClientRepo) GetClient(ctx context.Context, id vo.Id) (*model.OAuthClient, error) {
	if id.Equal(r.gone) {
		return nil, errs.NewNotFound("Client not found")
	}
	return r.Repository.GetClient(ctx, id)
}

func TestWipe_SkipsAnAppDeletedMeanwhile(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	calendar := a.installCalendar(t, a.user)
	a.connect(t, calendar, calendarOrigin)
	a.s.repo = goneClientRepo{Repository: a.s.repo, gone: notes}

	if err := a.wipeApps(t, nil); err != nil {
		t.Fatal(err)
	}
	rows := deletionRows(t, a)
	if len(rows) != 1 || rows[0].clientID != calendar.String() {
		t.Fatalf("%+v", rows)
	}
}

func TestWipe_RollbackLeavesNoRow(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)

	failed := errors.New("a later wipe step failed")
	if err := a.wipeApps(t, failed); !errors.Is(err, failed) {
		t.Fatalf("err = %v", err)
	}
	if rows := deletionRows(t, a); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
}

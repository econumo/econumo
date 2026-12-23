package authserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const deletePath = "/econumo/delete"

func deletingManifest(name string) model.AppManifest {
	m := notesManifest(name, true, false)
	m.DataDeletion = deletePath
	return m
}

// deletingCalendar asks only read, as installCalendar approves.
func deletingCalendar() model.AppManifest {
	m := notesManifest("Calendar", false, false)
	m.DataDeletion = deletePath
	return m
}

// deletingNotes registers the operator's Notes app with a dataDeletion path.
func (a appsFixture) deletingNotes(t *testing.T) vo.Id {
	t.Helper()
	a.f.serve(notesOrigin, deletingManifest("Notes"), appLogo)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func (a appsFixture) approve(t *testing.T, id vo.Id) {
	t.Helper()
	if _, err := approveApp(t, a.s, a.user, session, approveReq(id, notesApproval())); err != nil {
		t.Fatal(err)
	}
}

// connect signs the user in to the app at origin: a code and its exchange.
func (a appsFixture) connect(t *testing.T, id vo.Id, origin string) model.TokenResponse {
	t.Helper()
	tr, err := exchangeApp(a.s, id, origin, a.issue(t, id, origin))
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func (a appsFixture) uninstall(t *testing.T, id vo.Id) {
	t.Helper()
	if _, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: id.String()}); err != nil {
		t.Fatal(err)
	}
}

type deletionRow struct {
	clientID, userID, issuer, origin, url, reason, tokenHash string
	attempts                                                 int
	timesEqual                                               bool
}

func deletionRows(t *testing.T, a appsFixture) []deletionRow {
	t.Helper()
	rows, err := a.db.Raw.QueryContext(ctx, a.db.Rebind(`SELECT client_id, user_id, issuer, origin, url, reason, token_hash, attempts,
		CASE WHEN next_attempt_at = created_at AND claimed_until = created_at THEN 1 ELSE 0 END
		FROM oauth_app_data_deletions WHERE user_id = ? ORDER BY created_at, id`), a.user.String())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []deletionRow
	for rows.Next() {
		var r deletionRow
		var eq int
		if err := rows.Scan(&r.clientID, &r.userID, &r.issuer, &r.origin, &r.url, &r.reason, &r.tokenHash, &r.attempts, &eq); err != nil {
			t.Fatal(err)
		}
		r.timesEqual = eq == 1
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func woken(s *Service) bool {
	select {
	case <-s.dataDeletionWake():
		return true
	default:
		return false
	}
}

func TestExchange_SetsConnectedOrigin(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	in, err := a.s.repo.GetInstall(ctx, a.user, notes)
	if err != nil || in.ConnectedOrigin != "" {
		t.Fatalf("approval alone connected: %+v %v", in, err)
	}
	a.connect(t, notes, notesOrigin)
	in, err = a.s.repo.GetInstall(ctx, a.user, notes)
	if err != nil || in.ConnectedOrigin != notesOrigin {
		t.Fatalf("%+v %v", in, err)
	}
}

func TestUninstall_QueuesDeletion_UserApp(t *testing.T) {
	a := newAppsFixture(t)
	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	calendar := a.installCalendar(t, a.user)
	a.connect(t, calendar, calendarOrigin)
	if woken(a.s) {
		t.Fatal("woken before any request")
	}
	a.uninstall(t, calendar)
	if _, err := a.s.repo.GetClient(ctx, calendar); !isNotFound(err) {
		t.Fatalf("client kept: %v", err)
	}
	rows := deletionRows(t, a)
	if len(rows) != 1 {
		t.Fatalf("%d rows", len(rows))
	}
	r := rows[0]
	if r.clientID != calendar.String() || r.userID != a.user.String() || r.issuer != testURL || r.origin != calendarOrigin ||
		r.url != calendarOrigin+deletePath || r.reason != model.AppDataDeletionUninstalled || r.tokenHash != "" ||
		r.attempts != 0 || !r.timesEqual {
		t.Fatalf("%+v", r)
	}
	if !woken(a.s) {
		t.Fatal("the dispatcher was not woken")
	}
}

func TestUninstall_QueuesDeletion_GlobalApp(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.uninstall(t, notes)
	rows := deletionRows(t, a)
	if len(rows) != 1 || rows[0].clientID != notes.String() || rows[0].origin != notesOrigin ||
		rows[0].url != notesOrigin+deletePath || rows[0].reason != model.AppDataDeletionUninstalled {
		t.Fatalf("%+v", rows)
	}
	in, err := a.s.repo.GetInstall(ctx, a.user, notes)
	if err != nil || in.State != model.AppInstallUninstalled || in.ConnectedOrigin != notesOrigin {
		t.Fatalf("%+v %v", in, err)
	}
	if !woken(a.s) {
		t.Fatal("the dispatcher was not woken")
	}
}

func TestUninstall_NeverConnectedQueuesNothing(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.issue(t, notes, notesOrigin)
	a.uninstall(t, notes)
	if rows := deletionRows(t, a); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
	if woken(a.s) {
		t.Fatal("woken with nothing queued")
	}
}

func TestUninstall_NoDataDeletionFieldQueuesNothing(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.uninstall(t, notes)
	if rows := deletionRows(t, a); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
}

func TestUninstall_RepeatedAddsNoDeletion(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.uninstall(t, notes)
	woken(a.s)
	a.uninstall(t, notes)
	if rows := deletionRows(t, a); len(rows) != 1 {
		t.Fatalf("%d rows after a repeated uninstall", len(rows))
	}
	if woken(a.s) {
		t.Fatal("woken by an uninstall that queued nothing")
	}
}

func TestUninstall_MovedOriginQueuesNothing(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	moved := "https://moved.example.test"
	a.f.serve(moved, deletingManifest("Notes"), appLogo)
	if _, err := a.s.SetAppURL(ctx, notes, moved); err != nil {
		t.Fatal(err)
	}
	a.uninstall(t, notes)
	if rows := deletionRows(t, a); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
}

func TestUninstall_ConnectedSurvivesApprovalLoss(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	tr := a.connect(t, notes, notesOrigin)
	g, err := a.s.repo.GetGrantByRefreshHash(ctx, hashSecret(tr.RefreshToken))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.RevokeConnectedApp(ctx, a.user, g.ID); err != nil {
		t.Fatal(err)
	}
	if isApproved(t, a.s, a.user, notes) {
		t.Fatal("the revoke kept the approval")
	}
	a.uninstall(t, notes)
	if rows := deletionRows(t, a); len(rows) != 1 {
		t.Fatalf("%d rows", len(rows))
	}
}

type failingUninstallRepo struct {
	Repository
}

func (failingUninstallRepo) SetInstallUninstalled(context.Context, vo.Id, vo.Id, time.Time) error {
	return errors.New("boom")
}

func TestUninstall_RollbackLeavesNoRow(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.s.repo = failingUninstallRepo{a.s.repo}
	if _, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: notes.String()}); err == nil {
		t.Fatal("the uninstall succeeded")
	}
	if rows := deletionRows(t, a); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
	if woken(a.s) {
		t.Fatal("woken by a rolled back uninstall")
	}
	if !isApproved(t, a.s, a.user, notes) {
		t.Fatal("the rollback lost the approval")
	}
}

type failingDeleteClientRepo struct {
	Repository
}

func (failingDeleteClientRepo) DeleteClient(context.Context, vo.Id) (int64, error) {
	return 0, errors.New("boom")
}

func TestUninstall_UserAppRollbackLeavesNoRow(t *testing.T) {
	a := newAppsFixture(t)
	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	calendar := a.installCalendar(t, a.user)
	a.connect(t, calendar, calendarOrigin)
	a.s.repo = failingDeleteClientRepo{a.s.repo}
	if _, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: calendar.String()}); err == nil {
		t.Fatal("the uninstall succeeded")
	}
	if rows := deletionRows(t, a); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
	if woken(a.s) {
		t.Fatal("woken by a rolled back uninstall")
	}
	if _, err := a.s.repo.GetClient(ctx, calendar); err != nil {
		t.Fatalf("the rollback lost the client: %v", err)
	}
}

type recordingDeletionRepo struct {
	Repository
	inserted *[]model.AppDataDeletion
}

func (r recordingDeletionRepo) InsertDataDeletion(ctx context.Context, d model.AppDataDeletion) error {
	*r.inserted = append(*r.inserted, d)
	return r.Repository.InsertDataDeletion(ctx, d)
}

func TestQueue_StoresWholeSeconds(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.s.clock = &fixedClock{t: time.Date(2026, 10, 3, 12, 0, 0, 987654321, time.UTC)}
	var inserted []model.AppDataDeletion
	a.s.repo = recordingDeletionRepo{a.s.repo, &inserted}
	a.uninstall(t, notes)
	if len(inserted) != 1 {
		t.Fatalf("%d inserts", len(inserted))
	}
	d := inserted[0]
	for name, v := range map[string]time.Time{"CreatedAt": d.CreatedAt, "NextAttemptAt": d.NextAttemptAt, "ClaimedUntil": d.ClaimedUntil} {
		if v.Nanosecond() != 0 || v.Unix() != a.s.clock.Now().Unix() {
			t.Errorf("%s = %v", name, v)
		}
	}
}

func TestIssueAppCode_RefusedWhileDeletionOpen(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.uninstall(t, notes)
	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	a.approve(t, notes)
	before := codeCount(t, a.db, a.user)
	_, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if !hasCode(err, errs.CodeAuthServerAppDataDeletionPending) {
		t.Fatalf("%v", err)
	}
	if v, _ := errs.AsValidation(err); v.Msg != "This app is still deleting your earlier data. Try again in a few minutes." {
		t.Fatalf("message %q", v.Msg)
	}
	if codeCount(t, a.db, a.user) != before {
		t.Fatal("a code was stored")
	}

	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	calendar := a.installCalendar(t, a.user)
	a.connect(t, calendar, calendarOrigin)
	a.uninstall(t, calendar)
	again := a.installCalendar(t, a.user)
	if again.Equal(calendar) {
		t.Fatal("the reinstall kept the client")
	}
	_, err = a.s.IssueAppCode(ctx, a.user, session, appCodeReq(again, calendarOrigin))
	if !hasCode(err, errs.CodeAuthServerAppDataDeletionPending) {
		t.Fatalf("a new user app at the same origin: %v", err)
	}
}

func TestIssueAppCode_AllowedAfterFinish(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.uninstall(t, notes)
	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	a.approve(t, notes)
	now := a.s.clock.Now().UTC().Truncate(time.Second)
	hash := hashSecret("token")
	d, err := a.s.repo.ClaimDataDeletion(ctx, now, now.Add(2*time.Minute), hash)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.repo.ConfirmDataDeletion(ctx, hash, notes, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := a.s.repo.FinishDataDeletion(ctx, d.ID, hash); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if _, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin)); err != nil {
		t.Fatal(err)
	}
}

// A code another client at the same origin got before the uninstall must not
// sign the user in while the deletion is open.
func TestExchange_RefusedWhileDeletionOpen(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	twin, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes twin", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	a.approve(t, notes)
	a.approve(t, twin.ID)
	twinCode := a.issue(t, twin.ID, notesOrigin)
	a.connect(t, notes, notesOrigin)
	a.uninstall(t, notes)
	_, err = exchangeApp(a.s, twin.ID, notesOrigin, twinCode)
	wantOAuth(t, err, "invalid_grant")
	if liveGrantCount(t, a.s, a.user, twin.ID) != 0 {
		t.Fatal("a grant was issued")
	}
	if in, err := a.s.repo.GetInstall(ctx, a.user, twin.ID); err != nil || in.ConnectedOrigin != "" {
		t.Fatalf("%+v %v", in, err)
	}
}

// A redirect-flow code of an app client reaches the same app server, so it
// is refused too while a deletion is open at the app's origin.
func TestExchange_RedirectFlowCodeRefusedWhileDeletionOpen(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	twin, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes twin", notesOrigin, []string{appCallback}, false)
	if err != nil {
		t.Fatal(err)
	}
	a.approve(t, notes)
	code := approveCode(t, a.s, a.user, twin.ID.String())
	a.connect(t, notes, notesOrigin)
	a.uninstall(t, notes)
	_, err = exchangeWith(a.s, twin.ID.String(), "", code)
	wantOAuth(t, err, "invalid_grant")
	if liveGrantCount(t, a.s, a.user, twin.ID) != 0 {
		t.Fatal("a grant was issued")
	}
}

// While the OAuth server is off no app can be used, and a row without an
// issuer could never be confirmed.
func TestQueue_OAuthOffQueuesNothing(t *testing.T) {
	a := newAppsFixture(t)
	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	calendar := a.installCalendar(t, a.user)
	a.connect(t, calendar, calendarOrigin)
	a.s.issuer = ""
	if err := a.s.QueueDataDeletionsForWipe(ctx, a.user); err != nil {
		t.Fatal(err)
	}
	if rows := deletionRows(t, a); len(rows) != 0 {
		t.Fatalf("%d rows while the OAuth server is off", len(rows))
	}
	a.s.issuer = testURL
	if err := a.s.QueueDataDeletionsForWipe(ctx, a.user); err != nil {
		t.Fatal(err)
	}
	if rows := deletionRows(t, a); len(rows) != 1 {
		t.Fatalf("%d rows while the OAuth server is on", len(rows))
	}
}

// An install whose client the server can no longer decode must not block the
// user's deletion: it asks that app for nothing and the others as usual.
func TestQueue_UnreadableClientDoesNotStopTheWipe(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	calendar := a.installCalendar(t, a.user)
	a.connect(t, calendar, calendarOrigin)
	a.db.Exec(t, a.db.Rebind(`UPDATE oauth_apps SET manifest = '{not json' WHERE client_id = ?`), notes.String())

	if err := a.s.tx.WithTx(ctx, func(ctx context.Context) error {
		return a.s.QueueDataDeletionsForWipe(ctx, a.user)
	}); err != nil {
		t.Fatal(err)
	}
	rows := deletionRows(t, a)
	if len(rows) != 1 || rows[0].clientID != calendar.String() {
		t.Fatalf("%+v", rows)
	}
}

// A row whose permissions no longer decode must not block the user's
// deletion: the wipe reads only its client, state and connected origin.
func TestQueue_UndecodablePermissionsDoNotStopTheWipe(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.db.Exec(t, a.db.Rebind(`UPDATE oauth_app_installs SET granted_permissions = 'zzz read' WHERE client_id = ?`), notes.String())
	if _, err := a.s.repo.ListUserInstalls(ctx, a.user); err == nil {
		t.Fatal("the strict listing decoded a non-canonical permission set")
	}
	if err := a.s.tx.WithTx(ctx, func(ctx context.Context) error {
		return a.s.QueueDataDeletionsForWipe(ctx, a.user)
	}); err != nil {
		t.Fatal(err)
	}
	if rows := deletionRows(t, a); len(rows) != 1 || rows[0].clientID != notes.String() {
		t.Fatalf("%+v", rows)
	}
}

type shareLockSpyRepo struct {
	Repository
	locked *[]vo.Id
}

func (r shareLockSpyRepo) ShareLockClient(ctx context.Context, id vo.Id) error {
	*r.locked = append(*r.locked, id)
	return r.Repository.ShareLockClient(ctx, id)
}

// The user's own apps are locked by DeleteAppsOwnedBy after their grantees'
// user rows; a client lock taken before that would invert the order.
func TestQueue_LocksOnlyOtherUsersClients(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	calendar := a.installCalendar(t, a.user)
	a.connect(t, calendar, calendarOrigin)
	if c, err := a.s.repo.GetClient(ctx, calendar); err != nil || c.OwnerUserID == nil || !c.OwnerUserID.Equal(a.user) {
		t.Fatalf("calendar is not the user's own app: %+v %v", c, err)
	}
	var locked []vo.Id
	a.s.repo = shareLockSpyRepo{Repository: a.s.repo, locked: &locked}
	if err := a.s.tx.WithTx(ctx, func(ctx context.Context) error {
		return a.s.QueueDataDeletionsForWipe(ctx, a.user)
	}); err != nil {
		t.Fatal(err)
	}
	if len(locked) != 1 || locked[0] != notes {
		t.Fatalf("share-locked %v, want only %s", locked, notes)
	}
	if rows := deletionRows(t, a); len(rows) != 2 {
		t.Fatalf("%+v", rows)
	}
}

type countingClientRepo struct {
	Repository
	reads *int
}

func (r countingClientRepo) GetClient(ctx context.Context, id vo.Id) (*model.OAuthClient, error) {
	*r.reads++
	return r.Repository.GetClient(ctx, id)
}

// With the OAuth server off a client that cannot be read must not fail the
// wipe, so none is read at all; uninstalled and never-connected rows are not
// read either.
func TestQueue_ReadsOnlyConnectedInstalls(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	a.f.serve(calendarOrigin, deletingCalendar(), appLogo)
	a.installCalendar(t, a.user)
	reads := 0
	a.s.repo = countingClientRepo{Repository: a.s.repo, reads: &reads}

	a.s.issuer = ""
	if err := a.s.QueueDataDeletionsForWipe(ctx, a.user); err != nil || reads != 0 {
		t.Fatalf("OAuth off: %d client reads, %v", reads, err)
	}
	a.s.issuer = testURL
	if err := a.s.QueueDataDeletionsForWipe(ctx, a.user); err != nil || reads != 2 {
		t.Fatalf("%d client reads, want 2 (the connected app, before and after its lock), %v", reads, err)
	}
	a.s.repo = a.s.repo.(countingClientRepo).Repository
	a.uninstall(t, notes)
	a.s.repo = countingClientRepo{Repository: a.s.repo, reads: &reads}
	reads = 0
	if err := a.s.QueueDataDeletionsForWipe(ctx, a.user); err != nil || reads != 0 {
		t.Fatalf("%d client reads after the uninstall, %v", reads, err)
	}
}

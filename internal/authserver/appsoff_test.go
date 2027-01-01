package authserver

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func TestAppsOff_EveryAppIsInert(t *testing.T) {
	r := newUserInstallRig(t)
	notes := r.connect(t, r.notes, notesOrigin)
	notesCode := r.issue(t, r.notes, notesOrigin)
	r.s.SetAppsEnabled(false)

	if got := r.listed(t); len(got) != 0 {
		t.Fatalf("listed %v, want none", got)
	}
	for name, id := range map[string]vo.Id{"global": r.notes, "by address": r.calendar} {
		origin := notesOrigin
		if id == r.calendar {
			origin = calendarOrigin
		}
		if _, err := approveApp(t, r.s, r.user, session, model.ApproveAppRequest{ID: id.String(), Origin: origin, Permissions: []string{"read"}}); !hasCode(err, errs.CodeAuthServerAppNotFound) {
			t.Errorf("%s approve-app: %v", name, err)
		}
		if _, err := r.s.IssueAppCode(ctx, r.user, session, appCodeReq(id, origin)); !hasCode(err, errs.CodeAuthServerAppNotFound) {
			t.Errorf("%s issue-app-code: %v", name, err)
		}
	}
	if _, err := r.s.DescribeAuthorization(ctx, r.user, authReq(r.notes.String())); !hasCode(err, errs.CodeAuthServerClientNotFound) {
		t.Errorf("redirect consent for an app: %v", err)
	}
	if _, err := r.s.InstallApp(ctx, r.user, session, model.InstallAppRequest{ID: r.notes.String()}); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Errorf("install-app by id: %v", err)
	}
	fetches := r.f.callCount()
	if _, err := r.s.UpdateUserApp(ctx, r.user, session, model.AppIDRequest{ID: r.calendar.String()}); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Errorf("update-app: %v", err)
	}
	if _, err := r.s.PreviewApp(ctx, r.user, session, model.PreviewAppRequest{URL: pingOrigin}); !hasCode(err, errs.CodeAuthServerAppInstallDisabled) {
		t.Errorf("preview-app: %v", err)
	}
	if _, err := r.s.InstallApp(ctx, r.user, session, model.InstallAppRequest{URL: pingOrigin, Permissions: []string{"read"}}); !hasCode(err, errs.CodeAuthServerAppInstallDisabled) {
		t.Errorf("install-app by address: %v", err)
	}
	if origins, err := r.s.AppOrigins(ctx); err != nil || len(origins) != 0 {
		t.Errorf("origins %v %v", origins, err)
	}
	orderBefore := []string{r.notes.String()}
	r.order.order = map[vo.Id][]string{r.user: orderBefore}
	if _, err := r.s.SetAppOrder(ctx, r.user, session, model.SetAppOrderRequest{IDs: []string{r.calendar.String(), r.notes.String()}}); err != nil {
		t.Fatal(err)
	}
	if got := r.order.order[r.user]; !slices.Equal(got, orderBefore) {
		t.Errorf("stored order %v, want it left as %v", got, orderBefore)
	}
	folder := vo.NewId().String()
	for _, to := range []*string{&folder, nil} {
		if _, err := r.s.MoveApp(ctx, r.user, session, model.MoveAppRequest{ID: r.notes.String(), FolderID: to}); !hasCode(err, errs.CodeAuthServerAppNotFound) {
			t.Errorf("move-app: %v", err)
		}
	}
	if len(r.place.moved) != 0 {
		t.Errorf("moved with apps off: %v", r.place.moved)
	}
	for name, g := range map[string]vo.Id{"global": r.notesGrant, "by address": r.calGrant} {
		if _, err := r.s.GrantApp(ctx, g); !isNotFound(err) {
			t.Errorf("%s grant: %v", name, err)
		}
	}
	codes := codeCount(t, r.db, r.user)
	for name, c := range map[string]struct {
		id       vo.Id
		origin   string
		code, rt string
	}{
		"global":     {r.notes, notesOrigin, notesCode, notes.refresh},
		"by address": {r.calendar, calendarOrigin, r.calCode, r.calRefresh},
	} {
		if _, err := exchangeApp(r.s, c.id, c.origin, c.code); err == nil {
			t.Errorf("%s code exchanged", name)
		} else {
			wantOAuth(t, err, "invalid_grant")
		}
		if _, err := refreshSecret(r.s, c.id.String(), "", c.rt); err == nil {
			t.Errorf("%s grant refreshed", name)
		} else {
			wantOAuth(t, err, "invalid_grant")
		}
	}
	if codeCount(t, r.db, r.user) != codes {
		t.Error("a refused exchange burnt its code")
	}
	if r.f.callCount() != fetches {
		t.Error("an inert app was fetched")
	}

	r.s.SetAppsEnabled(true)
	if got := r.listed(t); !slices.Equal(got, []vo.Id{r.notes, r.calendar}) {
		t.Fatalf("back on: listed %v", got)
	}
	for _, id := range []vo.Id{r.notes, r.calendar} {
		if v := viewByID(mustList(t, r), id); v == nil || !v.IsApproved {
			t.Fatalf("back on: the approval of %v is gone: %+v", id, v)
		}
	}
	if origins, _ := r.s.AppOrigins(ctx); !slices.Contains(origins, notesOrigin) || !slices.Contains(origins, calendarOrigin) {
		t.Errorf("back on: origins %v", origins)
	}
	for _, g := range []vo.Id{r.notesGrant, r.calGrant} {
		if _, err := r.s.GrantApp(ctx, g); err != nil {
			t.Errorf("back on: grant %v", err)
		}
	}
	if _, err := exchangeApp(r.s, r.notes, notesOrigin, notesCode); err != nil {
		t.Errorf("back on: the code issued before is refused: %v", err)
	}
	if _, err := refreshSecret(r.s, r.calendar.String(), "", r.calRefresh); err != nil {
		t.Errorf("back on: refresh %v", err)
	}
}

func TestAppsOff_RefreshSkipsEveryApp(t *testing.T) {
	r := newUserInstallRig(t)
	r.s.SetAppsEnabled(false)
	r.clock.Advance(ManifestRefreshInterval + time.Hour)
	calls := r.f.callCount()
	if n := r.s.RefreshDueApps(ctx); n != 0 || r.f.callCount() != calls {
		t.Fatalf("refreshed %d, fetches %d", n, r.f.callCount()-calls)
	}
	r.s.SetAppsEnabled(true)
	if n := r.s.RefreshDueApps(ctx); n != 2 {
		t.Fatalf("back on: refreshed %d", n)
	}
}

// ECONUMO_APPS_USER_INSTALL matters only while apps are on.
func TestAppsOff_UserInstallOnChangesNothing(t *testing.T) {
	r := newUserInstallRig(t)
	r.s.SetAppsEnabled(false)
	r.s.SetUserInstall(true)
	if got := r.listed(t); len(got) != 0 {
		t.Fatalf("listed %v", got)
	}
	if _, err := r.s.GrantApp(ctx, r.calGrant); !isNotFound(err) {
		t.Errorf("grant of an app installed by address: %v", err)
	}
}

func TestAppsOff_UninstallStillWorks(t *testing.T) {
	r := newUserInstallRig(t)
	r.s.SetAppsEnabled(false)
	for _, id := range []vo.Id{r.calendar, r.notes} {
		if _, err := r.s.UninstallApp(ctx, r.user, session, model.AppIDRequest{ID: id.String()}); err != nil {
			t.Fatalf("%v: %v", id, err)
		}
	}
	if _, err := r.s.repo.GetClient(ctx, r.calendar); !isNotFound(err) {
		t.Fatalf("the user app was not deleted: %v", err)
	}
	r.s.SetAppsEnabled(true)
	views := mustList(t, r)
	if len(views) != 1 || views[0].ID != r.notes.String() || views[0].IsInstalled {
		t.Fatalf("back on: %+v", views)
	}
}

// A client registered through the redirect consent flow has no app URL: the
// switch leaves it alone.
func TestAppsOff_RegisteredClientsUnaffected(t *testing.T) {
	r := newUserInstallRig(t)
	r.s.SetAppsEnabled(false)
	clientID, code := approve(t, r.s, r.user)
	tr, err := exchange(r.s, clientID, code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refreshSecret(r.s, clientID, "", tr.RefreshToken); err != nil {
		t.Fatal(err)
	}
	grants, err := r.s.repo.ListClientGrants(ctx, vo.MustParseId(clientID))
	if err != nil || len(grants) != 1 {
		t.Fatalf("%+v %v", grants, err)
	}
	if g, err := r.s.GrantApp(ctx, grants[0].ID); err != nil || g.ClientID.String() != clientID || g.AppOrigin != "" {
		t.Fatalf("%+v %v", g, err)
	}
}

func TestAppsOff_NotificationsHeldAndHidden(t *testing.T) {
	n := newNotifyFixture(t)
	n.s.SetAppsEnabled(false)

	if got, err := n.s.NotifyEligibility(ctx, n.user, n.alerts, "en"); err != nil || got.State != model.AppNotifyHeld {
		t.Fatalf("eligibility %+v %v", got, err)
	}
	if got, err := n.s.NotifyingApps(ctx, n.user, "en"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("notifying apps %+v %v", got, err)
	}
	if _, err := n.lockForNotify(n.user, n.alerts, n.token); !isInvalidToken(err) {
		t.Fatalf("lock for notify: %v", err)
	}
	if err := n.s.tx.WithTx(ctx, func(ctx context.Context) error { return n.s.LockForDismiss(ctx, n.user, n.alerts) }); err != nil {
		t.Fatalf("dismissal: %v", err)
	}

	n.s.SetAppsEnabled(true)
	if got, err := n.s.NotifyEligibility(ctx, n.user, n.alerts, "en"); err != nil || got.State != model.AppNotifyAllowed {
		t.Fatalf("back on: eligibility %+v %v", got, err)
	}
	if got, err := n.s.NotifyingApps(ctx, n.user, "en"); err != nil || len(got) != 1 || !got[0].ClientID.Equal(n.alerts) {
		t.Fatalf("back on: notifying apps %+v %v", got, err)
	}
	if _, err := n.lockForNotify(n.user, n.alerts, n.token); err != nil {
		t.Fatalf("back on: lock for notify: %v", err)
	}
}

func TestAppsOff_DotHiddenThenBack(t *testing.T) {
	n := newNotifyFixture(t)
	p := &switchesPort{waiting: []model.AppNotificationPair{{ClientID: n.alerts, ApprovalID: *mustInstall(t, n.s, n.user, n.alerts).ApprovalID}}}
	n.s.SetAppNotifications(p)
	n.s.SetAppsEnabled(false)
	if listed, _ := listDot(t, n, n.alerts); listed || p.waitingCalls != 0 {
		t.Fatalf("listed %v, waiting read %d times", listed, p.waitingCalls)
	}
	if _, err := n.s.SetAppNotifySwitches(ctx, n.user, session, switches(n.alerts, true, true)); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Fatalf("set-app-notifications: %v", err)
	}
	n.s.SetAppsEnabled(true)
	if listed, dot := listDot(t, n, n.alerts); !listed || !dot {
		t.Fatalf("back on: listed %v, dot %v", listed, dot)
	}
}

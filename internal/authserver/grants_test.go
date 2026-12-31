package authserver

import (
	"net/url"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

func TestConnectedApps(t *testing.T) {
	s, creds, _, user := newTestService(t)
	cid, code := approve(t, s, user)
	_, _ = exchange(s, cid, code)
	list, err := s.ListConnectedApps(ctx, user)
	if err != nil || len(list) != 1 || list[0].ClientName != "Claude" || list[0].RedirectHost != "claude.ai" {
		t.Fatalf("%+v %v", list, err)
	}
	stranger := vo.NewId() // revoke only compares owner ids, so no persisted user is needed
	if _, err := s.RevokeConnectedApp(ctx, stranger, vo.MustParseId(list[0].ID)); !hasCode(err, errs.CodeAuthServerGrantNotFound) {
		t.Fatal("foreign grant must be not found")
	}
	creds.locked = nil
	if _, err := s.RevokeConnectedApp(ctx, user, vo.MustParseId(list[0].ID)); err != nil {
		t.Fatal(err)
	}
	if len(creds.locked) != 1 || !creds.locked[0].Equal(user) {
		t.Fatalf("revoke must take the user row lock first: %v", creds.locked)
	}
	if len(creds.revoked) != 1 {
		t.Fatal("revoke must drop the grant's access tokens")
	}
	if l, _ := s.ListConnectedApps(ctx, user); len(l) != 0 {
		t.Fatal("still listed")
	}
	if _, err := s.RevokeConnectedApp(ctx, user, vo.MustParseId(list[0].ID)); !hasCode(err, errs.CodeAuthServerGrantNotFound) {
		t.Fatal("an already revoked grant must be not found")
	}
	cid, code = approve(t, s, user)
	_, _ = exchange(s, cid, code)
	if n, _ := s.RevokeAllForUser(ctx, user); n != 1 {
		t.Fatalf("revoke all = %d", n)
	}
}

func TestConnectedApps_IsGlobal(t *testing.T) {
	s, _, clock, user := newTestService(t)
	cid, code := approve(t, s, user)
	if _, err := exchange(s, cid, code); err != nil {
		t.Fatal(err)
	}
	global := insertGlobalClient(t, s, clock.Now(), "https://claude.ai/api/mcp/auth_callback")
	res, err := s.ApproveAuthorization(ctx, user, session, true, authReq(global.String()))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(res.RedirectURL)
	if _, err := exchange(s, global.String(), u.Query().Get("code")); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListConnectedApps(ctx, user)
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	for _, app := range list {
		if want := app.ClientName == "Global"; app.IsGlobal != want {
			t.Errorf("%s: isGlobal = %v", app.ClientName, app.IsGlobal)
		}
	}
}

func TestListConnectedApps_ClientIDAndEmbeddable(t *testing.T) {
	a := newAppsFixture(t)
	cid, code := approve(t, a.s, a.user)
	if _, err := exchange(a.s, cid, code); err != nil {
		t.Fatal(err)
	}
	notes := a.approvedNotes(t)
	if _, err := exchangeApp(a.s, notes, notesOrigin, a.issue(t, notes, notesOrigin)); err != nil {
		t.Fatal(err)
	}
	list, err := a.s.ListConnectedApps(ctx, a.user)
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	byClient := map[string]model.ConnectedAppResult{}
	for _, r := range list {
		byClient[r.ClientID] = r
		if r.ID == r.ClientID {
			t.Fatalf("id must stay the grant id: %+v", r)
		}
	}
	if r, ok := byClient[cid]; !ok || r.IsEmbeddable {
		t.Fatalf("ordinary client: %+v", byClient)
	}
	if r, ok := byClient[notes.String()]; !ok || !r.IsEmbeddable || r.DeletesData {
		t.Fatalf("embeddable client: %+v", byClient)
	}
}

func TestListConnectedApps_DeletesData(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.deletingNotes(t)
	a.approve(t, notes)
	a.connect(t, notes, notesOrigin)
	list, err := a.s.ListConnectedApps(ctx, a.user)
	if err != nil || len(list) != 1 || !list[0].DeletesData {
		t.Fatalf("%+v %v", list, err)
	}
	// An unreadable client leaves the list readable, without the promise.
	a.db.Exec(t, a.db.Rebind(`UPDATE oauth_apps SET manifest = '{not json' WHERE client_id = ?`), notes.String())
	list, err = a.s.ListConnectedApps(ctx, a.user)
	if err != nil || len(list) != 1 || list[0].DeletesData {
		t.Fatalf("%+v %v", list, err)
	}
}

func TestRevokeConnectedApp_AnswersAppAndApproval(t *testing.T) {
	f := newAppFixture(t)
	in, err := f.s.repo.GetInstall(ctx, f.a, f.client)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.s.RevokeConnectedApp(ctx, f.a, f.grantA)
	if want := (model.AppRemovalResult{AppID: f.client.String(), Approval: in.ApprovalID.String()}); err != nil || got != want {
		t.Fatalf("embedded app: %+v %v, want %+v", got, err, want)
	}

	s, _, clock, user := newTestService(t)
	c, _, err := s.RegisterGlobalApp(ctx, "App", []string{appCallback}, true)
	if err != nil {
		t.Fatal(err)
	}
	grant := insertGrant(t, s, user, c.ID, clock.Now(), nil)
	got, err = s.RevokeConnectedApp(ctx, user, grant)
	if err != nil || got != (model.AppRemovalResult{}) {
		t.Fatalf("MCP client: %+v %v", got, err)
	}
}

func TestListConnectedApps_ForApp(t *testing.T) {
	f := newMCPFixture(t)
	l := f.link(t)
	check := func(assistant, app string) {
		t.Helper()
		list, err := f.s.ListConnectedApps(ctx, f.user)
		if err != nil || len(list) != 3 {
			t.Fatalf("%+v %v", list, err)
		}
		for _, r := range list {
			switch r.ID {
			case l.forApp.String():
				if r.ClientName != assistant || r.ResourceName != app || r.IsEmbeddable || r.DeletesData {
					t.Errorf("the assistant for the app: %+v", r)
				}
			case l.forEconumo.String():
				if r.ClientName != assistant || r.ResourceName != "" {
					t.Errorf("the assistant for Econumo: %+v", r)
				}
			case l.own.String():
				if r.ClientName != app || r.ResourceName != "" || !r.IsEmbeddable || !r.DeletesData {
					t.Errorf("the app itself: %+v", r)
				}
			}
		}
	}
	check("Claude", "Checklists")
	// The manifest's name wins over the one the client was registered with.
	f.setManifest(t, ctx, func(m *model.AppManifest) { m.Name = "Lists" })
	check("Claude", "Lists")
	// Removing the row still ends that connection only, so it promises no more.
	f.makeAssistantAnApp(t)
	check("Notes", "Lists")
}

func TestListConnectedApps_LocalizedNames(t *testing.T) {
	f := newMCPFixture(t)
	l := f.link(t)
	f.setManifest(t, ctx, func(m *model.AppManifest) { m.Names = map[string]string{"ru": "Списки"} })
	check := func(lang, app string) {
		t.Helper()
		list, err := f.s.ListConnectedApps(reqctx.WithLanguage(ctx, lang), f.user)
		if err != nil || len(list) != 3 {
			t.Fatalf("%+v %v", list, err)
		}
		want := map[string][2]string{
			l.forApp.String():     {"Claude", app},
			l.forEconumo.String(): {"Claude", ""},
			l.own.String():        {app, ""},
		}
		for _, r := range list {
			if got := [2]string{r.ClientName, r.ResourceName}; got != want[r.ID] {
				t.Errorf("%s: names = %q, want %q", lang, got, want[r.ID])
			}
		}
	}
	check("ru", "Списки")
	check("de", "Checklists")
	f.db.Exec(t, f.db.Rebind(`UPDATE oauth_apps SET manifest = '{not json' WHERE client_id = ?`), f.app.String())
	check("ru", "Checklists")
}

func (f mcpFixture) makeAssistantAnApp(t *testing.T) {
	t.Helper()
	m := notesManifest("Notes", false, false)
	m.DataDeletion = deletePath
	app := model.OAuthClientApp{Origin: notesOrigin, Manifest: m}
	if n, err := f.s.repo.SetClientApp(ctx, vo.MustParseId(f.assistant), app, nil, false); err != nil || n != 1 {
		t.Fatalf("SetClientApp = %d %v", n, err)
	}
}

func TestRevokeConnectedApp_ForApp(t *testing.T) {
	for name, embeddable := range map[string]bool{"an assistant": false, "an assistant that is an app now": true} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			l := f.link(t)
			_, forNotes := f.connectTo(t, f.assistant, f.addNotes(t))
			if embeddable {
				f.makeAssistantAnApp(t)
			}
			f.creds.revoked = nil
			got, err := f.s.RevokeConnectedApp(ctx, f.user, l.forApp)
			if err != nil || got != (model.AppRemovalResult{}) {
				t.Fatalf("%+v %v", got, err)
			}
			for _, g := range []vo.Id{l.own, l.forEconumo, forNotes.ID} {
				if l.ended(t, g) {
					t.Error("another connection ended too")
				}
			}
			if !l.ended(t, l.forApp) {
				t.Error("the connection is still there")
			}
			l.wantApproval(t, true)
			if _, err := f.s.RevokeConnectedApp(ctx, f.user, l.forApp); !hasCode(err, errs.CodeAuthServerGrantNotFound) {
				t.Errorf("again: %v", err)
			}
		})
	}
}

package server

import (
	"context"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
)

// The whole path over HTTP: no install touches the folders, a move puts an app
// into one or takes it out, and a place outlives an uninstall while its folder is
// there.
func TestAppPlacement_EndToEnd(t *testing.T) {
	r := newAppRig(t, dbtest.New(t), func(c *config.Config, _ *Seams) { c.AppsUserInstallDisabled = false })
	r.register(t, "placed@example.test", "placed-password-1")
	session := r.login(t, "placed@example.test", "placed-password-1")
	post := func(path string, body any) map[string]any {
		t.Helper()
		status, out := r.json(t, "POST", "/api/v1/"+path, session, body)
		if status != 200 {
			t.Fatalf("%s: %d %v", path, status, out)
		}
		data, _ := out["data"].(map[string]any)
		return data
	}
	wantList := func(want ...string) {
		t.Helper()
		status, out := r.json(t, "GET", "/api/v1/apps/get-app-list", session, nil)
		if status != 200 {
			t.Fatalf("get-app-list: %d %v", status, out)
		}
		var ids []string
		for _, v := range out["data"].([]any) {
			ids = append(ids, v.(map[string]any)["id"].(string))
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("order %v, want %v", ids, want)
		}
	}
	wantUnplaced := func(v map[string]any) {
		t.Helper()
		if folder, ok := v["folderId"]; !ok || folder != nil || v["sortKey"] != "" {
			t.Fatalf("stands at %v %v, want no place", folder, v["sortKey"])
		}
	}
	folders := func() int { return r.count(t, "SELECT COUNT(*) FROM folders") }

	before := folders()
	wantUnplaced(post("apps/install-app", map[string]any{"id": r.notes.String()}))
	second := post("apps/install-app", map[string]any{"url": "https://second.example.test", "permissions": rigPermissions(true, false), "grant": []string{}})
	wantUnplaced(second)
	a, b := r.notes.String(), second["id"].(string)
	wantUnplaced(post("apps/approve-app", r.notesApproval()))
	r.register(t, "other@example.test", "other-password-1")
	if got, err := r.auth.InstallForUsers(context.Background(), r.notes, nil); err != nil || got.Installed != 1 {
		t.Fatalf("InstallForUsers = %+v %v", got, err)
	}
	if got := folders(); got != before {
		t.Fatalf("%d folders after the installs, had %d", got, before)
	}
	wantList(a, b)
	post("apps/set-app-order", map[string]any{"ids": []string{b, a}})
	wantList(b, a)

	daily := post("account/create-folder", map[string]any{"name": "Daily"})["item"].(map[string]any)["id"]
	if v := post("apps/move-app", map[string]any{"id": a, "afterId": nil, "folderId": daily}); v["folderId"] != daily || v["sortKey"] == "" {
		t.Fatalf("move answered %v", v)
	}
	wantList(a, b)
	wantUnplaced(post("apps/move-app", map[string]any{"id": a, "afterId": nil, "folderId": nil}))
	wantList(b, a)
	post("apps/move-app", map[string]any{"id": a, "folderId": daily})
	// An omitted folderId is a null one.
	wantUnplaced(post("apps/move-app", map[string]any{"id": a}))

	post("apps/move-app", map[string]any{"id": a, "folderId": daily})
	post("apps/uninstall-app", map[string]any{"id": a})
	if v := post("apps/install-app", map[string]any{"id": a}); v["folderId"] != daily {
		t.Fatalf("put back in %v, want %v", v["folderId"], daily)
	}
	post("apps/uninstall-app", map[string]any{"id": a})
	r.db.Exec(t, r.db.Rebind("DELETE FROM folders WHERE id = ?"), daily)
	wantUnplaced(post("apps/install-app", map[string]any{"id": a}))
	wantList(b, a)

	status, _ := r.json(t, "POST", "/api/v1/apps/move-app", r.login(t, "other@example.test", "other-password-1"),
		map[string]any{"id": vo.NewId().String()})
	if status != 400 {
		t.Fatalf("an app the caller does not see: %d", status)
	}
}

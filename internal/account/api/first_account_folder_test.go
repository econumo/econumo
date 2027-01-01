package api_test

import (
	"net/http"
	"testing"

	"github.com/econumo/econumo/internal/test/fixture"
)

// tokenFor returns a bearer token for an arbitrary seeded user (authstub:
// the token IS the user id string).
func (h *harness) tokenFor(t *testing.T, userID, email string) string {
	t.Helper()
	_ = email
	return userID
}

// A brand-new user has no folders (registration/onboarding never creates one).
// Creating the very first account with no folderId must succeed by
// auto-creating a default folder and placing the account in it — otherwise
// onboarding's first "Add account" is impossible.
func TestCreateAccount_FirstAccount_AutoCreatesDefaultFolder(t *testing.T) {
	h := newHarness(t)
	// otherUserID is seeded with NO folder (see seedUsers).
	tok := h.tokenFor(t, otherUserID, "other@example.test")

	req := map[string]any{
		"id": acctID1, "name": "Cash", "currencyId": usdID,
		"balance": "0", "icon": "wallet",
		// folderId intentionally omitted — the client has no folder yet.
	}
	status, env := h.do(t, http.MethodPost, "/api/v1/account/create-account", tok, req)
	if status != http.StatusOK {
		t.Fatalf("create-account = %d, want 200; body: %s", status, env.raw)
	}
	it := mustUnmarshal[accountItemWrapper](t, env.Data).Item
	if it.FolderID == nil || *it.FolderID == "" {
		t.Fatalf("folderId = %v, want the auto-created default folder id; body: %s", it.FolderID, env.raw)
	}

	// The user now owns exactly one folder, and the account lives in it.
	_, fenv := h.do(t, http.MethodGet, "/api/v1/account/get-folder-list", tok, nil)
	folders := mustUnmarshal[struct {
		Items []folderItem `json:"items"`
	}](t, fenv.Data).Items
	if len(folders) != 1 {
		t.Fatalf("folder count = %d, want 1; body: %s", len(folders), fenv.raw)
	}
	if folders[0].ID != *it.FolderID {
		t.Fatalf("account folderId %s != created folder %s", *it.FolderID, folders[0].ID)
	}
	if folders[0].Name != "General" {
		t.Fatalf("default folder name = %q, want General", folders[0].Name)
	}
}

// An installed app brings a folder of its own. It must not turn the first
// account's omitted folderId into an error.
func TestCreateAccount_FirstAccount_BesideTheAppsFolder(t *testing.T) {
	h := newHarness(t)
	tok := h.tokenFor(t, otherUserID, "other@example.test")
	apps := h.f.Folder(fixture.Folder{UserID: otherUserID, Name: "Apps"})
	app := h.f.OAuthClient(fixture.OAuthClient{Name: "Checklists", IsGlobal: true, AppOrigin: "https://app.test"})
	if _, err := h.db.Exec(`INSERT INTO app_placements (user_id, app_id, folder_id, sort_key, created_at, updated_at)
		VALUES (?, ?, ?, 'a0', '2026-01-02 03:04:05', '2026-01-02 03:04:05')`, otherUserID, app, apps); err != nil {
		t.Fatal(err)
	}

	status, env := h.do(t, http.MethodPost, "/api/v1/account/create-account", tok, map[string]any{
		"name": "Cash", "currencyId": usdID, "balance": "0", "icon": "wallet",
	})
	if status != http.StatusOK {
		t.Fatalf("create-account = %d, want 200; body: %s", status, env.raw)
	}
	it := mustUnmarshal[accountItemWrapper](t, env.Data).Item
	if it.FolderID == nil || *it.FolderID == apps {
		t.Fatalf("folderId = %v, want a folder other than the apps' %s", it.FolderID, apps)
	}
}

// Once a user owns a folder no app has put there, a blank folderId stays a hard
// error (the frozen tier-1 contract).
func TestCreateAccount_BlankFolderId_RejectedWhenUserHasFolders(t *testing.T) {
	h := newHarness(t) // seedUser already owns "Main"
	tok := h.token(t)

	req := map[string]any{
		"id": acctID1, "name": "Cash", "currencyId": usdID, "balance": "0", "icon": "wallet",
	}
	status, env := h.do(t, http.MethodPost, "/api/v1/account/create-account", tok, req)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body: %s", status, env.raw)
	}
	if msgs := env.errorsMap()["folderId"]; len(msgs) != 1 || msgs[0] != "This value should not be blank." {
		t.Fatalf("folderId errors = %v, want [\"This value should not be blank.\"]; body: %s", msgs, env.raw)
	}
}

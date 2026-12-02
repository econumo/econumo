package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
)

const testDesktopKey = "desktop-profiles-test-key-0000000000000000"

func desktopServer(t *testing.T, desktop bool) *httptest.Server {
	t.Helper()
	ts, _ := desktopServerDB(t, desktop)
	return ts
}

func desktopServerDB(t *testing.T, desktop bool) (*httptest.Server, *dbtest.DB) {
	t.Helper()
	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	if desktop {
		if err := config.ApplyDesktopMode(&cfg); err != nil {
			t.Fatal(err)
		}
	}
	cfg.DesktopKey = testDesktopKey
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}))
	t.Cleanup(ts.Close)
	return ts, db
}

func desktopCall(t *testing.T, ts *httptest.Server, method, path, key, bearer, body string) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, ts.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("X-Econumo-Desktop-Key", key)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, out
}

func TestDesktopRoutes_NotMountedInServerMode(t *testing.T) {
	ts := desktopServer(t, false)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/desktop/get-profile-list", ""},
		{http.MethodPost, "/api/v1/desktop/open-profile", `{"id":"x"}`},
		{http.MethodPost, "/api/v1/desktop/create-profile", `{"name":"Alice","email":"alice@example.test"}`},
		{http.MethodPost, "/api/v1/desktop/set-password", `{"password":"secret-pass"}`},
		{http.MethodPost, "/api/v1/desktop/remove-password", `{"password":"secret-pass"}`},
	} {
		// The key is configured and sent: a 404 here proves the gate is the
		// mode, not the key.
		status, body := desktopCall(t, ts, tc.method, tc.path, testDesktopKey, "", tc.body)
		if status != http.StatusNotFound {
			t.Fatalf("%s %s in server mode = %d %s, want 404", tc.method, tc.path, status, body)
		}
	}
}

func TestDesktopRoutes_DesktopModeFlow(t *testing.T) {
	ts := desktopServer(t, true)

	status, body := desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/create-profile", testDesktopKey, "",
		`{"name":"Alice","email":"alice@example.test"}`)
	if status != http.StatusOK {
		t.Fatalf("create-profile = %d %s", status, body)
	}
	var created struct {
		Token string `json:"token"`
		User  struct {
			ID string `json:"id"`
		} `json:"user"`
		Success *bool `json:"success"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if created.Token == "" || created.User.ID == "" || created.Success != nil {
		t.Fatalf("create-profile body = %s, want the raw {token,user} shape", body)
	}

	status, body = desktopCall(t, ts, http.MethodGet, "/api/v1/desktop/get-profile-list", testDesktopKey, "", "")
	if status != http.StatusOK {
		t.Fatalf("get-profile-list = %d %s", status, body)
	}
	if strings.Contains(string(body), `"email"`) || strings.Contains(string(body), "alice@example.test") {
		t.Fatalf("get-profile-list leaks an email: %s", body)
	}
	var list struct {
		Success bool `json:"success"`
		Data    struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	if !list.Success || len(list.Data.Items) != 1 {
		t.Fatalf("get-profile-list body = %s, want one profile in the envelope", body)
	}
	item := list.Data.Items[0]
	if item["id"] != created.User.ID || item["name"] != "Alice" || item["hasPassword"] != float64(0) {
		t.Fatalf("profile = %v, want Alice with hasPassword 0", item)
	}

	status, body = desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/open-profile", testDesktopKey, "",
		`{"id":"`+created.User.ID+`"}`)
	if status != http.StatusOK {
		t.Fatalf("open-profile = %d %s", status, body)
	}
	var opened struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &opened); err != nil {
		t.Fatal(err)
	}
	if opened.Token == "" {
		t.Fatalf("open-profile body = %s, want a token", body)
	}

	// The same bearer for both: set-password revokes the other sessions.
	status, body = desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/set-password", testDesktopKey, opened.Token,
		`{"password":"secret-pass"}`)
	if status != http.StatusOK || !strings.Contains(string(body), `"success":true`) {
		t.Fatalf("set-password = %d %s", status, body)
	}
	status, body = desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/open-profile", testDesktopKey, "",
		`{"id":"`+created.User.ID+`"}`)
	if status != http.StatusUnauthorized {
		t.Fatalf("open-profile without the new password = %d %s, want 401", status, body)
	}
	status, body = desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/remove-password", testDesktopKey, opened.Token,
		`{"password":"wrong"}`)
	if status != http.StatusBadRequest {
		t.Fatalf("remove-password with a wrong password = %d %s, want 400", status, body)
	}
	status, body = desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/remove-password", testDesktopKey, opened.Token,
		`{"password":"secret-pass"}`)
	if status != http.StatusOK || !strings.Contains(string(body), `"success":true`) {
		t.Fatalf("remove-password = %d %s", status, body)
	}
	status, body = desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/open-profile", testDesktopKey, "",
		`{"id":"`+created.User.ID+`"}`)
	if status != http.StatusOK {
		t.Fatalf("open-profile after remove-password = %d %s", status, body)
	}
}

func TestDesktopRoutes_RefuseWithoutKey(t *testing.T) {
	ts := desktopServer(t, true)

	status, body := desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/create-profile", testDesktopKey, "",
		`{"name":"Alice","email":"alice@example.test"}`)
	if status != http.StatusOK {
		t.Fatalf("create-profile = %d %s", status, body)
	}
	var created struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}

	// A malformed body on the POSTs proves the key is checked before decoding;
	// a valid bearer on every call proves it is checked before authentication.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/desktop/get-profile-list", ""},
		{http.MethodPost, "/api/v1/desktop/open-profile", `{not json`},
		{http.MethodPost, "/api/v1/desktop/create-profile", `{not json`},
		{http.MethodPost, "/api/v1/desktop/set-password", `{not json`},
		{http.MethodPost, "/api/v1/desktop/remove-password", `{not json`},
	} {
		for _, key := range []string{"", "wrong-key"} {
			status, body := desktopCall(t, ts, tc.method, tc.path, key, created.Token, tc.body)
			if status != http.StatusUnauthorized || !strings.Contains(string(body), `"message":"Invalid access token"`) {
				t.Fatalf("%s %s with key %q = %d %s, want the frozen 401", tc.method, tc.path, key, status, body)
			}
		}
	}

	status, body = desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/set-password", testDesktopKey, "", `{"password":"secret-pass"}`)
	if status != http.StatusUnauthorized || !strings.Contains(string(body), `"message":"Access token not found"`) {
		t.Fatalf("set-password with the key but no bearer = %d %s, want 401", status, body)
	}
}

func TestDesktopRoutes_NewProfileConnectsToExistingOnes(t *testing.T) {
	ts := desktopServer(t, true)

	create := func(name, email string) (id, token string) {
		t.Helper()
		status, body := desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/create-profile", testDesktopKey, "",
			`{"name":"`+name+`","email":"`+email+`"}`)
		if status != http.StatusOK {
			t.Fatalf("create-profile %s = %d %s", name, status, body)
		}
		var created struct {
			Token string `json:"token"`
			User  struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		if err := json.Unmarshal(body, &created); err != nil {
			t.Fatal(err)
		}
		return created.User.ID, created.Token
	}
	connected := func(token string) []string {
		t.Helper()
		status, body := desktopCall(t, ts, http.MethodGet, "/api/v1/connection/get-connection-list", "", token, "")
		if status != http.StatusOK {
			t.Fatalf("get-connection-list = %d %s", status, body)
		}
		var list struct {
			Data struct {
				Items []struct {
					User struct {
						ID string `json:"id"`
					} `json:"user"`
				} `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, it := range list.Data.Items {
			ids = append(ids, it.User.ID)
		}
		return ids
	}

	alice, aliceToken := create("Alice", "alice@example.test")
	bob, bobToken := create("Bob", "bob@example.test")

	if got := connected(bobToken); len(got) != 1 || got[0] != alice {
		t.Fatalf("Bob's connections = %v, want [%s]", got, alice)
	}
	if got := connected(aliceToken); len(got) != 1 || got[0] != bob {
		t.Fatalf("Alice's connections = %v, want [%s]", got, bob)
	}
}

func TestDesktopPassword_ReadonlyProfileCanManageItsPassword(t *testing.T) {
	ts, db := desktopServerDB(t, true)
	status, body := desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/create-profile", testDesktopKey, "",
		`{"name":"Alice","email":"alice@example.test"}`)
	if status != http.StatusOK {
		t.Fatalf("create-profile = %d %s", status, body)
	}
	var created struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw.Exec(`UPDATE users SET access_level = 'readonly'`); err != nil {
		t.Fatal(err)
	}
	status, body = desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/set-password", testDesktopKey, created.Token,
		`{"password":"secret-pass"}`)
	if status != http.StatusOK {
		t.Fatalf("set-password for a readonly profile = %d %s, want 200", status, body)
	}
}

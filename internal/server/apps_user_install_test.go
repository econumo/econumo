package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
)

const rigCalendar = "https://calendar.example.test"

// With ECONUMO_APPS_USER_INSTALL off, an app installed by address keeps its
// rows but its token gets the frozen 401 and its origin no CORS answer; the
// operator's app is unaffected.
func TestUserInstallOff_UserAppTokenAndOriginRefused(t *testing.T) {
	r := newAppRig(t, dbtest.New(t))
	r.register(t, "inert@example.test", "inert-password-1")
	session := r.login(t, "inert@example.test", "inert-password-1")
	notesToken := r.writeToken(t, session)

	status, out := r.json(t, "POST", "/api/v1/apps/install-app", session,
		map[string]any{"url": rigCalendar, "permissions": []string{"read", "write", "import"}})
	data, _ := out["data"].(map[string]any)
	calendar, _ := data["id"].(string)
	if status != 200 || calendar == "" {
		t.Fatalf("install-app: %d %v", status, out)
	}
	status, out = r.json(t, "POST", "/api/v1/apps/issue-app-code", session,
		map[string]any{"id": calendar, "codeChallenge": rigChallenge, "origin": rigCalendar})
	data, _ = out["data"].(map[string]any)
	code, _ := data["code"].(string)
	if status != 200 || code == "" {
		t.Fatalf("issue-app-code: %d %v", status, out)
	}
	status, out = r.token(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {calendar}, "code": {code},
		"redirect_uri": {rigCalendar}, "code_verifier": {rigVerifier}, "resource": {rigAppURL + "/mcp"}})
	calendarToken, _ := out["access_token"].(string)
	if status != 200 || calendarToken == "" {
		t.Fatalf("token: %d %v", status, out)
	}
	if status, out := r.json(t, "GET", "/api/v1/account/get-account-list", calendarToken, nil); status != 200 {
		t.Fatalf("switch on: %d %v", status, out)
	}

	r.auth.SetUserInstall(false)
	status, out = r.json(t, "GET", "/api/v1/account/get-account-list", calendarToken, nil)
	wantFrozen401(t, "inert app token", status, out)
	if status, out := r.json(t, "GET", "/api/v1/account/get-account-list", notesToken, nil); status != 200 {
		t.Errorf("global app token: %d %v", status, out)
	}
	preflight := func(origin string) string {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/account/get-account-list", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec.Header().Get("Access-Control-Allow-Origin")
	}
	if got := preflight(rigCalendar); got != "" {
		t.Errorf("inert app origin: Allow-Origin=%q", got)
	}
	if got := preflight(rigNotes); got != rigNotes {
		t.Errorf("global app origin: Allow-Origin=%q", got)
	}

	r.auth.SetUserInstall(true)
	if status, out := r.json(t, "GET", "/api/v1/account/get-account-list", calendarToken, nil); status != 200 {
		t.Errorf("back on: %d %v", status, out)
	}
}

// An app installed by a private http address while ECONUMO_APPS_ALLOW_HTTP was
// on: turning the switch off makes its token get the frozen 401 and its origin
// no CORS answer; turning it back on restores both.
func TestAllowHTTPOff_LocalAppTokenAndOriginRefused(t *testing.T) {
	const local = "http://192.168.1.5:8206"
	r := newAppRig(t, dbtest.New(t))
	r.auth.SetAppsAllowHTTP(true)
	r.register(t, "local@example.test", "local-password-1")
	session := r.login(t, "local@example.test", "local-password-1")
	notesToken := r.writeToken(t, session)

	status, out := r.json(t, "POST", "/api/v1/apps/install-app", session,
		map[string]any{"url": local, "permissions": []string{"read", "write", "import"}})
	data, _ := out["data"].(map[string]any)
	app, _ := data["id"].(string)
	if status != 200 || app == "" {
		t.Fatalf("install-app: %d %v", status, out)
	}
	status, out = r.json(t, "POST", "/api/v1/apps/issue-app-code", session,
		map[string]any{"id": app, "codeChallenge": rigChallenge, "origin": local})
	data, _ = out["data"].(map[string]any)
	code, _ := data["code"].(string)
	if status != 200 || code == "" {
		t.Fatalf("issue-app-code: %d %v", status, out)
	}
	status, out = r.token(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {app}, "code": {code},
		"redirect_uri": {local}, "code_verifier": {rigVerifier}, "resource": {rigAppURL + "/mcp"}})
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		t.Fatalf("token: %d %v", status, out)
	}
	call := func(origin string) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/account/get-account-list", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	preflight := func(origin string) string {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/account/get-account-list", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec.Header().Get("Access-Control-Allow-Origin")
	}
	if status, out := r.json(t, "GET", "/api/v1/account/get-account-list", token, nil); status != 200 {
		t.Fatalf("switch on: %d %v", status, out)
	}
	// The CORS set is read once per minute (the switch is a boot setting), so
	// it is first consulted with the switch off.
	if origins, err := r.auth.AppOrigins(t.Context()); err != nil || !slices.Contains(origins, local) {
		t.Fatalf("switch on: origins %v %v", origins, err)
	}

	r.auth.SetAppsAllowHTTP(false)
	status, out = call(local)
	wantFrozen401(t, "local app token", status, out)
	if got := preflight(local); got != "" {
		t.Errorf("local app origin: Allow-Origin=%q", got)
	}
	if status, out := r.json(t, "GET", "/api/v1/account/get-account-list", notesToken, nil); status != 200 {
		t.Errorf("global app token: %d %v", status, out)
	}

	r.auth.SetAppsAllowHTTP(true)
	if status, out := call(local); status != 200 {
		t.Errorf("back on: %d %v", status, out)
	}
}

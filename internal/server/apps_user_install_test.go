package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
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

	status, out := r.json(t, "POST", "/api/v1/authserver/install-app", session,
		map[string]any{"url": rigCalendar, "access": "write", "notifications": false})
	data, _ := out["data"].(map[string]any)
	calendar, _ := data["id"].(string)
	if status != 200 || calendar == "" {
		t.Fatalf("install-app: %d %v", status, out)
	}
	status, out = r.json(t, "POST", "/api/v1/authserver/issue-app-code", session,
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

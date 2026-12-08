package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
)

func TestAppCORS_EmbeddableAppOriginAllowed(t *testing.T) {
	r := newAppRig(t, dbtest.New(t))
	preflight := func(origin string) http.Header {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/account/get-account-list", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: preflight status=%d", origin, rec.Code)
		}
		return rec.Header()
	}
	hdr := preflight(rigNotes)
	if got := hdr.Get("Access-Control-Allow-Origin"); got != rigNotes {
		t.Fatalf("app origin: Allow-Origin=%q want %q", got, rigNotes)
	}
	if got := hdr.Values("Vary"); !slices.Contains(got, "Origin") {
		t.Fatalf("app origin: Vary=%q want Origin among them", got)
	}
	if got := hdr.Get("Access-Control-Allow-Methods"); got != "OPTIONS, POST, GET" {
		t.Fatalf("app origin: Allow-Methods=%q", got)
	}
	if got := preflight("https://evil.example.test").Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("non-app origin: Allow-Origin=%q want empty", got)
	}
}

// The origin set reloads at most once a minute, but the process that installs
// or uninstalls an app answers the change on the very next request.
func TestAppCORS_InstallAndUninstallApplyAtOnce(t *testing.T) {
	r := newAppRig(t, dbtest.New(t))
	r.register(t, "cors@example.test", "cors-password-1")
	session := r.login(t, "cors@example.test", "cors-password-1")
	preflight := func(origin string) string {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/account/get-account-list", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec.Header().Get("Access-Control-Allow-Origin")
	}
	if got := preflight(rigCalendar); got != "" {
		t.Fatalf("before install: Allow-Origin=%q", got)
	}

	status, out := r.json(t, "POST", "/api/v1/authserver/install-app", session,
		map[string]any{"url": rigCalendar, "access": "write", "notifications": false})
	data, _ := out["data"].(map[string]any)
	calendar, _ := data["id"].(string)
	if status != 200 || calendar == "" {
		t.Fatalf("install-app: %d %v", status, out)
	}
	if got := preflight(rigCalendar); got != rigCalendar {
		t.Fatalf("right after install: Allow-Origin=%q want %q", got, rigCalendar)
	}

	if status, out := r.json(t, "POST", "/api/v1/authserver/uninstall-app", session, map[string]any{"id": calendar}); status != 200 {
		t.Fatalf("uninstall-app: %d %v", status, out)
	}
	if got := preflight(rigCalendar); got != "" {
		t.Fatalf("right after uninstall: Allow-Origin=%q", got)
	}
	if got := preflight(rigNotes); got != rigNotes {
		t.Fatalf("global app origin: Allow-Origin=%q", got)
	}
}

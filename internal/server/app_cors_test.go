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

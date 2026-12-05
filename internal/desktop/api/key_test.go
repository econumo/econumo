package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireDesktopKey(t *testing.T) {
	const key = "per-launch-key"
	cases := []struct {
		name       string
		configured string
		header     *string
		wantNext   bool
	}{
		{name: "right key", configured: key, header: ptr(key), wantNext: true},
		{name: "missing header", configured: key, header: nil},
		{name: "wrong key", configured: key, header: ptr("other-key")},
		{name: "empty header", configured: key, header: ptr("")},
		{name: "empty configured key, missing header", configured: "", header: nil},
		{name: "empty configured key, empty header", configured: "", header: ptr("")},
		{name: "empty configured key, some header", configured: "", header: ptr(key)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				called = true
				w.WriteHeader(http.StatusNoContent)
			})
			req := httptest.NewRequest(http.MethodGet, "/api/v1/desktop/get-profile-list", nil)
			if tc.header != nil {
				req.Header.Set(DesktopKeyHeader, *tc.header)
			}
			rec := httptest.NewRecorder()
			requireDesktopKey(tc.configured)(next).ServeHTTP(rec, req)

			if called != tc.wantNext {
				t.Fatalf("next called = %v, want %v", called, tc.wantNext)
			}
			if tc.wantNext {
				return
			}
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			var body struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body %q: %v", rec.Body.String(), err)
			}
			if body.Success || body.Message != "Invalid access token" {
				t.Fatalf("body = %s, want the frozen 401 \"Invalid access token\"", rec.Body.String())
			}
		})
	}
}

func ptr(s string) *string { return &s }

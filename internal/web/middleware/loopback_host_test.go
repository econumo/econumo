package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoopbackHost(t *testing.T) {
	h := LoopbackHost("47000")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	cases := map[string]int{
		"127.0.0.1:47000": http.StatusOK,
		"localhost:47000": http.StatusOK,
		"127.0.0.1:47001": http.StatusMisdirectedRequest,
		"evil.test:47000": http.StatusMisdirectedRequest,
		"":                http.StatusMisdirectedRequest,
	}
	for host, want := range cases {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Host %q: status %d, want %d", host, rec.Code, want)
		}
		if want != http.StatusOK && rec.Body.Len() != 0 {
			t.Errorf("Host %q: body not empty", host)
		}
	}
}

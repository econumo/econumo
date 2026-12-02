package api

import (
	"crypto/subtle"
	"net/http"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/web/httpx"
)

const DesktopKeyHeader = "X-Econumo-Desktop-Key"

// requireDesktopKey admits only the window cmd/desktop opened with this
// launch's key. Any other local program reaching the loopback port gets the
// same 401 as a bad bearer before its body is decoded or its bearer checked.
func requireDesktopKey(key string) func(http.Handler) http.Handler {
	want := []byte(key)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got := []byte(r.Header.Get(DesktopKeyHeader))
			// ConstantTimeCompare treats two empty slices as equal, so an unset
			// key would otherwise admit a request without the header.
			if len(want) == 0 || subtle.ConstantTimeCompare(got, want) != 1 {
				httpx.WriteError(r.Context(), w, errs.NewUnauthorized("Invalid access token"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

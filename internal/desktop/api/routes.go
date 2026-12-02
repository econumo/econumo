package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/web/middleware"
	"github.com/econumo/econumo/internal/web/router"
)

// RegisterAPI mounts the desktop routes. internal/server composes it only in
// desktop mode, so on a server the whole /api/v1/desktop/ prefix is absent.
// The key check wraps the auth middleware: without the key nothing is
// authenticated or decoded.
func RegisterAPI(h *Handlers, authn middleware.TokenAuthenticator, key string) router.RegisterAPI {
	return func(mux *http.ServeMux) {
		keyed := requireDesktopKey(key)
		authMw := middleware.Auth(authn)
		public := func(fn http.HandlerFunc) http.Handler { return keyed(fn) }
		auth := func(fn http.HandlerFunc) http.Handler { return keyed(authMw(fn)) }

		mux.Handle("GET /api/v1/desktop/get-profile-list", public(h.GetProfileList))
		mux.Handle("POST /api/v1/desktop/open-profile", public(h.OpenProfile))
		mux.Handle("POST /api/v1/desktop/create-profile", public(h.CreateProfile))
		mux.Handle("POST /api/v1/desktop/set-password", auth(h.SetPassword))
		mux.Handle("POST /api/v1/desktop/remove-password", auth(h.RemovePassword))
	}
}

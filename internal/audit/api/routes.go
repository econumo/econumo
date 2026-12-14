package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
	"github.com/econumo/econumo/internal/web/router"
)

func RegisterAPI(h *Handlers, authn middleware.TokenAuthenticator) router.RegisterAPI {
	return func(mux *http.ServeMux) {
		authMw := middleware.Auth(authn)
		auth := func(fn http.HandlerFunc) http.Handler { return authMw(fn) }
		coded := func(fn http.HandlerFunc) http.HandlerFunc { return httpx.WithMessageCode(fn).ServeHTTP }

		mux.Handle("GET /api/v1/audit/get-audit-event-list", auth(coded(h.GetAuditEventList)))
	}
}

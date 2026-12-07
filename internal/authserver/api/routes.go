package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/web/middleware"
	"github.com/econumo/econumo/internal/web/router"
)

func RegisterAPI(h *Handlers, authn middleware.TokenAuthenticator) router.RegisterAPI {
	return func(mux *http.ServeMux) {
		authMw := middleware.Auth(authn)
		auth := func(fn http.HandlerFunc) http.Handler { return authMw(fn) }

		mux.Handle("GET /api/v1/authserver/get-authorization-request", auth(h.GetAuthorizationRequest))
		mux.Handle("POST /api/v1/authserver/approve-authorization", auth(h.ApproveAuthorization))
		mux.Handle("POST /api/v1/authserver/decline-authorization", auth(h.DeclineAuthorization))
		mux.Handle("GET /api/v1/authserver/get-connected-app-list", auth(h.GetConnectedAppList))
		mux.Handle("POST /api/v1/authserver/revoke-connected-app", auth(h.RevokeConnectedApp))
		mux.Handle("GET /api/v1/authserver/get-app-list", auth(h.GetAppList))
		mux.Handle("POST /api/v1/authserver/preview-app", auth(h.PreviewApp))
		mux.Handle("POST /api/v1/authserver/install-app", auth(h.InstallApp))
		mux.Handle("POST /api/v1/authserver/update-app", auth(h.UpdateApp))
		mux.Handle("POST /api/v1/authserver/uninstall-app", auth(h.UninstallApp))
		mux.Handle("POST /api/v1/authserver/approve-app", auth(h.ApproveApp))
		mux.Handle("POST /api/v1/authserver/set-app-order", auth(h.SetAppOrder))
		mux.Handle("POST /api/v1/authserver/issue-app-code", auth(h.IssueAppCode))
		mux.Handle("POST /api/v1/authserver/set-app-launcher", auth(h.SetAppLauncher))
	}
}

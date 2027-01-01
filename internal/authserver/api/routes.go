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

		mux.Handle("GET /api/v1/authserver/get-authorization-request", auth(h.GetAuthorizationRequest))
		mux.Handle("POST /api/v1/authserver/approve-authorization", auth(h.ApproveAuthorization))
		mux.Handle("POST /api/v1/authserver/decline-authorization", auth(h.DeclineAuthorization))
		mux.Handle("GET /api/v1/authserver/get-connected-app-list", auth(h.GetConnectedAppList))
		mux.Handle("POST /api/v1/authserver/revoke-connected-app", auth(h.RevokeConnectedApp))
		mux.Handle("GET /api/v1/apps/get-app-list", auth(coded(h.GetAppList)))
		mux.Handle("POST /api/v1/apps/preview-app", auth(coded(h.PreviewApp)))
		mux.Handle("POST /api/v1/apps/install-app", auth(coded(h.InstallApp)))
		mux.Handle("POST /api/v1/apps/update-app", auth(coded(h.UpdateApp)))
		mux.Handle("POST /api/v1/apps/uninstall-app", auth(coded(h.UninstallApp)))
		mux.Handle("POST /api/v1/apps/approve-app", auth(coded(h.ApproveApp)))
		mux.Handle("POST /api/v1/apps/set-app-order", auth(coded(h.SetAppOrder)))
		mux.Handle("POST /api/v1/apps/move-app", auth(coded(h.MoveApp)))
		mux.Handle("POST /api/v1/apps/set-app-notifications", auth(coded(h.SetAppNotifications)))
		mux.Handle("POST /api/v1/apps/set-app-permissions", auth(coded(h.SetAppPermissions)))
		mux.Handle("POST /api/v1/apps/issue-app-code", auth(coded(h.IssueAppCode)))
		mux.Handle("POST /api/v1/apps/set-app-launcher", auth(h.SetAppLauncher))
		mux.Handle("POST /api/v1/apps/ask-ai", auth(coded(h.AskAI)))
		mux.Handle("POST /api/v1/apps/make-ai-decision", auth(coded(h.MakeAIDecision)))
	}
}

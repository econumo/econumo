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
		// An app tells the user's refusal apart from a validation error by the
		// additive messageCode, as on the other apps routes.
		coded := func(fn http.HandlerFunc) http.HandlerFunc { return httpx.WithMessageCode(fn).ServeHTTP }

		mux.Handle("GET /api/v1/notification/get-settings", auth(h.GetSettings))
		mux.Handle("POST /api/v1/notification/update-settings", auth(h.UpdateSettings))
		mux.Handle("POST /api/v1/notification/update-reminder", auth(h.UpdateReminder))
		mux.Handle("POST /api/v1/notification/start-channel-link", auth(h.StartChannelLink))
		mux.Handle("POST /api/v1/notification/confirm-channel-link", auth(h.ConfirmChannelLink))
		mux.Handle("POST /api/v1/notification/cancel-channel-link", auth(h.CancelChannelLink))
		mux.Handle("POST /api/v1/notification/disconnect-channel", auth(h.DisconnectChannel))
		mux.Handle("POST /api/v1/notification/add-channel-device", auth(h.AddChannelDevice))
		mux.Handle("POST /api/v1/notification/remove-channel-device", auth(h.RemoveChannelDevice))
		mux.Handle("POST /api/v1/notification/send-test-notification", auth(h.SendTestNotification))
		mux.Handle("GET /api/v1/notification/get-notification-list", auth(h.GetNotificationList))
		mux.Handle("POST /api/v1/notification/dismiss-notification", auth(h.DismissNotification))
		mux.Handle("POST /api/v1/apps/send-app-notification", auth(coded(h.SendAppNotification)))
		mux.Handle("POST /api/v1/apps/clear-app-notification", auth(coded(h.ClearAppNotification)))
		mux.Handle("GET /api/v1/apps/get-app-notification-list", auth(h.GetAppNotificationList))
	}
}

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

		mux.Handle("GET /api/v1/notification/get-settings", auth(h.GetSettings))
		mux.Handle("POST /api/v1/notification/update-settings", auth(h.UpdateSettings))
		mux.Handle("POST /api/v1/notification/create-telegram-link", auth(h.CreateTelegramLink))
		mux.Handle("POST /api/v1/notification/confirm-telegram-link", auth(h.ConfirmTelegramLink))
		mux.Handle("POST /api/v1/notification/cancel-telegram-link", auth(h.CancelTelegramLink))
		mux.Handle("POST /api/v1/notification/disconnect-telegram", auth(h.DisconnectTelegram))
		mux.Handle("GET /api/v1/notification/get-notification-list", auth(h.GetNotificationList))
		mux.Handle("POST /api/v1/notification/dismiss-notification", auth(h.DismissNotification))
	}
}

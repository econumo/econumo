package api

import (
	"context"
	"net/http"

	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

// SendAppNotification handles POST /api/v1/apps/send-app-notification.
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Send an app notification
// @Description Called by an embedded app with its own app token (never a session or any other token) to show the user a notification under the app's id for it. A repeat of an id replaces the text, path and expiry of a notification the user has not dismissed and delivers nothing again; a dismissed one stays dismissed. expiresAt ("YYYY-MM-DD HH:MM:SS" UTC) defaults to 7 days ahead and may be at most 30. The answer is the same whether the notification was stored, updated, kept dismissed or dropped by the user's settings. Every request that reaches the route with a live app token counts against 20 per minute per user and app, malformed ones included (one refused with 401 does not). Refused with authserver.app_notifications_not_approved when the app's current approval does not grant notifications; a token whose approval is no longer current gets 401.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.SendAppNotificationRequest true "The app's id for the notification, its text, an optional app path and expiry"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppEmptyResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/send-app-notification [post]
func (h *Handlers) SendAppNotification(w http.ResponseWriter, r *http.Request) {
	h.chargedAppCall(w, r, appnotification.RateScopeAppNotifySend, func() {
		endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.SendAppNotificationRequest) (model.AppEmptyResult, error) {
			clientID, _ := middleware.ClientIDFromCtx(ctx)
			tokenID, _ := middleware.TokenIDFromCtx(ctx)
			return h.svc.SendAppNotification(ctx, userID, clientID, tokenID, req)
		})
	})
}

// ClearAppNotification handles POST /api/v1/apps/clear-app-notification.
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Clear an app notification
// @Description Called by an embedded app with its own app token to remove its notification under the id, dismissed or not; the same answer when there is none. A message already delivered is not recalled. Every request that reaches the route with a live app token counts against 120 per minute per user and app. Refused with authserver.app_notifications_not_approved when the app's current approval does not grant notifications; a token whose approval is no longer current gets 401.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.ClearAppNotificationRequest true "The app's id for the notification"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppEmptyResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/clear-app-notification [post]
func (h *Handlers) ClearAppNotification(w http.ResponseWriter, r *http.Request) {
	h.chargedAppCall(w, r, appnotification.RateScopeAppNotifyClear, func() {
		endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.ClearAppNotificationRequest) (model.AppEmptyResult, error) {
			clientID, _ := middleware.ClientIDFromCtx(ctx)
			tokenID, _ := middleware.TokenIDFromCtx(ctx)
			return h.svc.ClearAppNotification(ctx, userID, clientID, tokenID, req)
		})
	})
}

// GetAppNotificationList handles GET /api/v1/apps/get-app-notification-list.
//
// @Summary     List app notifications
// @Description Returns the caller's active, unexpired notifications from embedded apps that may notify and whose Send switch is on (none while the caller's Inbox switch is off), newest first. items carry the notification's id, the app's id, its text, its app path ("" when none) and its expiry ("YYYY-MM-DD HH:MM:SS" UTC); apps holds the name, logo and icon of each app with an item. Only a live session may read it; any other token gets 401.
// @Tags        Apps
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetAppNotificationListResult}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/get-app-notification-list [get]
func (h *Handlers) GetAppNotificationList(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, func(ctx context.Context, userID vo.Id) (*model.GetAppNotificationListResult, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.ListAppNotifications(ctx, userID, tokenID)
	})
}

// chargedAppCall charges the (user, app) budget once before the body is read,
// so malformed and invalid requests count like every other. A caller that is
// not an app is refused and charged nothing. A principal with a client id
// is an embedded app here because the auth middleware admits no other
// client-bound token on these two paths.
func (h *Handlers) chargedAppCall(w http.ResponseWriter, r *http.Request, scope string, call func()) {
	userID, okUser := middleware.UserIDFromCtx(r.Context())
	clientID, okClient := middleware.ClientIDFromCtx(r.Context())
	if !okUser || !okClient {
		httpx.WriteError(r.Context(), w, errs.NewUnauthorized("Invalid access token"))
		return
	}
	if err := h.svc.ChargeAppNotify(scope, userID, clientID); err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	call()
}

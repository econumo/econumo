package api

import (
	"context"
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/middleware"
)

// GetNotificationList handles GET /api/v1/notification/get-notification-list (auth).
//
// @Summary     List notifications
// @Description Returns the caller's active low balance warnings (none while their Inbox switch is off), ordered by payment date, then account name, then id. Amounts are decimal strings in the warned account's currency. nameKind is payment or transfer; name is the payee, else category, else description of a payment (empty when it has none), the recipient account of a transfer, or null for a transfer to an account the caller cannot see. A warning whose payment no longer takes money from an account the caller can write to (owner, or an accepted admin/user share) is left out. reminder is today's daily reminder, {id, date (the caller's local day), expiresAt (UTC datetime, the earliest of the stored end, today's range end and local midnight)}, or null when there is none still due, the Inbox switch is off or it has ended; it is never one of the items.
// @Tags        Notification
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetNotificationListResult}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/get-notification-list [get]
func (h *Handlers) GetNotificationList(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, h.svc.List)
}

// DismissNotification handles POST /api/v1/notification/dismiss-notification (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Dismiss a notification
// @Description Hides one of the caller's warnings, today's daily reminder or an app's notification for good; it is never shown or sent again. Dismissing an already dismissed one succeeds. An app's notification can be dismissed only with a live session; any other token gets 401.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.DismissNotificationRequest true "Dismiss notification request"
// @Success     200     {object} apidoc.JsonResponseOk
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/dismiss-notification [post]
func (h *Handlers) DismissNotification(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.DismissNotificationRequest) (*struct{}, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.Dismiss(ctx, userID, tokenID, req)
	})
}

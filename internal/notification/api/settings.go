package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
)

var _ = apidoc.JsonResponseError{}
var _ = model.NotificationSettings{}

// GetSettings handles GET /api/v1/notification/get-settings (auth).
//
// @Summary     Get notification settings
// @Description Returns the caller's notification settings (range: the whole hours [from, to) in the caller's timezone in which notifications are shown and sent; lowBalance: the low balance warning switch; inbox: whether warnings are listed in the Inbox) and the state of their Telegram connection (available is whether connecting works right now: a bot token is configured, the bot is known and no other consumer holds its updates; a stored link is reported either way).
// @Tags        Notification
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.NotificationSettings}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/get-settings [get]
func (h *Handlers) GetSettings(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, h.svc.GetSettings)
}

// UpdateSettings handles POST /api/v1/notification/update-settings (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Update notification settings
// @Description Sets the notification range (whole hours in the caller's timezone: from 5-22, to 6-23, from before to), the low balance warning switch and the Inbox switch, all together; returns the refreshed settings.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateNotificationSettingsRequest true "Update notification settings request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.NotificationSettings}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/update-settings [post]
func (h *Handlers) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UpdateSettings)
}

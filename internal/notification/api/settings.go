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
// @Description Returns the caller's low balance warning settings and the state of their Telegram connection (available is whether connecting works right now: a bot token is configured, the bot is known and no other consumer holds its updates; a stored link is reported either way).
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
// @Description Turns the low balance warning on or off and sets its look-ahead (1-14 days) and the hour notifications may start (5-21, in the caller's timezone); returns the refreshed settings.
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

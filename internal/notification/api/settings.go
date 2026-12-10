package api

import (
	"context"
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/middleware"
)

var _ = apidoc.JsonResponseError{}
var _ = model.NotificationSettings{}

// GetSettings handles GET /api/v1/notification/get-settings (auth).
//
// @Summary     Get notification settings
// @Description Returns the caller's notification settings (range: the whole hours [from, to) in the caller's timezone in which notifications are shown and sent; lowBalance: the low balance warning switch; reminder: {enabled, hour, paused}, the daily reminder sent at or after hour (within the range) on a day the caller added no transaction, paused being "" or why it cannot fire now: "readonly" without full access, "noAccount" without an account the caller can write to) and channels, a list whose entries all carry provider and kind ("toggle", "link" or "device") plus the provider's own fields. The Inbox comes first: {provider: "inbox", kind: "toggle", toggleable, enabled}, enabled being whether warnings are listed in the Inbox. Then web push, then the link channels; each external channel is listed when the installation offers it or the caller still has a stored destination of it (listed so it can be removed), others are omitted; web push is never listed by the desktop app. webpush: {provider, kind: "device", available, publicKey, devices: [{id, label, connectedAt, state, thisSession}]}; available is whether the server offers push, publicKey its VAPID public key (base64url, empty unless available), state one of active, signedOut (its session ended), expired (the push service dropped it) or repair (subscribe again), thisSession whether the device is bound to the session making this request. telegram: {provider, kind: "link", available, checking, connected, reconnectNeeded, displayName, connectedAt, pending: {id, displayName, expiresAt} or null}; available is whether connecting works right now (the bot is known and no other consumer holds its updates), checking is true while that is not settled yet.
// @Tags        Notification
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.NotificationSettings}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/get-settings [get]
func (h *Handlers) GetSettings(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, func(ctx context.Context, userID vo.Id) (*model.NotificationSettings, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.GetSettings(ctx, userID, tokenID)
	})
}

// UpdateSettings handles POST /api/v1/notification/update-settings (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Update notification settings
// @Description Sets the notification range (whole hours in the caller's timezone: from 5-22, to 6-23, from before to), the low balance warning switch and the Inbox switch (inbox), all together; returns the refreshed settings. The daily reminder setting is kept; its hour is moved into the new range when it falls outside.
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
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.UpdateNotificationSettingsRequest) (*model.NotificationSettings, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.UpdateSettings(ctx, userID, tokenID, req)
	})
}

// UpdateReminder handles POST /api/v1/notification/update-reminder (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Update the daily reminder
// @Description Sets the daily reminder switch (reminder) and the hour it is sent at or after (reminderHour, 5-22), each only when given; the hour is moved into the notification range [from, to-1]. Today's reminder ends at once when the new setting no longer makes it due. Returns the refreshed settings.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateReminderRequest true "Update reminder request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.NotificationSettings}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/update-reminder [post]
func (h *Handlers) UpdateReminder(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.UpdateReminderRequest) (*model.NotificationSettings, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.UpdateReminder(ctx, userID, tokenID, req)
	})
}

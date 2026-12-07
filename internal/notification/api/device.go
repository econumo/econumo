package api

import (
	"context"
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/middleware"
)

// AddChannelDevice handles POST /api/v1/notification/add-channel-device (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Add a push device
// @Description Enrolls the browser's push subscription (provider "webpush") as a device of the session making the request; session tokens only (notification.device_session_required otherwise), and only while the server offers push (notification.push_unavailable). A malformed or non-push-service endpoint, keys that do not decode, or a label outside 1-64 characters are field errors. Otherwise the answer is 200 with result: "keyChanged" (publicKey is not the server's current key; nothing written), "taken" (the endpoint belongs to another account; nothing written), "replacedGone" (replaces names none of the caller's devices and the caller holds no device of this endpoint; nothing written) or "ok" with the device. The add is idempotent by endpoint: the same subscription again answers ok with the device it made (the same id when the session and keys are unchanged). A new device removes the replaced one, and the least recently connected beyond ten.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.AddChannelDeviceRequest true "Add channel device request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AddChannelDeviceResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/add-channel-device [post]
func (h *Handlers) AddChannelDevice(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.AddChannelDeviceRequest) (*model.AddChannelDeviceResult, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.AddChannelDevice(ctx, userID, tokenID, req)
	})
}

// RemoveChannelDevice handles POST /api/v1/notification/remove-channel-device (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Remove a push device
// @Description Removes one of the caller's push devices (provider "webpush") and skips its unsent messages. An id that names none of the caller's devices changes nothing and still succeeds. Works with any full-scope token, whether or not the server offers push.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.RemoveChannelDeviceRequest true "Remove channel device request"
// @Success     200     {object} apidoc.JsonResponseOk
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/remove-channel-device [post]
func (h *Handlers) RemoveChannelDevice(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.RemoveChannelDevice)
}

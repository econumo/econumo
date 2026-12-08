package api

import (
	"context"
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/middleware"
)

// StartChannelLink handles POST /api/v1/notification/start-channel-link (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Start connecting a notification channel
// @Description Starts connecting the given provider (one of the link channels get-settings lists) for the caller and returns what the user opens to continue (telegram: a t.me deep link), valid for 10 minutes; a new start replaces the previous one. An unknown provider, or the Inbox, is refused with notification.channel_unsupported. Session tokens only.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.StartChannelLinkRequest true "Start channel link request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.StartChannelLinkResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/start-channel-link [post]
func (h *Handlers) StartChannelLink(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.StartChannelLinkRequest) (*model.StartChannelLinkResult, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.StartChannelLink(ctx, userID, tokenID, req)
	})
}

// ConfirmChannelLink handles POST /api/v1/notification/confirm-channel-link (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Confirm a notification channel link
// @Description Connects the destination of the caller's pending verification for the provider once the code it delivered matches; five wrong codes drop the verification. Session tokens only.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.ConfirmChannelLinkRequest true "Confirm channel link request"
// @Success     200     {object} apidoc.JsonResponseOk
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/confirm-channel-link [post]
func (h *Handlers) ConfirmChannelLink(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.ConfirmChannelLinkRequest) (*struct{}, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.ConfirmChannelLink(ctx, userID, tokenID, req)
	})
}

// CancelChannelLink handles POST /api/v1/notification/cancel-channel-link (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Cancel a notification channel link
// @Description Drops the caller's pending verification for the provider when it is still the given one; anything else is left as is.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.CancelChannelLinkRequest true "Cancel channel link request"
// @Success     200     {object} apidoc.JsonResponseOk
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/cancel-channel-link [post]
func (h *Handlers) CancelChannelLink(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.CancelChannelLink)
}

// DisconnectChannel handles POST /api/v1/notification/disconnect-channel (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Disconnect a notification channel
// @Description Removes the caller's destinations of the provider (webpush: every push device of the caller) and skips their unsent messages. Works even when the installation no longer offers the provider, so a link can always be revoked.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.DisconnectChannelRequest true "Disconnect channel request"
// @Success     200     {object} apidoc.JsonResponseOk
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/disconnect-channel [post]
func (h *Handlers) DisconnectChannel(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.DisconnectChannel)
}

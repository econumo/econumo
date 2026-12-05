package api

import (
	"context"
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/middleware"
)

// CreateTelegramLink handles POST /api/v1/notification/create-telegram-link (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Create a Telegram link
// @Description Returns a t.me deep link, valid for 10 minutes, that starts connecting the caller's Telegram chat; a new link replaces the previous one. Session tokens only.
// @Tags        Notification
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.CreateTelegramLinkResult}
// @Failure     400 {object} apidoc.JsonResponseError
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/create-telegram-link [post]
func (h *Handlers) CreateTelegramLink(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, func(ctx context.Context, userID vo.Id) (*model.CreateTelegramLinkResult, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.CreateTelegramLink(ctx, userID, tokenID)
	})
}

// ConfirmTelegramLink handles POST /api/v1/notification/confirm-telegram-link (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Confirm a Telegram link
// @Description Connects the chat of the caller's pending pairing once the code the bot sent matches; five wrong codes drop the pairing. Session tokens only.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.ConfirmTelegramLinkRequest true "Confirm Telegram link request"
// @Success     200     {object} apidoc.JsonResponseOk
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/confirm-telegram-link [post]
func (h *Handlers) ConfirmTelegramLink(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.ConfirmTelegramLinkRequest) (*struct{}, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.svc.ConfirmTelegramLink(ctx, userID, tokenID, req)
	})
}

// CancelTelegramLink handles POST /api/v1/notification/cancel-telegram-link (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Cancel a Telegram link
// @Description Drops the caller's pending pairing when it is still the given one; anything else is left as is.
// @Tags        Notification
// @Accept      json
// @Produce     json
// @Param       request body     model.CancelTelegramLinkRequest true "Cancel Telegram link request"
// @Success     200     {object} apidoc.JsonResponseOk
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/cancel-telegram-link [post]
func (h *Handlers) CancelTelegramLink(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.CancelTelegramLink)
}

// DisconnectTelegram handles POST /api/v1/notification/disconnect-telegram (auth).
// It documents no 402: the route is on the read-only allowlist.
//
// @Summary     Disconnect Telegram
// @Description Removes the caller's Telegram link and skips its unsent messages. Works without a bot token, so a link can always be revoked.
// @Tags        Notification
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/notification/disconnect-telegram [post]
func (h *Handlers) DisconnectTelegram(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, h.svc.DisconnectTelegram)
}

// Package api is the desktop feature's HTTP edge.
package api

import (
	"context"
	"net/http"

	"github.com/econumo/econumo/internal/desktop"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

// _ keeps the apidoc import alias visible to swag's annotation parser.
var _ = apidoc.JsonResponseError{}

type Handlers struct {
	profiles desktop.Profiles
}

func NewHandlers(profiles desktop.Profiles) *Handlers {
	return &Handlers{profiles: profiles}
}

// GetProfileList handles GET /api/v1/desktop/get-profile-list (desktop key).
//
// @Summary     List desktop profiles
// @Description Desktop mode only. Lists the active users for the profile screen: id, name, avatar and whether a password is set. Never carries an email.
// @Tags        Desktop
// @Produce     json
// @Param       X-Econumo-Desktop-Key header   string true "Per-launch desktop key"
// @Success     200                   {object} apidoc.JsonResponseOk{data=model.GetProfileListResult}
// @Failure     401                   {object} apidoc.JsonResponseUnauthorized
// @Failure     500                   {object} apidoc.JsonResponseException
// @Router      /api/v1/desktop/get-profile-list [get]
func (h *Handlers) GetProfileList(w http.ResponseWriter, r *http.Request) {
	res, err := h.profiles.ListProfiles(r.Context())
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

// OpenProfile handles POST /api/v1/desktop/open-profile (desktop key).
//
// @Summary     Open a desktop profile
// @Description Desktop mode only. Signs in to a profile by id; a profile with a password requires it, checked like login. Returns an opaque access token plus the current user.
// @Tags        Desktop
// @Accept      json
// @Produce     json
// @Param       X-Econumo-Desktop-Key header   string                   true "Per-launch desktop key"
// @Param       request               body     model.OpenProfileRequest true "Open profile request"
// @Success     200                   {object} model.LoginResult "Raw {token,user} body, NOT wrapped in the standard envelope (login's shape)."
// @Failure     400                   {object} apidoc.JsonResponseError
// @Failure     401                   {object} apidoc.JsonResponseUnauthorized
// @Failure     429                   {object} apidoc.JsonResponseError
// @Failure     500                   {object} apidoc.JsonResponseException
// @Router      /api/v1/desktop/open-profile [post]
func (h *Handlers) OpenProfile(w http.ResponseWriter, r *http.Request) {
	var req model.OpenProfileRequest
	if err := httpx.DecodeValidate(r, &req); err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	res, err := h.profiles.OpenProfile(r.Context(), req, r.Header.Get("User-Agent"))
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	writeSession(w, r, res)
}

// CreateProfile handles POST /api/v1/desktop/create-profile (desktop key).
//
// @Summary     Create a desktop profile
// @Description Desktop mode only. Creates a user (passwordless when password is empty) with registration's validation rules and signs it in. Returns an opaque access token plus the current user.
// @Tags        Desktop
// @Accept      json
// @Produce     json
// @Param       X-Econumo-Desktop-Key header   string                     true "Per-launch desktop key"
// @Param       request               body     model.CreateProfileRequest true "Create profile request"
// @Success     200                   {object} model.LoginResult "Raw {token,user} body, NOT wrapped in the standard envelope (login's shape)."
// @Failure     400                   {object} apidoc.JsonResponseError
// @Failure     401                   {object} apidoc.JsonResponseUnauthorized
// @Failure     500                   {object} apidoc.JsonResponseException
// @Router      /api/v1/desktop/create-profile [post]
func (h *Handlers) CreateProfile(w http.ResponseWriter, r *http.Request) {
	var req model.CreateProfileRequest
	if err := httpx.DecodeValidate(r, &req); err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	res, err := h.profiles.CreateProfile(r.Context(), req, r.Header.Get("User-Agent"))
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	writeSession(w, r, res)
}

// writeSession answers with login's frozen raw {token,user} shape, which the
// SPA's sign-in path reads off the top level.
func writeSession(w http.ResponseWriter, r *http.Request, res *model.LoginResult) {
	// These public routes have no auth middleware to put the user on the
	// operation log line.
	reqctx.AddLogAttr(r.Context(), "user_id", res.User.Id)
	httpx.Raw(w, res)
}

// SetPassword handles POST /api/v1/desktop/set-password (desktop key + auth).
//
// @Summary     Set a profile password
// @Description Desktop mode only. Gives a passwordless profile its first password; the user's other sessions are signed out. Returns an empty success envelope.
// @Tags        Desktop
// @Accept      json
// @Produce     json
// @Param       X-Econumo-Desktop-Key header   string                   true "Per-launch desktop key"
// @Param       request               body     model.SetPasswordRequest true "Set password request"
// @Success     200                   {object} apidoc.JsonResponseOk{data=model.SetPasswordResult}
// @Failure     400                   {object} apidoc.JsonResponseError
// @Failure     401                   {object} apidoc.JsonResponseUnauthorized
// @Failure     402                   {object} apidoc.JsonResponseError
// @Failure     500                   {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/desktop/set-password [post]
func (h *Handlers) SetPassword(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.SetPasswordRequest) (*model.SetPasswordResult, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.profiles.SetPassword(ctx, userID, tokenID, req)
	})
}

// RemovePassword handles POST /api/v1/desktop/remove-password (desktop key + auth).
//
// @Summary     Remove a profile password
// @Description Desktop mode only. Makes the profile passwordless after verifying its current password; the user's other sessions are signed out. Returns an empty success envelope.
// @Tags        Desktop
// @Accept      json
// @Produce     json
// @Param       X-Econumo-Desktop-Key header   string                      true "Per-launch desktop key"
// @Param       request               body     model.RemovePasswordRequest true "Remove password request"
// @Success     200                   {object} apidoc.JsonResponseOk{data=model.RemovePasswordResult}
// @Failure     400                   {object} apidoc.JsonResponseError
// @Failure     401                   {object} apidoc.JsonResponseUnauthorized
// @Failure     402                   {object} apidoc.JsonResponseError
// @Failure     500                   {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/desktop/remove-password [post]
func (h *Handlers) RemovePassword(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.RemovePasswordRequest) (*model.RemovePasswordResult, error) {
		tokenID, _ := middleware.TokenIDFromCtx(ctx)
		return h.profiles.RemovePassword(ctx, userID, tokenID, req)
	})
}

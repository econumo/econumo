package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
)

var _ = apidoc.JsonResponseUnauthorized{}
var _ = model.GetFolderListResult{}

// CreateFolder handles POST /api/v1/account/create-folder (auth).
//
// @Summary     Create a folder
// @Description Creates an account folder for the user (name unique among the user's folders).
// @Tags        Account
// @Accept      json
// @Produce     json
// @Param       request body     model.CreateFolderRequest true "Create folder request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.CreateFolderResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/account/create-folder [post]
func (h *Handlers) CreateFolder(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.CreateFolder)
}

// UpdateFolder handles POST /api/v1/account/update-folder (auth).
//
// @Summary     Update a folder
// @Description Renames a folder the user owns (name unique among the user's folders).
// @Tags        Account
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateFolderRequest true "Update folder request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UpdateFolderResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/account/update-folder [post]
func (h *Handlers) UpdateFolder(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UpdateFolder)
}

// HideFolder handles POST /api/v1/account/hide-folder (auth).
//
// @Summary     Hide a folder
// @Description Marks a folder (and its accounts) hidden. Requires ownership.
// @Tags        Account
// @Accept      json
// @Produce     json
// @Param       request body     model.HideFolderRequest true "Hide folder request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.HideFolderResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/account/hide-folder [post]
func (h *Handlers) HideFolder(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.HideFolder)
}

// ShowFolder handles POST /api/v1/account/show-folder (auth).
//
// @Summary     Show a folder
// @Description Clears a folder's hidden flag. Requires ownership.
// @Tags        Account
// @Accept      json
// @Produce     json
// @Param       request body     model.ShowFolderRequest true "Show folder request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.ShowFolderResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/account/show-folder [post]
func (h *Handlers) ShowFolder(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.ShowFolder)
}

// ReplaceFolder handles POST /api/v1/account/replace-folder (auth).
//
// @Summary     Replace a folder
// @Description Moves a folder's accounts and apps into another folder and deletes it. Requires ownership of both, which must differ.
// @Tags        Account
// @Accept      json
// @Produce     json
// @Param       request body     model.ReplaceFolderRequest true "Replace folder request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.ReplaceFolderResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/account/replace-folder [post]
func (h *Handlers) ReplaceFolder(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.ReplaceFolder)
}

// GetFolderList handles GET /api/v1/account/get-folder-list (auth).
//
// @Summary     Get the folder list
// @Description Returns the user's account folders ordered by position.
// @Tags        Account
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetFolderListResult}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/account/get-folder-list [get]
func (h *Handlers) GetFolderList(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, h.svc.GetFolderList)
}

// MoveFolder handles POST /api/v1/account/move-folder (auth).
//
// @Summary     Move a folder
// @Description Places one folder immediately after another (afterId null = first) and returns the full ordered list.
// @Tags        Account
// @Accept      json
// @Produce     json
// @Param       request body     model.MoveAccountFolderRequest true "Move folder request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.MoveAccountFolderResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/account/move-folder [post]
func (h *Handlers) MoveFolder(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.MoveFolder)
}

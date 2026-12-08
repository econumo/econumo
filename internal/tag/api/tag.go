package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
)

// _ keeps the apidoc/model import aliases visible to swag's annotation
// parser (this file's handler bodies no longer reference these types
// directly, since they delegate to method values).
var _ = apidoc.JsonResponseError{}
var _ = model.CreateTagResult{}

// CreateTag handles POST /api/v1/tag/create-tag (auth).
//
// @Summary     Create a tag
// @Description Creates a tag for the authenticated user. A repeated Idempotency-Key answers HTTP 409 with the created tag id as resourceId; the name must be unique among the user's tags.
// @Tags        Tag
// @Accept      json
// @Produce     json
// @Param       request body     model.CreateTagRequest true "Create tag request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.CreateTagResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/tag/create-tag [post]
func (h *Handlers) CreateTag(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.CreateTag)
}

// UpdateTag handles POST /api/v1/tag/update-tag (auth).
//
// @Summary     Update a tag
// @Description Updates a tag's name. Requires ownership; the new name must be unique among the user's tags.
// @Tags        Tag
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateTagRequest true "Update tag request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UpdateTagResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/tag/update-tag [post]
func (h *Handlers) UpdateTag(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UpdateTag)
}

// ArchiveTag handles POST /api/v1/tag/archive-tag (auth).
//
// @Summary     Archive a tag
// @Description Marks a tag archived. Requires ownership.
// @Tags        Tag
// @Accept      json
// @Produce     json
// @Param       request body     model.ArchiveTagRequest true "Archive tag request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.ArchiveTagResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/tag/archive-tag [post]
func (h *Handlers) ArchiveTag(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.ArchiveTag)
}

// UnarchiveTag handles POST /api/v1/tag/unarchive-tag (auth).
//
// @Summary     Unarchive a tag
// @Description Clears a tag's archived flag. Requires ownership.
// @Tags        Tag
// @Accept      json
// @Produce     json
// @Param       request body     model.UnarchiveTagRequest true "Unarchive tag request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UnarchiveTagResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/tag/unarchive-tag [post]
func (h *Handlers) UnarchiveTag(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UnarchiveTag)
}

// DeleteTag handles POST /api/v1/tag/delete-tag (auth).
//
// @Summary     Delete a tag
// @Description Deletes a tag. Transactions referencing it have their tag cleared. Requires ownership.
// @Tags        Tag
// @Accept      json
// @Produce     json
// @Param       request body     model.DeleteTagRequest true "Delete tag request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.DeleteTagResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/tag/delete-tag [post]
func (h *Handlers) DeleteTag(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.DeleteTag)
}

// MergeTag handles POST /api/v1/tag/merge-tag (auth).
//
// @Summary     Merge two tags
// @Description Re-points every transaction and recurring template from sourceId to targetId, then deletes sourceId. Requires ownership of both. Cannot be undone.
// @Tags        Tag
// @Accept      json
// @Produce     json
// @Param       request body     model.MergeTagRequest true "Merge tag request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.MergeTagResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/tag/merge-tag [post]
func (h *Handlers) MergeTag(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.MergeTag)
}

package api

import (
	"context"
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
)

// Forces the apidoc import so swag annotations can resolve its envelope schemas.
var _ = apidoc.JsonResponseError{}

// CreateCategory handles POST /api/v1/category/create-category (auth).
//
// @Summary     Create a category
// @Description Creates a category for the authenticated user. A repeated Idempotency-Key answers HTTP 409 with the created category id as resourceId.
// @Tags        Category
// @Accept      json
// @Produce     json
// @Param       request body     model.CreateCategoryRequest true "Create category request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.CreateCategoryResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/category/create-category [post]
func (h *Handlers) CreateCategory(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.CreateCategoryRequest) (*model.CreateCategoryResult, error) {
		res, err := h.svc.CreateCategory(ctx, userID, req)
		if err == nil {
			reqctx.AddLogAttr(ctx, "category_id", res.Item.Id)
		}
		return res, err
	})
}

// UpdateCategory handles POST /api/v1/category/update-category (auth).
//
// @Summary     Update a category
// @Description Updates a category's name and icon. Requires ownership.
// @Tags        Category
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateCategoryRequest true "Update category request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UpdateCategoryResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/category/update-category [post]
func (h *Handlers) UpdateCategory(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.UpdateCategoryRequest) (*model.UpdateCategoryResult, error) {
		reqctx.AddLogAttr(ctx, "category_id", req.Id)
		return h.svc.UpdateCategory(ctx, userID, req)
	})
}

// ArchiveCategory handles POST /api/v1/category/archive-category (auth).
//
// @Summary     Archive a category
// @Description Marks a category archived. Requires ownership.
// @Tags        Category
// @Accept      json
// @Produce     json
// @Param       request body     model.ArchiveCategoryRequest true "Archive category request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.ArchiveCategoryResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/category/archive-category [post]
func (h *Handlers) ArchiveCategory(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.ArchiveCategory)
}

// UnarchiveCategory handles POST /api/v1/category/unarchive-category (auth).
//
// @Summary     Unarchive a category
// @Description Clears a category's archived flag. Requires ownership.
// @Tags        Category
// @Accept      json
// @Produce     json
// @Param       request body     model.UnarchiveCategoryRequest true "Unarchive category request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UnarchiveCategoryResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/category/unarchive-category [post]
func (h *Handlers) UnarchiveCategory(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UnarchiveCategory)
}

// DeleteCategory handles POST /api/v1/category/delete-category (auth).
//
// @Summary     Delete a category
// @Description Deletes a category (mode=delete) or reassigns its transactions to a replacement then deletes it (mode=replace). Requires ownership.
// @Tags        Category
// @Accept      json
// @Produce     json
// @Param       request body     model.DeleteCategoryRequest true "Delete category request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.DeleteCategoryResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/category/delete-category [post]
func (h *Handlers) DeleteCategory(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.DeleteCategoryRequest) (*model.DeleteCategoryResult, error) {
		reqctx.AddLogAttr(ctx, "category_id", req.Id)
		return h.svc.DeleteCategory(ctx, userID, req)
	})
}

// MergeCategory handles POST /api/v1/category/merge-category (auth).
//
// @Summary     Merge two categorys
// @Description Re-points every transaction and recurring template from sourceId to targetId, then deletes sourceId. Requires ownership of both. Cannot be undone.
// @Tags        Category
// @Accept      json
// @Produce     json
// @Param       request body     model.MergeCategoryRequest true "Merge category request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.MergeCategoryResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/category/merge-category [post]
func (h *Handlers) MergeCategory(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.MergeCategoryRequest) (*model.MergeCategoryResult, error) {
		reqctx.AddLogAttr(ctx, "category_id", req.SourceId)
		reqctx.AddLogAttr(ctx, "target_category_id", req.TargetId)
		return h.svc.MergeCategory(ctx, userID, req)
	})
}

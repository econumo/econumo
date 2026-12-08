package api

import (
	"net/http"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

// The provider call can outlast the server's own write timeout, so the handler
// sets its own once the request is read.
var classifyReplyWindow = 100 * time.Second

// ClassifyRows handles POST /api/v1/import/classify-rows (auth).
//
// @Summary     Classify the rows of a file import
// @Description Answers, for each row, whether the account owner's import rules skip it and which category, payee, tag and labels they or (when the caller opted in and AI is on) the AI assign. POST because the rows travel in the body. Sends only the sanitized merchant text, type and the owner's names to the AI provider; AI never fails the request: data.aiSkipped says why it was not used.
// @Tags        Import
// @Accept      json
// @Produce     json
// @Param       request body     model.ClassifyRowsRequest true "Rows and options"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.ClassifyRowsResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/classify-rows [post]
func (h *Handlers) ClassifyRows(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.RequireUser(w, r)
	if !ok {
		return
	}
	var req model.ClassifyRowsRequest
	if err := httpx.DecodeValidate(r, &req); err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(classifyReplyWindow))
	res, err := h.svc.ClassifyRows(r.Context(), userID, req)
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

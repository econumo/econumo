package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
)

var _ = apidoc.JsonResponseError{}
var _ = model.UpdateNumberFormatResult{}
var _ = model.UpdateNumberFormatDoc{}

// UpdateNumberFormat handles POST /api/v1/user/update-number-format (auth).
// Like update-ai it documents no 402: the route is on the read-only allowlist.
//
// @Summary     Update number format
// @Description Stores how the authenticated user's amounts are written (decimal and group marks, group sizes, currency symbol placement) and returns the refreshed user. With onlyIfUnset a stored valid recipe is kept as is.
// @Tags        User
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateNumberFormatDoc true "Update number format request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UpdateNumberFormatResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/user/update-number-format [post]
func (h *Handlers) UpdateNumberFormat(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UpdateNumberFormat)
}

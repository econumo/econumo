package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

// GetAuditEventList handles GET /api/v1/audit/get-audit-event-list.
//
// @Summary     List audit events
// @Description What OAuth apps and personal tokens did with the caller's data: each write, and reads summed per app or token, subject, verb and day in the caller's timezone (X-Timezone), newest first, 50 entries per page. A session token only.
// @Tags        Audit
// @Produce     json
// @Param       appId  query    string false "Only this app's or token's events"
// @Param       cursor query    string false "nextCursor of the previous page"
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetAuditEventListResult}
// @Failure     400 {object} apidoc.JsonResponseError
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/audit/get-audit-event-list [get]
func (h *Handlers) GetAuditEventList(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.RequireUser(w, r)
	if !ok {
		return
	}
	tokenID, _ := middleware.TokenIDFromCtx(r.Context())
	q := r.URL.Query()
	res, err := h.svc.ListEvents(r.Context(), userID, tokenID, model.GetAuditEventListRequest{AppID: q.Get("appId"), Cursor: q.Get("cursor")})
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

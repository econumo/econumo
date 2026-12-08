package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

// GetAppActivityList handles GET /api/v1/authserver/get-app-activity-list.
//
// @Summary     List app activity
// @Description What OAuth apps did with the caller's data: each write, and reads summed per app, subject, verb and day in the caller's timezone (X-Timezone), newest first, 50 entries per page. A session token only.
// @Tags        AuthServer
// @Produce     json
// @Param       appId  query    string false "Only this app's activity"
// @Param       cursor query    string false "nextCursor of the previous page"
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetAppActivityListResult}
// @Failure     400 {object} apidoc.JsonResponseError
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/authserver/get-app-activity-list [get]
func (h *Handlers) GetAppActivityList(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.RequireUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	res, err := h.svc.ListAppActivity(r.Context(), userID, tokenID(r.Context()), model.GetAppActivityListRequest{AppID: q.Get("appId"), Cursor: q.Get("cursor")})
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/web/endpoint"
)

// GetPendingTransactionList handles GET /api/v1/import/get-pending-transaction-list (auth).
//
// @Summary     List pending bank transactions
// @Description Returns the pending (not yet booked) transactions operator bridges reported at their last sync, for every account the caller can read. Read-only: they are not transactions and change no balance.
// @Tags        Import
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetImportPendingTransactionListResult}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/get-pending-transaction-list [get]
func (h *Handlers) GetPendingTransactionList(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, h.svc.GetPendingTransactionList)
}

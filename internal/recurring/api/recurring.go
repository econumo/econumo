package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
)

var _ = apidoc.JsonResponseError{}
var _ = model.GetRecurringTransactionListResult{}
var _ = model.CreateRecurringTransactionResult{}
var _ = model.UpdateRecurringTransactionResult{}
var _ = model.DeleteRecurringTransactionResult{}
var _ = model.PostRecurringTransactionResult{}
var _ = model.SkipRecurringTransactionResult{}
var _ = model.CompleteRecurringTransactionResult{}
var _ = model.UncompleteRecurringTransactionResult{}

// GetRecurringTransactionList handles GET /api/v1/recurring/get-recurring-transaction-list (auth).
//
// @Summary     List recurring transactions
// @Description Returns every recurring transaction template on accounts the caller can access.
// @Tags        Recurring
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetRecurringTransactionListResult}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/recurring/get-recurring-transaction-list [get]
func (h *Handlers) GetRecurringTransactionList(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, h.svc.GetRecurringTransactionList)
}

// CreateRecurringTransaction handles POST /api/v1/recurring/create-recurring-transaction (auth).
//
// @Summary     Create a recurring transaction
// @Description Creates a recurring transaction template. A repeated Idempotency-Key answers HTTP 409 with the created template id as resourceId.
// @Tags        Recurring
// @Accept      json
// @Produce     json
// @Param       request body     model.CreateRecurringTransactionRequest true "Create recurring transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.CreateRecurringTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/recurring/create-recurring-transaction [post]
func (h *Handlers) CreateRecurringTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.CreateRecurringTransaction)
}

// UpdateRecurringTransaction handles POST /api/v1/recurring/update-recurring-transaction (auth).
//
// @Summary     Update a recurring transaction
// @Description Updates an existing recurring transaction template.
// @Tags        Recurring
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateRecurringTransactionRequest true "Update recurring transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UpdateRecurringTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/recurring/update-recurring-transaction [post]
func (h *Handlers) UpdateRecurringTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UpdateRecurringTransaction)
}

// DeleteRecurringTransaction handles POST /api/v1/recurring/delete-recurring-transaction (auth).
//
// @Summary     Delete a recurring transaction
// @Description Deletes an existing recurring transaction template.
// @Tags        Recurring
// @Accept      json
// @Produce     json
// @Param       request body     model.DeleteRecurringTransactionRequest true "Delete recurring transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.DeleteRecurringTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/recurring/delete-recurring-transaction [post]
func (h *Handlers) DeleteRecurringTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.DeleteRecurringTransaction)
}

// PostRecurringTransaction handles POST /api/v1/recurring/post-recurring-transaction (auth).
//
// @Summary     Post a recurring transaction
// @Description Materializes one instance of a recurring transaction template as a real transaction and advances its schedule. A repeated Idempotency-Key answers HTTP 409 with the posted transaction id as resourceId. When expectedNextPaymentAt is sent and differs from the template's stored next payment, nothing is posted and the field error expectedNextPaymentAt (recurring.occurrence_moved) is returned.
// @Tags        Recurring
// @Accept      json
// @Produce     json
// @Param       request body     model.PostRecurringTransactionRequest true "Post recurring transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.PostRecurringTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/recurring/post-recurring-transaction [post]
func (h *Handlers) PostRecurringTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.PostRecurringTransaction)
}

// SkipRecurringTransaction handles POST /api/v1/recurring/skip-recurring-transaction (auth).
//
// @Summary     Skip a recurring transaction
// @Description Advances a recurring transaction template's schedule without posting a transaction. When expectedNextPaymentAt is sent and differs from the template's stored next payment, nothing changes and the field error expectedNextPaymentAt (recurring.occurrence_moved) is returned.
// @Tags        Recurring
// @Accept      json
// @Produce     json
// @Param       request body     model.SkipRecurringTransactionRequest true "Skip recurring transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.SkipRecurringTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/recurring/skip-recurring-transaction [post]
func (h *Handlers) SkipRecurringTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.SkipRecurringTransaction)
}

// CompleteRecurringTransaction handles POST /api/v1/recurring/complete-recurring-transaction (auth).
//
// @Summary     Complete a recurring transaction
// @Description Ends a recurring transaction template now: no more payments are expected. Completing an already completed template changes nothing.
// @Tags        Recurring
// @Accept      json
// @Produce     json
// @Param       request body     model.CompleteRecurringTransactionRequest true "Complete recurring transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.CompleteRecurringTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/recurring/complete-recurring-transaction [post]
func (h *Handlers) CompleteRecurringTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.CompleteRecurringTransaction)
}

// UncompleteRecurringTransaction handles POST /api/v1/recurring/uncomplete-recurring-transaction (auth).
//
// @Summary     Uncomplete a recurring transaction
// @Description Resumes a completed recurring transaction template. An end date before the next payment is cleared. Uncompleting an active template changes nothing.
// @Tags        Recurring
// @Accept      json
// @Produce     json
// @Param       request body     model.UncompleteRecurringTransactionRequest true "Uncomplete recurring transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UncompleteRecurringTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/recurring/uncomplete-recurring-transaction [post]
func (h *Handlers) UncompleteRecurringTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UncompleteRecurringTransaction)
}

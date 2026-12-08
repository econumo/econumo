package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
)

// _ keeps the apidoc/model import aliases visible to swag's annotation parser
// (this file's handler bodies no longer reference model types directly, since
// they delegate to method values).
var _ = apidoc.JsonResponseError{}
var _ = model.CreateTransactionResult{}

// CreateTransaction handles POST /api/v1/transaction/create-transaction (auth).
//
// @Summary     Create a transaction
// @Description Creates a transaction and returns it plus the refreshed account list. A repeated Idempotency-Key answers HTTP 409 with the created transaction id as resourceId.
// @Tags        Transaction
// @Accept      json
// @Produce     json
// @Param       request body     model.CreateTransactionRequest true "Create transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.CreateTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/transaction/create-transaction [post]
func (h *Handlers) CreateTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.CreateTransaction)
}

// UpdateTransaction handles POST /api/v1/transaction/update-transaction (auth).
//
// @Summary     Update a transaction
// @Description Updates a transaction and returns it plus the refreshed account list.
// @Tags        Transaction
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateTransactionRequest true "Update transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UpdateTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/transaction/update-transaction [post]
func (h *Handlers) UpdateTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UpdateTransaction)
}

// MoveTransaction handles POST /api/v1/transaction/move-transaction (auth).
//
// @Summary     Move a transaction within or between days
// @Description Puts a transaction where it was dropped on an account page: directly below aboveId on that account's day, or at the top of the day when aboveId is null. Only that account's order changes, and no other transaction is renumbered. A date other than fromDate (the day the page showed it on) moves the transaction to that day, keeping its time. A transaction no longer stored on fromDate, or an aboveId no longer on the target day, is refused as changed meanwhile. Returns the rewritten transaction(s) plus the refreshed account list.
// @Tags        Transaction
// @Accept      json
// @Produce     json
// @Param       request body     model.MoveTransactionRequest true "Move transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.MoveTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/transaction/move-transaction [post]
func (h *Handlers) MoveTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.MoveTransaction)
}

// DeleteTransaction handles POST /api/v1/transaction/delete-transaction (auth).
//
// @Summary     Delete a transaction
// @Description Deletes a transaction and returns it plus the refreshed account list.
// @Tags        Transaction
// @Accept      json
// @Produce     json
// @Param       request body     model.DeleteTransactionRequest true "Delete transaction request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.DeleteTransactionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/transaction/delete-transaction [post]
func (h *Handlers) DeleteTransaction(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.DeleteTransaction)
}

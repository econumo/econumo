package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

// maxRelayBody: a connection may be 1 MiB, more than the shared decoder takes.
const maxRelayBody = 2 << 20

const maxCountries = 8

// StartBridgeConnection handles POST /api/v1/import/start-bridge-connection (auth).
//
// @Summary     Prepare a connection to a bridge service
// @Description Returns the source and connection id the browser needs before its first request to a service of a bridge ("ebridge:<bridge>:<service>"). Makes the source on the first visit; it stays out of get-source-list until accounts arrive.
// @Tags        Import
// @Accept      json
// @Produce     json
// @Param       request body     model.StartBridgeConnectionRequest true "Request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.StartBridgeConnectionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/start-bridge-connection [post]
func (h *Handlers) StartBridgeConnection(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.StartBridgeConnection)
}

// CallBridge handles POST /api/v1/import/call-bridge (auth).
//
// @Summary     Pass one step of a sign-in or sync to a bridge
// @Description Sends the step to the bridge and returns its question, its error or the accounts; with dates the accounts are imported and a run is returned. A connection the bridge returns is stored encrypted to the user's key before the answer is sent; the session and the answers are passed on and never stored. Errors of Econumo's own: "busy" (another device works with the connection) and "outdated" (it has replaced the one this request starts from). Request bodies up to 2 MiB.
// @Tags        Import
// @Accept      json
// @Produce     json
// @Param       request body     model.CallBridgeRequest true "Request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.CallBridgeResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/call-bridge [post]
func (h *Handlers) CallBridge(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.RequireUser(w, r)
	if !ok {
		return
	}
	res, err := h.callBridge(r, userID)
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

func (h *Handlers) callBridge(r *http.Request, userID vo.Id) (*model.CallBridgeResult, error) {
	var req model.CallBridgeRequest
	if err := decodeRelay(r, &req); err != nil {
		return nil, err
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	return h.svc.CallBridge(r.Context(), userID, req)
}

// decodeRelay never passes on the decoder's own error: it can quote the body.
func decodeRelay(r *http.Request, dst any) error {
	err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxRelayBody)).Decode(dst)
	var tooLarge *http.MaxBytesError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &tooLarge):
		return errs.NewValidation("Request body too large.")
	case r.Context().Err() != nil:
		return context.Cause(r.Context())
	}
	return errs.NewValidation("Request body is not valid JSON.")
}

// GetBridgeConnection handles GET /api/v1/import/get-bridge-connection (auth).
//
// @Summary     Read the stored connection to a bridge service
// @Description Returns the connection encrypted to the user's key, which only a device that knows the passphrase opens, with its revision and the time of the last sync from any device. The ciphertext is empty while nothing is stored. Never cached.
// @Tags        Import
// @Produce     json
// @Param       sourceId query    string true "Import source id"
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetBridgeConnectionResult}
// @Failure     400 {object} apidoc.JsonResponseError
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/get-bridge-connection [get]
func (h *Handlers) GetBridgeConnection(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.RequireUser(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	res, err := h.svc.GetBridgeConnection(r.Context(), userID, r.URL.Query().Get("sourceId"))
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

// CancelBridgeSession handles POST /api/v1/import/cancel-bridge-session (auth).
//
// @Summary     End an open sign-in at a bridge
// @Description Tells the bridge to forget the session. Its answer is not read.
// @Tags        Import
// @Accept      json
// @Produce     json
// @Param       request body     model.CancelBridgeSessionRequest true "Request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.CancelBridgeSessionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/cancel-bridge-session [post]
func (h *Handlers) CancelBridgeSession(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.CancelBridgeSession)
}

// SignOutBridge handles POST /api/v1/import/sign-out-bridge (auth).
//
// @Summary     Sign out all devices of a bridge connection
// @Description Ends every copy of the connection and removes its pending transactions. The mapped accounts and the history stay.
// @Tags        Import
// @Accept      json
// @Produce     json
// @Param       request body     model.SignOutBridgeRequest true "Request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.SignOutBridgeResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/sign-out-bridge [post]
func (h *Handlers) SignOutBridge(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.SignOutBridge)
}

// SearchBankList handles GET /api/v1/import/search-bank-list (auth).
//
// @Summary     Find a bank among the bridges
// @Description Searches the services of the operator's bridges and the banks they reach. "via" names the intermediary a bank is reached through, "bridge" is the operator's name of the bridge; typing either finds all it offers. remote=1 (from 3 characters) asks the bridges that search elsewhere and returns only what they add. At most 50 items found by their own name, the best match first, 500 in all; links are pages where the user can look for themselves.
// @Tags        Import
// @Produce     json
// @Param       query   query    string false "What the user typed; empty lists the services"
// @Param       remote  query    int    false "1 asks the bridges that search elsewhere"
// @Param       country query    string false "Two-letter country codes, separated by commas; their services come first among equal matches"
// @Success     200 {object} apidoc.JsonResponseOk{data=model.SearchBankListResult}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/search-bank-list [get]
func (h *Handlers) SearchBankList(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.RequireUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	res, err := h.svc.SearchBankList(r.Context(), userID, model.SearchBankListRequest{
		Query: q.Get("query"), Remote: q.Get("remote") == "1", Countries: strings.SplitN(q.Get("country"), ",", maxCountries),
	})
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

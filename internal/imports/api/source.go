package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
)

var _ = apidoc.JsonResponseError{}
var _ = model.CreateImportSourceResult{}

// CreateSource handles POST /api/v1/import/create-source (auth).
//
// @Summary     Connect an import source
// @Description Creates an import source for the authenticated user. provider is "apple-wallet", "simplefin" or "bridge:<id>"; the last two require credentialCiphertext (the access URL encrypted by the client, "v1:" prefix). One source per provider per user.
// @Tags        Import
// @Accept      json
// @Produce     json
// @Param       request body     model.CreateImportSourceRequest true "Create source request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.CreateImportSourceResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/create-source [post]
func (h *Handlers) CreateSource(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.CreateSource)
}

// GetSourceList handles GET /api/v1/import/get-source-list (auth).
//
// @Summary     List import sources
// @Description Returns the caller's import sources with their cards (external accounts seen so far) and each card's mapping state.
// @Tags        Import
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetImportSourceListResult}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/get-source-list [get]
func (h *Handlers) GetSourceList(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, h.svc.GetSourceList)
}

// GetBridgeList handles GET /api/v1/import/get-bridge-list (auth).
//
// @Summary     List the configured import bridges
// @Description Returns the import bridges the server is configured with (ECONUMO_IMPORT_BRIDGES), in the setting's order: each one's provider ("bridge:<id>") and display name. Bridge addresses are never returned. Empty when none is configured.
// @Tags        Import
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.GetImportBridgeListResult}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/get-bridge-list [get]
func (h *Handlers) GetBridgeList(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, h.svc.GetBridgeList)
}

// DeleteSource handles POST /api/v1/import/delete-source (auth).
//
// @Summary     Disconnect an import source
// @Description Deletes a source and cascades its events, runs, account links and ledger rows. Imported transactions stay (they become plain transactions).
// @Tags        Import
// @Accept      json
// @Produce     json
// @Param       request body     model.DeleteImportSourceRequest true "Delete source request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.GetImportSourceListResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/delete-source [post]
func (h *Handlers) DeleteSource(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.DeleteSource)
}

// UpdateSourcePending handles POST /api/v1/import/update-source-pending (auth).
//
// @Summary     Show or hide a bridge's pending transactions
// @Description Sets the caller's bridge source's "Show pending transactions" switch (on by default). Off hides that source's pending rows from get-pending-transaction-list for everyone and makes sync-source report pendingCount 0; a sync still stores them, so switching on shows them at once. Only the source's owner; a source that is not an enabled bridge is refused with import.provider_unsupported.
// @Tags        Import
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateImportSourcePendingRequest true "Update source pending request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UpdateImportSourcePendingResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/update-source-pending [post]
func (h *Handlers) UpdateSourcePending(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UpdateSourcePending)
}

// UpdateSourceSyncInterval handles POST /api/v1/import/update-source-sync-interval (auth).
//
// @Summary     Set how often a bank source syncs
// @Description Sets how many hours the app's sync button leaves the caller's source alone after its last sync: 1 to 720, 24 by default. sync-source and call-bridge are never refused for it. Only the source's owner; a push source (Apple Wallet) is refused with import.provider_unsupported.
// @Tags        Import
// @Accept      json
// @Produce     json
// @Param       request body     model.UpdateImportSourceSyncIntervalRequest true "Update sync interval request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.UpdateImportSourceSyncIntervalResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/import/update-source-sync-interval [post]
func (h *Handlers) UpdateSourceSyncInterval(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.UpdateSourceSyncInterval)
}

package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/web/middleware"
	"github.com/econumo/econumo/internal/web/router"
)

// Providers selects the optional provider-specific routes; the shared ones
// (sources, queue, runs, rules, suggestions) are always mounted. Pull mounts
// the credential and sync routes every pull provider (SimpleFIN, bridges)
// shares.
type Providers struct {
	Pull        bool
	AppleWallet bool
}

func RegisterAPI(h *Handlers, authn middleware.TokenAuthenticator, providers Providers) router.RegisterAPI {
	return func(mux *http.ServeMux) {
		authMw := middleware.Auth(authn)
		auth := func(fn http.HandlerFunc) http.Handler { return authMw(fn) }

		mux.Handle("POST /api/v1/import/create-source", auth(h.CreateSource))
		mux.Handle("GET /api/v1/import/get-source-list", auth(h.GetSourceList))
		mux.Handle("GET /api/v1/import/get-bridge-list", auth(h.GetBridgeList))
		mux.Handle("GET /api/v1/import/get-pending-transaction-list", auth(h.GetPendingTransactionList))
		mux.Handle("POST /api/v1/import/delete-source", auth(h.DeleteSource))
		mux.Handle("POST /api/v1/import/link-account", auth(h.LinkAccount))
		mux.Handle("POST /api/v1/import/ignore-account", auth(h.IgnoreAccount))
		mux.Handle("POST /api/v1/import/unlink-account", auth(h.UnlinkAccount))
		mux.Handle("GET /api/v1/import/get-queued-event-list", auth(h.GetQueuedEventList))
		mux.Handle("POST /api/v1/import/import-queued-event", auth(h.ImportQueuedEvent))
		mux.Handle("POST /api/v1/import/skip-queued-event", auth(h.SkipQueuedEvent))
		mux.Handle("POST /api/v1/import/unskip-queued-event", auth(h.UnskipQueuedEvent))
		mux.Handle("POST /api/v1/import/retry-event", auth(h.RetryEvent))
		mux.Handle("POST /api/v1/import/discard-event", auth(h.DiscardEvent))
		mux.Handle("POST /api/v1/import/reimport-link", auth(h.ReimportLink))
		mux.Handle("GET /api/v1/import/get-transaction-import-list", auth(h.GetTransactionImportList))
		mux.Handle("GET /api/v1/import/get-run-list", auth(h.GetRunList))
		mux.Handle("GET /api/v1/import/get-run", auth(h.GetRun))
		mux.Handle("GET /api/v1/import/get-source-history", auth(h.GetSourceHistory))
		mux.Handle("GET /api/v1/import/get-rule-list", auth(h.GetRuleList))
		mux.Handle("POST /api/v1/import/create-rule", auth(h.CreateRule))
		mux.Handle("POST /api/v1/import/update-rule", auth(h.UpdateRule))
		mux.Handle("POST /api/v1/import/delete-rule", auth(h.DeleteRule))
		// POST, not GET: the whole rule spec travels in the body, like list-external-accounts.
		mux.Handle("POST /api/v1/import/preview-rule", auth(h.PreviewRule))
		mux.Handle("POST /api/v1/import/apply-rule", auth(h.ApplyRule))
		mux.Handle("GET /api/v1/import/get-suggestion-list", auth(h.GetSuggestionList))
		mux.Handle("POST /api/v1/import/accept-suggestion", auth(h.AcceptSuggestion))
		mux.Handle("POST /api/v1/import/dismiss-suggestion", auth(h.DismissSuggestion))
		mux.Handle("POST /api/v1/import/suggest-match-text", auth(h.SuggestMatchText))
		mux.Handle("POST /api/v1/import/classify-rows", auth(h.ClassifyRows))
		// Bridges are added while the server runs, so their routes are always
		// there and answer "not supported" when there is none.
		mux.Handle("POST /api/v1/import/start-bridge-connection", auth(h.StartBridgeConnection))
		mux.Handle("GET /api/v1/import/get-bridge-connection", auth(h.GetBridgeConnection))
		mux.Handle("POST /api/v1/import/call-bridge", auth(h.CallBridge))
		mux.Handle("POST /api/v1/import/cancel-bridge-session", auth(h.CancelBridgeSession))
		mux.Handle("POST /api/v1/import/sign-out-bridge", auth(h.SignOutBridge))
		mux.Handle("GET /api/v1/import/search-bank-list", auth(h.SearchBankList))
		mux.Handle("POST /api/v1/import/update-source-pending", auth(h.UpdateSourcePending))
		mux.Handle("POST /api/v1/import/update-source-sync-interval", auth(h.UpdateSourceSyncInterval))
		if providers.AppleWallet {
			// The only route an ingest-scoped PAT may call (middleware.IngestPathPrefix).
			mux.Handle("POST /api/v1/import/ingest-apple-wallet-event", auth(h.IngestAppleWalletEvent))
		}
		if providers.Pull {
			mux.Handle("POST /api/v1/import/claim-setup-token", auth(h.ClaimSetupToken))
			mux.Handle("GET /api/v1/import/get-credential-key", auth(h.GetCredentialKey))
			mux.Handle("POST /api/v1/import/set-credential-key", auth(h.SetCredentialKey))
			// POST, not GET: the access URL rides in the body, never a query string.
			mux.Handle("POST /api/v1/import/list-external-accounts", auth(h.ListExternalAccounts))
			mux.Handle("POST /api/v1/import/sync-source", auth(h.SyncSource))
		}
	}
}

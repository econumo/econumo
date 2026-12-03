package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/web/middleware"
	"github.com/econumo/econumo/internal/web/router"
)

// RegisterAPI mounts the 10 transaction endpoints, all auth-protected.
func RegisterAPI(h *Handlers, authn middleware.TokenAuthenticator) router.RegisterAPI {
	return func(mux *http.ServeMux) {
		authMw := middleware.Auth(authn)
		auth := func(fn http.HandlerFunc) http.Handler { return authMw(fn) }

		mux.Handle("POST /api/v1/transaction/create-transaction", auth(h.CreateTransaction))
		mux.Handle("POST /api/v1/transaction/update-transaction", auth(h.UpdateTransaction))
		mux.Handle("POST /api/v1/transaction/move-transaction", auth(h.MoveTransaction))
		mux.Handle("POST /api/v1/transaction/delete-transaction", auth(h.DeleteTransaction))
		mux.Handle("GET /api/v1/transaction/get-transaction-list", auth(h.GetTransactionList))
		mux.Handle("GET /api/v1/transaction/get-account-transaction-list", auth(h.GetAccountTransactionList))
		mux.Handle("GET /api/v1/transaction/export-transaction-list", auth(h.ExportTransactionList))
		mux.Handle("POST /api/v1/transaction/import-transaction-list", auth(h.ImportTransactionList))
		mux.Handle("GET /api/v1/transaction/suggest-import-columns", auth(h.SuggestImportColumns))
		mux.Handle("POST /api/v1/transaction/read-statement", auth(h.ReadStatement))
	}
}

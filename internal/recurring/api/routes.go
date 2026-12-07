package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/web/middleware"
	"github.com/econumo/econumo/internal/web/router"
)

func RegisterAPI(h *Handlers, authn middleware.TokenAuthenticator) router.RegisterAPI {
	return func(mux *http.ServeMux) {
		authMw := middleware.Auth(authn)
		auth := func(fn http.HandlerFunc) http.Handler { return authMw(fn) }

		mux.Handle("GET /api/v1/recurring/get-recurring-transaction-list", auth(h.GetRecurringTransactionList))
		mux.Handle("POST /api/v1/recurring/create-recurring-transaction", auth(h.CreateRecurringTransaction))
		mux.Handle("POST /api/v1/recurring/update-recurring-transaction", auth(h.UpdateRecurringTransaction))
		mux.Handle("POST /api/v1/recurring/delete-recurring-transaction", auth(h.DeleteRecurringTransaction))
		mux.Handle("POST /api/v1/recurring/post-recurring-transaction", auth(h.PostRecurringTransaction))
		mux.Handle("POST /api/v1/recurring/skip-recurring-transaction", auth(h.SkipRecurringTransaction))
		mux.Handle("POST /api/v1/recurring/complete-recurring-transaction", auth(h.CompleteRecurringTransaction))
		mux.Handle("POST /api/v1/recurring/uncomplete-recurring-transaction", auth(h.UncompleteRecurringTransaction))
	}
}

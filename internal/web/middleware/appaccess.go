package middleware

import (
	"context"

	"github.com/econumo/econumo/internal/shared/vo"
)

// AppAccess classifies a route for a write-scoped app token.
type AppAccess int

const (
	AppDenied AppAccess = iota
	AppAllowed
)

// AppLauncherPath is the one route a read- or write-scoped app token reaches
// outside AppAccessRoutes, and only with POST.
const AppLauncherPath = "/api/v1/authserver/set-app-launcher"

// AppAccessRoutes classifies every registered /api/v1 route for write-scoped
// app tokens, keyed "METHOD /path". A route missing here is denied (the zero
// value); the apiparity guard requires every registered route to be listed.
// No app reaches sign-in, sessions, tokens, credentials, billing, privacy
// switches, sharing or the authserver and oauth routes, whatever it was granted.
var AppAccessRoutes = map[string]AppAccess{
	"POST /api/v1/account/create-account":  AppAllowed,
	"POST /api/v1/account/update-account":  AppAllowed,
	"POST /api/v1/account/delete-account":  AppAllowed,
	"GET /api/v1/account/get-account-list": AppAllowed,
	"POST /api/v1/account/move-account":    AppAllowed,
	"POST /api/v1/account/grant-access":    AppDenied,
	"POST /api/v1/account/accept-access":   AppDenied,
	"POST /api/v1/account/decline-access":  AppDenied,
	"POST /api/v1/account/revoke-access":   AppDenied,
	"POST /api/v1/account/create-folder":   AppAllowed,
	"POST /api/v1/account/update-folder":   AppAllowed,
	"POST /api/v1/account/hide-folder":     AppAllowed,
	"POST /api/v1/account/show-folder":     AppAllowed,
	"POST /api/v1/account/replace-folder":  AppAllowed,
	"GET /api/v1/account/get-folder-list":  AppAllowed,
	"POST /api/v1/account/move-folder":     AppAllowed,

	"GET /api/v1/authserver/get-authorization-request": AppDenied,
	"POST /api/v1/authserver/approve-authorization":    AppDenied,
	"POST /api/v1/authserver/decline-authorization":    AppDenied,
	"GET /api/v1/authserver/get-connected-app-list":    AppDenied,
	"POST /api/v1/authserver/revoke-connected-app":     AppDenied,
	"GET /api/v1/authserver/get-app-list":              AppDenied,
	"POST /api/v1/authserver/preview-app":              AppDenied,
	"POST /api/v1/authserver/install-app":              AppDenied,
	"POST /api/v1/authserver/update-app":               AppDenied,
	"POST /api/v1/authserver/uninstall-app":            AppDenied,
	"POST /api/v1/authserver/approve-app":              AppDenied,
	"POST /api/v1/authserver/set-app-order":            AppDenied,
	"POST /api/v1/authserver/issue-app-code":           AppDenied,
	"POST /api/v1/authserver/set-app-launcher":         AppDenied,

	"POST /api/v1/budget/create-budget": AppAllowed,
	// Its accountIds can add the caller's private accounts to a shared budget,
	// which is a share, like add-account.
	"POST /api/v1/budget/update-budget": AppDenied,
	"POST /api/v1/budget/delete-budget": AppAllowed,
	// The copy grants budget access to the source's other participants.
	"POST /api/v1/budget/clone-budget":        AppDenied,
	"POST /api/v1/budget/archive-budget":      AppAllowed,
	"POST /api/v1/budget/unarchive-budget":    AppAllowed,
	"POST /api/v1/budget/reset-budget":        AppAllowed,
	"GET /api/v1/budget/get-budget":           AppAllowed,
	"GET /api/v1/budget/get-budget-list":      AppAllowed,
	"GET /api/v1/budget/get-budget-plan":      AppAllowed,
	"GET /api/v1/budget/get-transaction-list": AppAllowed,
	"POST /api/v1/budget/create-folder":       AppAllowed,
	"POST /api/v1/budget/update-folder":       AppAllowed,
	"POST /api/v1/budget/delete-folder":       AppAllowed,
	"POST /api/v1/budget/move-folder":         AppAllowed,
	"POST /api/v1/budget/create-envelope":     AppAllowed,
	"POST /api/v1/budget/update-envelope":     AppAllowed,
	"POST /api/v1/budget/delete-envelope":     AppAllowed,
	"POST /api/v1/budget/grant-access":        AppDenied,
	"POST /api/v1/budget/accept-access":       AppDenied,
	"POST /api/v1/budget/revoke-access":       AppDenied,
	"POST /api/v1/budget/decline-access":      AppDenied,
	// Adding an account to a shared budget shows its transactions to the other
	// members, a share; removing one only narrows sharing.
	"POST /api/v1/budget/add-account":             AppDenied,
	"POST /api/v1/budget/remove-account":          AppAllowed,
	"POST /api/v1/budget/change-element-currency": AppAllowed,
	"POST /api/v1/budget/set-limit":               AppAllowed,
	"POST /api/v1/budget/move-element":            AppAllowed,
	"GET /api/v1/budget/get-comment-list":         AppAllowed,
	"POST /api/v1/budget/create-comment":          AppAllowed,
	"POST /api/v1/budget/update-comment":          AppAllowed,
	"POST /api/v1/budget/delete-comment":          AppAllowed,
	"GET /api/v1/report/get-flow-report":          AppAllowed,
	"GET /api/v1/report/get-net-worth-report":     AppAllowed,

	"POST /api/v1/category/create-category":    AppAllowed,
	"POST /api/v1/category/update-category":    AppAllowed,
	"POST /api/v1/category/archive-category":   AppAllowed,
	"POST /api/v1/category/unarchive-category": AppAllowed,
	"POST /api/v1/category/delete-category":    AppAllowed,
	"POST /api/v1/category/merge-category":     AppAllowed,
	"POST /api/v1/category/move-category":      AppAllowed,
	"POST /api/v1/category/sort-category-list": AppAllowed,
	"GET /api/v1/category/get-category-list":   AppAllowed,

	"GET /api/v1/connection/get-connection-list": AppDenied,
	"POST /api/v1/connection/generate-invite":    AppDenied,
	"POST /api/v1/connection/delete-invite":      AppDenied,
	"POST /api/v1/connection/accept-invite":      AppDenied,
	"POST /api/v1/connection/delete-connection":  AppDenied,

	"GET /api/v1/currency/get-currency-list":      AppAllowed,
	"GET /api/v1/currency/get-currency-rate-list": AppAllowed,
	"POST /api/v1/currency/create-currency":       AppAllowed,
	"POST /api/v1/currency/update-currency":       AppAllowed,
	"POST /api/v1/currency/delete-currency":       AppAllowed,
	"POST /api/v1/currency/hide-currency":         AppAllowed,
	"POST /api/v1/currency/show-currency":         AppAllowed,
	"POST /api/v1/currency/hide-all-currencies":   AppAllowed,
	"POST /api/v1/currency/show-all-currencies":   AppAllowed,

	"GET /api/v1/debt/get-debt-list":               AppAllowed,
	"GET /api/v1/debt/get-debt":                    AppAllowed,
	"GET /api/v1/debt/get-debt-forecast":           AppAllowed,
	"POST /api/v1/debt/create-debt":                AppAllowed,
	"POST /api/v1/debt/update-debt":                AppAllowed,
	"POST /api/v1/debt/delete-debt":                AppAllowed,
	"POST /api/v1/debt/mark-debt-paid-off":         AppAllowed,
	"POST /api/v1/debt/reopen-debt":                AppAllowed,
	"POST /api/v1/debt/move-debt":                  AppAllowed,
	"POST /api/v1/debt/reconcile-debt":             AppAllowed,
	"POST /api/v1/debt/delete-debt-reconciliation": AppAllowed,
	"POST /api/v1/debt/add-debt-rate-change":       AppAllowed,
	"POST /api/v1/debt/delete-debt-rate-change":    AppAllowed,

	"GET /api/v1/desktop/get-profile-list": AppDenied,
	"POST /api/v1/desktop/open-profile":    AppDenied,
	"POST /api/v1/desktop/create-profile":  AppDenied,
	"POST /api/v1/desktop/set-password":    AppDenied,
	"POST /api/v1/desktop/remove-password": AppDenied,

	"POST /api/v1/import/create-source":  AppDenied,
	"GET /api/v1/import/get-source-list": AppDenied,
	"POST /api/v1/import/delete-source":  AppDenied,
	"POST /api/v1/import/link-account":   AppDenied,
	"POST /api/v1/import/ignore-account": AppDenied,
	"POST /api/v1/import/unlink-account": AppDenied,
	// The queue, run history, rules and suggestions work on transactions already
	// imported; they carry no credential and change no provider setup.
	"GET /api/v1/import/get-queued-event-list":       AppAllowed,
	"POST /api/v1/import/import-queued-event":        AppAllowed,
	"POST /api/v1/import/skip-queued-event":          AppAllowed,
	"POST /api/v1/import/unskip-queued-event":        AppAllowed,
	"POST /api/v1/import/retry-event":                AppAllowed,
	"POST /api/v1/import/discard-event":              AppAllowed,
	"POST /api/v1/import/reimport-link":              AppAllowed,
	"GET /api/v1/import/get-transaction-import-list": AppAllowed,
	"GET /api/v1/import/get-run-list":                AppAllowed,
	"GET /api/v1/import/get-run":                     AppAllowed,
	"GET /api/v1/import/get-source-history":          AppAllowed,
	"GET /api/v1/import/get-rule-list":               AppAllowed,
	"POST /api/v1/import/create-rule":                AppAllowed,
	"POST /api/v1/import/update-rule":                AppAllowed,
	"POST /api/v1/import/delete-rule":                AppAllowed,
	"POST /api/v1/import/preview-rule":               AppAllowed,
	"POST /api/v1/import/apply-rule":                 AppAllowed,
	"GET /api/v1/import/get-suggestion-list":         AppAllowed,
	"POST /api/v1/import/accept-suggestion":          AppAllowed,
	"POST /api/v1/import/dismiss-suggestion":         AppAllowed,
	// Judgement call: it spends the user's AI allowance. When unsure, deny.
	"POST /api/v1/import/suggest-match-text": AppDenied,
	// Judgement call: with the caller's AI switch on, it spends the user's AI
	// allowance. When unsure, deny.
	"POST /api/v1/import/classify-rows":             AppDenied,
	"POST /api/v1/import/ingest-apple-wallet-event": AppDenied,
	// Import credentials: the bridge URL or its key travels in these requests.
	"POST /api/v1/import/claim-setup-token":      AppDenied,
	"GET /api/v1/import/get-credential-key":      AppDenied,
	"POST /api/v1/import/set-credential-key":     AppDenied,
	"POST /api/v1/import/list-external-accounts": AppDenied,
	"POST /api/v1/import/sync-source":            AppDenied,

	"POST /api/v1/label/create-label":    AppAllowed,
	"POST /api/v1/label/update-label":    AppAllowed,
	"POST /api/v1/label/archive-label":   AppAllowed,
	"POST /api/v1/label/unarchive-label": AppAllowed,
	"POST /api/v1/label/delete-label":    AppAllowed,
	"POST /api/v1/label/merge-label":     AppAllowed,
	"POST /api/v1/label/move-label":      AppAllowed,
	"POST /api/v1/label/sort-label-list": AppAllowed,
	"GET /api/v1/label/get-label-list":   AppAllowed,

	"GET /api/v1/notification/get-settings":            AppDenied,
	"POST /api/v1/notification/update-settings":        AppDenied,
	"POST /api/v1/notification/start-channel-link":     AppDenied,
	"POST /api/v1/notification/confirm-channel-link":   AppDenied,
	"POST /api/v1/notification/cancel-channel-link":    AppDenied,
	"POST /api/v1/notification/disconnect-channel":     AppDenied,
	"POST /api/v1/notification/add-channel-device":     AppDenied,
	"POST /api/v1/notification/remove-channel-device":  AppDenied,
	"POST /api/v1/notification/send-test-notification": AppDenied,
	// Reading Inbox warnings is user data, not a notification setting.
	"GET /api/v1/notification/get-notification-list": AppAllowed,
	// Every ReadonlyAllowedPaths route is app-denied.
	"POST /api/v1/notification/dismiss-notification": AppDenied,

	"GET /api/v1/oauth/get-provider-list": AppDenied,
	"POST /api/v1/oauth/start-login":      AppDenied,
	"GET /api/v1/oauth/callback-google":   AppDenied,
	"GET /api/v1/oauth/callback-oidc":     AppDenied,
	"POST /api/v1/oauth/callback-apple":   AppDenied,
	"POST /api/v1/oauth/exchange-handoff": AppDenied,
	"POST /api/v1/oauth/start-link":       AppDenied,
	"POST /api/v1/oauth/complete-link":    AppDenied,
	"GET /api/v1/oauth/get-identity-list": AppDenied,
	"POST /api/v1/oauth/unlink-identity":  AppDenied,

	// The one-time setup flow belongs to the Econumo shell.
	"POST /api/v1/onboarding/save-categories":      AppDenied,
	"POST /api/v1/onboarding/save-accounts":        AppDenied,
	"POST /api/v1/onboarding/save-plan":            AppDenied,
	"POST /api/v1/onboarding/finish-import":        AppDenied,
	"GET /api/v1/onboarding/get-plan-suggestions":  AppDenied,
	"GET /api/v1/onboarding/suggest-icon":          AppDenied,
	"POST /api/v1/onboarding/apply-suggested-icon": AppDenied,

	"POST /api/v1/payee/create-payee":    AppAllowed,
	"POST /api/v1/payee/update-payee":    AppAllowed,
	"POST /api/v1/payee/archive-payee":   AppAllowed,
	"POST /api/v1/payee/unarchive-payee": AppAllowed,
	"POST /api/v1/payee/delete-payee":    AppAllowed,
	"POST /api/v1/payee/merge-payee":     AppAllowed,
	"POST /api/v1/payee/move-payee":      AppAllowed,
	"POST /api/v1/payee/sort-payee-list": AppAllowed,
	"GET /api/v1/payee/get-payee-list":   AppAllowed,

	"GET /api/v1/recurring/get-recurring-transaction-list":    AppAllowed,
	"POST /api/v1/recurring/create-recurring-transaction":     AppAllowed,
	"POST /api/v1/recurring/update-recurring-transaction":     AppAllowed,
	"POST /api/v1/recurring/delete-recurring-transaction":     AppAllowed,
	"POST /api/v1/recurring/post-recurring-transaction":       AppAllowed,
	"POST /api/v1/recurring/skip-recurring-transaction":       AppAllowed,
	"POST /api/v1/recurring/complete-recurring-transaction":   AppAllowed,
	"POST /api/v1/recurring/uncomplete-recurring-transaction": AppAllowed,

	// Instance administration, not user data.
	"GET /api/v1/system/get-update-info": AppDenied,

	"POST /api/v1/tag/create-tag":    AppAllowed,
	"POST /api/v1/tag/update-tag":    AppAllowed,
	"POST /api/v1/tag/archive-tag":   AppAllowed,
	"POST /api/v1/tag/unarchive-tag": AppAllowed,
	"POST /api/v1/tag/delete-tag":    AppAllowed,
	"POST /api/v1/tag/merge-tag":     AppAllowed,
	"POST /api/v1/tag/move-tag":      AppAllowed,
	"POST /api/v1/tag/sort-tag-list": AppAllowed,
	"GET /api/v1/tag/get-tag-list":   AppAllowed,

	"POST /api/v1/transaction/create-transaction":          AppAllowed,
	"POST /api/v1/transaction/update-transaction":          AppAllowed,
	"POST /api/v1/transaction/move-transaction":            AppAllowed,
	"POST /api/v1/transaction/delete-transaction":          AppAllowed,
	"GET /api/v1/transaction/get-transaction-list":         AppAllowed,
	"GET /api/v1/transaction/get-account-transaction-list": AppAllowed,
	"GET /api/v1/transaction/export-transaction-list":      AppAllowed,
	// A CSV import is an ordinary bulk write of transactions, no credential.
	"POST /api/v1/transaction/import-transaction-list": AppAllowed,
	// Judgement call: it spends the user's AI allowance. When unsure, deny.
	"GET /api/v1/transaction/suggest-import-columns": AppDenied,
	// It sends the whole uploaded file to the AI provider, which the user asks
	// for in Econumo itself.
	"POST /api/v1/transaction/read-statement": AppDenied,

	"POST /api/v1/user/login-user":               AppDenied,
	"POST /api/v1/user/register-user":            AppDenied,
	"POST /api/v1/user/remind-password":          AppDenied,
	"POST /api/v1/user/reset-password":           AppDenied,
	"POST /api/v1/user/confirm-email":            AppDenied,
	"POST /api/v1/user/resend-verification-code": AppDenied,
	"POST /api/v1/user/logout-user":              AppDenied,
	"GET /api/v1/user/get-session-list":          AppDenied,
	"POST /api/v1/user/revoke-session":           AppDenied,
	"POST /api/v1/user/revoke-other-sessions":    AppDenied,
	"GET /api/v1/user/get-personal-token-list":   AppDenied,
	"POST /api/v1/user/create-personal-token":    AppDenied,
	"POST /api/v1/user/revoke-personal-token":    AppDenied,
	"GET /api/v1/user/get-user-data":             AppAllowed,
	"GET /api/v1/user/get-option-list":           AppAllowed,
	"POST /api/v1/user/update-budget":            AppAllowed,
	"POST /api/v1/user/update-currency":          AppAllowed,
	"POST /api/v1/user/update-name":              AppAllowed,
	"POST /api/v1/user/update-avatar":            AppAllowed,
	"POST /api/v1/user/update-password":          AppDenied,
	"POST /api/v1/user/request-email-change":     AppDenied,
	"POST /api/v1/user/confirm-email-change":     AppDenied,
	"POST /api/v1/user/resend-email-change-code": AppDenied,
	"POST /api/v1/user/create-billing-link":      AppDenied,
	"GET /api/v1/user/get-billing-access":        AppDenied,
	"POST /api/v1/user/update-report-period":     AppAllowed,
	"POST /api/v1/user/update-language":          AppAllowed,
	"POST /api/v1/user/update-analytics":         AppDenied,
	"POST /api/v1/user/update-ai":                AppDenied,
	"POST /api/v1/user/update-ai-suggestions":    AppDenied,
	"POST /api/v1/user/update-last-seen-version": AppDenied,
	"POST /api/v1/user/update-onboarding":        AppDenied,
	"POST /api/v1/user/complete-onboarding":      AppDenied,
	// The account's own lifetime: when it is deleted for inactivity, and
	// deleting it, are account security.
	"POST /api/v1/user/update-inactivity-period": AppDenied,
	"POST /api/v1/user/request-user-deletion":    AppDenied,
	"POST /api/v1/user/confirm-user-deletion":    AppDenied,
	"POST /api/v1/user/schedule-user-deletion":   AppDenied,
}

type ctxKeyClientIDType struct{}

var ctxKeyClientID ctxKeyClientIDType

// ClientIDFromCtx returns the OAuth client of the authenticated token, when the
// token came from an OAuth grant.
func ClientIDFromCtx(ctx context.Context) (vo.Id, bool) {
	id, ok := ctx.Value(ctxKeyClientID).(vo.Id)
	return id, ok
}

package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
)

// AppLauncherPath is where an app's own token sets the text under its icon,
// only with POST.
const AppLauncherPath = "/api/v1/apps/set-app-launcher"

// AppNotifySendPath and AppNotifyClearPath are where an app's own token sends
// and clears its own notifications, only with POST. Unlike the launcher they
// carry an action, and lapsed users keep receiving notifications.
const (
	AppNotifySendPath  = "/api/v1/apps/send-app-notification"
	AppNotifyClearPath = "/api/v1/apps/clear-app-notification"
)

// AppAskAIPath and AppDecideAIPath are where an app's own token asks the AI,
// only with POST. They add no data but spend the operator's AI budget, so a
// lapsed user does not keep them.
const (
	AppAskAIPath    = "/api/v1/apps/ask-ai"
	AppDecideAIPath = "/api/v1/apps/make-ai-decision"
)

// AppRoute is a route's admission rules and the action its activity entries
// carry. A route an app cannot reach may still carry an action: only a full
// personal token is admitted there, and its entries keep the specific wording
// ("Category: added"). The zero value admits no app, no read token and no
// lapsed user, and has no action.
type AppRoute struct {
	// Permission is what an app grant needs for the route; "" admits no app token.
	Permission model.Permission
	// UsersOK marks the read routes the narrower "users" permission also reaches.
	UsersOK bool
	// AppOnly marks the launcher, notification and AI routes: any app grant
	// reaches them, and nothing else does.
	AppOnly bool
	// RedirectRead marks the frozen nine GETs of a redirect-flow read token.
	RedirectRead bool
	// LapsedOK lets a user without full access still POST here.
	LapsedOK bool
	Subject  activity.Subject
	Verb     activity.Verb
	Kind     activity.Kind
}

// AppReachable reports whether any app token may be admitted on the route.
func (r AppRoute) AppReachable() bool {
	return r.Permission != "" || r.AppOnly
}

// admits reports whether an app grant of the set reaches the route by its permissions.
func (r AppRoute) admits(granted model.PermissionSet) bool {
	return r.Permission != "" && granted.Has(r.Permission) || r.UsersOK && granted.Has(model.PermissionUsers)
}

var denied = AppRoute{}

func reads(s activity.Subject) AppRoute {
	return readsAs(s, activity.VerbRead)
}

func readsAs(s activity.Subject, v activity.Verb) AppRoute {
	return AppRoute{Permission: model.PermissionRead, Subject: s, Verb: v, Kind: activity.KindRead}
}

func writes(s activity.Subject, v activity.Verb) AppRoute {
	return AppRoute{Permission: model.PermissionWrite, Subject: s, Verb: v, Kind: activity.KindWrite}
}

func imports(s activity.Subject, v activity.Verb) AppRoute {
	return AppRoute{Permission: model.PermissionImport, Subject: s, Verb: v, Kind: activity.KindWrite}
}

func tokenWrites(s activity.Subject, v activity.Verb) AppRoute {
	return tokenOnly(writes(s, v))
}

func tokenOnly(r AppRoute) AppRoute {
	r.Permission = ""
	return r
}

// appOnly keeps the route's action: the handlers of the notification and AI
// routes check the app's permission themselves.
func appOnly(r AppRoute) AppRoute {
	r.Permission, r.AppOnly = "", true
	return r
}

func usersOK(r AppRoute) AppRoute {
	r.UsersOK = true
	return r
}

func redirectRead(r AppRoute) AppRoute {
	r.RedirectRead = true
	return r
}

// lapsedOK marks a POST endpoint a restricted caller may still reach. The
// principle: a restricted user may always secure their account, leave it, or
// pay to restore it, but may not add data. update-password and
// the email-change flow (request/confirm/resend) are security operations, so
// locking someone out of rotating a compromised password or a compromised
// email address would be indefensible; create-billing-link is how a lapsed
// user reaches the payment portal, so blocking it would 402 exactly the
// person trying to fix their access; create-personal-token is excluded
// because it mints new write-capable credentials. update-analytics belongs
// here because withdrawing consent to product analytics is a privacy right,
// not a paid feature — it must work regardless of access level. update-ai
// joins it for the same reason: keeping one's data away from the AI provider.
// update-inactivity-period too: when one's own data is deleted is no paid
// feature.
// update-number-format too: how amounts read is a display setting, and the SPA
// captures it silently on first load.
// update-last-seen-version joins it: dismissing the "what's new" notice is
// no paid feature either, and a 402 would leave it on screen for good.
// request-user-deletion, confirm-user-deletion and schedule-user-deletion join
// because leaving is a right whatever the access level. oauth/start-link,
// oauth/complete-link and oauth/unlink-identity join for the same reason as
// the email-change flow:
// linking/unlinking a sign-in method is an account-security operation.
// authserver/revoke-connected-app joins too: revoking a connected app removes
// access, like revoking a token. authserver/decline-authorization joins as
// well: declining writes nothing, and a restricted user must be able to send
// the app back with a refusal. authserver/approve-authorization joins so a
// restricted owner can still approve scope read, and scope app_mcp, which
// writes nothing in Econumo; the service itself refuses scope mcp for a
// restricted caller with the same 402. apps/approve-app, uninstall-app,
// set-app-order and move-app join too: approving an app, removing an app's
// access and ordering the launcher add no data. apps/issue-app-code joins so a restricted
// user can still open an approved app: the token it leads to carries the
// approved access, and an app token's writes still get the 402.
// apps/set-app-launcher joins too: the app's text under its own icon adds no
// data. apps/set-app-notifications joins as the user's control over the app
// notifications a readonly user keeps receiving, and apps/set-app-permissions
// as the same control over what an approved app may do.
// connection/delete-connection joins too: removing a connection only takes
// access away, and someone leaving must be able to stop sharing first (the
// Delete my data page tells them to). Invites and grants add access and stay
// paid. desktop/set-password and desktop/remove-password join as the
// profile's own credential operations, like update-password: a database
// copied from a server may hold a lapsed trial. notification/update-settings
// joins too: readonly users keep receiving low balance warnings, which change
// no data, so they keep control over them, including connecting, confirming,
// cancelling and disconnecting the notification channel they arrive in,
// adding and removing push devices, sending a test notification, and
// dismissing a warning. update-reminder joins for the same reason: the
// setting is kept while the reminder stays paused, and a lapsed user can
// still switch it off. apps/send-app-notification and
// clear-app-notification join likewise: an app's notices are
// what a readonly user keeps receiving, and they change no data.
//
// A guard test (internal/test/apiparity) asserts every such route is still a
// registered POST, catching a route rename that would otherwise leave a lapsed
// user unable to log out or rotate a password.
//
// /mcp is deliberately absent, which 402s a restricted caller off the WHOLE MCP
// surface — JSON-RPC rides on POST, so even read-only tools are unreachable and
// the client gets the REST error envelope rather than a JSON-RPC error. That
// reads like a bug next to the "GET reads are never restricted" rule for REST,
// and it is not: gating at the transport is the fail-closed choice, since
// allowlisting /mcp to restore reads would open every write tool at once.
// Per-tool enforcement is what this would need first.
func lapsedOK(r AppRoute) AppRoute {
	r.LapsedOK = true
	return r
}

// RouteAction is the action the table names for a route; any other route gets
// the generic action, read for GET and write otherwise. An app token is never
// admitted on a route it cannot reach, so such a route's action is only ever
// recorded for a personal token.
func RouteAction(method, path string) activity.Action {
	if r := AppAccessRoutes[method+" "+path]; r.Subject != "" {
		return activity.Action{Subject: r.Subject, Verb: r.Verb, Kind: r.Kind}
	}
	return genericAction(method)
}

// TokenRouteAction names a personal token's admitted request to a route the
// table gives no action. Ingest is the one such route with a subject: a Wallet
// shortcut's bank transaction arriving.
func TokenRouteAction(method, path string) activity.Action {
	if strings.HasPrefix(path, IngestPathPrefix) {
		return activity.Action{Subject: activity.SubjectImportEvent, Verb: activity.VerbReceived, Kind: activity.KindWrite}
	}
	if method == http.MethodGet || method == http.MethodHead {
		return activity.Unclassified(activity.KindRead)
	}
	return activity.Unclassified(activity.KindWrite)
}

func genericAction(method string) activity.Action {
	if method == http.MethodGet || method == http.MethodHead {
		return activity.Generic(activity.KindRead)
	}
	return activity.Generic(activity.KindWrite)
}

// AppAccessRoutes classifies every registered /api/v1 route, keyed
// "METHOD /path": what an app needs to reach it, whether a redirect-flow read
// token reaches it, whether a lapsed user may still POST to it, and its
// activity action. A route missing here is the zero value; the apiparity guard
// requires every registered route to be listed.
//
// The owner's rule (2026-12-11): a write app reads the user's data
// (accounts, budgets, plans, reports, classifications, dictionaries,
// transactions, recurring payments, import history, connections, so it can
// match users), writes transactions and budget comments, and brings data in
// (a CSV import, importing or retrying a queued bank transaction, importing a
// deleted one again). The routes that write accounts, folders, budgets,
// envelopes, limits, categories, tags, payees, labels, currencies, debts,
// recurring payments, settings, the queue's skip and discard, rules and
// suggestions are denied (tokenOnly keeps their activity wording for personal
// tokens). A CSV import creates the accounts, categories, payees, tags and
// labels its rows name that do not exist yet: the owner wants apps that import
// data (2026-12-11). Importing, retrying or re-importing a
// queued bank transaction creates none, and starts no AI job (only ingest and
// sync-source, both closed to apps, start the one that may create a payee). No app
// reaches sign-in, sessions, tokens, credentials, billing, privacy switches,
// sharing, the authserver and oauth routes, desktop profiles, or the apps
// routes other than set-app-launcher, send-app-notification and
// clear-app-notification.
var AppAccessRoutes = map[string]AppRoute{
	"POST /api/v1/account/create-account":  tokenWrites(activity.SubjectAccount, activity.VerbAdded),
	"POST /api/v1/account/update-account":  tokenWrites(activity.SubjectAccount, activity.VerbChanged),
	"POST /api/v1/account/delete-account":  tokenWrites(activity.SubjectAccount, activity.VerbDeleted),
	"GET /api/v1/account/get-account-list": redirectRead(reads(activity.SubjectAccount)),
	"POST /api/v1/account/move-account":    tokenWrites(activity.SubjectAccount, activity.VerbMoved),
	"POST /api/v1/account/grant-access":    denied,
	"POST /api/v1/account/accept-access":   denied,
	"POST /api/v1/account/decline-access":  denied,
	"POST /api/v1/account/revoke-access":   denied,
	"POST /api/v1/account/create-folder":   tokenWrites(activity.SubjectFolder, activity.VerbAdded),
	"POST /api/v1/account/update-folder":   tokenWrites(activity.SubjectFolder, activity.VerbChanged),
	"POST /api/v1/account/hide-folder":     tokenWrites(activity.SubjectFolder, activity.VerbHidden),
	"POST /api/v1/account/show-folder":     tokenWrites(activity.SubjectFolder, activity.VerbShown),
	"POST /api/v1/account/replace-folder":  tokenWrites(activity.SubjectFolder, activity.VerbDeleted),
	"GET /api/v1/account/get-folder-list":  reads(activity.SubjectFolder),
	"POST /api/v1/account/move-folder":     tokenWrites(activity.SubjectFolder, activity.VerbMoved),

	// The apps module: the SPA's app management, session only, and the five
	// routes an app calls with its own token, which any app grant reaches.
	// The launcher keeps no action: an app's launcher call is not recorded.
	// Every other apps/ route is closed to app tokens.
	"GET /api/v1/apps/get-app-list":              denied,
	"POST /api/v1/apps/preview-app":              denied,
	"POST /api/v1/apps/install-app":              lapsedOK(denied),
	"POST /api/v1/apps/update-app":               denied,
	"POST /api/v1/apps/uninstall-app":            lapsedOK(denied),
	"POST /api/v1/apps/approve-app":              lapsedOK(denied),
	"POST /api/v1/apps/set-app-order":            lapsedOK(denied),
	"POST /api/v1/apps/move-app":                 lapsedOK(denied),
	"POST /api/v1/apps/set-app-notifications":    lapsedOK(denied),
	"POST /api/v1/apps/set-app-permissions":      lapsedOK(denied),
	"POST /api/v1/apps/issue-app-code":           lapsedOK(denied),
	"GET /api/v1/audit/get-audit-event-list":     denied,
	"GET /api/v1/apps/get-app-notification-list": denied,
	"POST /api/v1/apps/set-app-launcher":         lapsedOK(appOnly(denied)),
	"POST /api/v1/apps/send-app-notification":    lapsedOK(appOnly(writes(activity.SubjectNotification, activity.VerbSent))),
	"POST /api/v1/apps/clear-app-notification":   lapsedOK(appOnly(writes(activity.SubjectNotification, activity.VerbRemoved))),
	"POST /api/v1/apps/ask-ai":                   appOnly(writes(activity.SubjectAI, activity.VerbAsked)),
	"POST /api/v1/apps/make-ai-decision":         appOnly(writes(activity.SubjectAI, activity.VerbDecided)),

	"GET /api/v1/authserver/get-authorization-request": denied,
	"POST /api/v1/authserver/approve-authorization":    lapsedOK(denied),
	"POST /api/v1/authserver/decline-authorization":    lapsedOK(denied),
	"GET /api/v1/authserver/get-connected-app-list":    denied,
	"POST /api/v1/authserver/revoke-connected-app":     lapsedOK(denied),

	"POST /api/v1/budget/create-budget":           tokenWrites(activity.SubjectBudget, activity.VerbAdded),
	"POST /api/v1/budget/update-budget":           denied,
	"POST /api/v1/budget/delete-budget":           tokenWrites(activity.SubjectBudget, activity.VerbDeleted),
	"POST /api/v1/budget/clone-budget":            denied,
	"POST /api/v1/budget/archive-budget":          tokenWrites(activity.SubjectBudget, activity.VerbArchived),
	"POST /api/v1/budget/unarchive-budget":        tokenWrites(activity.SubjectBudget, activity.VerbUnarchived),
	"POST /api/v1/budget/reset-budget":            tokenWrites(activity.SubjectBudget, activity.VerbReset),
	"GET /api/v1/budget/get-budget":               reads(activity.SubjectBudget),
	"GET /api/v1/budget/get-budget-list":          reads(activity.SubjectBudget),
	"GET /api/v1/budget/get-budget-plan":          reads(activity.SubjectPlan),
	"GET /api/v1/budget/get-transaction-list":     reads(activity.SubjectTransaction),
	"POST /api/v1/budget/create-folder":           tokenWrites(activity.SubjectBudgetFolder, activity.VerbAdded),
	"POST /api/v1/budget/update-folder":           tokenWrites(activity.SubjectBudgetFolder, activity.VerbChanged),
	"POST /api/v1/budget/delete-folder":           tokenWrites(activity.SubjectBudgetFolder, activity.VerbDeleted),
	"POST /api/v1/budget/move-folder":             tokenWrites(activity.SubjectBudgetFolder, activity.VerbMoved),
	"POST /api/v1/budget/create-envelope":         tokenWrites(activity.SubjectEnvelope, activity.VerbAdded),
	"POST /api/v1/budget/update-envelope":         tokenWrites(activity.SubjectEnvelope, activity.VerbChanged),
	"POST /api/v1/budget/delete-envelope":         tokenWrites(activity.SubjectEnvelope, activity.VerbDeleted),
	"POST /api/v1/budget/grant-access":            denied,
	"POST /api/v1/budget/accept-access":           denied,
	"POST /api/v1/budget/revoke-access":           denied,
	"POST /api/v1/budget/decline-access":          denied,
	"POST /api/v1/budget/add-account":             denied,
	"POST /api/v1/budget/remove-account":          tokenWrites(activity.SubjectBudgetAccount, activity.VerbRemoved),
	"POST /api/v1/budget/change-element-currency": tokenWrites(activity.SubjectBudgetElement, activity.VerbChanged),
	"POST /api/v1/budget/set-limit":               tokenWrites(activity.SubjectPlan, activity.VerbChanged),
	"POST /api/v1/budget/move-element":            tokenWrites(activity.SubjectBudgetElement, activity.VerbMoved),
	"GET /api/v1/budget/get-comment-list":         reads(activity.SubjectComment),
	"POST /api/v1/budget/create-comment":          writes(activity.SubjectComment, activity.VerbAdded),
	"POST /api/v1/budget/update-comment":          writes(activity.SubjectComment, activity.VerbChanged),
	"POST /api/v1/budget/delete-comment":          writes(activity.SubjectComment, activity.VerbDeleted),
	"GET /api/v1/report/get-flow-report":          reads(activity.SubjectReport),
	"GET /api/v1/report/get-net-worth-report":     reads(activity.SubjectReport),

	"POST /api/v1/category/create-category":    tokenWrites(activity.SubjectCategory, activity.VerbAdded),
	"POST /api/v1/category/update-category":    tokenWrites(activity.SubjectCategory, activity.VerbChanged),
	"POST /api/v1/category/archive-category":   tokenWrites(activity.SubjectCategory, activity.VerbArchived),
	"POST /api/v1/category/unarchive-category": tokenWrites(activity.SubjectCategory, activity.VerbUnarchived),
	"POST /api/v1/category/delete-category":    tokenWrites(activity.SubjectCategory, activity.VerbDeleted),
	"POST /api/v1/category/merge-category":     tokenWrites(activity.SubjectCategory, activity.VerbMerged),
	"POST /api/v1/category/move-category":      tokenWrites(activity.SubjectCategory, activity.VerbMoved),
	"POST /api/v1/category/sort-category-list": tokenWrites(activity.SubjectCategory, activity.VerbReordered),
	"GET /api/v1/category/get-category-list":   redirectRead(reads(activity.SubjectCategory)),

	"GET /api/v1/connection/get-connection-list": usersOK(reads(activity.SubjectConnection)),
	"POST /api/v1/connection/generate-invite":    denied,
	"POST /api/v1/connection/delete-invite":      denied,
	"POST /api/v1/connection/accept-invite":      denied,
	"POST /api/v1/connection/delete-connection":  lapsedOK(denied),

	"GET /api/v1/currency/get-currency-list":      redirectRead(reads(activity.SubjectCurrency)),
	"GET /api/v1/currency/get-currency-rate-list": redirectRead(reads(activity.SubjectCurrencyRate)),
	"POST /api/v1/currency/create-currency":       tokenWrites(activity.SubjectCurrency, activity.VerbAdded),
	"POST /api/v1/currency/update-currency":       tokenWrites(activity.SubjectCurrency, activity.VerbChanged),
	"POST /api/v1/currency/delete-currency":       tokenWrites(activity.SubjectCurrency, activity.VerbDeleted),
	"POST /api/v1/currency/hide-currency":         tokenWrites(activity.SubjectCurrency, activity.VerbHidden),
	"POST /api/v1/currency/show-currency":         tokenWrites(activity.SubjectCurrency, activity.VerbShown),
	"POST /api/v1/currency/hide-all-currencies":   tokenWrites(activity.SubjectCurrency, activity.VerbHidden),
	"POST /api/v1/currency/show-all-currencies":   tokenWrites(activity.SubjectCurrency, activity.VerbShown),

	"GET /api/v1/debt/get-debt-list":               reads(activity.SubjectDebt),
	"GET /api/v1/debt/get-debt":                    reads(activity.SubjectDebt),
	"GET /api/v1/debt/get-debt-forecast":           reads(activity.SubjectDebt),
	"POST /api/v1/debt/create-debt":                tokenWrites(activity.SubjectDebt, activity.VerbAdded),
	"POST /api/v1/debt/update-debt":                tokenWrites(activity.SubjectDebt, activity.VerbChanged),
	"POST /api/v1/debt/delete-debt":                tokenWrites(activity.SubjectDebt, activity.VerbDeleted),
	"POST /api/v1/debt/mark-debt-paid-off":         tokenWrites(activity.SubjectDebt, activity.VerbPaidOff),
	"POST /api/v1/debt/reopen-debt":                tokenWrites(activity.SubjectDebt, activity.VerbReopened),
	"POST /api/v1/debt/move-debt":                  tokenWrites(activity.SubjectDebt, activity.VerbMoved),
	"POST /api/v1/debt/reconcile-debt":             tokenWrites(activity.SubjectDebtStatement, activity.VerbAdded),
	"POST /api/v1/debt/delete-debt-reconciliation": tokenWrites(activity.SubjectDebtStatement, activity.VerbDeleted),
	"POST /api/v1/debt/add-debt-rate-change":       tokenWrites(activity.SubjectDebtRateChange, activity.VerbAdded),
	"POST /api/v1/debt/delete-debt-rate-change":    tokenWrites(activity.SubjectDebtRateChange, activity.VerbDeleted),

	"GET /api/v1/desktop/get-profile-list": denied,
	"POST /api/v1/desktop/open-profile":    denied,
	"POST /api/v1/desktop/create-profile":  denied,
	"POST /api/v1/desktop/set-password":    lapsedOK(denied),
	"POST /api/v1/desktop/remove-password": lapsedOK(denied),

	"POST /api/v1/import/create-source":  denied,
	"GET /api/v1/import/get-source-list": denied,
	"POST /api/v1/import/delete-source":  denied,
	"POST /api/v1/import/link-account":   denied,
	"POST /api/v1/import/ignore-account": denied,
	"POST /api/v1/import/unlink-account": denied,
	// Bridge setup and its holds switch: provider configuration, like sources.
	"GET /api/v1/import/get-bridge-list":              denied,
	"POST /api/v1/import/update-source-pending":       denied,
	"POST /api/v1/import/update-source-sync-interval": denied,
	// Judgement call: bank holds are no transactions and no activity subject
	// names them yet. When unsure, deny.
	"GET /api/v1/import/get-pending-transaction-list": denied,
	"GET /api/v1/import/get-queued-event-list":        reads(activity.SubjectImportEvent),
	"POST /api/v1/import/import-queued-event":         imports(activity.SubjectImportEvent, activity.VerbImported),
	"POST /api/v1/import/skip-queued-event":           tokenWrites(activity.SubjectImportEvent, activity.VerbSkipped),
	"POST /api/v1/import/unskip-queued-event":         tokenWrites(activity.SubjectImportEvent, activity.VerbRestored),
	"POST /api/v1/import/retry-event":                 imports(activity.SubjectImportEvent, activity.VerbRetried),
	"POST /api/v1/import/discard-event":               tokenWrites(activity.SubjectImportEvent, activity.VerbDiscarded),
	"POST /api/v1/import/reimport-link":               imports(activity.SubjectImportEvent, activity.VerbImported),
	"GET /api/v1/import/get-transaction-import-list":  reads(activity.SubjectImportEvent),
	"GET /api/v1/import/get-run-list":                 reads(activity.SubjectImportRun),
	"GET /api/v1/import/get-run":                      reads(activity.SubjectImportRun),
	"GET /api/v1/import/get-source-history":           reads(activity.SubjectImportEvent),
	"GET /api/v1/import/get-rule-list":                reads(activity.SubjectImportRule),
	"POST /api/v1/import/create-rule":                 tokenWrites(activity.SubjectImportRule, activity.VerbAdded),
	"POST /api/v1/import/update-rule":                 tokenWrites(activity.SubjectImportRule, activity.VerbChanged),
	"POST /api/v1/import/delete-rule":                 tokenWrites(activity.SubjectImportRule, activity.VerbDeleted),
	"POST /api/v1/import/preview-rule":                tokenOnly(readsAs(activity.SubjectImportRule, activity.VerbPreviewed)),
	"POST /api/v1/import/apply-rule":                  tokenWrites(activity.SubjectImportRule, activity.VerbApplied),
	"GET /api/v1/import/get-suggestion-list":          reads(activity.SubjectImportSuggestion),
	"POST /api/v1/import/accept-suggestion":           tokenWrites(activity.SubjectImportSuggestion, activity.VerbAccepted),
	"POST /api/v1/import/dismiss-suggestion":          tokenWrites(activity.SubjectImportSuggestion, activity.VerbDismissed),
	// Judgement call: it spends the user's AI allowance. When unsure, deny.
	"POST /api/v1/import/suggest-match-text": denied,
	// Judgement call: with the caller's AI switch on, it spends the user's AI
	// allowance. When unsure, deny.
	"POST /api/v1/import/classify-rows":             denied,
	"POST /api/v1/import/ingest-apple-wallet-event": denied,
	// Import credentials: the bridge URL or its key travels in these requests.
	"POST /api/v1/import/claim-setup-token":      denied,
	"GET /api/v1/import/get-credential-key":      denied,
	"POST /api/v1/import/set-credential-key":     denied,
	"POST /api/v1/import/list-external-accounts": denied,
	"POST /api/v1/import/sync-source":            denied,
	// A bank's connection, passwords and codes travel in these requests.
	"GET /api/v1/import/search-bank-list":         denied,
	"POST /api/v1/import/start-bridge-connection": denied,
	"GET /api/v1/import/get-bridge-connection":    denied,
	"POST /api/v1/import/call-bridge":             denied,
	"POST /api/v1/import/cancel-bridge-session":   denied,
	"POST /api/v1/import/sign-out-bridge":         denied,

	"POST /api/v1/label/create-label":    tokenWrites(activity.SubjectLabel, activity.VerbAdded),
	"POST /api/v1/label/update-label":    tokenWrites(activity.SubjectLabel, activity.VerbChanged),
	"POST /api/v1/label/archive-label":   tokenWrites(activity.SubjectLabel, activity.VerbArchived),
	"POST /api/v1/label/unarchive-label": tokenWrites(activity.SubjectLabel, activity.VerbUnarchived),
	"POST /api/v1/label/delete-label":    tokenWrites(activity.SubjectLabel, activity.VerbDeleted),
	"POST /api/v1/label/merge-label":     tokenWrites(activity.SubjectLabel, activity.VerbMerged),
	"POST /api/v1/label/move-label":      tokenWrites(activity.SubjectLabel, activity.VerbMoved),
	"POST /api/v1/label/sort-label-list": tokenWrites(activity.SubjectLabel, activity.VerbReordered),
	"GET /api/v1/label/get-label-list":   redirectRead(reads(activity.SubjectLabel)),

	"GET /api/v1/notification/get-settings":            denied,
	"POST /api/v1/notification/update-settings":        lapsedOK(denied),
	"POST /api/v1/notification/update-reminder":        lapsedOK(tokenWrites(activity.SubjectSettings, activity.VerbChanged)),
	"POST /api/v1/notification/start-channel-link":     lapsedOK(denied),
	"POST /api/v1/notification/confirm-channel-link":   lapsedOK(denied),
	"POST /api/v1/notification/cancel-channel-link":    lapsedOK(denied),
	"POST /api/v1/notification/disconnect-channel":     lapsedOK(denied),
	"POST /api/v1/notification/add-channel-device":     lapsedOK(denied),
	"POST /api/v1/notification/remove-channel-device":  lapsedOK(denied),
	"POST /api/v1/notification/send-test-notification": lapsedOK(denied),
	// Reading Inbox warnings is user data, not a notification setting.
	"GET /api/v1/notification/get-notification-list": reads(activity.SubjectNotification),
	"POST /api/v1/notification/dismiss-notification": lapsedOK(denied),

	"GET /api/v1/oauth/get-provider-list": denied,
	"POST /api/v1/oauth/start-login":      denied,
	"GET /api/v1/oauth/callback-google":   denied,
	"GET /api/v1/oauth/callback-oidc":     denied,
	"POST /api/v1/oauth/callback-apple":   denied,
	"POST /api/v1/oauth/exchange-handoff": denied,
	"POST /api/v1/oauth/start-link":       lapsedOK(denied),
	"POST /api/v1/oauth/complete-link":    lapsedOK(denied),
	"GET /api/v1/oauth/get-identity-list": denied,
	"POST /api/v1/oauth/unlink-identity":  lapsedOK(denied),

	// The one-time setup flow belongs to the Econumo shell.
	"POST /api/v1/onboarding/save-categories":        denied,
	"POST /api/v1/onboarding/save-accounts":          denied,
	"POST /api/v1/onboarding/save-plan":              denied,
	"POST /api/v1/onboarding/finish-import":          denied,
	"GET /api/v1/onboarding/get-plan-suggestions":    denied,
	"GET /api/v1/onboarding/suggest-icon":            denied,
	"POST /api/v1/onboarding/apply-suggested-icon":   denied,
	"POST /api/v1/onboarding/set-notifications-step": denied,
	"POST /api/v1/onboarding/turn-on-reminder":       tokenWrites(activity.SubjectSettings, activity.VerbChanged),

	"POST /api/v1/payee/create-payee":    tokenWrites(activity.SubjectPayee, activity.VerbAdded),
	"POST /api/v1/payee/update-payee":    tokenWrites(activity.SubjectPayee, activity.VerbChanged),
	"POST /api/v1/payee/archive-payee":   tokenWrites(activity.SubjectPayee, activity.VerbArchived),
	"POST /api/v1/payee/unarchive-payee": tokenWrites(activity.SubjectPayee, activity.VerbUnarchived),
	"POST /api/v1/payee/delete-payee":    tokenWrites(activity.SubjectPayee, activity.VerbDeleted),
	"POST /api/v1/payee/merge-payee":     tokenWrites(activity.SubjectPayee, activity.VerbMerged),
	"POST /api/v1/payee/move-payee":      tokenWrites(activity.SubjectPayee, activity.VerbMoved),
	"POST /api/v1/payee/sort-payee-list": tokenWrites(activity.SubjectPayee, activity.VerbReordered),
	"GET /api/v1/payee/get-payee-list":   reads(activity.SubjectPayee),

	"GET /api/v1/recurring/get-recurring-transaction-list":    reads(activity.SubjectRecurring),
	"POST /api/v1/recurring/create-recurring-transaction":     tokenWrites(activity.SubjectRecurring, activity.VerbAdded),
	"POST /api/v1/recurring/update-recurring-transaction":     tokenWrites(activity.SubjectRecurring, activity.VerbChanged),
	"POST /api/v1/recurring/delete-recurring-transaction":     tokenWrites(activity.SubjectRecurring, activity.VerbDeleted),
	"POST /api/v1/recurring/post-recurring-transaction":       tokenWrites(activity.SubjectRecurring, activity.VerbPosted),
	"POST /api/v1/recurring/skip-recurring-transaction":       tokenWrites(activity.SubjectRecurring, activity.VerbSkipped),
	"POST /api/v1/recurring/complete-recurring-transaction":   tokenWrites(activity.SubjectRecurring, activity.VerbCompleted),
	"POST /api/v1/recurring/uncomplete-recurring-transaction": tokenWrites(activity.SubjectRecurring, activity.VerbReopened),

	// Instance administration, not user data.
	"GET /api/v1/system/get-update-info": denied,

	"POST /api/v1/tag/create-tag":    tokenWrites(activity.SubjectTag, activity.VerbAdded),
	"POST /api/v1/tag/update-tag":    tokenWrites(activity.SubjectTag, activity.VerbChanged),
	"POST /api/v1/tag/archive-tag":   tokenWrites(activity.SubjectTag, activity.VerbArchived),
	"POST /api/v1/tag/unarchive-tag": tokenWrites(activity.SubjectTag, activity.VerbUnarchived),
	"POST /api/v1/tag/delete-tag":    tokenWrites(activity.SubjectTag, activity.VerbDeleted),
	"POST /api/v1/tag/merge-tag":     tokenWrites(activity.SubjectTag, activity.VerbMerged),
	"POST /api/v1/tag/move-tag":      tokenWrites(activity.SubjectTag, activity.VerbMoved),
	"POST /api/v1/tag/sort-tag-list": tokenWrites(activity.SubjectTag, activity.VerbReordered),
	"GET /api/v1/tag/get-tag-list":   redirectRead(reads(activity.SubjectTag)),

	"POST /api/v1/transaction/create-transaction":          writes(activity.SubjectTransaction, activity.VerbAdded),
	"POST /api/v1/transaction/update-transaction":          writes(activity.SubjectTransaction, activity.VerbChanged),
	"POST /api/v1/transaction/move-transaction":            writes(activity.SubjectTransaction, activity.VerbMoved),
	"POST /api/v1/transaction/delete-transaction":          writes(activity.SubjectTransaction, activity.VerbDeleted),
	"GET /api/v1/transaction/get-transaction-list":         redirectRead(reads(activity.SubjectTransaction)),
	"GET /api/v1/transaction/get-account-transaction-list": redirectRead(reads(activity.SubjectTransaction)),
	"GET /api/v1/transaction/export-transaction-list":      readsAs(activity.SubjectTransaction, activity.VerbExported),
	// A CSV import is an ordinary bulk write of transactions, no credential.
	"POST /api/v1/transaction/import-transaction-list": imports(activity.SubjectTransaction, activity.VerbImported),
	// Judgement call: it spends the user's AI allowance. When unsure, deny.
	"GET /api/v1/transaction/suggest-import-columns": denied,
	// It sends the whole uploaded file to the AI provider, which the user asks
	// for in Econumo itself.
	"POST /api/v1/transaction/read-statement": denied,

	"POST /api/v1/user/login-user":               denied,
	"POST /api/v1/user/register-user":            denied,
	"POST /api/v1/user/remind-password":          denied,
	"POST /api/v1/user/reset-password":           denied,
	"POST /api/v1/user/confirm-email":            denied,
	"POST /api/v1/user/resend-verification-code": denied,
	"POST /api/v1/user/logout-user":              lapsedOK(denied),
	"GET /api/v1/user/get-session-list":          denied,
	"POST /api/v1/user/revoke-session":           lapsedOK(denied),
	"POST /api/v1/user/revoke-other-sessions":    lapsedOK(denied),
	"GET /api/v1/user/get-personal-token-list":   denied,
	"POST /api/v1/user/create-personal-token":    denied,
	"POST /api/v1/user/revoke-personal-token":    lapsedOK(denied),
	"GET /api/v1/user/get-user-data":             usersOK(redirectRead(reads(activity.SubjectProfile))),
	"GET /api/v1/user/get-option-list":           reads(activity.SubjectSettings),
	"POST /api/v1/user/update-budget":            tokenWrites(activity.SubjectSettings, activity.VerbChanged),
	"POST /api/v1/user/update-currency":          tokenWrites(activity.SubjectSettings, activity.VerbChanged),
	"POST /api/v1/user/update-name":              tokenWrites(activity.SubjectProfile, activity.VerbChanged),
	"POST /api/v1/user/update-avatar":            tokenWrites(activity.SubjectProfile, activity.VerbChanged),
	"POST /api/v1/user/update-password":          lapsedOK(denied),
	"POST /api/v1/user/request-email-change":     lapsedOK(denied),
	"POST /api/v1/user/confirm-email-change":     lapsedOK(denied),
	"POST /api/v1/user/resend-email-change-code": lapsedOK(denied),
	"POST /api/v1/user/create-billing-link":      lapsedOK(denied),
	"GET /api/v1/user/get-billing-access":        denied,
	"POST /api/v1/user/update-report-period":     tokenWrites(activity.SubjectSettings, activity.VerbChanged),
	"POST /api/v1/user/update-language":          tokenWrites(activity.SubjectSettings, activity.VerbChanged),
	"POST /api/v1/user/update-number-format":     lapsedOK(denied),
	"POST /api/v1/user/update-analytics":         lapsedOK(denied),
	"POST /api/v1/user/update-ai":                lapsedOK(denied),
	"POST /api/v1/user/update-ai-suggestions":    lapsedOK(denied),
	"POST /api/v1/user/update-last-seen-version": lapsedOK(denied),
	"POST /api/v1/user/update-onboarding":        denied,
	"POST /api/v1/user/complete-onboarding":      denied,
	// The account's own lifetime: when it is deleted for inactivity, and
	// deleting it, are account security.
	"POST /api/v1/user/update-inactivity-period": lapsedOK(denied),
	"POST /api/v1/user/request-user-deletion":    lapsedOK(denied),
	"POST /api/v1/user/confirm-user-deletion":    lapsedOK(denied),
	"POST /api/v1/user/schedule-user-deletion":   lapsedOK(denied),
}

type ctxKeyClientIDType struct{}

var ctxKeyClientID ctxKeyClientIDType

// ClientIDFromCtx returns the OAuth client of the authenticated token, when the
// token came from an OAuth grant.
func ClientIDFromCtx(ctx context.Context) (vo.Id, bool) {
	id, ok := ctx.Value(ctxKeyClientID).(vo.Id)
	return id, ok
}

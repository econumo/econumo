# Routes an app token may call

Derived from the Econumo repository: `internal/web/middleware/appaccess.go` (`AppAccessRoutes`,
`AppLauncherPath`, `AppNotifySendPath`, `AppNotifyClearPath`), `internal/web/middleware/auth.go`
(`ReadScopePaths` and the scope gate) and `docs/apps.md` ("What a token reaches"). Generated on
2026-12-09 from the embedded apps branch. If this disagrees with `docs/apps.md` in the Econumo
version you target, the doc wins; for request and response bodies, read that instance's OpenAPI
document at `{issuer}/api/doc.json` (public, no token needed).

## Contents

- How the gate decides
- Routes a `read` token may call
- Routes both `read` and `write` tokens may call
- Routes a `write` token may call
- Routes no app token may call

## How the gate decides

An app's access token carries the scope the user approved, `read` or `write` (the manifest's
`access`). For every `/api/v1` request Econumo admits the token only if one of these holds:

1. scope `read`, method `GET`, and the path is one of the nine read routes below;
2. scope `read` or `write`, method `POST`, and the path is one of the three app routes below;
3. scope `write`, and `METHOD /path` is marked allowed in `AppAccessRoutes` (the list below).

Anything else answers HTTP 401 with the frozen body
`{"success": false, "message": "Invalid access token", "code": 0, "errors": {}}`, the same answer
as a bad token, so a refused route looks exactly like a dead token. Do not treat that 401 as
"refresh and retry forever": see the 401 rule in `contract.md`.

Two more rules apply to every admitted call:

- A token sent with an `Origin` header other than the app's own origin answers the same 401.
  Calls from your server send no `Origin` and pass.
- If the user's account is read-only (trial over), every `POST` from a `write` token answers
  HTTP 402. Reads, `set-app-launcher` and the two notification routes still work.

A `read` token reaches ONLY the nine routes below. Budgets, the plan, reports, recurring
payments, debts, payees, folders and import data all need `"access": "write"`, even when the app
only reads them.

## Routes a `read` token may call

`GET` only:

- `GET /api/v1/user/get-user-data`
- `GET /api/v1/account/get-account-list`
- `GET /api/v1/category/get-category-list`
- `GET /api/v1/tag/get-tag-list`
- `GET /api/v1/label/get-label-list`
- `GET /api/v1/currency/get-currency-list`
- `GET /api/v1/currency/get-currency-rate-list`
- `GET /api/v1/transaction/get-account-transaction-list`
- `GET /api/v1/transaction/get-transaction-list`

A `write` token reaches these nine too (they are all in the `write` list).

## Routes both `read` and `write` tokens may call

`POST` only, with the app's own token (a session or personal token gets 401). These are
the routes an app calls for itself, and they live in the `/api/v1/apps/` module; every
other `/api/v1/apps/` route is Econumo's own app management, closed to app tokens:

- `POST /api/v1/apps/set-app-launcher` (listed as denied in `AppAccessRoutes`, admitted by
  this explicit exception)
- `POST /api/v1/apps/send-app-notification`
- `POST /api/v1/apps/clear-app-notification`

### Routes a `write` token may call

143 routes. `GET` routes are reads; every `POST` is a write, except `POST /api/v1/import/preview-rule`, which Econumo's activity log records as a read.

**account**

- `POST /api/v1/account/create-account`
- `POST /api/v1/account/update-account`
- `POST /api/v1/account/delete-account`
- `GET /api/v1/account/get-account-list`
- `POST /api/v1/account/move-account`
- `POST /api/v1/account/create-folder`
- `POST /api/v1/account/update-folder`
- `POST /api/v1/account/hide-folder`
- `POST /api/v1/account/show-folder`
- `POST /api/v1/account/replace-folder`
- `GET /api/v1/account/get-folder-list`
- `POST /api/v1/account/move-folder`

**apps**

- `POST /api/v1/apps/send-app-notification`
- `POST /api/v1/apps/clear-app-notification`

**budget**

- `POST /api/v1/budget/create-budget`
- `POST /api/v1/budget/delete-budget`
- `POST /api/v1/budget/archive-budget`
- `POST /api/v1/budget/unarchive-budget`
- `POST /api/v1/budget/reset-budget`
- `GET /api/v1/budget/get-budget`
- `GET /api/v1/budget/get-budget-list`
- `GET /api/v1/budget/get-budget-plan`
- `GET /api/v1/budget/get-transaction-list`
- `POST /api/v1/budget/create-folder`
- `POST /api/v1/budget/update-folder`
- `POST /api/v1/budget/delete-folder`
- `POST /api/v1/budget/move-folder`
- `POST /api/v1/budget/create-envelope`
- `POST /api/v1/budget/update-envelope`
- `POST /api/v1/budget/delete-envelope`
- `POST /api/v1/budget/remove-account`
- `POST /api/v1/budget/change-element-currency`
- `POST /api/v1/budget/set-limit`
- `POST /api/v1/budget/move-element`
- `GET /api/v1/budget/get-comment-list`
- `POST /api/v1/budget/create-comment`
- `POST /api/v1/budget/update-comment`
- `POST /api/v1/budget/delete-comment`

**report**

- `GET /api/v1/report/get-flow-report`
- `GET /api/v1/report/get-net-worth-report`

**category**

- `POST /api/v1/category/create-category`
- `POST /api/v1/category/update-category`
- `POST /api/v1/category/archive-category`
- `POST /api/v1/category/unarchive-category`
- `POST /api/v1/category/delete-category`
- `POST /api/v1/category/merge-category`
- `POST /api/v1/category/move-category`
- `POST /api/v1/category/sort-category-list`
- `GET /api/v1/category/get-category-list`

**currency**

- `GET /api/v1/currency/get-currency-list`
- `GET /api/v1/currency/get-currency-rate-list`
- `POST /api/v1/currency/create-currency`
- `POST /api/v1/currency/update-currency`
- `POST /api/v1/currency/delete-currency`
- `POST /api/v1/currency/hide-currency`
- `POST /api/v1/currency/show-currency`
- `POST /api/v1/currency/hide-all-currencies`
- `POST /api/v1/currency/show-all-currencies`

**debt**

- `GET /api/v1/debt/get-debt-list`
- `GET /api/v1/debt/get-debt`
- `GET /api/v1/debt/get-debt-forecast`
- `POST /api/v1/debt/create-debt`
- `POST /api/v1/debt/update-debt`
- `POST /api/v1/debt/delete-debt`
- `POST /api/v1/debt/mark-debt-paid-off`
- `POST /api/v1/debt/reopen-debt`
- `POST /api/v1/debt/move-debt`
- `POST /api/v1/debt/reconcile-debt`
- `POST /api/v1/debt/delete-debt-reconciliation`
- `POST /api/v1/debt/add-debt-rate-change`
- `POST /api/v1/debt/delete-debt-rate-change`

**import**

- `GET /api/v1/import/get-queued-event-list`
- `POST /api/v1/import/import-queued-event`
- `POST /api/v1/import/skip-queued-event`
- `POST /api/v1/import/unskip-queued-event`
- `POST /api/v1/import/retry-event`
- `POST /api/v1/import/discard-event`
- `POST /api/v1/import/reimport-link`
- `GET /api/v1/import/get-transaction-import-list`
- `GET /api/v1/import/get-run-list`
- `GET /api/v1/import/get-run`
- `GET /api/v1/import/get-source-history`
- `GET /api/v1/import/get-rule-list`
- `POST /api/v1/import/create-rule`
- `POST /api/v1/import/update-rule`
- `POST /api/v1/import/delete-rule`
- `POST /api/v1/import/preview-rule`
- `POST /api/v1/import/apply-rule`
- `GET /api/v1/import/get-suggestion-list`
- `POST /api/v1/import/accept-suggestion`
- `POST /api/v1/import/dismiss-suggestion`

**label**

- `POST /api/v1/label/create-label`
- `POST /api/v1/label/update-label`
- `POST /api/v1/label/archive-label`
- `POST /api/v1/label/unarchive-label`
- `POST /api/v1/label/delete-label`
- `POST /api/v1/label/merge-label`
- `POST /api/v1/label/move-label`
- `POST /api/v1/label/sort-label-list`
- `GET /api/v1/label/get-label-list`

**notification**

- `GET /api/v1/notification/get-notification-list`

**payee**

- `POST /api/v1/payee/create-payee`
- `POST /api/v1/payee/update-payee`
- `POST /api/v1/payee/archive-payee`
- `POST /api/v1/payee/unarchive-payee`
- `POST /api/v1/payee/delete-payee`
- `POST /api/v1/payee/merge-payee`
- `POST /api/v1/payee/move-payee`
- `POST /api/v1/payee/sort-payee-list`
- `GET /api/v1/payee/get-payee-list`

**recurring**

- `GET /api/v1/recurring/get-recurring-transaction-list`
- `POST /api/v1/recurring/create-recurring-transaction`
- `POST /api/v1/recurring/update-recurring-transaction`
- `POST /api/v1/recurring/delete-recurring-transaction`
- `POST /api/v1/recurring/post-recurring-transaction`
- `POST /api/v1/recurring/skip-recurring-transaction`
- `POST /api/v1/recurring/complete-recurring-transaction`
- `POST /api/v1/recurring/uncomplete-recurring-transaction`

**tag**

- `POST /api/v1/tag/create-tag`
- `POST /api/v1/tag/update-tag`
- `POST /api/v1/tag/archive-tag`
- `POST /api/v1/tag/unarchive-tag`
- `POST /api/v1/tag/delete-tag`
- `POST /api/v1/tag/merge-tag`
- `POST /api/v1/tag/move-tag`
- `POST /api/v1/tag/sort-tag-list`
- `GET /api/v1/tag/get-tag-list`

**transaction**

- `POST /api/v1/transaction/create-transaction`
- `POST /api/v1/transaction/update-transaction`
- `POST /api/v1/transaction/move-transaction`
- `POST /api/v1/transaction/delete-transaction`
- `GET /api/v1/transaction/get-transaction-list`
- `GET /api/v1/transaction/get-account-transaction-list`
- `GET /api/v1/transaction/export-transaction-list`
- `POST /api/v1/transaction/import-transaction-list`

**user**

- `GET /api/v1/user/get-user-data`
- `GET /api/v1/user/get-option-list`
- `POST /api/v1/user/update-budget`
- `POST /api/v1/user/update-currency`
- `POST /api/v1/user/update-name`
- `POST /api/v1/user/update-avatar`
- `POST /api/v1/user/update-report-period`
- `POST /api/v1/user/update-language`

### Routes no app token may call

115 routes, denied to `read` and `write` tokens alike (the three `POST` exceptions above aside). A call answers the frozen 401.

- **account** (`/api/v1/account/...`): `POST grant-access`, `POST accept-access`, `POST decline-access`, `POST revoke-access`
- **apps** (`/api/v1/apps/...`): `GET get-app-list`, `POST preview-app`, `POST install-app`, `POST update-app`, `POST uninstall-app`, `POST approve-app`, `POST set-app-order`, `POST set-app-notifications`, `POST issue-app-code`, `GET get-app-activity-list`, `GET get-app-notification-list`, `POST set-app-launcher`
- **authserver** (`/api/v1/authserver/...`): `GET get-authorization-request`, `POST approve-authorization`, `POST decline-authorization`, `GET get-connected-app-list`, `POST revoke-connected-app`
- **budget** (`/api/v1/budget/...`): `POST update-budget`, `POST clone-budget`, `POST grant-access`, `POST accept-access`, `POST revoke-access`, `POST decline-access`, `POST add-account`
- **connection** (`/api/v1/connection/...`): `GET get-connection-list`, `POST generate-invite`, `POST delete-invite`, `POST accept-invite`, `POST delete-connection`
- **desktop** (`/api/v1/desktop/...`): `GET get-profile-list`, `POST open-profile`, `POST create-profile`, `POST set-password`, `POST remove-password`
- **import** (`/api/v1/import/...`): `POST create-source`, `GET get-source-list`, `POST delete-source`, `POST link-account`, `POST ignore-account`, `POST unlink-account`, `GET get-bridge-list`, `POST update-source-pending`, `GET get-pending-transaction-list`, `POST suggest-match-text`, `POST classify-rows`, `POST ingest-apple-wallet-event`, `POST claim-setup-token`, `GET get-credential-key`, `POST set-credential-key`, `POST list-external-accounts`, `POST sync-source`
- **notification** (`/api/v1/notification/...`): `GET get-settings`, `POST update-settings`, `POST start-channel-link`, `POST confirm-channel-link`, `POST cancel-channel-link`, `POST disconnect-channel`, `POST add-channel-device`, `POST remove-channel-device`, `POST send-test-notification`, `POST dismiss-notification`
- **oauth** (`/api/v1/oauth/...`): `GET get-provider-list`, `POST start-login`, `GET callback-google`, `GET callback-oidc`, `POST callback-apple`, `POST exchange-handoff`, `POST start-link`, `POST complete-link`, `GET get-identity-list`, `POST unlink-identity`
- **onboarding** (`/api/v1/onboarding/...`): `POST save-categories`, `POST save-accounts`, `POST save-plan`, `POST finish-import`, `GET get-plan-suggestions`, `GET suggest-icon`, `POST apply-suggested-icon`
- **system** (`/api/v1/system/...`): `GET get-update-info`
- **transaction** (`/api/v1/transaction/...`): `GET suggest-import-columns`, `POST read-statement`
- **user** (`/api/v1/user/...`): `POST login-user`, `POST register-user`, `POST remind-password`, `POST reset-password`, `POST confirm-email`, `POST resend-verification-code`, `POST logout-user`, `GET get-session-list`, `POST revoke-session`, `POST revoke-other-sessions`, `GET get-personal-token-list`, `POST create-personal-token`, `POST revoke-personal-token`, `POST update-password`, `POST request-email-change`, `POST confirm-email-change`, `POST resend-email-change-code`, `POST create-billing-link`, `GET get-billing-access`, `POST update-number-format`, `POST update-analytics`, `POST update-ai`, `POST update-ai-suggestions`, `POST update-last-seen-version`, `POST update-onboarding`, `POST complete-onboarding`, `POST update-inactivity-period`, `POST request-user-deletion`, `POST confirm-user-deletion`, `POST schedule-user-deletion`

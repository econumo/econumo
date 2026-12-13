# Routes an app token may call

Derived from the Econumo repository: `internal/web/middleware/appaccess.go` (`AppAccessRoutes`,
`AppLauncherPath`, `AppNotifySendPath`, `AppNotifyClearPath`), `internal/web/middleware/auth.go`
(`ReadScopePaths` and the scope gate) and `docs/apps.md` ("What a token reaches"). Generated on
2026-12-11 from the embedded apps branch. If this disagrees with `docs/apps.md` in the Econumo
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
payments, debts, payees, folders, connections and import data all need `"access": "write"`, even
when the app only reads them. No app route edits or deletes categories, tags, payees, labels,
accounts, budgets, currencies, debts, recurring payments or settings, whatever its access; the
one way an app creates any of them is a CSV import (`transaction/import-transaction-list`) creates the accounts, categories, payees, tags and labels its rows name that do not exist yet.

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

46 routes. `GET` routes are reads; every `POST` is a write. A `write` app reads your data, writes transactions and budget comments, and brings data in through the import routes; every route that writes structure (accounts, folders, budgets, envelopes, limits, categories, tags, payees, labels, currencies, debts, recurring payments), settings or import setup (queue skip and discard, rules, suggestions) is closed. Exception: a CSV import (`transaction/import-transaction-list`) creates the accounts, categories, payees, tags and labels its rows name that do not exist yet. Importing, retrying or re-importing a queued bank transaction creates only the transaction and starts no AI step.

**account**

- `GET /api/v1/account/get-account-list`
- `GET /api/v1/account/get-folder-list`

**apps**

- `POST /api/v1/apps/send-app-notification`
- `POST /api/v1/apps/clear-app-notification`

**budget**

- `GET /api/v1/budget/get-budget`
- `GET /api/v1/budget/get-budget-list`
- `GET /api/v1/budget/get-budget-plan`
- `GET /api/v1/budget/get-transaction-list`
- `GET /api/v1/budget/get-comment-list`
- `POST /api/v1/budget/create-comment`
- `POST /api/v1/budget/update-comment`
- `POST /api/v1/budget/delete-comment`

**report**

- `GET /api/v1/report/get-flow-report`
- `GET /api/v1/report/get-net-worth-report`

**category**

- `GET /api/v1/category/get-category-list`

**connection**

- `GET /api/v1/connection/get-connection-list`

**currency**

- `GET /api/v1/currency/get-currency-list`
- `GET /api/v1/currency/get-currency-rate-list`

**debt**

- `GET /api/v1/debt/get-debt-list`
- `GET /api/v1/debt/get-debt`
- `GET /api/v1/debt/get-debt-forecast`

**import**

- `GET /api/v1/import/get-queued-event-list`
- `POST /api/v1/import/import-queued-event`
- `POST /api/v1/import/retry-event`
- `POST /api/v1/import/reimport-link`
- `GET /api/v1/import/get-transaction-import-list`
- `GET /api/v1/import/get-run-list`
- `GET /api/v1/import/get-run`
- `GET /api/v1/import/get-source-history`
- `GET /api/v1/import/get-rule-list`
- `GET /api/v1/import/get-suggestion-list`

**label**

- `GET /api/v1/label/get-label-list`

**notification**

- `GET /api/v1/notification/get-notification-list`

**payee**

- `GET /api/v1/payee/get-payee-list`

**recurring**

- `GET /api/v1/recurring/get-recurring-transaction-list`

**tag**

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

### Routes no app token may call

212 routes, denied to `read` and `write` tokens alike (the three `POST` exceptions above aside). A call answers the frozen 401.

- **account** (`/api/v1/account/...`): `POST create-account`, `POST update-account`, `POST delete-account`, `POST move-account`, `POST grant-access`, `POST accept-access`, `POST decline-access`, `POST revoke-access`, `POST create-folder`, `POST update-folder`, `POST hide-folder`, `POST show-folder`, `POST replace-folder`, `POST move-folder`
- **apps** (`/api/v1/apps/...`): `GET get-app-list`, `POST preview-app`, `POST install-app`, `POST update-app`, `POST uninstall-app`, `POST approve-app`, `POST set-app-order`, `POST set-app-notifications`, `POST issue-app-code`, `GET get-app-notification-list`, `POST set-app-launcher`
- **audit** (`/api/v1/audit/...`): `GET get-audit-event-list`
- **authserver** (`/api/v1/authserver/...`): `GET get-authorization-request`, `POST approve-authorization`, `POST decline-authorization`, `GET get-connected-app-list`, `POST revoke-connected-app`
- **budget** (`/api/v1/budget/...`): `POST create-budget`, `POST update-budget`, `POST delete-budget`, `POST clone-budget`, `POST archive-budget`, `POST unarchive-budget`, `POST reset-budget`, `POST create-folder`, `POST update-folder`, `POST delete-folder`, `POST move-folder`, `POST create-envelope`, `POST update-envelope`, `POST delete-envelope`, `POST grant-access`, `POST accept-access`, `POST revoke-access`, `POST decline-access`, `POST add-account`, `POST remove-account`, `POST change-element-currency`, `POST set-limit`, `POST move-element`
- **category** (`/api/v1/category/...`): `POST create-category`, `POST update-category`, `POST archive-category`, `POST unarchive-category`, `POST delete-category`, `POST merge-category`, `POST move-category`, `POST sort-category-list`
- **connection** (`/api/v1/connection/...`): `POST generate-invite`, `POST delete-invite`, `POST accept-invite`, `POST delete-connection`
- **currency** (`/api/v1/currency/...`): `POST create-currency`, `POST update-currency`, `POST delete-currency`, `POST hide-currency`, `POST show-currency`, `POST hide-all-currencies`, `POST show-all-currencies`
- **debt** (`/api/v1/debt/...`): `POST create-debt`, `POST update-debt`, `POST delete-debt`, `POST mark-debt-paid-off`, `POST reopen-debt`, `POST move-debt`, `POST reconcile-debt`, `POST delete-debt-reconciliation`, `POST add-debt-rate-change`, `POST delete-debt-rate-change`
- **desktop** (`/api/v1/desktop/...`): `GET get-profile-list`, `POST open-profile`, `POST create-profile`, `POST set-password`, `POST remove-password`
- **import** (`/api/v1/import/...`): `POST create-source`, `GET get-source-list`, `POST delete-source`, `POST link-account`, `POST ignore-account`, `POST unlink-account`, `GET get-bridge-list`, `POST update-source-pending`, `GET get-pending-transaction-list`, `POST skip-queued-event`, `POST unskip-queued-event`, `POST discard-event`, `POST create-rule`, `POST update-rule`, `POST delete-rule`, `POST preview-rule`, `POST apply-rule`, `POST accept-suggestion`, `POST dismiss-suggestion`, `POST suggest-match-text`, `POST classify-rows`, `POST ingest-apple-wallet-event`, `POST claim-setup-token`, `GET get-credential-key`, `POST set-credential-key`, `POST list-external-accounts`, `POST sync-source`
- **label** (`/api/v1/label/...`): `POST create-label`, `POST update-label`, `POST archive-label`, `POST unarchive-label`, `POST delete-label`, `POST merge-label`, `POST move-label`, `POST sort-label-list`
- **notification** (`/api/v1/notification/...`): `GET get-settings`, `POST update-settings`, `POST start-channel-link`, `POST confirm-channel-link`, `POST cancel-channel-link`, `POST disconnect-channel`, `POST add-channel-device`, `POST remove-channel-device`, `POST send-test-notification`, `POST dismiss-notification`
- **oauth** (`/api/v1/oauth/...`): `GET get-provider-list`, `POST start-login`, `GET callback-google`, `GET callback-oidc`, `POST callback-apple`, `POST exchange-handoff`, `POST start-link`, `POST complete-link`, `GET get-identity-list`, `POST unlink-identity`
- **onboarding** (`/api/v1/onboarding/...`): `POST save-categories`, `POST save-accounts`, `POST save-plan`, `POST finish-import`, `GET get-plan-suggestions`, `GET suggest-icon`, `POST apply-suggested-icon`
- **payee** (`/api/v1/payee/...`): `POST create-payee`, `POST update-payee`, `POST archive-payee`, `POST unarchive-payee`, `POST delete-payee`, `POST merge-payee`, `POST move-payee`, `POST sort-payee-list`
- **recurring** (`/api/v1/recurring/...`): `POST create-recurring-transaction`, `POST update-recurring-transaction`, `POST delete-recurring-transaction`, `POST post-recurring-transaction`, `POST skip-recurring-transaction`, `POST complete-recurring-transaction`, `POST uncomplete-recurring-transaction`
- **system** (`/api/v1/system/...`): `GET get-update-info`
- **tag** (`/api/v1/tag/...`): `POST create-tag`, `POST update-tag`, `POST archive-tag`, `POST unarchive-tag`, `POST delete-tag`, `POST merge-tag`, `POST move-tag`, `POST sort-tag-list`
- **transaction** (`/api/v1/transaction/...`): `GET suggest-import-columns`, `POST read-statement`
- **user** (`/api/v1/user/...`): `POST login-user`, `POST register-user`, `POST remind-password`, `POST reset-password`, `POST confirm-email`, `POST resend-verification-code`, `POST logout-user`, `GET get-session-list`, `POST revoke-session`, `POST revoke-other-sessions`, `GET get-personal-token-list`, `POST create-personal-token`, `POST revoke-personal-token`, `POST update-budget`, `POST update-currency`, `POST update-name`, `POST update-avatar`, `POST update-password`, `POST request-email-change`, `POST confirm-email-change`, `POST resend-email-change-code`, `POST create-billing-link`, `GET get-billing-access`, `POST update-report-period`, `POST update-language`, `POST update-number-format`, `POST update-analytics`, `POST update-ai`, `POST update-ai-suggestions`, `POST update-last-seen-version`, `POST update-onboarding`, `POST complete-onboarding`, `POST update-inactivity-period`, `POST request-user-deletion`, `POST confirm-user-deletion`, `POST schedule-user-deletion`

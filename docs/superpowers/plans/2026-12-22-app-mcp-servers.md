# App MCP Servers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An official embedded app can run its own MCP server that AI assistants sign in to with Econumo's OAuth, with Checklists as the first one.

**Architecture:** The app names its MCP path in the manifest; Econumo shows the address and issues tokens bound to that address (`resource`, scope `app_mcp`), which no Econumo route admits. The app asks `POST /oauth/introspect` about each token and serves its tools itself.

**Tech Stack:** Go (stdlib HTTP, sqlc, SQLite and PostgreSQL), React + TypeScript, `github.com/modelcontextprotocol/go-sdk` v1.9.1.

**Spec:** `docs/superpowers/specs/2026-12-22-app-mcp-servers-design.md`. Read it first; it decides anything this plan leaves out.

## Global Constraints

- Scope name `app_mcp`; not listed in the authorization server metadata; admitted on no Econumo route.
- App resource = `App.Origin + Manifest.MCP`, compared as exact text; `https`, or `http` on a loopback host.
- Only global apps with a `SecretHash` have an app resource.
- Lock order: user row, then client rows in id order, each in its strongest mode from the start.
- SQLite and PostgreSQL answer identically. Migration version `20261230000000` on both.
- Every `/api/v1` change regenerates OpenAPI (`make swagger`) and goldens (`UPDATE_GOLDEN=1 go test ./internal/test/{apiparity,mcpparity}/`); inspect the diff.
- Every i18n key is in all 11 catalogues; match each catalogue's register.
- Comments only for non-obvious reasons. No session, task or requester references anywhere: the repositories are public.
- Run only the tests of the packages you change; full suites run in CI. Go: `export PATH=$PATH:/usr/local/go/bin`.

## Review Focus

1. An existing Claude connection to Econumo refreshes with `resource=<Econumo>/mcp` after the upgrade: it must keep working (Task 4).
2. Connecting Checklists with a client that is already connected to Econumo: the first connection survives (Task 4).
3. Uninstall, install again, use the old connection: refused (Tasks 5 and 6).
4. Econumo is down while an assistant calls the app: 503 and a clear message, no new sign-in (Task 8).
5. "Add milk" for a user whose app grant expired: adding still works; only sharing says to open the app (Task 9).

---

### Task 1: Manifest field and address

**Files:** Modify `internal/model/app.go`, `internal/model/app_dto.go`, `internal/authserver/install.go` (`appView`), `internal/cli` (`app:show`), `internal/authserver/usecase.go`. Create `internal/authserver/appresource.go`. Tests beside them.

**Interfaces — Produces:**
- `AppManifest.MCP string` (`json:"mcp,omitempty"`)
- `func appAddress(c *model.OAuthClient) string`: the address by identity alone, "" when the app has none (no `App`, not global, no secret, no `MCP`, scheme rule)
- `func (s *Service) appResource(c *model.OAuthClient) string`: `appAddress`, or "" while the app is unavailable (inert, excluded, server disabled); for showing it
- `AppView.MCPURL string` (`json:"mcpUrl"`)

- [ ] **Step 1: Failing tests.** `TestAppManifestMCP`: `/mcp` and `/api/mcp` accepted; `/`, `mcp`, `//x/mcp`, `/../mcp`, `/mcp?x=1`, `/mcp#a`, `/.well-known/mcp`, `https://x/mcp` are `ErrAppManifestInvalid`; absent stays "". `TestAppResource`: global+secret at `https://checklists.example` gives `https://checklists.example/mcp`; "" for public, user-installed and `http://192.168.1.20` apps; `http://localhost:9100` is allowed; an inert or excluded app keeps its `appAddress` and has no `appResource`.
- [ ] **Step 2: Run, expect FAIL.** `go test ./internal/model/ ./internal/authserver/ -run 'MCP|AppResource'`
- [ ] **Step 3: Implement.** Validation: `ValidAppPath`, no `?#`, not `/`, not `underWellKnown`. `app:show` prints `MCP address: <url>` when set.
- [ ] **Step 4: Run, expect PASS**; regenerate OpenAPI and goldens (only `"mcpUrl"` appears).
- [ ] **Step 5: Commit** `feat(apps): Read an app's MCP address from its manifest`.

### Task 2: Storage

**Files:** Create `internal/infra/storage/migrations/{sqlite,pgsql}/20261230000000.sql`. Modify `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth_server.sql` (then `sqlc generate`), `internal/authserver/repo/*`, `internal/authserver/repository.go`, `internal/model/{token,authserver}.go`, `internal/test/upgradetest/seed.go` if it seeds no grant with a spent refresh token.

**Interfaces — Produces:**
- `model.TokenScopeAppMCP TokenScope = "app_mcp"` (`ParseTokenScope` unchanged)
- `OAuthAuthorizationCode` and `OAuthGrant` gain `ResourceClientID, ResourceApprovalID *vo.Id`; `OAuthGrant` gains `Resource string` ("" = Econumo's own)
- `ConnectedGrant.ResourceName string` (the resource client's name, "" for Econumo's own)
- `ListClientGrants`, `RevokeClientGrants`, `DeleteClientCodes` match `client_id = ? OR resource_client_id = ?`
- `RevokeOtherGrants(ctx, userID, clientID, keepID vo.Id, resource string, now)` only same-resource grants; its caller in `token.go` passes "" until Task 4
- `RevokeResourceGrants(ctx, resourceClientID vo.Id, now time.Time) ([]vo.Id, error)` and `DeleteResourceCodes(ctx, resourceClientID vo.Id, userID *vo.Id) (int64, error)`: matched by `resource_client_id` only
- `FindOfficialAppsByOrigin(ctx, origin string) ([]model.OAuthClient, error)`

Both tables get this check (PostgreSQL: replace the two named constraints; SQLite: rebuild both tables with foreign keys off, following `20261223000000.sql`, recreating every index):

```sql
CHECK ((scope IN ('mcp', 'read') AND approval_id IS NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
    OR (scope = 'app' AND approval_id IS NOT NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
    OR (scope = 'app_mcp' AND approval_id IS NULL AND resource <> '' AND resource_client_id IS NOT NULL AND resource_approval_id IS NOT NULL))
```

- [ ] **Step 1: Failing repo tests**: each of the three shapes round-trips for codes and grants; `app_mcp` without a resource client fails; `ListClientGrants(app)` returns an assistant's grant for that app; `RevokeOtherGrants` leaves a grant with another resource; deleting the app client deletes the assistant's grant; a migration test that a pre-migration live grant and its two spent hashes survive.
- [ ] **Step 2: Run, expect FAIL.** `go test ./internal/authserver/repo/ ./internal/infra/storage/...`
- [ ] **Step 3: Implement**; `.sql` files ASCII only, `;` on the last code line. PostgreSQL uses `SET LOCAL lock_timeout = '5s'` as before.
- [ ] **Step 4: Run, expect PASS**, also with PostgreSQL: `make test-repo-pgsql` limited to `./internal/authserver/repo/`, `go test ./internal/authserver/...`, `make test-upgrade` and the engine comparison. The migration test uses the production runner on a database at the previous version, holding a live grant with two spent hashes, and also checks `resource = ''`, `PRAGMA foreign_key_check` and that every index is back.
- [ ] **Step 5: Commit** `feat(oauth): Store the app an OAuth grant is for`.

### Task 3: Consent for an app

**Files:** Modify `internal/authserver/authorize.go`, `appresource.go`, `internal/model/authserver_dto.go`, `internal/shared/errs/codes.go`. Tests `internal/authserver/appresource_test.go`.

**Interfaces — Consumes:** Tasks 1 and 2. **Produces:**

```go
// target is what one resource and scope resolve to.
type target struct {
	resource string // "" for Econumo's own /mcp
	scope    model.TokenScope
	app      *model.OAuthClient // nil for Econumo's own
}
func (s *Service) resolveTarget(ctx context.Context, client *model.OAuthClient, resource, scope string) (target, *redirectErr, error)
// appReady returns the current approval, or ok=false when the user cannot connect an assistant now.
func (s *Service) appReady(ctx context.Context, userID vo.Id, app *model.OAuthClient) (in *model.OAuthAppInstall, ok bool, err error)
func appMCPNotReady() error // errs.CodeAuthServerAppMCPNotReady = "authserver.app_mcp_not_ready"
// lockClients locks each distinct id once, in id order; exclusive ids with LockClient, others with ShareLockClient.
func (s *Service) lockClients(ctx context.Context, exclusive, shared []vo.Id) error
```

- `AuthorizationRequest.AppApproval` (`appApproval`); `AuthorizationRequestResult` gains `appName`, `appId`, `appPermissions []string` (never null), `appApproval`, `appReady bool` (true for Econumo's own).

- [ ] **Step 1: Failing tests.** `TestResolveTarget`, one row per line of the spec's table: ("", "") → mcp; ("", "app_mcp") → `invalid_target`; (app, "") and (app, "app_mcp") and (app, "app_mcp offline_access") → app_mcp; (app, "read") and (app, "mcp") → `invalid_scope`; (app+"/", "") , (unknown, ""), ("a b", "") → `invalid_target`; an embeddable client with an app resource → `invalid_target`; two official apps at one address → `invalid_target`, also when one of them is excluded. `TestAppReady`: false for an inert or excluded app (which still resolves, so consent answers `appReady: false`, not `invalid_target`), no install, uninstalled, consent_required, `ConnectedOrigin` "" or another origin, an open data deletion; true otherwise. `TestApproveForApp`: a readonly user may approve; the stored code has the app's address, client and approval; a changed `appApproval` is refused with `app_mcp_not_ready` and stores no code; existing scopes behave as before.
- [ ] **Step 2: Run, expect FAIL.**
- [ ] **Step 3: Implement.** In `ApproveAuthorization`: `LockForOAuth`, then `lockClients({client}, {app})` (Econumo's own target keeps today's locking), then resolve and check readiness again, then insert. The 402 check applies only to scope `mcp`.
- [ ] **Step 4: Run, expect PASS**: `go test ./internal/authserver/...`; add a PostgreSQL test with two users approving the same global client for one app at once (no deadlock).
- [ ] **Step 5: Commit** `feat(oauth): Let a user connect an assistant to an app`.

### Task 4: Codes, refresh and replacement

**Files:** Modify `internal/authserver/token.go`, `internal/authserver/oauthhttp/handler.go`. Tests `token_test.go`, `oauthhttp/handler_test.go`.

**Interfaces — Produces:** `func (s *Service) sameResource(stored, presented string) bool`: true when `presented` is ""; a `stored` of "" or `s.ResourceURL()` matches Econumo's own (one trailing slash allowed, as today); anything else must be equal.

- [ ] **Step 1: Failing tests**: exchange with the app's `resource` issues scope `app_mcp`; with Econumo's or another app's → `invalid_target`, code burnt; app uninstalled, or approval replaced, between approval and exchange → `invalid_grant`; the same two cases on refresh; a grant stored with `Resource` "" refreshes with `resource=<issuer>/mcp`, with a trailing slash, and with none; one client connected to Econumo then to an app keeps both grants, and connecting to the app again replaces only the app grant; the cap of 10 for a global client counts per resource; a migrated grant (`Resource` "") is replaced by, and counted with, a new exchange for Econumo; a second official app at the same address, or the assistant turned embeddable, between consent and exchange, and between exchange and refresh → `invalid_grant`. HTTP: more than one `resource` form value (equal, different, or one empty) → `invalid_target` for both grant types, and the code is not consumed.
- [ ] **Step 2: Run, expect FAIL.**
- [ ] **Step 3: Implement.** For an `app_mcp` code or grant: `lockClients(nil, {client, app})` after the user lock, load both clients again and call `resolveTarget` with the stored resource and scope; the app found must be `ResourceClientID`, `appReady` must hold and the approval id must equal `ResourceApprovalID`. Grants of every other scope always store `Resource` "", although their codes hold `ResourceURL()`. An `app_mcp` grant never sets `connected_origin`.
- [ ] **Step 4: Run, expect PASS.**
- [ ] **Step 5: Commit** `feat(oauth): Issue tokens bound to one app`.

### Task 5: Ending a connection

**Files:** Modify `internal/authserver/{grants,invalidate,install,manifest,wipe}.go`, `internal/model/authserver_dto.go`. Tests `grants_test.go`, `invalidate_test.go`, `manifest_test.go`.

**Interfaces — Produces:** `ConnectedAppResult.ResourceName string` (`json:"resourceName"`).

- [ ] **Step 1: Failing tests**: after each of `UninstallApp`, `DisconnectApp`, `DeleteApp`, a permission change by `RefreshApp`, and `ApproveApp` with another optional permission, the assistant's grant is revoked, its tokens too (`fakeCreds.revoked`), and its codes are gone, while the assistant's grant for Econumo stays; `RevokeConnectedApp` on an `app_mcp` grant ends that grant only and leaves the app's approval, also when the client has since become embeddable; `RefreshApp` and `SetAppURL` with a changed or removed `mcp` revoke the assistants' grants and codes and keep approvals and app grants; changing the path back revives nothing.
- [ ] **Step 2: Run, expect FAIL.**
- [ ] **Step 3: Implement.** `revokeUserAppGrants` also takes grants whose `ResourceClientID` is the client and deletes the user's resource codes. For a changed address, add `invalidation.resourceOnly func() bool`, read after `before` ran under the final locks: when true only resource grants and codes are dropped. `before` decides it from the client read there; a changed origin or permission list always wins and drops everything. Test: the first transaction sees only a changed path, a concurrent update changes the permissions, and the approvals are dropped; and both changing at once. `RefreshApp`'s return value still means "the permissions changed".
- [ ] **Step 4: Run, expect PASS** on both engines.
- [ ] **Step 5: Commit** `feat(oauth): End an assistant's access together with the app`.

### Task 6: Introspection

**Files:** Create `internal/authserver/introspect.go`, `introspect_test.go`. Modify `internal/user/oauth_tokens.go`, `internal/authserver/ports.go`, `internal/authserver/oauthhttp/handler.go`, `internal/web/router/router.go`, the server wiring of the limiter, `internal/test/apiparity`'s OAuth route list if it has one, `web/sw/sw.test.ts`.

**Interfaces — Produces:**

```go
// user: a read of a live OAuth token by its raw value; writes nothing. ok=false for anything else.
type OAuthTokenInfo struct { TokenID, UserID, GrantID vo.Id; Scope TokenScope; LastUsedAt, ExpiresAt time.Time } // package model
func (s *Service) LookupOAuthToken(ctx context.Context, raw string) (model.OAuthTokenInfo, bool, error)
// live=false when a revocation won the race: the answer is then inactive. Same interval, activity stamp first, and
// conditional update as Authenticate, whose code it shares; never moves the expiry.
func (s *Service) TouchOAuthToken(ctx context.Context, info model.OAuthTokenInfo) (live bool, err error)
// authserver
func (s *Service) Introspect(ctx context.Context, clientID, clientSecret, token string) (model.Introspection, error)
```

- `model.Introspection`: `Active bool` (`active`), and with `omitempty` `scope, token_type, client_id, sub, aud, iss, exp`.
- Route `POST /oauth/introspect`, `oauthhttp.RateScopeIntrospect = "oauth_introspect"`: counts only failed client authentication, 429 like `/oauth/app-data-deletion`. Metadata gains `introspection_endpoint` and `introspection_endpoint_auth_methods_supported` (`client_secret_post`, `client_secret_basic`).

- [ ] **Step 1: Failing tests**: the spec's active answer with every value; exactly `{"active":false}` for an unknown token, expired token, revoked grant, scopes `mcp`/`read`/`app`, another app's token, uninstalled app, reinstalled app (new approval), changed path, inert, excluded, open deletion, deactivated user, user marked for deletion, a token revoked between lookup and touch; both client authentication methods; repeated wrong secrets reach 429 while any number of inactive answers does not stop a following valid request; an inactive answer changes neither token nor grant timestamps, an active one does; wrong secret, public client and user-installed app are 401 `invalid_client`; `no-store`; the token in the query string is ignored. In `internal/web/middleware`: an `app_mcp` principal is refused on `/mcp` with `AllowMCPScope` and, through the real `server.BuildAPI` handler, on every authenticated `/api/v1` route; and such a request writes nothing: with `X-Timezone` the stored timezone stays, and so do the token's `last_used_at` and the user's last activity.
- [ ] **Step 2: Run, expect FAIL.**
- [ ] **Step 3: Implement**; share the client-credential parsing with the token handler. `user.Service.Authenticate` refuses scope `app_mcp` with "Invalid access token" right after reading the token, before any write: everything behind it (the timezone tracker, the scope gate) then never sees one.
- [ ] **Step 4: Run, expect PASS.**
- [ ] **Step 5: Commit** `feat(oauth): Tell an app whose token it received`.

### Task 7: Interface and documents

**Files:** Modify `web/src/api/{authserver,apps}.ts` and `dto/`, `web/src/features/authserver/{ConsentPage,ConnectedAppsPage,groupConnectedApps}.tsx?`, `web/src/features/apps/AppSettingsDialog.tsx`, `web/src/lib/metrics.ts`, `locales/*.json`, `docs/{apps,mcp-setup,regression-test-plan}.md`, `docs/internals/{mcp-oauth-server,embedded-apps,audit-log}.md`. Create `web/src/features/apps/AppMcpSection.tsx`. Tests beside them.

English copy (translate into the other 10):

| Key | Text |
|---|---|
| `apps.mcp.title` | AI assistants |
| `apps.mcp.hint` | Add this address to Claude or another AI assistant as an MCP server. It signs in with your Econumo account. |
| `apps.mcp.copy` / `apps.mcp.copied` | Copy address / Address copied |
| `authserver.consent.titleApp` | Connect an assistant to {app} |
| `authserver.consent.wantsApp` | wants to use {app} as you. |
| `authserver.consent.appAccess` | It can do what {app} offers to AI assistants, which can include changing, sharing and deleting. |
| `authserver.consent.appData` | It can't use Econumo itself, but it sees what {app} shows. {app} can use from Econumo: |
| `authserver.consent.appNotReady` | Open {app} in Econumo first, then connect the assistant again. |
| `authserver.consent.openApp` | Open {app} |
| `authserver.apps.forApp` | for {app} |
| `errors.authserver.app_mcp_not_ready` | Open the app in Econumo first, then connect the assistant again. |

- [ ] **Step 1: Failing tests**: the section shows the address for an approved app with `mcpUrl`, copies it and fires `METRICS.APP_MCP_URL_COPY` (`appMcpUrlCopy`); it is absent for "" , for an unapproved app and when the field is missing (a saved list from before); consent for an app shows the app's texts and permissions and never `authserver.consent.fullAccess`; `appReady: false` shows the link and no Allow; the approve call carries `appApproval`; `authorizationRequestFromSearch` with two `resource` values sends both joined by a space; Connected apps shows "for Checklists" and does not group that row with the same assistant's Econumo connection.
- [ ] **Step 2: Run, expect FAIL.** `cd web && pnpm vitest run src/features/authserver src/features/apps src/api`
- [ ] **Step 3: Implement.** Reuse the copy control and address style of `ConnectedAppsPage`.
- [ ] **Step 4: Run, expect PASS**; also `pnpm typecheck` (or the repo's equivalent), `make web-lint`, `go test ./internal/test/i18ntest/`.
- [ ] **Step 5: Documents.** `docs/apps.md`: the manifest row and a chapter "An MCP server for AI assistants" (challenge, metadata document, introspection request and answer, ask on every request, 503 when Econumo is down, `Origin`, one Econumo per address, official apps only, never create a user, treat stored text as data) plus lines in "Limits" and "Security checklist". Regression items for the settings section, both consent states, Connected apps and uninstall.
- [ ] **Step 6: Commit** `feat(apps): Show an app's MCP address and its consent`.

### Task 8: Shared server code (`econumo-apps`, companion worktree)

**Files:** Create `internal/econumo/introspect.go`, `internal/appmcp/{appmcp,auth}.go`. Modify `internal/econumoapp/econumoapp.go`, `internal/appauth` (expose `Introspect`), `go.mod`. Tests beside them.

**Interfaces — Produces:**

```go
// econumo
type TokenOwner struct{ UserID, ClientID, Audience, Issuer string; ExpiresAt time.Time }
var ErrTokenInactive = errors.New("econumo: token not active")
func (o *OAuth) Introspect(ctx context.Context, token string) (TokenOwner, error) // 10 s limit
// econumoapp
Manifest.MCP string // `json:"mcp,omitempty"`
// appmcp
type Config struct{ AppURL, Path, Issuer, Name, Version, Instructions string }
type Authenticator interface{ Introspect(ctx context.Context, token string) (econumo.TokenOwner, error) }
type Users interface{ UserExists(ctx context.Context, userID string) (bool, error) }
func Register(mux *http.ServeMux, c Config, a Authenticator, u Users, tools func(*sdk.Server))
func UserID(ctx context.Context) string
func ToolError(err error) (*sdk.CallToolResult, error) // errs validation/not-found/forbidden become readable tool errors; others are logged and answered "Something went wrong"
```

- [ ] **Step 1: Failing tests** with a fake Econumo: no token → 401 with the exact challenge of the spec and the metadata document at `/.well-known/oauth-protected-resource/mcp` (CORS `*`); a non-`eco_oat_` token → 401 without calling Econumo; inactive, wrong `aud`, wrong `iss` → 401; Econumo 500, timeout or 401 `invalid_client` → 503 without `WWW-Authenticate`; a foreign `Origin` → 403, own or none → served; an unknown user → every tool answers the error "Open Checklists in Econumo first, then try again." (`Name` from `Config`) and creates no row; the token never appears in the log; body limit 1 MiB.
- [ ] **Step 2: Run, expect FAIL.** `go test ./internal/econumo/ ./internal/econumoapp/ ./internal/appmcp/`
- [ ] **Step 3: Implement**: `StreamableHTTPOptions{Stateless: true, JSONResponse: true, DisableLocalhostProtection: true}` as Econumo.
- [ ] **Step 4: Run, expect PASS. Step 5: Commit** `feat: Shared MCP server for apps`.

### Task 9: Checklists tools (`econumo-apps`)

**Files:** Create `apps/checklists/internal/checklist/mcp/{mcp,read,lists,items}.go` and tests. Modify `apps/checklists/internal/checklist/service.go` and `tasks.go` (`Today(ctx, userID)` exported over the stored timezone), `apps/checklists/internal/server/server.go`, `apps/checklists/{README,CLAUDE}.md`, `docs/design.md`, `docs/architecture.md`, `docs/adding-an-app.md`.

**Interfaces — Consumes:** Task 8. **Produces:** `func Register(s *sdk.Server, svc *checklist.Service)`; `Manifest(cfg).MCP = "/mcp"`.

| Tool (`checklists_` +) | Input | Service call |
|---|---|---|
| `list` | none | `List` |
| `get` | `checklist_id` | `Get(…, -1)` |
| `get_agenda` | none | `Agenda(Today)` |
| `list_connections` | `checklist_id` | `Connections` |
| `create` | `name` | `Create` |
| `rename` | `checklist_id`, `name` | `Rename` |
| `move` | `checklist_id`, `after_id?` | `MoveChecklist` |
| `delete`, `leave` | `checklist_id` | `Delete`, `Leave` |
| `update_members` | `checklist_id`, `add_user_ids?`, `remove_user_ids?` | `UpdateMembers` |
| `add_items` | `checklist_id`, `texts` (1–100) | `AddItems`, UUIDv7 ids |
| `update_item` | `item_id`, `text` | `EditItem` |
| `move_item` | `item_id`, `after_id?` | `MoveItem` |
| `delete_item` | `item_id` | `DeleteItem` |
| `set_checked` | `item_id`, `checked` | `CheckItem` |
| `uncheck_items`, `clear_checked` | `checklist_id`, `item_ids` | same names |
| `set_due` | `item_id`, `due_on` ("" clears), `repeat?`, `move_series?` | `SetItemDue` |
| `set_assignee` | `item_id`, `user_id` ("" clears) | `SetItemAssignee` |
| `tick_item` | `item_id`, `due_on` | `TickItem`, new tick id, today "" |
| `undo_tick` | `item_id`, `tick_id`, `due_on?` | `UndoTick` |
| `set_timezone` | `timezone` | `SetTimezone` |

Writes answer the checklist without its items, plus what changed (`items` added with ids; `tick_id`; the changed item), so a 500-item list is not repeated on each call.

- [ ] **Step 1: Failing tests** through an SDK client over HTTP: exactly these 22 names with the annotations of the spec; `list` → `add_items ["milk"]` → `get` shows it and returns the ids; a member cannot `delete` ("Only the checklist's owner can do this"); another user's list is "Checklist not found"; `set_checked` on a repeating item says to use `checklists_tick_item`; `tick_item` twice with the same `due_on` moves the date once; with a user in `Pacific/Auckland` the agenda uses their day; with an expired app grant `add_items` works, `list_connections` and adding a person say to open the app, and removing a person works; `list` and `get` do not call the watcher's `Opened`, while REST still does; every one of the 22 tools is called at least once with its effect checked, `set_assignee` with a person id taken from `get`; `tick_item` then `undo_tick` restores the date, a repeated tick answers `"applied": false` with no `tick_id`. Deletion race: for `create` and `set_timezone`, pause after the user check, delete the user, resume: no `users` row, list or preference of theirs exists.
- [ ] **Step 2: Run, expect FAIL.** `make checklists/go-test` or `go test ./apps/checklists/internal/checklist/... ./apps/checklists/internal/server/`
- [ ] **Step 3: Implement**, with the server instructions of the spec. `Service` gains reads without `Opened` and a tick that reports whether it applied; the REST methods keep their behaviour by calling them. Where a foreign key does not already stop a write after deletion, make the write conditional on the `users` row.
- [ ] **Step 4: Run, expect PASS. Step 5: Commit** `feat(checklists): Tools for AI assistants`.

### Task 10: `build-econumo-app` skill (`econumo/skills`, companion worktree)

- [ ] Add the manifest field, the chapter's rules and the checklist lines of `docs/apps.md` to the skill and its references; add conformance checks (metadata document, 401 challenge, introspection on every request). Follow that repository's version rule. Commit `feat(build-econumo-app): MCP servers for AI assistants`.

### Task 11: End to end with a real client

- [ ] Run this branch's Econumo and Checklists on two local ports with synthetic data, register the app with a secret, install and open it. With Claude Code in a separate `CLAUDE_CONFIG_DIR`: `claude mcp add`, `claude mcp login --no-browser`, approve on the consent page, `claude mcp list` shows it connected; add "milk" by a tool call and see it in the app; the same token is 401 on Econumo's `/mcp`; revoke under Connected apps, the next call is 401; connect again, uninstall, the next call is 401. Record what was done and fix what fails.

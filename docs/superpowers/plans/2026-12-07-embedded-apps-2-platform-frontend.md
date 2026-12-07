# Embedded apps, PR 2: Platform frontend — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make embedded apps usable from the SPA: Settings → Apps (order, available official apps, install by address), the approval screen, sidebar launchers, the app page and the settings frame with the frame handshake, Connected apps grouped by app, `docs/apps.md` with a reference client, the small backend additions they need, and the `ECONUMO_APPS_USER_INSTALL` default turned ON.

**Architecture:** A new SPA feature `web/src/features/apps` sits on a new API module `web/src/api/apps.ts` and its own persisted query root `['apps']`. The shell-to-app protocol is a pure module (`protocol.ts`, no React); the handshake is a pure controller (`frameController.ts`) that owns the mount generation, the binding re-checks and the single in-flight authorize; `AppFrameHost` only wires DOM events to it. Pages (`AppPage`, `AppsSettingsPage`, `AppSettingsPage`) decide which state to show from the app list and the controller's refusals. The backend gains an additive `messageCode` on the app routes' coded errors, `clientId`/`isEmbeddable` on `get-connected-app-list`, two runtime config flags, and the default flip.

**Tech Stack:** React 19 + TypeScript, Vite, TanStack Query 5 (persisted through `web/src/lib/queryPersist.ts`), Zustand 5, react-router 8, next-themes, @dnd-kit via `SortableList`, vitest + Testing Library + msw (or `vi.mock` of the api module, as the existing authserver tests do), oxlint; Go 1.27 for the backend task (sqlc, swaggo, apiparity goldens).

**Spec:** `docs/superpowers/specs/2026-11-29-embedded-apps-design.md`. Read ALL of it. Precedence, highest first: "Frontend rules (Codex review ... for pull request 2)", then "Hardening rules", then the rest. This plan is "Build order" item 2 only. NOT in this PR: notification switches, permission lines, the dot, the activity log, anything of PRs 3-5.

## Global Constraints

Every task's requirements implicitly include these, and the "Decisions" and "Shared contracts" sections below. Spec text is quoted verbatim.

**Security rules of the shell (spec, verbatim):**

- Frame lifetime: "A frame belongs to one user, one app and one mount. Each frame and each authorization attempt is bound to the session token, user id, backend, client, origin, surface and a unique mount generation; all are re-checked before a code is requested and again before it is delivered. A frame is torn down, and its pending hand-off dropped, on sign-out, a session change in another tab (today only the app lock triggers a reload there), the app lock, navigation away, an iframe reload, and a manifest or approval change. React StrictMode mounts twice: authorize requests are correlated to the generation, and a duplicate `ready` never mints a second code. Retry makes a new generation."
- Dispatcher: "A message is acted on only if it is an object with `econumo === 1`, a known `type` for its direction, a valid payload, `event.origin` equal to the approved origin and `event.source` equal to the current frame's window. Only `authorize` obtains a credential. `ready` initializes. `route` updates the current app's `p`. `navigate` goes through an explicit allowlist. `launcher` changes only this app's text in this tab, cut to 40 characters with control characters removed. The shell never forwards API calls and never accepts a client, user or origin named by the app. `title`, `resize` and `focus` requests do not exist. Everything else does nothing."
- "The shell posts only to the manifest origin and accepts messages only from the frame's own window with that origin."
- Navigation: "`navigate` is an allowlist of exact shell destinations with their permitted parameters (home, an account, budget, plan, reports, inbox), not "anything inside the layout": the layout also holds security and settings routes and other apps." "`p` is built with `URLSearchParams`, never by concatenation or by resolving against the shell's origin, and obeys the path rules after decoding, on `route` messages and on direct links alike." "The frame survives changes of `p`; a `route` from the shell is not echoed back. A `route` from the app replaces the URL (`replace: true` only when the app says so; default is push, so Back steps through the app's pages)." "A signed-out deep link to an app is remembered through sign-in, as narrowly validated as the OAuth consent redirect is today."
- Path rules: "Every path (manifest, `route`, `navigate`, a notification's `path`) starts with `/`, has no scheme, host, backslash, `..` segment or control character, and is at most 200 characters." "App paths are validated after percent-decoding as well (control and format characters, double-encoded dot segments)."
- Approval protection: "The approval screen reuses the consent page's protection (visible and focused, real pointer movement or key input, the 500 ms delay, disarm on blur), restarted whenever the facts on screen change. It submits exactly the snapshot it shows; after `manifest_changed` it shows the new facts and asks again. No app message can approve or install. The approval replaces the frame, it is never shown over it."
- Sandbox: "`sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-downloads"`: scripts run; the app keeps its own origin and storage; forms submit; popups open and stay sandboxed (no `allow-popups-to-escape-sandbox`); downloads work; no top navigation. A frame on the shell's own origin is refused outright (scripts plus same-origin would be the shell). The shell's header, title and size are its own. Logos are bounded `<img>` elements with a broken-image and catalogue-icon fallback, never inline SVG, HTML or `<object>`." Plus "no top navigation, `referrerpolicy="no-referrer"`".
- Persistence: "The apps list has its own query root and is persisted for launchers: metadata and logos only, never preview or consent state, codes, verifiers or transient launcher text. A cached `isApproved` never authorizes a live frame; a frame needs a fresh list. Logos (up to 50 at 64 KB) must not crowd the shared snapshot: the plan sets a size policy. Sign-out clears the cache and a late response must not refill it." "the `authserver` root stays unpersisted, and codes and consent state are never cached." "`issue-app-code` is exempt from the SPA's Idempotency-Key interceptor."
- Refusals: "The SPA must never compare translated messages or treat every 400 as a lost approval." "Each refusal has its own transition: approve again, refresh and review, gone or uninstalled, validation, rate limit, retry."
- Anti-goals: "App code never runs on Econumo's origin and never sees the session token." "The sidebar never shows app-supplied markup, never loads anything from an app's server (logos are copies Econumo keeps), and never waits on one." "No new top banner; no code or token is issued for an app before the user approved it." "The shell never holds an app's tokens."
- Analytics: "install, approve, uninstall, open, update, reorder (no activity event yet); properties are access, global and surface only, never name, origin, launcher text or `p`."
- Readonly: "Readonly users get 402 on preview, install and update; approve, uninstall, order and code issue work. The approval screen has its own copy; it does not reuse the redirect consent's readonly text."
- Offline: "Every write, dragging included, reads `useOnline`; both offline guards pass." Both app routes show `OfflineNotice` instead of a frame.

**Repo rules (CLAUDE.md and the user's standing rules):**

- No bold for UI hierarchy: separate levels with cards, colour and size (`font-medium` at most, as the account rows do; no `font-bold`/`font-semibold` added for hierarchy).
- Any type-to-filter picker uses `rankByName` from `web/src/lib/search.ts` (none is planned here; if one appears, use it).
- Attention items go to the Inbox; never a new top banner.
- i18n: every key in all 11 catalogues `locales/{de,en,es,fr,it,nl,pl,pt,ru,uk,zh}.json` (`en` is the reference), placeholders `{name}`, plurals pipe-joined for `pluralPick`. Registers: de Sie, nl u, fr vous, pt European. Every task that adds keys adds them to all 11 catalogues in the same task, translated (check a catalogue's existing wording for similar keys, e.g. `authserver.consent.*`, before translating), so the Go guards in `internal/test/i18ntest` stay green after every task. Verify with `go test ./internal/test/i18ntest/`.
- Comments only for exceptional scenarios and non-obvious why. No section dividers.
- Analytics: keys in `METRICS` (`web/src/lib/metrics.ts`), fired at the shared success point (the mutation hook), `metrics-coverage.test.ts` green. Do NOT add `appAppActivityView` (PR 3; an unfired key fails the coverage test).
- Offline guards: `web/src/lib/offline-coverage.test.ts` and `web/src/lib/offline-notice-coverage.test.ts` stay green without new exemptions (every new writer reads `useOnline`; every new routed page renders `<OfflineNotice` or `<SettingsShell`).
- Goldens: regenerate with `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, inspect the diff, never hand-edit.
- Regression plan: `docs/regression-test-plan.md` gets this step's outcomes (Task 11).
- Every task leaves every repository guard green (Go i18n parity included). After each task the controller runs `git push`; implementers commit only and never push.
- Commands. Go: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1` first. Web (from `web/`): one feature's tests `pnpm exec vitest run <paths>`, typecheck `pnpm exec tsc -b`, lint `pnpm lint`. Every web task's verification runs its tests, `pnpm exec tsc -b` and `pnpm lint`; `make web-test`, `make web-lint`, `make web-bundle` and `make go-test` run once in Task 11; full suites run in CI.

## Decisions taken where the spec leaves a choice

- **Coded errors: additive `messageCode`.** The SPA tells errors apart only by HTTP status today (`web/src/lib/apiError.ts`, `api/client.ts`; the envelope carries no catalogue code). So the eight session app routes (`get-app-list`, `preview-app`, `install-app`, `update-app`, `uninstall-app`, `approve-app`, `set-app-order`, `issue-app-code`) answer a fieldless coded `ValidationError` with `"messageCode": "<catalogue code>"` appended after `errors`. Scoped by a handler wrapper `httpx.WithMessageCode`; every other route's bytes are unchanged. Field-validation errors, 401, 402, 429 and 500 carry no `messageCode` (the SPA reads their status).
- **Refusal transitions** (`appRefusalOf`, Task 2): `authserver.app_not_approved` → `not_approved` (approval screen); `authserver.manifest_changed` → `manifest_changed` (refetch, show new facts, re-arm); `authserver.app_not_found` → `not_found` (missing); `authserver.app_not_installed` → `not_installed` (offer Install); `authserver.app_busy` → `busy` (Retry); `authserver.too_many_apps` → `too_many` (validation line); `authserver.disabled` → `disabled` (apps unavailable); `authserver.manifest_unavailable`, `authserver.manifest_invalid`, `authserver.app_install_disabled`, `authserver.app_global` and any 400 with field errors or no `messageCode` → `invalid` (validation line with the server's message); 429 → `rate_limited`; everything else (no response, 5xx, 401/402 which the client already handles) → `failed`.
- **Issuer and availability.** `init.issuer` = `new URL(mcpUrl()).origin` (the backend's `ResourceURL()` is issuer + `/mcp`, issuer is the canonical `ECONUMO_URL` origin). Two new runtime keys: `APPS` (the OAuth server is enabled) and `APPS_USER_INSTALL` (enabled and user install on). `appsAvailable()` = `APPS === true && mcpUrl() !== ''`, so a tab pointed at another backend (custom API host) has no apps, like Connected apps.
- **`isEmbeddable`** = the grant's client has an app origin (`oauth_clients.app_origin IS NOT NULL`), inert user apps included (their Uninstall still works; `uninstall-app` accepts inert apps).
- **Logo size policy for the persisted cache.** Only the persisted copy is trimmed (`trimPersistedApps`, applied in `queryPersist`'s `persistClient` before both the localStorage write and the IndexedDB copy): a logo is kept when its data URL is at most `PERSISTED_LOGO_MAX_CHARS = 16_384` characters and the running total of kept logo characters, in list order, stays at most `PERSISTED_LOGOS_BUDGET_CHARS = 131_072`; any other logo is persisted as `''` (the catalogue icon shows offline until the next fetch). The in-memory list is never trimmed.
- **Launcher text persistence.** The server's `launcherText` (from `get-app-list`) is metadata and is persisted. Text from a live frame's `launcher` message lives only in a non-persisted Zustand store (`useLauncherOverrides`), never in the query cache.
- **A fresh list.** `AppPage` and `AppSettingsPage` read the list through `useApp(appId, { fresh: true })` (`refetchOnMount: 'always'`). A frame mounts only when that observer's `isFetchedAfterMount` is true and its data says the app is installed and approved. A restored or earlier-cached list renders the header and the loader, never the frame.
- **One frame instance across `route` changes.** The page view is keyed by `appId` only; `p` is never part of any key; the host computes `src` once at mount (`useState` initializer) and later `p` values reach the app only as `route` messages.
- **`appFrameSrc` returning `null`** (a stored path the shell's stricter decoder refuses, or a non-canonical origin): the host renders its failed state with no iframe and Try again.
- **Late responses.** `get-app-list` captures `getToken()` before the request and throws `SessionChangedError` if the token differs when the response lands, so the cache is never filled for a session that ended.
- **Session end cleanup (every path).** `endAppsSession(queryClient)` (Task 2) cancels and removes every `['apps']` query, drops the apps query from any persisted write still waiting in the throttle, and calls `resetLauncherOverrides()`. It is called by `LogoutPage` before `clearPersistedQueryCache`, by the 401 interceptor in `api/client.ts` before navigating, and on a user switch (`setToken` with a user other than the stored `sessionUserId`, through the existing sign-in path). Persistence is session-fenced: `trimPersistedApps` receives the queued and current tokens and drops the apps query when there is no token or the snapshot was queued under another token (`persistClient` records `getToken()` when a write is queued and re-checks it when the throttled write runs, for both localStorage and the IndexedDB copy).
- **Bounded retries.** The apps query uses `retry: (n, err) => !(err instanceof SessionChangedError) && n < 2` (not the app-wide `retryPolicy`, which retries network errors forever), so the list-failed state with Retry is reachable.
- **Session change in another tab.** The host watches `storage` events for `token` and `sessionUserId` (and `key === null`, a clear) and disposes the controller synchronously on any change from the mount-time values. Two cases, owned by Task 4: (a) the app lock is configured or was seen (`appLockReloadsOnSessionChange()` true): the lock store's existing automatic reload stands; its listener runs first (installed in `main.tsx` before React), so `reloadPage()` first calls the new `onBeforeAppLockReload` listeners, through which every live host disposes its controller and removes its iframe, then reloads; the host shows nothing. (b) no lock: the iframe is removed and "You signed in or out in another tab." is shown with Reload (`window.location.reload()`); no automatic reload.
- **App lock.** The host subscribes to `useLockStore` and disposes the controller synchronously when `locked` turns true (before React replaces the outlet), so no code can be delivered between the lock and the unmount.
- **New document in the same frame.** The controller tracks whether the current generation's document has already said `ready` and whether its `load` was seen. A `ready` or `authorize` from the frame's current window arriving after the current generation already had its `ready` means the document was replaced: a new generation starts at that moment (pending hand-off dropped, older responses discarded), and the message is handled in the new generation. A `load` event starts a new generation only if the current generation's document has not yet been loaded-and-ready-confirmed for this navigation, i.e. a `load` that follows a `ready` already counted for a new generation does not reset again; a `load` arriving with no `ready` since the previous `load` starts a new generation. The 10-second never-ready timer always follows the current generation. The element is destroyed (new mount) only by Retry, the triggers above, or a key change. The reference client re-sends `ready` once after 2 seconds without `init`.
- **One authorize at a time.** Per generation at most one `issue-app-code` is in flight; an `authorize` arriving meanwhile, or repeating a challenge already answered in this generation, is ignored. A duplicate `ready` re-sends `init` and never requests a code.
- **`code` echoes `codeChallenge`.** The shell's `code` message is `{econumo: 1, type: 'code', codeChallenge, code}` or `{..., codeChallenge, error: 'not_approved'}`, so an app ties a code to its own attempt and verifier. Additive to the spec's table; documented in `docs/apps.md`.
- **Code failures.** `not_approved` and `manifest_changed`: the shell posts `code` with `error: 'not_approved'`, removes the frame and the page shows the approval screen. `not_found`/`not_installed`: the page refetches the list and shows missing/uninstalled. `busy`, `rate_limited`, `disabled`, `invalid` (an uncoded 400) and `failed`: the host removes the frame and shows its failed state with Retry (new generation).
- **Navigate allowlist (exact, no query, no hash, no trailing slash, push navigation):** `/`, `/budget`, `/plan`, `/reports`, `/inbox`, `/account/<uuid>` (lower- or upper-case hex). None of these pages reads query parameters, so none is permitted.
- **Route push vs replace.** `route` from the app: push unless `replace === true`. Shell → app `route`: posted when `p` changes by any navigation not caused by the app's own last `route` (Back/Forward, a launcher or link to the same app with another `p`).
- **Frame `src`.** `origin + path` where path is the valid `p` at mount, else the surface's manifest path (`page` or `settings`); built by `appFrameSrc`, which validates both parts and re-checks `new URL(src).origin === origin`. `init.path` is the same path. Later `p` changes travel as `route` messages; `src` never changes for a mounted frame.
- **Settings surface ignores `route`.** `/settings/apps/:appId` has no `p`; a `route` from the settings frame does nothing.
- **`appAppOpen`** fires once per mount, on the first `ready`, with `{ surface, access, global }`.
- **Remount key and live reads.** The page keys `AppFrameHost` on `JSON.stringify([app.id, app.origin, app.access, app.notifications, surface, surfacePath, token])`, where `surfacePath` is `app.page` for the page surface and `app.settings` for the settings surface: a change of any of these (or of approval, which removes the host) destroys the frame. Every other manifest change (name, description, logo, icon, website) applies silently. Because the controller lives for one mount, `liveBinding`, `initPayload` and the delivery checks read current values through refs updated on every render (app record from the latest list data: installed, approved, origin, access, notifications; path; language; theme) and direct reads (`getToken()`, `getSessionUserId()`, `backendHost()`, `useLockStore.getState().locked`), never mount-time props.
- **Approval readonly copy.** Shown only when `useAccessState().state === 'readonly'` and the app's access is `write`: "Your account is read-only, so this app can't change anything for now." Approve stays enabled.
- **Install by address.** `preview-app` → the approval screen in install mode with the preview's facts → `install-app {url: preview.origin, access: preview.access, notifications: preview.notifications}` → navigate to `/apps/:id` (the page follows the returned flags). A preview with `existingId` shows "This app is already installed." and Open instead of Install. `manifest_changed` on install re-runs the preview with `preview.origin` and shows the new facts.
- **Phones.** The page header's Back goes to the launcher list: `/` once onboarding is completed, `/?menu=1` while it is pending (the same distinction `ApplicationLayout` makes with `homeIsOnboarding`). Browser Back steps through `p` history.
- **Deep-link redirects.** `rebuildAppDeepLink` (Task 6) first requires a string that starts with exactly one `/`, whose second character is not `/` or backslash, and that contains no backslash and no scheme; only then parses it; and `takePostLoginRedirect` returns a destination rebuilt from the validated parts (`RouterPage.APP(id)` plus `?` + `appSearchParams(p)`), never the stored string. Applied at both the storing and the consuming boundary.
- **Reference client** lives at `docs/apps/econumo-app.js` (plain ES module, JSDoc) with a hand-written `docs/apps/econumo-app.d.ts`; its test is `web/src/features/apps/referenceClient.test.ts`, importing it by relative path (vite `server.fs.allow: ['..']` already lets tests import `../locales`).
- **Sidebar group state:** a new persisted flag `appsOpen` (default `true`) on `useSidebarStore`; it fires no account-folder metric.
- **`SettingsShell`** gains `wide?: boolean`: no `lg:max-w-xl` cap and a full-height flex column, for the settings frame.
- **i18n namespace:** top-level `apps` (`authserver.apps.*` is already the Connected apps page).

## Shared contracts

Every task uses these names exactly. Tasks list them under Consumes/Produces by name.

```ts
// web/src/api/dto/apps.ts  (mirror of internal/model/app_dto.go)
import type { Id } from '../types'
export type AppAccess = 'read' | 'write'
export interface AppDto {
  id: Id; name: string; description: string; logo: string; icon: string; origin: string
  page: string; settings: string; website: string; access: AppAccess; notifications: boolean
  launcherText: string; isGlobal: boolean; isInstalled: boolean; isApproved: boolean
}
export interface AppPreviewDto {
  origin: string; name: string; description: string; logo: string; icon: string; website: string
  access: AppAccess; notifications: boolean; existingId: string // '' when the caller has no app at this origin
}
export type InstallAppDto = { id: Id } | { url: string; access: AppAccess; notifications: boolean }
export interface ApproveAppDto { id: Id; origin: string; access: AppAccess; notifications: boolean }
export interface IssueAppCodeDto { id: Id; codeChallenge: string; origin: string }
export interface IssueAppCodeResultDto { code: string }

// web/src/api/dto/authserver.ts  (ConnectedAppDto gains, additive)
//   clientId: Id; isEmbeddable: boolean

// web/src/api/apps.ts
export function getAppList(): Promise<AppDto[]>                              // GET  /api/v1/authserver/get-app-list
export function previewApp(url: string): Promise<AppPreviewDto>              // POST /api/v1/authserver/preview-app {url}
export function installApp(req: InstallAppDto): Promise<AppDto>              // POST /api/v1/authserver/install-app
export function updateApp(id: Id): Promise<AppDto>                           // POST /api/v1/authserver/update-app {id}
export function uninstallApp(id: Id): Promise<void>                          // POST /api/v1/authserver/uninstall-app {id}
export function approveApp(req: ApproveAppDto): Promise<AppDto>             // POST /api/v1/authserver/approve-app
export function setAppOrder(ids: Id[]): Promise<void>                        // POST /api/v1/authserver/set-app-order {ids}
export function issueAppCode(req: IssueAppCodeDto): Promise<IssueAppCodeResultDto> // POST /api/v1/authserver/issue-app-code, NO Idempotency-Key

// web/src/app/queryKeys.ts
apps: ['apps'] as const
// web/src/app/router-pages.ts
APP: (id: string) => `/apps/${id}`, SETTINGS_APPS: '/settings/apps', SETTINGS_APP: (id: string) => `/settings/apps/${id}`
// routes: '/apps/:appId' -> <AppPage />, '/settings/apps' -> <AppsSettingsPage />, '/settings/apps/:appId' -> <AppSettingsPage />

// web/src/lib/config.ts
export function appsAvailable(): boolean
export function appsIssuer(): string                  // '' when !appsAvailable()
export function isAppInstallByAddressEnabled(): boolean
// EconumoConfig gains: APPS?: boolean; APPS_USER_INSTALL?: boolean

// web/src/lib/metrics.ts  (METRICS gains)
APP_INSTALL: 'appAppInstall', APP_UNINSTALL: 'appAppUninstall', APP_APPROVE: 'appAppApprove',
APP_OPEN: 'appAppOpen', APP_UPDATE: 'appAppUpdate', APP_REORDER: 'appAppReorder'
// properties: { access: AppAccess, global: boolean } (+ surface for APP_OPEN; REORDER: {})

// web/src/features/apps/errors.ts
export type AppRefusal = 'not_approved' | 'manifest_changed' | 'not_found' | 'not_installed' | 'busy'
  | 'too_many' | 'disabled' | 'invalid' | 'rate_limited' | 'failed'
export function appRefusalOf(err: unknown): AppRefusal
export class SessionChangedError extends Error {}

// web/src/features/apps/protocol.ts
export const APP_PATH_MAX = 200
export const LAUNCHER_TEXT_MAX = 40
export const FRAME_READY_TIMEOUT_MS = 10_000
export const FRAME_SANDBOX = 'allow-scripts allow-same-origin allow-forms allow-popups allow-downloads'
export type AppSurface = 'page' | 'settings'
export type AppTheme = 'light' | 'dark'
export interface InitPayload {
  issuer: string; clientId: string; userId: string; surface: AppSurface; path: string
  language: string; theme: AppTheme; timezone: string
}
export type ShellMessage =
  | ({ econumo: 1; type: 'init' } & InitPayload)
  | { econumo: 1; type: 'theme'; theme: AppTheme }
  | { econumo: 1; type: 'language'; language: string }
  | { econumo: 1; type: 'route'; path: string }
  | { econumo: 1; type: 'code'; codeChallenge: string; code: string }
  | { econumo: 1; type: 'code'; codeChallenge: string; error: 'not_approved' }
export type AppMessage =
  | { type: 'ready' }
  | { type: 'route'; path: string; replace: boolean }
  | { type: 'navigate'; to: string }
  | { type: 'launcher'; text: string }
  | { type: 'authorize'; codeChallenge: string }
```

## Review Focus

1. **A code reaches a frame that no longer belongs to the user or the mount** (a late `issue-app-code` response after unmount, a sign-out or account switch in another tab, a frame reload, a moved origin). Pinned by Task 4 `the app lock disposes the controller at once`, `a cross-tab session switch with a code pending posts nothing, for success and for refusal`, `a second document that sends ready and authorize before its load recovers`, `a code that arrives after dispose is dropped`, `...after the session changed is dropped`, `...after a frame reload is dropped`, `...when the frame window changed`, and `a session change in another tab removes the frame and offers Reload`.
2. **A message from the wrong origin or window, or with an unknown type, is acted on** (a popup, another app's frame, a script on the app's page posting `navigate` to a security route). Pinned by Task 3 `rejects everything else`, `acceptAppMessage needs the expected origin and the same window`, the `navigateTarget` refusal table, and Task 4 `messages from another origin or another window do nothing`.
3. **The user approves facts they never saw** (a manifest refresh between render and click, an edited address field, a button that just appeared under the cursor). Pinned by Task 5 `Allow is disabled until armed and passes exactly the rendered facts`, `changed facts disarm Allow`, `manifest_changed refetches ... and re-arms`, the `changing %s while armed` table and the `|`-collision test, and Task 8 `Install sends the preview origin ... even after the field was edited`.
4. **A cached `isApproved` mounts a live frame** (a restored localStorage snapshot, or a list made stale by another tab's uninstall). Pinned by Task 2 `a throttled persist queued before sign-out never writes the apps snapshot afterwards`, Task 6 `refuses %s when storing and when taking` (deep-link forms), Task 6 `a cached approved app does not mount the frame before a fresh fetch` and `the list refetch without the app ... removes the frame`, and Task 8 `the settings frame mounts only ... after a fresh fetch`.
5. **An ordinary 400 is read as a lost approval** (or a translated message is compared), sending the user into an approval loop. Pinned by Task 2 `a 400 with no messageCode is invalid, never not_approved`, Task 5 `a 400 without messageCode shows the server message and stays on the screen`, Task 6 `a 400 without messageCode from issue-app-code shows Try again, not the approval screen`, and Task 1 `TestWriteError_NoMessageCodeWithoutWrapper`.

---

### Task 1: Backend additions

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Modify: `internal/infra/storage/sqlc/query/sqlite/oauth_server.sql:80-86` and `internal/infra/storage/sqlc/query/pgsql/oauth_server.sql:80-86` (`ListUnrevokedOAuthGrants` also selects `c.app_origin`), then regenerate `internal/infra/storage/sqlc/gen/{sqlite,pgsql}`
- Modify: `internal/model/authserver.go:58-63` (`ConnectedGrant.ClientIsEmbeddable bool`), `internal/model/authserver_dto.go:72-80` (`ConnectedAppResult` gains `ClientID string \`json:"clientId"\`` and `IsEmbeddable bool \`json:"isEmbeddable"\``, appended after `LastUsedAt`)
- Modify: `internal/authserver/repo/repo.go:334-357` (+ the pgsql adapter shim if it converts this row), `internal/authserver/grants.go:37-58`
- Modify: `internal/web/httpx/envelope.go`, `internal/web/httpx/errors.go` (`WithMessageCode`, the coded envelope)
- Modify: `internal/authserver/api/routes.go` (wrap the eight session app routes)
- Modify: `internal/web/router/router.go` (`Deps.AppsEnabled bool`; overrides `APPS`, `APPS_USER_INSTALL`), `internal/server/server.go:782-784` (`AppsEnabled: authSrv.Enabled()`)
- Modify: `internal/config/config.go:331` (`getBoolStrict("ECONUMO_APPS_USER_INSTALL", true)`), `docs/full.env.example:129-134`, `CLAUDE.md` (Configuration bullet "default off in this release" → "default on")
- Modify: `internal/test/apiparity/catalogue_apps.go` (one call in `apps_launcher`), goldens under `internal/test/apiparity/testdata/golden/`
- Test: `internal/web/httpx/errors_test.go`, `internal/authserver/grants_test.go`, `internal/web/router/router_test.go:226`, `internal/server/mcp_oauth_test.go` (or a new `internal/server/apps_config_test.go`), `internal/config/config_test.go:1322`
- Regenerate: Swagger (`make swagger`)

**Interfaces:**
- Consumes: PR 1 as built (`errs.ValidationError{Msg, MsgCode, Fields}`, `authserver.Service.Enabled()`, `config.Config.AppsUserInstallDisabled`).
- Produces:
  ```go
  // internal/web/httpx
  func WithMessageCode(next http.Handler) http.Handler // marks the request; WriteError then appends messageCode
  // wire: {"success":false,"message":"...","code":400,"errors":{},"messageCode":"authserver.app_not_approved"}
  //       only for a *errs.ValidationError with MsgCode != "" and len(Fields) == 0, only under WithMessageCode
  // get-connected-app-list item: {..., "lastUsedAt":"...", "clientId":"<client uuid>", "isEmbeddable":true|false}
  // econumo-config.js: "APPS": authSrv.Enabled(), "APPS_USER_INSTALL": authSrv.Enabled() && !cfg.AppsUserInstallDisabled
  ```

- [ ] **Step 1: Write the failing tests**

```go
// internal/web/httpx/errors_test.go
func TestWriteError_MessageCodeUnderWithMessageCode(t *testing.T) {
    // handler wrapped in WithMessageCode writes &errs.ValidationError{Msg: "This app needs your approval before it can open.", MsgCode: errs.CodeAuthServerAppNotApproved}
    // status 400; body exactly {"success":false,"message":"This app needs your approval before it can open.","code":400,"errors":{},"messageCode":"authserver.app_not_approved"}
}
func TestWriteError_NoMessageCodeWithoutWrapper(t *testing.T) // same error, no wrapper -> body has no "messageCode" key, bytes equal to today's
func TestWriteError_NoMessageCodeForFieldErrors(t *testing.T)  // wrapper + ValidationError with Fields -> "Form validation error", no "messageCode"
func TestWriteError_NoMessageCodeOn401And429(t *testing.T)     // wrapper + Unauthorized / TooManyRequests -> no "messageCode"

// internal/authserver/grants_test.go
func TestListConnectedApps_ClientIDAndEmbeddable(t *testing.T) {
    // grants on an ordinary MCP client and on an embeddable client (app origin set)
    // -> results carry ClientID == the client's id; IsEmbeddable false / true respectively; ID stays the grant id
}

// internal/web/router/router_test.go: the exact-string want at :226 gains "APPS":false,"APPS_USER_INSTALL":false (sorted map keys: "APPS" sorts before "APP_MODE")
func TestConfig_AppsFlags(t *testing.T) // Deps{AppsEnabled: true} -> "APPS":true,"APPS_USER_INSTALL":true; with Cfg.AppsUserInstallDisabled -> "APPS_USER_INSTALL":false; AppsEnabled false -> both false

// internal/server (beside TestMCPOAuth_ServedConfigCarriesMCPURL)
func TestApps_ServedConfigFlags(t *testing.T) // ECONUMO_URL https -> "APPS":true; unset or http non-loopback -> "APPS":false,"APPS_USER_INSTALL":false

// internal/config/config_test.go TestLoad_AppsUserInstall becomes:
//   unset -> AppsUserInstallDisabled == false; "false" -> true; "true" -> false; "maybe" -> Load error
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/web/httpx/ ./internal/authserver/ ./internal/web/router/ ./internal/server/ ./internal/config/ -run 'MessageCode|ConnectedApps_ClientID|AppsFlags|ServedConfigFlags|AppsUserInstall'`
Expected: FAIL (undefined `WithMessageCode`, missing fields, old default).

- [ ] **Step 3: Implement**

`WithMessageCode` stores a private context flag; `WriteError` checks it only in the `AsValidation` branch and writes a separate `codedEnvelope` struct (the `replayEnvelope` precedent) so `errEnvelope` stays frozen. In `routes.go` wrap exactly `get-app-list`, `preview-app`, `install-app`, `update-app`, `uninstall-app`, `approve-app`, `set-app-order`, `issue-app-code` through a second local helper beside `auth` in `RegisterAPI`: `coded := func(fn http.HandlerFunc) http.Handler { return authMw(httpx.WithMessageCode(fn)) }` (auth runs first, then the flag; `auth`'s own signature `func(http.HandlerFunc) http.Handler` is unchanged), so `mux.Handle("POST /api/v1/authserver/issue-app-code", coded(h.IssueAppCode))`. The shared `errEnvelope` and `Err` stay untouched; not the consent routes, not `revoke-connected-app`, not `set-app-launcher`. Regenerate sqlc with `~/go/bin/sqlc generate -f internal/infra/storage/sqlc/sqlc.yaml` (keep the `.sql` ASCII-only, `;` on the last line of the statement). `ClientIsEmbeddable` = the selected `app_origin` is non-NULL. `docs/full.env.example` entry becomes:

```
# Let users install apps by their address (Settings > Apps), at most 50 each.
# On by default. Off leaves only official apps (app:register --app-url):
# apps users already installed stay stored but are hidden, cannot be opened,
# are not refreshed, get no CORS answer and their tokens are refused; users can
# still uninstall them. Turning it back on restores them.
#ECONUMO_APPS_USER_INSTALL=true
```

Add `get-connected-app-list` (owner, label `get-connected-app-list`) at the end of the `apps_launcher` scenario, whose owner holds the Notes write grant, so a golden shows `isEmbeddable: true`.

- [ ] **Step 4: Regenerate and inspect goldens, run tests**

Run: `make swagger && UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ && git diff --stat internal/test/apiparity/testdata/golden/`
Expected diff, and nothing else: `authserver_connected_apps.golden` gains `"clientId"` and `"isEmbeddable":false` per item; `apps_lifecycle`, `apps_code`, `apps_user_install_disabled` gain `"messageCode"` on their coded 400 lines only (field-error, 401, 402 and 429 lines unchanged); `apps_launcher` gains the new call. Then:
Run: `go build ./... && go vet ./... && go test ./internal/web/... ./internal/authserver/... ./internal/config/ ./internal/server/ ./internal/test/apiparity/ ./internal/test/mcpparity/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal docs/full.env.example CLAUDE.md
git commit -m "feat: messageCode on app route refusals, clientId and isEmbeddable on connected apps, apps runtime flags, user install on by default"
```

---

### Task 2: API client, config, queries, persistence and refusal mapping

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Create: `web/src/api/dto/apps.ts`, `web/src/api/apps.ts`, `web/src/api/apps.test.ts`
- Modify: `web/src/api/dto/authserver.ts` (`ConnectedAppDto` + `clientId`, `isEmbeddable`), and every fixture that builds a `ConnectedAppDto` (`web/src/features/authserver/ConnectedAppsPage.test.tsx:20-23,49` and any other `grep -rn clientName web/src` hit) gains `clientId` and `isEmbeddable: false`, so the typecheck stays green
- Modify: `web/src/features/auth/LogoutPage.tsx`, `web/src/api/client.ts` 401 branch, the sign-in user-switch path (`web/src/lib/storage.ts` `setToken` listener or its caller): call `endAppsSession`
- Modify: `web/src/api/client.ts:34-37` (exemption list), `web/src/api/client.test.ts`
- Modify: `web/src/lib/config.ts`, `web/src/lib/config.test.ts` (create if absent), `web/public/econumo-config.js` (`APPS: false, APPS_USER_INSTALL: false`)
- Modify: `web/src/app/queryKeys.ts` (`apps`), `web/src/app/router-pages.ts` (`APP`, `SETTINGS_APPS`, `SETTINGS_APP`)
- Modify: `web/src/lib/metrics.ts` (six keys)
- Create: `web/src/features/apps/queries.ts`, `web/src/features/apps/queries.test.tsx`
- Create: `web/src/features/apps/errors.ts`, `web/src/features/apps/errors.test.ts`
- Create: `web/src/features/apps/persist.ts`, `web/src/features/apps/persist.test.ts`; Modify: `web/src/lib/queryPersist.ts` (`persistClient` applies `trimPersistedApps`), `web/src/lib/queryPersist.test.ts`
- Create: `web/src/features/apps/launcherStore.ts`, `web/src/features/apps/launcherStore.test.ts`
- Modify: `web/src/lib/metrics-coverage.test.ts` (`NOT_WIRED` gains `APP_OPEN`)

**Interfaces:**
- Consumes: Task 1 wire shapes; `api`, `apiUrl` from `web/src/api/client.ts`; `getToken` from `web/src/lib/storage.ts`; `mcpUrl` from `web/src/lib/config.ts`; `trackEvent`, `METRICS`; `toastWriteError` from `web/src/lib/apiError.ts`.
- Produces (beyond the Shared contracts' api, dto, config, keys, routes, metrics, errors):
  ```ts
  // web/src/api/client.ts
  export const NO_IDEMPOTENCY_KEY_PATHS: readonly string[] // ['/api/v1/authserver/issue-app-code']

  // web/src/features/apps/queries.ts
  export const APPS_REFETCH_MS = 60_000 // the Inbox's polling interval
  export function fetchAppsForSession(): Promise<AppDto[]> // throws SessionChangedError when getToken() changed during the request
  export function useAppList(): UseQueryResult<AppDto[]>  // key queryKeys.apps, enabled: appsAvailable() && hasToken(), refetchInterval APPS_REFETCH_MS,
  //   retry: (n, err) => !(err instanceof SessionChangedError) && n < 2
  export function endAppsSession(client: QueryClient): void // cancel + remove ['apps'] queries, drop queued persisted apps data, resetLauncherOverrides()
  export function useApp(appId: Id | undefined, opts?: { fresh?: boolean }): { query: UseQueryResult<AppDto[]>; app: AppDto | undefined }
  // fresh: this observer uses refetchOnMount: 'always', so query.isFetchedAfterMount turns true after its own fetch whatever staleTime is.
  // useAppList sets no staleTime of its own.
  export function usePreviewApp(): UseMutationResult<AppPreviewDto, unknown, string>        // never cached; meta { handlesOwnErrors, skipInvalidate }
  export function useAppInstall(): UseMutationResult<AppDto, unknown, InstallAppDto>       // APP_INSTALL {access, global}; invalidates apps
  export function useAppApprove(): UseMutationResult<AppDto, unknown, ApproveAppDto>       // APP_APPROVE {access, global}; invalidates apps
  export interface UninstallTarget { id: Id; isGlobal: boolean; access?: AppAccess } // an AppDto fits
  export function useAppUninstall(): UseMutationResult<void, unknown, UninstallTarget> // APP_UNINSTALL {global, access when known}; invalidates apps and ['authserver','connected-apps']; clears the launcher override
  export function useAppUpdate(): UseMutationResult<AppDto, unknown, Id>                   // APP_UPDATE {access, global: false}; invalidates apps
  export function useAppOrder(): UseMutationResult<void, unknown, Id[]>                    // APP_REORDER {}; invalidates apps
  // every app mutation: meta { skipInvalidate: true } (no financial data changes); install/approve/preview: handlesOwnErrors: true

  // web/src/features/apps/persist.ts
  export const PERSISTED_LOGO_MAX_CHARS = 16_384
  export const PERSISTED_LOGOS_BUDGET_CHARS = 131_072
  export function trimPersistedApps(client: PersistedClient, session: { queuedToken: string | null; currentToken: string | null }): PersistedClient
  // drops the apps query entirely when currentToken is null or differs from queuedToken

  // web/src/features/apps/launcherStore.ts  (Zustand, NOT persisted)
  export const useLauncherOverrides: UseBoundStore<StoreApi<{ texts: Record<Id, string> }>>
  export function setLauncherOverride(appId: Id, text: string): void
  export function clearLauncherOverride(appId: Id): void
  export function resetLauncherOverrides(): void
  export function useLauncherText(app: Pick<AppDto, 'id' | 'launcherText' | 'isApproved'>): string // '' unless approved; override ?? launcherText
  ```

- [ ] **Step 1: Write the failing tests**

```ts
// web/src/api/apps.test.ts (msw)
test('issueAppCode posts {id, codeChallenge, origin} with no Idempotency-Key')   // request.headers.get('Idempotency-Key') === null
test('approveApp, installApp, uninstallApp, setAppOrder send an Idempotency-Key') // non-null, UUIDv7 shape
test('each function calls its exact method and path and unwraps data')           // e.g. getAppList -> GET */api/v1/authserver/get-app-list -> AppDto[]

// web/src/lib/config.test.ts
test('appsAvailable needs APPS and an MCP_URL for this backend')   // {APPS:true, MCP_URL:'https://m.test/mcp'} -> true; APPS false -> false; MCP_URL '' -> false
test('appsIssuer is the origin of MCP_URL')                         // 'https://m.test/mcp' -> 'https://m.test'; unavailable -> ''
test('install by address needs APPS_USER_INSTALL too')

// web/src/features/apps/errors.test.ts
test.each([
  ['authserver.app_not_approved', 'not_approved'], ['authserver.manifest_changed', 'manifest_changed'],
  ['authserver.app_not_found', 'not_found'], ['authserver.app_not_installed', 'not_installed'],
  ['authserver.app_busy', 'busy'], ['authserver.too_many_apps', 'too_many'], ['authserver.disabled', 'disabled'],
  ['authserver.manifest_unavailable', 'invalid'], ['authserver.manifest_invalid', 'invalid'],
  ['authserver.app_install_disabled', 'invalid'], ['authserver.app_global', 'invalid'],
])('messageCode %s maps to %s', ...)
test('a 400 with no messageCode is invalid, never not_approved')     // {message:'This app needs your approval before it can open.'} without messageCode -> 'invalid'
test('429 is rate_limited; no response, 500, 401 and 402 are failed')

// web/src/features/apps/queries.test.tsx
test('useAppList does not fetch while apps are unavailable')
test('a get-app-list response that lands after sign-out never fills the cache') // deferred getAppList; removeToken(); resolve -> query data undefined, error SessionChangedError
test('install fires appAppInstall with access and global only')     // trackEvent(METRICS.APP_INSTALL, { access: 'write', global: true }); Object.keys(props) sorted === ['access','global']
test('approve fires appAppApprove and invalidates apps')
test('uninstall invalidates apps and connected apps, clears the launcher override, fires appAppUninstall')
test('update fires appAppUpdate; reorder fires appAppReorder with no properties')
test('a network failure ends in an error after two retries; SessionChangedError is not retried')
test('endAppsSession cancels and removes the apps queries and clears launcher overrides')
test('LogoutPage and the 401 interceptor call endAppsSession')  // client.test.ts / LogoutPage test

// web/src/features/apps/persist.test.ts
test('keeps small logos in list order within the budget')           // 10 apps x 4 KB logos -> all kept
test('drops a logo larger than PERSISTED_LOGO_MAX_CHARS')           // 87_000-char data URL -> ''
test('fifty 16 KB logos stay under the budget')                     // sum of kept logo lengths <= 131_072; later ones ''
test('leaves every other query and the in-memory list untouched')   // returned client !== input for the apps query only; input data unchanged

// web/src/lib/queryPersist.test.ts (added)
test('the persisted snapshot holds the apps list with trimmed logos and never the authserver root')
test('a throttled persist queued before sign-out never writes the apps snapshot afterwards')
  // fake timers: apps data in cache -> persist queued; endAppsSession + removeToken + clearPersistedQueryCache;
  // resolve a late getAppList; advance timers past throttleTime -> localStorage QUERY_CACHE_KEY and the IndexedDB snapshot hold no ['apps'] query

// web/src/features/apps/launcherStore.test.ts
test('useLauncherText prefers the override, and is empty for an unapproved app')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/api/apps.test.ts src/api/client.test.ts src/lib/config.test.ts src/features/apps src/lib/queryPersist.test.ts`
Expected: FAIL (modules missing).

- [ ] **Step 3: Implement** the signatures above.

The interceptor skips the key when `config.url` ends with a path in `NO_IDEMPOTENCY_KEY_PATHS` (`apiUrl()` prefixes the backend host). `appRefusalOf` reads `err.response.data.messageCode` (typed as `string | undefined`) and the status only, never `message`. `trimPersistedApps` replaces `state.data` of the query whose `queryKey[0] === 'apps'` with a copy whose `logo` fields follow the budget. This task adds no i18n keys.

- [ ] **Step 4: Run tests and typecheck**

Run: `cd web && pnpm exec vitest run src/api src/lib/config.test.ts src/lib/queryPersist.test.ts src/lib/metrics-coverage.test.ts src/features/apps && pnpm exec tsc -b && pnpm lint`
Expected: PASS. The hooks of this task fire five of the six keys; add only `APP_OPEN: 'fired by the frame host (Task 4)'` to `NOT_WIRED` in `web/src/lib/metrics-coverage.test.ts`, which Task 4 removes.

- [ ] **Step 5: Commit**

```bash
git add web
git commit -m "feat(web): apps API client, persisted apps query, refusal mapping and app metrics"
```

---

### Task 3: The shell-to-app protocol module

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Create: `web/src/features/apps/protocol.ts`, `web/src/features/apps/protocol.test.ts`

**Interfaces:**
- Consumes: nothing (no React, no imports beyond types).
- Produces (beyond the Shared contracts' types and constants):
  ```ts
  export function isValidAppPath(path: string): boolean           // mirror of Go model.ValidAppPath, byte length via TextEncoder
  export function readAppPath(search: URLSearchParams): string | null  // exactly one 'p', valid; else null
  export function appSearchParams(path: string): URLSearchParams  // new URLSearchParams({ p: path })
  export function isCanonicalAppOrigin(origin: string): boolean   // new URL(o).origin === o; https, or http on localhost/127.0.0.1/[::1]
  export function appFrameSrc(origin: string, path: string): string | null
  export function isShellOrigin(origin: string, shellOrigins: readonly string[]): boolean
  export function parseAppMessage(data: unknown): AppMessage | null
  export function acceptAppMessage(event: Pick<MessageEvent, 'data' | 'origin' | 'source'>, expected: { origin: string; source: MessageEventSource | null }): AppMessage | null
  export function navigateTarget(to: string): string | null       // the allowlist; returns the exact path to route to
  export function cleanLauncherText(raw: string): string          // drop \p{Cc}\p{Cf}, trim, cut to 40 code points
  export function isSafeLogo(logo: string): boolean               // ^data:image/(png|svg\+xml);base64,[A-Za-z0-9+/]+={0,2}$ and length <= 90_000
  export const LAUNCHER_RAW_MAX = 1000                            // a longer launcher payload is rejected before cleaning
  ```

- [ ] **Step 1: Write the failing tests**

```ts
// isValidAppPath: the Go vectors from internal/model/app_test.go TestValidAppPath, verbatim
const ok = ['/', '/embed', '/embed?x=1#y', '/a/b.c/d', '/embed?next=/a/../b', '/a%20b', '/100%25', '/' + 'a'.repeat(199)]
const bad = ['', 'x', '//h', '/..', '/a/..', '/../a', '/\\', '/a\tb', '/a‮b', '/%2E%2E', '/a/%2e%2e/b',
  '/a%zz', 'https://h.test/x', '/%00', '/a%E2%80%AEb', '/%252e%252e/x', '/a/%252E%252E', '/' + 'a'.repeat(200),
  '/' + 'é'.repeat(100)] // 201 bytes
test.each(ok)('valid path %s', (p) => expect(isValidAppPath(p)).toBe(true))
test.each(bad)('invalid path %s', (p) => expect(isValidAppPath(p)).toBe(false))

test('readAppPath takes exactly one valid p')     // '?p=%2Fx' -> '/x'; '?p=%2F%2Fevil.test' -> null; '?p=%2Fa&p=%2Fb' -> null; '' -> null
test('appSearchParams round-trips through readAppPath') // '/a b?c=1#d' -> toString() 'p=%2Fa+b%3Fc%3D1%23d' -> read back '/a b?c=1#d'
test('appFrameSrc joins a canonical origin and a valid path') // ('https://app.test', '/embed?x=1') -> 'https://app.test/embed?x=1'
test('appFrameSrc refuses a non-canonical origin or a bad path') // 'https://app.test/', 'http://app.test', 'https://u@app.test', ('https://app.test','//evil.test') -> null
test('isCanonicalAppOrigin allows http only on loopback')     // 'http://localhost:3000' true; 'http://192.168.1.2' false

// parseAppMessage
test('accepts the five app types with valid payloads')
  // {econumo:1,type:'ready'} -> {type:'ready'}
  // {econumo:1,type:'route',path:'/x'} -> {type:'route',path:'/x',replace:false}; replace:true kept
  // {econumo:1,type:'navigate',to:'/budget'} -> {type:'navigate',to:'/budget'}
  // {econumo:1,type:'launcher',text:'Dinner'} -> {type:'launcher',text:'Dinner'}
  // {econumo:1,type:'authorize',codeChallenge:'a'.repeat(43)} -> {type:'authorize',codeChallenge:...}
test('rejects everything else')
  // null, 'ready', [], {type:'ready'}, {econumo:2,type:'ready'}, {econumo:'1',type:'ready'}
  // shell-direction types from an app: init, code, theme, language
  // unknown: title, resize, focus, api, approve, install
  // bad payloads: route path '//x' / missing / replace 'yes'; navigate to 5; launcher text 7 or 1001 chars;
  //   authorize codeChallenge 42 or 44 chars or with '='
test('acceptAppMessage needs the expected origin and the same window')
  // origin 'https://app.test' + source === expected.source -> message
  // origin 'https://evil.test' -> null; source another window -> null; expected.source null -> null

// navigateTarget
test.each(['/', '/budget', '/plan', '/reports', '/inbox', '/account/0190c4c2-7a3b-7c8d-9e0f-123456789abc'])('allows %s', ...)
test.each(['/budget/', '/budget?x=1', '/budget#x', '/login', '/logout', '/register', '/oauth/authorize',
  '/settings', '/settings/profile/sessions', '/apps/0190c4c2-7a3b-7c8d-9e0f-123456789abc', '/account/1',
  'https://evil.test/', '//evil.test', 'javascript:alert(1)', '/onboarding', '/BUDGET'])('refuses %s', ...)

test('cleanLauncherText removes control and format characters and cuts to 40 code points')
  // 'a\u0000b‮c' -> 'abc'; '  x  ' -> 'x'; '😀'.repeat(50) -> '😀'.repeat(40)
test('isSafeLogo accepts only base64 png or svg data URLs')
  // 'data:image/png;base64,iVBO' true; 'data:image/svg+xml;base64,PHN2' true;
  // 'https://app.test/logo.png', 'data:text/html;base64,PGh0', 'data:image/svg+xml,<svg/>', 'javascript:x' false
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd web && pnpm exec vitest run src/features/apps/protocol.test.ts`
Expected: FAIL (module missing).

- [ ] **Step 3: Implement** the signatures in `protocol.ts`.

`isValidAppPath` follows the Go function step by step: byte length `<= 200`, starts with `/`, not `//`, no `\` and no `\p{Cc}|\p{Cf}` in the raw string; strip from the first `?` or `#`; decode once with a `PathUnescape` equivalent (a `%` not followed by two hex digits is invalid; `decodeURIComponent` throws on that and is acceptable since `+` stays literal in both); the decoded string has no `\p{Cc}|\p{Cf}` and no `\`; neither the raw path part, the once-decoded nor a twice-decoded string (when the second decode succeeds) has a `..` segment.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd web && pnpm exec vitest run src/features/apps/protocol.test.ts && pnpm exec tsc -b && pnpm lint`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/features/apps/protocol.ts web/src/features/apps/protocol.test.ts
git commit -m "feat(web): shell-to-app protocol: message validation, path rules, navigate allowlist"
```

---

### Task 4: The frame controller and the frame host

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Create: `web/src/features/apps/frameController.ts`, `web/src/features/apps/frameController.test.ts`
- Create: `web/src/features/apps/session.ts` (`useSessionSnapshot`), `web/src/features/apps/session.test.ts`
- Create: `web/src/features/apps/AppFrameHost.tsx`, `web/src/features/apps/AppFrameHost.test.tsx`
- Modify: `web/src/lib/metrics-coverage.test.ts` (remove `APP_OPEN` from `NOT_WIRED`)
- Modify: `web/src/features/appLock/lockStore.ts` (export `appLockReloadsOnSessionChange(): boolean` = `locked || lockSeen || readConfig() !== null`; export `onBeforeAppLockReload(fn: () => void): () => void`; `reloadPage()` calls those listeners before reloading), `web/src/features/appLock/lockStore.test.ts`
- Modify: `locales/*.json` (all 11; keys below)

**Interfaces:**
- Consumes: `issueAppCode` (Task 2), `appRefusalOf`, `AppRefusal` (Task 2), `setLauncherOverride` (Task 2), `appsIssuer` (Task 2), protocol functions and types (Task 3), `getToken`, `getSessionUserId` (`web/src/lib/storage.ts`), `backendHost` (`web/src/lib/config.ts`), `useTheme` from `next-themes`, `useOnline`.
- Produces:
  ```ts
  // frameController.ts (pure; no React, no DOM globals except through deps)
  export interface FrameBinding { token: string; userId: string; backend: string; appId: Id; origin: string; surface: AppSurface }
  export interface FrameControllerDeps {
    post(message: ShellMessage): void                   // the host posts with targetOrigin = binding.origin
    frameWindow(): MessageEventSource | null            // the iframe's contentWindow now
    liveBinding(): FrameBinding | null                  // current values via refs/direct reads (never mount-time props); null when the app is gone, uninstalled, unapproved, its snapshot changed, or the app lock is on
    issueCode(req: IssueAppCodeDto): Promise<IssueAppCodeResultDto>
    initPayload(): InitPayload
    onRoute(path: string, replace: boolean): void
    onNavigate(to: string): void                        // receives navigateTarget(to), already allowed
    onLauncher(text: string): void                      // receives cleanLauncherText(text)
    onFirstReady(): void                                // once per controller (per mount)
    onRefusal(refusal: AppRefusal): void
  }
  export interface FrameController {
    readonly generation: number
    handleMessage(event: Pick<MessageEvent, 'data' | 'origin' | 'source'>): void
    frameLoaded(): void        // see Decisions "New document in the same frame": starts a new generation unless a ready already opened one for this document
    sendTheme(theme: AppTheme): void
    sendLanguage(language: string): void
    sendRoute(path: string): void
    dispose(): void            // drops every pending delivery; later calls do nothing
  }
  export function createFrameController(binding: FrameBinding, deps: FrameControllerDeps): FrameController
  export function sameBinding(a: FrameBinding | null, b: FrameBinding | null): boolean

  // session.ts
  export function useSessionSnapshot(): { token: string | null; userId: string | null } // storage events: 'token', 'sessionUserId', null

  // AppFrameHost.tsx
  export interface AppFrameHostProps {
    app: AppDto                 // from a list fetched after mount; installed and approved
    surface: AppSurface
    path: string                // valid; the start path at mount, and later the current p (page surface)
    onAppRoute?: (path: string, replace: boolean) => void  // page surface only
    onRefusal: (refusal: 'not_approved' | 'manifest_changed' | 'not_found' | 'not_installed') => void
    className?: string
  }
  export function AppFrameHost(props: AppFrameHostProps): JSX.Element
  // states rendered by the host: starting (CoinLoader over the hidden frame), ready, timeout, failed, session_changed, same_origin
  ```
- i18n (all 11 catalogues; English text below; namespace `apps.frame`): `failed` "The app couldn't be opened.", `timeout` "The app didn't respond.", `retry` "Try again", `sessionChanged` "You signed in or out in another tab.", `reload` "Reload", `sameOrigin` "This app can't be opened: it uses Econumo's own address."

- [ ] **Step 1: Write the failing tests**

```ts
// frameController.test.ts — fakes for deps; deferred promises for issueCode
const binding = { token: 't1', userId: 'u1', backend: 'https://e.test', appId: 'a1', origin: 'https://app.test', surface: 'page' }
const frame = {} as MessageEventSource  // the iframe window stand-in
const msg = (data: object, over = {}) => ({ data: { econumo: 1, ...data }, origin: 'https://app.test', source: frame, ...over })

test('ready posts init with the live payload')                 // post called once with {econumo:1,type:'init',...initPayload()}
test('a duplicate ready re-sends init and never requests a code') // issueCode not called
test('authorize issues one code bound to the binding and delivers it with the echoed challenge')
  // issueCode({id:'a1', codeChallenge:C, origin:'https://app.test'}); resolve {code:'k'} -> post {econumo:1,type:'code',codeChallenge:C,code:'k'}
test('a second authorize while one is in flight is ignored')    // issueCode called once
test('a repeated challenge already answered in this generation is ignored')
test('a code that arrives after dispose is dropped')            // dispose(); resolve -> post not called for 'code'
test('a code that arrives after the session changed is dropped') // liveBinding() returns {...binding, token:'t2'} at delivery -> dropped
test('no code is requested when the binding already changed')    // liveBinding() differs before the request -> issueCode not called
test('a code that arrives after a frame reload is dropped')     // frameLoaded() twice (first load + reload) while pending -> dropped; generation incremented
test('a second document that sends ready and authorize before its load recovers')
  // gen1: load, ready, authorize(C1) pending; new document: ready (same source) -> new generation, init posted;
  // authorize(C2) -> issueCode(C2); then load -> no new generation; resolve C1 -> not delivered; resolve C2 -> delivered
test('the never-ready timer follows the current generation')
test('an uncoded 400 (invalid) on the code request is reported as failed')  // onRefusal('invalid') handled by the host as failed + Try again
test('a code is not delivered when the frame window changed')   // frameWindow() returns another object at delivery -> dropped
test('not_approved posts the code error and reports the refusal')
  // issueCode rejects with messageCode authserver.app_not_approved -> post {type:'code',codeChallenge:C,error:'not_approved'}; onRefusal('not_approved')
test('manifest_changed, not_found, not_installed, busy and failed are reported, with no code message for the last four')
test('messages from another origin or another window do nothing') // no post, no callbacks
test('navigate inside the allowlist calls onNavigate; outside it does nothing')
test('launcher text is cleaned and capped before onLauncher')   // 'a\u0000b' + 'x'.repeat(60) -> 'ab' + 'x'.repeat(38)
test('route calls onRoute with replace false unless the app says true')
test('theme, language and route are posted only after init')    // sendTheme before ready -> nothing; after -> {type:'theme',theme:'dark'}
test('onFirstReady fires once per controller, not per generation')

// session.test.ts
test('useSessionSnapshot follows token and sessionUserId changes from another tab') // StorageEvent key 'token' -> re-render with new value

// AppFrameHost.test.tsx (jsdom; vi.mock('@/api/apps'))
test('renders the frame with the exact sandbox, no-referrer and src')
  // iframe sandbox === FRAME_SANDBOX; not containing 'allow-top-navigation' or 'allow-popups-to-escape-sandbox';
  // referrerpolicy 'no-referrer'; src 'https://app.test/embed'; title === app.name
test('refuses an app on the shell origin and renders no iframe')  // app.origin === window.location.origin -> text apps.frame.sameOrigin
test('shows the loader, then the timeout state after 10 s; Try again makes a new frame') // vi.useFakeTimers; new iframe element after click
test('in StrictMode one authorize yields one issue-app-code call') // <StrictMode>; dispatch MessageEvent from iframe.contentWindow
test('a session change in another tab removes the frame and offers Reload') // dispatch StorageEvent key 'token'
test('posts theme and language changes after init')               // next-themes resolvedTheme change -> {type:'theme'}
test('a launcher message sets this app\'s override only')          // useLauncherOverrides.getState().texts === { [app.id]: 'Dinner' }
test('fires appAppOpen once with surface, access and global only') // trackEvent(METRICS.APP_OPEN, {surface:'page', access:'read', global:true})
test('posts route when path changes, but not for the app\'s own route') // rerender path '/b' -> post route; after app route '/c' + rerender '/c' -> no post
test('busy or failed authorize removes the frame and shows Try again')
test('the app lock disposes the controller at once')  // render inside the real RequireAuth; pending code; lock() -> resolve success and, in a second run, a not_approved refusal -> nothing posted, no onRefusal
test('a cross-tab session switch with a code pending posts nothing, for success and for refusal') // StorageEvent key 'token' then resolve / reject
test('with the app lock configured, a session change disposes the frame before the lock store reloads') // onBeforeAppLockReload listener runs before reloadPage's reload stub; no notice rendered
test('without the app lock, a session change shows the notice with Reload')
test('live checks read current props: an app record refetched as unapproved blocks delivery') // rerender with isApproved false but same key -> resolve -> dropped
test('unmounting while issue-app-code is pending posts nothing afterwards')  // unmount (app lock, navigation away); resolve -> contentWindow.postMessage not called
test('a path appFrameSrc refuses shows the failed state and no iframe')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/apps/frameController.test.ts src/features/apps/session.test.ts src/features/apps/AppFrameHost.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement** the signatures.

Generation numbers come from a module-level counter (`let next = 0`), so two StrictMode mounts never share one. The host keeps `appRef`, `pathRef`, `languageRef`, `themeRef` updated on every render and builds `liveBinding`/`initPayload` from them and from direct reads; it subscribes to `useLockStore` (dispose when `locked` turns true) and registers an `onBeforeAppLockReload` listener for its lifetime. The host creates the controller in a `useEffect` keyed on nothing but its mount (the parent's key handles app changes), passes `post: (m) => iframe.contentWindow?.postMessage(m, binding.origin)`, registers one `window` `message` listener that calls `handleMessage`, an iframe `load` listener that calls `frameLoaded`, and the 10 s timer (restarted on each generation); cleanup calls `dispose`. `liveBinding` reads `getToken()`, `getSessionUserId() ?? userId-at-mount`, `backendHost()`, `useLockStore.getState().locked` and `appRef.current` (null unless installed, approved and with the mount's origin/access/notifications). `initPayload`: `issuer: appsIssuer()`, `clientId: app.id`, `userId`, `surface`, `path: pathRef.current`, `language: languageRef.current`, `theme: themeRef.current` (`resolvedTheme === 'dark' ? 'dark' : 'light'`), `timezone: Intl.DateTimeFormat().resolvedOptions().timeZone`. `onNavigate` → `navigate(to)` (push). Shell origins for the same-origin refusal: `[window.location.origin, new URL(backendHost()).origin]`. The host renders nothing over the iframe once ready; the iframe is `w-full h-full border-0` and hidden (`invisible`) until ready. The host reads `useOnline` (offline guard) and the page never mounts it offline.

- [ ] **Step 3b: Add this task's keys to all 11 catalogues**

Add each key above to `locales/en.json` and translate it into `de es fr it nl pl pt ru uk zh`, same placeholders, each catalogue's register (de Sie, nl u, fr vous, pt European) and its existing word for "app", "install", "uninstall", "allow" (read the keys added by earlier tasks and `authserver.consent.*` first).
Run: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1 && go test ./internal/test/i18ntest/`
Expected: PASS (key and placeholder parity, every `t()` key present in `en`).

- [ ] **Step 4: Run tests**

Run: `cd web && pnpm exec vitest run src/features/apps src/features/appLock src/app/RequireAuth.test.tsx src/lib/metrics-coverage.test.ts src/lib/offline-coverage.test.ts && pnpm exec tsc -b && pnpm lint`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): frame controller and host: generation-bound handshake, teardown, timeout"
```

---

### Task 5: The approval screen

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Create: `web/src/features/authserver/useInteractionArmed.ts`, `web/src/features/authserver/useInteractionArmed.test.tsx`
- Modify: `web/src/features/authserver/ConsentPage.tsx:36-114` (use the extracted hook; behaviour unchanged)
- Create: `web/src/features/apps/AppLogo.tsx`, `web/src/features/apps/AppLogo.test.tsx`
- Create: `web/src/features/apps/AppApproval.tsx`, `web/src/features/apps/AppApproval.test.tsx`
- Create: `web/src/features/apps/ApproveAppPanel.tsx`, `web/src/features/apps/ApproveAppPanel.test.tsx`
- Modify: `locales/*.json` (all 11)

**Interfaces:**
- Consumes: `useAppApprove`, `appRefusalOf`, `AppDto`, `AppAccess` (Task 2); `isSafeLogo` (Task 3); `useAccessState` (`web/src/features/user/queries.ts`); `useOnline`; `EntityIcon`; `apiErrorMessage`.
- Produces:
  ```ts
  // useInteractionArmed.ts
  export const ARM_DELAY_MS = 500
  export function useInteractionArmed(identity?: string): boolean
  // internal state armedFor: string | null; returns armedFor === identity DURING render, so a changed identity is unarmed in the
  // very render that shows it; the effect restarts the 500 ms wait and listeners for the new identity

  // AppLogo.tsx
  export function AppLogo(props: { app: Pick<AppDto, 'logo' | 'icon'>; className?: string; iconClassName?: string }): JSX.Element
  // <img src={logo} alt="" draggable={false} className="size-full object-contain"> when isSafeLogo(logo); on error or unsafe:
  // <EntityIcon name={icon || 'apps'} />. Never inline SVG, never another URL.

  // AppApproval.tsx (presentational; owns the arming)
  export interface AppApprovalFacts {
    name: string; description: string; logo: string; icon: string; origin: string
    access: AppAccess; notifications: boolean; isGlobal: boolean
  }
  export interface AppApprovalProps {
    facts: AppApprovalFacts
    allowLabel: string          // t('apps.approval.allow') or t('apps.approval.install')
    pending: boolean
    error?: string | null       // a server message line (invalid, too_many, rate_limited)
    changed?: boolean           // show apps.approval.changed
    awaitingFacts?: boolean     // after manifest_changed until the refreshed facts arrived: Allow disabled
    readonlyNote?: boolean      // show apps.approval.readonly
    onAllow: (facts: AppApprovalFacts) => void   // called with exactly the facts rendered
    onNotNow: () => void
  }
  export function AppApproval(props: AppApprovalProps): JSX.Element
  export function approvalIdentity(f: AppApprovalFacts, language: string): string
  // JSON.stringify([f.name, f.description, f.logo, f.icon, f.isGlobal, new URL(f.origin).host, f.access, f.notifications, language])

  // ApproveAppPanel.tsx (container for an installed app)
  export function ApproveAppPanel(props: { app: AppDto; onApproved: (app: AppDto) => void; onGone: () => void; onNotNow: () => void }): JSX.Element
  // submits approveApp({ id, origin, access, notifications }) taken from the rendered facts;
  // manifest_changed -> invalidate queryKeys.apps, changed=true (new facts arrive via props, arming restarts);
  // not_found / not_installed -> onGone(); other refusals -> error line; Allow disabled offline
  ```
- i18n (all 11 catalogues; English text below; namespace `apps.approval`): `title` "Open an app in Econumo", `official` "Official", `from` "From {host}", `unverified` "Installed by its address. Econumo doesn't check what this app does.", `readAccess` "It will be able to read your accounts, transactions, categories, tags, labels, currencies and your profile. It can't change anything.", `writeAccess` "It will be able to do everything you can do in Econumo, except change how you sign in and your security settings.", `allow` "Allow", `install` "Install", `notNow` "Not now", `changed` "This app changed since you looked at it. Review what it asks for again.", `readonly` "Your account is read-only, so this app can't change anything for now."

- [ ] **Step 1: Write the failing tests**

```ts
// useInteractionArmed.test.tsx (fake timers; document.hasFocus mocked true, visibilityState 'visible')
test('arms after 500 ms visible and focused')
test('arms at once on real pointer movement or a key; a motionless pointermove does not arm')
test('blur disarms; returning restarts the wait')
test('a new identity is unarmed in the same render and re-arms after 500 ms') // armed -> rerender identity 'b' -> false immediately (no effect tick); +500 ms -> true
// ConsentPage.test.tsx stays green unchanged

// AppLogo.test.tsx
test('renders a safe data URL logo as an img with empty alt')
test('falls back to the catalogue icon for an unsafe logo or a broken image') // 'https://app.test/l.png' -> no img; fireEvent.error(img) -> icon

// AppApproval.test.tsx
test('shows name, Official for a global app, description and the read access words')
test('shows "From <host>" and the unverified line for an app installed by address') // origin 'https://notes.example.test:8443' -> 'From notes.example.test:8443'
test('shows the write access words for write')
test('Allow is disabled until armed and passes exactly the rendered facts')
test.each([
  ['access', { access: 'write' }], ['language', 'ru'], ['logo', { logo: 'data:image/png;base64,QUJD' }],
  ['official status', { isGlobal: true }], ['icon', { icon: 'event' }], ['origin host', { origin: 'https://other.test' }],
])('changing %s while armed disables Allow in the same render and re-arms after 500 ms', ...)
test('name/description pairs that collide under a | join get different identities') // {name:'a|b',description:'c'} vs {name:'a',description:'b|c'}
test('Not now calls onNotNow; nothing else approves')          // no prop or message path to onAllow besides the button

// ApproveAppPanel.test.tsx (vi.mock('@/api/apps'))
test('Allow sends approve-app with the shown origin, access and notifications')
test('manifest_changed refetches the list, shows the changed line and the new facts, and re-arms')
test('after manifest_changed Allow stays disabled until the refreshed facts arrived and were re-armed')
test('the readonly note shows only for a write app on a readonly account')
test('Allow is disabled offline')
test('not_found and not_installed call onGone')
test('a 400 without messageCode shows the server message and stays on the screen') // never treated as approval lost or gone
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/authserver src/features/apps/AppLogo.test.tsx src/features/apps/AppApproval.test.tsx src/features/apps/ApproveAppPanel.test.tsx`
Expected: FAIL (new modules missing); existing ConsentPage tests PASS.

- [ ] **Step 3: Implement** the signatures (`ApproveAppPanel` passes `approvalIdentity(facts, i18n.language)`; after `manifest_changed` it sets `awaitingFacts` until the list refetch resolves with different facts). Move `useInteractionArmed` from `ConsentPage.tsx` and change it to the `armedFor === identity` form above; `ConsentPage` imports it with no identity (behaviour unchanged). Layout follows `ConsentPage` (`AuthFrame` look is NOT used: the approval sits inside the app layout's workspace in a centered card `max-w-md`): logo 48px square, name `text-xl`, "Official" `Badge` or "From {host}", description, access line, unverified line for user apps, buttons stacked (Allow in the brand yellow class of `ConsentPage`, Not now `variant="secondary"`).

- [ ] **Step 3b: Add this task's keys to all 11 catalogues**

Add each key above to `locales/en.json` and translate it into `de es fr it nl pl pt ru uk zh`, same placeholders, each catalogue's register (de Sie, nl u, fr vous, pt European) and its existing word for "app", "install", "uninstall", "allow" (read the keys added by earlier tasks and `authserver.consent.*` first).
Run: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1 && go test ./internal/test/i18ntest/`
Expected: PASS (key and placeholder parity, every `t()` key present in `en`).

- [ ] **Step 4: Run tests**

Run: `cd web && pnpm exec vitest run src/features/authserver src/features/apps && pnpm exec tsc -b && pnpm lint`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): app approval screen with the consent page's click protection"
```

---

### Task 6: The app page

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Create: `web/src/features/apps/AppPage.tsx`, `web/src/features/apps/AppPage.test.tsx`
- Create: `web/src/features/apps/AppHeader.tsx`
- Modify: `web/src/app/routes.tsx` (inside `ApplicationLayout`: `{ path: '/apps/:appId', element: <AppPage /> }`)
- Modify: `web/src/features/authserver/postLoginRedirect.ts`, `web/src/features/authserver/postLoginRedirect.test.ts`
- Modify: `locales/*.json` (all 11)

**Interfaces:**
- Consumes: `useApp`, `useAppInstall`, `queryKeys.apps` (Task 2); `readAppPath`, `appSearchParams`, `isShellOrigin` (Task 3); `AppFrameHost` (Task 4); `ApproveAppPanel`, `AppLogo` (Task 5); `RouterPage.APP`, `RouterPage.SETTINGS_APP`; `useOnline`, `OfflineNotice`, `CoinLoader`, `useIsCompact`, `getToken`; `appsAvailable`.
- Produces:
  ```ts
  export function AppPage(): JSX.Element      // reads :appId and ?p; renders <AppPageView key={appId} />
  export function AppHeader(props: { app: Pick<AppDto, 'id' | 'name' | 'logo' | 'icon'> | null; showSettings: boolean }): JSX.Element
  // slim header: 32px logo, name (truncate), gear Link to RouterPage.SETTINGS_APP(id) titled t('apps.page.settings');
  // phones: a back Button first that navigates to '/' when onboarding is completed, '/?menu=1' while it is pending
  // postLoginRedirect.ts
  export function rebuildAppDeepLink(path: string): string | null
  // null unless path starts with exactly one '/', its second character is neither '/' nor '\\', it contains no '\\' and no scheme,
  // then parses to pathname /apps/<uuid>, no hash, search keys [] or ['p'] with readAppPath non-null;
  // returns RouterPage.APP(id) (+ '?' + appSearchParams(p)) rebuilt from the parts, never the input
  ```
- i18n (all 11 catalogues; English text below; namespace `apps.page`): `settings` "App settings", `missing` "This app isn't installed.", `uninstalled` "You uninstalled this app. Install it again to open it.", `install` "Install", `listFailed` "Your apps couldn't be loaded.", `unavailable` "Apps aren't available on this server."

Page states, in order of precedence (each row is one test):

| Condition | State | Renders |
|---|---|---|
| `!appsAvailable()` | unavailable | header (no app), `apps.page.unavailable` |
| `useOnline() === false` | offline | header from cached data if any, `<OfflineNotice />`, no frame |
| list has no data fetched after mount, no error | loading | header from cached data if any, `CoinLoader`; never the frame, even if the cached app says `isApproved` |
| list error | failed | `apps.page.listFailed` + `apps.frame.retry` (refetch) |
| app id not in list | missing | `apps.page.missing` |
| `!app.isInstalled` | uninstalled | `apps.page.uninstalled` + Install (`useAppInstall({ id })`, disabled offline) |
| app origin is a shell origin | refused | `apps.frame.sameOrigin` |
| `!app.isApproved` or a host refusal `not_approved`/`manifest_changed` | approval | `<ApproveAppPanel>`; `onApproved` clears the forced state; `onNotNow` → `navigate(-1)` when `previousPathname()` is not null, else the launcher list (`/` or `/?menu=1` during onboarding); `onGone` refetches |
| host refusal `not_found`/`not_installed` | follows the refetched list | invalidate `queryKeys.apps` |
| otherwise | frame | `<AppFrameHost key={JSON.stringify([app.id, app.origin, app.access, app.notifications, 'page', app.page, token])} surface="page" path={p ?? app.page} onAppRoute=... />` |

`p`: `readAppPath(searchParams)`; an invalid or repeated `p` is dropped with `setSearchParams({}, { replace: true })` and the frame starts at `app.page`. `onAppRoute(path, replace)` → `setSearchParams(appSearchParams(path), { replace })`. The page fills the workspace: `flex h-full flex-col`, the frame container `min-h-0 flex-1`, bottom padding `pb-[env(safe-area-inset-bottom)]` on phones; the frame scrolls itself.

- [ ] **Step 1: Write the failing tests**

```ts
// AppPage.test.tsx (createMemoryRouter with '/apps/:appId', '/', '/budget'; vi.mock('@/api/apps'); window.econumoConfig = { APPS: true, MCP_URL: 'https://e.test/mcp' })
test('unavailable when the server has no apps')
test('offline shows the offline notice and no frame')
test('a cached approved app does not mount the frame before a fresh fetch')
  // QueryClient with defaultOptions.queries.staleTime = TEN_MINUTES; queryClient.setQueryData(queryKeys.apps, [approvedApp]);
  // getAppList deferred -> no iframe, loader shown; resolve -> iframe
test('a list error shows Try again, which refetches')
test('an unknown id shows the missing state')
test('an uninstalled official app offers Install, which calls install-app with the id')
test('an unapproved app shows the approval screen in place of the frame')  // no iframe in the document
test('an approved app mounts the frame at its page path')                   // src 'https://app.test/embed'
test('a valid p starts the frame there; an invalid p is dropped from the URL') // ?p=%2Fx -> src .../x ; ?p=%2F%2Fevil -> location.search '' and src .../embed
test('a route from the app pushes p by default and replaces it when asked')  // router.state.historyAction 'PUSH' / 'REPLACE'
test('Back after an app route posts route to the frame and keeps the same iframe element')
test('a not_approved refusal from the frame swaps it for the approval screen')
test('a 400 without messageCode from issue-app-code shows Try again, not the approval screen')
test('the list refetch without the app (uninstalled in another tab) removes the frame')
test('a refetch with isApproved false, or a changed origin or access, removes the live iframe') // the old iframe element is no longer in the document
test('on phones Back goes to / after onboarding and to /?menu=1 during it; the gear links to the app settings')

// postLoginRedirect.test.ts (added)
test('remembers an app deep link with a valid p')   // '/apps/0190c4c2-7a3b-7c8d-9e0f-123456789abc?p=%2Fx' -> taken back verbatim
test.each(['/apps/x', '/apps/<uuid>?p=%2F%2Fevil.test', '/apps/<uuid>?p=%2Fa&p=%2Fb', '/apps/<uuid>?q=1',
  '/apps/<uuid>#x', '/apps/<uuid>/more', '/settings/apps/<uuid>'])('does not remember %s', ...)
test.each(['https://evil.test/apps/<uuid>', '//evil.test/apps/<uuid>', '/\\evil.test/apps/<uuid>', '\\\\evil.test/apps/<uuid>'])(
  'refuses %s when storing and when taking', ...) // remember -> nothing stored; a planted sessionStorage entry -> take returns '/'
test('take returns the rebuilt destination, not the stored string') // stored '/apps/<UUID>?p=%2Fx' (upper-case uuid) -> '/apps/<uuid as stored>?p=%2Fx' built by RouterPage.APP + appSearchParams
test('the consent route is still remembered as before')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/apps/AppPage.test.tsx src/features/authserver/postLoginRedirect.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement** `AppPage`, `AppHeader`, the route, and `rebuildAppDeepLink` (used by `rememberPostLoginRedirect`, which stores the rebuilt value, and by `takePostLoginRedirect`, which returns the rebuilt value; the consent prefix check stays as is). The string-shape checks run before `new URL(path, 'https://x.invalid')`.

- [ ] **Step 3b: Add this task's keys to all 11 catalogues**

Add each key above to `locales/en.json` and translate it into `de es fr it nl pl pt ru uk zh`, same placeholders, each catalogue's register (de Sie, nl u, fr vous, pt European) and its existing word for "app", "install", "uninstall", "allow" (read the keys added by earlier tasks and `authserver.consent.*` first).
Run: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1 && go test ./internal/test/i18ntest/`
Expected: PASS (key and placeholder parity, every `t()` key present in `en`).

- [ ] **Step 4: Run tests**

Run: `cd web && pnpm exec vitest run src/features/apps src/features/authserver src/app src/lib/offline-notice-coverage.test.ts src/lib/offline-coverage.test.ts && pnpm exec tsc -b && pnpm lint`
Expected: PASS (`AppPage` file contains `<OfflineNotice`).

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): app page at /apps/:appId with p sync, page states and remembered deep links"
```

---

### Task 7: Sidebar launchers

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Create: `web/src/features/apps/SidebarApps.tsx`, `web/src/features/apps/SidebarApps.test.tsx`
- Modify: `web/src/app/uiStore.ts:136-160` (`appsOpen: boolean` default `true`, `toggleApps(): void`, persisted with the store)
- Modify: `web/src/app/layouts/ApplicationLayout.tsx:283` (render `<SidebarApps collapsed={rail} />` right after `<SidebarAccountTree collapsed={rail} />`)
- Modify: `locales/*.json` (all 11)

**Interfaces:**
- Consumes: `useAppList`, `useLauncherText` (Task 2); `AppLogo` (Task 5); `RouterPage.APP`; `useIsCompact`; `Collapsible*` and classes from `web/src/features/accounts/SidebarAccountTree.tsx`; `appsAvailable`.
- Produces:
  ```ts
  export function SidebarApps(props: { collapsed: boolean }): JSX.Element | null
  // null when !appsAvailable(), no data, or no app with isInstalled; items in list order (the server's apps_order)
  ```
- i18n (all 11 catalogues; English text below): `apps.sidebar.group` "Apps".

Look, matching the account components exactly (copy the class strings from `SidebarAccountTree.tsx`):
- Desktop: group header = the desktop `CollapsibleTrigger` (`px-2 py-2.5 text-[15px]`), name `t('apps.sidebar.group')`, no total, the same chevrons; rows = the account row button (`flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left`), the 36px square (`grid size-9 ... rounded-lg bg-econumo-card`, `bg-white/20` when selected) holding `<AppLogo className="size-6" />`, name `truncate text-sm leading-tight`, launcher text on the second line `text-[13px] leading-tight` truncated (omitted when empty: one-line row), selected = the magenta gradient classes and `aria-current="page"` when the route is `/apps/:appId` with this id.
- Phone: the compact header (`text-lg` name, the 48px chevron square), tiles in `grid grid-cols-2 gap-2 pt-2 sm:grid-cols-3` with the tile button classes; logo `size-7` where the account icon sits; name; launcher text where the balance sits.
- Rail: a separator `mx-auto my-1 h-px w-8 bg-border` then one `size-10` button per app with the rail classes, `aria-label={name}`, `title={text ? \`${name} — ${text}\` : name}`; shown regardless of `appsOpen`.
- Tapping navigates to `RouterPage.APP(id)`. Nothing from the app but the name, logo copy and text.

- [ ] **Step 1: Write the failing tests**

```ts
test('renders nothing without installed apps or when apps are unavailable')
test('desktop: a row per installed app in list order with logo, name and launcher text')
test('a row without launcher text is one line')
test('the open app\'s row has the selected look and aria-current')       // route '/apps/a1' -> button aria-current 'page', class includes 'from-econumo-magenta'
test('an unapproved app shows no launcher text even with an override')
test('a frame override replaces the stored text in this tab')            // setLauncherOverride('a1', 'Soup') -> 'Soup'
test('the group collapses and the state is remembered')                 // click header -> rows hidden; useSidebarStore.getState().appsOpen === false
test('phone: tiles in the account tile grid')                            // useIsCompact true -> container class 'grid grid-cols-2'
test('rail: logo buttons after a separator with name and text in the title, even when the group is collapsed')
test('an unsafe logo falls back to the app icon')
test('uninstalled official apps have no launcher')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/apps/SidebarApps.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement** `SidebarApps`, the store flag and the layout line.

- [ ] **Step 3b: Add this task's keys to all 11 catalogues**

Add each key above to `locales/en.json` and translate it into `de es fr it nl pl pt ru uk zh`, same placeholders, each catalogue's register (de Sie, nl u, fr vous, pt European) and its existing word for "app", "install", "uninstall", "allow" (read the keys added by earlier tasks and `authserver.consent.*` first).
Run: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1 && go test ./internal/test/i18ntest/`
Expected: PASS (key and placeholder parity, every `t()` key present in `en`).

- [ ] **Step 4: Run tests**

Run: `cd web && pnpm exec vitest run src/features/apps src/app src/features/accounts && pnpm exec tsc -b && pnpm lint`
Expected: PASS (existing `ApplicationLayout` tests unchanged).

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): Apps launcher group in the sidebar, phone tiles and rail"
```

---

### Task 8: Settings → Apps and the per-app settings page

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Create: `web/src/features/apps/AppsSettingsPage.tsx`, `web/src/features/apps/AppsSettingsPage.test.tsx`
- Create: `web/src/features/apps/InstallByAddress.tsx`, `web/src/features/apps/InstallByAddress.test.tsx`
- Create: `web/src/features/apps/AppSettingsPage.tsx`, `web/src/features/apps/AppSettingsPage.test.tsx`
- Modify: `web/src/features/settings/SettingsShell.tsx` (`wide?: boolean`), `web/src/features/settings/SettingsShell.test.tsx` (create if absent)
- Modify: `web/src/features/settings/SettingsPage.tsx:180-185` (row `apps.settings.menuItem` → `RouterPage.SETTINGS_APPS` after Recurring, only when `appsAvailable()`), its test
- Modify: `web/src/app/routes.tsx` (`/settings/apps` → `<AppsSettingsPage />`, `/settings/apps/:appId` → `<AppSettingsPage />`, both inside `ApplicationLayout`)
- Modify: `locales/*.json` (all 11)

**Interfaces:**
- Consumes: `useAppList`, `useApp`, `usePreviewApp`, `useAppInstall`, `useAppUninstall`, `useAppUpdate`, `useAppOrder`, `appRefusalOf` (Task 2); `AppFrameHost` (Task 4); `AppApproval`, `ApproveAppPanel`, `AppLogo` (Task 5); `SortableList`, `orderByPreview` (`web/src/components/SortableList.tsx`); `ConfirmDialog`; `SettingsShell`; `useAccessState`; `useOnline`; `isAppInstallByAddressEnabled`, `appsAvailable`.
- Produces:
  ```ts
  export function AppsSettingsPage(): JSX.Element
  export function InstallByAddress(): JSX.Element   // rendered by AppsSettingsPage only when isAppInstallByAddressEnabled()
  export function AppSettingsPage(): JSX.Element    // /settings/apps/:appId
  // SettingsShell: wide?: boolean  -> content column without lg:max-w-xl, `flex h-full min-h-0 flex-col`
  ```
- i18n (all 11 catalogues; English text below): `apps.settings.menuItem` "Apps", `apps.settings.title` "Apps", `apps.settings.description` "Apps open inside Econumo with the access you allow. Drag to change their order in the menu.", `apps.settings.empty` "No apps are installed.", `apps.settings.available` "Available apps", `apps.settings.install` "Install", `apps.settings.official` "Official", `apps.settings.notAllowed` "Not allowed yet", `apps.settings.drag` "Drag to reorder", `apps.settings.address.title` "Install by address", `apps.settings.address.label` "App address", `apps.settings.address.placeholder` "https://app.example.com", `apps.settings.address.continue` "Continue", `apps.settings.address.hint` "Install only apps you trust.", `apps.settings.address.existing` "This app is already installed.", `apps.settings.address.open` "Open", `apps.settings.address.readonly` "Installing apps isn't available on a read-only account.", `apps.app.readAccess` "Can read your data", `apps.app.writeAccess` "Can read and change your data", `apps.app.uninstall` "Uninstall", `apps.app.uninstallConfirm` "{name} will lose access to your Econumo data and leave the menu.", `apps.app.checkUpdates` "Check for updates", `apps.app.updated` "Checked for updates.", `apps.app.open` "Open"

`/settings/apps` (`SettingsShell`, back to `RouterPage.SETTINGS`): states: list loading → `CoinLoader`; list error → `apps.page.listFailed` + `apps.frame.retry`; then the description `InfoBox`; installed apps (`isInstalled`) in a `SortableList` (drag handle on the right, `disabled` offline or while `useAppOrder` is pending; `onReorder(ids)` → `useAppOrder.mutate(ids)` with an `orderByPreview` preview until the refetch), each row: `AppLogo`, name, description (one line, truncated), "Official" badge for global, `apps.settings.notAllowed` when not approved, chevron Link to `RouterPage.SETTINGS_APP(id)`; `apps.settings.empty` when none; "Available apps": global apps with `isInstalled === false`, each with Install (`useAppInstall({ id })`, disabled offline); then `InstallByAddress` when enabled.

`InstallByAddress`: an input (`type="url"`, `inputMode="url"`) + Continue (`usePreviewApp`, disabled offline, empty, or readonly). Readonly (`useAccessState().state === 'readonly'`): input and button disabled, `apps.settings.address.readonly` shown. Preview success: `existingId` → `apps.settings.address.existing` + Open Link to `RouterPage.APP(existingId)`; otherwise `<AppApproval allowLabel={t('apps.approval.install')} facts={...preview, isGlobal: false} onAllow={(f) => install({ url: preview.origin, access: f.access, notifications: f.notifications })} onNotNow={reset} />`. The submitted `url` is always `preview.origin`, never the input's current value. Install success → `navigate(RouterPage.APP(view.id))`. `manifest_changed` → `previewApp(preview.origin)` again with `changed` shown. `invalid`/`too_many`/`rate_limited` → the server message (`apiErrorMessage`) under the field.

`/settings/apps/:appId` (`SettingsShell wide`, title = app name, back to `RouterPage.SETTINGS_APPS`, crumbs Settings → Apps): header card with `AppLogo`, name, description, "Official" or "From {host}", access words (`apps.app.readAccess`/`writeAccess`), Open (Link to `RouterPage.APP(id)`), Check for updates (only `!isGlobal`; `useAppUpdate`; toast `apps.app.updated`; disabled offline), Uninstall (`ConfirmDialog` destructive with `apps.app.uninstallConfirm`; then `navigate(RouterPage.SETTINGS_APPS)`). The page reads `useApp(appId, { fresh: true })`. States, in order: list not yet fetched after mount → header from cached data if any + `CoinLoader`; list error → `apps.page.listFailed` + `apps.frame.retry` (refetch); id not in the list → `apps.page.missing` (no header actions); `!isInstalled` → header + `apps.page.uninstalled` + Install (`useAppInstall({ id })`); not approved, or a host refusal `not_approved`/`manifest_changed` → header + `<ApproveAppPanel>`; host refusal `not_found`/`not_installed` → refetch, then the matching state; offline → header + the shell's offline notice, no frame; approved and `app.settings !== ''` and online and fresh list (`isFetchedAfterMount`) → `<AppFrameHost surface="settings" path={app.settings} key=... />` filling the remaining height (`min-h-[480px] flex-1`); no settings surface → the header alone.

- [ ] **Step 1: Write the failing tests**

```ts
// AppsSettingsPage.test.tsx
test('lists installed apps in server order with Official and Not allowed yet marks')
test('dragging sends set-app-order with the new ids and fires appAppReorder')
test('drag handles are disabled offline')
test('available official apps offer Install, which sends install-app with the id')
test('the install-by-address section is absent when the server turned it off')
test('the Settings menu shows Apps only when apps are available')        // SettingsPage

// InstallByAddress.test.tsx
test('Continue previews the address and shows the approval facts')
test('Install sends the preview origin, access and notifications even after the field was edited') // type 'https://other.test' after preview -> body.url === preview.origin
test('success opens the new app page')                                    // location '/apps/<id>'
test('a preview with existingId shows already installed and Open, no Install')
test('manifest_changed re-previews and shows the new facts with the changed line')
test('a manifest_invalid refusal shows the server message under the field')
test('a readonly account sees the readonly line and cannot continue')
test('Continue and Install are disabled offline')

// AppSettingsPage.test.tsx
test('header shows name, access in words, Uninstall, and Check for updates only for an app installed by address')
test('Uninstall confirms, sends uninstall-app, returns to Settings > Apps and fires appAppUninstall')
test('the settings frame mounts only for an approved app with a settings path, after a fresh fetch') // staleTime TEN_MINUTES client with cached data: no iframe until the refetch resolves; src origin + app.settings
test('an unapproved app shows the approval screen, not the frame')
test('an app without a settings surface shows the header alone')
test('loading, list error with Try again, missing and uninstalled states')
test('a not_approved refusal from the settings frame swaps it for the approval screen')
test('list rows and the header show the app description')
test('the settings frame is not capped to the settings column')           // no element with class 'lg:max-w-xl' around the iframe

// SettingsShell.test.tsx
test('wide drops the lg:max-w-xl cap')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/apps/AppsSettingsPage.test.tsx src/features/apps/InstallByAddress.test.tsx src/features/apps/AppSettingsPage.test.tsx src/features/settings`
Expected: FAIL.

- [ ] **Step 3: Implement** the three pages, the `wide` prop, the menu row and the routes.

- [ ] **Step 3b: Add this task's keys to all 11 catalogues**

Add each key above to `locales/en.json` and translate it into `de es fr it nl pl pt ru uk zh`, same placeholders, each catalogue's register (de Sie, nl u, fr vous, pt European) and its existing word for "app", "install", "uninstall", "allow" (read the keys added by earlier tasks and `authserver.consent.*` first).
Run: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1 && go test ./internal/test/i18ntest/`
Expected: PASS (key and placeholder parity, every `t()` key present in `en`).

- [ ] **Step 4: Run tests**

Run: `cd web && pnpm exec vitest run src/features/apps src/features/settings src/lib/offline-coverage.test.ts src/lib/offline-notice-coverage.test.ts src/lib/metrics-coverage.test.ts && pnpm exec tsc -b && pnpm lint`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): Settings > Apps with order and install by address, and each app's settings page"
```

---

### Task 9: Connected apps grouped by app

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Create: `web/src/features/authserver/groupConnectedApps.ts`, `web/src/features/authserver/groupConnectedApps.test.ts`
- Modify: `web/src/features/authserver/ConnectedAppsPage.tsx`, `web/src/features/authserver/ConnectedAppsPage.test.tsx` (fixtures already carry `clientId`, `isEmbeddable: false` from Task 2)
- Modify: `locales/*.json` (all 11)

**Interfaces:**
- Consumes: `ConnectedAppDto` with `clientId`, `isEmbeddable` (Task 2); `useAppUninstall` (Task 2); `ConfirmDialog`; `useOnline`.
- Produces:
  ```ts
  export type ConnectedEntry =
    | { kind: 'app'; clientId: Id; clientName: string; isGlobal: boolean; grants: ConnectedAppDto[] }
    | { kind: 'grant'; grant: ConnectedAppDto }
  export function groupConnectedApps(apps: ConnectedAppDto[]): ConnectedEntry[] // order of first appearance; every embeddable grant inside its client's group
  ```
- i18n (all 11 catalogues; English text below): `apps.connected.embedded` "Opens inside Econumo".

An `app` entry renders one card: name, "Official" for global, `apps.connected.embedded`, one "Connected … · Last used …" line per grant, and one Uninstall button (`ConfirmDialog` destructive, question `apps.app.uninstallConfirm`, label `apps.app.uninstall`) that calls `useAppUninstall().mutate({ id: clientId, isGlobal, access })`, `access` taken from the `useAppList` entry with that id when there is one (omitted otherwise). A `grant` entry renders exactly today's row with Revoke. No Revoke on embeddable rows.

- [ ] **Step 1: Write the failing tests**

```ts
// groupConnectedApps.test.ts
test('ordinary grants stay single rows in order')
test('grants of one embeddable client form one group at the position of its first grant')
test('two embeddable clients make two groups')

// ConnectedAppsPage.test.tsx (added; existing tests keep passing with the new fixture fields)
test('an embeddable app shows one card with Uninstall and no Revoke')
test('Uninstall confirms and calls uninstall-app with the client id, not a grant id')
test('ordinary apps keep Revoke with the grant id')
test('Uninstall is disabled offline')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/authserver`
Expected: FAIL.

- [ ] **Step 3: Implement** the grouping and the page change.

- [ ] **Step 3b: Add this task's keys to all 11 catalogues**

Add each key above to `locales/en.json` and translate it into `de es fr it nl pl pt ru uk zh`, same placeholders, each catalogue's register (de Sie, nl u, fr vous, pt European) and its existing word for "app", "install", "uninstall", "allow" (read the keys added by earlier tasks and `authserver.consent.*` first).
Run: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1 && go test ./internal/test/i18ntest/`
Expected: PASS (key and placeholder parity, every `t()` key present in `en`).

- [ ] **Step 4: Run tests**

Run: `cd web && pnpm exec vitest run src/features/authserver src/lib/offline-coverage.test.ts && pnpm exec tsc -b && pnpm lint`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): Connected apps groups an embedded app's connections under one Uninstall"
```

---

### Task 10: `docs/apps.md` and the reference client

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Create: `docs/apps.md`
- Create: `docs/apps/econumo-app.js` (plain ES module, about 120 lines, no dependencies, JSDoc), `docs/apps/econumo-app.d.ts`
- Create: `web/src/features/apps/referenceClient.test.ts`

**Interfaces:**
- Consumes: the protocol of Task 3 (message shapes, the `codeChallenge` echo), the backend's `/oauth/token` (authorization_code with PKCE, `redirect_uri` = the app origin, public client: `client_id` in the form body, no secret) and `GET /api/v1/user/get-user-data`.
- Produces:
  ```ts
  // docs/apps/econumo-app.d.ts
  export interface EconumoInit { issuer: string; clientId: string; userId: string; surface: 'page' | 'settings'; path: string; language: string; theme: 'light' | 'dark'; timezone: string }
  export interface EconumoAuthorization { issuer: string; clientId: string; code: string; verifier: string; redirectUri: string }
  export interface EconumoTokens { access_token: string; refresh_token: string; expires_in: number; token_type: string; scope: string }
  export interface EconumoFrame {
    init: Promise<EconumoInit>
    authorize(opts?: { timeoutMs?: number }): Promise<EconumoAuthorization> // rejects 'not_approved' or 'timeout'
    route(path: string, opts?: { replace?: boolean }): void
    navigate(to: string): void
    launcher(text: string): void
    on(type: 'route' | 'theme' | 'language', fn: (value: string) => void): () => void
  }
  export function connectEconumoFrame(opts?: { window?: Window; trustedIssuers?: string[] }): EconumoFrame
  export function isCanonicalIssuer(issuer: string): boolean
  export function exchangeCode(auth: EconumoAuthorization, opts?: { fetch?: typeof fetch; clientSecret?: string }): Promise<EconumoTokens>
  export function refreshTokens(args: { issuer: string; clientId: string; refreshToken: string }, opts?: { fetch?: typeof fetch; clientSecret?: string }): Promise<EconumoTokens>
  // EconumoTokens keys are exactly model.TokenResponse: access_token, token_type, expires_in, refresh_token, scope
  ```

Token endpoint facts (`internal/authserver/oauthhttp/handler.go`, `token.go`): form fields are read from the POST body only; a public client sends `client_id` in the form and no secret; a confidential one adds `client_secret` (form) or HTTP Basic; `resource` is optional and, when sent, must equal `{issuer}/mcp`, so the reference client omits it; errors are RFC 6749 JSON (`error`, `error_description`); a refresh is `grant_type=refresh_token`, `refresh_token`, `client_id` and rotates the refresh token (a replayed old one revokes the grant).

Behaviour the client must show (and `docs/apps.md` explains): `ready` is posted to `'*'` (carries nothing) and re-sent once if no `init` arrived within 2 seconds; the first `init` from `window.parent` pins the shell's origin (`event.origin`) and later messages are accepted only from `window.parent` with that origin and posted only to it; `init` with a non-canonical or untrusted issuer is ignored; `authorize` makes a fresh 32-byte verifier and its S256 challenge with Web Crypto, keeps `{issuer, clientId, verifier}` keyed by the challenge, and resolves only on a `code` message echoing that challenge (one attempt, one code); `exchangeCode` POSTs `application/x-www-form-urlencoded` to `${issuer}/oauth/token` with `grant_type=authorization_code`, `code`, `redirect_uri` (= `location.origin` of the app), `client_id`, `code_verifier`, `credentials: 'omit'` and no `Authorization` header (never the shell's bearer).

`docs/apps.md` sections: what an embedded app is; the manifest (`/.well-known/econumo.json`, fields, limits: name 60, description 200, 11 languages, 64 KB, logo SVG/PNG 64 KB, paths ≤ 200 chars starting with `/`); surfaces and the frame (sandbox attributes, no top navigation, the 10-second `ready`); the message table (both directions, including the `codeChallenge` echo; unknown types ignored; `navigate` allowlist; `route` push/replace; `launcher` 40 characters); identity (the code is the only proof; `userId` is a hint; key users by `(issuer, user id)`; exchange then `get-user-data`); issuer guidance (verbatim: "A page can forge `init`, so a server-backed app must treat `issuer` as untrusted input: accept only a canonical https origin, refuse redirects and private addresses when it calls the issuer, and tie issuer, client id, verifier and the returned code to one authorization attempt."); tokens (1 h access, rotating refresh, `read` vs `write`, routes closed to apps, 402 for read-only users); calling the API from the browser (CORS for the app origin, no `Idempotency-Key` needed); `set-app-launcher`; installing (operator `app:register --app-url`, users by address); the reference client and a 15-line usage example.

- [ ] **Step 1: Write the failing test**

```ts
// web/src/features/apps/referenceClient.test.ts
import { connectEconumoFrame, exchangeCode, isCanonicalIssuer } from '../../../../docs/apps/econumo-app.js'
test('posts ready to the parent on connect, and once more after 2 s without init')
test('init from the parent pins the shell origin; a later message from another origin is ignored')
test('an init with a non-canonical issuer is ignored')               // 'https://e.test/', 'http://e.test', 'https://u@e.test'
test('authorize posts a 43-character S256 challenge and resolves only on the matching code') // a code for another challenge leaves it pending
test('authorize rejects with not_approved on the error reply')
test('exchangeCode posts the form to issuer/oauth/token without Authorization and with credentials omit')
  // fake fetch: url 'https://e.test/oauth/token'; body has grant_type, code, redirect_uri, client_id, code_verifier and no resource; no Authorization header
test('refreshTokens posts grant_type=refresh_token with refresh_token and client_id')
// crypto.subtle comes from web/src/test/setup.ts (node webcrypto)
test('isCanonicalIssuer accepts only a bare https origin')
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd web && pnpm exec vitest run src/features/apps/referenceClient.test.ts`
Expected: FAIL (file missing).

- [ ] **Step 3: Write** `docs/apps/econumo-app.js`, its `.d.ts` and `docs/apps.md`.

- [ ] **Step 4: Run test and typecheck**

Run: `cd web && pnpm exec vitest run src/features/apps/referenceClient.test.ts && pnpm exec tsc -b && pnpm lint`
Expected: PASS. If `tsc -b` cannot resolve the `.d.ts` beside the `.js`, add `"../docs/apps/*.d.ts"` to `include` in `web/tsconfig.app.json` (no `allowJs`).

- [ ] **Step 5: Commit**

```bash
git add docs/apps.md docs/apps web/src/features/apps/referenceClient.test.ts
git commit -m "docs: embedded apps protocol guide and a tested reference client"
```

---

### Task 11: Terms consistency, regression plan, CLAUDE.md and the full suites

Also read: the Global Constraints and Decisions sections at the top of this plan.
The Shared contracts and Review Focus sections are part of them; names listed there are used exactly.

**Files:**
- Modify: `locales/{de,es,fr,it,nl,pl,pt,ru,uk,zh}.json` (every new `apps.*` key from Tasks 4-9)
- Modify: `docs/regression-test-plan.md` (sections 12a, 12c; new 12d)
- Modify: `CLAUDE.md` (Frontend: an "Embedded apps" bullet; the "Embedded apps" section: the shell side in two lines)

**Interfaces:**
- Consumes: every `apps.*` key added (in all 11 catalogues) by Tasks 4-9.
- Produces: nothing new.

- [ ] **Step 1: Consistency pass over the translations.** Re-read every new `apps.*` key across the 11 catalogues side by side. Within each language the word for "app", "install", "uninstall", "approve/allow" and "Official" must be one and the same everywhere (and match `authserver.consent.*`, e.g. `authserver.consent.official`), the register must hold (de Sie, nl u, fr vous, pt European), placeholders unchanged. Fix what differs. Run `go test ./internal/test/i18ntest/` (PASS).

- [ ] **Step 2: Regression plan.**
  - 12a: the Connected apps list item now says an embedded app's connections appear as one entry with "Opens inside Econumo" and Uninstall (no Revoke), and Uninstall removes it from the sidebar too; the `revoke-connected-app` item stays for ordinary clients.
  - 12c: heading becomes "Embedded apps (platform)"; drop "There is no app UI in this release"; every "unset" that meant off becomes `ECONUMO_APPS_USER_INSTALL=false` (unset now means on).
  - New "12d. Embedded apps (shell)" with verifiable items, 📱 where a phone check matters: an official app appears in the sidebar for every user (desktop row, 📱 phone tile, collapsed rail after a separator) with no action; the first tap shows the approval screen in place of the frame (name, Official, description, the read words; for write the write words); Allow is not clickable for half a second and after the window loses focus; Allow opens the app, Not now returns; after `app:update --refresh` with a changed `access`, the next tap asks again with the new words; the launcher text the app pushes appears on the second line (📱 under the tile name); the page header shows the logo, name and gear, 📱 with Back to the home list; the app's own navigation updates `?p=` and browser Back steps through it; a link to `/apps/<id>?p=/x` opened signed out lands there after sign-in; `navigate` to `/budget` works, to `/settings/profile/sessions` does nothing; Settings → Apps lists apps in launcher order, dragging reorders the sidebar; an uninstalled official app is under "Available apps" with Install, which brings the launcher back and asks for approval on the next tap; install by address shows the approval facts and Install opens the app; uninstall of an app installed by address removes it everywhere; the per-app page shows access in words, Check for updates (address apps only), Uninstall and the settings frame using the full width; offline both app routes show the offline notice and no frame, the sidebar still shows launchers with their logos; a read-only account can approve and open apps (write apps show the read-only line) but Install by address is disabled with its line; with the app lock on, locking hides the frame and unlocking reloads it; signing out in another tab replaces the frame with "You signed in or out in another tab."; an app that never answers shows "The app didn't respond." with Try again after 10 seconds.

- [ ] **Step 3: CLAUDE.md.** Frontend section, one bullet: "**Embedded apps** (`web/src/features/apps`, spec `2026-11-29-embedded-apps-design.md`): the `['apps']` query is persisted with logos trimmed to a budget (`trimPersistedApps`); a frame mounts only from a list fetched after mount; the handshake is `frameController.ts` (generation-bound, one authorize in flight, re-checks session, user, backend, app and origin before and after `issue-app-code`, which is sent without an `Idempotency-Key`); `protocol.ts` holds the message validator, the path rules (mirror of `model.ValidAppPath`) and the `navigate` allowlist; app route refusals carry `messageCode` (`appRefusalOf`), never compare messages." Configuration bullet already flipped in Task 1.

- [ ] **Step 4: Run the full suites**

Run: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1 && make go-test && make web-lint && make web-test && make web-bundle`
Expected: PASS (i18n parity, frontend keys, metrics and offline coverage, goldens, OpenAPI freshness, the production build with `tsc -b`).

- [ ] **Step 5: Commit**

```bash
git add locales docs/regression-test-plan.md CLAUDE.md
git commit -m "docs: embedded apps shell in the regression plan and CLAUDE.md; consistent app terms in every language"
```

## Decisions made in planning

Confirmed by the designer on 2026-12-07:

1. **Iframe reload:** a replaced document in the same frame (a second `load`, or a `ready`/`authorize` after the generation already had its `ready`, whichever comes first) drops the pending hand-off and starts a new generation; the element stays (the spec is being corrected to say so).
2. **`code` echoes `codeChallenge`:** additive to the contract, documented in `docs/apps.md`.
3. **Session change in another tab:** the frame is disposed at once; with no app lock the notice with Reload is shown (no automatic reload); with the app lock configured or seen, the lock store's existing automatic reload stands and runs after the frame is torn down.
4. **Shared contracts section:** kept; task Interfaces name its contents.
5. **Translations:** each task that adds keys translates them into all 11 catalogues in the same task, so every guard stays green after every task; Task 11 only checks terms for consistency.
6. **Pushing:** the controller pushes after each task; implementers commit only.

# Frontend

The SPA in `web/`: layout, runtime config, storage, offline behaviour and the feature surfaces.
Fuller sources are the specs named in each item (`docs/superpowers/specs/`). The embedded apps
SPA is in `embedded-apps.md`; the Activity page in `audit-log.md`.

`web/src/`: `pages/` (routes), `features/`, `components/` (shadcn-style), `api/`, `hooks/`,
`app/` (providers, router, i18n), `lib/`, `test/`. The shadcn CLI is not a dependency: add
components with `pnpm dlx shadcn add`. Lint is oxlint, tests are vitest.

## Cross-cutting

- **Runtime config** (`window.econumoConfig`, `/econumo-config.js`): the Go server generates
  the whole document (`internal/web/router`, written by `internal/web/spa`);
  `web/public/econumo-config.js` is only the fallback for `pnpm dev` without a backend.
  `VERSION` is the real running version and has no env override; `VERSION_LABEL`
  (`ECONUMO_VERSION`) is display text only; `VERSION_REF` is the source revision. Persisted
  caches are keyed by `getCacheBuster()` = `VERSION+VERSION_REF`. A change to the stored shape
  that could be read by a build sharing that key bumps `FORMAT_VERSION` in
  `transactionStore.ts`.
- **The localStorage query cache** (`econumo.query-cache`, `web/src/lib/queryPersist.ts`) is
  written without any query's error or failure reason (they carry the request headers,
  the token among them). A snapshot over the browser's quota (about 5 MB on Safari) is
  written without its largest queries until it fits, the lists the shell waits for
  (`useIsFullyLoaded`) and the app list last, and is marked `truncated`; a restore then
  prefers the complete IndexedDB copy of the same write. Both copies are bound to the session
  the tab's cache belongs to (read at restore, moved only by this tab's own sign-in or
  sign-out, as this tab stored it): once another tab signs in as another user or signs out,
  this tab writes neither until it reloads, even if the first user comes back (a new token for
  the same user alone is no switch), and nothing is written signed out. Each copy is stamped
  with its user (`owner`), a restore drops a copy of another user and restores nothing while
  signed out or while the session's user is unknown, and the transaction store
  writes, deletes and marks only for the caller's user while it is the stored session's. The
  transaction list's write-through (`revisionTracking.ts`) is bound the same way
  (`lib/sessionBinding.ts`), its owner taken when the write is scheduled, and so are a sync's
  bucket writes and deletes. `FORMAT_VERSION` 3 keeps the unstamped stores of earlier builds
  from seeding. The binding goes void as soon as `retireSession` removes the token, before
  any request of a sign-out; the persisted app list also carries the session hash of the
  answer it came from and is restored only under that session (`embedded-apps.md`, Saved
  data and opening offline). The Vue app's
  `store/*` keys are removed at start (`legacyStorage.ts`): its transaction copy alone
  filled Safari's quota.
- **Transactions live in IndexedDB**, not the localStorage query cache: database `econumo`
  (`web/src/lib/db.ts`) with stores `pendingWrites`, `importKeys`, `accountTransactions`,
  `meta`. Embedded apps' saved data has its own database next to it, `econumo-apps`
  (`features/apps/savedStore.ts`), so `econumo`'s version never moves for it.
  `transactionStore.ts` is the only reader/writer; errors never surface, and an epoch
  bumped on login/logout fences in-flight syncs. The `['transactions']` query is the
  revision-driven sync (`web/src/features/transactions/{sync.ts,revisionTracking.ts}`): it
  compares stored bucket revisions with `transactionsRevision` from `get-account-list` and
  downloads only stale accounts through `get-account-transaction-list`. Spec
  `2026-10-11-transactions-indexeddb-sync-design.md`.
- **Offline writes** (`web/src/features/pendingWrites`, spec
  `2026-11-08-offline-writes-design.md`): add/edit/delete a transaction and set a budget limit
  work offline. Operations queue in IndexedDB with one `Idempotency-Key` each, one sender
  (`sender.ts`, under a Web Lock), entry point `submit.ts`. Caches keep server rows only;
  waiting changes are overlaid at read time (`overlay.ts`). Refused changes show in the
  Inbox's "Not saved" section. Every other write is disabled offline through `useOnline`.
- **Sign-out retires the session first** (`retireSession`, `web/src/lib/retiredSession.ts`):
  one synchronous step captures the token, user and API base, removes every
  `econumo-app-stop:` key, ends the apps' in-memory authority and removes the token, so no
  saved app data is usable from then on in any tab, also if the tab closes before the
  request answers. Push clean-up and `logout-user` then run with the captured token against
  the captured base (`LogoutPage`), inside one 10 s budget from the retirement
  (`signOutBudget.ts`; `LogoutPage` caps push at 3 s, logout at 5 s, local push at 1 s, each
  also by what is left);
  every later step runs only while no session was stored meanwhile (`noNewSession`). An
  expired session (401) and a confirmed account deletion retire the same way.
- **Sign-out clears localStorage** (`signOutLocally` → `web/src/lib/signOutStorage.ts`): every
  key goes except an allowlist: the remembered email, the server address and desktop key,
  device state (locale, theme, analytics opt-out, dismissed notices and banners, the Pending at bank collapse, the measured
  keyboard height), Apple Wallet setup progress, the bank-sync cooldowns, the onboarding-finished markers, and keys
  holding work still owed (push clean-up, deletion clean-up, app lock as `clearConfig` leaves
  it, app code resets, import finalizations, the import key's pending delete); the apps'
  `econumo-app-stop:` and `econumo-app-repair:` keys are deliberately not on it. It runs before `signOutLocally`'s own awaits, so a sign-in finished meanwhile in
  another tab keeps its keys. A new key is cleared on sign-out unless added there.
- **Service worker** (`web/sw/sw.js`, production only): precaches the shell so the PWA starts
  offline; never intercepts `/api`, `/mcp`, OAuth routes, `/.well-known`, `/health`; caches
  nothing user-specific.

## Features

- **App lock** (`web/src/features/appLock`, spec `2026-11-11-app-lock-design.md`): a per-device
  PIN or pattern, frontend only, never sent to the server, no biometrics. The gate is in
  `RequireAuth`, which renders `LockScreen` instead of its outlet. Hidden in desktop mode:
  no Settings row, its route goes home, and a stored lock is ignored.
- **Sidebar** (`web/src/features/sidebar`, spec `2027-01-01-apps-and-accounts-order-design.md`):
  accounts and installed apps are rows of one tree. `buildSidebarTree` keeps accounts by `position`
  and slots apps in by `sortKey`; `orderedApps` gives the same order to the phone's app menu and
  Settings > Apps. Rows without a folder the list knows form trailing groups: that of accounts takes no drops, the group
  "Apps" takes an app back from a folder (`LOOSE_APPS_ID`, sent as `folderId: null`) and has no places inside.
  Both the sidebar (long press, `SidebarDrag.tsx`) and Settings > Accounts (grips, arrow keys) move
  rows through `useMoveRow`: one move at a time over both, and `useShownTree` shows a snapshot of
  the dropped arrangement until both lists were fetched again, since a move can rewrite other rows'
  keys. `useCanLift` says what may be lifted: nothing offline, no account of a read-only user, an
  app only from a list the server sent now; while it did not, apps are no anchors either. A form
  that picks a folder for a new account itself waits for the app list (`useAppListReady`) and uses
  `folderForNewAccount`, which skips a folder holding only apps (kept places of uninstalled ones
  included) while another visible one is left.
- **Embedded apps** (`web/src/features/apps`): see `embedded-apps.md`, sections SPA, Code
  reset (the apps' own code caches, owed resets in `localStorage`, Reset app) and Saved data
  and opening offline (the `econumo-apps` database, the stop and repair keys, the list's
  recovery).
- **Onboarding / Getting started** (`web/src/features/onboarding`, `internal/onboarding`, specs
  `2026-11-01-onboarding-day-0-design.md`, `2026-12-09-onboarding-notifications-design.md`): steps
  `categories`, `accounts`, `plan`, then client-side `apps`, `notifications` (phone only) and `connect` (the server still accepts
  `import` / `!import`). `apps` is listed while an official app is offered (global, not installed, not
  `notForServer`; `offeredApps`) and stays for the visit once listed; its Install is the
  ordinary `install-app` by `id`.
  The client is thin: each of
  `save-categories`, `save-accounts`, `save-plan`, `finish-import` is ONE server write in one
  transaction (user row lock, then the step-done check), idempotent through the `Idempotency-Key`
  (a done step answers 200 with its mappings; no body id). `finish-import` adds the upload's
  `accountIds` to the budget (the first call with no budget builds it over every visible own
  account). Progress
  is the `onboarding` user option; `completed` is terminal and written only by
  `complete-onboarding`. The `notifications` entry (`~notifications` = hand-off pending, which
  blocks only auto-completion) is written only by `set-notifications-step`, `turn-on-reminder` and
  `complete-onboarding` with `skipHandoff`; a skip survives a later turn-on, so a skipped step is
  locked. Push permission is asked only by `useThisDevice.turnOn`, inside the tap.
  Onboarding never creates debts.
- **Automatic import** (`/settings/institutions`, `web/src/features/imports/bridge`): one page
  lists every connected source with the first thing to do there and, below (`AvailableConnectors.tsx`),
  connects new ones: SimpleFIN and `bridge:<id>` by name and the services of Econumo bridges, through
  one search. Each source keeps its own page and history.
  Settings hides the entry only when there is nothing to connect AND both lists loaded.
  - `runSession.ts` is the only loop of a sign-in or sync (repeats, waiting, retries, one per source
    over all tabs through `sourceLock.ts`); `useBridgeSession.ts` + `BridgeDialog.tsx` show it. What
    the user types lives in the form of ONE question (keyed by its id), never in a cache or store.
  - The connection is on the server, encrypted to the key pair of the import passphrase
    (`lib/importCrypto.ts`, the same key SimpleFIN and `bridge:<id>` use). `deviceKey.ts` gives a session
    the unlocked key, `PassphraseStep.tsx` chooses, enters or replaces the passphrase: in the dialog
    of a first connect, on the page of a locked device. A connection is opened in memory for one
    session and never kept on the device. Bank searches and questions are never persisted.
  - `sessionMarks.ts` notes the session a source is in (localStorage, bound to the user, 5 minutes), so
    that a reload goes on with it and causes no second code. Pages are addressed by the source id
    (`/settings/institutions/:source`), as one service can be connected twice.
  - `/import/bridge-callback`: a script in `index.html` takes the address and clears the address
    bar before any other script runs; then only `BridgeCallbackPage` is rendered (no analytics, no
    app). It is never cached (`internal/web/spa`, `web/sw/sw.js`).
- **CSV import** (`web/src/features/csvImport`, spec `2026-11-16-csv-import-wizard-design.md`):
  the step wizard behind Getting started's "Import a file" link and Settings → Data; `prepareRows` builds
  both the preview and the upload. During onboarding every upload that landed rows or created
  accounts is finalised (`importFinalize.ts`, keyed per upload, persisted per user).
  With AI on it also reads a PDF, photo or text statement
  (spec `2026-12-01-statement-file-import-design.md`) after a per-file consent dialog. The
  mapping also takes `categoryId`, `payeeId`, `tagId` and `labelIds` keys, which carry
  `classify-rows`' answers into the upload.
- **Analytics** (`web/src/lib/analytics.ts`, the only file naming the vendor): identified
  only (nothing is sent without a session), hashed user id, synthetic `$host` so a
  self-hosted hostname never appears in a payload. App events name only our own apps, by address
  (`analyticsAppId`: `checklists`, `share`; a new one is added there); any other app is `custom`, and
  its name and address are never sent. Sent only by official builds: CI's publish
  workflows, `desktop-mac.yml` and `ship-dist` stamp `-X …version.Analytics=on` (served as `PRODUCT_ANALYTICS`,
  checked on the artifact by `.github/scripts/check-analytics-build.sh`); every other build
  sends nothing. Then gated by the per-user `analytics` option
  (`update-analytics`). The per-user `ai` option (`update-ai`) is the AI opt-out.
- **Other surfaces**: Reports (`/reports`: net worth, spending and cash flow, over My accounts only; the API's `budgetId` scope, which reuses `BuildBudgetPlan`, is no longer used by the SPA), the sidebar "What's new" card
  (`features/whatsNew`, driven by `last_seen_version`), the feedback form
  (`features/feedback`, posted from the browser).

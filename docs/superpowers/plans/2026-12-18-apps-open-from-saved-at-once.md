# Plan: open an app from saved data at once

Design: `docs/superpowers/specs/2026-12-18-apps-open-from-saved-at-once-design.md`. SPA only
(`web/src/features/apps`), no server, protocol or skill change. Tests are vitest; run the apps
tests touched (`pnpm --dir web exec vitest run src/features/apps/<file>`), `pnpm --dir web lint`
and `pnpm --dir web exec tsc -b` for the typecheck.

## Task 1: the early frame (`AppViewBody.tsx`)

Failing tests first, in `offlineOpen.test.tsx` (it has the record seeding, the list server with
`hang`/`500`/`error`, fake timers and the frame helpers):

1. A usable record and a list that hangs, browser online: the iframe is there at once (before
   any timer advance beyond the record read), `src` the record's page, no
   `offline-saved-line`, no `coin-loader`. `ready` gets an `init` with `online: false` and the
   saved data; `authorize` gets `error: 'offline'`. After 4 s (`OFFLINE_LIST_WAIT_MS`) the same
   iframe shows the line. Replaces the assertion of the existing hang test that the frame is null
   before 4 s (that test keeps its abort and recovery timing checks).
2. Held list request, record first; then the answer `[app]` after `ready`: same iframe, `online:
   true` posted, the line never shown, `authorize` then gets a code.
3. The answer before `ready`: same iframe; the first `init` is online (`online: true`), and
   `authorize` gets a code.
4. The answer differs (approval `appr-2`): the iframe is removed and the consent shows.
5. The answer is a 500: the iframe is removed and "Your apps couldn't be loaded." shows; Try
   again with the list hanging does not bring a frame back.
6. A reset owed for the origin (`oweReset`), list held: no iframe until the answer; then the
   reset path runs as today (a reset frame of `/.well-known/econumo-reset.html` first).
7. The stop key moved before the open (`removeStop` / a loss applied): no early iframe, loader
   path.
8. The apps query already in error from before the mount: no early iframe.

Implementation:

- `earlyOpenable = framing && online && !listOffline && !fresh && !view.listError &&
  view.recordLoaded && record !== null && !resetBeforeOpen(record.origin) &&
  offlineOpenable(record, { now, locked, keys: keysNow(record.appId) })`.
- `HostSlot` gains `early: boolean`. In the `host.app === null` branch, after the existing two
  cases: `else if (earlyOpenable && !earlyUsed)` → `setHost({ ..., mode: 'offline', record, page:
  record.launcher.page, early: true })` and latch `earlyUsed` (a `useState` set in the same
  render pass, like the other derived state here).
- In the `host.mode === 'offline'` branch, before the fresh check: `else if (host.early &&
  !listOffline && !fresh && view.listError)` → `setHost(removed(host))`. (`removed` keeps `early:
  false`.) A matching fresh answer goes through the existing hand-over, which keeps `early` so the
  host can count the open.
- The line: `host.mode === 'offline' && listOffline && host.record !== null && frameShown`.
- Pass `early={host.early}` to `AppFrameHost`.

## Task 2: counting the early open (`AppFrameHost.tsx`)

Tests in `offlineOpen.test.tsx` (`trackEvent` is mocked there): hand-over after `ready` →
exactly one `appAppOpen`, no `appAppOpenOffline`; hand-over before `ready` → one `appAppOpen`;
list hanging past 4 s after `ready` → one `appAppOpenOffline`, and a later matching answer adds no
`appAppOpen`; an error answer after `ready` → none.

Implementation: prop `early?: boolean`. A ref `openCounted`. `onFirstReady`: when `early` and
`slot.offline` and the list is not offline for the app, set `earlyReadyRef = true` and count
nothing; when `early` and not `slot.offline` (handed over before `ready`), count `APP_OPEN`;
otherwise today's rule. An effect on `[mode, listOffline]`: when `earlyReadyRef` and nothing
counted yet, `mode === 'online'` → `APP_OPEN`, else `listOffline` → `APP_OPEN_OFFLINE`. The two
existing refs (`openTrackedRef`, `offlineOpenTrackedRef`) keep their meaning; a counted early open
sets the matching one.

## Task 3: the loader after 500 ms (`AppLoader.tsx`, `AppViewBody.tsx`, `AppFrameHost.tsx`)

- New `AppLoader.tsx` exporting `APP_LOADER_DELAY_MS = 500` and `AppLoader({ since, className })`:
  a hook keeps `due = performance.now() - since >= delay`, sets a timer for the rest, renders
  `CoinLoader` in the same centred box when due and the empty box otherwise.
- `AppViewBody` holds `const [since] = useState(() => performance.now())` and replaces its local
  `AppLoader` with the new one; passes `loaderSince={since}` to the host.
- `AppFrameHost` gets `loaderSince?: number` (default: its own mount time) and uses `AppLoader`
  for the "frame null / resetting / waiting for user" box and the `starting` overlay.
- Tests (`AppPage.test.tsx` or a new `AppLoader.test.tsx`): no loader before 500 ms, one after;
  the view's loader then the host's within 500 ms shows none, and one at 500 ms from the mount.
  Existing tests that wait for the loader get the timer advanced or `findBy…` with the default
  timeout (1 s), which already covers 500 ms; adjust those that assert it synchronously.

## Task 4: docs

- `docs/internals/embedded-apps.md`, SPA bullets and "Saved data and opening offline": the early
  open, its conditions, the line only when the list is offline, the loader delay, the counting.
- `docs/superpowers/specs/2026-12-15-embedded-apps-offline-design.md`, "Online opening": one
  line pointing to the new design, which replaces its first paragraph's gate for saved data.
- `docs/regression-test-plan.md`: the apps items on opening (online open shows the saved screen
  first with no loader; the offline line only after 4 s without an answer).

## Verify

- Unit tests of the files above, lint, typecheck.
- The probe from the design (local Econumo + Checklists production build, 0/150/300 ms latency,
  light and dark): no loader, saved screen before the list answer, live after.
- CI runs the rest (`make test` is CI's).

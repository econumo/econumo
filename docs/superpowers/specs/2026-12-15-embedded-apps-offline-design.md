# Embedded apps: offline reading, faster opening, cache reset

Status: approved by the owner on 2026-12-15 (with 7 days as the offline limit). Builds on #629, #631
and #632 (permission list, approval-bound tokens, `init.permissions`) and on econumo-apps#12 (the
apps' side of the permission list), all merged on 2026-12-15, so Econumo's part waits for nothing.
Step 1, the apps' code cache, is built in econumo-apps#13. The first Econumo change of step 2 is
planned in `docs/superpowers/plans/2026-12-15-app-reset.md`. Extends
`2026-11-29-embedded-apps-design.md` and, where the two disagree, replaces it.

## Intent

An embedded app opens only online today, and every open repeats the whole sequence: app list, app
page, scripts, sign-in code, app session, data. The owner wants apps readable offline and quicker to
open, with a cache reset that can be relied on. First use: a Checklists list in a shop with no
signal.

**Goals**

- An app the user opened before opens offline, in its own interface, with the last data it saved.
- Online, the same saved data shows at once while fresh data loads.
- No cached state, code or data, can strand a user: each has an automatic way out, a user button and
  an operator switch.
- Saved data leaves the device with the session, the approval or the app.

**Non-goals**: writing offline in this round (ticking and adding items in Checklists is a later step
of its own, see Later: writing offline);
opening an app never opened on this device; background sync; hiding saved data from someone with
access to the unlocked device (Econumo's own transactions have the same exposure); keeping an app's
frame alive in the background (a possible follow-up).

**Anti-goals**: Econumo interpreting an app's data; a second, Econumo-drawn interface per app; app
code served from Econumo's origin; a persisted token, code or verifier.

## What was measured (2026-12-15, Chrome 159)

The real Checklists build in a cross-site frame with the production sandbox flags, a stand-in shell,
150 ms per answer, 10 Mbit/s; medians of five.

| | Today | With a worker |
|---|---|---|
| First open, list visible | 0.90 s | 0.90 s |
| Repeat open, list visible | 0.71 s | 0.57 s |
| Browser restarted, app server down | browser error page | 0.24 s (saved data stood in for) |

- Preloading the app chunk made no difference, so it is not part of this design.
- With the default worker lifecycle a new build arrived late and unevenly, in one run not within
  three opens. That lifecycle is not used.
- The reset rules of this document, eight runs each, on a minimal page in the same kind of frame,
  opens a little over a second apart:

| Starting from | Action | Result, all 8 runs |
|---|---|---|
| a healthy build | new build deployed | new build on the 2nd open |
| a cached build that never says `ready` | fixed build deployed, nothing else | fixed on the 2nd open |
| the same | reset page | `ok: true`; fixed on the 1st open |
| the same | kill switch | served from the network on the 2nd open |

- `Clear-Site-Data: "cache"` on the reset page did not make Chrome download a cached file again, so
  it is not used.

Not tested: Safari, iOS, Firefox. WebKit documents service workers in third-party frames as
partitioned and does not say whether their caches persist. If one is dropped, the user gets the
offline notice (see Offline opening), never a blank page.

## Amendment 2026-12-16: one source of truth per app

Written after two Codex reviews of the implementation plan (27 and 22 findings) and an on-device
check. Where this section and the rest of the document disagree, this section wins.

**Checked on the owner's iPhone (installed app, airplane mode, relaunched):** a Checklists frame
inserted by hand loaded its cached build and said `ready`. WebKit keeps the third-party worker and
its cache there, so approach 2 stands. Found on the same phone: the Vue app's `store/*` keys
(2.09 M characters of transactions) filled localStorage, so the query cache was never written;
fixed separately (#641).

### The record is the offline truth; no restored list

The offline gate no longer reads the restored app list. Every applied list answer already deletes
or confirms each record (When saved data is deleted), so a record that still exists says that its
approval stood at `confirmedAt`; an older list adds nothing. The query cache is also keyed by build,
so after any deploy the restored list is gone, and a phone that updates online and launches in a
shop could never open offline.

- A record also keeps the app's launcher entry: name, icon, origin, page, and the logo when under
  16 KB (as the persisted list does).
- An app opens offline when: a usable record (identity, generations, session, ages below); not
  suspect; `confirmedAt` at most 7 days old; lock open. The launcher shows, beside the list it has,
  any app with such a record that the list lacks.
- "Keeping the last good list" (Offline opening) stays for the launcher, but no longer gates
  opening.

### Generations in localStorage (cross-tab invalidation)

Replaces the epochs of Saved data store. `localStorage` holds, per app and for all apps:

| Key | Value | Moved by |
|---|---|---|
| `econumo-apps-owner` | hash of the session token that owns saved data, or `-` | sign-in (claims), sign-out (`-`) |
| `econumo-apps-gen` / `econumo-apps-gen:<appId>` | `{teardown, write}`, two random ids | teardown moves both; reset moves `write` |
| `econumo-apps-identity:<appId>` | hash of the identity an applied answer last allowed, or `-` | each applied list answer, each permission or approval mutation answer |

- A record stores the owner, the generations and the identity hash it was written under. It is
  usable only while all equal the current keys. A missing key matches nothing.
- **Writes** re-read the keys synchronously inside the IndexedDB read-write transaction, just before
  `put`, and compare them with the frame's (noted when that iframe was created). **Erases** delete
  only rows whose stored generations, owner or identity differ from the current keys, never by
  identity alone, so an erase that runs late cannot remove a newer save.
- **Reconciling an applied list answer** is synchronous first: for each app whose allowed identity
  hash differs from `econumo-apps-identity:<appId>`, write the new hash and move its teardown
  generation, whether or not a row exists (another tab's first save may be pending). Only then the
  IndexedDB sweep. A permission or approval mutation's answer does the same at once, without moving
  `confirmedAt`.
- **Teardown vs reset**: tabs watch `storage` events on the generation keys. A moved `teardown`
  removes that app's frames (sign-out, approval gone, uninstall, revoke, refusal); a moved `write`
  only stops their saves (Reset app in another tab, Clear the cache and reload), so a working
  frame and its unsaved work stay. A tab that resumes (visibility, `pageshow`) compares first. The
  `BroadcastChannel` is only a faster path.
- If a key cannot be written, the shell removes the old key instead (missing matches nothing) and
  turns the store off for the tab.

### The sign-out fence

- Sign-out's first synchronous step, before any request, writes `econumo-apps-owner` = `-`.
  Nothing reads, writes or delivers while the owner is not the hash of the current token.
- Only a sign-in claims the owner (writes the hash of its new token). A tab that starts never
  claims: a tab opened during a sign-out cannot re-arm saved data. Exception: when the key is
  absent (first run of this build, or a failed write removed it), start erases every row and then
  claims for the current token, since nothing can be resurrected from an empty store.
- Start with owner `-` erases every row. A delayed session event in a stale tab only clears its
  own state; it moves a global generation only when the owner still names the outgoing token.

### The frame is bound to its identity

- An iframe notes the identity it was created for: app, origin, approval, permissions, granted,
  `offline: true`, `notForServer: false`, issuer, user. Delivery of `saved` and acceptance of `save`
  read the current list entry synchronously and compare; any difference ends the operation.
- A code answer names an approval. It must equal the iframe's, except that an iframe created with
  `""` for an operator-approved app (`approvedByOperator`) accepts the first one and adopts it.
  Otherwise the code is not posted, the frame is torn down and the list fetched again.
- `save(null)` needs the same checks as a string. An old frame left after a reset cannot delete its
  replacement's data (its `write` generation is old).
- Suspect marking names the generations and the record version it saw; it cancels that app's
  pending writes; only a later valid save clears it.

### Connectivity, one table

The frame host has one effective state, read by `authorize`, `save`, resets, failure handling and
the gate:

| State | When | `authorize` | `save` | Resets, self-repair |
|---|---|---|---|---|
| online | an applied list answer since the last drop, and the browser online | as today | accepted | as today |
| reconnecting | browser online, no applied answer since the drop yet | `error: "offline"` | ignored | none |
| offline | browser offline, or the list has had no HTTP answer for 4 s | `error: "offline"` | ignored | none; `failed` owes one |

- A drop is the browser going offline, or a list attempt that ends with no HTTP response. An HTTP
  error, even a failed poll, is not a drop: a confirmed frame stays online through it.
- A list attempt with no answer is aborted (an `AbortSignal` the query function passes on) after
  4 s and retried with back-off (5, 10, 20, then every 60 s) while not online, also when the browser
  never reports a connectivity change.
- A frame mounted online stays where it is in every state; it is told `online: false` and back.

### Several frames of one app: compare-and-swap

Two tabs of Checklists each save the whole string; the older could undo the newer (a checklist
left in one tab coming back from the other).

- `init.saved` gains `version` (the record's save counter). `save` gains `base`: the version the
  app last received. The shell accepts a save only when `base` equals the current version, and
  answers `{type: "saved", ok, saved}`: on `ok: false`, `saved` is the current one, which the app
  merges into and saves again.
- Apps merge part by part, the newer `at` winning; a removal is kept as a tombstone with its `at`
  for 30 days, so it wins over an older copy.
- Reference client: `frame.save(data)` resolves `true | false | 'conflict'` with the current saved
  data on a conflict; the old `boolean` return becomes a promise.

### Checklists, in addition

- A checklist part is fetched in full (no `since`) when it is missing from the saved string or
  carries another revision; `unchanged` only renews a part of the same revision.
- Only a checklist-level absence (the list omits it, a 404 on the checklist itself, a confirmed
  leave or delete) removes its part; an item-level 404 fetches it again.
- Worker registration, its check and `update()` wait for online mode.

### Testing, in addition

Browser tests with saved data run in `econumo-apps` CI (the repo already runs Chromium and holds
Checklists), against Econumo built from a given ref, with a persistent profile; not in Econumo's
CI, which has no browser setup.

## Approaches

| | Code | Data | Verdict |
|---|---|---|---|
| 1. App keeps everything | app's worker | app's IndexedDB | Econumo cannot erase another origin's data on sign-out, user switch or uninstall; WebKit makes third-party IndexedDB ephemeral |
| **2. Hybrid (chosen)** | app's worker | Econumo's IndexedDB, opaque | real interface offline; Econumo owns deletion; adds to the standard |
| 3. Econumo draws a saved view | none | Econumo's, structured | most reliable on iPhone, but a second interface per app and a frozen content format |

Codex first proposed 3 and moved to 2 in the second round.

## Two caches, two owners

| | Code cache | Saved data |
|---|---|---|
| Holds | the app's page, scripts, styles, fonts; nothing about the user | one opaque string per app |
| Lives | app origin, Cache Storage, filled by the app's worker | Econumo origin, IndexedDB |
| Erased by | the app's worker and its reset page | Econumo alone |

Nothing about the user may enter the code cache: the worker never stores an `/api/` answer.

## App standard changes (all additive)

**Manifest**: `"offline": true` (default false; `null` reads as absent, as in every other manifest
field; any other type is a manifest error). It declares that the app keeps its code in the browser
with a worker and serves the reset page. Opening offline also needs saved data, so an app that
never sends `save` never opens offline and may declare `offline` before it saves anything; an app
that sends `save` also handles `init.online === false`. It stays `true` while the kill switch is on
(below). It is not a permission: changing it does not touch the approval.

**`init`** gains:

- `online: boolean`. Absent (an older shell) reads as `true`.
- `saved: { data: string, savedAt: string } | null`. `savedAt` is RFC 3339 UTC. `null` unless the
  manifest says `offline`.

**Shell to app**: `{type: "online", online: boolean}` when that state changes after `init`.

**App to shell**: `{type: "save", data: string}` replaces the saved data; `{type: "save", data:
null}` deletes it. Accepted only from an app with `offline: true`, in a generation to which a code
was actually delivered (a refusal does not count), so an app opened offline cannot overwrite, and
only up to 1 MB of UTF-8. Anything else is ignored.

**App to shell**: `{type: "failed"}`: the app's code could not load or start, or its server answered
that this build is too old. It is accepted from every app, before or after `ready`, and the frame is
removed. Only an app with `offline: true` is repaired (Cache reset, level 2); another shows today's
notice. The apps' bootstrap says `ready` before it loads the interface, so a broken interface is
invisible without this message. Received offline from an app with `offline: true`, it shows the
offline notice, marks the saved data suspect and leaves a reset owed for the next online open.

**`authorize` while `online` is false** is answered `{type: "code", codeChallenge, error:
"offline"}` at once; the reference client rejects with `Error('offline')`, and a later call uses a
new challenge as always. When the connection drops, the shell forgets a code request in flight and
discards its late answer, so a request that hangs cannot block the one after the reconnect.

**Reset page**: `GET /.well-known/econumo-reset.html` on the app's origin, a static page with no
dependencies. It does nothing until its parent posts `{econumo: 1, type: "reset", id}`. Then it
unregisters every service worker of the origin, deletes every Cache Storage entry, checks that none
is left and answers `{econumo: 1, type: "reset", id, ok: boolean}`. An API the browser does not
offer there counts as empty. The reference file ships in `docs/apps/econumo-reset.html` and is
copied as is. It answers the GET with 200 directly, as HTML, at most 64 KB, and keeps the title
`Econumo app reset`: a redirect could lead into the worker's scope, and a single-page app often
answers any address with its own page, so the server checks both (Cache reset). Whether a reset
worked is still decided by the page's answer in the browser. It is served with
`Cache-Control: no-store` and may be framed by the same origins as the app. **No worker scope may
include `/.well-known/`**: a page the broken worker controls could not be trusted to remove it. The
shell refuses `/.well-known/` as an app path (`?p=`, `route`, the manifest's `page`, a
notification's path), also once or twice percent-decoded; a `logo` may lie there.

**Rules for authors**

- The worker caches complete builds: precache every file of a build, downloaded past the browser's
  HTTP cache (`cache: 'reload'`), then switch. `skipWaiting` on install; keep the current and the
  previous build's cache, so an open frame can still load its lazy chunks; delete older ones. The
  page always comes from the current build's cache by name, never from a search over all caches.
  Every navigation in scope gets the cached page, whatever its path.
- Register with `updateViaCache: 'none'` and call `update()` on every online open. Serve the worker
  script with `Cache-Control: no-cache`.
- A worker whose cache is gone answers from the network, and reads a cache only by name
  (`caches.match` with `cacheName`): `caches.open` would create it again, empty, after a reset.
- On every open the page asks its worker to check itself, and a worker whose current build is
  missing from its cache, or incomplete there, fills it again. Chromium gives a reopened app the
  old worker back while another tab still uses it, and with the same script nothing is installed
  again, so after a reset nothing else would refill the cache. The kill-switch worker removes
  itself on the same request.
- The page is served from the cache first, so an app can run one build behind its server: the app's
  own API must accept the previous build. A device back after months runs a much older one, so the
  app sends an API version number when it starts its session; a server that no longer accepts it
  refuses, and the app posts `failed`.
- Never save a token, code or verifier. Put a schema number inside the string and ignore a string
  with another number.
- Save only what the server confirmed, never optimistic edits. Parts fetched at different times
  carry their own time, and the app drops a part older than 30 days: saving again renews the whole
  string.
- With `online: false`: render `saved`, disable every control that writes, do not call the network.
  On `online: true`: authorize, fetch, replace.

Compatibility: an older app ignores the new fields; an older shell ignores `save` and never sends
`saved`.

**Reference client** (`docs/apps/econumo-app.js`): `init.online`, `init.saved`, `frame.on('online',
fn)`, `frame.failed()`, `frame.save(data: string | null): boolean` (false when over the limit).
`frame.init` still resolves once.

## Econumo

### Server

- `AppManifest.Offline`, stored in the manifest copy already kept in `oauth_apps`. No migration.
- `AppView` (`get-app-list`) gains `offline: boolean` and `approval: string`: the install's
  `approval_id` while it is approved, else `""`. An operator-preinstalled app has no row before its
  first code, so it is `""` until then. `issue-app-code` therefore answers `approval` beside `code`,
  from the same transaction, and the shell uses the latest of the two.
- No new routes.

### Saved data store

A separate IndexedDB database, `econumo-apps`, not a store in `econumo`: raising that database's
version would make a rolled-back build unable to open its transactions.

Record: `{ userId, issuer, appId, origin, approval, permissions, granted, epoch, data, savedAt,
confirmedAt }`, keyed by `[userId, issuer, appId]`. A record is usable only if **every** other
identity field equals the current app's in the live list (not the copy the settings popup freezes
while it is open); otherwise it is deleted, not skipped. A save and a delivery both make this check.
`confirmedAt` is the time of the last real server answer in which this approval stood; cache writes
and restored lists never move it (the rule `answers.ts` already applies).

- Writes are coalesced per app, the last one wins, at most one a second.
- Total across apps 10 MB; the least recently saved goes first.
- A record whose `savedAt` is over 30 days old is deleted, however often the approval was confirmed.
- Any IndexedDB failure turns the store off for the tab; apps then behave as today.

**Deleting is instant; erasing follows.** `localStorage` holds the current epochs: one random value
for all apps and one per app. A frame notes both when it mounts; its saves carry those values, and
are dropped once they are no longer current, so a frame opened before a deletion can never write
after it. A record is usable only while both still match (a missing epoch matches nothing). A
deletion first writes a new epoch, which is synchronous and seen by every tab, then erases the rows.
So a stalled IndexedDB, a tab killed halfway, a suspended tab that missed the announcement or a
write that lands late can leave bytes on disk for a while, but never a record that is shown. Rows
with an old epoch are erased at start and before each write. Every read and write also checks that
token and user are still those of the frame.

**Tabs.** Deletions are also announced on a `BroadcastChannel`, so every tab removes its frame of
the app concerned, or all of them. A tab that resumes checks the epochs first. A code reset is not
announced: it leaves working frames alone (Cache reset).

**Back-forward cache.** An app view hides its frame on `pagehide`, and on a `pageshow` from that
cache checks session, lock, approval and expiry before showing it again.

### Offline opening

An app opens **offline** when all hold: the manifest says `offline`; the restored list has it
installed, approved and allowed on this server; a usable record exists; `confirmedAt` is at most 7
days old and not in the future; the app lock is open. It happens when the browser is offline, or
when the list request fails for lack of an answer, or has not answered within 4 seconds (the limit
the shell's worker uses): a phone in a shop often claims to be online. An HTTP answer, an error
included, is an answer and never opens offline.

A failed refresh must not lose the launcher: today the stored cache keeps only queries in state
`success`, and the apps query, which gives up after two retries, drops out of it after one bad poll.
The last good list is stored whatever the state of the query.

If any condition fails, today's offline notice shows, also when the browser claims to be online
(`OfflineNotice` hides itself then, so it takes a way to force it). An offline view that reaches the
7 days while open is closed with the same notice. If the app says no `ready` in 10 seconds
offline, the same notice replaces the frame, and the saved data stays.

The shell shows a line above the frame: "Offline. Saved 12 minutes ago. You can read but not change
anything." Econumo draws it, so it is translated and the same for every app.

**Back online**, or when a late list answer arrives: the app must still be installed and approved
with the same approval. Then the shell sends `online: true` in the same frame, removes the line, and
answers `authorize` again. Otherwise it removes the frame, deletes the record and shows the state
the list gives. `issue-app-code` still checks the approval on the server.

An app already open online when the connection drops keeps working as today; it also gets `online:
false`.

### Online opening

Unchanged gate: a frame mounts only from a list fetched by this view. Mounting from a list under a
minute old would save a round trip but could start an app revoked seconds earlier; left out. `saved`
goes into `init`, so the app paints before its sign-in finishes.

Releasing `saved` before the sign-in gives the app's code nothing new: code at an approved origin
can sign in silently and read the live data. The exception is an approval withdrawn elsewhere while
this device is offline, which the 7 days bound.

## Cache reset

Each row works without the ones above it.

| Level | Trigger | Clears | Works when |
|---|---|---|---|
| 1. New build | every online open checks for one | replaces the code cache whole | the cached code runs |
| 2. Self-repair | on an online open, no `ready` in time, or `failed` | the app's code cache, then one automatic reopen at the same path, without `saved` | the cached code is broken, or the saved data crashes it |
| 3. Reset app | button in the app's settings popup | the app's code cache and saved data; replaces the frame in this tab only | the app looks wrong but runs |
| 4. Clear the cache and reload | the existing action in Settings and on the sync button | every app's saved data now, each app's code cache on its next online open; open frames stay | the user does not know which app is wrong |
| 5. Kill switch | the app's operator | the app's worker and code cache, for everyone | a bad build shipped |

**How a code reset runs** (levels 2 to 4)

1. The shell writes an **owed reset** in `localStorage`: two keys per origin, the id last requested
   and the id last completed. A reset is owed while they differ. Each request writes a new
   requested id. It also deletes the saved data where the level does that. Where `localStorage`
   cannot be written, the ids live in the tab's memory: the reset still runs in this tab, but is
   neither kept nor seen by other tabs.
2. It takes a Web Lock for the origin, so two tabs never reset at once. Waiting for another tab's
   reset ends after 15 seconds as a failure (a suspended tab may hold the lock). Without Web Locks
   a late reset in one tab can remove the worker another tab just installed; that costs one open
   from the network, nothing else.
3. It loads the reset page in a hidden frame with the same sandbox, posts the command with the id
   and accepts the answer only from that window and origin, with that id, within 10 seconds of
   inserting the frame. `ok: false` is asked once more after half a second (a worker may have been
   registering).
4. On `ok: true` it writes **the id it ran** as the completed one, never the latest requested: a
   reset requested meanwhile stays owed and runs next. Then the app is mounted under the usual
   conditions, all checked again.

It never asks the app's own code for help, because that code may be what is broken. No reset page
is loaded from an origin that is not a canonical app origin, or from Econumo's own.

**A reset leaves frames that already work alone**, in other tabs too. Only Reset app replaces the
running frame, in its own tab; Clear the cache and reload waits for each app's next open. Taking a
working app away in another tab would throw away an unsaved Share draft. A worker without its cache
answers from the network, so a surviving frame cannot bring a broken build back. `ok: true`
describes one moment: a surviving worker may write a font or its build list afterwards, swept by the
next install, and a worker asked to check itself can refill a complete copy of its own current
build. Chromium gives a reopened app the old worker back while another tab still uses it, and with
the same script nothing is installed again; so on every open the page asks its worker to check
itself, and the worker refills a missing cache (Rules for authors). Accepted: a frame left open over
a deploy and a reset can miss a chunk it had not loaded yet, as it would after any deploy without
the code cache.

- An owed reset is finished before the next online mount of that app, so a closed tab or a lost
  connection only delays it. It names an origin, not a user, so it **survives sign-out**: otherwise
  signing out would leave the broken code with nothing owed.
- If it fails: "Could not reset the app. Check your connection and try again." with **Try again**
  and **Open anyway**; the reset stays owed. After three failed runs of the same request, a new
  frame no longer waits for it (a reset page the browser cannot load would otherwise delay every
  open), while Reset app, uninstall, the automatic repair and Try again still run it. To keep this
  rare, Econumo's server fetches the reset page whenever it fetches a manifest with `offline: true`,
  without following redirects. A definite miss (any status but 200, 408, 429 and 5xx; a redirect;
  not HTML; no title; over 64 KB) stores the manifest with `offline: false`, so Econumo never offers
  a reset that can never succeed. No answer keeps the stored value of that one field when the origin
  is unchanged; a new app or a new origin gets `false`. The rest of the manifest, permissions and
  issuers above all, applies either way. Opened anyway, a broken build still leaves by level 1 or 5,
  which need no reset page.
- Level 2 runs only for an app with `offline: true`, at most once each time the app is opened (per mounted frame host). "No
  `ready` in time" is the existing 10 seconds after each load of the frame, and 20 seconds from its
  creation for the first `ready`, however often the frame reloads itself. A second failure shows
  today's notice, whose Try again also resets first. The record is marked suspect and not handed out
  again, offline included, until the app replaces it. The automatic reopen keeps the current path;
  every attempt after a second failure, Open anyway included, opens the manifest's `page`.
- Level 3 is in `AppSettingsDialog`: **Reset app**, for an installed, approved app with
  `offline: true` that is allowed on this server: "Downloads the app again. Changes you have not
  saved in the app are lost. Nothing in your account is deleted." With saved data it also says that
  the data saved on this device is deleted. Disabled offline, where it could only delete the one
  readable copy.
- Level 4 stays refused offline, as today. It marks every listed app with `offline: true`, not only
  those with saved data.
- Level 5: `<APP>_OFFLINE=false` makes the app serve, at the worker's address, a worker that
  activates at once, deletes all caches and unregisters itself. Pages that still register it do no
  harm: it removes itself again. The manifest does not change, so every reset level keeps working;
  opened offline, the app then shows the offline notice. To withdraw saved data too, the operator
  sets the manifest's `offline` to false and runs `app:update <id> --refresh`: the next list answer
  deletes it on every device. A missing script is not enough: browsers keep a worker whose script
  answers 404, so the address is never removed, also by an app that gives up offline support for
  good.

**When saved data is deleted without being asked**

| Event | What goes |
|---|---|
| Sign-out (before the request to the server is sent), an expired session, account deletion, sign-in as another user | all records |
| A sign-out or user change in another tab | all, by the tab that did it and again by this one |
| A real list answer where the app is missing, uninstalled, not approved, not for this server, or has another approval, origin, permission set or `offline: false` | that app's record |
| `authorize` refused as not approved, changed, not found, not installed or not for this server | that app's record |
| Uninstall, and revoke in Connected apps, on success | that app's record, without waiting for the list |
| `save` with `null` | that app's record |
| 7 days without a confirmation, or 30 days since the save | that record, when read and at start |
| Start of the app | records of another user, or all when no one is signed in |

The first row hangs on `endAppsSession`, which every session end already runs; `signOutLocally` also
waits for it (at most 1.5 s, like the transaction store). Sign-out deletes before its request
because a tab closed between the server's sign-out and its answer keeps the local session. The last
row catches a tab killed mid-clear. One function applies this table to each real list answer. A code
cache holds nothing about the user, so it stays after sign-out; uninstalling resets it, best effort.

## Dials

| Dial | Value | Where |
|---|---|---|
| App works offline | off | manifest `offline` |
| Longest time offline without a confirmed approval | 7 days | shell constant |
| Longest life of saved data | 30 days since the save | shell constant |
| Wait for the list before opening offline | 4 s | shell constant |
| Saved data per app / all apps | 1 MB / 10 MB | shell constants |
| Save frequency | 1 per second, last wins | shell constant |
| `ready` limit, also for self-repair | 10 s (existing) | shell constant |
| First `ready` after the frame is created, however often it reloads | 20 s | shell constant |
| Reset page limit | 10 s from inserting its frame | shell constant |
| Wait for another tab's reset | 15 s | shell constant |
| Reset page size | 64 KB | server constant |
| Automatic resets each time the app is opened | 1 | shell constant |
| Oldest API version an app's server accepts | per app | app server |
| Builds kept in the code cache | 2 | worker |
| Worker on or off for an Econumo app | `<APP>_OFFLINE`, on by default | app environment |

Those an author meets are listed in `docs/apps.md` and in the skill. None is an Econumo setting:
nobody has asked to tune them.

## econumo-apps

- `packages/econumo-app`: registration, `update()`, a check request to the active worker on every
  open, and the offline session state (`renew()` rejects with `offline` without a retry loop; `online: true`
  starts it). `failed` when the app chunk does not load or the first render throws. If the chunk
  neither loads nor fails within 15 seconds, the bootstrap shows "Still loading" with **Try again**,
  which posts `failed`: the user decides, because a slow phone looks the same as a stuck one. The
  upstream client and reset page are copied unchanged, hashes checked.
- `internal/web/spa`: holds the worker source and fills in the build's files, which the server has
  embedded anyway, so no build plugin is needed. Scripts, styles and the page are precached, fonts
  are cached on first use. It serves `/app/sw.js` with `Cache-Control: no-cache` and
  `Service-Worker-Allowed: /app` (the apps open at `/app`, outside that script's default scope), the
  reset page with its own policy, and the kill-switch worker. On a check request the worker refills
  its current build when that cache is missing or incomplete (never with a newer build's page); the
  kill-switch worker deletes all caches and unregisters, as on `activate`.
- The server writes `ECONUMO_URL` into the page, so the same value goes into the worker script:
  otherwise a changed address would leave the old page cached with no new build to replace it.
- Sign-in carries the app's API version number; the shared server code refuses one below the app's
  minimum with `client_outdated` (under `errors.apiVersion`: the envelope's `code` is a number).
- `appconfig`: `<APP>_OFFLINE`. Manifest handler: `offline: true` whatever `<APP>_OFFLINE` says,
  since the reset page is always served.
- **Checklists** saves its list and the contents of the checklists opened on this device, most
  recently opened first until about 900 KB; the rest show "Open this list online first". Contents
  older than their entry in the list (another member changed it since) are shown with "Changed
  since. Go online to update": an older grocery list is more use in the shop than none. Built from
  server answers, not from the React Query cache, which holds optimistic counts. Each list answer
  drops the contents of checklists no longer in it (the user may have been removed); so does a 404.
  Opened offline, every write control is disabled. The in-memory write queue of an app opened online
  is unchanged.
- **Share** saves its report list only. Editor and preview show "Available online".

## Skills and docs

- `econumo/skills`, `build-econumo-app` (the App standard rule): the manifest field, the messages,
  the author rules, the dials, the reset page and a worker in the starter app, `contract.md`, and an
  offline and reset pass in `local-testing.md`. The review checklist gains: worker scope excludes
  `/.well-known/`, worker script address never removed, nothing about the user in a cache, no token
  in `save`, `failed` on a build that cannot start.
- `econumo-apps`: a skill of its own, `offline-econumo-app` (asked for by the owner): the rules, the
  dials, the reset levels and how to check them in an app of that repo.
  `run-app-in-local-econumo` gains how to check a production build offline, after a
  restart, and through every reset level (the dev server has no worker); `style-econumo-app` the
  look of disabled controls and saved data; `docs/architecture.md` and `docs/adding-an-app.md`.
- Econumo: `docs/apps.md`, `docs/internals/embedded-apps.md`, `docs/internals/frontend.md`,
  `docs/regression-test-plan.md`, the 11 catalogues. Events: `appOpenOffline`, and one `appReset`
  per reset the user or the shell starts, with `source` `auto` (level 2) or `settings` (level 3).
  Clear the cache and reload already has its own event; an owed reset or a Try again fires none.

## Testing

- Unit: record eligibility field by field; the deletion table, a case per row; the epochs (sign-out
  between message, transaction and commit; a stalled IndexedDB; a tab that missed the announcement);
  owed resets over failure, restart, sign-out and two tabs; controller messages and the refused
  `save` before a code; late list answer after an offline mount.
- A scripted browser check instead of browser tests in Econumo's CI, which has no browser setup: a
  Playwright script kept in `econumo-apps` (skill `run-app-in-local-econumo`), where the local
  Econumo tooling is, run by hand against a local Econumo and the real Checklists build. It covers
  reset while the worker serves a page that never says `ready`, one that reloads itself, and one
  that says `ready` and then fails; a missing reset page with Open anyway; a second tab that keeps
  working; a tab closed during a reset; Clear the cache and reload; new build, broken build, fixed
  build; kill switch. Browser tests in Econumo's CI come with saved data: offline after a full
  browser restart, server hanging rather than refusing, sign-out leaves no record.
- `econumo-apps`: the worker against a real build in the same browser setup, run in CI.
- By hand: Safari, Firefox and an installed iPhone app 📱. A dropped worker there must show the
  offline notice.

## Order of work

0. `econumo-apps`: the permission list (a prerequisite, its own change; merged in econumo-apps#12).
1. `econumo-apps`: worker, reset page, kill switch. `<APP>_OFFLINE` is on by default (the owner's
   decision): until step 2 a bad cached build leaves by a fixed build or the kill switch, not by a
   button of the user's.
2. Econumo, in two changes: first the manifest's `offline`, the reset page, `failed` and reset
   levels 2 to 4; then saved data and opening offline. Right after the first, `econumo-apps`
   declares `offline: true`, posts `failed` and has its worker check itself on every open: until
   then no app shows Reset app.
3. `econumo/skills`: in step with 2.
4. `econumo-apps`: Checklists saved data and offline view, then Share's list.
5. Writing offline in Checklists: ticking and adding items. A design of its own.

## Later: writing offline

Asked for by the owner on 2026-12-15, after reading works. Checklists already has half of it: its
write queue (`features/checklist/queue.ts`) sends in order and every write is safe to repeat, but
it lives in memory and goes with the frame. What its design has to settle:

- **Storage.** The waiting writes must outlive the frame, so they go to Econumo like saved data, as
  a second opaque string with its own message. Not in `save`: that string is a copy which may be
  dropped at any time, and an app opened offline may not replace it.
- **Deletion.** Waiting writes are the only copy of the user's work. Sign-out warns before deleting
  them, as it does for Econumo's own offline writes; the size and age limits of saved data must not
  drop them silently; Reset app says what would be lost.
- **Conflicts.** An item or checklist deleted meanwhile, or access withdrawn: the write is dropped
  and the user is told.
- **Sending.** Only after a fresh sign-in under the same approval, one tab at a time.

What this round must leave open: messages an older shell or app ignores, and a store whose records
can gain a field without a new database.

## Calls made here, not by the owner

Any app may declare `offline`, user-installed ones too (Codex would start with operator apps only);
4 seconds before opening offline;
the size limits; 30 days for saved data; the automatic single self-repair; only checklists opened on
the device are readable offline; code caches and owed resets surviving sign-out.

## Review

Codex reviewed the draft three times on 2026-12-15. The third pass left five points and one new one;
each was settled with the smallest fix or a reason in place, and not sent back. Taken: deleting
before the sign-out request, the back-forward cache, reset ids with a lock, owed
resets surviving sign-out, Open anyway, `failed`, the API version, `approval` in the code answer,
deletion on uninstall and revoke, keeping the last good list, dropping the advance fetch of
checklists, shared epochs, suspect records, checking the reset page with the manifest, and
forgetting a hanging code request. Not taken:

- A timer that resets an app which said `ready` but reports no finished render: a slow phone would
  look the same as a broken build, and the reset would make it slower. `failed`, the bootstrap's Try
  again and the Reset button cover it.
- Keeping a build's cache for as long as any frame uses it: frames end on every navigation away, and
  an app that misses a chunk reports `failed`.
- Binding `saved` to one document of the app: the origin is the boundary. Any document of it can
  sign in and read the live data.
- Clearing only the caches an app names: the origin belongs to the app, and a name missing from the
  list would be a cache that no reset reaches.
- Reloading open frames on the kill switch: they end on the next navigation, and the next open is
  clean.

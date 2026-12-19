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

Not tested here: Safari, Firefox. On iOS the amendment's on-device check found the third-party
worker and its cache kept after a relaunch in airplane mode. If one is dropped, the user gets the
offline notice (see Offline opening), never a blank page.

## Amendment 2026-12-16: one source of truth per app, fewer moving parts

Written after two Codex reviews of the implementation plan (27 and 22 findings), ten of this
amendment (15, 13, 13, 9, 8, 8, 10, 6, 7, then 12 design findings) and an on-device check. Each plan review found new races in
the coordination the previous fixes had added, so the owner approved four cuts that give up rare
cases instead of coordinating them. The sections below this one have been rewritten to match; where
a sentence below still disagrees, this section wins.

**Checked on the owner's iPhone (installed app, airplane mode, relaunched):** a Checklists frame
inserted by hand loaded its cached build and said `ready`. WebKit keeps the third-party worker and
its cache there, so approach 2 stands. Found on the same phone: the Vue app's `store/*` keys
(2.09 M characters of transactions) filled localStorage, so the query cache was never written.
Fixed in #641 (removed at start, failures stripped, the cache shrinks instead of failing) and #642
(sign-out clears localStorage).

**Not a problem after all: a deploy.** The query cache and the transaction store are keyed by build,
but an offline launch runs under the config the app last ran with, which the service worker keeps
(`web/sw/sw.js`, regression item "Offline launch after a deploy the app has not run yet"). A deploy
therefore does not empty the caches an offline launch reads. Econumo itself must start offline (its
shell, the core lists `ApplicationLayout` waits for) before any app can open offline; that is
today's offline start, unchanged here.

### The record is the offline truth

- A record keeps the app's launcher entry beside its data: name, icon, origin, page, `isGlobal`,
  and the logo when under 16 KB (as the persisted list does).
- The offline gate reads the record, not the restored app list. An app opens offline when: the
  record is usable (Saved data store); it is not suspect; `confirmedAt` is at most 7 days old and
  not in the future; `savedAt` at most 30 days old; the runtime config this launch runs under still
  allows the app as the server would (`APPS`; for an app that is not global `APPS_USER_INSTALL`, and
  `APPS_ALLOW_HTTP` when its origin needs it, the client mirror of `AppOriginNeedsHTTPAllowance`);
  the app lock is open.
  The launcher shows, beside the list it has, any app with such a record that the list lacks.
- **A frame is pinned to what it was opened from.** When the mounting list entry (online) or record
  (offline) is accepted, the frame notes the full identity and the app's stop and repair values (Stop keys).
  Delivery and every string save compare the current state with these, and a frame never adopts a
  newer stop value or identity: a difference ends its string saving, and what else happens depends
  on which key moved (Stop keys). Code acceptance compares `grant` (for an empty-approval frame, against `""` for its first code and
  with the approval that code named in place of `""` afterwards), not the stop `id`; the same holds for reconnect: a frame whose stop was moved by its own `save(null)`, or whose repair key moved, may sign in again under
  unchanged authority, but never replaces data again.
- Delivery, online and offline, reads the row again in its own IndexedDB transaction just before the
  post, after the save lock request has settled (got it or not), and builds `init` from that row only if the row still
  carries the frame's pinned identity and stop value and passes the checks above; otherwise, offline,
  the frame is removed and the offline notice shows; online, `saved` is `null`. Every offline view of saved data, mounted offline or online, ends with the offline notice at the
  earlier of `confirmedAt` + 7 days and `savedAt` + 30 days.
- Online, a frame mounts only from a list fetched by this view, and the record is delivered only
  after an applied, non-manual server answer of that list since the mount (`answers.ts`), never a
  cache edit made by a mutation meanwhile, and only when it matches that answer's entry (installed, approved with that approval, allowed
  on this server, same permissions, granted and `offline`).
- The apps query's data is stamped with the hash of the session that fetched it, at fetch time,
  and keeps it through both persistence paths; a restore drops a list whose stamp is missing or not
  the current session's. Persisted lists carry no `launcherText`, and overrides from a frame end
  with its stop value; the launcher shows them only from this session's live answers. The last good list is kept for the apps query too
  (#641 keeps it only for the bridge list).

### Cut 1: one saving frame per app

A frame host that may ever save (not an empty-approval frame, Cut 3) asks for the Web Lock
`econumo-app-save:<appId>` with `ifAvailable` when its frame is created; the decision is the moment
the request's callback runs (with the lock or with `null`), not the request's promise, which
settles only on release. A request that rejects before its callback, or whose callback has not run
after 1.5 seconds, counts as not acquired: that frame never replaces data. Only the frame that got it may replace the data; the lock goes with the frame (unmount, tab
closed). A frame that did not get it never replaces the data, even after the holder closes: its data
may be older than the holder's last save. Without Web Locks no frame saves, and apps open online as
today. A holder that becomes unable to save (stop value moved, wrong approval) cancels its queued
write and releases the lock.

**Withdrawing is open to every frame that was authorized.** Any frame that received a code in its
life may send `save(null)` while the session is the one it was opened with and the stop key,
when present, holds the approval and origin it was opened with (for an empty-approval frame, the
approval its first code named); grants and `id` may have changed, writer or not, online or offline, before or after a drop, and also after its stop value
was replaced: a drop or another frame's change must never stop the withdrawal of access the app
already saw lost. That frame still never replaces data or adopts the new stop value. It moves the stop key and deletes the record, at once, not coalesced. Apps send it on any
confirmed loss of access to something saved (Checklists: leaving or losing a checklist), without
knowing whether they are the writer. The data comes back only from a newer frame.

`init.saved` present (also as `null`) announces that the shell takes `save`; an older shell omits
it. `frame.save(data)` returns `true` when the reference client validated it locally (size, a shell
that announced saving) and posted it; whether it was stored is never reported. Gone: versions and `base`, the `saved` reply, merging, removal markers.

### Cut 2: saved data belongs to the session

A record stores `session`: the SHA-256 of the session token it was written under, in hex. It is
usable only while that equals the hash of the token in `localStorage` now. The shell computes the
hash once per token (`crypto.subtle`, asynchronous) and keeps it with the token string; until it is
known, nothing is read or written, and every use compares the token string first (synchronous).

**Sign-out retires the session first.** Its first, synchronous step captures the outgoing token and
user, removes every `econumo-app-stop:` key and removes the token (the repair keys go with the
sign-out clear of local data, #642); only then do push clean-up and
the logout request run, authenticated explicitly with the captured token against the captured API base
URL (not through the interceptor, which reads the current ones, and a sign-in page may change the
server address meanwhile), keeping today's checks on push origins and the logout redirect. Every record is then unusable at once in every tab,
also when the tab is closed before the request answers. Any later step of that sign-out (local
clean-up, push state, the clear of local data) runs only while no other session has been stored
meanwhile, and otherwise leaves the new session's state alone. Rows with another `session` are erased at start, before each
write and after a sign-in, as bytes only. After signing out and in again, an app opens offline only
after one online open.

### Cut 3: an app listed without an approval id saves only under an approval it was opened with

**Inert since #645**: `app:preinstall`, whose standing approval had no id before the first code, is
gone, and `app:install` writes approved rows with an `approval_id`. A current server never lists an
approved app under `""`; what this cut describes (and every other mention of an empty approval in
this spec) stays in the SPA until a follow-up removes it.

A frame created while the list shows an approved app with `approval: ""` never saves a string and gets `saved: null` (so the client knows it may withdraw), also after
its first code names an approval. Its first code is accepted against the empty grant it was opened
with; the approval that code names then stands in for `""` in its authorization, reconnect and
withdrawal (Cut 1); the next frame,
created from a list that has the approval, does. A code answer naming an approval other than a
non-empty one the frame was created with is not posted: the shell removes the app's stop key (the old
approval's record becomes unusable here at once), under the stop key rules (only while the key
still holds that approval and origin), removes the frame and fetches the list again. `offline: true` does
not gate a withdrawal: an app that dropped it may still withdraw what it saved.

### Cut 4: a fresh code before saving, after every drop

A frame may save a string (withdrawal is open, Cut 1) only while online, and only when a code was
delivered to it after the latest drop of the connection (the
browser going offline, or a list attempt ending with no HTTP response, a gateway error or a body
that is not the app list) and after an applied list
answer that still shows its identity. A drop takes the right away; the app's own reconnect
(`online: true`, then `authorize`) gives it back once the list confirms. On a drop the shell answers
a pending `authorize` with `error: "offline"`, drops the shell's queued string save of that frame
(the app's own write queue is the app's, and waits), and ignores late
successful answers of requests started before it; a late authoritative refusal is still applied
(Stop keys). The app abandons a session start still in flight when told
`online: false`, and starts a new one on `online: true`.

`issue-app-code` and the app's own session start are bounded independently of the list (15
seconds in the shell; the reference client waits 20 seconds for a code, one attempt, so the shell's
answer or its timeout always arrives first): on timeout the pending state is cleared and the request may be made again; a late successful
answer is ignored, a late authoritative refusal applied.

Two connectivity states remain, online and offline. A gateway status (502, 503, 504) or a 2xx
whose body is not the app list counts as no HTTP response: a proxy in front of a stopped server
answers so, and neither carries authority evidence (owner ruling, 2026-12-17). A list attempt
with no HTTP response after 15
seconds is aborted and retried (5, 10, 20, then every 60 seconds) while offline. The view goes back
online only on a list answer that still shows the app with its pinned identity (approval,
permissions, granted, `offline`, allowed on this server). Any other HTTP error answer after the 4-second
fallback keeps the offline view and the record, and the list keeps being retried, except that an
expired session (401) and an authoritative refusal always win over it: the session ends, or the app's stop
key moves and its frame goes, as in the deletion table.

### Stop keys and repair keys: two per app

`localStorage` keeps two keys per app, each replaced whole on every write; nothing ever writes an
older value back, and sign-out removes both kinds for every app.

- `econumo-app-stop:<appId>` = `{id, approval, origin, permissions, granted, offline, allowed,
  revoked}`, the **authority**, as plain fields (Calls made here, 4): `id` random, new on every
  write; `permissions` and `granted` sorted. They are not secrets (the app list carries the same)
  and sign-out removes them. Two projections compare them: the grant (every field) and the access
  (approval and origin, or `revoked`). A loss (a permission or grant gone, another approval or
  origin, `offline` or `allowed` turned off, revoked) is judged against the key itself, also after
  a restart with no list. A stored key always has `revoked: false`: a loss removes the key, and an
  absent key already matches nothing.
- `econumo-app-repair:<appId>` = a random value, the **repair** generation. Repairs write only this
  key, so a repair can never carry an obsolete authority back over a concurrent authority change.

**Invalidating comes first, synchronously; writing a new value follows under a lock.** Every
withdrawal of authority (`save(null)`, negative evidence, uninstall, revoke) first removes the stop
key, synchronously and without a lock: a missing key matches nothing, so the record is unusable at
once in every tab, also if this tab closes right after. Removing never carries an old authority
back. Writing a value (creation, an approval materializing, a new grant) is a short read, check and
write under the Web Lock `econumo-app-authority:<appId>` (separate from the lifetime save lock), so
two tabs never interleave them; each write states the authority it replaces and does nothing if the
key no longer holds it. The lock is waited for at most 1.5 seconds and a late callback does nothing;
then the key stays as it is (removed, if it was being withdrawn) and the store is off for the tab.
Without Web Locks the store is off (as for saving, Cut 1), removals still run, and apps open online
as today.

**The stop key**

- Pinned at mounting acceptance only: the stop key and the repair key are created if missing (from
  that entry) and the frame notes both, never later; a record stores both values it was written
  under. If it cannot be created (full storage), the frame still opens and signs in online from
  the live list, with saving off.
- One epoch per app: any received loss invalidates, only a fresh answer establishes (Calls made
  here, 4). A loss only removes the key (and moves the app's epoch, so an answer that started
  before it proves nothing); nothing ever writes a reduced or revoked value. Losses come from
  any received list answer, a permission, approval or manifest mutation's answer, uninstall,
  revoke, an `authorize` refusal of the kinds the deletion table lists, `disabled` (the
  authorization server switched off, every app's key) included, and a code naming another
  approval than the frame's, while the key still holds the frame's approval and origin. Uninstall
  and revoke in Connected apps answer which app and approval they removed, read inside the
  server's transaction, so a delayed answer matches the authority it actually ended.
- Written, under the lock, only when the authority actually changes (a notification switch that
  leaves the grant as it was writes nothing): at a mount when missing; by an applicable list
  answer (Cut 4) or a mutation answer with a gain, only while everything the request started
  from still holds; by an operator approval materializing (first code, or the settings popup),
  from `""` to that approval, only while the key still holds `""` (if another tab already wrote
  that approval, nothing moves, and a frame opened under `""` accepts a first code naming the
  approval now in the key, otherwise identical authority); and by `save(null)`, which removes
  the key and writes the same fields back under a new `id`.
- Negative evidence (a received list answer, a mutation answer or a refusal showing the app revoked,
  not approved, not allowed here, under another approval, with `offline: false`, or with fewer
  permissions or grants) is applied whenever it concerns the still-current
  session and the approval and origin the key held when the request started, also when it arrives
  late or after a repair.
  Positive answers keep the stricter rule: a list answer is applied to an app only if its stop and
  repair values are unchanged since the request started, otherwise the list is fetched again.
- A moved stop key ends string saving for that app and removes every frame of it that received
  a non-null `saved` or has saved a string itself (it may hold what was just withdrawn), online or offline (offline with the notice, online with today's reload of the view),
  except the frame whose `save(null)` moved it when no other write came between (the lock tells), and clears the app's launcher text (frame override
  and the live list's) until the next applicable live answer. A frame that never received saved
  data keeps working until the next list answer decides. A key gone or unreadable counts as moved.

**The repair key**

- Moved by marking a row suspect (level 2, offline `failed`, only from a frame whose session, stop
  and repair values are still current): inside one IndexedDB read-write transaction the row is
  compared with the one observed, the key moved synchronously, and the row marked; a newer row is
  left alone,
  and by a reset whose row deletion did not commit within 1.5 seconds (the reset then reports
  failure as in Cache reset). The mark's transaction is bounded at 1.5 seconds and never awaited by
  the automatic reopen.
- A moved repair key ends string saving for that app and removes no frame.
- **Resets are not authority changes**: Reset app and Clear the cache and reload delete the rows in
  a transaction and leave both keys, so working frames in other tabs keep working and may save
  their own server data again, as the reset rules want.

**Both**

- A frame notes both at mounting acceptance. A string save is accepted only while both noted values
  are current, read synchronously inside the IndexedDB write transaction just before `put`. A record
  is usable only while its stored stop and repair values are the current ones. Withdrawal follows
  Cut 1.
- If a key cannot be written, the shell removes the old one (missing matches nothing) and turns the
  store off for the tab.
- An erase deletes only rows that are already unusable (other session, a key value not current) or
  expired or over the size limit, or rows a reset or `save(null)` names, checked again on the row
  inside its transaction; never a row by identity alone.
- In the tab that made a change it takes effect at once; other tabs follow on the asynchronous
  `storage` event, so only the eligibility checks (delivery, saving) are synchronous everywhere. A
  tab that resumes (`visibilitychange`, `pageshow`) compares first. A removed or changed token ends
  the session as today.

### Suspect records

Level 2 and an offline `failed` mark the row they observed suspect (by its `savedAt`) and move the
repair key, so no writer in any tab can overwrite the mark with an earlier code. A suspect row is
not delivered until a newer frame saves a new one. The automatic reopen sends `saved: null` and,
when a usable row was withheld from it, never replaces data (it would overwrite more than it has).

### IndexedDB that stalls

Every read the opening waits for gives up after 1.5 seconds (as the transaction store does). Then
online opening goes on with `saved: null` (never omitted, so the app can still withdraw), and
offline opening shows the offline notice. A frame whose read did not finish never saves a string:
it cannot know what the record held. A store turned off for the tab still accepts `save(null)` as a
stop-key move.

### Checklists, in addition

- Saved parts follow the same revision order as its query cache (`newer()`/`keepNewer()` in
  `api/checklists.ts`): an answer older than the saved revision never replaces it, and `unchanged`
  renews only the matching revision.
- A checklist part is fetched in full when missing from the saved string or of another revision;
  only a checklist-level absence (the list omits it, a 404 on the checklist, a confirmed leave or
  delete) removes its part, and the frame drops that checklist from every copy it can render (the
  saved string it holds, the detail and list caches, the agenda) and then sends `save(null)` at
  once, writer or not; an answer to a request
  started before such a removal is dropped for that checklist.
- A saved string with another schema number is not used: offline the app shows "Open this app
  online once to update its saved data" and leaves `ready` sent.
- Opened offline (or online and gone offline): no app API request, no worker registration, check or
  `update()`; the in-memory write queue of a frame mounted online stops sending and keeps its
  contents until `online: true`, then resumes in order. The worker may still fetch a missing asset
  from the network (a browser-initiated fetch fails offline anyway).
- The general author rules below read with this: the every-open check and `update()` run on online
  opens only; the list-level 404 rule is checklist-level as above.

### Known limits (the owner's call, 2026-12-16)

The tenth review still found races between several tabs of one browser that act within the same
moment: overlapping withdrawals, a stale approval on this device after another device replaced it,
a frame that fetched data without ever saving or receiving it, a delayed answer about a checklist
created meanwhile. Each of them can leave data the signed-in user just lost access to readable
offline, on this device, in this session. The owner accepted them on 2026-12-16 as known limits,
inside the bound the design already accepts for an approval withdrawn elsewhere while this device
is offline: at most 7 days from the last confirmation, and never past a sign-out, a session change,
an account deletion or the next applicable list answer. Nothing here shows one person's saved data
to another person: the session binding and sign-out cover that. Guarantees across tabs are best
effort: Web Storage gives no cross-process locking, and no final check can be atomic with posting
`init` against another tab's sign-out. Reviews of the plan should not reopen these cases; a fix that
is cheap and local may still be taken.

Taken from the tenth review anyway:

- **Account deletion** removes every stop key synchronously before the deletion request, which
  makes every record unusable at once in every tab; the token goes after the answer, as today,
  because a refused request (an expired code, a rate limit) keeps the user signed in on the page.
- **`authserver.disabled`** is server-wide: it removes the stop keys of every app of that issuer,
  not only of the app that was refused.
- **Negative evidence from any received app-list answer** of the list counts (a gateway status or
  a body that is not the app list carries none), also one the query library
  then cancelled or did not apply; positive evidence still needs an applied answer (`answers.ts`).
- The offline launcher joins records with the installed, visible entries; an entry marked
  uninstalled in the restored list does not hide a usable newer record.

### Testing, in addition

Browser tests with saved data run in `econumo-apps` CI (it already runs Chromium and holds
Checklists), against Econumo built from a given ref, with a persistent profile; not in Econumo's CI,
which has no browser setup. The iPhone stays a manual check.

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
null}` deletes it. A string is accepted only from an app with `offline: true`. A string: only from the app's
one saving frame, online, with a code delivered after the latest drop (a refusal does not count),
so no app overwrites while offline, and only up to 1 MB of UTF-8 (Cuts 1 and 4). `null`: from any frame
that ever received a code, under the rule of Cut 1, at once and not coalesced. Anything else is ignored.

**App to shell**: `{type: "failed"}`: the app's code could not load or start, or its server answered
that this build is too old. It is accepted from every app, before or after `ready`, and the frame is
removed. Only an app with `offline: true` is repaired (Cache reset, level 2); another shows today's
notice. The apps' bootstrap says `ready` before it loads the interface, so a broken interface is
invisible without this message. Received offline from an app with `offline: true`, it shows the
offline notice, marks the saved data suspect and leaves a reset owed for the next online open.

**`authorize` while `online` is false** is answered `{type: "code", codeChallenge, error:
"offline"}` at once; the reference client rejects with `Error('offline')`, and a later call uses a
new challenge as always. When the connection drops, the shell forgets a code request in flight and
discards a late successful answer (still applying what it proves, Stop keys), so a request that hangs cannot block the one after the reconnect.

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
- On every online open the page asks its worker to check itself, and a worker whose current build is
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
- Save only what the server confirmed, never optimistic edits; send `save(null)` at once on any
  confirmed loss of access to something saved. Parts fetched at different times
  carry their own time, and the app drops a part older than 30 days: saving again renews the whole
  string.
- With `online: false`: render `saved`, disable every control that writes, make no API request and no
  worker maintenance (a missing asset may still be fetched); queued writes wait for `online: true`.
  On `online: true`: authorize, fetch, replace.

Compatibility: an older app ignores the new fields; an older shell ignores `save` and never sends
`saved`.

**Reference client** (`docs/apps/econumo-app.js`): `init.online`, `init.saved`, `frame.on('online',
fn)`, `frame.failed()`, `frame.save(data: string | null): boolean`: `true` when validated locally and
posted (Cut 1), never whether it was stored. `frame.init` still resolves once.

## Econumo

### Server

- `AppManifest.Offline`, stored in the manifest copy already kept in `oauth_apps`. No migration.
- `AppView` (`get-app-list`) has `offline` (since #635) and gains `approval: string`: the install's
  `approval_id` while it is approved, else `""`. An app installed by the operator (`app:install`)
  has its row, so its id, before its first code. `issue-app-code` answers `approval` beside `code`,
  from the same transaction. A code naming another approval than a non-empty one the frame was
created with is not posted (Cut 3).
- No new routes.

### Saved data store

A separate IndexedDB database, `econumo-apps`, not a store in `econumo`: raising that database's
version would make a rolled-back build unable to open its transactions.

Record: `{ userId, issuer, appId, origin, approval, permissions, granted, offline, session, stop,
repair, launcher, data, savedAt, confirmedAt, suspect }`, keyed by `[userId, issuer, appId]`. `session` is
the hash of the token it was written under (Cut 2), `stop` and `repair` the app's key values then (Stop keys),
`launcher` the entry the launcher shows offline. A record is usable only while `session`, `stop` and
`repair` are current; online it is delivered and saved only while every identity field equals the current
app's in the live list (not the copy the settings popup freezes while it is open). `confirmedAt` is
the time of the last real server answer in which this approval stood; cache writes and restored
lists never move it (the rule `answers.ts` already applies).

- String writes are coalesced per app, the last one wins, at most one a second; only the saving
  frame writes them (Cut 1). `save(null)` is never coalesced.
- Total across apps 10 MB; the least recently saved goes first.
- A record whose `savedAt` is over 30 days old is deleted, however often the approval was confirmed.
- Any IndexedDB failure turns the store off for the tab; apps then open online as today, still with
  `saved: null` and still able to withdraw (a stop-key removal).

**Deleting is instant; erasing follows.** Removing the token (sign-out) or moving a stop key makes
the records concerned unusable at once in every tab, synchronously; IndexedDB only erases the bytes
later, at start, before each write and after a sign-in. A stalled IndexedDB, a tab killed halfway or
a write that lands late can leave bytes on disk for a while, never a record that is shown.

**Back-forward cache.** An app view hides its frame on `pagehide`, and on a `pageshow` from that
cache checks session, lock, approval and expiry before showing it again.

### Offline opening

An app opens **offline** under the conditions of "The record is the offline truth" (amendment):
the record, not the restored list, decides. It happens when the browser is offline, or when the
list request fails for lack of an answer, or has not answered within 4 seconds (the limit the
shell's worker uses): a phone in a shop often claims to be online. A gateway status (502, 503,
504) or a 2xx whose body is not the app list is no answer, and opens offline the same way: a
self-hosted server stopped behind its proxy must still open the saved data. Any other HTTP
answer, an error included (4xx, 500, 501), is an answer and never opens offline; a 401 still ends
the session.

A failed refresh must not lose the launcher: the last good list is stored whatever the state of
the query (#641 strips failure details but keeps a held list only for bridges; the apps list is new
work here). It only fills the launcher;
offline, the records decide what opens.

If any condition fails, today's offline notice shows, also when the browser claims to be online
(`OfflineNotice` hides itself then, so it takes a way to force it). An offline view that reaches the
7 days while open is closed with the same notice. If the app says no `ready` in 10 seconds
offline, the same notice replaces the frame, and the saved data stays.

The shell shows a line above the frame: "Offline. Saved 12 minutes ago. You can read but not change
anything." Econumo draws it, so it is translated and the same for every app.

**Back online**, or when a late successful list answer arrives that is applicable (Cut 4, Stop
keys): the app must still be installed,
approved with the same approval, permissions, granted and `offline`, and allowed on this server. An
HTTP error is not such an answer: the offline view stays (Cut 4), and so does a gateway status or a
body that is not the app list. On a matching successful answer
the shell sends `online: true` in the same frame, removes the line, and answers `authorize` again;
saving needs that new code (Cut 4). On an applicable answer that does not match, it removes the
frame, moves the stop key if the authority actually changed, and shows the state the list gives. `issue-app-code` still checks the approval on the server.

An app already open online when the connection drops keeps working as today; it also gets `online:
false`.

### Online opening

Amended on 2026-12-18 by `2026-12-18-apps-open-from-saved-at-once-design.md`: while this view's
answer is pending, an app with a usable record opens at once in the offline mode below (no code,
nothing saved), and the answer then hands it over or removes it. The gate below still holds for a
frame that asks for a code.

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
| 2. Self-repair | on an online open, no `ready` in time, or `failed` | the app's code cache, then one automatic reopen at the same path, with `saved: null` | the cached code is broken, or the saved data crashes it |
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
the same script nothing is installed again; so on every online open the page asks its worker to check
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
| Sign-out (stop keys and token removed before the request), account deletion (stop keys removed before the request, token after it), an expired session, sign-in as another user | all records become unusable at once; bytes erased later |
| A sign-out or user change in another tab | the same, seen through the token and stop keys |
| A real list answer where the app is missing, uninstalled, not approved, not for this server, or has another approval, origin, permission set, `granted` or `offline: false` | that app's record (its stop key moves when the authority actually changed, with or without a record) |
| `authorize` refused as not approved, changed, not found, not installed or not for this server | that app's record |
| `authorize` refused as `disabled` (the authorization server switched off) | every app's record of that issuer |
| Uninstall, and revoke in Connected apps, on success | that app's record, without waiting for the list |
| `save` with `null` | that app's record |
| 7 days without a confirmation, or 30 days since the save | that record, when read and at start |
| Start of the app | records of another user, or all when no one is signed in |

The first row hangs on `endAppsSession`, which every session end already runs; nothing waits for
the erase. Sign-out retires the local session before its request because a tab closed between the
server's sign-out and its answer would otherwise keep it. The last row catches a tab killed
mid-clear. One function applies this table to each real list answer. A code
cache holds nothing about the user, so it stays after sign-out; uninstalling resets it, best effort.

## Dials

| Dial | Value | Where |
|---|---|---|
| App works offline | off | manifest `offline` |
| Longest time offline without a confirmed approval | 7 days | shell constant |
| Longest life of saved data | 30 days since the save | shell constant |
| Wait for the list before opening offline | 4 s | shell constant |
| Saved data per app / all apps | 1 MB / 10 MB | shell constants |
| String save frequency (`null` is never coalesced) | 1 per second, last wins | shell constant |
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
  online open, and the offline session state (`renew()` rejects with `offline` without a retry loop; `online: true`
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
  drops the contents of checklists no longer in it (the user may have been removed); so does a 404 on
  the checklist itself (not on an item), with `save(null)` as in the amendment. Opened offline,
  every write control is disabled; the in-memory write queue of an app opened online pauses offline
  and resumes in order.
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

- Unit: record eligibility field by field; the deletion table, a case per row, each checking that
  the record is unusable at once and erased later; the session hash and stop keys (sign-out between
  message, transaction and commit; a stalled IndexedDB; a tab that missed the `storage` event; a list
  answer crossing a stop change; the save lock; a non-writer's `save(null)`);
  owed resets over failure, restart, sign-out and two tabs; controller messages and the refused
  `save` before a code; late list answer after an offline mount.
- A scripted browser check, and the saved-data browser tests, in `econumo-apps` (amendment): a
  Playwright script kept in `econumo-apps` (skill `run-app-in-local-econumo`), where the local
  Econumo tooling is, run by hand against a local Econumo and the real Checklists build. It covers
  reset while the worker serves a page that never says `ready`, one that reloads itself, and one
  that says `ready` and then fails; a missing reset page with Open anyway; a second tab that keeps
  working; a tab closed during a reset; Clear the cache and reload; new build, broken build, fixed
  build; kill switch. With saved data, in that repo's CI: offline after a full browser restart,
  server hanging rather than refusing, sign-out leaves no usable record, a second tab that cannot
  save.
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
   declares `offline: true`, posts `failed` and has its worker check itself on every online open: until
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
  dropped at any time, and no app may replace it while offline.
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

The implementation plan (`2026-12-16-app-saved-data.md`) settled these; the code follows them.
Number 1, account deletion, is in Known limits ("Taken from the tenth review anyway").

2. **`offline` was already on the list** (`AppView.offline`, #635); the server change adds only
   `approval`.
3. **A frame and its own moves.** "A frame that received `saved`" means a non-null `saved`. An
   empty-approval frame (Cut 3) gets `saved: null`, never saves a string, and is not removed when
   its own first code materializes the approval. A `save(null)` registers the frame's exemption
   with a new id, removes the stop key synchronously (listeners fire now and see the exemption),
   then writes that id with the removed key's fields under the authority lock, only while the key
   is still absent and the app's epoch is the one read before the removal, and only when the
   removed key was of the frame's access. The frame is exempt while the key is absent or holds
   that id; its pin is unchanged and it never saves a string again.
4. **The stop key stores its authority as plain fields** (`{id, approval, origin, permissions,
   granted, offline, allowed, revoked}`, the sets sorted), not hashes: they are the app list's own
   data and sign-out removes them, and a loss can then be judged against the key itself after a
   restart without a live list. A loss only removes the key and moves the app's epoch; only a
   fresh applicable answer (or a mount, a materialization, a withdrawal) writes one. One epoch per
   app: any received loss invalidates, only a fresh answer establishes. This replaces "an
   authority change creates it when absent": an absent key already matches no record and no
   frame's string save.
5. **"After a sign-in"** is every `setToken`: an additive listener list (`onSignedIn`) hashes the
   new token and erases other sessions' rows; also at start and before each write.
6. **The list answer the shell trusts** is attached to the exact array the query function
   returned (a `WeakMap`, the query with `structuralSharing: false`), so a `setQueryData` array or
   a restored one carries none, and is also kept per query client as the last applied answer, so
   a mutation's cache edit does not lose it. Delivery, reconnect, saving and `confirmedAt` read
   only an app `'applicable'` in that answer, started after the latest drop; `'inconclusive'`
   (started before the latest drop, or the app's epoch moved after it, a move the answer made
   itself not counting), `'pending'` (results not published yet) and `'absent'` (established
   missing or revoked) prove nothing else. A new online mount needs the app `'applicable'` in an
   answer started after the view's mount; a running frame is kept through failed polls.
7. **Persisted lists carry a session stamp tied to the data**: the session of the answer the
   cached array came from, or the stamp registered on a restored array, through both persistence
   writes; every restore keeps the apps list only under that session. Mutation edits carry the
   stamp. A restored list fills the launcher and authorizes nothing; the start, which holds the
   token, is never serialized.
8. **Revoking a client that is not an embedded app** answers `appId: ""`, `approval: ""`.
9. **Browser tests with saved data run in `econumo-apps` CI** against Econumo built from a given
   ref with a persistent profile.
10. **Checklists' Today page and agenda are not saved**: offline, Today shows "Available online"
    and the list page leaves out what needs the agenda.
11. **Withdrawal by the operator**: `offline: false` and `app:update <id> --refresh` make every
    record unusable at the next list answer on each device (a stop-key removal, at once); the
    bytes are erased later. No command of its own.
12. **One recovery schedule, one owner.** Resolution is client state: false from a browser drop,
    an attempt that ended without an HTTP response (a gateway status or a body that is not the app
    list counts as none) or 4 s without one; true again only with a
    successful answer started after that. Each app view retains its app; a retained app is offline
    until an answer after that shows it `'applicable'` or `'absent'`. While any retained app is
    offline, one scheduler per query client is the only thing that sends the list (5, 10, 20, then
    every 60 s, one permit per point when nothing is on the wire); other dispatches wait without a
    request, retries are off and global invalidations leave the apps list alone. Outside recovery
    the list behaves as before. The 4 s fallback decides only how a view opens; a running frame
    goes offline only on a drop. Every invalidation an app mutation awaits is bounded at 15 s.
13. **Reconnect identity leaves out `page`**: a page change applies on the next open; the default
    path is pinned at mount.
14. **Transport binding apart from authority.** A frame's message binding (frame, app, origin,
    window, token, user, backend) is taken at mount and never reads the live grant; `ready`,
    `failed`, `init`, offline `authorize` answers and `save(null)` need only it. Posting a code
    and string saves need the live applicable entry and the stop key. Without the shell's session
    hash, Web Locks or storage, saving is off and the authority rule runs against an in-memory
    trusted authority per tab instead of the key.
15. **Persistence is bound to the session the in-memory cache belongs to** (fixed for the whole
    cache in #643); sign-out's retirement voids the binding before any request.
16. **Gateway errors and a body that is not the app list are no answer** (owner ruling,
    2026-12-17, after the final review): a 502, 503 or 504, or a 2xx whose body is not the app
    list, ends the list attempt as one without an HTTP response. It opens offline under the same
    rules (the 4 s fallback and the recovery schedule unchanged), applies no losses and withdraws
    nothing. Every other status keeps the earlier rule: it never opens offline, and a 401 ends the
    session.

## Review

Codex reviewed the draft three times on 2026-12-15. The third pass left five points and one new one;
each was settled with the smallest fix or a reason in place, and not sent back. Taken: deleting
before the sign-out request, the back-forward cache, reset ids with a lock, owed
resets surviving sign-out, Open anyway, `failed`, the API version, `approval` in the code answer,
deletion on uninstall and revoke, keeping the last good list, dropping the advance fetch of
checklists, shared epochs (later replaced by the amendment's session hash and keys), suspect records, checking the reset page with the manifest, and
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

# Embedded apps: open from saved data at once

Status: draft, 2026-12-18. Amends `2026-12-15-embedded-apps-offline-design.md`, section "Online
opening", and its amendment's "The record is the offline truth". Where the two disagree, this
document wins.

## Problem

Opening an app that was opened before still goes through Econumo's loader and a blank frame before
the app shows anything, even though the app's code is cached and its last screen is saved on the
device. Seen as a blink: loader, blank (white in the light theme), then the app.

Measured on 2026-12-18 with headless Chromium, Checklists' production build (code cache on, saved
data present), a warm Econumo tab and a click in the sidebar. Times are from the click:

| Added latency per request | Loader shown | Frame revealed (`ready`) | Saved data painted |
|---|---|---|---|
| 0 ms | 140 to 200 ms | 200 ms | about 250 ms |
| 150 ms | 125 to 355 ms | 355 ms | about 400 ms |
| 300 ms | 145 to 525 ms | 525 ms | about 575 ms |

The loader covers the `get-app-list` round trip: an online frame mounts only after an answer to a
list request this view started (`AppViewBody`, `fresh`). On a phone that is one full round trip
to Econumo, often more. After `ready` the frame is visible for one or more frames before the app
has painted the `init` it was just sent: Econumo's loader is replaced by an empty frame.

With `get-app-list` held for 5 s, the existing 4 s fallback opens the app from its saved record
(offline mode, no code) and, when the answer arrives, hands the same iframe over to online with
no reload, no blank and no second loader. Only the "Offline. Saved … ago" line and the app's
disabled write controls change. So the safe, reviewed path that shows saved data at once already
exists. It is just taken 4 s late.

## Change

### 1. Open from the record while the list is pending

On an online open, while this view has no answer to its own list request yet, an app whose saved
record passes `offlineOpenable` (the record checks of the amendment: not suspect, confirmed within
7 days, saved within 30, allowed by this launch's config, app lock open, the session's keys) opens
from the record at once, exactly as an offline open does:

- the host mounts in `mode: 'offline'` from the record, `init.online: false`, no code is asked for
  and nothing is saved;
- the "Offline. Saved … ago" line is **not** shown while the list is only pending: the browser is
  online and nothing is known to be wrong. It shows when the list becomes unreachable for the app
  (`listOffline`: no answer within 4 s, a dropped attempt, the browser offline), as today;
- the first applicable answer of this view decides, through today's hand-over: same identity, the
  same iframe gets `online: true` and signs in; another identity, the frame is removed and the
  page shows what the list says (consent, missing, not for this server…).

Only the trigger moves: from "the list is unreachable" to "the list has not answered yet". Every
rule about what an offline frame may do stays.

**When it applies.** All of these, read at the moment the page would otherwise show the loader:

- the browser is online, the list is not offline for the app (`listOffline` false), and the view
  has no applied answer of its own yet (`fresh` false);
- the apps query is not in error (`isError` false), and has not been since this view mounted. An
  error left from before this view, or a Try again after an error answer, takes today's path (the
  loader, then the 4 s fallback as today): the early path is closed for the rest of the mount once
  the view has seen an error;
- no code reset is owed for the app's origin (`resetBeforeOpen` false). An owed reset runs only
  before an online frame (an open from saved data runs none), and an early frame becomes that
  frame's place by the hand-over, so the reset would never run: a build that broke stays broken.
  With a reset owed, the page waits for the list and resets first, as today;
- the view has not opened early before (one early frame per page mount). A frame the answer
  removed is not brought back by a later pending request;
- the record was read and passes `offlineOpenable` with the keys of now. A denial already applied
  in this tab (another view's answer that withdrew the approval or removed the app) has moved the
  app's stop key (`lossOn` in `authority.ts` removes it from `localStorage`, shared by the tabs),
  so the record no longer matches `keysNow` and no early open happens. Storage cleanup that follows is not waited for.

**Orderings.** The record read and the list request start together on mount.

- Answer first, then the record: the frame mounts online as today; the late record changes
  nothing (the host slot is taken).
- Record first, answer before the frame says `ready`, or after: today's hand-over in
  `AppViewBody` switches the host to `mode: 'online'` with the same key; the host's reconnect
  effect turns the slot online (the slot exists from the iframe's mount, `openSlot`). A `ready`
  after that gets an online `init` with a code; after `ready` the frame gets `online: true` and
  signs in again. Tests cover both.
- Answer during the early frame's code reset: not possible, an early open never resets (above).
  A reset owed meanwhile (by another tab) is checked again at the hand-over: then the early frame is
  removed instead of handed over, and the online frame that follows resets first.
- **The hand-over inside the host.** The slot's offline pin may still be running when the answer
  arrives, and so may the `init` the frame's `ready` started. A pin generation per slot settles
  both: the reconnect effect moves it, a pin that completes under an older generation installs
  nothing, and `initPayload` starts over when the generation moved while it waited (for `slot.ready`
  or for `deliver`), so the `init` posted is always built from the current saved frame. The same
  race exists today after the 4 s fallback; the early open makes it the common path.

**An HTTP error answer** (4xx, 500, 501) to this view's request is an answer, and the offline
design says it never opens offline. An early frame therefore ends on it while the list is not offline for
the app: removed, and the page shows today's "Could not load the app list" with Try again. Once
the 4 s fallback has turned it into an offline view, an error keeps it, as for any offline view
today. A gateway status or a body that is not the
list is no answer (offline design), so the early frame stays and becomes an offline view once
`listOffline` holds. A 401 ends the session as today.

**What the early frame may show: a decision.** This moves the boundary of the offline design.
There, on a healthy network, saved data reached the app only after this view's answer confirmed
the approval. Here it reaches the app before. The case that differs: an approval withdrawn (or the
app removed) on another device since this device last heard the list. The early frame then hands
the app's saved string to the app's code at the record's origin, and shows it to the user, for one
round trip, before the answer removes the frame. Removing the frame does not take back what was
delivered.

Accepted, for these reasons:

- the string is the app's own: its code wrote it from what its server sent, and that server keeps
  its copy whatever Econumo does. Delivering it back to the same origin gives the app nothing it
  did not have; the withdrawal stops new Econumo data, which still needs a code;
- the user it is shown to is the user who saved it, on the device it was saved on;
- the same delivery already happens today whenever the list does not answer within 4 s, and with
  the browser offline, for up to 7 days (the offline design's bound);
- no code is asked for and nothing is saved before the answer: `issue-app-code` and every saving
  rule still need this view's answer.

Besides the saved string, `init` carries the user id, the issuer, the path, the granted
permissions, language, time zone, theme and the AI flags. Code at the record's origin gets them
before the answer, as an offline open does today. If that origin changed hands since the record was
saved, the new owner's code gets them for one round trip. Accepted as for offline opens: the
origin is the one the user approved, and the server-side checks (`issue-app-code`) still stand
between it and any data.

Mounting an *online* frame (one that asks for a code) from a list older than this view stays out,
as "Online opening" decided.

**An error answer ends the display, not the delivery.** The offline design's "an HTTP error never
opens offline" becomes: an HTTP error to this view's request ends an early frame. The saved string
may have been delivered before it. A 401 ends the session as today, which deletes the saved data.

**No age line while pending.** The record may be up to 30 days old, and during the wait (one round
trip, at most 4 s) nothing says so. Accepted: the app's write controls are disabled meanwhile, and
past 4 s the line appears. An app that wants to say how old its data is can draw that itself from
its own saved string.

### 2. No Econumo loader for a quick open

The loader (`CoinLoader`) inside the app area appears only after the app area has been waiting
for 500 ms since the page opened. A quicker open shows the page's plain background until the app
paints. This covers the loaders in `AppViewBody` (list pending, server's "gone" settling, offline
record read) and the host's (before the frame, during a reset, while the hidden frame waits for
`ready`). The delay is one deadline from the page's mount, not restarted by each loader, so a
slow open shows the loader 500 ms after the click in total. After that deadline any later loading
state (a frame replaced by the answer, a reset, Try again) shows the loader at once, as today.

**The blank between `ready` and the app's paint stays.** The frame is still revealed on `ready`,
and the app paints its `init` a frame or a few later. Econumo cannot see a cross-origin paint
without a protocol change. What the user saw as a blink was the loader giving way to that blank.
Without the loader the area goes from the page background to the app. In the measurements the
blank before the paint had the page's theme in both themes and with Econumo's theme set against
the system's (the app takes its colours before `ready`). A new `painted` message would close the
remaining gap; it is left for later, since it changes the app standard.

With 1 and 2 an app with a saved record shows: blank background for the time it takes its cached
code to say `ready` and paint (tens of milliseconds), then its saved screen, which turns live
after one round trip. An app without a record (first open, an app without `offline: true`)
behaves as today, minus the loader for the first 500 ms.

### 3. Analytics

Unit: one event per frame host, the first outcome decides and is never revised, also when the
host opens another frame later (Try again, back online after an offline view ended). An early
outcome waiting for the list belongs to the slot that said `ready`: a slot that ended or was
replaced counts nothing.

- A host mounted online: `appAppOpen` at its first `ready`, as today.
- A host mounted offline because the list was unreachable: `appAppOpenOffline` at its first
  `ready`, as today.
- An early host: after its first `ready`, `appAppOpen` when it is handed over online, or
  `appAppOpenOffline` when the list turns unreachable while it is still offline, whichever comes
  first. If the hand-over comes before `ready`, the host is an online one by then and counts at
  `ready` as `appAppOpen`. A host removed (non-matching answer, error answer, the user leaving)
  before either counts nothing; a frame mounted after it counts on its own.

## Not changed

- The online gate for a frame that asks for a code, `issue-app-code` and its server checks.
- The record checks, the saving rules (Cuts 1 to 4), stop and repair keys.
- The app standard and the protocol: an app sees an offline open followed by a reconnect, which it
  already handles. No change to `docs/apps.md`, `econumo-app.js` or the skills.
- The settings popup (`withFrame: false`) never mounts a frame.

## Risks

- **Write controls flip.** An app shows its read-only state (Checklists dims its + button) for
  one round trip, then enables it. Judged far better than the loader and the blank. Making the
  app look writable while waiting would need a protocol change.
- **An early frame that disagrees with the answer is removed.** The user sees the saved screen,
  then the consent or the error. Rare: approval changed on another device.
- **A broken cached build.** An early frame whose code never says `ready` is normally handed
  over online by the answer first; its timeout is then an online break, which runs today's
  automatic reset. If the 10 s limit comes while it is still offline (the list unreachable), it
  shows the offline notice, as an offline frame does (an offline timeout owes no reset; an offline
  `failed` does). The next open is early again, and is repaired once the answer hands it over and
  its `ready` is late online.

## Testing

- `AppPage.test.tsx` / `offlineOpen.test.tsx`: with a usable record and the list request pending,
  the frame mounts in offline mode with no loader and no saved line. The matching answer hands it
  over (same iframe, `online: true`). A non-matching answer removes it. An error answer removes it
  and shows the list error. `listOffline` after 4 s shows the saved line on the same frame.
  More cases: the answer before the record read; the answer before `ready` (first `init` online,
  with a code); an error answer, then Try again with the record still there (no early frame); a
  reset owed (no early frame, reset first); a stop key moved before the open (no early frame); the
  session changing or the app lock closing while the record is read; leaving the page before the
  answer.
- Loader delay: no `CoinLoader` before 500 ms, one after, and not restarted when the view's
  loader gives way to the host's; after the deadline a replaced frame shows it at once.
- Analytics: exact counts for: hand-over after `ready`, hand-over before `ready`, 4 s then a
  matching answer (offline only), removed before either (none).
- By hand: the probe above (screencast of the open at 0, 150 and 300 ms latency) shows no loader,
  saved data first, then the live screen.
- Regression plan: the apps items on opening (online open, offline open) state the new first
  paint.

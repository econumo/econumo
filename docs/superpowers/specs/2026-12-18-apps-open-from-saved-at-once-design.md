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

**An HTTP error answer** (4xx, 500, 501) to this view's request is an answer, and the offline
design says it never opens offline. An early frame therefore ends on it: removed, and the page shows
today's "Could not load the app list" with Try again. A gateway status or a body that is not the
list is no answer (offline design), so the early frame stays and becomes an offline view once
`listOffline` holds. A 401 ends the session as today.

**What the early frame may show.** It shows what the same device would show with the network off
for 4 seconds: the app's own saved string, to code at the origin the record was saved under. The
offline design's reasoning for releasing `saved` holds unchanged (code at an approved origin could
sign in and read the live data anyway). The exposure added is the one that design already accepted
for offline opens: an approval withdrawn on another device shows its saved data here until this
view's answer arrives (one round trip online, instead of up to 4 s on a slow network today).
Mounting an *online* frame (one that asks for a code) from a list older than this view stays out,
as "Online opening" decided.

### 2. No Econumo loader for a quick open

The loader (`CoinLoader`) inside the app area appears only after the app area has been waiting
for 500 ms since the page opened. A quicker open shows the page's plain background until the app
paints. This covers the loaders in `AppViewBody` (list pending, server's "gone" settling, offline
record read) and the host's (before the frame, during a reset, while the hidden frame waits for
`ready`). The delay is measured from the page's mount, not restarted by each loader, so a slow
open still shows the loader after 500 ms in total, and the loader never shows twice.

With 1 and 2 an app with a saved record shows: blank background for the time it takes its cached
code to say `ready` and paint (tens of milliseconds), then its saved screen, which turns live
after one round trip. An app without a record (first open, an app without `offline: true`)
behaves as today, minus the loader for the first 500 ms.

### 3. Analytics

`appAppOpenOffline` counts opens that read the record because the list was unreachable. An early
open is counted once its fate is known: `appAppOpen` when it is handed over online, or
`appAppOpenOffline` when the list turns unreachable first. An early frame removed by a non-matching
answer or an error answer counts neither (the page then shows consent or an error, and a frame
mounted after it counts as today).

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
- **The 10 s `ready` limit of an offline frame** applies to the early frame. On its timeout the
  offline notice shows today even though the browser is online. Left as is: a cached build that
  does not say `ready` within 10 s is broken, and the next online open repairs it (code reset).

## Testing

- `AppPage.test.tsx` / `offlineOpen.test.tsx`: with a usable record and the list request pending,
  the frame mounts in offline mode with no loader and no saved line. The matching answer hands it
  over (same iframe, `online: true`). A non-matching answer removes it. An error answer removes it
  and shows the list error. `listOffline` after 4 s shows the saved line on the same frame.
- Loader delay: no `CoinLoader` before 500 ms, one after, and not restarted when the view's
  loader gives way to the host's.
- Analytics: the early open fires `appAppOpen` on hand-over, `appAppOpenOffline` when the list
  turns unreachable first.
- By hand: the probe above (screencast of the open at 0, 150 and 300 ms latency) shows no loader,
  saved data first, then the live screen.
- Regression plan: the apps items on opening (online open, offline open) state the new first
  paint.

# Web push notifications and several channels per installation

Builds on `2026-12-04-low-balance-notifications-design.md` (the "base spec").
Everything there stays unless this document changes it.

## Intent

Low balance warnings reach the Inbox and, on installations with a bot,
Telegram. The cloud (app.econumo.com, and test/beta) runs no bot, so its users
get the Inbox only, which they see only while the app is open. Web push puts a
warning on the phone's lock screen or the desktop's notification centre
without the app open. It is the channel the cloud is expected to use by
default.

At the same time the base spec's "one external channel per installation" rule
goes away (decided by the product owner 2026-12-06): an installation may offer
several channels and each user chooses which to use, one or several. Choosing
is connecting: a connected channel receives every warning; a user with Telegram
and push on two phones gets three copies of a warning, one per destination.

## Goals

- A `webpush` delivery provider: Web Push (RFC 8030) with message encryption
  (RFC 8291 over RFC 8188) and VAPID (RFC 8292), written on the Go standard
  library.
- Per-channel configuration: each channel has its own environment variables;
  any combination may be set. Web push is configured on the cloud instances
  (other operators may set it too).
- Web push is per device: each browser or installed app the user turns it on
  in is one destination. Settings shows "This device" and the user's other
  devices, each removable.
- On the cloud web push is the default channel: listed first among the
  external channels (right after the built-in Inbox, above Telegram), and
  offered once per device (see Prompt).
- A push always carries the full warning, App lock or not (decided
  2026-12-07 by the product owner, replacing the earlier "generic text under
  App lock" option after review showed it could not be made watertight on a
  shared browser). A device whose user signed out there stops receiving
  pushes.
- At most one logical send per (warning, destination) for every provider: a
  send that may have reached the provider is never repeated by Econumo. (A
  push service may itself redeliver one accepted message when a device's
  acknowledgement is lost, RFC 8030 section 6.2; that is outside Econumo.)

## Non-goals

- Silent/background pushes, badges via push, action buttons.
- Push in the desktop app (`cmd/desktop`, no push service in its WebView); the
  channel is never listed in desktop mode.
- Push on the Capacitor mobile app (not in use).
- Re-subscribing from the service worker on `pushsubscriptionchange` (the
  worker holds no credentials); the app repairs on its next start (Subscription
  health).
- Email or any other new channel.
- A per-channel on/off switch for a connected destination: disconnecting or
  removing is how a user stops a channel. The Inbox keeps its toggle.

## Anti-goals

- The server POSTing to an arbitrary client-supplied URL (SSRF).
- A push with financial details sent to a device after its user signed out
  there.
- A push shown outside the notification window because the push service held
  it while the device was offline.
- The VAPID private key, a subscription's `auth` secret or `p256dh` key, or an
  endpoint URL in logs, errors or API responses (the endpoint is a capability
  URL).
- One user able to silence another user's device.
- Breaking a server without push configured, or sign-out on a plain-http
  server: push code never runs where push is not offered.

## Approaches

Push crypto (decided by the product owner):

1. **Standard library (chosen).** `crypto/ecdh` (P-256), `crypto/hkdf`,
   `crypto/aes` + `crypto/cipher` (AES-128-GCM), `crypto/ecdsa` (ES256, raw
   64-byte `r||s` signature). About 250 lines, tested against the RFC 8291
   appendix A vector (intermediate HKDF values and the exact binary record)
   and a round trip through a test decryptor. Matches the stdlib-first rule.
2. `github.com/SherClockHolmes/webpush-go`: pulls a JWT library onto the
   security path, lightly maintained. Rejected.

Configuration (decided): one set of variables per channel, replacing the
unreleased `ECONUMO_NOTIFY_URL`.

"Default on the cloud" (decided): push is listed first and offered once per
device; it cannot turn itself on (the browser asks for permission only after a
tap).

Lock-screen text (decided by the product owner, 2026-12-07): every push
shows the full warning. Two earlier variants hid the text when App lock is
on, one in the service worker and one on the server with a per-device
`hideDetails` flag plus local re-enrollment; four review rounds kept finding
multi-tab, sign-in and old-build interleavings where details still showed,
because with the app closed only a client-side cleanup protocol stood
between a queued push and the screen. The owner accepted that risk: App lock
does not affect push, and the guarantee kept is the server-side one (a device
whose session is no longer live, or that was removed at sign-out, is not sent
to).

Ambiguous sends (my call after review): web push could retry a send whose
result is unknown, relying on the notification `tag` to dedupe, but WebKit
shows same-tag notifications separately on iOS (WebKit bug 258922), so a retry
can show twice on the main target device. Web push therefore keeps the base
spec's rule: a send that may have reached the push service is never retried.

## Configuration

- `ECONUMO_NOTIFY_TELEGRAM_TOKEN`: the bot token (`<digits>:<chars>`, the
  existing format check). Replaces `telegram://<token>@telegram`.
- `ECONUMO_NOTIFY_WEBPUSH_KEY`: the VAPID private key, base64url (no padding)
  of the 32-byte P-256 scalar (the format `web-push generate-vapid-keys`
  prints). Validated at boot as a P-256 private key (`ecdh.P256().NewPrivateKey`
  and the matching ECDSA key); the public key is derived from it. Requires
  `ECONUMO_URL` to be a credential-free `https://` origin (VAPID's `sub` claim
  is that URL; push needs a secure context); otherwise boot fails naming both
  variables. No error repeats a value.
- `ECONUMO_NOTIFY_URL` was never released. If it is set to a non-empty value (an empty one counts as unset), boot fails with
  "ECONUMO_NOTIFY_URL was replaced by ECONUMO_NOTIFY_TELEGRAM_TOKEN" (no value
  echoed). Edge installations that set it must be updated when this ships.
- Desktop mode (`config.ApplyDesktopMode`) clears the web push key.
- New CLI command `notify:webpush-key` prints a fresh private key and its
  public key (two labelled lines to stdout, nothing logged). Rotating the key
  invalidates every subscription; devices repair on their next start
  (Subscription health).
- `docs/full.env.example` documents both variables; `docs/telegram-setup.md`
  is updated; a short `docs/webpush-setup.md` covers generating a key and the
  https requirement. The CLAUDE.md configuration bullet is updated.

## Channels and delivery (generalised)

- The service holds the set of offered providers (Telegram when a token is
  set, web push when a key is set) instead of one `provider`.
- **Promotion** creates one delivery per destination the user holds of every
  offered provider. It lists only destination ids and providers
  (`DestinationRefs`), never decodes destination `data`, so one unreadable
  record cannot roll back an activation.
- **Dispatch**: one non-overlapping loop per configured sender plus one
  maintenance loop (claim expiry for every provider, outcome retries), all
  under the same worker lease and cancelled together on lease loss; the
  maintenance loop runs even with no sender configured. A sender whose
  instance is not known yet (Telegram before `getMe`) idles its own loop
  without blocking the others. `getMe`, the update cursor and polling stay
  Telegram-only. `multidest_test.go`'s mixed case changes to expect a delivery
  for Telegram and for each push device.
- The **send job** carries everything the sender needs, decoded from the exact
  claimed destination in the claim step: recipient (address, keys, sender
  instance), the notification id, the rendered texts, the
  warned account id and the delivery deadline. A destination whose `data`
  cannot be decoded fails only that delivery (`permanent`).
- **Outcome classes** (sender errors): `permanent`, `temporary` (with optional
  retry-after), `unknown`, `gone` (the address no longer exists: Telegram 403
  `blocked`, web push 404/410). For Telegram `gone` removes the destination
  (unchanged); for web push it marks the device `expired` (below). Either
  only while the delivery is still bound to that destination id.
- **A lost claim ends outcome processing** for every provider: no destination
  change, no status write (today `recordOutcome` logs `ErrClaimLost` and
  continues). Destination-side effects of an outcome (removal, `expired`,
  failure count) are written in the lease-fenced outcome transaction, so an
  outcome queued under an old lease generation and replayed later changes
  nothing on the destination; a known success may still be recorded on the
  delivery (base spec).
- An expired `sending` claim becomes `unknown` for every provider (unchanged).
- `singleDestinationProviders` stays `{telegram}`.
- The Inbox, the check, the window and the 24-hour delivery lifetime are
  unchanged and apply to every provider.

## Web push provider

### Sender instance

`SenderInstance()` is `"v1:" + base64url(sha256(public key))[:16]`, known from
boot. A destination stored under another instance (the key was rotated) is not
sent to (its deliveries are skipped) and is listed as needing repair.

### Destination

- `address`: the normalised endpoint URL (unique per provider, the existing
  index).
- `display_name`: a short device label the SPA derives from the user agent
  ("iPhone", "Mac · Safari", "Windows · Chrome"; at most 64 runes, plain
  text). Stored only here.
- `data` JSON: `{p256dh, auth, sessionId, failures, expired,
  inactiveSince}`: `p256dh` (65-byte uncompressed point) and `auth` (16 bytes)
  base64url; `sessionId` the access token row id of the session the device is
  bound to; `failures` consecutive `403` outcomes (reset on a sent one); `expired` true
  after a 404/410; `inactiveSince` when the device was first seen inactive
  (below), absent while active.
- Every change of keys, session or sender instance makes a NEW destination id
  (the old row is removed, its pending deliveries skipped), so an outcome of a
  send claimed under the old row can never touch the repaired device. Only
  `display_name`, `failures`, `expired` and `inactiveSince` change in place.
- At most 10 per user, counted after any `replaces` removal: adding an 11th
  device removes the user's least recently connected one (its pending
  deliveries skipped).

### Device state

A push device is `active`, or inactive for one of these reasons, each listed
in Settings and never sent to (its deliveries are skipped at claim):

- `signedOut`: its session is no longer a live session of the user (sign-out
  elsewhere, password change, expiry after 30 days unused).
- `expired`: the push service answered 404/410 (`data.expired`).
- `repair`: another sender instance (key rotated) or `failures >= 3`.
- A device of a provider the server no longer offers is inactive too (not
  sent to); the sweep starts its clock when it first sees that.

Signing in again on the device, or opening the app there, repairs it
automatically (Subscription health), so a password change elsewhere or a
refreshed subscription does not silently end push on a phone the user still
uses.

Liveness is checked in the claim step by reading the token row inside the
claim transaction. **That read is the cutoff**: a revocation that commits
after it does not stop that one send (seconds; the base spec's contract for
Telegram disconnect). Explicit sign-out also unsubscribes the browser first
(below), so nothing reaches the device after the user signs out there.

A sweep, independent of warning eligibility and provider configuration, runs
with each reconciliation: for every push destination it sets `inactiveSince`
the first time it sees it inactive (a token row already purged counts as
not live, observed now), clears it when the device is active again, and
deletes devices inactive for more than 90 days (re-checking the exact
destination inside the fenced deletion transaction). Devices of a provider no
longer configured are listed (removable) and follow the same rule.

`RevokeAllForUser` (reclaim, deactivate) still deletes every destination of
the user, push included (provider-independent, wired in the server and CLI as
today).

### Endpoint validation and transport (SSRF)

At registration an endpoint must parse as an absolute `https` URL with no
userinfo and no fragment, port absent or 443, and a host that equals or ends
on a DNS-label boundary in one of: `fcm.googleapis.com`,
`push.services.mozilla.com`, `push.apple.com`, `notify.windows.com`. Host is
lower-cased, a `:443` dropped; path and query are kept verbatim. Anything else
is a field error on `subscription`.

The push HTTP client: no redirects (a redirect is `permanent`), no proxy, a
checked dial that resolves the host and refuses non-public addresses (the
SimpleFIN transport's pattern, `internal/imports/simplefin/client.go`), TLS
verified for the original host, 15 s overall timeout, at most 4 KiB of a
response body read (only to drain). Errors returned to the caller are
classified sentinels carrying no URL, body or key.

### Request

- Encryption: per message a fresh ephemeral P-256 key pair and a random
  16-byte salt (never the VAPID key). One RFC 8188 record, record size 4096,
  keyid = the ephemeral public key (65 bytes), plaintext followed by the
  `0x02` last-record delimiter. Payload at most 3,000 bytes of JSON; a longer
  one drops `body`.
- `Content-Encoding: aes128gcm`, `Content-Type: application/octet-stream`.
- `Authorization: vapid t=<JWT>, k=<public key base64url>`. JWT header
  `{"typ":"JWT","alg":"ES256"}`, claims `{aud: <endpoint origin, serialized
  scheme://host>, exp: now+12h, sub: ECONUMO_URL}`. One token per audience is
  cached and reused until 1 h before its expiry (Apple asks senders not to
  refresh more often than hourly).
- `TTL`, computed immediately before the POST: floor of the seconds until the
  EARLIER of the recipient's window close today (`to` hour, their timezone)
  and the delivery deadline (`activatedAt + 24h`). Under 60 s left: no
  attempt; the delivery waits for the next window (or expires) like one
  outside the window. TTL bounds the push service's retention only; transit
  and OS presentation are outside it.
- `Urgency: high`. No `Topic` (nothing is retried, and it would expose the
  warning id to push services across devices).

### Response classes

"Sent" means accepted by the push service.

- `201` (RFC 8030), also `200`/`202` (vendor compatibility): sent. Any other
  `2xx`: `unknown`.
- `404`, `410`: `gone`.
- `429`, and `503` WITH a `Retry-After`: `temporary`, honouring it
  (delay-seconds or HTTP-date); a retry time past the delivery deadline
  expires the delivery. A `503` without `Retry-After` may come from a gateway
  that lost an accepted request: `unknown`.
- Failures known to precede transmission (DNS, refused connection, TLS
  handshake, the checked dial refusing an address): `temporary` (backoff 1 m,
  5 m, 15 m, then hourly).
- `408`, other `5xx`, a timeout or connection loss after the request was
  written: `unknown` (never retried; see Approaches).
- A redirect, `400`, `401`, `403`, `413` and any other `4xx`: `permanent`.
  Only `403` (the subscription refuses our key: a per-device problem)
  increments the device's `failures`; the others are faults of our request
  or key, logged at WARN with the status, and never push healthy devices
  into repair.

### Payload and the service worker

The payload (JSON, rendered at send time in the recipient's language):

```json
{"v":1,"tag":"<notification id>","title":"Low balance",
 "body":"Checking needs 40.00 EUR more to cover Electricity (120.00 EUR) on 12 Dec.",
 "url":"/account/<warned account id>","expires":1765555200}
```

The URL is the warned account's page (the route an Inbox row opens),
whatever the recipient's Inbox switch.

`web/sw/sw.js` gains, each with all work inside `event.waitUntil()`:

- `push`: parse the payload and `showNotification(title, {body, tag, icon,
  badge, data: {url}})`. A payload that is empty, unreadable, of an unknown
  version, or received after its `expires` (unix seconds: the earlier of the
  window close and the delivery deadline) shows worker-owned fallback text
  (English "Econumo" / "Open Econumo to see what's new." with url `/`),
  because iOS requires every push to show a notification.
- `message` `{type: "capabilities"}`: replies `{push: 1}`. The SPA enrolls
  only after this reply, so a worker from an older build never receives
  pushes it cannot show.
- `notificationclick`: close it; focus an open app window and navigate it to
  `data.url` (same origin only, else `/`), or open a new window there.

## API

The Telegram routes are unchanged. Web push has no verification step (the
browser's subscription is the proof), so it is a new channel kind, `device`,
with its own settings entry and routes; the pairing routes
(`start/confirm/cancel-channel-link`) refuse a device provider with
`notification.channel_unsupported`.

- `get-settings` channels: Inbox first, then `webpush` (when offered, or the
  user holds a push destination; never in desktop mode), then `telegram`.
  Entry: `{provider: "webpush", kind: "device", available, publicKey,
  devices: [{id, label, connectedAt, state}]}`. `available` and a non-empty
  `publicKey` only when the server offers push; stored devices are listed
  (removable) either way. `state`: `active`, `signedOut`, `expired`, `repair`.
  Each device also carries `thisSession` (bound to the session making this
  request), which Subscription health compares.
  Listing reads only id, label, connectedAt and the state inputs; a device
  whose `data` cannot be decoded is listed as `repair` and stays removable,
  and nothing about it fails the settings read (which `update-settings` also
  returns).
- `POST /api/v1/notification/add-channel-device`: `{provider: "webpush",
  publicKey, subscription: {endpoint, keys: {p256dh, auth}}, label,
  replaces?}`. Session token only, under the user row lock with
  the live session re-check (the `start-channel-link` rule). Validation
  errors (field errors) for a malformed endpoint (allowlist), `p256dh` that
  does not decode with `ecdh.P256().NewPublicKey`, `auth` not exactly 16
  bytes, a bad label. Otherwise it answers 200 with
  `{result, device?}`, where `result` is machine-readable:
  - `keyChanged`: `publicKey` differs from the server's current key; the SPA
    refetches settings and subscribes again. Nothing written.
  - `taken`: the endpoint belongs to ANOTHER user (no owner revealed); the SPA
    unsubscribes, subscribes afresh (a new endpoint) and retries once.
    Nothing written.
  - `replacedGone`: `replaces` is set, names no device of this user (it
    was removed), and this user holds no row for this endpoint (a row for
    it means an earlier attempt of this same enrollment committed, so the
    request proceeds); nothing written; the SPA forgets the device (automatic
    repair never re-creates a removed device).
  - `ok` with `device`: same endpoint already held by this user with the same
    keys, session and instance: updated in place (label; `failures`,
    `expired` and `inactiveSince` reset), same id; otherwise the old row of
    that endpoint (if any) and the `replaces` device are removed and a new one
    inserted (cap applied after the removals).
  Order inside the transaction (when it is not the in-place case): if this
  user already holds the endpoint (read under the user row lock), that row is
  deleted first; then the new row
  is inserted (`ON CONFLICT DO NOTHING RETURNING id`); only when it returned
  an id are `replaces` and a cap victim removed. Zero rows (another user's
  enrollment won the endpoint between the check and the insert) rolls the
  whole transaction back, the caller's own old row included, and answers
  `taken`. The add is idempotent by endpoint: sending the same subscription
  again answers `ok` with the device it created (in place when the session is
  the same, re-bound to the caller's session otherwise), so the SPA recovers
  a lost answer by sending the same subscription again with a new
  `Idempotency-Key`. The new or kept device id is still recorded as the
  request's idempotency resource (the existing mechanism).
- `POST /api/v1/notification/remove-channel-device`: `{provider, deviceId}`,
  scoped to the caller; an unknown id succeeds (idempotent). Any full-scope
  token (removal only reduces delivery, like `disconnect-channel`). Deletes by
  provider and id without decoding `data`.
- `disconnect-channel {provider: "webpush"}` removes all the user's push
  devices (device providers are handled without a linker, without decoding).
- Readonly users may call the two new routes (`ReadonlyAllowedPaths`).
  apiparity scenarios for each; goldens use fixed test endpoints and keys.

## SPA

### Settings page

```
Settings -> Profile -> Notifications

  Send notifications between   [09:00] and [22:00]

  What to notify about
    Low balance - an account can't cover an upcoming payment   [on]

  Channels
    Inbox                                                [on]
    Push notifications
      This device                                [Turn on]   (or "On" + [Turn off])
      Pixel · Chrome      connected 3 Dec               [Remove]
      Mac · Safari        signed out                    [Remove]
    Telegram   Connected - Dmitry   [Disconnect]
```

- Enrollment (Turn on, the prompt, silent re-enrollment) runs only when the
  channel is `available`, the page is a secure context, and the service
  worker registration is active with the Notification and Push APIs present.
  Removal (Turn off, Remove, a pending removal's retry) needs only a
  successful settings read for this session and a connection: it works
  while the operator has push turned off, so a listed device can always be
  removed.
- "Turn on": `Notification.requestPermission()` directly in the tap handler,
  then `pushManager.subscribe({userVisibleOnly: true, applicationServerKey:
  publicKey})`, then `add-channel-device`. Permission denied: the row explains how to allow
  notifications in the browser settings. "Turn off": record the device as
  turned off locally (the remembered device becomes a pending removal, so
  Subscription health never re-enrolls it), unsubscribe the browser, then
  `remove-channel-device`; health retries a pending removal until it lands.
- Unsupported: on iOS outside the Home Screen app, "Add Econumo to your Home
  Screen to get notifications on this iPhone" (detection from
  `lib/platform.ts` / the install prompt); elsewhere "This browser can't show
  notifications". Other devices stay listed and removable.
- This device in a state other than `active` shows "Turn on again"
  (Subscription health usually fixes it before the user sees it).
- Copy stays channel-neutral outside the channel's own row.
- Writes are disabled offline (`useOnline`).

### App lock

App lock does not affect push (decided 2026-12-07): notifications show the
full warning on the lock screen. A user who wants nothing there turns push
off for that device.

### Sign-out and switching users

The server stops sending to a device once its bound session is no longer live
(checked before every send): a sign-out, a forced 401 for a revoked session, a
password change elsewhere, a reclaim. On top of that:

- Explicit sign-out: before the existing flow, and bounded to a few seconds,
  `remove-channel-device` for the remembered device with the outgoing token,
  unsubscribe the browser if its endpoint hash matches the remembered or
  pending enrollment (local, works offline), close this app's displayed
  notifications, and forget the device. Then the existing logout flow,
  unchanged. Once the token is gone, a second local-only pass unsubscribes
  the browser again if its hash matches this user's remembered or pending
  enrollment and forgets that state (it catches an enrollment from another
  tab that finished during the sign-out; that enrollment also sees the token
  change and unsubscribes what it created).
- Forced 401 logout: the interceptor clears the token only when the 401
  answered the CURRENT token (a late 401 for an earlier session changes
  nothing). Nothing push-specific runs; the device is kept and shows
  "signed out"; signing in again repairs it (rule 3).
- Another user signing in on the same browser: nothing push-specific runs.
  The previous user's device is no longer sent to once their session ends;
  if it is still live (no sign-out), their warnings can still reach this
  browser (accepted, see Accepted edge cases). The new user's own enrollment
  gets `taken` for the previous subscription and subscribes afresh.

### Scope

Push runs only when the API backend is the page's own origin (not a custom
backend chosen in the SPA), so one browser subscription is never offered to
two servers. Push state (remembered and pending enrollments, pending removal)
is keyed by the PAGE origin and user; the offered flag is one per browser
profile (see Prompt). Turn on, turn off and
Subscription health each run under one Web Lock (`econumo-push`), taken once
per operation. Every push request carries the token it was decided under and
is refused at the request boundary when that is no longer the stored token or
the API host is no longer the page's origin; after every await an operation
stops if the token changed, and a subscription it created meanwhile is
unsubscribed by that operation. Before every `add-channel-device` the SPA
stores a pending enrollment `{opId, endpointHash?, replaces?, startedAt}`;
an enrollment publishes its result only while the stored pending still
carries its `opId` (a sign-out or Turn off that forgot it wins: the
enrollment then unsubscribes what it created). Subscription health finishes
a pending enrollment first by sending the same live subscription again
(with the key that subscription was made with), only while the live
subscription's hash equals the pending hash and the pending is under one
hour old; otherwise the pending is dropped and its subscription
unsubscribed. Turn off first finishes a pending enrollment the same way, so
it removes the device that enrollment created; the settings row offers Turn
off only when no enrollment is pending.

### Subscription health (after sign-in/app start, and on opening Settings)

Runs with a FRESH `get-settings` response (not the persisted cache); the
steps that enroll also need push available (as above). Order: a pending
removal is retried
first (whatever the permission or availability; that device is never
re-enrolled or adopted), then a pending enrollment is replayed or dropped,
then the rules below. Silent re-enrollment (rule 3) also needs permission
`granted` and the worker's positive capabilities reply. The device remembers, in
localStorage keyed by page origin and user, `{deviceId, endpointHash}` after a
successful add (`endpointHash` a local SHA-256 of the endpoint, never sent).

1. No remembered device: nothing; an explicit opt-in is required.
2. Remembered device not listed: it was removed (another device, the cap, the
   sweep, a reclaim). Forget it; unsubscribe the browser only if its endpoint
   hash equals the remembered one.
3. Remembered device listed and not `active`, or not `thisSession`, or the
   browser subscription's key differs from `publicKey`, or the browser has no
   subscription, or its endpoint hash differs from the remembered one:
   unsubscribe the browser's
   subscription (if any) and subscribe afresh (a resubscription with the same
   options would return the same, possibly broken, subscription), then
   `add-channel-device` with `replaces: <remembered id>`. `replacedGone`
   means it was removed meanwhile: forget it and unsubscribe; only a manual
   Turn on enrolls again.

## Prompt ("default on the cloud")

The SPA offers push once per browser profile/installation: when push is
available (as above) and loaded settings list the `webpush` channel as
`available`, the worker answered the capabilities check, permission is `default`, this device is not turned on,
and the device has not been offered before (localStorage key, not per user),
it shows a card "Get warnings on this device" with [Turn on] and [Not now]:

- at the top of the Inbox's Low balance section when it has at least one
  warning;
- at the top of the Notifications settings page.

The first time the card is displayed the device is marked offered: it may stay
visible until the user leaves that page, then never returns (the settings row
remains).

## Accepted edge cases (from review)

Accepted by the builder (Codex plan rounds 5-6), because each ends in a
server row that is not delivered to (its subscription was unsubscribed, so
the next send gets 410 and marks it, or its session is dead), listed with its
state (it can read active until a send fails), removable, and swept 90 days
after it is first seen inactive; none delivers a notification to a device
whose user signed out or turned push off:
- a key rotation between a lost replacement answer and its replay leaves the
  committed replacement listed until it ages out;
- Turn off when the pending enrollment is over an hour old or its
  subscription is gone removes the remembered device but can leave a
  committed replacement listed; likewise an original add delayed in the
  network past a Turn off that removed its retry;
- a replay of the same subscription after a 410 or 403 confirms it in place
  as active; the next send marks it again;
- a Turn on in another tab that finishes during a sign-out can leave a
  remembered device for that user; its session ends with the sign-out, and
  the second local pass unsubscribes the browser.

- A first Turn on whose answer was lost, and whose device was removed from
  another device within the hour before this device replayed it, comes back
  (the replay cannot tell it from a new opt-in); the user removes it again.
- A push already in flight at a sign-out or a Turn off (claimed by the
  server before the session ended, or already received by the service
  worker) can still be delivered and shown afterwards; neither the server
  nor the page can recall it.
- Shared browser: while user A's session is still live (A did not sign out,
  e.g. B signed in over it or A's sign-out could not reach the server), A's
  warnings can reach and show on that browser, whoever is signed in. Accepted
  by the product owner (2026-12-07).
- A detailed notification left on screen across a user switch opens its
  account URL; the new user gets the app's not-found page for it.
- A `403` caused by our own VAPID token marks every device for repair; repair
  is a harmless resubscription, and the state makes the fault visible.
- An expired push shows the generic fallback, possibly outside the window.
- A warning promoted while a device is being re-enrolled may miss that
  device's copy; the warning stays in the Inbox.

## Analytics

Reuse `appNotificationChannelConnected` / `appNotificationChannelDisconnected`
with `provider: "webpush"` (turn on; turn off or remove). New key
`appNotificationPushPromptDismissed` ([Not now]).

## Data

No schema change: `notification_destinations` already holds provider,
address, sender instance, display name and a `data` JSON column, and
deliveries are keyed per destination. Provider constant `webpush`. New
queries: destination refs by user, device listing without decoding, in-place
update of the mutable fields, the inactive sweep.

Accepted residual risk: PostgreSQL runs on the simple query protocol (the
PgBouncer constraint), so a credential-bearing statement that fails could be
logged with its values by the database server. Those statements are designed
not to fail (decisions under the user row lock, `ON CONFLICT DO NOTHING`),
repository errors returned upward carry no values, and the database log
belongs to the operator, who already holds the same values in the database
and the VAPID key.

## Rules the repo requires

- Regression plan: new items for push turn on/off, other-device removal,
  sign-out stops pushes, a
  password change elsewhere and signing in again resumes them, iOS Home
  Screen requirement, a cold iOS Home Screen receipt and tap opening the
  account, prompt shown once, multi-channel copies, key rotation repair;
  Telegram items updated for the new variable.
- i18n: new keys in all 11 catalogues (settings rows and states, prompt, push
  title in `notifications`).
- Offline: new controls read `useOnline`.
- Env vars documented; CLAUDE.md updated.
- Logging: no endpoint, subscription key, VAPID private key, payload or label
  in logs or errors, and no endpoint, subscription key or payload in API
  responses (the device label goes only to its owner in the device list; the
  VAPID public key is public). A push outcome WARN carries the destination
  id, the outcome class and, for an HTTP answer, its status.
  Tests use sentinel endpoint/keys and assert they never appear there.
  Database server logs are outside this guarantee (see Data).

## Left to the builder

- The exact UA-to-label mapping.
- Where in SPA start-up the health check runs (after auth, idle).
- Icon/badge assets for `showNotification` (reuse the PWA icons).

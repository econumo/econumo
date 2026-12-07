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
- On the cloud web push is the default channel: listed first, and offered once
  per device (see Prompt).
- A push on a device with App lock on shows a generic text; otherwise the full
  warning (decided 2026-12-06, option C). Details never show on a device
  signed in as someone else.
- Delivery stays at most once per destination for every provider.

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
- A push with financial details shown on a device after its user signed out
  there, or while another user is signed in there.
- Warning details on the lock screen of a device with App lock on.
- A push shown outside the notification window because the push service held
  it while the device was offline.
- The VAPID private key, a subscription's `auth` secret or `p256dh` key, or an
  endpoint URL in logs, errors or API responses (the endpoint is a capability
  URL).
- One user able to silence another user's device.
- Breaking a server without push configured: the channel is not listed.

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

Ambiguous sends (my call after review): web push could retry a send whose
result is unknown, relying on `Topic` and the notification `tag` to dedupe,
but WebKit shows same-tag notifications separately on iOS (WebKit bug 258922),
so a retry can show twice on the main target device. Web push therefore keeps
the base spec's rule: a send that may have reached the push service is never
retried.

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
- `ECONUMO_NOTIFY_URL` was never released. If it is set, boot fails with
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
- **Dispatch**: one non-overlapping loop per configured sender, all under the
  same worker lease and cancelled together on lease loss. A loop whose sender
  instance is not known yet (Telegram before `getMe`) idles without blocking
  the others; claim expiry and outcome retries run per provider. `getMe`, the
  update cursor and polling stay Telegram-only.
- The **send job** carries everything the sender needs, decoded from the exact
  claimed destination in the claim step: recipient (address, keys, sender
  instance), the notification id, the recipient's language-rendered texts, the
  warned account id and the delivery deadline. A destination whose `data`
  cannot be decoded fails only that delivery (`permanent`).
- **Outcome classes** (sender errors): `permanent`, `temporary` (with optional
  retry-after), `unknown`, `gone` (the destination no longer exists: Telegram
  403 `blocked`, web push 404/410). `gone` fails the delivery and removes the
  destination only while the delivery is still bound to it.
- **A lost claim ends outcome processing** (no destination removal, no status
  write) for every provider; today `recordOutcome` logs `ErrClaimLost` and
  continues.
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
- `data` JSON: `{p256dh, auth, sessionId, failures}`: `p256dh` (65-byte
  uncompressed point) and `auth` (16 bytes) base64url; `sessionId` the access
  token row id of the session the device is bound to; `failures` the count of
  consecutive `permanent` outcomes (reset on a sent one).
- At most 10 per user: adding an 11th NEW device removes the user's least
  recently connected one (its pending deliveries skipped).

### Bound to a session

A push destination is bound to the session that turned it on (or last
repaired it). It is sent to only while that session is a live session of the
user: the claim step reads the token row (plain read, inside the claim
transaction). Contract, as for Telegram disconnect: no send STARTS after the
claim step saw the session revoked or expired; a send claimed just before a
revocation commits may still complete. The device side closes that gap for
privacy: sign-out removes the device's worker binding first (below), so a late
push shows the generic text.

A destination whose session is no longer live is **paused**: not sent to
(deliveries skipped at claim), listed as "Signed out" with Remove. Signing in
again on that device repairs it automatically (Subscription health), so a
password change elsewhere or session expiry does not silently end push on a
phone the user still uses. A sweep, independent of warning eligibility and
provider configuration, deletes push destinations paused for more than 90
days (re-checking the exact destination and session in the fenced deletion
transaction), and destinations of a provider no longer configured are kept
(they stay removable) until the same 90-day rule.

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
  one drops `body` first (the generic texts always fit).
- `Content-Encoding: aes128gcm`, `Content-Type: application/octet-stream`.
- `Authorization: vapid t=<JWT>, k=<public key base64url>`. JWT header
  `{"typ":"JWT","alg":"ES256"}`, claims `{aud: <endpoint origin, serialized
  scheme://host>, exp: now+12h, sub: ECONUMO_URL}`. One token per audience is
  cached and reused until 1 h before its expiry (Apple asks senders not to
  refresh more often than hourly).
- `TTL`: floor of the seconds until the EARLIER of the recipient's window
  close today (`to` hour, their timezone) and the delivery deadline
  (`activatedAt + 24h`). Under 60 s left: the attempt is not made; the
  delivery waits for the next window (or expires) like one outside the window.
  TTL bounds the push service's retention; transit and OS presentation are
  outside it.
- `Urgency: high`. `Topic`: unpadded base64url of the notification id's 16
  bytes (22 chars).

### Response classes

"Sent" means accepted by the push service.

- `201` (RFC 8030), also `200`/`202` (vendor compatibility): sent.
- `404`, `410`: `gone`.
- `429`, `503`: `temporary`, honouring `Retry-After` (delay-seconds or
  HTTP-date) when it falls inside the delivery lifetime.
- Failures known to precede transmission (DNS, refused connection, TLS
  handshake, the checked dial refusing an address): `temporary` (backoff 1 m,
  5 m, 15 m, then hourly).
- `408`, other `5xx`, a timeout or connection loss after the request was
  written: `unknown` (never retried; see Approaches).
- A redirect, `400`, `401`, `403`, `413` and any other `4xx`: `permanent`.
  After 3 consecutive `permanent` outcomes the device is listed as needing
  repair (`failures >= 3`); the next sent one resets it.

### Payload and the service worker

The payload (JSON, rendered at send time in the recipient's language):

```json
{"v":1,"tag":"<notification id>","device":"<destination id>",
 "title":"Low balance","body":"Checking needs 40.00 EUR more to cover Electricity (120.00 EUR) on 12 Dec.",
 "genericTitle":"Econumo","genericBody":"An account can't cover an upcoming payment.",
 "url":"/accounts/<warned account id>"}
```

The URL is the warned account's page (the same place an Inbox row opens),
whatever the recipient's Inbox switch.

`web/sw/sw.js` gains, each with all work inside `event.waitUntil()`:

- `push`: parse the payload; read the worker binding (below); show the full
  `title`/`body` only when the binding exists, its `deviceId` equals the
  payload's `device`, and its `hideDetails` is false; otherwise the generic
  texts. A payload that is empty, unreadable or of an unknown version shows
  worker-owned fallback text (English "Econumo" / "Open Econumo to see what's
  new."), because iOS requires every push to show a notification.
  `showNotification(title, {body, tag, icon, badge, data: {url}})`.
- `notificationclick`: close it; focus an open app window and navigate it to
  `data.url` (same origin only, else `/`), or open a new window there.
- `activate` keeps the binding's cache (`econumo-push-binding`) out of the
  cache sweep.

### Worker binding (option C and shared devices)

App lock lives in localStorage, which a worker cannot read. The page keeps one
Cache Storage entry `econumo-push-binding`: `{deviceId, hideDetails}`.

- It is written (`hideDetails` from the App lock state of the signed-in user
  read at that moment) when this device's push is turned on or repaired, and
  rewritten whenever App lock is set, changed or removed. After each write the
  page re-reads the App lock state; if it changed meanwhile it writes again
  (check-write-recheck, so concurrent tabs converge on the restrictive state).
- Enabling App lock awaits the write of `hideDetails: true` before reporting
  success.
- It is DELETED, awaited, before anything else on: sign-out, a forced 401
  logout (`web/src/api/client.ts`), turning push off on this device, and
  when the health check finds this device is not the user's.
- Missing or unreadable entry = generic text (fail closed).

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
  (removable) either way. `state` is `active`, `signedOut` (session not
  live), `repair` (another sender instance, or `failures >= 3`).
- `POST /api/v1/notification/add-channel-device`: `{provider: "webpush",
  publicKey, subscription: {endpoint, keys: {p256dh, auth}}, label,
  replaces?}`. Session token only, under the user row lock with the live
  session re-check (the `start-channel-link` rule). Validates: `publicKey`
  equals the server's current key (else `notification.push_key_changed`, the
  SPA refetches settings and subscribes again); the endpoint (above);
  `p256dh` decodes with `ecdh.P256().NewPublicKey`; `auth` decodes to exactly
  16 bytes; the label. Then, in one transaction:
  - same endpoint held by ANOTHER user: refused with
    `notification.push_device_taken` (no owner revealed); the SPA unsubscribes,
    subscribes afresh (a new endpoint) and retries once;
  - same endpoint held by this user: updated in place (keys, label, session,
    sender instance, `failures` reset), keeping its id, `connectedAt` and
    pending deliveries; an identical repeat returns the same entry
    (idempotent);
  - otherwise inserted (cap applies);
  - `replaces` (a device id of this user, other than the result): removed,
    its pending deliveries skipped.
  Inserts use `ON CONFLICT DO NOTHING` and the decisions above are taken
  under the user row lock, so no unique-violation error carries the endpoint
  or keys into a database log. Returns the device entry.
- `POST /api/v1/notification/remove-channel-device`: `{provider, deviceId}`,
  scoped to the caller; an unknown id succeeds (idempotent). Any full-scope
  token (removal only reduces delivery, like `disconnect-channel`).
- `disconnect-channel {provider: "webpush"}` removes all the user's push
  devices (device providers are handled without a linker).
- Readonly users may call both new routes (`ReadonlyAllowedPaths`). apiparity
  scenarios for both; goldens use fixed test endpoints and keys.

## Settings page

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

- "Turn on" (only with an active service worker registration and the
  Notification and Push APIs present): `Notification.requestPermission()`
  directly in the tap handler, then `pushManager.subscribe({userVisibleOnly:
  true, applicationServerKey: publicKey})`, then `add-channel-device`, then the
  worker binding. Permission denied: the row explains how to allow
  notifications in the browser settings. "Turn off": delete the binding,
  `remove-channel-device`, unsubscribe the browser.
- Unsupported: on iOS outside the Home Screen app, "Add Econumo to your Home
  Screen to get notifications on this iPhone" (detection from
  `lib/platform.ts` / the install prompt); elsewhere "This browser can't show
  notifications". Other devices stay listed and removable.
- A device in `repair` that is this device shows "Turn on again".
- Copy stays channel-neutral outside the channel's own row.
- Writes are disabled offline (`useOnline`).

## Prompt ("default on the cloud")

The SPA offers push once per browser profile/installation: when the server
offers it, this device supports it, permission is `default`, this device is
not turned on, and the device has not been offered before (localStorage key,
not per user), it shows a card "Get warnings on this device" with [Turn on]
and [Not now]:

- at the top of the Inbox's Low balance section when it has at least one
  warning;
- at the top of the Notifications settings page.

Either button, or turning push on from Settings, marks the device as offered;
the card never returns (the settings row remains).

## Subscription health (on app start after auth, and on opening Settings)

The device remembers, in localStorage per user, `{deviceId, endpointHash}`
after a successful add (`endpointHash` is a local SHA-256 of the endpoint,
never sent). With push offered and permission `granted`:

1. No remembered device: nothing (an explicit opt-in is required). If the
   browser holds a subscription, leave it (another user of this browser may
   own it).
2. Remembered device not in the server's list: it was removed (from another
   device, the cap, the 90-day sweep or a reclaim). Forget it, delete the
   binding, unsubscribe the browser. No re-add.
3. Remembered device listed, and any of: its `state` is not `active`; the
   browser subscription's key differs from `publicKey`; the browser's
   endpoint hash differs from the remembered one; the browser has no
   subscription: subscribe (afresh when the key differs or none exists) and
   `add-channel-device` with `replaces: <remembered id>` when the endpoint
   changed; rewrite the binding. This rebinds the device to the current
   session after a sign-in again (`signedOut` -> `active`).
4. Otherwise: rewrite the binding if missing (it is cheap and fail-closed).

Explicit sign-out: delete the binding, `remove-channel-device` for the
remembered device (best effort), forget it, unsubscribe the browser, then the
existing sign-out. A forced 401 logout deletes the binding but keeps the
remembered device, so signing in again repairs it (rule 3).

## Analytics

Reuse the existing `appNotificationChannelConnected` /
`appNotificationChannelDisconnected` events with `provider: "webpush"` (turn
on / turn off or remove). New key `appNotificationPushPromptDismissed`
([Not now]).

## Data

No schema change: `notification_destinations` already holds provider,
address, sender instance, display name and a `data` JSON column, and
deliveries are keyed per destination. Provider constant `webpush`. New
queries: destination refs by user, in-place destination update, the paused
sweep.

## Rules the repo requires

- Regression plan: new items for push turn on/off, other-device removal, App
  lock generic text, another user signed in on the device, sign-out stops
  pushes, sign-in again resumes them, iOS Home Screen requirement, prompt
  once, multi-channel copies, key rotation repair; Telegram items updated for
  the new variable.
- i18n: new keys in all 11 catalogues (settings rows and states, prompt,
  errors `push_key_changed` / `push_device_taken`, push title/body/generic
  texts in `notifications`).
- Offline: new controls read `useOnline`.
- Env vars documented; CLAUDE.md updated.
- Logging: no endpoint, key, payload or label; outcomes log destination id and
  outcome class only. Tests use sentinel endpoint/keys and assert they never
  appear in logs or errors.

## Left to the builder

- The exact UA-to-label mapping.
- Where in SPA start-up the health check runs (after auth, idle).
- Icon/badge assets for `showNotification` (reuse the PWA icons).

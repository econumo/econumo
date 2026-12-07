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
  (RFC 8291) and VAPID (RFC 8292), written on the Go standard library.
- Per-channel configuration: each channel has its own environment variables;
  any combination may be set. Web push is configured only on the cloud
  instances (operators of other servers may set it too, nothing stops them).
- Web push is per device: each browser/installed app the user turns it on in
  is one destination. Settings shows "This device" and the user's other
  devices, each removable.
- On the cloud web push is the default channel: listed first, and a device
  that has not turned it on is offered it once (see Prompt).
- A push on a device with App lock on shows a generic text; otherwise the full
  warning (decided 2026-12-06, option C).
- Delivery stays at most once per destination for Telegram; web push may retry
  a send whose result is unknown, because the device replaces a notification
  carrying the same tag.

## Non-goals

- Silent/background pushes, badges via push, action buttons on the
  notification.
- Push in the desktop app (`cmd/desktop`); its WebView has no push service.
  The channel is not listed in desktop mode.
- Push on the Capacitor mobile app (not in use).
- Re-subscribing from the service worker on `pushsubscriptionchange` (the
  worker holds no credentials); the app heals the subscription on its next
  start instead (see Subscription health).
- Email or any other new channel.
- A per-channel on/off switch for a connected destination: disconnecting is
  how a user stops a channel. (The Inbox keeps its toggle.)

## Anti-goals

- The server POSTing to an arbitrary client-supplied URL (SSRF): endpoints are
  restricted to known push services over https.
- A push reaching a device after its user signed out there.
- Warning details on the lock screen of a device with App lock on.
- A push shown at night because the push service held it while the device was
  offline.
- The VAPID private key, a subscription's auth secret or p256dh key, or an
  endpoint URL in logs, errors or API responses (the endpoint is a capability
  URL).
- Breaking a server without push configured: the channel simply is not listed.

## Approaches

Push crypto (decided by the product owner):

1. **Standard library (chosen).** `crypto/ecdh` (P-256 ECDH), `crypto/hkdf`,
   `crypto/aes` + `crypto/cipher` (AES-128-GCM), `crypto/ecdsa` (ES256 for the
   VAPID JWT, signature in the raw 64-byte `r||s` form). About 250 lines,
   tested against the RFC 8291 appendix A example and a round trip through a
   decryptor written in the test. Matches the repo's stdlib-first rule.
2. `github.com/SherClockHolmes/webpush-go`: quicker, but pulls a JWT library
   onto the security path and is lightly maintained. Rejected.

Configuration (decided): one set of variables per channel, replacing the
unreleased `ECONUMO_NOTIFY_URL`, rather than a list of URLs in one variable.

"Default on the cloud" (decided): push is listed first and offered once per
device; it cannot turn itself on because the browser asks for permission only
after a user gesture.

## Configuration

- `ECONUMO_NOTIFY_TELEGRAM_TOKEN`: the bot token (`<digits>:<chars>`, the
  existing format check). Replaces `telegram://<token>@telegram`.
- `ECONUMO_NOTIFY_WEBPUSH_KEY`: the VAPID private key, base64url (no padding)
  of the 32-byte P-256 scalar, the format `web-push generate-vapid-keys`
  prints. The public key is derived from it. Requires `ECONUMO_URL` to be an
  `https://` origin (VAPID's `sub` claim is that URL, and push needs a secure
  context); otherwise boot fails with a message naming both variables. A
  malformed key fails boot; no error repeats the value.
- `ECONUMO_NOTIFY_URL` was never released. If it is set, boot fails with
  "ECONUMO_NOTIFY_URL was replaced by ECONUMO_NOTIFY_TELEGRAM_TOKEN" (no value
  echoed). Edge installations that set it (production does not use Telegram;
  check the homelab instance) must be updated when this ships.
- Desktop mode (`config.ApplyDesktopMode`) clears the web push key.
- New CLI command `notify:webpush-key` prints a fresh private key and its
  public key (two labelled lines, nothing logged). Rotating the key invalidates
  every subscription; the app re-subscribes on its next start (see
  Subscription health).
- `docs/full.env.example` documents both variables; `docs/telegram-setup.md`
  is updated; a short `docs/webpush-setup.md` covers generating a key and the
  https requirement.

## Channels and delivery (generalised)

- The service holds a set of offered providers (Telegram when a token is set,
  web push when a key is set) instead of one `provider`.
- Promotion creates one delivery per destination the user holds of EVERY
  offered provider (the base spec's `createDeliveries` loops providers).
  Destinations of providers no longer offered get no delivery.
- The dispatcher runs one pass per sender each tick (each with its own
  `SenderInstance` and `DueDeliveries(provider)` batch). A slow or failing
  provider never blocks another: each pass stops on its own errors.
- `singleDestinationProviders` stays `{telegram}`; web push keeps one
  destination per endpoint and at most 10 per user (enabling an 11th removes
  the user's least recently connected one).
- Outcome classes become per-provider. The sender returns classified errors:
  `permanent`, `temporary` (with optional retry-after), `unknown`, `gone` (the
  destination no longer exists: Telegram 403 `blocked`, web push 404/410).
  `gone` removes that destination (only if the delivery is still bound to it)
  and fails the delivery. For web push the transport never reports `unknown`:
  timeouts, connection loss after writing and 5xx are `temporary` (see Retry
  safety).
- The Inbox, the check, the window and the 24-hour delivery lifetime are
  unchanged and apply to every provider.

## Web push provider

### Sender instance

`SenderInstance()` is `"v1:" + base64url(sha256(public key))[:16]`, known
from boot. A destination stored under another instance (the key was rotated)
is not sent to and is shown as needing re-enabling; the app re-subscribes it
automatically when it can (Subscription health).

### Destination

- `address`: the endpoint URL (unique per provider, the existing unique
  index).
- `data` JSON: `{p256dh, auth, sessionId, label}` where `p256dh` (65-byte
  uncompressed point) and `auth` (16 bytes) are base64url, `sessionId` is the
  access token row id of the session that subscribed, `label` is a short
  device name the SPA derives from the user agent ("iPhone", "Mac · Safari",
  "Windows · Chrome"; at most 64 runes, plain text).
- `display_name` holds the label too (so the existing column keeps meaning
  "what the user sees").

### Bound to a session

A push destination belongs to the session that turned it on. It is sent to
only while that session is a live session of the user (checked in the claim
transaction with the existing `PresenterIsLiveSession`). So signing out on a
device, a password change that revokes other sessions, a reclaim, a
deactivation or 30 days without opening the app (session expiry) all stop
pushes to it. The reconciler deletes push destinations whose session is gone
(skipping their pending deliveries), so the device list stays honest.
Sign-out in the SPA also unsubscribes the browser's subscription.

### Endpoint allowlist (SSRF)

An endpoint is accepted only if it parses as an absolute `https` URL with no
userinfo, the default port, and a host equal to or a subdomain of one of:
`fcm.googleapis.com`, `push.services.mozilla.com`, `push.apple.com`,
`notify.windows.com`. Anything else is a field error on `subscription`. The
HTTP client does not follow redirects, has a 15 s overall timeout, reads at
most 4 KiB of a response body (only to drain it), and is the only code that
sees the private key.

### Request

- One record, `Content-Encoding: aes128gcm` (RFC 8188 header with a random
  16-byte salt, record size 4096, the server's ephemeral public key as keyid),
  plaintext padded with the `0x02` delimiter. Payload at most 3,000 bytes of
  JSON before encryption (well under the 4,096-byte limit); a longer message
  drops its body detail first (never the generic texts).
- `Authorization: vapid t=<JWT>, k=<public key base64url>`. JWT header
  `{"typ":"JWT","alg":"ES256"}`, claims `{aud: <endpoint scheme+host>, exp:
  now+12h, sub: ECONUMO_URL}`. JWTs may be cached per audience until 1 h
  before expiry.
- `TTL`: seconds until the recipient's notification window closes today
  (`[from, to)` in their timezone), at least 60, at most 24 h. A device offline
  past the window never shows the warning at night; the Inbox still has it.
- `Urgency: high`. `Topic`: the notification id in base64url without dashes
  (32 chars max, as RFC 8030 allows), so a queued message is replaced, not
  duplicated, by a retry.

### Response classes

- `201`/`200`/`202`: sent.
- `404`, `410`: `gone` (the subscription expired or was revoked).
- `413`: `permanent`.
- `429`: `temporary` with `Retry-After` when given.
- `400`, `401`, `403`: `permanent` (403 usually means the subscription was made
  with another key; the instance check normally prevents that).
- `5xx`, timeout, connection loss, DNS/TLS failure: `temporary` (backoff 1 m,
  5 m, 15 m, then hourly, within the 24 h lifetime).

### Retry safety

Telegram cannot tell a duplicate apart, so its ambiguous sends are never
retried (base spec). A web push retry carries the same `Topic` (the push
service replaces a message it still holds) and the payload's `tag` is the
notification id (the device replaces a notification still shown). The
remaining duplicate case, a retry after the user already closed the first
notification, is accepted.

### Payload and the service worker

The payload (JSON, rendered at send time in the recipient's language):

```json
{"v":1,"tag":"<notification id>","title":"Low balance","body":"Checking needs 40.00 EUR more to cover Electricity (120.00 EUR) on 12 Dec.",
 "genericTitle":"Econumo","genericBody":"An account can't cover an upcoming payment.","url":"/inbox"}
```

`web/sw/sw.js` gains:

- `push`: parse the payload (ignore anything without `v:1`); read the device's
  "hide details" flag (below); `showNotification(title or genericTitle, {body,
  tag, icon, badge, data: {url}})`. A payload the worker cannot read shows the
  generic text (a push must show a notification on iOS).
- `notificationclick`: close it, focus an open app window and navigate it to
  `url` (same origin only, else `/inbox`), or open a new window there.

**Hide details** (option C): App lock is per device and lives in
localStorage, which a worker cannot read. Whenever the lock is set, changed,
removed, or the user signs in or out, the page mirrors one boolean
`{hideDetails}` into Cache Storage (`econumo-push-prefs`, one entry), which
the worker reads. Missing entry = hide details (fail closed). The SPA writes
`hideDetails: false` only after it has confirmed this device has no App lock
for the signed-in user.

## API

The Telegram routes are unchanged. Web push has no verification step (the
browser's subscription is the proof), so it is a new channel kind, `device`,
with two routes. Both require a session token and, under the user row lock,
re-check that it is a live session (the same rule as `start-channel-link`).

- `get-settings` channels: Inbox first, then `webpush` (when offered or the
  user holds a push destination), then `telegram`. Entry:
  `{provider: "webpush", kind: "device", available, publicKey,
  devices: [{id, label, connectedAt, endpointHash, reconnectNeeded}]}`.
  `publicKey` is the VAPID public key (base64url) the browser subscribes with;
  `endpointHash` is `base64url(sha256(endpoint))[:22]`, so the SPA can find
  "this device" from its own subscription without the server echoing
  endpoints. `reconnectNeeded` = stored under another sender instance or bound
  to a session that is no longer live (until the reconciler removes it).
- `POST /api/v1/notification/add-channel-device`: `{provider: "webpush",
  subscription: {endpoint, keys: {p256dh, auth}}, label}`. Validates the
  endpoint (allowlist), the key lengths and the label; stores or replaces the
  destination for that endpoint (another user's destination with the same
  endpoint is removed, its pending deliveries skipped), bound to the calling
  session. Returns the device entry.
- `POST /api/v1/notification/remove-channel-device`: `{provider, deviceId}`,
  scoped to the caller; removing an unknown id succeeds (idempotent).
- `disconnect-channel {provider: "webpush"}` removes all the user's push
  destinations.
- Readonly users may call both (added to `ReadonlyAllowedPaths`). apiparity
  scenarios for both; endpoint hashes in goldens come from fixed test
  endpoints.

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
      Mac · Safari        connected 1 Dec               [Remove]
    Telegram   Connected - Dmitry   [Disconnect]
```

- "Turn on": `Notification.requestPermission()` (from the tap), then
  `pushManager.subscribe({userVisibleOnly: true, applicationServerKey:
  publicKey})`, then `add-channel-device`. Permission denied: the row explains
  how to allow notifications in the browser settings. "Turn off": unsubscribe
  the browser, then `remove-channel-device`.
- Unsupported device: no `PushManager` (including iOS Safari outside the Home
  Screen app): the "This device" line says "Add Econumo to your Home Screen to
  get notifications on this iPhone" on iOS (detection from `lib/platform.ts` /
  the install prompt), else "This browser can't show notifications". Other
  devices are still listed and removable.
- A device entry with `reconnectNeeded` shows "Turn on again".
- Copy stays channel-neutral outside the channel's own row.
- Writes are disabled offline (`useOnline`).

## Prompt ("default on the cloud")

When the server offers web push, this device supports it, permission is not
`denied`, this device is not subscribed, and the prompt was not dismissed on
this device (localStorage, per user), the SPA shows one card: "Get warnings on
this device" with [Turn on] and [Not now]:

- at the top of the Inbox's Low balance section when it has at least one
  warning;
- at the top of the Notifications settings page (always, under the same
  conditions).

[Not now] hides it on this device for good (the settings row remains).

## Subscription health (on app start and on opening Settings)

With push offered and permission `granted`:

- The browser has a subscription whose key differs from `publicKey` (key
  rotated): unsubscribe, subscribe again, `add-channel-device`.
- The browser has a subscription, the server lists a device with its
  `endpointHash` and `reconnectNeeded`: `add-channel-device` again (rebinds to
  the current session and instance).
- The browser has a subscription the server does not list, and the device
  remembers (localStorage, per user) that it was turned on with this same
  endpoint hash: it was removed from another device or the session ended;
  unsubscribe locally and forget, do not re-add.
- The browser's endpoint changed from the remembered hash (the push service
  rotated it): `add-channel-device` with the new one; the old destination
  fails `gone` on its next send and is removed.

## Analytics

New `METRICS` keys fired at success: `appNotificationPushEnabled`,
`appNotificationPushDisabled`, `appNotificationPushDeviceRemoved`,
`appNotificationPushPromptDismissed`.

## Data

No schema change: `notification_destinations` already holds a provider,
address, sender instance, display name and a `data` JSON column, and
deliveries are keyed per destination. Provider constant `webpush`.

## Rules the repo requires

- Regression plan: new items for push turn on/off, other device removal, App
  lock generic text, sign-out stops pushes, iOS Home Screen requirement,
  prompt, multi-channel copies; update the Telegram items for the new variable.
- i18n: new keys in all 11 catalogues (settings rows, prompt, push title/body
  and generic texts in the `notifications` namespace).
- Offline: the new controls read `useOnline`.
- Env vars documented; CLAUDE.md configuration bullet updated.
- Logging: no endpoint, key or payload; push outcomes log destination id and
  status class only.

## Left to the builder

- The exact UA-to-label mapping.
- Where in the SPA start-up the health check runs (after auth, idle).
- Icon/badge assets for `showNotification` (reuse the PWA icons).

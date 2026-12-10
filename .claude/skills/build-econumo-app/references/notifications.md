# App notifications

Derived from the Econumo repository: `docs/apps.md` ("Notifications"),
`internal/notification/api/app.go` and `routes.go` (handlers, rate charging, `messageCode`),
`internal/model/notification_dto.go` (`SendAppNotificationRequest.Validate`,
`ClearAppNotificationRequest`), `internal/model/app.go` (`ValidAppPath`),
`internal/web/middleware/{appaccess.go,auth.go}` (the scope exception), and the spec section
"App notification rules" of `docs/superpowers/specs/2026-11-29-embedded-apps-design.md`.
Checked on 2026-12-09. If this disagrees with `docs/apps.md` in the Econumo version you target,
the doc wins.

## When an app may notify

- The manifest has `"notifications": true`. The approval screen then adds "It will be able to
  send you notifications." Turning it on or off in a later manifest asks every user again (it is
  part of the permission snapshot, like `access`).
- The user approved the app with that permission. Consent belongs to the user and the app, not
  to a connection: a token minted before the user approved may send once they have.
- Either a `read` or a `write` token works. A session or personal token answers 401.

Notices show in the Inbox's Apps section, as a dot on the app's launcher, and in the user's
external channels (Telegram, web push), always attributed to the app.

## Send

```
POST {issuer}/api/v1/notification/send-app-notification
Authorization: Bearer <access_token>
Content-Type: application/json

{"id": "goal-7", "text": "Holiday fund reached its goal", "path": "/goals/7", "expiresAt": "2026-12-20 09:00:00"}
```

## Clear

```
POST {issuer}/api/v1/notification/clear-app-notification
Authorization: Bearer <access_token>
Content-Type: application/json

{"id": "goal-7"}
```

## The answer

Every accepted request answers exactly `{"success": true, "message": "", "data": {}}`, whether
the notice was stored, updated, kept dismissed, dropped by the user's settings or had no
destination. The user's settings are never disclosed and there is no delivery receipt. An
`Idempotency-Key` header is ignored: the `id` is the key.

## Fields

| Field | Rules |
|---|---|
| `id` | required; your own key: 1 to 200 characters, compared exactly, never trimmed. Refused if it holds a control or format character (tab, bidi override, zero-width character, U+0000), U+2028 or U+2029, U+FFFD, or one of the blank fillers U+115F, U+1160, U+3164, U+FFA0, U+2800 |
| `text` | required; plain text, at most 200 characters, never rendered as markup. Same refused characters as `id` except the zero-width joiner U+200D (emoji sequences need it). A text made only of spaces, joiners, variation selectors (U+FE00 to U+FE0F) and fillers is refused as empty |
| `path` | optional; a path in your app, opened in the frame (`/apps/<id>?p=<path>`) when the user taps the notice. The manifest path rules (at most 200 bytes, one leading `/`, no backslash, no `..` segment, no control, format or separator character), no filler, and the whole path, query and fragment included, must percent-decode to a string with none of those characters. Omit the field (or send `null`) for no path; `""` is refused |
| `expiresAt` | optional; UTC, exactly `YYYY-MM-DD HH:MM:SS` (no fraction, zone or surrounding space), in the future and at most 30 days ahead. Default: 7 days from now |

## Refusals

- A refused field: HTTP 400, `"message": "Form validation error"`, the field in `errors`
  (`errors.id`, `errors.text`, `errors.path`, `errors.expiresAt`).
- A live token of an app whose install is not approved with the notifications permission (the
  manifest does not ask, or the user has not approved since it does): HTTP 400, `errors` empty,
  a translated message, and the stable
  `"messageCode": "authserver.app_notifications_not_approved"`. Match on `messageCode`, never on
  the message. Data access keeps working; stop sending until the user approves again (they will
  be asked when they next open the app after a manifest change).
- A token that is no longer live (app uninstalled or revoked, changed manifest, password reset,
  deactivation, apps off on the server): the frozen 401. Sign in again with `authorize()`.
- Over the limit: 429.

## What a send does

- **A new id** is stored and shown at once. When the user already has 20 active notices from
  your app, the oldest is dropped.
- **A repeat of an active id** replaces its text, path and expiry (a missing `path` removes the
  stored one, a missing `expiresAt` resets it to 7 days). Nothing is delivered again. A copy not
  yet delivered carries the latest text and path and obeys the latest expiry.
- **A repeat of a dismissed id** changes nothing: it stays dismissed until it expires, you clear
  it, or the user turns both of your app's switches off (which removes everything your app sent
  them). After that the id is new again.
- **Clear** removes the notice under the id, dismissed or not; an unknown id succeeds too. It
  does not recall a message already handed to Telegram or a push service. The id is then free.
  A late retry of a clear can remove a newer notice you sent under the same id meanwhile: use a
  new id when that matters.

Practical id scheme: one id per real-world thing the notice is about (`goal-7`,
`dinner-2026-12-20`), so a repeat updates it and a clear withdraws it when the thing is done or
seen inside the app. Clear the notice when the user has acted on it in your app: that also puts
out the launcher dot.

## Delivery

- The user has two switches per app in its settings popup in Econumo: **Send notifications** and
  **Show a dot on the icon**, both on after every approval. With Send off your notices stay out
  of the Inbox and are not sent externally, but still light the dot. With the dot off there is no
  dot. With both off nothing you send is stored.
- The dot shows while the user has an active notice from you and a live connection of your app.
- Each notice goes to each of the user's connected destinations at most once, only within the
  user's notification hours, never later than 24 hours after it was first sent, nor after its
  expiry. A notice sent while Send was off is never delivered externally later.
- The external message starts with Econumo's line "App: <your app's name>", then your text, then
  a link that opens your app in Econumo at `path`. Econumo sends no markup, but Telegram may make
  a URL in your text clickable.
- Uninstalling, revoking the app, a change of the notifications permission, a password reset and
  deactivation remove your notices for that user.

## Limits

Per user and app, across all of the app's connections, in a one-minute sliding window: 20 sends
and 120 clears. Every request that reaches the route with a live app token counts, refused and
malformed ones included (a request refused with 401 is not counted). Over the limit: 429. The
connection's request limit (`ECONUMO_RATE_LIMIT_APP`) applies as well.

A browser-only app can notify only while the user has it open. To notify about something that
happens while the app is closed (a due date, a reminder), the app needs a server that keeps the
user's tokens (refreshing them before the 90-day idle expiry) and sends from there.

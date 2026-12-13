# The Econumo embedded app contract (version 1)

Derived from the Econumo repository: `docs/apps.md` (the developer guide), the reference client
`docs/apps/econumo-app.js` (copied unchanged to this skill's `assets/`),
`docs/superpowers/specs/2026-11-29-embedded-apps-design.md` (Frontend rules, Hardening rules),
`internal/model/app.go` (`ParseAppManifest`, `ValidAppPath`, limits),
`internal/authserver/manifest_fetch.go` (manifest and logo fetch), `internal/authserver/token.go`
and `usecase.go` (token endpoint, lifetimes), `internal/authserver/oauthhttp/handler.go`,
`internal/web/middleware/{auth.go,middleware.go,appaccess.go}` (scope gate, CORS),
`internal/web/httpx/{envelope.go,errors.go}` (response envelope), and
`web/src/features/apps/{protocol.ts,frameController.ts,AppFrameHost.tsx}` (the shell's side).
Checked on 2026-12-09. If this disagrees with `docs/apps.md` in the Econumo version you target,
the doc wins.

Notifications are in `notifications.md`; the route list is in `allowed-routes.md`.

## Contents

1. Prerequisites on the Econumo side
2. Where the app lives
3. The manifest
4. The frame
5. Messages
6. The handshake
7. Where messages come from
8. Identity
9. Tokens
10. Calling the API
11. Launcher text
12. Econumo's settings popup
13. What Econumo records
14. Limits
15. Browser limits

## 1. Prerequisites on the Econumo side

- Apps exist only while the instance's OAuth server is on: `ECONUMO_URL` must be an `https://`
  origin with no path (plain `http://` only on `localhost`, `127.0.0.1` or `[::1]`). That origin
  is the **issuer** the app talks to.
- Embedded apps are off by default: the operator sets `ECONUMO_APPS=true`. While it is off,
  apps are hidden from every user and inert on the server (not listed, opened, refreshed or
  admitted, no CORS answer); nothing is deleted. (`docs/full.env.example`,
  `internal/config/config.go`.)
- Econumo offers apps only in a tab opened at the issuer's origin. A tab opened under another
  address (a LAN IP, say) shows nothing about apps.
- Official ("global") apps are registered by the operator:
  `econumo app:register "<name>" --app-url <origin>` (add `--confidential` for a client secret,
  printed once). Every user sees them and approves before first use. The operator's address is
  trusted, so a private or loopback address works. `econumo app:update <id> --refresh` refetches
  the manifest now; `--app-url <origin>` moves the app; `--no-app-url` makes it a plain OAuth
  client again. `econumo app:preinstall <id> [--notifications]` approves an official app for
  every user (no approval screen; notifications only with the flag); the app's first
  `authorize()` simply succeeds. A change of the manifest's access, origin or notifications
  ends that until the operator runs the command again, so do not rely on it across such a
  change.
- Users install by address (Settings > Apps > Install a custom app) only while `ECONUMO_APPS_USER_INSTALL` is on: the
  address must be `https://` and resolve to a public address; at most 50 installed apps per user.
  The user approves while installing.

## 2. Where the app lives

- The app's **origin** is the address the manifest was fetched from. It is not a manifest
  field. It is https, or http only on a loopback host.
- An app on Econumo's own origin is refused. A different port is a different origin.
- Econumo's server fetches the manifest and the logo. For an address a user installs, the fetch
  goes through an SSRF guard: https only, public addresses only, at most 3 redirects and only on
  the same origin, 10-second limit, no proxy. So a user-installed app must be on the public
  internet with a valid certificate. Only an operator-registered app may live on a private or
  loopback address.
- The browser must reach the app at the same origin the server fetched (the frame's `src` is
  `<origin><path>`).
- Every in-app path the app can report (see `route`) must load the app's page when requested
  directly: Econumo opens the frame at `<origin><path>` on reload and on deep links. A static
  host needs a fallback to the app's HTML for unknown extensionless paths.
- Recommended: `Content-Security-Policy: frame-ancestors <Econumo origin>` on every page of a
  single-instance app, so no other page can frame it. The app needs no CORS headers and no other
  frame headers for Econumo to frame it or for its calls to Econumo to work.

## 3. The manifest

Serve JSON at `<origin>/.well-known/econumo.json`. Econumo fetches it with
`Accept: application/json` and needs status exactly `200` (its `Content-Type` is not checked;
send `application/json` anyway). The logo, too, must answer `200`.

```json
{
  "version": 1,
  "name": "Savings goals",
  "description": "Goals tracked against your accounts.",
  "access": "read",
  "page": "/",
  "logo": "/logo.svg",
  "icon": "savings",
  "website": "https://goals.example.com/about"
}
```

| Field | Required | Rules |
|---|---|---|
| `version` | yes | `1`; anything else is refused |
| `name` | yes | at most 60 characters after control and format characters are removed; must not end up empty |
| `names` | no | translations of `name`, keyed by language: `de en es fr it nl pl pt ru uk zh`; other keys are dropped; each at most 60 characters |
| `description` | no | at most 200 characters |
| `descriptions` | no | translations of `description`, same keys and limit |
| `access` | yes | `"read"` or `"write"`; anything else is refused (see `allowed-routes.md`) |
| `page` | yes | path of the app's page |
| `logo` | no | path of a PNG or SVG on the app's origin, at most 64 KB |
| `icon` | no | a name from Econumo's icon catalogue (lowercase, digits, `_`; for example `savings`, `calendar_month`, `restaurant`, `kitchen`, `shopping_cart`, `extension`), shown when there is no logo; an unknown name is dropped silently |
| `website` | no | an `https://` URL (plain `http://` only on loopback), no user info, at most 2048 bytes |
| `notifications` | no | `true` asks for the permission to send notifications; see `notifications.md` |
| `issuers` | no | the Econumo origins the app works with: 1 to 10 canonical origins (`https://`, plain `http://` only on loopback; no path, wildcard, user info, query or default port; no duplicates), at most 200 bytes each; absent = any Econumo |

- `issuers` makes every Econumo whose own origin is not listed refuse the app cleanly: preview,
  install, approval and `issue-app-code` answer 400 with `messageCode`
  `authserver.app_not_for_server`, and the operator's CLI refuses it too. An instance dropped by
  a refreshed manifest keeps the app listed, but it cannot be opened or approved there; its
  tokens get the frozen 401, the token endpoint refuses its codes and refreshes, its
  notifications are held, and a manifest that lists the instance again restores everything.
  List origins canonically (lower case, no default port, no trailing slash); `init.issuer` is
  already in that form and can be pasted as is.
  It is NOT a security boundary (anyone can copy the manifest; a page can frame the app and
  forge `init`): the enforcement stays `trustedIssuers`, the same issuer check on the app's
  server, and `frame-ancestors`.

- The document is at most 64 KB. Unknown fields are ignored (forward compatible). Control and
  format characters (bidi overrides, zero-width characters) are removed from names and
  descriptions.
- **Path rules** (for `page`, `logo`, and every path in a `route` message): starts
  with `/`, does not start with `//`, at most 200 bytes, no backslash, no control or format
  character and no line or paragraph separator, no `..` segment, also checked after
  percent-decoding the part before `?` or `#` once and twice. A query string is allowed.
- **Logo**: Econumo downloads it with the manifest and keeps its own copy; it never loads
  anything from your server to draw its sidebar. An SVG must be served with
  `Content-Type: image/svg+xml`; a PNG with `Content-Type: image/png` AND start with the PNG
  signature. Anything else (or over 64 KB) is ignored and the `icon` is shown. A manifest that
  drops `logo` clears the stored one; a logo that merely failed to download keeps the old copy.
  The logo is shown in an `<img>`, so an SVG's scripts never run; keep it a plain, square image.
- **Refresh**: the manifest is refetched about once a day, on "Check for updates" (user apps)
  and on `app:update --refresh`. A failed or invalid fetch keeps the previous copy. A change of
  name, description, logo, icon, website or `page` applies silently. A change of the
  **permission snapshot** (origin, `access`, `notifications`) revokes the user's approval, its
  codes and every token issued under it at once; the user sees the approval screen the next
  time they open the app.

## 4. The frame

- The app opens at `/apps/<id>` in Econumo. `<id>` is the app's client id (the same value as
  `init.clientId`).
- The frame's address is your origin plus a path: the path the app last reported with `route`
  (Econumo keeps it in its own URL as `?p=<path>`, so links, reload and Back work), otherwise
  the manifest's `page`.
- The frame is sandboxed exactly like this:

  ```html
  <iframe sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-downloads"
          referrerpolicy="no-referrer">
  ```

  Scripts, forms, downloads and your origin's storage work. The app cannot navigate the top
  window: a `target="_top"` link fails. Use the `navigate` message for Econumo destinations
  and `target="_blank"` for anything else (the new tab stays sandboxed). No permission-policy
  features (camera, clipboard writes and the like) are delegated.
- Inside the frame your cookies are third-party cookies, which browsers increasingly block or
  partition. Do not depend on them.
- The app must say `ready` within 10 seconds of the frame being created, or the shell replaces
  it with an error and a Try again button. The same 10 seconds start again on every later
  `load` of the frame (your document navigated or reloaded).
- The frame is torn down, and a code in flight dropped, on sign-out, a sign-in change in another
  tab, the app lock, navigating away from the app, a change of the approval, or a change of the
  app's origin or `page` path. It survives changes of `?p=` and Econumo's settings popup
  opening and closing over it.
- Econumo draws its own header above the frame (logo, name, a gear that opens Econumo's
  settings popup for the app, see section 12). The
  app sets no title, size or focus; those messages do not exist.

## 5. Messages

Every message is an object `{"econumo": 1, "type": ..., ...}` sent with `postMessage`. The shell
posts only to the app's origin and acts only on messages from the frame's own window with that
origin. A message with an unknown type, a missing field or a bad value is ignored without a
reply. `title`, `resize` and `focus` do not exist.

From the shell to the app:

| Type | Fields | When |
|---|---|---|
| `init` | `issuer`, `clientId`, `userId`, `path`, `language`, `theme` (`"light"` or `"dark"`), `timezone` (IANA name) | after every `ready` |
| `theme` | `theme` | the user switched theme |
| `language` | `language` | the user switched language |
| `route` | `path` | the user moved through Econumo's history (Back/Forward) or opened a link to the app with another path. A `route` the app sent is not echoed back. |
| `code` | `codeChallenge`, `code` | answer to `authorize`; `codeChallenge` echoes the request |
| `code` | `codeChallenge`, `error: "not_approved"` | the user has not approved (or must approve again); the shell then removes the frame and shows its approval screen |

Other refusals (rate limit, a network error) get no `code` reply at all: the app's attempt times
out.

From the app to the shell:

| Type | Fields | Effect |
|---|---|---|
| `ready` | none | the shell sends `init`. May be posted to `"*"`: it carries nothing. |
| `authorize` | `codeChallenge`: base64url (no padding) SHA-256 of a PKCE verifier, exactly 43 characters of `A-Z a-z 0-9 - _` | the shell asks the server for a code and answers with `code` |
| `route` | `path`, optional `replace` (boolean) | Econumo records the app's path in its URL as `?p=`; a new history entry, or a replacement with `replace: true`. The path follows the path rules. |
| `navigate` | `to` | Econumo goes to exactly one of `/`, `/budget`, `/plan`, `/reports`, `/inbox`, `/account/<uuid>` (no query, no fragment, no trailing slash). Anything else is ignored. |
| `launcher` | `text` | the text under the app's sidebar entry, in this tab only, until it reloads. Control and format characters are removed and the text cut to 40 characters; text longer than 1000 characters is ignored; empty text shows none. |

## 6. The handshake

```
App document                       Econumo shell                     Econumo server
  window "load"
  ready  ───────────────────────►  (posted to "*")
         ◄─────────────────────── init {issuer, clientId, userId, …}
  authorize {codeChallenge} ─────►
                                   issue-app-code (user's session) ─►
                                   ◄──────────────────────────────── code
         ◄─────────────────────── code {codeChallenge, code}
  POST {issuer}/oauth/token  ─────────────────────────────────────────►
         ◄──────────────────────────────────────────────────────────── access_token, refresh_token
  GET {issuer}/api/v1/user/get-user-data  (Bearer access_token) ──────►
```

The shell counts handshake **generations**. A new one starts on a repeated `ready` (a new
document in the same frame) and on every `load` of the frame except the first one when it comes
before any `ready` and with no code request in flight (the normal first page load). Starting a
generation drops any code request in flight and discards its answer. Within a generation at most
one code request is in flight (an `authorize` meanwhile is ignored), each challenge is answered
once, and a duplicate `ready` re-sends `init` without minting a code.

Because a script normally runs before its frame's `load` fires, an app that sends `ready` and
`authorize` at script start loses its first answer. The reference client
(`assets/econumo-app.js`) therefore:

1. sends `ready` only after its window's `load` event (at once when `document.readyState` is
   already `complete`);
2. re-sends `ready` once if no `init` arrived within 2 seconds;
3. sends `authorize` only after it received `init`;
4. retries `authorize` once, with a NEW verifier and challenge, if no `code` arrived within
   5 seconds, and keeps the first attempt open (the shell ignores the retry while the first
   request is still in flight, so the first attempt's code may be the answer);
5. accepts a `code` whose `codeChallenge` is one of this call's two attempts and resolves with
   that attempt's verifier; any other code, and any code after the call settled, is discarded.

A client of your own that sends `ready` before its `load` must send at least one further message
within 10 seconds after the `load`.

Reference client API (types in `assets/econumo-app.d.ts`):

- `connectEconumoFrame({ trustedIssuers, shellOrigin?, fetch? })` returns `frame`.
- `frame.init`: resolves with the `init` fields. Rejects with `not_in_econumo` at once when the
  page is not in a frame, and after 10 seconds without an acceptable `init`; show "Open this app
  inside Econumo" then.
- `frame.authorize({ timeoutMs? })`: resolves with `{issuer, clientId, code, verifier,
  redirectUri}`. Rejects with `not_approved` (the shell shows its approval screen), `timeout`,
  `pkce_unavailable` (no `crypto.subtle`: the page is not a secure context, for example Econumo
  framing the app over plain http on a non-loopback host), or `init`'s error. Concurrent calls
  share one promise; calling again later is safe; each request that reaches the server costs one
  code from the rate limit.
- `frame.route(path, { replace })`, `frame.navigate(to)`, `frame.launcher(text)`: post the
  messages above.
- `frame.setLauncherText(tokens, text)`: see section 11.
- `frame.on('route' | 'theme' | 'language', fn)`: returns an unsubscribe function.
- `exchangeCode(auth, { clientSecret?, fetch? })` and `refreshTokens(tokens, { clientId,
  clientSecret?, fetch? })`: section 9. Both return the token answer plus `issuer`, and reject
  with the OAuth `error` code (or `http_<status>`) as the message and `error_description` as
  `err.description`.
- `isCanonicalIssuer(issuer)`.

## 7. Where messages come from

Any page can put your app in a frame and post an `init` to it. The reference client accepts
messages only from `window.parent`, only shaped `{econumo: 1, type}`, and pins the shell's origin
from the first acceptable `init`:

- the `issuer` must be a canonical origin (https, or http on loopback; no path, user info, query
  or default port), and one of `trustedIssuers` when you pass a list. Pass
  `trustedIssuers: ["<your Econumo origin>"]` for one instance, or `trustedIssuers: "any"` for an
  app that really serves many instances. Leaving it out accepts any canonical issuer and logs a
  console warning;
- the `init` must come from the issuer's own origin, or from the one extra origin passed as
  `shellOrigin` (for development setups that frame the app from elsewhere, such as Econumo's own
  frontend dev server).

Every later message must come from `window.parent` with that origin, and the client posts only
to it.

A page can forge `init`, so a server-backed app must treat `issuer` as untrusted input: accept
only a canonical https origin on its allowlist or tenant table, refuse redirects and private
addresses when it calls the issuer, and tie issuer, client id, verifier and the returned code to
one authorization attempt. An app serving many instances keys users by `(issuer, user id)`,
never by user id alone.

## 8. Identity

The code is the only proof of who the user is. `init.userId` is a hint for showing something
early; anyone framing the app can put any value there. After the exchange, call
`GET {issuer}/api/v1/user/get-user-data` with the access token and use `data.user.id` from the
answer (with `data.user.name`), keyed together with the issuer. The answer also carries the
user's email and options: keep only what the app needs.

## 9. Tokens

Exchange the code at the issuer's token endpoint:

```
POST {issuer}/oauth/token
Content-Type: application/x-www-form-urlencoded

grant_type=authorization_code&code=…&redirect_uri=<your origin>&client_id=<init.clientId>&code_verifier=…
```

- `redirect_uri` is your app's origin exactly (`https://goals.example.com`, no trailing slash,
  no path). `client_id` is `init.clientId` (it differs per Econumo instance). Do not send
  `resource`.
- Send it from your own page or your own server, never with Econumo's session or cookies (the
  reference client uses `credentials: "omit"`, `redirect: "error"` and no `Authorization`
  header). A user-installed app, and an operator app registered without `--confidential`, is a
  public client: no secret. A confidential app adds `client_secret` (form field or HTTP Basic)
  and must therefore exchange on its server, where the secret stays.
- Fields are read from the form body only, never the query string. `/oauth/token` answers
  `Access-Control-Allow-Origin: *`, so a browser page can call it directly.
- Success (200, `Cache-Control: no-store`):
  `{"access_token", "token_type": "Bearer", "expires_in": 3600, "refresh_token", "scope"}`,
  where `scope` is the approved access, `read` or `write`.
- Errors are RFC 6749 JSON `{"error": "...", "error_description": "..."}`, not Econumo's
  envelope: `invalid_grant` (400: code unknown, used, expired, for another client, wrong
  `redirect_uri` or verifier, approval no longer current, refresh token dead, apps turned off
  on the server),
  `invalid_request` (400: a missing field such as `code`, `redirect_uri`, `code_verifier`,
  `refresh_token`; or 404 `not available` while the OAuth server is off), `invalid_client`
  (401: missing or unknown `client_id`, wrong secret), `unsupported_grant_type` (400),
  `invalid_target` (400: a `resource` Econumo does not know).
- A code lives 2 minutes and works once; a failed exchange burns it. Get a new one with
  `authorize()`.
- Access tokens last 1 hour. Refresh with
  `grant_type=refresh_token&refresh_token=…&client_id=…` (plus the secret for a confidential
  app). The refresh token rotates: keep the new one. Sending an old one again revokes the whole
  connection (only the most recent one, replayed within 60 seconds, is merely refused). So:
  never run two refreshes with the same refresh token (single-flight), and after a refresh that
  failed for an unknown reason (a network error), do not retry it: sign in again with
  `authorize()`.
- A connection unused for 90 days expires.
- Each code exchange is its own connection: every sign-in, so every time the app is opened (in a
  browser-only app), adds one. A user keeps at most 10 per app; the least recently used one
  beyond that is revoked. Connected apps shows an embedded app as one card whatever the number.
  Prefer refreshing over a new `authorize()` while the document lives.
- Keep tokens in memory, or on your server keyed by your own session. Never put tokens, the
  code or the verifier in the frame's URL, `localStorage`, `sessionStorage` or cookies, and never
  log them.
- Store tokens keyed by the issuer that issued them and send them only to that issuer. Another
  instance may frame the app later, and the issuer in its `init` is not the one your stored
  tokens belong to. `exchangeCode` and `refreshTokens` return `issuer` with the tokens, and
  `refreshTokens` refreshes at the issuer the tokens carry.
- **The 401 rule.** An API call answers 401 when the access token expired, when the route is
  not allowed for this token (`allowed-routes.md`), when the `Origin` is wrong, or when the user
  uninstalled the app, revoked it under Connected apps, reset their password, was deactivated,
  must approve a changed manifest, or the operator turned apps off. Handle it once: refresh (or,
  if that fails, `authorize()` again) and retry the call one time. A second 401 is final for
  that call: report it, do not loop. `authorize()` gets a code only while the app is approved;
  otherwise it rejects with `not_approved` and the shell shows the approval screen.

## 10. Calling the API

- Base: `{issuer}/api/v1/<module>/<action>-<subject>`, kebab-case, verb first, lists end in
  `-list`. `GET` for reads, `POST` with a JSON body for every write, deletes included. Request
  and response bodies: the instance's OpenAPI document at `{issuer}/api/doc.json` (public).
- Headers: `Authorization: Bearer <access_token>`; `Content-Type: application/json` on `POST`;
  `X-Timezone: <init.timezone>` for day-boundary math (an app token never changes the user's
  stored timezone). Cross-origin requests may carry only `Content-Type`, `Authorization`,
  `X-Timezone` and `Idempotency-Key` beyond the CORS-safelisted headers (`Accept-Language` is
  safelisted and picks the language of error messages); any other custom header fails the
  preflight. Responses expose `Retry-After` and the request id header.
- CORS: `/api/v1/` answers the origin of every embeddable app while the OAuth server is on.
  Installing or uninstalling in Econumo applies at once; an app registered or changed with the
  CLI may wait up to a minute.
- An app token sent with an `Origin` header other than the app's origin is refused with the
  401. Calls from your server send no `Origin` and are fine.
- An app token's `Idempotency-Key` is ignored: Econumo's replay guard covers only its own
  sessions and full personal tokens. A write retried after a network error may be applied
  twice, so the app must dedupe its own retries: read before you repeat one.
- Writes from an app are ordinary writes: they show on the user's other devices and are refused
  with 402 for a read-only (trial over) account.
- Envelope (frozen):
  - 200: `{"success": true, "message": "", "data": <payload>}`. Lists are usually
    `data.items`.
  - 400 validation: `{"success": false, "message": "Form validation error", "code": 400,
    "errors": {"<field>": ["<message>"]}}`; a refusal with no field has its own `message` and
    `"errors": {}`. Only the routes that add it carry a stable `messageCode` (the two
    notification routes do; `set-app-launcher` does not). Never match translated messages.
  - 401: `{"success": false, "message": "Invalid access token", "code": 0, "errors": {}}`
    (`"Access token not found"` when the header is missing or malformed).
  - 402: the account is read-only. 403: `errors` is an empty array `[]`.
  - 429: `"Too many attempts. Try again later."`, with `Retry-After` (seconds) on the
    per-connection limit.
  - 500: `{"success": false, "message", "code": 0, "exceptionType"}`, no `errors`.
- Wire formats: datetimes `"YYYY-MM-DD HH:MM:SS"` with no zone; money amounts are decimal
  strings (`"2450.1"`); ids are UUID strings; flags such as `isArchived` are `0`/`1`.

## 11. Launcher text

Text under the app's sidebar entry, at most 40 characters of plain text:

- `POST {issuer}/api/v1/apps/set-app-launcher` with `{"text": "3 due"}` and the app's own
  token (read or write): stored for this user and app and shown on every device. Control and
  format characters are removed; text over 40 characters is refused with a validation error
  (`errors.text`). Empty text clears it. Refused (400, no `messageCode`) when the app's install
  is not approved. Rate limited to 120 per user and app per rate-limit window, and counted
  against the connection's request limit.
- The `launcher` message: this tab only, gone on reload.
- Stored text reaches an already open tab on the shell's next list refresh (up to a minute) or
  on reload; send the `launcher` message as well to change the current tab at once.
  `frame.setLauncherText(tokens, text)` does both, and sends nothing (rejecting with
  `issuer_mismatch`) when the instance framing the app now is not the tokens' issuer.
- Time-based text ("Dinner tonight") is the app's job to refresh; a server-backed app can push
  it from its server with its stored token.

## 12. Econumo's settings popup

- Apps have no settings surface; a manifest's `settings` key is ignored like any unknown field.
- Econumo's own settings for an app are a popup, opened from the gear in its header above the
  frame (`?settings=1`, the frame stays as it is underneath) and from Settings > Apps: the
  app's name, "Official" or its address, description, access in words, and for an app with the
  notifications permission the user's two notification switches (saved with Save).
  Uninstall and, for a user-installed app, Check for updates are in the app's row menu in
  Settings > Apps. The app cannot read or change any of it.
- Put the app's own preferences in its page (a route of its own, reported with `route`).

## 13. What Econumo records

Every request made with the app's token is logged for the user (Settings > Profile > Security > Activity):
time, app name, action ("Transaction: added"), outcome (done, refused
or failed) and the id of the thing changed where known. Refused requests are recorded too; reads
are summarized per kind and day. No bodies, amounts or names. `set-app-launcher` and the token
exchange are not recorded. Entries are kept 90 days. Design consequence: do not poll, and do not
probe routes you are not allowed; users see it.

## 14. Limits

| What | Limit |
|---|---|
| Manifest | 64 KB; fetch 10 s; 3 same-origin redirects |
| Logo | PNG or SVG, 64 KB |
| Name / description | 60 / 200 characters |
| Paths | 200 bytes |
| Launcher text | 40 characters (`launcher` messages over 1000 characters are ignored) |
| `ready` after the frame is created or reloaded | 10 s |
| Codes (each `authorize` that reaches the server) | 120 per user per rate-limit window |
| `set-app-launcher` | 120 per user and app per window |
| `send-app-notification` / `clear-app-notification` | 20 / 120 per user and app per minute |
| Active notifications | 20 per user and app; the oldest is dropped |
| Preview, install, update by address | 20 per user per window |
| Installed apps | 50 per user |
| Connections (sign-ins) per user and app | 10; the least recently used is revoked |
| Requests per connection | `ECONUMO_RATE_LIMIT_APP` per minute (300 by default, operator may change or turn off) |

The rate-limit window is `ECONUMO_RATE_LIMIT_WINDOW`, 15 minutes by default. Over a limit the
API answers 429. The per-connection limit counts every request made with that connection's
tokens in one minute, refused ones and `set-app-launcher` included; it survives token refreshes,
and each code exchange starts a new connection with its own allowance.

## 15. Browser limits

Chromium's Local Network Access checks can block a page served from a public address from
calling an Econumo instance on a private or loopback address: the token exchange and API calls
fail with a permission error and the user is not asked (the frame has no delegated
permission). An app on a public address works with instances on public addresses. For an
instance on a LAN, on a VPN or on localhost, serve the app from the same kind of network.

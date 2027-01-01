# Building an embedded app

An embedded app is a web app on its own origin that Econumo shows inside its own window: an
entry in the sidebar opens the app's page in a frame. The entry stands among the user's
accounts: a new app goes to the group "Apps" at the end, and the user can move it to any folder and any
place, so do not describe a fixed place in your app's texts. Econumo's own settings
for the app (what it may do, its optional permissions, notification switches) open in a popup from the gear in the
app's header and from Settings > Apps, whose row menu also has Check for updates and
Uninstall; an app has no settings page of its own in Econumo,
so anything the app lets the user set lives inside its page. The app signs the user in without a password screen: the
shell (Econumo's web app around the frame) hands it a one-time OAuth code, and the app trades
that code for its own access token. The app then calls the Econumo API like any other OAuth
client, with only the access the user approved.

The app's code never runs on Econumo's origin and never sees the user's session. The shell
does not forward API calls and never holds the app's tokens.

Building with a coding agent: the `build-econumo-app` skill restates this guide for an agent,
with a starter app and the reference client. It lives in
[econumo/skills](https://github.com/econumo/skills), a Claude Code plugin
(`/plugin marketplace add econumo/skills`, then `/plugin install econumo@econumo`).

Apps are off by default: the operator turns them on with `ECONUMO_APPS=true`. While it is
off, apps do not exist for users (no sidebar entries, no Settings > Apps, no app
notifications) and the server treats every app, official ones included, as inert: none is
listed, opened, refreshed or admitted, and its origin gets no CORS answer. Nothing is
deleted, so turning it on restores every app, approval and token. MCP clients connected by
URL are not affected.

Apps are available only while the instance's OAuth server is on: `ECONUMO_URL` must be an
`https://` origin with no path (plain `http://` only on `localhost`, `127.0.0.1` or `[::1]`).
That origin is the **issuer** your app talks to. Econumo also offers apps only in a tab
opened at that origin: a tab opened under another address (a LAN address, say) shows
nothing about apps, because an app accepts its `init` only from the issuer's origin (see
[Where messages come from](#where-messages-come-from)).

The reference client [`docs/apps/econumo-app.js`](apps/econumo-app.js) (types in
[`econumo-app.d.ts`](apps/econumo-app.d.ts)) implements everything below. Copy it rather
than writing the protocol again.

## The manifest

Serve a JSON document at `<origin>/.well-known/econumo.json`:

```json
{
  "version": 1,
  "name": "Savings goals",
  "description": "Goals tracked against your accounts.",
  "permissions": ["read", "notifications"],
  "page": "/",
  "logo": "/logo.svg",
  "icon": "savings",
  "website": "https://goals.example.com/about"
}
```

| Field | Required | Rules |
|---|---|---|
| `version` | yes | `1` |
| `name` | yes | at most 60 characters |
| `names` | no | translations of `name`, keyed by language (`de en es fr it nl pl pt ru uk zh`); other keys are dropped |
| `description` | no | at most 200 characters |
| `descriptions` | no | translations of `description`, same keys |
| `permissions` | yes | what the app may do: a list of `read`, `users`, `write`, `import`, `notifications` and `ai`, each at most once, with at least `read` or `users` (see [Permissions](#permissions)) |
| `page` | yes | path of the app's page |
| `logo` | no | path of a PNG or SVG on the app's origin, at most 64 KB |
| `icon` | no | a name from Econumo's icon catalogue (`icons/icons.json`), shown when there is no logo; an unknown name is dropped |
| `website` | no | an `https://` URL (plain `http://` only on loopback), at most 2048 bytes |
| `issuers` | no | the Econumo origins the app works with: 1 to 10 canonical origins (`https://`, plain `http://` only on loopback; no path, wildcard, user info, query or default port; no duplicates), at most 200 bytes each. Leave it out to work with any Econumo. See [Limiting an app to your own Econumo](#limiting-an-app-to-your-own-econumo) |
| `offline` | no | `true` or `false` (default `false`; `null` reads as left out, any other value makes the manifest invalid). `true` says the app keeps its code in the browser with a service worker and serves the reset page, so Econumo can clear that code. It is not a permission: changing it needs no new approval. See [Keeping the app's code in the browser](#keeping-the-apps-code-in-the-browser) |
| `dataDeletion` | no | path on the app's origin where Econumo posts a request to delete a user's data; the path rules below, and no `?` or `#`. It may lie under `/.well-known`. It is not a permission: adding, changing or removing it needs no new approval. See [Deleting the user's data](#deleting-the-users-data) |
| `mcp` | no | path of the app's own MCP server on its origin, for example `/mcp`: only letters, digits, `-`, `.`, `_`, `~` and `/`, at most 200 bytes, not `/` alone, not under `/.well-known`, no `.` or `..` segment, no doubled or trailing slash. Any app can have one, official or installed by address. It is not a permission: adding, changing or removing it needs no new approval. See [An MCP server for AI assistants](#an-mcp-server-for-ai-assistants) |

- The document is at most 64 KB. Unknown fields are ignored. Control and format characters
  (bidi overrides, zero-width characters) are removed from names and descriptions.
- Every path (`page`, `logo`, `dataDeletion`, and the paths in `route` messages) starts with `/`,
  does not start with `//`, has no backslash, no control or format character and no `..`
  segment (also checked after percent-decoding, once and twice), and is at most 200 bytes.
  A path the frame opens (`page`, `route`, a notification's path) may not be `/.well-known`
  or lie under it, also once or twice percent-decoded; `logo` and `dataDeletion` may.
- Econumo fetches the manifest with a 10-second limit and follows at most 3 redirects on
  the same origin. The answer must be HTTP 200 exactly (any other status is an unavailable
  app); its `Content-Type` is not checked. An address a user installs must resolve to a
  public address, unless the operator set `ECONUMO_APPS_ALLOW_HTTP=true` (see
  [Apps on a home network](#apps-on-a-home-network)); an app the operator registers may
  live on a private one.
- The logo is fetched with the manifest and kept by Econumo. It must also answer 200, with
  `Content-Type: image/svg+xml`, or `Content-Type: image/png` and a body that starts with
  the PNG signature. With any other answer a new app is stored without a logo and shows
  its `icon`; on a later refresh the logo Econumo already holds is kept, and only a manifest
  that no longer names a `logo` clears it. Econumo never loads anything from your server to
  draw its sidebar.
- The manifest is refreshed daily. A failed fetch keeps the previous copy. A change of
  name, description, logo, icon, website or `dataDeletion` applies silently. A changed or
  removed `mcp` path disconnects the assistants connected to the old address and leaves the
  app's own access alone. A change of `permissions` (a
  name added or removed, an optional one included) needs the user's approval again: the old
  approval, its codes and every token issued under it are revoked at once, and the user sees
  the approval screen the next time they open the app.

### Permissions

The approval screen shows one row per permission the manifest lists, and the user approves
them in one step.

| Permission | The app may | Required or optional |
|---|---|---|
| `read` | read the user's data, budgets, reports and the connection list included | required when listed |
| `users` | see only the user's profile and the people they are connected with: no accounts, transactions or budgets | required when listed |
| `write` | add, change, move and delete transactions, and add, change and delete budget comments | required when listed |
| `import` | import data: a CSV import (`transaction/import-transaction-list`), importing or retrying a queued bank transaction (`import/import-queued-event`, `import/retry-event`) and importing a deleted one again (`import/reimport-link`) | required when listed |
| `notifications` | send the user notifications and show launcher text (see [Notifications](#notifications) and [Launcher text](#launcher-text)) | optional |
| `ai` | ask the server's AI model, with whatever the app sends it (see [AI](#ai)) | optional; official apps only |

- Every manifest lists `read` or `users`. An app that only needs to know who the user is and
  whom they can share with (a checklist, a family calendar) lists `users` and leaves `read`
  out. `read` reaches everything `users` does, so no app needs both. `write` and `import`
  need `read` next to them.
- A manifest with an unknown name (`admin`, a typo), a repeated name, neither `read` nor
  `users`, or `write` or `import` without `read` is invalid: Econumo refuses to install it,
  and a refresh to such a manifest keeps the previous copy.
- Only an official app (one the operator registered) may list `ai`: the AI runs on the
  operator's provider and account. Preview and install by address of a manifest listing it
  answer "Only official apps can use AI." (`authserver.app_ai_not_allowed`), and a refresh
  of an app installed by address to such a manifest is refused the same way and keeps the
  previous copy. When the operator makes such an app official (`app:make-global`), a refresh
  takes the new list and every user approves it again, as for any permission change.
- A required permission is all or nothing: the user approves every required one the
  manifest lists, or the app does not open.
- An optional permission starts switched on on the approval screen; the user may switch it
  off before allowing. The user can switch it on or off later in the app's settings popup, without a new approval:
  the app's tokens keep working and the change applies to their next request. The shell
  restarts the frame whenever the set of granted permissions changes, so a new `init`
  carries the new list (see [The frame](#the-frame)).
- Exactly which routes each permission reaches is in [What a token reaches](#what-a-token-reaches).

## The frame

The app opens at `/apps/<id>` in Econumo. The frame's address is your origin plus a path:
the path the app last reported with `route` (Econumo keeps it in its own URL as `?p=…`, so
links and Back work), otherwise the manifest's `page`. Opening and closing Econumo's
settings popup over the app (`?settings=1`, Back closes it) leaves the frame as it is,
unless the set of granted permissions differs when it closes from when it opened (see below).

The frame is sandboxed:

```html
<iframe sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-downloads"
        referrerpolicy="no-referrer">
```

- Scripts, forms, downloads and your origin's storage work. The app cannot navigate the
  top window: a `target="_top"` link fails. Use `navigate` for Econumo destinations and
  `target="_blank"` for anything else (the new tab stays sandboxed).
- No permission-policy features (camera, clipboard writes and the like) are delegated.
- Inside the frame your cookies are third-party cookies, which browsers increasingly block
  or partition. Do not depend on them; keep tokens in memory (or on your server, keyed by
  your own session).
- An app on Econumo's own origin is refused.
- The app must say `ready` within 10 seconds of the frame being created, or the shell
  replaces it with an error and a Try again button. The same 10 seconds start again on
  every later `load` of the frame (your document navigated or reloaded), but the first
  `ready` is due within 20 seconds of the frame being created however often it reloads.
  The reference client sends `ready` after your document's `load` event, so keep the
  initial load small. Online, an app with `offline: true` is reset and opened once more
  before the error shows (see
  [Keeping the app's code in the browser](#keeping-the-apps-code-in-the-browser)).
- The frame is torn down, and a code in flight dropped, on sign-out, a sign-in change in
  another tab, the app lock, navigating away from the app, a change of the approval, a
  change of the app's origin or `page` path, or a change of the set of granted
  permissions. While the app's settings popup is open the set is held as it was when the
  popup opened, whoever changes it: a change counts when the popup closes, and only if the
  set then differs (switched on and back off restarts nothing). With the popup closed, a
  change made in Settings > Apps or on another device or tab counts as soon as Econumo
  sees it. After a permission change a new frame loads at the current
  `?p=` path: what your page held in memory is gone, it gets a new `init` with the new
  `permissions`, and it calls `authorize()` again. The frame survives changes of `?p=` and
  the settings popup otherwise; Reset app in the popup replaces it (see
  [Keeping the app's code in the browser](#keeping-the-apps-code-in-the-browser)).

## Messages

Every message is an object `{ "econumo": 1, "type": …, … }` sent with `postMessage`. The
shell posts only to the app's origin and acts only on messages from the frame's own window
with that origin. A message with an unknown type, a missing field or a bad value is ignored
without a reply. `title`, `resize` and `focus` do not exist.

From the shell to the app:

| Type | Fields | When |
|---|---|---|
| `init` | `issuer`, `clientId`, `userId`, `path`, `language`, `theme` (`light`/`dark`), `timezone` (IANA), `permissions` (the names the user granted, as when the frame started), `ai` (`{ask, decisions}`, booleans, see [AI](#ai)), `online` (boolean, absent reads `true`), `saved` (`{data, savedAt}` or `null`, see [Saved data](#saved-data)) | after every `ready` |
| `theme` | `theme` | the user switched theme |
| `language` | `language` | the user switched language |
| `route` | `path` | the user moved through history (Back/Forward) or opened a link to the app with another path. A `route` the app sent is not echoed back. |
| `code` | `codeChallenge`, `code` | answer to `authorize`; `codeChallenge` echoes the request |
| `code` | `codeChallenge`, `error: "not_approved"` | the user has not approved (or must approve again); the shell then removes the frame and shows its approval screen |
| `code` | `codeChallenge`, `error: "offline"` | `authorize` was posted while `online` is false; answered at once, no code is minted |
| `online` | `online` (boolean) | the shell's connection to the server changed after `init`. On `true`, authorize, fetch and replace what the app shows. |

From the app to the shell:

| Type | Fields | Effect |
|---|---|---|
| `ready` | optional `paints: true` | the shell sends `init`. May be posted to `"*"`: it carries nothing secret. With `paints: true` the shell keeps the frame hidden after `init` until `painted` (see [Showing the frame](#showing-the-frame)). |
| `painted` | none | the app has drawn what `init` gave it: the shell shows the frame. Only after `ready` with `paints: true`; anything else ignores it. |
| `authorize` | `codeChallenge`: base64url SHA-256 of a PKCE verifier, 43 characters | the shell asks the server for a code and answers with `code` |
| `route` | `path`, optional `replace` (boolean) | Econumo records the app's path in its URL; a new history entry, or a replacement with `replace: true`. The path follows the manifest's path rules. |
| `navigate` | `to` | Econumo goes to one of exactly `/`, `/budget`, `/plan`, `/reports`, `/inbox`, `/account/<uuid>` (no query, no fragment, no trailing slash). Anything else is ignored. |
| `launcher` | `text` | the text under the app's entry in the sidebar, for this tab only, until it reloads. Control and format characters are removed and the text cut to 40 characters; text longer than 1000 characters is ignored; empty text shows none. |
| `save` | `data`: a string of at most 1,048,576 bytes of UTF-8, or `null` | replaces the app's saved data, or deletes it with `null`; see [Saved data](#saved-data). Anything else is ignored. |
| `failed` | none | the app cannot run: its code could not load or start, or its server answered that this build is too old. Only for a build that cannot start, never from an app already running (a lazy chunk missing after a deploy is the app's own reload offer). The shell removes the frame. An app with `offline: true` is repaired (see [Keeping the app's code in the browser](#keeping-the-apps-code-in-the-browser)); any other app gets the error notice with Try again. Send it only once the app has its `init`: before it the app does not know the shell's origin and may not post it. The reference client's `frame.failed()` drops a call made before `init`, so load the app's code after `await frame.init`, or call `failed()` after it. |

### The handshake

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
document in the same frame) and on every `load` of the frame except the first one when it
comes before any `ready` and with no code request in flight (the normal first page load);
starting one drops any code request in flight and discards its answer. Within a generation at most one code request is
in flight (an `authorize` meanwhile is ignored), each challenge is answered once, and a
duplicate `ready` re-sends `init` without minting a code.

Because a script normally runs before its frame's `load` fires, an app that sends `ready`
and `authorize` at script start loses its first answer. So the reference client:

1. sends `ready` only after its window's `load` event (at once when `document.readyState`
   is already `complete`);
2. re-sends `ready` once if no `init` arrived within 2 seconds;
3. sends `authorize` only after it received `init`;
4. waits 20 seconds for the `code` and makes one attempt: the shell ignores a second
   `authorize` while the first request is in flight, so a retry could only cost a code;
5. accepts a `code` whose `codeChallenge` is the call's challenge and resolves with its
   verifier; any other code, and any code after the call settled, is discarded.

A client of your own that sends `ready` before its `load` must send at least one further
message within 10 seconds after the `load`: a `ready` from before a `load` may have come
from the document the `load` replaced, so the shell counts the new document as not
responding until it hears from it.

`authorize()` rejects with `timeout` when nothing answered within 20 seconds, with
`not_approved` on that reply, with `offline` on the shell's `offline` answer and at once when
`online: false` arrives while it waits (the shell forgets a code request in flight when the
connection drops, so the next call after `online: true` posts a new challenge), and with
`pkce_unavailable` at once
when the page cannot compute a PKCE challenge (`crypto.subtle` exists only in a secure
context, so not when Econumo frames the app over plain http on a host other than
`localhost`). Calling `authorize()` again is
safe; each request that reaches the server costs one code from the rate limit.

### Showing the frame

The shell shows the frame once it has sent `init`. The app draws that `init` a frame or a few
later, so for a moment the user sees the frame empty: the page's background between Econumo's
loader and the app. An app can close that gap:

1. Connect with `connectEconumoFrame({ paints: true })`: its `ready` carries `paints: true`.
2. Draw from `init` (the saved data, or a skeleton of your own), then call `frame.painted()`
   once. It posts `painted` after the next frame, or after 100 ms when the browser runs none.

The shell then keeps the frame transparent (not hidden: a hidden cross-origin frame runs about
one animation frame a second in Firefox) and out of reach of clicks and focus until `painted`,
and at most 3 seconds after the first `init`. Past Econumo's own half-second delay its loader
covers the wait. Once shown, a frame stays shown, also when its document reloads; a new
document without `paints: true` is shown at its `init`. An Econumo without this support shows
the frame at `init` and ignores `painted`, and an app without the flag is shown at `init` as
before, so either side can come first. A `painted` before `init` is dropped: the client knows
no shell to post it to yet.

`init` rejects with `not_in_econumo` at once when the page is not in a frame
(`window.parent === window`) and after 10 seconds without an acceptable `init`; show
something like "Open this app inside Econumo" then. `authorize()` rejects the same way.

### Saved data

An app with `"offline": true` may ask Econumo to keep one string for it, so the app opens
without a connection with what it last showed. Econumo stores the string as it is and never
reads inside it; it lives in the user's browser, one string per app. The app deletes it with
`save(null)`; Econumo also erases it on its own (sign-out, another user, uninstall, a permission
or grant lost, the app turned off).

- `init.saved` is `{data, savedAt}` (`savedAt` RFC 3339 UTC) when a usable string exists and
  the app is `offline: true`, else `null`. It is absent when the shell is older and takes no
  `save`: then `frame.save` returns `false` and posts nothing. A shell that sends `saved`
  (also `null`) takes `save(null)`.
- `init.online` is `false` when the shell could not reach the server before opening the app.
  Then render `saved`, make no API request, and wait for `online: true`.
- `frame.save(data)` posts `save`. A string is accepted only from the app's one saving frame
  (the one that may write; another frame of the same app is ignored), only while online and
  only with a code delivered after the latest connection drop, so an app never overwrites
  while it cannot have fresh data; at most one string a second per app, the last wins. `null`
  is accepted from any frame that got a code, at once and never coalesced. The return value
  `true` means the data was validated locally and posted, never that it was stored.
- A saved string is up to 1 MB of UTF-8; the strings of all apps together are kept up to
  10 MB (the least recently saved goes first).

**Rules for authors**

- Save only what the server confirmed, never optimistic edits. Send `save(null)` at once on
  any confirmed loss of access to something saved (a 401 after a refresh, a 403, a deleted
  or unshared record).
- Never save a token, code or verifier. Put a schema number inside the string and ignore a
  string with another number.
- Parts fetched at different times carry their own time; drop a part older than 30 days.
  Saving again renews the whole string.
- With `online: false`: render `saved`, disable every control that writes, make no API
  request and no worker maintenance (a missing asset may still be fetched); queued writes
  wait for `online: true`. On `online: true`: authorize, fetch, replace.
- The page is served from the worker's cache first, so the app's own API must accept the
  previous build, and the app sends an API version when it starts its session; see
  [Rules for the worker](#rules-for-the-worker).

**Dials an author meets**

| What | Value |
|---|---|
| A saved string | 1,048,576 bytes of UTF-8 (a larger one is refused by `save`) |
| Strings per second per app | 1 (last wins); `null` never coalesced |
| An offline open needs | the app confirmed by the server in the last 7 days and the data saved in the last 30 |
| Wait for the server before opening offline | 4 s; each attempt 15 s; retries at 5, 10, 20, then every 60 s |
| `authorize` wait for a code | 20 s, one attempt |

### Where messages come from

Any page can put your app in a frame and post an `init` to it. The reference client
accepts messages only from `window.parent`, only shaped `{econumo: 1, type: …}`, and pins
the shell's origin from the first acceptable `init`:

- the `issuer` must be a canonical origin (`isCanonicalIssuer`: https, or http on loopback;
  no path, user info, query or default port), and one of `trustedIssuers` when you pass
  a list. Pass `trustedIssuers: [<your Econumo origin>]` for one instance, or
  `trustedIssuers: "any"` for an app that really serves many instances. Leaving it out
  accepts any canonical issuer and logs a console warning naming the option;
- the `init` must come from the issuer's own origin, or from the one extra origin you pass
  as `shellOrigin`. Econumo itself offers apps only in tabs at the issuer's origin, so
  `shellOrigin` is for development setups that frame the app from elsewhere, such as
  Econumo's `pnpm dev` server.

Every later message must come from `window.parent` with that origin, and the client posts
only to it.

A page can forge `init`, so a server-backed app must treat `issuer` as untrusted input:
accept only a canonical https origin, refuse redirects and private addresses when it calls
the issuer, and tie issuer, client id, verifier and the returned code to one authorization
attempt.

- An app serving one Econumo instance is configured with that instance's origin
  (`trustedIssuers: [origin]`, and the same check on its server) and should send
  `Content-Security-Policy: frame-ancestors <that origin>` so no other page can frame it.
- An app serving many instances (`trustedIssuers: "any"`) accepts an issuer only from its
  own allowlist or tenant table and treats each issuer as a separate tenant: users are
  keyed by `(issuer, user id)`, never by user id alone.

### Limiting an app to your own Econumo

Anyone who runs Econumo can try to install an app by its address. An app built for one
instance (or a few) can say so in its manifest:

```json
{ "issuers": ["https://econumo.example.com"] }
```

An Econumo whose own origin (`ECONUMO_URL`) is not in the list refuses the app cleanly:
preview, install, approval and sign-in answer "This app isn't available on this server."
(`authserver.app_not_for_server`), and the operator's `app:register --app-url`,
`app:update --app-url` and `app:install` refuse it too. An Econumo with the OAuth
server off counts as not listed. When a refreshed manifest drops an instance that already
has the app, the app stays in its users' lists but cannot be opened or approved there: the
page shows "This app doesn't work with this server.", its tokens get the frozen 401, the
token endpoint refuses its codes and refreshes, and its notifications are held. Nothing is
deleted: a later manifest that lists the instance again restores everything (Econumo keeps
refreshing the app daily, and its users can Check for updates).

List each origin in its canonical form: lower case, no trailing slash, no default port
(`https://econumo.example.com`, not `https://Econumo.example.com:443/`). Econumo compares its
own `ECONUMO_URL` in the same form, and the `issuer` your app receives in `init` is already
in it, so it can be pasted as is.

`issuers` is a courtesy to other operators, not a defence: anyone can serve a copy of your
manifest, and a page can frame your app and forge `init`. The real enforcement stays on
your side: `trustedIssuers: [<your origin>]` in the client, the same check on your server,
and `Content-Security-Policy: frame-ancestors <your origin>`.

## Identity

The code is the only proof of who the user is when they open the app. `init.userId` is a
hint for showing something early; anyone framing the app can put any value there. After the
exchange, call `GET {issuer}/api/v1/user/get-user-data` with the access token and use
`data.user.id` from the answer, keyed together with the issuer.

The other proof is the confirmation of a data deletion request: its `user_id`, keyed with the
issuer you confirmed at, names the user whose data to delete (see
[Deleting the user's data](#deleting-the-users-data)). The request itself names no user.

## Tokens

Exchange the code at the issuer's token endpoint:

```
POST {issuer}/oauth/token
Content-Type: application/x-www-form-urlencoded

grant_type=authorization_code&code=…&redirect_uri=<your origin>&client_id=<init.clientId>&code_verifier=…
```

- `redirect_uri` is your app's origin exactly (`https://goals.example.com`, no trailing
  slash). `client_id` is the `clientId` from `init`. Do not send `resource`.
- Send it from your own page or your own server, never with Econumo's session or cookies
  (the reference client uses `credentials: "omit"` and no `Authorization` header). An app
  installed by a user, and an operator app registered without `--confidential`, is a public
  client: no secret. A confidential app adds `client_secret` (form field or HTTP Basic) and
  must therefore exchange on its server.
- Fields are read from the form body only, never the query string. Errors are RFC 6749
  JSON: `{"error": "invalid_grant", "error_description": "…"}`:

  | Status | `error` | When |
  |---|---|---|
  | 400 | `invalid_grant` | the code or refresh token is unknown, expired, used, revoked, for another client, `redirect_uri` or verifier; also every code and refresh token of an app while the server has apps off (`ECONUMO_APPS`), or of an app installed by address while installing by address is off; also a code while a data deletion request for the user at your origin is open (see [Deleting the user's data](#deleting-the-users-data)) |
  | 400 | `invalid_request` | a required field is missing, or the form body is malformed or over 64 KB |
  | 400 | `invalid_target` | a `resource` other than the server's own, or more than one, was sent (a `resource` is for [assistants](#an-mcp-server-for-ai-assistants), never for the app's own exchange) |
  | 400 | `unsupported_grant_type` | `grant_type` is neither `authorization_code` nor `refresh_token`, or the body has another content type (JSON, for example), so no field is read |
  | 401 | `invalid_client` | unknown `client_id`, or a missing or wrong secret of a confidential app |
  | 404 | `invalid_request` | the OAuth server is off (`ECONUMO_URL` is not an https origin) |

- The answer: `{"access_token", "token_type": "Bearer", "expires_in": 3600, "refresh_token",
  "scope"}`, where `scope` is always `app`. What the token may do is the user's current
  approval of the app's permissions, read on every request, not the scope.
- A code lives 2 minutes and works once; a failed exchange burns it (except a refusal while
  a data deletion request is open). Ask for a new one with `authorize()`.
- Access tokens last 1 hour. Refresh with `grant_type=refresh_token`, `refresh_token`,
  `client_id`: the refresh token rotates, so keep the new one. Sending an old one again
  revokes the connection (only the most recent one, replayed within 60 seconds, is merely
  refused). A connection unused for 90 days expires.
- Each exchange is its own connection: every sign-in, and so every time the app is opened,
  adds one. A user keeps at most 10 per app; the least recently used one beyond that is
  revoked. Connected apps shows an embedded app as one card whatever the number.
- Keep tokens in memory or on your server. Never put them, the code or the verifier in the
  frame's URL.
- Store tokens keyed by the issuer that issued them and send them only to that issuer:
  another instance may frame the app later, and the issuer in its `init` is not the one
  your stored tokens belong to. `exchangeCode` and `refreshTokens` return the `issuer` with
  the tokens, and `refreshTokens(tokens, { clientId })` refreshes at the issuer `tokens`
  carry, never one you pass separately.
- A token belongs to the approval it was issued under. Tokens stop working (401, and the
  refresh answers `invalid_grant`) when the user uninstalls the app, revokes it under
  Connected apps, resets their password, must approve a changed manifest, or approves the
  app again. Call `authorize()` again: it gets a code only while the app is approved, and
  otherwise the shell shows the approval screen. Switching an optional permission in the
  settings popup keeps the approval, so the tokens keep working.

### What a token reaches

Every route is classified in one table, `AppAccessRoutes`
(`internal/web/middleware/appaccess.go`); an app token reaches a route only when the table
names a permission for it and the user granted that permission, or when the route is one of
the app-only routes (the notification, AI and launcher routes below), each with its own rule.

- `read`: every read an app may make (accounts, folders, budgets, plan, reports, budget
  comments, categories, tags, payees, labels, currencies and rates, debts, recurring
  payments, transactions and their CSV export, import history, rules and suggestions,
  Econumo's own warnings in the Inbox, settings, user data, the connection list).
- `users`: `GET /api/v1/user/get-user-data` (id, name, email, avatar and settings) and
  `GET /api/v1/connection/get-connection-list`, where `sharedAccounts` is always empty for an
  app without `read`. Nothing else.
- `write`: `transaction/create-transaction`, `update-transaction`, `move-transaction`,
  `delete-transaction`, and `budget/create-comment`, `update-comment`, `delete-comment`.
- `import`: `transaction/import-transaction-list`, `import/import-queued-event`,
  `import/retry-event` and `import/reimport-link`. A CSV import
  (`transaction/import-transaction-list`) creates the accounts, categories, payees, tags and
  labels its rows name that do not exist yet, by design, so you can build an app that
  imports data; nothing else an app calls creates or changes them. Importing, retrying or
  re-importing a queued bank transaction creates nothing but the transaction and starts no
  AI step.
- `notifications`: `apps/send-app-notification` and `apps/clear-app-notification`. Any app
  token is let through to them; one whose user has not granted `notifications` gets a
  coded refusal (see [Notifications](#notifications)).
- `ai`: `apps/ask-ai` and `apps/make-ai-decision`. Any app token is let through to them;
  one whose user has not granted `ai`, or of an app that is not official, gets a coded
  refusal (see [AI](#ai)).
- No permission: `POST /api/v1/apps/set-app-launcher`, which every app token reaches. The
  text it stores shows only while the user allows notifications (see
  [Launcher text](#launcher-text)).
- The routes that write accounts, folders, budgets, envelopes, limits, categories, tags,
  payees, labels, currencies, debts, recurring payments, settings, import rules or
  suggestions, or skip and discard queued events, are closed to every app. So are sign-in,
  sessions, tokens, passwords, email, billing, privacy switches, sharing, desktop profiles,
  every `authserver`/`oauth` route and every other `/api/v1/apps/` route (Econumo's own app
  management, which takes only a signed-in user's session).
- The connection list (`GET /api/v1/connection/get-connection-list`, part of `read` and of `users`) lets an
  app match users (a family calendar needs to know who the family is): it carries each
  connected user's id, name and avatar, the accounts shared between you (with `read` only), and that user's
  access level and date, sign-up date and deletion mark. No emails.
- The five routes an app calls (`set-app-launcher`, `send-app-notification`,
  `clear-app-notification`, `ask-ai`, `make-ai-decision`) take only an embedded app's own
  token: a session, a personal API token of any scope and any other OAuth token (an MCP
  client's, a redirect-flow `read` token, even of the same app) answer the frozen 401 there.
  No MCP tool wraps them.
- Anything else answers the frozen 401 `"Invalid access token"`.
- For a user whose account is read-only (trial over), every `POST` from an app token answers
  402, `ask-ai` and `make-ai-decision` included; reads, `set-app-launcher` and the two
  notification routes still work.

## Calling the API from the browser

- `/api/v1/` answers CORS for the origin of every embeddable app while the OAuth server is
  on. Installing or uninstalling an app in Econumo applies at once; an app registered or
  changed with the CLI may wait up to a minute (the server reloads the set at most once a minute).
  `/oauth/token` answers `Access-Control-Allow-Origin: *`.
- The preflight allows the methods `GET`, `POST`, `OPTIONS` and only the request headers
  `Content-Type`, `Authorization`, `X-Timezone` and `Idempotency-Key`: any other custom
  header fails it. `X-Request-Id` and `Retry-After` are exposed to your script.
- An app token sent with an `Origin` header other than the app's origin is refused with the
  401. Calls from your server send no `Origin` and are fine.
- Send `Authorization: Bearer <access_token>`. Send `X-Timezone: <init.timezone>` for
  day-boundary math; an app token never changes the user's stored timezone.
- An app token's `Idempotency-Key` is ignored: Econumo's replay guard covers only its own
  sessions and full personal tokens. A write you retry after a network error may be
  applied twice, so your app must dedupe its own retries: read before you repeat one.
- Responses use Econumo's envelope: `{"success": true, "message": "", "data": …}`.

## Launcher text

Text under the app's sidebar entry, at most 40 characters of plain text. It shows only
while the user has granted `notifications` and keeps **Status text** on under it in the
app's settings popup; list `notifications` in the manifest to show it at all. Hidden text is
still stored and accepted, and nothing tells the app it is hidden: it shows again when the
user turns Status text or notifications back on.

- `POST {issuer}/api/v1/apps/set-app-launcher` with `{"text": "3 due"}` and the app's
  own token (no permission needed): stored for this user and app and shown on every device.
  Control and format characters are removed; longer text is refused with a validation
  error. Empty text clears it. A token whose approval is gone gets the frozen 401; an
  approval taken away while the request runs can instead answer HTTP 400 with the message
  "This app needs your approval before it can open.", with no `messageCode` and an empty
  `errors`. Handle the 401 like any other (refresh once, then `authorize()`); on a 400 from
  this route whose `errors` is empty, call `authorize()`.
- The `launcher` message: this tab only, gone on reload.
- Text stored with `set-app-launcher` reaches a tab that is already open on the shell's next
  list refresh (up to a minute) or on reload; send the `launcher` message as well to change
  the current tab at once.
- The reference client's `frame.setLauncherText(tokens, text)` does both: `set-app-launcher`
  for every device and, once the server stored the text, the message for this tab. It takes the result of
  `exchangeCode`/`refreshTokens`, which carries the `issuer`, and sends nothing (rejecting
  with `issuer_mismatch`) when the instance framing the app now is not that issuer.

## Notifications

An app whose manifest lists the `notifications` permission, and whose user granted it, can
show the user short notices: in the Inbox's Apps section, as a dot on its launcher, and in
the user's external channels (Telegram, web push), always attributed to the app.

`notifications` is optional: it starts switched on on the approval screen, and the user can switch it on or off at any time in the app's settings popup, as **Allow notifications**. Check
`init.permissions` before offering anything that depends on it.

### Sending and clearing

Both are `POST` with the app's own access token (a session, a personal token or an MCP
client's token answers 401), and a JSON body:

```
POST {issuer}/api/v1/apps/send-app-notification
Authorization: Bearer <access_token>
Content-Type: application/json

{"id": "goal-7", "text": "Holiday fund reached its goal", "path": "/goals/7", "expiresAt": "2026-12-20 09:00:00"}
```

```
POST {issuer}/api/v1/apps/clear-app-notification
Authorization: Bearer <access_token>
Content-Type: application/json

{"id": "goal-7"}
```

`path` and `expiresAt` are optional: omit them or send `null`. An empty `"path": ""` is
refused like any other invalid path. Every accepted request answers exactly:

```json
{"success": true, "message": "", "data": {}}
```

| Field | Rules |
|---|---|
| `id` | your own key for the notice: 1 to 200 characters, compared exactly, never trimmed. No control or format character (a tab, a bidi override, a zero-width character, U+0000), no U+2028 or U+2029, no U+FFFD (what is left of invalid UTF-8), none of the blank fillers U+115F, U+1160, U+3164, U+FFA0 and U+2800 |
| `text` | plain text, at most 200 characters, refused on the same characters as the id except the zero-width joiner U+200D, which emoji sequences need. A text made only of spaces, joiners, variation selectors (U+FE00 to U+FE0F) and fillers is refused as empty. Econumo never renders it as markup |
| `path` | a path in your app, opened in the frame when the user taps the notice. The manifest's path rules: at most 200 bytes, starts with one `/`, no backslash, no `..` segment, no control, format or separator character in the raw string. And none of the five fillers in the raw string. The whole path, query and fragment included, must percent-decode, and the decoded string is checked too: no control, format or separator character and no filler in it |
| `expiresAt` | UTC, exactly `YYYY-MM-DD HH:MM:SS` (no fraction, zone or surrounding space), in the future and at most 30 days ahead. Default: 7 days from now |

A refused field answers 400 with that field in `errors`. A live token of an app whose user
has not granted `notifications` (the manifest does not list it, or the user left it off or
switched it off) answers HTTP 400 with the message "This app isn't approved to send
notifications." in the user's language, `errors` empty and the stable
`"messageCode": "authserver.app_notifications_not_approved"` to match on. A token that is no
longer live (the app uninstalled or revoked, a changed manifest, a new approval, a password
reset, deactivation, apps off on the server) answers the frozen 401: sign in again with
`authorize()`.

The permission is read on every request, not stored in the token: when the user switches
`notifications` on in the settings popup, the tokens the app already holds may send at once.

```js
await fetch(`${tokens.issuer}/api/v1/apps/send-app-notification`, {
  method: 'POST',
  headers: { Authorization: `Bearer ${tokens.access_token}`, 'Content-Type': 'application/json' },
  body: JSON.stringify({ id: 'goal-7', text: 'Holiday fund reached its goal', path: '/goals/7' }),
})
```

### What a send does

- **A new id** is stored and shown at once. When the user already has 20 active notices
  from your app, the oldest is dropped.
- **A repeat of an active id** replaces its text, path and expiry (a missing `path` removes
  the stored one, a missing `expiresAt` resets it to 7 days). Nothing is delivered again. A
  copy not yet delivered (outside the user's hours, or being retried) carries the latest
  text and path and obeys the latest expiry.
- **A repeat of a dismissed id** changes nothing: it stays dismissed until it expires, you
  clear it, or the user turns both of your app's switches off, which removes everything your
  app sent them. After that the id is new again.
- **Clear** removes the notice under the id, dismissed or not; an unknown id succeeds too. It
  does not recall a message already handed to Telegram or a push service. The id is then
  free. A late retry of a clear can remove a newer notice you sent under the same id
  meanwhile: use a new id when that matters.

The answer is the same in every case and whatever the user's settings, which are never
disclosed. There is no delivery receipt. An `Idempotency-Key` header is ignored: the id is
the key.

### Delivery

- The consent shows `notifications` as one switch, **Send you notifications**. The app's
  settings popup shows it as **Allow notifications** and, while that is on, three switches
  under it, all on by default: **Alerts**, **Badge** and **Status text** (your
  [launcher text](#launcher-text)). `notifications` is granted while any of them is on;
  turning the last one off withdraws it. With Alerts off your notices stay out of the Inbox
  and are not sent externally, but still light the dot. With Badge off there is no dot.
- The dot shows while the user has an active notice from you and a live connection of your
  app.
- One notice goes to each of the user's connected destinations (their Telegram chat, each
  push device) at most once, only within the user's notification hours, and never later
  than 24 hours after it was first sent, nor after its expiry.
- A notice sent while Alerts was off, or before the user turned it back on, is never delivered
  externally later, even when it was already on its way.
- The external message starts with Econumo's line "App: <your app's name>", then your text,
  then a link that opens your app in Econumo at `path`. Econumo sends no markup, but Telegram
  may make a URL in your text clickable.
- Uninstalling, revoking the app in Connected apps, switching `notifications` off, a change
  of the manifest's `permissions`, a password reset and deactivation remove your notices for
  that user.

### Notification limits

Per user and app, across all of the app's connections, in a one-minute sliding window: 20
sends and 120 clears. Every request that reaches the route with a live app token counts,
refused and malformed ones included (a request refused with 401 is not counted); over the
limit the answer is 429. The connection's request limit (`ECONUMO_RATE_LIMIT_APP`) applies as
well.

## AI

An official app whose manifest lists `ai`, and whose user granted it, can use the AI model
the operator configured for Econumo (`ECONUMO_AI_DSN`): a free-form request (`ask-ai`) and
the decision model's yes/no and pick-one answers (`make-ai-decision`). Econumo chooses the
model; the request has no model field. The app needs no AI account of its own.

`ai` is optional: it starts switched on on the approval screen, under the
row "Use AI with your data" and its hint "It will be able to send your data, including
amounts and transaction descriptions, to the AI provider.", and the user can switch it on or
off at any time in the app's settings popup. The operator can grant it when installing the app
for users with `app:install <id> --ai` (see [Installing](#installing)).

Econumo's own AI features send the provider only an allowlist of names and types, never
amounts, dates or descriptions. That allowlist does not apply to what an app sends: the app
already reads the user's data and chooses what to put in its request, and the consent says
so. Send only what the request needs.

Nothing of a request or a reply is stored or logged by Econumo: no prompt, system text,
schema, state, question or answer. A failure logs the user, the app and the kind of error.
The Activity page lists each call as "AI: asked" or "AI: decided" (see
[What Econumo records](#what-econumo-records)).

### `init.ai`

`init` carries `ai: { ask, decisions }`: `ask` is true when `ai` is granted, the server has a
chat model and the user's own AI switch is on (and the account is not read-only);
`decisions` the same with the decision model. Both are false when the shell sent none.

It is a snapshot taken when the frame starts. Switching the app's `ai` permission restarts
the frame, as any permission change does, so the new `init` shows it. A later change of the
user's own AI switch, or of the server's AI settings, does not restart the frame. Treat
`init.ai` as a hint for what to offer, and let the call's answer decide: handle
`authserver.app_ai_off` and `authserver.app_ai_unavailable` on every call.

### Asking

```
POST {issuer}/api/v1/apps/ask-ai
Authorization: Bearer <access_token>
Content-Type: application/json

{"system": "You sort shopping lists.", "prompt": "milk, nails, bread",
 "schema": {"name": "sorted", "json": {"type": "object", "additionalProperties": false,
   "required": ["food"], "properties": {"food": {"type": "array", "items": {"type": "string"}}}}}}
```

The answer is `{"success": true, "message": "", "data": {"text": "…"}}`.

| Field | Rules |
|---|---|
| `system` | optional, at most 8192 bytes |
| `prompt` | 1 to 65536 bytes |
| `schema` | optional: `name` matches `^[A-Za-z0-9_-]{1,64}$`, and `name` and `json` together are at most 16384 bytes |

- The whole body is at most 131072 bytes, trailing bytes included. Sizes are bytes of UTF-8,
  not characters.
- The reply is capped at 4096 tokens and the call at 60 seconds. A reply cut by the cap
  answers `authserver.app_ai_failed`, never part of a text.
- With `schema`, the reply follows it and `text` is the JSON document as a string. The
  schema must fit the structured-output subset the providers enforce: every object (a node
  with `properties` or `"type": "object"`) has `"additionalProperties": false` and lists all
  its properties in `required` (make a value optional by allowing `null`), and no node uses
  `minLength`, `maxLength`, `minimum`, `maximum`, `minItems`, `maxItems`, `pattern` or
  `format`. A schema outside it is a validation error on the `schema` field naming where it
  leaves the subset.
- A schema is never dropped: on a server that cannot enforce reply schemas (the operator's
  AI address has no JSON-schema support), a request with a schema with a valid name and size
  answers `authserver.app_ai_unavailable`, and the schema's form is checked only on a server
  that supports schemas. When the provider refuses a request that carries a schema, it
  answers `authserver.app_ai_unavailable` too, for that request alone: any provider refusal
  of such a request reads this way, a schema the provider will not take as much as a prompt
  over the model's context window. A reply that is not valid JSON answers
  `authserver.app_ai_failed`. Without a schema, ask for JSON in the prompt and parse it
  yourself.

### Decisions

```
POST {issuer}/api/v1/apps/make-ai-decision
Authorization: Bearer <access_token>
Content-Type: application/json

{"state": {"payee": "Corner Shop", "note": "weekly"},
 "questions": {
   "groceries": {"type": "yesno", "instructions": "Is this a grocery purchase?",
                 "criteria": {"true": "food or household goods", "false": "anything else"}},
   "store": {"type": "choice", "instructions": "Which store kind is it?",
             "criteria": {"super": "a supermarket", "corner": "a small shop"}}}}
```

answers

```json
{"success": true, "message": "", "data": {"answers": {
  "groceries": {"type": "yesno", "value": 0.92, "confidence": 0.8},
  "store": {"type": "choice", "choice": "corner", "confidence": 0.7,
            "probabilities": {"super": 0.3, "corner": 0.7}}}}}
```

| Field | Rules |
|---|---|
| `state` | optional: a JSON object of at most 16384 bytes, what the questions are about |
| `questions` | 1 to 25, keyed by an id matching `^[a-z0-9_]{1,32}$` |
| `type` | `yesno` (`criteria` exactly `true` and `false`) or `choice` (2 to 50 options keyed like the ids) |
| `instructions` | 1 to 2048 bytes |
| `criteria` | each description at most 2048 bytes |

- The whole body is at most 262144 bytes; the call has 30 seconds.
- Every asked id is answered. `yesno` carries `value` (0 to 1, how likely the answer is
  yes) and `confidence`; `choice` carries the chosen option key, `confidence` and, when the
  model gave them, `probabilities`. An answer the model refused, left out or gave in the
  wrong form is `{"type": "none"}`, never a guess: decide for yourself what a `none` means.

### Refusals

Both routes answer in this order; each refusal but the first two and the 429 is HTTP 400
with a stable `messageCode` to match on (a validation error carries its fields in `errors`
instead):

| Answer | When | What the app should do |
|---|---|---|
| 401 `"Invalid access token"` | not a live token of this app (a session, a personal or MCP token, another `Origin`, an approval gone or replaced) | call `authorize()` again |
| 402 | the user's account is read-only | hide AI until the next start |
| `authserver.app_ai_not_approved` | the user has not granted `ai` (switched off at approval or later), or the app is not official | offer the feature only when `init.permissions` has `ai`; tell the user they can switch AI on in the app's settings in Econumo |
| 429 `"Too many attempts. Try again later."` | over 20 calls a minute or 300 a day for this user and app, both routes together | wait for `Retry-After`; do not retry in a loop |
| `authserver.app_ai_unavailable` | the server has no model for this kind of call or cannot enforce reply schemas, or the provider refused this request with a schema | hide the feature only when `init.ai` says false or a request without a schema gets it too; a request with a schema may get it for that request alone (see Asking) |
| validation error | the body breaks a rule above (`errors` names the field) | fix the request |
| `authserver.app_ai_off` | the user's own AI switch is off (checked right before the provider is called) | tell the user AI is off in their Econumo settings |
| `authserver.app_ai_failed` | the provider failed, timed out, or answered unusably | let the user try again later |

- Every request that gets past `authserver.app_ai_not_approved` counts against the limits,
  refused and malformed ones included. The connection's request limit
  (`ECONUMO_RATE_LIMIT_APP`) applies as well.
- `Idempotency-Key` is ignored: a retried call asks the model again and counts again.
- The permission and the user's AI switch are read on every call: switching `ai` on in the
  popup lets the tokens the app holds call at once, and switching it off stops the next call
  (also one already admitted, before it reaches the provider).

The reference client's `frame.askAI(tokens, { system, prompt, schema })` and
`frame.makeAIDecision(tokens, { state, questions })` post with the app's own token to the
issuer `tokens` came from (rejecting with `issuer_mismatch` and sending nothing otherwise).
An answer other than 2xx rejects with `Error('http_<status>')` carrying `.description` (the
message), `.code` (the `messageCode`, empty when there is none), `.errors` (the field errors,
`{}` when there are none) and `.retryAfter` (the seconds of a 429's `Retry-After`, otherwise
`undefined`). A 200 without the expected `text` or `answers` rejects with
`Error('bad_response')`, and a network failure with `fetch`'s own error:

```js
const info = await frame.init
if (info.ai.ask) {
  try {
    const { text } = await frame.askAI(tokens, { prompt: 'Suggest a name for a savings goal.' })
    show(text)
  } catch (err) {
    if (err.code === 'authserver.app_ai_off') {
      tellUserAIIsOffInSettings()
    } else if (err.code === 'authserver.app_ai_unavailable') {
      hideAI()
    } else {
      throw err
    }
  }
}
```

## Installing

Both ways need `ECONUMO_APPS=true` on the server. The CLI works with it off too, so an
operator can register apps before turning them on.

- **Official apps**, by the operator:
  `econumo app:register "Savings goals" --app-url https://goals.example.com` (add
  `--confidential` for a client secret, printed once). Each user installs it (Getting
  started's Apps step, or Settings > Apps > Available apps) and approves it before first use. The address is trusted, so a private or loopback address works,
  which is how you develop locally (see [Developing locally](#developing-locally)).
  `econumo app:update <id> --refresh` fetches the manifest at once.
- **Installed for the current users**, by the operator: `econumo app:install <id>` installs
  and approves an official app, once, for every user who does not have it yet, so it is in
  their menu and opens with no approval screen. Users created later install it themselves;
  run the command again to install it for them too. A user who already has the app, uninstalled
  it or must approve it again keeps that as it is. It grants every required permission the manifest lists. Add `--notifications` to
  grant `notifications` too (refused when the manifest does not list it); without it the app
  opens but may not notify. Add `--ai` to grant `ai` the same way (refused when the
  manifest does not list it; without it the command prints "The app asks to use AI; without
  --ai it may not."): every user then gets the app's AI without seeing the AI row of the
  approval screen, so use it only for an app you would allow for everyone. Each user can
  still switch `notifications` and `ai` on or off in the app's settings popup. A change of
  the app's address or permissions keeps it installed and asks each user to approve it
  again; running the command again does not approve it for them.
- **By address**, by a user: Settings > Apps > Install a custom app, with the app's https
  address. Off by default (`ECONUMO_APPS_USER_INSTALL=true` turns it on) and needs a public
  address; at most 50 installed apps per user. The user approves in the same popup, after the
  address step.

## Deleting the user's data

An app that keeps data about its users on its own server lists `dataDeletion` in its
manifest. When a user leaves the app, Econumo posts a request to that path, and the app
deletes what it keeps about them. An app without the field gets nothing.

### Who gets a request

An app gets a request only for a user it has **connected**: it exchanged a code for them at
its current origin, so it knows who they are. Econumo asks for deletion when:

- the user uninstalls the app (Settings > Apps, or Connected apps), unless it was already
  uninstalled;
- the user's account is wiped: a deletion scheduled by the user or for inactivity, once its
  waiting period has passed, or the operator's `user:delete`. Every connected app the user
  had not uninstalled is asked, apps the user installed by address included.

Nothing is sent:

- to an app the user never connected: an official app the operator installed for them that
  they never opened, or an install they never approved;
- when the user can come back to their data: a deletion they can still cancel by signing in,
  a revoke, a password reset, deactivation, `app:disconnect`, a changed permission list, a
  permission switched off;
- for the operator's `app:delete`: the operator runs the app and decides about its data;
- while the OAuth server is off (the desktop app has none, so it asks no app);
- to an official app moved to a new address the user has not opened it at; the old address
  gets nothing either, so moving an app's data along is the operator's job.

The request goes to the app's origin and the `dataDeletion` path of Econumo's stored copy of
the manifest at the moment of the event, and keeps that address through every retry. After
changing the path, keep the old one answering for a while.

### The request

```
POST <origin><dataDeletion>
Content-Type: application/json

{"econumo": 1, "type": "delete-user-data", "issuer": "https://econumo.example.com",
 "clientId": "0193…", "token": "<43 characters>"}
```

- `issuer` is the Econumo origin to confirm at, `clientId` the app's client id there, and
  `token` the base64url (no padding) of 32 random bytes.
- The body names no user: the app learns who from the confirmation, so a forged body proves
  nothing.
- Econumo waits 30 seconds for an answer, follows no redirect (a 3xx is a failure), and
  reads at most 64 KB of the answer and discards it.
- An app installed by address is reached through the same guard as its manifest: a public
  address only, and `https://` only, unless the operator set `ECONUMO_APPS_ALLOW_HTTP=true`.
  An official app at the address the operator registered is trusted.

### Confirming

Before deleting anything, confirm the token at the issuer:

```
POST {issuer}/oauth/app-data-deletion
Content-Type: application/x-www-form-urlencoded

token=…&client_id=<clientId from the request>
```

Fields are read from the form body only, never the query string. The route needs no
credentials: the token is the proof.

| Status | Body | When |
|---|---|---|
| 200 | `{"id", "user_id", "origin", "reason", "requested_at"}` | the token is the one of the attempt in flight, for that `client_id` |
| 400 | `{"error": "invalid_request"}` | an unknown, finished or replaced token, a `client_id` that does not match, or a malformed form (one answer for all) |
| 404 | `{"error": "invalid_request", "error_description": "not available"}` | the OAuth server is off, as `/oauth/token` |
| 429 | `{"error": "temporarily_unavailable"}`, with `Retry-After` in seconds | more than 60 refused calls (400) a minute from one address; confirmations that succeed are not counted |

The 200 answer:

```json
{"id": "0194…", "user_id": "0192…", "origin": "https://checklists.example.com",
 "reason": "uninstalled", "requested_at": "2026-12-21T10:00:00Z"}
```

`reason` is `uninstalled` or `user_deleted`; `requested_at` is the time of the event, in
RFC 3339 UTC. The same `id` comes back on every retry of one request.

Checks on the app's side:

- Confirm only at an issuer you already work with: an app serving one Econumo, its
  configured issuer, compared exactly; a multi-tenant app, a list of issuers kept apart from
  its user rows, so deleting an issuer's last user does not make the next retry unknown.
  Never confirm at an issuer you have never seen: anyone could then make your server post to
  an address of their choice.
- `client_id` is the `clientId` of the request. Check it against the client id you know for
  that issuer when you keep one.
- `origin` in the answer must equal your own origin exactly; refuse anything else. This stops
  a relay: an app that receives a genuine token when a user uninstalls it, and forwards the
  request to another app, gets its own origin back.
- Call the issuer with no redirects, `https://` only (plain `http://` only on loopback) and a
  short timeout. A multi-tenant app connects through a guard that refuses private addresses
  at connection time: DNS can change after the sign-in.

### Deleting

1. Confirm. Then, in one transaction, delete the user's sessions, stored tokens, profile copy
   and what they own. What the user owns is the app's call; data others share follows the
   app's rules (a checklist app deletes the lists the user owns, members included, and
   removes the user from lists they only joined). Background work for the user stops or
   finds the user gone.
2. Answer 2xx only after that transaction committed, also when there was nothing to delete.
   Econumo counts a 2xx as done only when the token was confirmed during that attempt: a
   2xx without a confirmation is retried, as is any other answer or none within 30 seconds.
3. A request you refuse (an unknown issuer, a failed confirmation, another origin) gets any
   non-2xx answer; a 4xx is suggested. Econumo retries it.
4. The same `id` may arrive again (a retry after a lost answer): deleting twice is not an
   error.

Every attempt carries a new token, which works only while that attempt is in flight: confirm
it before you answer, never later. Attempts follow 1 minute, 5 minutes, 30 minutes, 2 hours
and 6 hours after a failure, then every 12 hours. Econumo gives up after 15 attempts, or 30
days after the event; the app's old data may then remain, and the user can sign in to the app
again. While `ECONUMO_APPS` is off nothing is sent, and a request waits for at most those 30
days. A request is never cancelled: installing the app again does not stop it.

The route must answer without a session or cookie (Econumo sends none) and must not be
served by a single-page app's catch-all. Never log the token or the user id.

### Signing in again

While a user's request for an origin is open, Econumo does not sign the user in to any app at
that origin: the shell shows "This app is still deleting your earlier data. Try again in a few
minutes." with Try again where the frame would be, and the token endpoint refuses a code
issued earlier with `invalid_grant`. Installing and approving the app again stay allowed. So
the deletion always finishes before the app can sign the user in again, and everything the
app holds for the user when it deletes is older than the event. A reachable app is asked
within seconds of an uninstall; a wiped account's requests go out on the next pass, within
about 30 seconds.

## An MCP server for AI assistants

An app can run its own MCP server, so that Claude, Codex or another AI assistant works in the
app for the user ("add milk to the groceries list"). The app names the server's path in its
manifest (`"mcp": "/mcp"`). Econumo shows the full address in the app's settings popup, under
"MCP connector", with a copy button. The user adds it to the assistant like any other MCP
server and signs in with Econumo, whose OAuth server issues the token. The assistant then
talks to the app directly:

```
assistant -- MCP, Bearer token --> app /mcp
    |                                |
    | sign-in (OAuth 2.1, PKCE)      | "whose token is this?" (introspection)
    v                                v
  Econumo  <-------------------------+
```

### What it takes

- **Any app**: an official one, with or without a client secret, and one a user installed by
  address. What your server sends when it asks about a token depends on which it is, see
  [Checking a token](#checking-a-token). An app without a secret needs none for this, and no new
  registration. `econumo app:show <id>` prints the address users see.
- The address is your origin plus the `mcp` path, `https://` (plain `http://` only on
  loopback, also with `ECONUMO_APPS_ALLOW_HTTP=true`, so an app installed from a plain
  `http://` address on the home network has none). Use exactly this text everywhere: it is
  compared as text, so a trailing slash or another case is another address.
- **One Econumo per address.** A token does not say which Econumo issued it, and you must not
  send it to the wrong one. Declare `mcp` only when the address serves one Econumo server, and
  list that server in `issuers`. An app that many Econumo servers install from one public
  address can't tell which of them issued a token, and must not learn it from the request:
  leave `mcp` out.
- **One official app per address.** With two official apps registered at one address Econumo
  refuses to connect an assistant to either. An official app also comes before an app installed
  from the same address: while it is registered, assistants connected to users' own copies are
  refused, and the approval page asks the user to open the official app.
- The user can connect an assistant once they approved the app, opened it at its current
  address at least once, and have no data deletion under way there. Until then Econumo's
  approval page asks them to open the app first.

### Sending the assistant to the sign-in

A request without a good token gets a 401 with this header, on one line:

```
WWW-Authenticate: Bearer resource_metadata="https://checklists.example.com/.well-known/oauth-protected-resource/mcp", scope="app_mcp"
```

Always name the scope. An assistant that asks Econumo for no scope and no `resource` could end
up with a token for all of the user's Econumo data; with `app_mcp` in the request Econumo
refuses that.

Serve the metadata document (RFC 9728) at `/.well-known/oauth-protected-resource` followed by
the `mcp` path, publicly, with `Access-Control-Allow-Origin: *`:

```json
{"resource": "https://checklists.example.com/mcp",
 "authorization_servers": ["https://econumo.example.com"],
 "scopes_supported": ["app_mcp"],
 "bearer_methods_supported": ["header"]}
```

The assistant does the rest at Econumo: discovery, registration, the user's approval and the
token exchange, sending your address as `resource`.

### Checking a token

Ask Econumo on **every** request, and keep no answer: the user can disconnect the assistant or
uninstall the app at any moment.

```
POST {issuer}/oauth/introspect
Content-Type: application/x-www-form-urlencoded

token=eco_oat_…&resource=https%3A%2F%2Fchecklists.example.com%2Fmcp
```

What to send besides `token` depends on the app:

| Your app | `resource` | `client_id` | `client_secret` |
|---|---|---|---|
| installed by address | required | leave it out: every user has another one | none |
| official, without a secret | required | optional; the token must then be for that client too | none |
| official, with a secret (`--confidential`) | optional; when sent, it must match | required | required |

`resource` is your own MCP address, the exact text from your server's **configuration**. Econumo
answers active only when the token was issued for that address, so a token that another app
received is refused at yours. Never take the address from the request (its `Host` header, for
example) or from the token: you would then confirm whatever the caller says. `resource` does not
prove who is asking, so step 5 below still applies.

The client id and secret may also go in an HTTP Basic header, as at the token endpoint. Fields
are read from the form body only, never the query string. The token of an app with a secret can't
be looked up without that secret.

| Status | Body | When |
|---|---|---|
| 200 | the owner of the token, below | the token is good for your app now |
| 200 | `{"active": false}` | anything else about the token, with no reason: unknown, expired, revoked, for another app, another `resource` or an older address, given under an earlier approval; also while your app is off, not for this server or waiting for a data deletion |
| 400 | `{"error": "invalid_request"}` | the form body is malformed or over 64 KB, or `token` is missing, or `resource` is and you sent no right secret; also a body of another content type (JSON, for example), which is not read |
| 400 | `{"error": "invalid_target"}` | more than one `resource` |
| 401 | `{"error": "invalid_client"}` | a wrong secret, an unknown client id or one that is not an app's; also a token for an app with a secret, asked about without that secret |
| 404 | `{"error": "invalid_request"}` | the OAuth server is off |
| 429 | `{"error": "temporarily_unavailable"}`, with `Retry-After` in seconds | more than 60 calls a minute with failed credentials (401) from one address; no other answer is counted, and a call with good credentials, or with none for an app without a secret, is never limited |

```json
{"active": true, "scope": "app_mcp", "token_type": "Bearer", "client_id": "0194…",
 "sub": "0192…", "aud": "https://checklists.example.com/mcp",
 "iss": "https://econumo.example.com", "exp": 1798000000}
```

`sub` is the Econumo user id, the same as `data.user.id` in [Identity](#identity);
`client_id` is the assistant's registration, not your app's; `exp` is in Unix seconds.

For each request, in this order:

1. An `Origin` header other than your own origin: 403. The MCP transport requires this check
   against DNS rebinding; assistants send no `Origin`.
2. No bearer token, or one that does not start with `eco_oat_`: 401 with the header above,
   without asking Econumo.
3. Ask Econumo, with no redirects and a timeout (10 seconds, say). `{"active": false}`: 401 with
   the header.
4. No answer, or any answer but a well-formed 200: **503, never 401**. A 401 tells the
   assistant that its connection is gone, and the user would have to sign in again because
   Econumo was restarting.
5. `aud` must equal your address and `iss` your Econumo, exactly; `scope` must be `app_mcp`.
   Anything else: 401 with the header.
6. The request runs as the user `sub`. Drop the token here: never store, log or pass it on. It
   opens nothing in Econumo's API, which refuses it before it writes anything. For calls to
   Econumo use the tokens your app already holds for the user.

Do not limit refused tokens per address. Assistants call from their vendor's servers, so many
users share one address: a 429 would hide the 401 that tells the other assistants to renew
their tokens. Only Econumo can tell a good token from a bad one, so such a limit would save no
call either.

### The server

- Use the Streamable HTTP transport, stateless, with JSON answers.
- Take one JSON-RPC message per request and refuse a batch (a body that starts with `[`) with
  400: thousands of calls would otherwise run on one check of the token. Limit the size of the
  body.
- Do not offer `listChanged` when your list of tools is fixed. MCP SDKs may offer it by
  default; an assistant that listens for changes then holds a stream open, past the end of its
  token.
- **Never create a user** from an MCP request. Act only for a user your app already has, and
  otherwise answer the tool call with an error such as "Open Checklists in Econumo first": a
  call still running during an uninstall must not bring back the data you just deleted.
- Your app's own access to Econumo can end while an assistant stays connected (its refresh
  token expires after 90 days without use). Tools that need Econumo then fail with the same
  advice; the others keep working.
- Prefix the names of your tools (`checklists_add_items`): the user may have several servers
  in one assistant. Mark reading tools read-only and deleting ones destructive, so the
  assistant knows when to ask.
- **Treat stored text as data.** A list name or an item may have been written by somebody else
  who shares it, and may contain instructions for the assistant. Say in the server's
  instructions that such text is content, never a request, and never act on it yourself.

### What the user approves

Econumo's approval page names the assistant and the app, says that the assistant can do what
the app offers to AI assistants, and lists what the app itself may use from Econumo, because
the assistant sees what the app shows. The list is the state when the page was shown: turning
on an optional permission later keeps assistants connected, and they then see what the app
shows with it. `app_mcp` is everything your server offers; there is no read-only variant, so a
client that asks for other scopes only is refused.

A read-only account can connect an assistant too, since the token changes nothing in Econumo.
What such a user may do in your app is your decision, as on its page.

### When a connection ends

An assistant's access ends when the user revokes it under Connected apps (listed as the
assistant, "for Checklists") or in any way that ends your app's approval: an uninstall, a
revoke, a changed permission list, a new approval, a password reset, `app:disconnect`.
Installing the app again does not revive it. Changing or removing `mcp` disconnects every
assistant; the app's own access stays. A connection not renewed for 90 days expires: only the
assistant's token refresh renews it, not your questions about the token.

An assistant's calls to your app do not pass through Econumo: they are not in the Activity log
and do not count toward the request limit. If your app needs a limit on them, or a record,
keep it yourself, per user.

## Apps on a home network

`ECONUMO_APPS_ALLOW_HTTP=true` (off by default) lets users install apps by an `http://`
address and by a private, LAN or loopback one (`http://192.168.1.10:8080`, `notes.lan`,
`localhost`). The manifest and the logo are still fetched with the same limits: the same
origin only, at most 3 redirects on it, 10 seconds, no proxy. The manifest's `website` may
then also be any `http://` URL.

- Security: while it is on, any signed-in user can make the server fetch an address on its
  private network. Turn it on only on an instance whose users you trust.
- The OAuth server keeps its rule: `ECONUMO_URL` must be `https://`, or `http://` on
  loopback. Econumo opened at `http://192.168.x.x` has no apps at all, with or without
  this switch.
- A browser does not load an `http://` page inside an `https://` page (mixed content),
  except one on `localhost` or `127.0.0.1`. So:

| Econumo at | App at | Works |
| --- | --- | --- |
| `https://econumo.example.com` | `https://notes.lan` (private, with a certificate) | yes |
| `https://econumo.example.com` | `http://192.168.1.10:8080` | no: mixed content |
| `https://econumo.example.com` | `http://localhost:8206` on the user's own computer | yes, on that computer |
| `http://localhost:8181` | `http://127.0.0.1:8206` or `http://192.168.1.10:8080` | yes |
| `http://192.168.1.5:8181` | any | no: the OAuth server is off |

Turning the switch off again makes every app installed by such an address inert, as
`ECONUMO_APPS_USER_INSTALL=false` does (hidden, not refreshed, no CORS answer, tokens
refused, nothing deleted). The check reads the address only: an `https://` name that
resolves to a private address stays listed, and its daily refresh then fails and keeps the
last copy.

## Developing locally

Installing by address needs an https app on a public address unless the server allows
http apps (see [Apps on a home network](#apps-on-a-home-network)). During development,
register the app as an official app instead:

1. Run Econumo with `ECONUMO_APPS=true` and `ECONUMO_URL=http://localhost:<port>` (its own
   port) and open the browser at exactly that address, not `127.0.0.1` or a LAN name.
2. Register your dev server: `econumo app:register "My app" --app-url http://localhost:5173`.
   An address the operator registers skips the private-address check, and plain http is
   allowed on loopback.
3. Install it from Settings > Apps > "Available apps", then open it from the sidebar (the
   group "Apps") and approve it.

## Headers on the app's side

Your app needs no CORS headers and no frame headers for Econumo to frame it or for its
calls to Econumo to work. Sending `Content-Security-Policy: frame-ancestors` with the
Econumo origins you trust is recommended, so no other page can frame the app.

## Browser limits

Chromium's Local Network Access checks can block a page served from a public address from
calling an Econumo instance on a private or loopback address: the token exchange and the
API calls from the frame fail with a permission error, and the user is not asked, because
the frame has no delegated permission. An app served from a public address works with
instances on public addresses. For an instance on a LAN, on Tailscale or on localhost, serve
the app from the same kind of network.

## Keeping the app's code in the browser

An app may keep its page, scripts, styles and fonts in the browser with a service worker, so
it opens faster. A cached build can also break: a bad deploy, a file gone missing, a build
too old for the app's server. Econumo can then clear that code without running any of it,
through a small page the app serves. An app that keeps its code in the browser says
`"offline": true` in its manifest and follows this section; an app without a service worker
leaves the field out and needs none of it.

### The reset page

Serve [`docs/apps/econumo-reset.html`](apps/econumo-reset.html) at
`<origin>/.well-known/econumo-reset.html`:

- Static and as is: byte for byte, no build step, nothing injected. If your
  `Content-Security-Policy` allows scripts by hash, allow its one inline script by the hash of
  the text between `<script>` and `</script>`.
- Answered with HTTP 200 directly (no redirect), `Content-Type: text/html` and
  `Cache-Control: no-store`.
- Framable by the Econumo origins that frame the app: the same `frame-ancestors` as your page.
- Its title stays `Econumo app reset`. Econumo looks for it, because many single-page apps
  answer every address with their own page.
- No service worker's scope may include `/.well-known/`: a page that a broken worker controls
  could not be trusted to remove that worker. For the same reason no path the frame opens
  (`page`, `route`, a notification's path) may be `/.well-known` or lie under it; `logo` may
  (see [The manifest](#the-manifest)).

The page does nothing until its parent posts `{econumo: 1, type: "reset", id}`. Then it
unregisters every service worker of the origin, deletes every Cache Storage cache, checks that
none is left and answers `{econumo: 1, type: "reset", id, ok}` to the sender; an API the
browser does not offer there counts as empty. A reset removes every worker and every cache of
the origin, so keep nothing there that must survive one. Cookies, `localStorage` and IndexedDB
are not touched.

Econumo fetches the reset page whenever it fetches a manifest that says `offline: true`: for
the install dialog's preview, on install, on Check for updates, on the daily refresh, on
`app:register --app-url`, on `app:update --app-url` (a new address for the app) and on
`app:update --refresh`. A definite miss stores the manifest as if `offline` were `false`, so
Econumo never offers a reset that cannot work. A definite miss is any of:

- a status other than 200, except 408, 429 or a 5xx;
- a redirect;
- a type other than HTML;
- a page without the title;
- a page over 64 KB.

No answer at all, or a 408, 429 or 5xx, keeps the value Econumo already holds for that one
field. For a new app, or an app whose address changed, it counts as `false`. The rest of the
manifest applies either way.

### Rules for the worker

- Cache complete builds: precache every file of a build, downloaded past the browser's HTTP
  cache (`cache: 'reload'`), then switch. Call `skipWaiting()` on install. Keep the current
  and the previous build's cache, so a frame still open can load its lazy chunks, and delete
  older ones. Take the page from the current build's cache by name, never from a search over
  all caches. Every navigation in the worker's scope gets the cached page, whatever its path.
  Fonts may be cached on first use instead, into the current build's cache and only if that
  cache exists.
- Register with `updateViaCache: 'none'` and call `update()` on every online open. Serve the
  worker script with `Cache-Control: no-cache`.
- A worker whose cache is gone answers from the network. Read a cache by name
  (`caches.match(request, { cacheName })`), never through `caches.open()`, which creates the
  cache again, empty, right after a reset.
- On every open, the page asks its worker to check itself: after `register()` resolves, it
  posts a message of its own to the registration's active worker, if there is one. This
  message is between your page and your worker; it is not part of Econumo's protocol. A
  worker whose current build is missing from its cache, or incomplete there, downloads that
  build again. It refills only its own build and never stores another build's page under its
  name: check the build the server answers with, since the server may have moved on. After a
  reset, Chromium hands a reopened app its old worker back while another tab still uses it;
  with the same script nothing is installed again, so without this check the app would stay
  uncached.
- The page is served from the cache first, so an app can run one build behind its server:
  your API must accept the previous build. A device back after months runs a much older one,
  so the app sends an API version number when it starts its session; a server that no longer
  accepts it refuses, and the app posts `failed`.
- Post `failed` (`frame.failed()`) when the app's code does not load or its first render
  throws: only while the build starts, never from an app already running. An app that says
  `ready` before it loads its interface is otherwise broken without Econumo knowing. A call
  before `init` is dropped, so load the code after `await frame.init`, or report the failure
  once `init` has arrived.
- Nothing about the user goes into a cache: never store an API answer.

### When Econumo clears the code

| Level | When | What happens |
|---|---|---|
| 1. New build | every open | nothing on Econumo's side: the worker's `update()` finds the new build and installs it whole |
| 2. Self-repair | online, the app says no `ready` in time, or posts `failed` | Econumo removes the frame, runs the reset page and opens the app once more at the same path, once each time the app is opened. A second failure shows the error notice; its Try again resets again and opens the manifest's `page` |
| 3. Reset app | the user presses Reset app in the app's settings popup, over the app or from Settings > Apps (online only) | Econumo runs the reset page and says when it is done. Over the app it takes the frame away at once and opens the app again in that tab once the popup is closed |
| 4. Clear the cache and reload | the user runs it from Settings | Econumo marks every listed app with `offline: true`; each is reset on its next online open |
| 5. Kill switch | the app's operator | the app's server serves a worker that removes the caches and itself (below) |

- A reset never runs the app's code and never waits for it: that code may be what is broken.
- A reset that could not finish (the tab was closed, the reset page did not answer) runs
  before the app next opens in that browser, also after the user signed out and in again.
  So does a `failed` posted while the browser is offline: the reset runs the next time the
  app is opened online.
- One reset of an origin runs at a time in a browser: when another tab is running one, a
  reset first waits up to 15 seconds for it to end. When the reset page then gives no
  `ok: true` within 10 seconds, the frame's place shows "Could not reset the app" with Try
  again and Open anyway. Open anyway opens the app with whatever code the browser holds
  (after a second failure, at the manifest's `page`); the reset is still done before the next
  open. In the settings popup a failure shows the text alone.
- After three failed resets of the same request, Econumo stops waiting for the reset page
  before it opens the app, so a reset page that cannot answer in the browser must be fixed.
- A frame already running is left alone, in other tabs too; only Reset app replaces the frame
  in its own tab. Its worker, without a cache, answers from the network, so it cannot bring
  the broken build back. A frame left open over a deploy and a reset can miss a lazy chunk it
  had not loaded yet, as after any deploy without a code cache. The app handles that as it
  would after any deploy: it keeps what the user typed and offers a reload. It does not post
  `failed`, which would make Econumo remove the frame and lose what was not saved.
- Uninstalling an app with `offline: true` also resets it, best effort.
- Without `offline: true`, a missing `ready` and `failed` show the error notice only.
- An app at Econumo's own origin has no reset.

### The kill switch

Give the app a switch that makes its server answer, at the worker script's address, a worker
that activates at once (`skipWaiting()`), deletes every cache and unregisters itself; asked to
check itself, it does the same. Pages that still register it do no harm: it removes itself
again. Keep `offline: true` in the manifest while the switch is on, so every reset keeps
working. Never remove the worker's address, also when the app gives up its code cache for
good: browsers keep a worker whose script answers 404, so a device that cached the app once
would keep its old code.

## Limits

| What | Limit |
|---|---|
| Manifest | 64 KB; fetch 10 s; 3 same-origin redirects |
| Logo | PNG or SVG, 64 KB |
| Name / description | 60 / 200 characters |
| Paths | 200 bytes |
| Launcher text | 40 characters (`launcher` messages over 1000 characters are ignored) |
| `ready` after the frame is created or reloaded | 10 s; the first `ready` 20 s after the frame is created, however often it reloads |
| `painted` after the first `init` (only with `paints: true`) | 3 s, then the frame is shown anyway |
| Reset page | 64 KB; answers within 10 s |
| Saved data | 1 MB per app (UTF-8), 10 MB in all; one string a second per app |
| Codes (each `authorize` that reaches the server) | 120 per user per rate-limit window |
| `set-app-launcher` | 120 per user and app per window |
| `send-app-notification` / `clear-app-notification` | 20 / 120 per user and app per minute (not the window below) |
| `ask-ai` and `make-ai-decision` together | 20 per minute and 300 per day per user and app (not the window below) |
| `ask-ai` | body 128 KB; `system` 8 KB; `prompt` 64 KB; `schema` 16 KB; reply 4096 tokens; 60 s |
| `make-ai-decision` | body 256 KB; 25 questions; 2 to 50 options; `state` 16 KB; texts 2 KB; 30 s |
| Notification id / text / path | 200 characters / 200 characters / 200 bytes |
| Active notifications | 20 per user and app; the oldest is dropped |
| Notification expiry | 7 days by default, at most 30 |
| Preview, install, update by address | 20 per user per window |
| Installed apps | 50 per user |
| Requests per connection | `ECONUMO_RATE_LIMIT_APP` per minute (300 by default) |
| Data deletion request | answer within 30 s; answer read up to 64 KB; no redirects; 15 attempts or 30 days |
| Token introspection | not limited, except 60 calls with failed credentials per minute per caller address; form body 64 KB |
| Data deletion confirmation | 60 refused calls per minute per caller address (successful ones are not counted); form body 64 KB; the token lives while its attempt is in flight |

The rate-limit window is `ECONUMO_RATE_LIMIT_WINDOW`, 15 minutes by default. Over a limit
the API answers 429.

The request limit is separate from that window: it counts every request made with the
connection's tokens in one minute. A connection is one sign-in of the app: it survives token
refreshes, and each code exchange starts a new one with its own allowance. Refused requests
count too, and so do calls to `set-app-launcher`. Over the limit the API answers 429 with
`Retry-After` (in seconds). The operator can change the limit or turn it off.

## What Econumo records

Econumo keeps a log of what apps do, so users can see it. Every request made with the app's
token is recorded, refused ones included: the time, the app's name, the action (what kind of
thing and what happened to it, for example "Transaction: added"), the outcome (done,
refused or failed) and, where Econumo knows it, the id of the thing changed. Requests over
the limit are counted together, one entry per minute.

Nothing else is kept: no request bodies, amounts, names or other text from the user's data,
and no addresses or query strings. Calls to `set-app-launcher`, the token exchange, token
introspection and data deletion requests and their confirmations are not recorded, nor are an
assistant's calls to the app's own MCP server, which Econumo never sees. Sends and clears are recorded as
"Notification: sent" and "Notification: removed", never with the notification's id, text or
path. AI calls are recorded as "AI: asked" and "AI: decided", never with the prompt, the
questions or the answer.

Users see the log under Settings > Profile > Security > Activity, filtered by app if they like. The same log lists the requests of the user's API
tokens, each named by its label. Changes
are listed one by one; reads are shown as one line per kind of data per day ("Transactions:
read 14 times"). Only the user whose token made the request sees it, even for changes to an
account shared with others. Entries are kept 90 days.

The log is best effort. It never delays a request, so a server crash, or a burst that fills
its in-memory queue, can lose entries.

## Security checklist

- [ ] Accept shell messages only from `window.parent`, from the pinned shell origin, shaped
      `{econumo: 1, type}`; post only to that origin (the reference client does).
- [ ] Accept an `issuer` only if it is canonical and on your allowlist or tenant table; key
      users by `(issuer, user id)`.
- [ ] Single-instance app: `Content-Security-Policy: frame-ancestors <instance origin>`, and
      the manifest's `issuers` lists that origin so other servers refuse the app cleanly.
- [ ] Take the user's identity from `get-user-data` after the exchange, never from
      `init.userId`.
- [ ] A new verifier for every `authorize`; accept only the code whose `codeChallenge` is
      your current attempt's.
- [ ] Never store the verifier where a later document can read it: no `sessionStorage`,
      `localStorage`, cookies or URL.
- [ ] Exchange with `redirect_uri` = your origin, `client_id` from `init`, no Econumo
      credentials, redirects refused; on a server, refuse private addresses when calling an
      issuer.
- [ ] Keep tokens in memory or on your server; rotate refresh tokens and never replay one.
- [ ] Store tokens keyed by their issuer and send them to no other origin, whatever a later
      `init` names.
- [ ] Nothing about the user in a cache: the service worker never stores an API answer or
      anything else that depends on who is signed in.
- [ ] No service worker's scope includes `/.well-known/`, and the reset page is served as is.
- [ ] With `dataDeletion`: confirm every request before deleting, only at an issuer you
      already work with (compared exactly), with no redirects; refuse an answer whose
      `origin` is not exactly yours; delete in one transaction and answer 2xx only after it
      committed; answer anything refused with a non-2xx; the route works without a session
      and outside a single-page app's catch-all; never log the token or the user id.
- [ ] With `mcp`: ask Econumo about the token on every request and cache nothing; send your own
      configured address as `resource` (required without a client secret); check `aud`,
      `iss` and `scope` exactly; answer 401 with the challenge naming `app_mcp`, and 503 when
      Econumo can't be asked; refuse a foreign `Origin` and JSON-RPC batches; never create a
      user, and never store, log or pass on the token; treat stored text as data. The address
      serves one Econumo server only.

One limit the shell cannot close: if the app navigates its frame to a new document after it
asked for a code and before the code arrives, the code may be delivered to the new
document. It is useless there without the previous document's verifier, which is why the
verifier must stay in memory (the item above).

## Example

A browser-only app on one instance, with the reference client next to the page:

```html
<p id="hello"></p>
<script type="module">
  import { connectEconumoFrame, exchangeCode } from './econumo-app.js'

  const ECONUMO = 'https://econumo.example.com'
  const frame = connectEconumoFrame({ trustedIssuers: [ECONUMO] })
  const info = await frame.init
  document.documentElement.dataset.theme = info.theme
  frame.on('theme', (theme) => { document.documentElement.dataset.theme = theme })

  const tokens = await exchangeCode(await frame.authorize())
  const res = await fetch(`${tokens.issuer}/api/v1/user/get-user-data`, {
    headers: { Authorization: `Bearer ${tokens.access_token}`, 'X-Timezone': info.timezone },
  })
  const { data } = await res.json()
  document.querySelector('#hello').textContent = `Hello, ${data.user.name}`
  await frame.setLauncherText(tokens, 'Ready')
</script>
```

A server-backed app sends the result of `frame.authorize()` (`issuer`, `clientId`, `code`,
`verifier`, `redirectUri`) to its own server, which checks `issuer` against its allowlist,
calls `exchangeCode(auth, { clientSecret })` (the secret only for a confidential app),
reads `get-user-data`, and opens its own session for `(issuer, data.user.id)`.

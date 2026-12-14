---
name: build-econumo-app
description: Builds Econumo embedded apps according to the Econumo app standard (manifest, silent sign-in handshake, tokens, allowed API routes, launcher text, notifications, security) and checks existing apps against it. Use whenever the user wants to build, create or scaffold an Econumo app, an embedded app, a plugin or an app for Econumo, write or fix an econumo.json manifest, make an existing web app embeddable in or open inside Econumo, add Econumo sign-in, notifications or launcher text to an app, or review an app for conformance, even if they never say "embedded".
---

# Build an Econumo embedded app

An Econumo embedded app is a web app on its own origin that Econumo shows in a sandboxed iframe
inside its own window. It is an OAuth client of the Econumo instance with a manifest at
`<origin>/.well-known/econumo.json`. The user approves it once; after that the Econumo page
around the frame (the "shell") hands the app a one-time OAuth code over `postMessage`, the app
redeems it for its own tokens with PKCE, and calls the Econumo JSON API with only the access the
user approved. The shell never holds the app's tokens and never forwards its API calls.

This skill is self-contained. The exact contract is in `references/`; read the file named in each
step before writing that part. When the Econumo source is at hand, `docs/apps.md` in the version
you target is the authority and wins over anything here.

| File | Read it when |
|---|---|
| `references/contract.md` | always: manifest, frame, messages, handshake, tokens, API calling, launcher, Econumo's settings popup, limits |
| `references/allowed-routes.md` | choosing `read` or `write` and before calling any route |
| `references/notifications.md` | the app sends notifications |
| `references/local-testing.md` | running the app against a real Econumo |
| `assets/econumo-app.js`, `assets/econumo-app.d.ts` | Econumo's reference client, copied unchanged from `docs/apps/` in the Econumo repo; use it, do not rewrite the protocol |
| `assets/app.js`, `assets/index.html`, `assets/econumo.json`, `assets/logo.svg`, `assets/serve.py` | the minimal browser-only starter; its handshake, exchange, refresh, 401 handling, routes and launcher text were run against a real Econumo (notifications were not) |

## Workflow

### 1. Decide the app's shape

Write down, before any code:

- **What it shows and does.** One page. Anything the user can set in the app lives in that
  page: Econumo has no settings surface for apps (its own settings popup covers access,
  notification switches and Uninstall).
- **Access.** `read` reaches exactly nine `GET` routes: user data, accounts, categories, tags,
  labels, currencies and rates, transactions. Anything else, budgets, the plan, reports,
  recurring payments, debts, payees, connections and every write, needs `write`. `write` adds
  only transactions, budget comments and importing transactions. No app route edits or deletes
  accounts, categories, tags, payees, labels, budgets, limits, recurring payments, import rules
  or settings; the one way an app creates any of them is a CSV import, which creates the
  accounts, categories, payees, tags and labels its rows name that do not exist yet. Pick the smallest that works (users see what they grant). Check every route you plan to call against
  `references/allowed-routes.md`; sharing, sign-in, billing, privacy switches, AI-spending and
  import-credential routes are closed to every app.
- **Notifications or not.** Only with `"notifications": true` in the manifest and the user's
  approval. A browser-only app can notify only while open; reminders while closed need a
  server.
- **Where tokens live.** Browser-only (tokens in page memory, public client, simplest) or
  server-backed (the app's server exchanges and keeps tokens per `(issuer, user id)`, needed
  for a client secret, background work, notifications while closed, or data of its own).
- **Instances served.** One Econumo origin (the usual case: pin it) or many (each issuer is a
  separate tenant from an allowlist).

### 2. Scaffold

The contract is stack-agnostic: any static host or server that serves a manifest, an HTML page
and a module script works. The recommended minimal stack is plain HTML and ES modules with no
build step and no framework:

```
<app>/
  .well-known/econumo.json   manifest (from assets/econumo.json)
  index.html                 the page (from assets/index.html)
  app.js                     handshake, tokens, API, routes (from assets/app.js)
  econumo-app.js             reference client (assets/econumo-app.js, unchanged)
  logo.svg                   square logo, at most 64 KB
```

Copy those files from this skill's `assets/` directory into the app (and `serve.py` too, for
development), set `ECONUMO_ORIGIN` in `app.js` to the instance's `ECONUMO_URL`, then build the
real UI on top. For development, `python3 serve.py <app-dir> <port> <econumo-origin>` serves it
with the two things a host must do: every extensionless unknown path returns
`index.html` (Econumo opens the frame at `<origin><path>` on reload and deep links), and every
response carries `Content-Security-Policy: frame-ancestors <econumo-origin>`. A framework app
(React, Svelte, a server-rendered app) follows the same contract; keep the reference client as
the only handshake code.

### 3. Write the manifest

Required: `version` (`1`), `name` (at most 60 characters), `access`, `page`. Optional:
`description` (200), `names`/`descriptions` (keys `de en es fr it nl pl pt ru uk zh`),
`logo`, `icon` (Econumo catalogue name, fallback when there is no logo), `website`,
`notifications`, `issuers` (the Econumo origins a single-instance app works with, so other
servers refuse it cleanly; a courtesy, not a defence). All paths: start with one `/`, at most
200 bytes, no `..`, no backslash, no
control characters. Field rules and refresh behavior: `contract.md` section 3. Changing
`access`, `notifications` or the origin later makes every user approve again.

### 4. The page and the silent sign-in

Use the reference client; `assets/app.js` shows the whole flow. The rules it implements, which a
custom client must keep (`contract.md` sections 5 to 9):

- `connectEconumoFrame({ trustedIssuers: [ECONUMO_ORIGIN] })`. It sends `ready` after the
  document's `load`, accepts `init` only from `window.parent` at the issuer's own origin, then
  posts only to that origin. Never accept a message from another source or origin, and never
  leave `trustedIssuers` out.
- `await frame.init` gives `issuer`, `clientId`, `userId`, `path`, `language`,
  `theme`, `timezone`. It rejects with `not_in_econumo` outside a frame: show "Open this app
  inside Econumo".
- `await frame.authorize()` makes a fresh PKCE verifier per attempt (kept only in memory) and
  returns the code for this attempt. `not_approved` means the shell is showing its approval
  screen: do nothing.
- `exchangeCode(auth)` posts the form to `{issuer}/oauth/token` with `redirect_uri` equal to the
  app's origin exactly and `client_id` from `init`, no cookies, no Econumo credentials.
- Identity is `data.user.id` from `GET /api/v1/user/get-user-data` after the exchange, keyed with
  the issuer. `init.userId` is only a hint.
- Tokens: in memory (or on your server), never in storage, cookies, URLs or logs, keyed by their
  issuer. Access tokens last 1 hour. Refresh before expiry with a single in-flight refresh
  (`refreshTokens`); the refresh token rotates and replaying an old one revokes the connection,
  so a failed refresh is never retried: call `authorize()` again instead.
- The 401 rule: on a 401, renew once (refresh, else `authorize()`) and retry once. A second 401
  is final (route not allowed for this token, or the app lost its approval).
- Server-backed: send `{issuer, clientId, code, verifier, redirectUri}` from `authorize()` to
  your server, which checks `issuer` against its allowlist, exchanges (with the secret if
  confidential), refuses redirects and private addresses when calling the issuer, reads
  `get-user-data`, and opens its own session for `(issuer, data.user.id)`.

Navigation inside the frame: keep it client-side. A full document reload repeats the handshake
and loses in-memory tokens. Report each in-app path with `frame.route(path)` (Econumo keeps it
as `?p=` so reload and Back work), render the path in `frame.on('route')`, and render
`init.path` first. Leave history to Econumo (the starter does not push its own entries). Use
`frame.navigate(to)` only for `/`, `/budget`, `/plan`, `/reports`, `/inbox`,
`/account/<uuid>`; open anything else with `target="_blank"`. Apply `theme` (`light`/`dark`)
and `language` from `init` and their messages.

### 5. Call the API

`contract.md` section 10, `allowed-routes.md`, and the instance's OpenAPI document at
`{issuer}/api/doc.json` for bodies. In short: `GET` for reads, `POST` with JSON for writes;
`Authorization: Bearer`, `X-Timezone: <init.timezone>`; no custom headers beyond
`Content-Type`, `Authorization`, `X-Timezone`, `Idempotency-Key` (CORS); the token works only
from a page on the app's own origin or from a server that sends no `Origin` (any other `Origin`
gets 401); the envelope
`{"success", "message", "data"}`; errors keyed by field in `errors`; no idempotency guard for
apps, so read before repeating a failed write; at most 300 requests per minute per connection
by default (429 with `Retry-After`); no polling loops (every request is in the user's activity
log).

### 6. Launcher text (optional)

At most 40 characters of plain text under the app's sidebar entry:
`frame.setLauncherText(tokens, text)` stores it for every device
(`POST /api/v1/apps/set-app-launcher`) and updates this tab at once. Keep it a short
status ("3 due"), not marketing. Empty text clears it.

### 7. Notifications (only if the shape needs them)

Read `references/notifications.md` in full. Add `"notifications": true`; send with
`{id, text, path?, expiresAt?}` (id and text up to 200 characters, plain text; expiry
`YYYY-MM-DD HH:MM:SS` UTC, 7 days by default, at most 30) and clear with `{id}`; one id per
real-world thing; clear it
when the user has seen or done it; 20 sends and 120 clears per minute per user and app; the
answer is always the same empty success; match the refusal on
`messageCode` `authserver.app_notifications_not_approved`, never on text.

### 8. Settings

There is no settings surface. Econumo's own settings popup for the app (the gear in its header
above the frame, and Settings > Apps) shows access, the notification switches, Open and
Uninstall; the app cannot add to it. Put the app's own preferences in its page, for example
behind a route such as `/preferences` reported with `route`, so Back works.

### 9. Security requirements

- `frame-ancestors` lists the Econumo origin(s) you trust on every page; HTTPS in production.
- Accept shell messages only from `window.parent`, the pinned origin and shaped
  `{econumo: 1, type}`; post only to that origin.
- `issuer` only if canonical and on your allowlist; users keyed by `(issuer, user id)`.
- A new verifier per `authorize`; verifier, code and tokens never in a URL, storage, cookie or
  log; tokens sent only to the issuer that issued them.
- Render Econumo data as text (`textContent`), never as HTML.
- User-installed apps must be on a public https address (Econumo's SSRF guard refuses private
  ones); only an operator-registered app may be private or on loopback.
- Logo: PNG served as `image/png` (with the PNG signature) or SVG served as `image/svg+xml`, on
  the app's origin, at most 64 KB.

### 10. Test against a real Econumo

Follow `references/local-testing.md`. Short version: Econumo needs `ECONUMO_APPS=true` (apps are
off by default) and an `ECONUMO_URL` that is an `https://` origin with no path, or
`http://localhost:<port>` for development, opened in the browser at exactly that address.
Official apps are registered by the operator with
`econumo app:register "<name>" --app-url <app origin>` (the app must already be serving its
manifest); `ECONUMO_APPS_USER_INSTALL` controls whether users may also install apps by address,
which needs a public https address. Then open the app from the sidebar's Apps group, click
Allow, and run the checks in that file.

## Conformance checklist

Go through every item before calling the app done, and say which ones you verified by running
the app and which only by reading the code.

- [ ] Manifest at `/.well-known/econumo.json`: `version` 1, `name`, `access`, `page`; limits and
      path rules hold; `access` is the smallest that covers every route the app calls.
- [ ] Single-instance app: `issuers` lists its Econumo origin(s), and the same origin(s) are in
      `trustedIssuers` and `frame-ancestors`.
- [ ] Every route the app calls is allowed for its scope (`allowed-routes.md`), with the right
      method.
- [ ] The page works when opened at any path it reports (server fallback to the app's HTML).
- [ ] `ready` within 10 seconds of load; works after a full Econumo reload and on a deep link.
- [ ] Reference client (or an equivalent) with `trustedIssuers` set; no message accepted from
      another window or origin.
- [ ] Identity from `get-user-data`, never `init.userId`.
- [ ] Exchange with `redirect_uri` = the app's origin, `client_id` from `init`, no cookies; a
      secret, if any, only on the server.
- [ ] Tokens only in memory or on the server, keyed by issuer; never in URL, storage, cookie
      or log; single-flight refresh; no refresh retried after failure.
- [ ] 401 handled once (renew, retry once), then surfaced; `not_approved` and `not_in_econumo`
      handled.
- [ ] `X-Timezone` sent; no custom request headers; envelope `success` checked; errors shown
      from `message`/`errors`, refusals matched on `messageCode` where the route has one.
- [ ] In-app navigation client-side and reported with `route`; Back works; `navigate` only to
      the allowed destinations; no `target="_top"`.
- [ ] Theme and language followed, from `init` and from their messages.
- [ ] Launcher text at most 40 characters, plain text.
- [ ] Notifications (if any): manifest flag, valid id/text/path/expiry, clear on done, refusal by
      `messageCode`, within the rate limits.
- [ ] `Content-Security-Policy: frame-ancestors <Econumo origin>`; HTTPS in production; logo type
      and size right.
- [ ] Econumo data rendered as text; no tokens or personal data in the app's own logs.
- [ ] Tested in a real Econumo (`local-testing.md` section 5), or stated plainly that it was not.

## Common mistakes

| Mistake | What happens | Do instead |
|---|---|---|
| `ready` and `authorize` sent at script start | first answer lost on the frame's `load` | use the reference client (waits for `load` and `init`) |
| `access: "read"` for an app that reads budgets or the plan | 401 on those routes | `write`, and check `allowed-routes.md` |
| `redirect_uri` with a path or trailing slash | `invalid_grant` | the bare origin, e.g. `https://app.example.com` |
| Tokens in `localStorage` or the URL | leak to other documents and logs | memory, or the app's server |
| Two parallel refreshes with one refresh token | replay, connection revoked | one in-flight refresh shared by all callers |
| Retrying the same refresh after a network error | possible replay | `authorize()` again |
| Looping refresh on every 401 | endless requests, activity log spam | renew once, retry once, then surface |
| Trusting `init.userId` | anyone can frame the app with any id | `get-user-data` after the exchange |
| No `trustedIssuers` | any canonical Econumo origin can drive the app | pin the instance origin |
| Full page reloads for in-app links | new handshake and new connection per click | client-side routing plus `frame.route` |
| Server returns 404 for in-app paths | blank frame on reload or deep link | fall back to the app's HTML |
| Custom request header (e.g. `X-Requested-With`) | CORS preflight fails | only the four allowed headers |
| Expecting an `Idempotency-Key` to dedupe writes | duplicate writes on retry | read before repeating a write |
| Matching translated error text | breaks in other languages | `messageCode`, HTTP status, `errors` keys |
| `"path": ""` in a notification | 400 on `path` | omit `path` |
| App on Econumo's own origin, or a user install on a LAN address | refused | its own public https origin; operator registration for private addresses |
| Econumo in a port-mapped container, app on the host's `localhost` | manifest fetch fails | native Econumo or host networking (`local-testing.md`) |

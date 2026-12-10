# Testing an app against a local Econumo

Derived from the Econumo repository: `docs/apps.md` ("Installing", "Developing locally",
"Browser limits"), `internal/cli/app_commands.go` (`app:register` flags and output),
`internal/authserver/manifest.go` (registration fetches the manifest), `docs/full.env.example`,
`.env.example`, `docker-compose.yml`, `internal/config/config.go` (`ECONUMO_APPS`, default off;
`ECONUMO_APPS_USER_INSTALL`), and the repo `CLAUDE.md`. If this disagrees with `docs/apps.md`
in the Econumo version you target, the doc wins.

## Contents

- The one rule that decides the setup
- 1. Get an Econumo with embedded apps
- 2. Configure it
- 3. Start the app, then register it
- 4. What to click
- 5. What to check
- Troubleshooting

## The one rule that decides the setup

Econumo's SERVER fetches the manifest and logo, and the user's BROWSER loads the frame and makes
the API calls. Both must reach the app at the same origin, and Econumo accepts plain http only on
loopback (`localhost`, `127.0.0.1`, `[::1]`). So for plain-http development, the Econumo process
and the app must share one loopback: run Econumo as a native process on the same machine (or a
container with host networking), never in a container with port mapping (inside it, `localhost`
is the container; `host.docker.internal` is not loopback and plain http to it is refused).
Otherwise serve the app over https.

The browser must open Econumo at exactly `ECONUMO_URL` (not `127.0.0.1` when it says
`localhost`, not a LAN name): apps are offered only in a tab at the issuer's origin, and the app
pins that origin.

## 1. Get an Econumo with embedded apps

Embedded apps are recent. First check that the version you run has them: its `docs/apps.md`
exists and Settings has an Apps page. If no published release has them yet, build from the
source branch that does. Any of these, in order of preference:

- **Release binary** (linux): download `econumo-linux-amd64` (or `-arm64`) from the release, put
  a `.env` next to where you run it, run `./econumo-linux-amd64 serve`. The server reads `.env`
  from the working directory.
- **From source** (needs Go and pnpm; untested here as a recipe): in an Econumo checkout,
  `make web-install && make web-bundle && make go-build`, then `./econumo serve`.
- **Docker with host networking** (linux only; untested here): `docker run --network host
  --env-file .env -v econumo-dev:/app/var/db ghcr.io/econumo/econumo:<tag>`, and run CLI
  commands with `docker exec <container> /app/econumo ...`.

## 2. Configure it

A minimal `.env` for local app development:

```
DATABASE_URL=sqlite:///absolute/path/to/econumo-dev.sqlite
PORT=8181
ECONUMO_URL=http://localhost:8181
ECONUMO_APPS=true
```

- `ECONUMO_URL` must be an `https://` origin with no path, or plain `http://` on loopback. It is
  the issuer: the `trustedIssuers` and `frame-ancestors` value in your app.
- `ECONUMO_APPS=true` turns embedded apps on (off by default).
- `ECONUMO_APPS_USER_INSTALL` decides whether users may install an app by its address (it
  matters only while `ECONUMO_APPS` is on; check `docs/full.env.example` of your version for its
  default). Not needed for local development (you register the app as the operator), and an
  address install needs a public https address anyway.
- Every command (`serve` and the CLI ones) loads `.env` from the working directory; real
  environment variables win over it.
- Create a user: `./econumo user:create "Test User" user@example.test <password>` (CLI users get
  no trial). Sign in at `http://localhost:8181`; if Getting started shows, finish or leave it
  (untested here whether it hides the Apps group).

## 3. Start the app, then register it

Registration fetches the manifest at once, so the app must already be serving
`/.well-known/econumo.json`:

```
python3 serve.py <app-dir> 5173 http://localhost:8181    # serve.py from the skill's assets/, or your own dev server
./econumo app:register "My app" --app-url http://localhost:5173
```

It prints `client_id: <uuid>` (the app id, also `init.clientId`) and
`client_secret: none (public client, PKCE only)`. With `--confidential` it prints a secret once;
keep it on the app's server only. Other commands: `app:list`, `app:show <id>`,
`app:update <id> --refresh` (refetch the manifest now, for example after changing `access`),
`app:update <id> --app-url <origin>` (move), `app:delete <id>`.

An app registered or changed with the CLI may take up to a minute before Econumo answers CORS for
its origin (the server reloads the set at most once a minute). If the first API call from the
frame fails with a CORS error right after registering, wait a minute.

## 4. What to click

1. Reload Econumo. The sidebar has an Apps group with your app (its logo or icon, its name).
2. Click it. The first time, Econumo shows its approval screen instead of the frame (name,
   "Official", the description, what the access means, and the notifications line if the
   manifest asks). Click Allow.
3. The frame loads your page; it must say `ready` within 10 seconds or Econumo shows an error
   with Try again.
4. The gear in Econumo's header opens Econumo's settings popup for the app over the frame;
   closing it (X, Escape or Back) leaves your page exactly as it was, with no new handshake.

## 5. What to check

- The page shows data from `get-user-data` (the real user's name), so the handshake, the
  exchange and an API call all worked.
- Reloading the whole Econumo tab signs the app in again with no prompt.
- An in-app link updates Econumo's URL (`?p=`), Back returns to the previous in-app page, and
  opening that URL fresh loads the frame directly at the deep path.
- Switching Econumo's theme (and language) updates the app without a reload.
- Launcher text appears under the app's sidebar entry.
- Opening the app's page directly in its own tab shows "Open this app inside Econumo" (no
  crash, no request to Econumo).
- After `app:update <id> --refresh` with a changed `access`, the next open shows the approval
  screen again and old tokens answer 401.
- Notifications (if used): a send appears in the Inbox's Apps section and lights the dot; a
  clear removes it. With the permission not yet approved, the send answers 400 with
  `messageCode` `authserver.app_notifications_not_approved`.
- The browser console has no CSP, CORS or `postMessage` errors, and nothing in the console,
  the URL or the network log of your own server contains a token, code or verifier.

## Troubleshooting

| Symptom | Likely cause |
|---|---|
| `app:register` fails to fetch | app not running yet, manifest invalid (see `contract.md` field rules), or Econumo cannot reach the address (container networking) |
| No Apps group in the sidebar | `ECONUMO_APPS` not on, `ECONUMO_URL` not a valid issuer, or the tab is not at exactly `ECONUMO_URL` |
| Frame shows Econumo's error after 10 s | the page never sent `ready` (script error, `ready` before `load` without a later message), or `frame-ancestors` does not list the Econumo origin |
| `init` never resolves | `trustedIssuers` does not equal `ECONUMO_URL` exactly (scheme, host, port) |
| `authorize` times out | the shell got no answer (rate limit, network) or the app sent `authorize` before `init` |
| Token exchange `invalid_grant` | `redirect_uri` is not exactly the app origin, wrong verifier, code reused or older than 2 minutes |
| API call 401 right after exchange | route not allowed for the token's scope (`allowed-routes.md`), or an `Origin` other than the app's |
| CORS error on `/api/v1/...` | CLI registration not picked up yet (wait a minute), or a custom request header outside the allowed list |
| Logo missing | wrong `Content-Type`, PNG without its signature, over 64 KB, or not on the app's origin |

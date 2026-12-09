# Import bridges

Status: design, awaiting approval.

## Intent

Issue #579 asks to merge a Monobank sync written in a fork. Econumo does not take bank
connectors into this repository (unreviewable third-party code that would also ship in the
cloud binary), and the cloud must not hold users' bank tokens: Monobank's personal token is
for the holder's own data.

Self-hosters should still be able to use such connectors. The route: a connector is a small
separate HTTP service, a **bridge**, that speaks the SimpleFIN protocol Econumo already
consumes. The operator lists the bridges of an installation in one setting, and Econumo
shows each as its own import provider next to SimpleFIN.

## Decided in the conversation

- Bank connectors live outside this repository. A dedicated repository will hold an example
  connector and, in its README, the list of community ones.
- Bridges reuse the SimpleFIN protocol; Econumo's SimpleFIN client is the one implementation.
- The operator defines the bridges in an env setting as named addresses, for example
  `Monobank=http://localhost:8192,Citybank=http://localhost:8193`; Econumo shows one section
  per bridge, like SimpleFIN's.
- The address is the operator's choice: plain `http://` and private addresses are allowed for
  every listed bridge.
- Having to run the bridge somewhere is accepted. In-process plugins (`.so`, WebAssembly)
  were considered and set aside.
- Every bridge has what SimpleFIN has: its own connect flow, account mapping, sync, import
  history and disconnect.
- One passphrase per user covers SimpleFIN and every bridge: a user who has set it up once
  is never asked to create another, and unlocking once on a device unlocks them all.
- The example bridge repository is part of this work.
- SimpleFIN and bridges run on the same code, backend and UI: one implementation, with
  SimpleFIN as one instance of it. No copied client, parser, screen or hook.

Everything else in this document is the designer's call unless marked otherwise.

## Goals

- An operator adds a bridge with one setting and no code; each user of the installation then
  connects their own bank through it with the SimpleFIN flow (setup token, passphrase,
  account mapping, sync, history, disconnect).
- Several bridges work side by side, with and without SimpleFIN.
- A bridge provider talks only to its configured address.
- With the setting empty (the default, and the cloud) nothing changes: no route, no UI.

## Non-goals

- Several connections to one bridge for one user.
- Bridges in the onboarding Connect step.
- A real bank connector. The example bridge serves made-up data.
- Protocol fields beyond SimpleFIN's.
- New limits on what a bridge may return (the 16 MiB body cap stays); the rules for bridge
  authors go in the guide.
- Changing SimpleFIN's own network rules or `ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS`.

## Anti-goals

- No bank-specific code, name or logo in this repository.
- A bridge credential (setup token, access URL) never reaches a host other than that
  bridge's configured address.
- Enabling bridges never switches on anything of a disabled SimpleFIN.
- A bridge's name never appears in analytics.

## Constraints from the existing system

- One source per `(user, provider)`, enforced in `imports.Service.CreateSource` only. Sync,
  account listing, links, queue, runs and deletion are keyed by source id; the client and the
  parser are picked by `src.Provider`.
- `claim-setup-token` has no provider and uses the SimpleFIN claimer. The five pull routes
  are mounted only while SimpleFIN is on. `server.go` registers the SimpleFIN client and
  parser even when SimpleFIN is disabled; only the missing routes keep it unreachable.
- `Service.enabledSources` and `CreateSource` use a denylist (`disabled`), so an unknown
  provider counts as enabled.
- The SimpleFIN client refuses `http://` and, without `ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS`,
  non-public addresses; the guard is per client. It refuses redirects only on the client it
  builds itself.
- The access URL is encrypted in the browser under one passphrase-wrapped key per user; the
  server stores ciphertext and receives the plaintext URL in sync and list request bodies.
- `/econumo-config.js` is public and belongs to the page's server, which is not always the
  API server.
- Analytics events carry `provider`; `scrubbedPage` templates UUIDs only.

## Approaches

1. **Named bridges in a setting, each its own provider (chosen).** Keeps one source per
   provider, so no migration and the SimpleFIN screens only take the provider as a parameter.
   The operator decides which bridges exist; trust is per address.
2. **One generic "custom bridge" provider with several user-defined connections.** Users add
   addresses themselves. Needs multi-source screens and lets any user make the server call
   any address, so it needs the SSRF guard and cannot allow `http://`.
3. **Point the existing SimpleFIN slot at a bridge.** No change at all, but one bank per
   user, HTTPS only, and it takes the slot of the real SimpleFIN Bridge.
4. **In-process plugins.** Removes the extra service, at the price of a plugin runtime and a
   host interface to maintain. Set aside.

Dmitry proposed and picked 1.

## Design

### Setting

`ECONUMO_IMPORT_BRIDGES`, empty by default. Comma-separated `Name=URL` entries.

- **Name**: 1-32 characters, ASCII letters, digits, spaces and dashes, starting with a
  letter or digit. Shown to users as written.
- **Id**: the name lowercased with spaces turned into dashes. Ids are unique.
- **URL**: an origin. Scheme `http` or `https`, a host, an optional port; no user, password,
  path (other than `/`), query or fragment. Two entries may not share an origin.
- At most 20 entries.
- Any violation fails boot with a message naming the entry's position, never its URL.
- Documented in `docs/full.env.example`. Not changed by desktop mode.

The provider string stored in `import_sources.provider` and `import_runs.provider` is
`bridge:<id>` (both columns are TEXT). Renaming a bridge therefore makes a new provider: the
old connection is hidden and the user connects again. The guide says to keep names stable.

### Enabled providers

One positive registry replaces the denylist: a provider is enabled when it is registered as
enabled at wiring time (`apple-wallet`, `simplefin`, each `bridge:<id>`). `CreateSource`,
`enabledSources`, `ClaimSetupToken`, `pullSource` (list and sync) and the ingest check all
ask it. A source whose provider is not enabled is hidden from `get-source-list` and refused
by claim, list, sync and by the queue replay in `LinkAccount`, with the existing
`import.provider_unsupported` error; its data stays. A disabled SimpleFIN's client and parser
are not registered at all.

`model.CreateImportSourceRequest.Validate` accepts any provider of the shape `bridge:<id>`
and applies the pull rules (`v1:` prefix, length cap) to it; whether that bridge exists is
the service's check.

### Routes

- The five pull routes are mounted when SimpleFIN or at least one bridge is enabled.
- `claim-setup-token` takes an optional `provider`; absent means `simplefin`, which is
  refused when SimpleFIN is off.
- New `GET /api/v1/import/get-bridge-list`, always mounted, authenticated: the configured
  bridges as `[{ "provider": "bridge:monobank", "name": "Monobank" }]` in the setting's
  order, `[]` when none. The address is not returned. It is not a `read`-scope path.
- Nothing else changes: readonly callers get 402 on the POSTs as today, `ingest` tokens 401.

### Bridge client

Each bridge gets its own `simplefin.Client`, built with a new option carrying its origin:

- **Scheme**: the bridge's own (`http` allowed when configured so).
- **Origin check before any request**: the claim URL decoded from the setup token, the access
  URL the claim returns, and the access URL of every list and sync must have the configured
  scheme, host (case-insensitive) and effective port. The claim URL must carry no user,
  password or fragment. A mismatch is `import.setup_token_rejected` on claim and
  `import.access_url_invalid` otherwise, and no request is sent.
- **Transport**: its own, with no environment proxy; the dialer connects only to the
  configured `host:port` and applies no public-address check (the operator chose the
  address). TLS verification is the default for `https`. Redirects are refused, including on
  an injected client.

The SimpleFIN client keeps today's behaviour, plus refusing redirects on an injected client.

**One implementation.** `internal/imports/simplefin` stays the single protocol package:
one `Client` type, one `Parser`, one set of tests. SimpleFIN and each bridge are instances
of that `Client` that differ only in their network policy, passed as options (SimpleFIN:
https, any public host, or private ones with `ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS`; a bridge:
its configured origin). Claim, fetch, error mapping and parsing have no per-provider branch.
Wiring registers the instances in one loop over a list of pull providers, SimpleFIN first.

### Source creation and the passphrase key

- `CreateSource` takes the user row lock before its read, so two concurrent connects cannot
  insert two sources for one provider. (If the imports feature has no port for that lock
  yet, the builder adds one, wired in `internal/server`.)
- A user now can hold several encrypted credentials under one key, so replacing the key
  (the "forgot passphrase" path) must not strand the others:
  - the connect form claims the setup token first and replaces the key only after the claim
    succeeded;
  - `set-credential-key`, when it replaces an existing key, clears `credential_ciphertext` of
    the user's other pull sources in the same transaction. Those sources then read as "not
    connected" and ask for a new setup token; their mappings and history stay. The dialog
    that confirms the replacement says so.

### SPA

- Types: `ImportProvider` admits `bridge:${string}`; helpers `isPullProvider` (anything but
  `apple-wallet`) and `isBridgeProvider`.
- `useBridges()` reads `get-bridge-list` (query key `importBridges`).
- **Settings**: one row per bridge under SimpleFIN's, titled with the bridge name.
- **Routes** `/settings/bridges/:bridge`, `/settings/bridges/:bridge/history` and
  `/settings/bridges/:bridge/history/:id`, mounted always; an unknown `:bridge` goes back to
  Settings. `scrubbedPage` templates the segment to `:bridge`.
- **One set of screens.** The SimpleFIN page, connect form, unlock form, history page and
  run page become provider-neutral components (renamed accordingly) driven by a small
  descriptor: provider, display name, route base, and optional extras. SimpleFIN is one
  descriptor (its existing paths `/settings/simplefin...` keep working, plus its link to the
  SimpleFIN Bridge site as an extra); each bridge is another. The hooks, queries, sync and
  crypto code are shared the same way. No component or hook exists in two variants.
- **One set of texts** (Dmitry's rule). The existing 55 `imports.simplefin.*` strings are
  reused as they are: the literal `SimpleFIN` in them (12 strings in `en`) becomes a `{name}`
  placeholder, filled with `SimpleFIN` or the bridge's name, in all 11 catalogues. Nothing
  is reworded and no parallel bridge namespace is added. "SimpleFIN Bridge" becomes
  "{name} Bridge", which reads correctly for both ("Monobank Bridge is a third-party
  service"). The one SimpleFIN-only string is `connect.token_help` (the steps on the
  SimpleFIN Bridge site, agreed as different): bridges show one new string in its place,
  `connect.token_help_bridge`, "Copy the setup token from {name} Bridge. A token can be used
  once." SimpleFIN's rendered texts stay identical.
- The credential-holding page is keyed by provider so nothing carries over when moving
  between two providers. The secure-context rule and the offline behaviour are unchanged.
- **Everything that today tests `provider === 'simplefin'`** treats every pull provider
  alike: the sidebar sync and the Data page (which sync all pull sources), Inbox sync
  problems and their link (to the source's own page), `MapAccountDialog` wording, the locked
  Data page's target, run breadcrumbs.
- **Analytics**: the `provider` property is `bridge` for every bridge. No new event: the
  actions are the existing connect, disconnect, map and sync.

### Docs

- `docs/import-bridges.md`: for operators (the setting, Docker Compose sidecar example, that
  `http://` sends the setup token and bridge password in clear text over that network) and
  for bridge authors (the two endpoints, the JSON Econumo reads, stable ids, one setup token
  and one bank feed per user, single-use tokens, single-user bridges).
- `docs/full.env.example`, `docs/regression-test-plan.md` (a "Imports — Bridges" section, 📱
  markers), `CLAUDE.md` (Configuration and Transaction import), Swagger.

### Example bridge repository

A new repository, `econumo/bridge-example` (created private; Dmitry makes it public), MIT,
Go with the standard library only, so a connector author can lift code from the Monobank
fork. It is both the reference for the protocol and the template to copy.

- **Layout**: `bridge/` (the protocol server: claim, accounts, credentials; nothing
  bank-specific), `connector/` (the interface an author implements: list accounts, list
  transactions of an account in a date range), `example/` (a connector returning
  deterministic made-up accounts and transactions for a fictional bank), `cmd/bridge`.
- **Profiles**: the bridge's config file lists profiles, each one person's bank settings
  (for a real connector: that person's bank token). `bridge token <profile>` prints a
  single-use setup token bound to that profile; claiming it mints an access credential for
  that profile only, stored hashed in the bridge's data file. `bridge revoke <profile>`
  drops its credentials. So two Econumo users on one bridge never read each other's bank.
- **Protocol**: `POST /claim/<token>` answers the access URL as text (403 once used or
  unknown); `GET /accounts` with Basic auth honours `start-date`, `end-date` and
  `balances-only`, answers 403 for a bad credential. `BRIDGE_URL` is the address Econumo
  reaches it at and is what setup tokens and access URLs carry.
- **Packaging**: Dockerfile, a Compose example with Econumo and
  `ECONUMO_IMPORT_BRIDGES=Example=http://bridge:8192`, GitHub Actions running `go vet` and
  `go test`.
- **README**: what a bridge is, quick start, writing a connector, the protocol rules from
  `docs/import-bridges.md`, the security notes, and the "Community bridges" list (empty).
- **Acceptance**: the example bridge, run locally, connects to this branch's Econumo through
  `ECONUMO_IMPORT_BRIDGES` and completes connect, mapping, sync, history and disconnect for
  two bridges at once.

## Tests

- Config: valid lists, every rejected shape, the error never containing the URL.
- Client: origin mismatch on claim URL, claim response and access URL sends zero requests;
  redirects refused; `http` and a private address work for the configured origin only.
- `server.BuildAPI` wiring for four setups: neither, SimpleFIN only, bridges only, both.
  With bridges only, an omitted `provider` and a pre-existing SimpleFIN source are refused.
- A removed bridge's source: hidden, claim/list/sync/replay refused, data kept.
- Two users on one bridge; one user on two bridges, including the key replacement clearing
  the other credential.
- Concurrent `create-source` on PostgreSQL leaves one row.
- apiparity: scenarios for `get-bridge-list` and a bridge connect and sync; goldens
  regenerated and inspected. SimpleFIN's existing scenarios unchanged.
- SPA: settings rows, both bridges' pages, switching between them, Inbox sync problem link,
  sidebar sync covering bridges, analytics property and scrubbed path, all 11 catalogues.

## Left to the builder

- Names of the new Go option, config field and helper functions.
- The new names of the provider-neutral components.

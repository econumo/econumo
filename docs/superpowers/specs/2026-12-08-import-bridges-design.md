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
  connects their own bank through it with the SimpleFIN flow (a token, passphrase,
  account mapping, sync, history, disconnect).
- Several bridges work side by side, with and without SimpleFIN.
- A bridge provider talks only to its configured address.
- With the setting empty (the default, and the cloud) no bridge row appears and the one new
  read answers an empty list. SimpleFIN users see three changes, all fixes: the extra
  sentence on the "forgot passphrase" choice, a retry after a failed key read, and queued
  rows of a bank connection reading "Account not mapped" and "Bank amount" where they said
  "Card" (wording written for Apple Wallet).

## Non-goals

- Several connections to one bridge for one user.
- Bridges in the onboarding Connect step.
- A real bank connector. The example bridge serves made-up data.
- Protocol fields beyond SimpleFIN's.
- New limits on what a bridge may return (the 16 MiB body cap stays); the rules for bridge
  authors go in the guide.
- Changing SimpleFIN's own network rules or `ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS`.
- Bridges in the packaged desktop app: its launcher clears every `ECONUMO_*` variable
  (`cmd/desktop/datadir.go`), so the setting never reaches it. Unchanged.
- Guarding one user's two devices racing through first-time passphrase setup: one
  connection ends up asking to be reconnected, as with SimpleFIN today.
- Guarding a form against the app being switched to another server while it is open. A
  server the user points the app at receives what they then submit, as with every form.

## Anti-goals

- No bank-specific code, name or logo in this repository.
- Econumo never sends what was entered for a bridge, or that bridge's access URL, to a host
  other than that bridge's configured address.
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

- Entries are split on `,`, name and URL on the first `=`; spaces around either are
  trimmed. An empty entry (a doubled or trailing comma) fails boot.
- **Name**: 1-32 characters, ASCII letters, digits, spaces and dashes, starting with a
  letter or digit. Shown to users as written.
- **Id**: the name lowercased with spaces turned into dashes, so it matches
  `[a-z0-9][a-z0-9-]{0,31}`. Ids are unique. Request validation uses the same grammar.
- **URL**: an origin. Scheme `http` or `https`; a host that is a DNS name or an IP literal
  (no trailing dot, no IPv6 zone); an optional port 1-65535; no user, password, query or
  fragment, and no path other than `/`. Two entries may not share an origin.
- **Origin** means the triple (scheme, lowercased host, effective port), where a missing
  port is 80 for `http` and 443 for `https` and IP literals compare by value. This one
  comparison serves the setting's uniqueness check and every check under Bridge client.
- At most 10 entries.
- Any violation fails boot with a message naming the entry's position, never its URL.
- Documented in `docs/full.env.example`.

The provider string stored in `import_sources.provider` and `import_runs.provider` is
`bridge:<id>` (both columns are TEXT). Renaming a bridge therefore makes a new provider: the
old connection is hidden and the user connects again. Putting the old name back brings the
old connection back with its mappings and history. A name therefore stands for one feed:
the guide tells operators to keep names stable and, when an entry is pointed at a different
bank, to pick a name with a different id (`City Bank` and `City-Bank` share one), because a reconnect under the same name keeps the mappings and
the already-seen ledger. Renaming without losing connections, and removing a bridge's
connections for good, are CLI commands (below).

### Enabled providers

One positive registry replaces the denylist: a provider is enabled when wiring registered
it as enabled. Wiring (`internal/server/services.go`) derives the set from config, also when
`Seams.ImportProviders` supplies test clients:

- `apple-wallet`: unless `AppleWalletDisabled` (desktop mode). Parser and push route only.
- `simplefin`: unless `SimpleFINDisabled`. Client and parser are registered only then.
- each `bridge:<id>`: client and the same parser.

Every caller of today's `disabled` map moves to it: `CreateSource`, `enabledSources` (source
list and queue list), `requireEnabled` (`RetryEvent`, `ReimportLink`, `ImportQueuedEvent`),
plus `ClaimSetupToken`, `pullSource` (list and sync) and `LinkAccount`, which checks before
it changes a mapping or replays the queue. A source whose provider is not enabled is hidden
from the lists and refused by those operations with the existing
`import.provider_unsupported` error; its data stays. Apple Wallet ingest keeps its own
route-level switch.

`model.CreateImportSourceRequest.Validate` accepts any provider of the shape `bridge:<id>`
and applies the pull rules (`v1:` prefix, length cap) to it; whether that bridge exists is
the service's check.

### Routes

- The five pull routes are mounted when SimpleFIN or at least one bridge is enabled.
- `claim-setup-token` takes an optional `provider`; absent or empty means `simplefin`,
  which is refused when SimpleFIN is off.
- New `GET /api/v1/import/get-bridge-list`, always mounted: the normal envelope with
  `data.items` = `[{ "provider": "bridge:monobank", "name": "Monobank" }]` in the setting's
  order, `[]` when none. The address is never returned. Access: a `full`-scope token gets
  200 whether the account is full or `readonly`; no token, `read`, `ingest` and `mcp` tokens
  get the frozen 401.
- Nothing else changes: a `readonly` account gets 402 on the mounted pull POSTs (account
  listing included) as today, `ingest` tokens 401 outside wallet ingest.

### Bridge client

Each bridge gets its own `simplefin.Client`, built with a new option carrying its origin:

- **Scheme**: the bridge's own (`http` allowed when configured so).
- **A bridge speaks SimpleFIN's exchange** (Dmitry's rule): connecting trades a setup token
  for an access URL through the claim request, exactly as with SimpleFIN, so Econumo's
  claim code is the same for both. A bridge implements the two SimpleFIN endpoints Econumo
  uses (claim and accounts), not the whole SimpleFIN server specification.
- **What the user pastes.** If the value decodes (Base64) to a URL, it is a standard setup
  token: used when that URL is on the bridge's origin, rejected otherwise. Any other value
  is the bare token the operator set in the bridge, claimed at `<origin>/claim/<value>`.
  This is the one bridge-only convenience, and it follows from the option that pins the
  origin.
- **Origin check before any request**: the claim URL, the access URL the claim returns, and
  the access URL of every list and sync must be on the bridge's origin (as defined under
  Setting). The claim URL must carry no user, password or fragment; an access URL must
  carry no query or fragment.
  - A setup token or request access URL off-origin: `import.bridge_token_rejected` (claim) or
    `import.access_url_invalid` (list, sync), and **no request is sent**.
  - A claim that answers an off-origin access URL: one POST went to the bridge, nothing goes
    to the returned host, and the error is `import.provider_unavailable` (as for any
    unusable claim answer today).
- **Transport**: a bridge instance always builds its own and takes no injected client: no
  environment proxy; requests go to the configured host and port by name, so DNS, the
  `Host` header and the TLS server name are the operator's; no public-address check (the
  operator chose the address); default TLS verification for `https`; redirects refused.
  Tests reach it through `httptest` servers and a dial hook that records and redirects
  connections.

The SimpleFIN client keeps today's behaviour, plus refusing redirects on an injected client.

**One implementation.** `internal/imports/simplefin` stays the single protocol package:
one `Client` type, one `Parser`, one set of tests. SimpleFIN and each bridge are instances
of that `Client` that differ only in their network policy, passed as options (SimpleFIN:
https, any public host, or private ones with `ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS`; a bridge:
its configured origin). Claim, fetch, error mapping and parsing have no per-provider branch.
Wiring registers the instances in one loop over a list of pull providers, SimpleFIN first.

### Source writes and the passphrase key

One passphrase-wrapped key per user covers SimpleFIN and every bridge (Dmitry's rule):
whoever has a key is only ever asked to unlock it, and one unlock per device serves all.
The server-side key API does not change. What changes is that a user can now hold several
credentials under that key, so losing or replacing it must never destroy anything silently:

- **Nothing is cleared on a key replacement.** A credential encrypted under an older key
  simply cannot be decrypted; the page of such a source already shows the reconnect form in
  that case, and that stays the one recovery path. Sync-all skips such sources.
- **The "forgot passphrase" choice** gains one sentence (a new string): every bank
  connection will need to be connected again. The checkbox stays and can be unticked (which
  empties the passphrase fields and drops a prepared key); the sentence shows and the button
  reads "Set new passphrase and connect" only while it is ticked.
- **What a page holds in memory is bound to what it was made from.** The decrypted access
  URL and the account list are kept per (source id, ciphertext, key); when any of them
  changes while the page stays open (a reconnect or key change elsewhere), they are dropped
  and derived again, or the reconnect form shows.
- **Order in the connect form**: claim the setup token first; only after a successful claim
  replace the key (when the user chose to), then save the source. A claimed access URL is
  kept in the form's memory so a failed save can be retried without another token.
- **A failed key read is not "no key".** `useImportKey` reports an error state when the key
  request failed and nothing is cached; the forms offer retry, never "create a passphrase".
- **`CreateSource` takes the user row lock** before its first read, in its transaction, so
  two concurrent connects cannot insert two sources for one provider. The imports feature
  declares the small lock port; `internal/server` wires the user feature's existing
  implementation. Sources doubled before this change (none known) keep today's behaviour:
  the oldest is the one reconnect updates.
- **Sync and reconnect each write only their own columns**, on both engines: closing a sync
  writes `updated_at` and, unless the run failed, `last_synced_at`, as today (run status
  stays on the run row); a reconnect
  writes `credential_ciphertext`, `name` and `updated_at`. So neither can put the other's
  old value back.
- **Errors name the provider.** `errors.import.setup_token_rejected`, `provider_unavailable`
  and `access_url_invalid` name SimpleFIN today; the word becomes `{name}` there too, and
  the errors carry the provider's display name as a message parameter (`SimpleFIN` for
  SimpleFIN, so its messages read as today). The error renderers pass message parameters
  for these statuses. A bridge's rejected token answers its own code,
  `import.bridge_token_rejected` ("{name} did not accept this token. Check that you copied
  the current token for {name}."): a bridge token is set by its operator and is not one-use.

### SPA

- Types: `ImportProvider` admits `bridge:${string}`; helpers `isPullProvider` (anything but
  `apple-wallet`) and `isBridgeProvider`.
- `useBridges()` reads `get-bridge-list`. Its query key includes the API base address, so
  a list from one server is never shown for another, and the request goes to that same
  address. A 404 (an older server) counts as no bridges; any other failure while online is
  an error state with retry.
- A bridge's display name always comes from this list, not from the stored source name.
- **Settings**: one row per bridge under SimpleFIN's, titled with the bridge name.
- **Routes** `/settings/bridges/:bridge`, `/settings/bridges/:bridge/history` and
  `/settings/bridges/:bridge/history/:id`, mounted always. `:bridge` is the id without the
  `bridge:` prefix. While the bridge list loads the page shows its loading state; offline
  with nothing cached, the offline notice; an id absent from a successfully loaded list
  goes back to Settings.
- **A run opens under its own provider.** The run page compares the run's provider with the
  route's; a mismatch redirects to the run's own page (SimpleFIN's existing URLs included),
  to the Apple Wallet page for a wallet run, and to Settings when its provider is not
  available.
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
  `connect.token_help_bridge`, "Paste the token set for {name}. If someone else runs it, ask them for the token.", and no Base64 placeholder. SimpleFIN's rendered texts stay identical.
- The credential-holding page is keyed by provider so nothing carries over when moving
  between two providers. The secure-context rule and the offline behaviour are unchanged.
- **Everything that today tests `provider === 'simplefin'`** treats every pull provider
  alike: Inbox sync problems and their link (to the source's own page), `MapAccountDialog`
  and Inbox queue wording, the locked Data page's target (the page of the source whose button was pressed),
  run breadcrumbs.
- **Sync** on the Data page is one "Sync {name}" button per connected pull source (the
  existing string with the name as a variable). The sidebar sync covers every source with a
  credential this device can decrypt, when any pull provider is enabled. The ten-minute
  sidebar rule and the time of the last attempt are kept per source; a pass takes sources
  by oldest attempt first and stops quietly when the server answers 429 (a sync with no
  answer from the server is not an attempt and the pass goes on), so the ones left
  out go first next time even when earlier ones keep failing (the default allowance is 10
  syncs per 15 minutes; SimpleFIN plus 10 bridges is 11).
- **Analytics**: the `provider` property is `bridge` for every bridge on connect,
  disconnect, map, remap and unmap. `scrubbedPage` templates the bridge segment
  (`settings/bridges/:bridge/...`), which covers `$path` on every event; page views pass
  the same templated path as the SDK's pathname argument, so moving straight from one
  bridge's page to another's counts as one view (accepted). No new event.

### Docs

- `docs/import-bridges.md`.
  - For operators: the setting; a Docker Compose sidecar example; that `http://` sends the
    bridge's token in clear text over that network; that the origin (the claim path
    comes from what is pasted)
    must be dedicated to the bridge; names stand for one feed; disconnecting in Econumo
    deletes the connection's mappings and import history there and does not revoke anything
    at the bridge or the bank; two feeds mapped to one Econumo account are matched against
    each other like any two import sources.
  - For bridge authors: the two endpoints and the JSON Econumo reads; the claim needs the
    bridge's token, which its operator owns, and accounts need the access password the
    claim returned; the token is at least 32 characters from `[A-Za-z0-9._~-]`, so it is
    one URL path segment that needs no escaping (Econumo trims what the user pastes and
    path-escapes it once); one bridge instance serves one person's feed, so whoever holds its
    token reads that feed; account ids stable, with no leading, trailing or repeated
    spaces, and unique ignoring case; transaction ids stable, with no surrounding spaces,
    and unique within an account; rows inside the requested dates; responses under 16 MiB;
    no secrets in any response or error text other than the claim's access URL; how it
    differs from full SimpleFIN (two endpoints only, a repeatable claim, `http` allowed).
  - The maintenance order for the CLI commands (below).
- `docs/full.env.example`, `docs/regression-test-plan.md` (a "Imports — Bridges" section, 📱
  markers), `CLAUDE.md` (Configuration and Transaction import), Swagger.

### CLI

Three commands in `internal/cli` (`bridge_commands.go`), in the `resource:action` form. They
work on stored data, for every user at once, and take bridge names as written in the
setting (the id is derived the same way).

- `bridge:list`: one line per bridge found in the setting or in stored connections: name or
  id, whether it is in the setting, and the number of connections. A stored provider absent
  from the setting reads `not configured`.
- `bridge:rename <old> <new>`: moves every connection from `bridge:<old id>` to
  `bridge:<new id>` (`import_sources.provider`, `import_runs.provider`, and the stored
  source name) in one transaction, keeping mappings, history, the already-seen ledger and
  credentials. Refused when `<new>` is not a valid name, when both names derive the same id
  (only the setting needs changing then), when no connection has the old id, or when any
  connection already has the new id. It prints the number moved.
- `bridge:delete <name>`: deletes every user's connection to that bridge with the same
  effect as Disconnect in the app (mappings, queue and import history go; imported
  transactions stay). Refused while the name is in the setting the command itself reads. It
  prints the number of connections it will delete and needs `--force` to do it.

The CLI cannot see what a running server loaded at start, so both commands print, and the
guide gives, the order. Rename: stop the server, run the command, change the name in the
setting, start the server. Delete: stop the server, remove the entry from the setting, run
the command, start the server. A rename onto a name already listed with a different
address leaves credentials that address rejects; the guide says to rename only the same
bridge.

Neither command talks to a bridge. Documented in `docs/import-bridges.md` and in
`CLAUDE.md`'s command list.

### Example bridge repository

A new repository, `econumo/bridge-example` (created private; Dmitry makes it public), MIT,
Go with the standard library only, so a connector author can lift code from the Monobank
fork. It is both the reference for the protocol and the template to copy.

- **Small on purpose**: one Go package, standard library only, about 300 lines without
  tests, so an author reads all of it in one sitting.
  - `connector.go`: the only file an author replaces. Two functions: list accounts, and
    list an account's transactions in a date range. Here they return deterministic made-up
    data for a fictional bank.
  - `main.go`: the two endpoints and the token check. Nothing bank-specific.
  - No subcommands and no flags: the program only serves.
  - Two settings: `BRIDGE_TOKEN` and `PORT` (default 8192).
- **One bridge, one feed, one operator-owned token** (Dmitry's rule). The operator sets
  `BRIDGE_TOKEN` (at least 32 characters, all from the URL-unreserved set
  `[A-Za-z0-9._~-]`; the bridge refuses to start otherwise) next to
  the connector's own settings, such as the bank token, and pastes the same value into
  Econumo. There are no profiles, no stored tickets and no data file. Changing
  `BRIDGE_TOKEN` cuts every connection off. A second person's bank is a second bridge
  instance with its own entry in `ECONUMO_IMPORT_BRIDGES`.
- **Protocol**: SimpleFIN's two endpoints, exactly what
  `internal/imports/simplefin/client.go` sends and reads.
  - Claim: an empty `POST /claim/<BRIDGE_TOKEN>`. 200 with the access URL as plain text,
    the address the request came to (its `Host` header; scheme `https` when the request
    arrived over TLS or carries `X-Forwarded-Proto: https`, else `http`) with user `bridge`
    and an access password, and no path ending in `/accounts` (Econumo appends
    `/accounts`). Econumo checks that address against the configured origin. The access password is not `BRIDGE_TOKEN`
    but a value derived from it (an HMAC), so the exchange is real and nothing is stored;
    the claim can be repeated. 403 for a wrong token.
  - Accounts: `GET /accounts` with Basic auth carrying that access password.
    `balances-only=1` for the account list; `start-date` and `end-date` in Unix seconds, the
    end exclusive. 403 for a wrong credential (Econumo treats 401 and 403 as "reconnect",
    anything else non-2xx as a temporary outage). The JSON is the document of the guide.
  - Comparisons are constant-time.
  - The README shows how to make a standard setup token for other SimpleFIN clients, and
    notes that a TLS-terminating proxy in front must send `X-Forwarded-Proto`.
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
- Client: the origin table (case, default and explicit ports, IPv4 and bracketed IPv6
  literals, rejected trailing dot and zone); an off-origin setup token or access URL sends
  zero requests; an off-origin claim answer means one POST and nothing to the other host;
  a bare token is claimed at the bridge's own claim path;
  redirects refused, also with an injected client; `http` and a private address work for
  the configured origin only; no environment proxy.
- `server.BuildAPI` wiring for four setups: neither, SimpleFIN only, bridges only, both.
  With bridges only, an omitted `provider` and a pre-existing SimpleFIN source are refused.
- A removed bridge's source: hidden, claim/list/sync/retry/reimport/link refused, data
  kept; back when the name returns. Desktop mode with a bridge and an old wallet source.
- `get-bridge-list` access matrix; `readonly` 402 on the pull POSTs.
- Two users on one bridge; one user on two bridges.
- CLI: list with configured and not-configured bridges; rename moving sources and runs of
  several users and each refusal; delete refused while configured, dry print without
  `--force`, and its effect equal to a disconnect; both engines.
- Concurrent `create-source` on PostgreSQL leaves one row; a sync closing during a
  reconnect keeps the new credential.
- apiparity: scenarios for `get-bridge-list` and a bridge connect and sync; goldens
  regenerated and inspected. SimpleFIN's existing scenarios unchanged.
- SPA: settings rows, both bridges' pages, switching between them; one unlock serving
  SimpleFIN and two bridges; a source under an old key shows reconnect and is skipped by
  sync-all; failed key read offers retry; claimed URL survives a failed save; run opened
  under the wrong provider redirects; unknown bridge id; Inbox sync problem link; sync-all
  order and the 429 stop; analytics property and both path arguments; all 11 catalogues.

## Left to the builder

- Names of the new Go option, config field and helper functions.
- The new names of the provider-neutral components.

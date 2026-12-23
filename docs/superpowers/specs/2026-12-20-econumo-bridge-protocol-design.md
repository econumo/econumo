# Econumo bridge protocol

Status: design approved 2026-12-22. Simplified the same day (three requests instead of five, one
number instead of checkpoint ids, no separate revocation field) after a review of every ZenPlugins
connector ("Connector types"); that revision waits for approval. Step 1 plan: `docs/superpowers/plans/2026-12-22-econumo-bridge-protocol-step-1.md`.

## Intent

Econumo cloud users should be able to import from many banks without paying an aggregator
(SimpleFIN is a paid subscription), and without Econumo holding their bank credentials.

Today's bridges (`docs/import-bridges.md`) cannot be offered in the cloud: one bridge
instance serves one person, so the cloud would need a bridge per user per bank, and a
bridge's bank login sits in its own environment. They also cannot sign in to a bank that
asks for an SMS code or another second step (issue #646).

The answer is one Econumo-owned protocol that every bank integration speaks. A bridge is a
separate service that serves every user of an instance and many services (banks,
aggregators); Econumo asks each bridge what it offers, shows it, draws the sign-in forms the
bridge asks for, and imports what comes back. The bank connection itself (credentials,
session, tokens) is kept sealed on the user's device. Bridges and providers live in one
public AGPL-3 monorepo that anyone can contribute to. Connectors come from several sources:
ZenPlugins (github.com/zenmoney/ZenPlugins, 104 community connectors, GPL-3) is one of them,
used as it is; others are written for Econumo directly and contributed to the monorepo. A
bridge kept elsewhere works too, as long as it speaks the protocol.

The protocol ships now as an addition. In v2 Econumo drops its built-in provider code
(SimpleFIN and SimpleFIN-style bridges) and speaks only this protocol.

## Decided in the conversation

- Integrations run as bridges: services Econumo calls. Running connectors on the user's
  device and offering only official read-only APIs were set aside.
- Sign-in, every second step included, happens in Econumo's UI. Econumo draws its own forms
  from the fields a bridge asks for (a password field has a show/hide eye); a bank's own page
  opens in a new tab only when the bank allows sign-in nowhere else. No command line.
- Bank login and password may be typed into Econumo; the concern is the second factor and
  leaks.
- Reusing ZenPlugins connectors is acceptable, **as they are**: the ZenMoney bridge clones the
  upstream repository at a pinned commit, builds it with its own tooling and embeds the
  result. No fork, no patches, no edited copies of its files. One exception: the empty OAuth app
  details a connector ships in its `config.json` are filled in (see ZenMoney bridge).
- **One protocol for everything.** In v2 Econumo holds no provider code; SimpleFIN becomes a
  bridge. Until then the protocol is added beside today's code. Breaking compatibility in v2
  is accepted.
- **Econumo is the hub.** It connects to each bridge directly and merges their service
  lists; there is no separate main bridge. Bridges speak the Econumo protocol.
- **Econumo asks each bridge which services it supports** and shows them, so a bridge can add
  or change services without Econumo being redeployed.
- **Bridges are separate code, in one public AGPL-3 monorepo with many providers and
  bridges, open to contributions.** Any deployment can run them: the cloud runs only its own bridges, self-hosters run theirs next to their instance.
  No instance uses another's bridge.
- **Credentials are stored on the client only, for every provider, SimpleFIN included**: the
  bank connection is sealed and kept only on the device where it was set up. A second device
  sets up again.
- **No SimpleFIN in the desktop apps** (store and downloaded builds), now. Desktop users who
  want bank sync use Econumo Cloud mode.
- No list of allowed bank-page hosts in Econumo: in the cloud only our bridges run, and
  self-hosters choose theirs.
- Bridges are not publicly reachable.
- A bridge may open a custom URL: a sign-in that returns to Econumo, or a link with
  instructions next to a field.

Everything else is the designer's call unless marked otherwise.

## Goals

- An operator lists its bridges once; users then see every service those bridges offer and
  connect several of them, with no token to paste for a shared bridge.
- Sign-in works for services that ask for a password, an SMS or push code, a captcha, a
  choice, an approval in the bank's app, a token created on another site, or a sign-in on the
  bank's own page.
- A second step can come up while connecting or in the middle of a sync; the sync resumes
  after the answer and imports nothing until the bank answered.
- Neither Econumo's server nor its database ever holds a readable credential or bank
  session. A bridge holds them only in memory while a run lives.
- Everything after the fetch is today's import pipeline: mapping, matching, rules, AI
  suggestions, pending holds, history, Inbox.

## Non-goals

- Background or scheduled syncs. A sync starts from an open app, as today; bank webhooks
  (which would need a public bridge) are out.
- Credentials that follow the user across devices. Moving a connection from one device to
  another with a one-time code is a possible later addition.
- A connector runtime inside the Econumo binary or process.
- Connectors that read a bank page's cookies through a web view (no website can).
- Receipts, cashback, investment and loan details beyond a balance.
- Bridges in the onboarding Connect step (later).
- Apple Wallet: it is Econumo's own ingest API, not a provider client, and is unchanged.

## Anti-goals

- No provider-specific code in Econumo after v2, and no GPL or AGPL code in it: the protocol
  is the boundary. Econumo stays MIT.
- No readable credential, code or bank session in Econumo's database, logs, traces, error
  texts, analytics or audit log.
- No SMS sent without the user pressing something: the sidebar sync never starts a sign-in.
- A connector reaches only its own bank's hosts.

## Constraints from the existing system

- `imports.Service` keys sources by `(user, provider)`; links, events, runs, pending holds,
  rules and suggestions hang off `source_id` (`import_sources` and friends, migration
  `20260901000000` and later). `import_sources.provider` and `import_runs.provider` are free
  TEXT.
- Every pull provider goes through `Provider.ListAccounts` / `FetchTransactions` with a
  per-request `Credential` holding only an access URL; the sync fetches outside any DB
  transaction, then imports account by account (`sync.go`).
- Providers are a positive registry built in `internal/server/services.go`; SimpleFIN-style
  bridges are `bridge:<id>` from `ECONUMO_IMPORT_BRIDGES`.
- The SimpleFIN access URL is encrypted in the browser under a passphrase-wrapped key
  (`import_credential_keys`, `web/src/lib/importCrypto.ts`) and stored server-side
  (`import_sources.credential_ciphertext`).
- Syncs start from a source's page or the sidebar button (`sidebarSync.ts`, at most every 10
  minutes per source), only in a secure context.
- ZenPlugins connectors call a host API (`ZenMoney.*`: `getData`/`setData`/`saveData`,
  `readLine`, `fetch` with a cookie jar, `trustCertificates`, `device`, `locale`,
  `isAccountSkipped`, `openWebView`, `alert`) and return ZenMoney accounts and transactions
  (`src/types/zenmoney.ts`). `readLine` is awaited in the middle of a run, so a run stays
  alive while the user answers.
- Each ZenPlugins connector is a folder `src/plugins/<id>/` with `index.js`,
  `ZenmoneyManifest.xml` (id, company) and `preferences.xml` (the sign-in fields: key, title,
  `inputType` such as `textPassword`, `phone` or `date`, obligatory, default). `yarn build
  <id>` (webpack, target `webworker` + ES2020) emits one self-contained `index.js` per
  connector. Monobank is not among them (ZenMoney supports it natively).
- Rule "Bridge protocol" (CLAUDE.md): the protocol is mirrored in the `build-econumo-bridge`
  skill and an example bridge.

## Approaches

Where integrations run:

1. **Bridges as services, credentials sealed to them (chosen).** Works in any browser and on
   a phone; a bridge sees credentials in memory during a run.
2. **Connectors on the user's device** (desktop app, later a phone app). Credentials never
   leave the device; needs an install; a plain browser cannot call bank APIs.
3. **Official read-only APIs and paid aggregators only.** Smallest leak impact; few free
   banks.

How bridges are put together:

- **A. A main bridge others plug into.** Econumo knows one address; one more service and hop,
  and the main bridge could swap keys.
- **B. Econumo connects to each bridge directly (chosen).** One less service and hop; Econumo
  merges the service lists; adding a whole bridge is an Econumo setting.
- **C. One bridge containing everything.** Simplest to run; every connector in one process.
  (Keeping every connector in one repository is chosen anyway, as a monorepo that builds
  several bridges.)

Within 1, extending SimpleFIN's two requests was set aside: it has no place for a second
step, a returned session or many services per bridge. Running ZenPlugins inside the Econumo
binary was set aside: a connector would share memory with every user's data and the
database credentials, goja cannot cap a script's memory, and the GPL code would enter the MIT
binary.

## Design

### Roles

| | Econumo | Bridge |
|---|---|---|
| Configured with | its bridges (name, address, access string), by CLI, stored in its database | its services and connectors, a read-only folder of keys made by a script |
| Service list | asks each bridge, caches in memory for minutes, merges, shows | says what it offers |
| Sign-in | draws the steps, relays answers | decides the steps, talks to the bank |
| Per user, stored | connection details, account mappings, history, seen transactions, pending holds | nothing |
| On the device | the sealed connection | - |

### Configuration: a key script and one access string

No environment variable lists bridges, and a bridge has no setup commands of its own. A
bridge author serves https with a key from a file and checks one header; nothing else.

1. Run `gen-bridge-keys.sh` (in `econumo-bridges`; needs only `openssl`). It writes a key
   folder and prints one line, the **access string**:
   - `tls.key`: the bridge's long-lived TLS key (ECDSA P-256, which every TLS stack
     supports).
   - `tls.crt`: a self-signed certificate for `tls.key`, so that a bridge in a language whose
     standard library cannot make certificates needs no extra tool. Econumo pins the key and
     ignores the certificate's name and dates.
   - `answers.key`: 32 random bytes, which is a valid X25519 private key (no X25519 support in
     `openssl` needed); the browser encrypts what the user types to its public key.
   - `sealing/<key id>.key`: 32 random bytes; seals the connection kept on devices.
   - `clients/<client id>.secret`: 32 random bytes for one Econumo instance.
   - `oauth/<connector>.json`, only for a connector that signs in with OAuth and written by the
     operator, not by the script: the app id, secret and return address registered with the bank.
   - The access string holds the client id, that secret and the SHA-256 fingerprint of the
     public half of `tls.key`.
2. Mount the folder into the bridge read-only and start it.
3. In Econumo: `econumo bridge:add <name> <address> <access string>` (better: leave
   the string out and pass it on standard input or as a file, which keeps it out of shell
   history and the process list; the guide shows that form). Econumo connects, checks
   that the bridge's TLS key matches the fingerprint, calls `/v1/info` with the secret, and
   only then stores the bridge and shows its services. A mismatch, a refused secret or no
   answer is reported in plain words and nothing is saved.
   Nothing is edited afterwards.

- Econumo keeps bridges in a new table (id, name, address, client id, client secret, TLS key
  fingerprint, answer public key, added at). A running server picks up an added, renamed or removed bridge within
  about a minute, with no restart.
- Commands: `bridge:add`, `bridge:list`, `bridge:rename`, `bridge:remove`. Removing hides the
  bridge's services and keeps the users' data (connections, mappings, history); deleting that
  data is a separate, explicit step. `bridge:add` again for the same bridge replaces its
  address and access string.
- Rotation: a new sealing key is a new file under `sealing/` (the newest seals; old ones
  open, until every connection was resealed by a sync); a new client secret or TLS key
  means running the script's rotate option, restarting the bridge and `bridge:add` again; removing an Econumo is
  deleting its file under `clients/`. Serving several Econumo instances: one client file and
  one access string each.
- Why the client secret may live in Econumo's database: whoever reads the database can then
  call the bridge as this Econumo, but cannot reach any user's bank, because the sealed
  connections live only on the users' devices and the bridge keeps nothing per user. The worst
  case is use of the bridge as a free connector with credentials the attacker already has,
  ended by a new client secret. An Econumo key pair would give the same result, since its
  private key would sit in the same database, and would cost a second copy step.
- Why the bridge must check Econumo at all: otherwise anyone who reaches it could hand it a
  stolen device copy and have it opened, use it as a free connector from the cloud's address,
  or claim any instance and user. A private network is the first fence, not the only one.
- Today's `bridge:list|rename|delete` manage the SimpleFIN-style bridges until v2, so the new
  commands need another prefix until then (builder's call).
- Redirects are never followed; Econumo calls only bridges it was given.

**Transport and authentication: pinned TLS and a bearer secret.**

- Econumo talks to a bridge over https and accepts the connection only if the bridge's TLS
  key matches the fingerprint from the access string (the key is pinned, not the certificate,
  so the certificate may be made again at any time). No certificate authority is
  consulted.
- Every request carries `Authorization: Bearer <client secret>` and
  `Econumo-Bridge-Version: 1`. Only the real bridge can read the secret, because only it can
  finish the pinned handshake. The bridge compares it in constant time and takes the instance
  identity from the client it matched, never from anything in the body; that identity is the
  `instance id` seals are bound to.
- TLS gives integrity, replay protection and the pairing of each answer with its request
  inside a channel only the bridge can end, so there is no message signing, no nonces, no
  timestamps and no clock-skew rule. TLS 1.3 only; its fresh session keys keep recorded
  traffic unreadable even if `tls.key` leaks later.
- TLS must end at the bridge itself: no TLS-terminating proxy in front of it.
- Only the holder of `tls.key` can pose as the bridge, and only the holder of the client
  secret can call it. Econumo holds nothing that lets it pose as the bridge.
- Plain http only to a loopback address (the secret then crosses loopback only). There is no
  other exception.

A bridge is never publicly reachable: only Econumo's server calls it, and it makes outgoing
connections only to banks. In the cloud it sits on a private network; for a self-hoster it is
a Compose service with no published port.

### Identity the bridge sees

No email, name or Econumo user id. Each user appears to each bridge as
`HMAC(instance key, bridge id || user id)` (the instance key is random, kept in Econumo's
database and created on first use), so a bridge cannot link users across instances or
bridges. Language and timezone are sent for step text and date ranges.

### What a bridge stores

Nothing about any user on disk, and it never writes to disk at all.

| What | Where | If lost | If leaked |
|---|---|---|---|
| Sealing keys (old ones kept for rotation) | key folder, read-only | every user signs in to their bank again | with a stolen device copy, exposes that connection |
| TLS key | key folder | new key, `bridge:add` again | the holder can pose as the bridge, if it can also stand in Econumo's network path |
| Answer-encryption key | key folder | sign-ins in progress are retried | answers captured in transit can be read |
| Client secrets, one per Econumo | key folder | new secret, `bridge:add` again | the holder can call the bridge as that Econumo (no credential follows) |
| OAuth app details, one file per connector that needs them | key folder | copy them from the bank's developer page again | the holder can pose as the operator's app at that bank until the secret is replaced there; no user's access follows by itself |
| https certificate | key folder (`tls.crt`), made from `tls.key` | make it again from `tls.key` | nothing, it is public |
| Runs in progress, with the decrypted credentials, cookies and bank tokens while a run is active; the user's pseudonym | memory only | a restart ends runs as `expired` | only by compromising the running bridge |

The provider list and ZenPlugins bundles are part of the image, not stored data. Backing up a
bridge is keeping a copy of the key folder; the sealing keys are the one thing it cannot
afford to lose. One instance per bridge, because runs live in memory.

### The three requests

**`GET /v1/info`**: protocol versions, capabilities, the public key of `answers.key` (with a key id),
and its services. Per service: stable immutable id, name, countries, languages its step text
comes in, logo (PNG or JPEG data URL, size-capped; never SVG), whether it reports pending
holds, whether it can sync without the user (`background`), history depth, status (`ok`, or
`maintenance` until a time), required capabilities.
Econumo refreshes it every few minutes. A service that disappears is hidden with its data
kept and comes back if offered again.

**`POST /v1/runs`** starts a run and answers at once with the run's first state. It also names the
capabilities Econumo supports, fixed for that run:

```json
{
  "service": "citybank",
  "operation": "connect",
  "user": "u_7f3a",
  "connection_id": "c_91.0",
  "connection": null,
  "interactive": true,
  "callback_url": "https://econumo.example.com/import/bridge-callback",
  "capabilities": [],
  "language": "uk",
  "timezone": "Europe/Kyiv",
  "range": { "from": 1797026400, "to": 1797717600 }
}
```

`operation` is `connect` or `fetch`. `connect` sends no fields: the bridge answers with its
first step. `connection` is the sealed connection from the device (for `fetch`, and for a
`connect` that renews one). `interactive: false` (the sidebar sync) means the run must not
start anything that asks the user or makes the bank send a code, including a fresh sign-in;
it may still make ordinary bank requests with the saved session, and fails with `needs_user`
before the first request that would need the user. A service with `background: false` answers
every such run with `needs_user` without calling the bank, and Econumo does not start one.
`range` follows today's rules: the user's local midnights, exclusive end, at most 401 days (400 plus the day the exclusive end adds).

**`POST /v1/runs/<id>`** continues it: one request that waits for news, answers a step or cancels.

```json
{ "seen": 5, "wait": 20, "answer": { "step": "s2", "sealed": "..." } }
```

Every answer about a run, from either request, has the same shape:

```json
{
  "id": "r_5b", "version": 6, "state": "awaiting_input",
  "step": { "id": "s3", "title": "Code from the SMS",
            "fields": [{ "id": "code", "label": "Code", "type": "code", "length": 6 }] },
  "connection": { "sealed": "...", "generation": 4 }
}
```

- `version` goes up by one whenever the run's state, step or sealed connection changes. `seen`
  is the last version the caller has handled. **Naming a version also says that any sealed
  connection in it is stored on the device**, so there is no separate acknowledgement.
- If the run is newer than `seen`, the bridge answers at once; otherwise it holds the request for
  up to `wait` seconds (at most 20) and answers when something changes. `connection` and `result`
  are sent only while newer than `seen` (completing a run counts as a change of both), so a lost
  answer is repaired by asking again with the same `seen`.
- States: `running`, `awaiting_input` (with a step), `completed` (with a result), `failed` (with
  an error code; `cancelled` and `expired` are codes, not states).
- `answer` is `{"step", "sealed"}`, or `{"step", "action"}` with the action `resend` or `ok`. The
  browser encrypts the **whole answer** (every field, a callback address, a pasted address) to
  the bridge's public key, bound to the bridge, service, connection, run and step, so no field
  can be sent readable by mistake and Econumo relays it unread. The construction is fixed in the
  spec and reviewed.
- `"cancel": true` in place of `answer` ends the run.

Econumo's SPA repeats this request through Econumo's server while a dialog or sync is open.

### Runs

- A run id is random, bound to the service, connection, user and instance that started it,
  and answered only to that instance.
- Econumo keeps its own record of every live run (run id, bridge, user, connection) and
  checks it on every continue request from the browser; the record lives in memory
  only, because with the client secret a run id would open a live run; a browser names a run, never a
  user or a service. A result is imported only if the connection still exists and belongs to
  that user, with today's ordering checks of a sync (the pending fetch number) kept. Today's credential check compares a stored ciphertext that
  new connections do not have, so it is replaced by a connection epoch: a server-side number
  raised by every completed `connect`, noted when a run starts and compared under the source
  lock before an import.
- Each step is answered once; an identical repeat returns the same result, a different
  second answer is refused. A corrected answer or a resend gets a new step id. Nothing that could send a code is retried automatically, by the
  bridge or by Econumo.
- Lifetimes are separate: a step's expiry (the bank's code lifetime), the run's inactivity
  limit (default 10 minutes, longer for a URL step, the bridge's choice), and a terminal
  result kept 5 minutes so a lost answer can be read again.
- A bridge keeps runs in memory only. A restart ends them (`expired`); one instance per
  bridge, or routing by run id, is a deployment rule.

### Steps

`{id, title, text, expires_at?, error?, fields?, url?, image?, resend?, ack?}`. Text is plain and
length-capped (no HTML), in the requested language when the service has it.

- **Fields**, up to 8: `{id, label, type: text | password | code | number | choice | phone | date,
  options? [{value, label}], length?, hint?}`. Values are strings; codes keep leading
  zeros. Econumo draws them in its own dialog; `password` fields get a show/hide eye. A wrong
  answer comes back as a new step with `error` set (a code Econumo words, never free text)
  and the same field ids; the browser keeps
  what the user typed (the bridge never echoes values back).
- **URL**: https only, opened in a new tab, never inside Econumo's window; the button names
  the site's host. Two uses:
  - a sign-in that returns (`returns: true`): the site redirects to Econumo's callback page
    (`/import/bridge-callback` on the instance's public URL). The bridge asks for the result
    in the URL fragment where the site supports it, so it never reaches a server; otherwise in
    the query, which Econumo's server receives but never logs or stores (request logs carry no
    query strings); this one-time code, useless without the bridge's PKCE value where the bank
    supports PKCE, is the only exception to "never holds a readable credential". The
    page is static: the bank's page is opened with `noopener`, so it cannot navigate Econumo's
    window, and the callback page passes the address over a same-origin `BroadcastChannel` to
    the dialog, which takes it only for its open step (`state` is checked by the bridge). It
    clears the address bar and sends nothing to analytics.
    The dialog encrypts it like any answer. The bridge owns `state` (single use, bound to the
    run and step), PKCE and every other check. The dialog always offers a field to paste
    the address the user ended on as well, encrypted the same way: for an instance without a
    public URL, or a browser that opened the bank's page elsewhere;
  - a link with instructions next to fields ("Create a token at api.monobank.ua, then paste
    it below").
- **Image**: a size-capped PNG or JPEG data URL next to fields, for captchas.
- **Waiting**: a step with no fields ("Approve the sign-in in your bank's app"); the run keeps
  checking the bank and moves on by itself; the dialog shows the text and Cancel.
- **Message**: a step with no fields and `ack: true` shows its text and an OK button, answered
  with `{"step": "s2", "action": "ok"}`. This is how a connector's `alert` waits for the user.
- **`resend`**: the step offers "Send the code again".

An unknown step kind or field type ends the run with "update Econumo to connect this
service"; it never breaks the dialog.

### Data

A `completed` connect returns the accounts, without rows, so that the user can map them right
away. A `completed` fetch returns, per account:

- account: stable id, name, type (`checking | card | savings | credit | loan | deposit |
  investment | other`), currency, balance and its time, available amount, credit limit,
  archived;
- `status`: `complete` (every booked row in the covered range was returned), `partial`
  (imported, never treated as authoritative) or `failed` (with an error), plus the range
  actually covered;
- booked rows: stable id, posted time, signed decimal amount in the account's currency,
  original amount and currency when converted, fee, payee, description, and a `transfer_id`
  shared by both legs of a transfer between two of the user's accounts;
- holds: `pending: complete | partial | unsupported` and the holds (id, amount, time, payee,
  description). Only a `complete` list may remove holds no longer returned.

Ids never change and are unique per account (transactions) and per connection (accounts,
ignoring case and with no leading, trailing or repeated spaces, as Econumo matches mappings that
way); the
bridge makes them stable. Each account is imported in its own database transaction, as
today.

### Errors

`{code, scope: run | account, retryable, retry_after?}`. Codes: `credentials_rejected`
(sign in again), `consent_expired` (renew), `needs_user`, `rate_limited`,
`service_maintenance`, `service_unavailable`, `unsupported`, `cancelled`, `expired`,
`bridge_error`. Unknown codes are temporary failures. Each maps to a catalogue error naming
the service. There is no free-text message: nothing a connector writes reaches the user or
Econumo's storage through an error.

### Versions and growth

Unknown fields are ignored; an omitted optional field and `null` mean the same. Every
request names the protocol version, and starting a run names the capabilities Econumo
supports; a service whose
required capabilities Econumo lacks is shown as unavailable, never started. New features
come as capabilities, never by changing what an existing field means. Reserved for later:
`widget` (aggregator-hosted sign-in), `file` (statement upload), `consent-renewal`.

### The sealed connection

The sealed connection is everything a bridge needs to reach the bank for one connection:
values it chose to keep, connector state, cookies, the bank's tokens, the device identity the
bank knows. For SimpleFIN it is the access URL.

- The bridge holds its sealing keys only in its key folder (see What a bridge stores), never
  in Econumo.
- It seals with an AEAD key (key id in the header), bound to `(instance id, user pseudonym,
  service id, connection id, generation)`; `generation` goes up by one on every change.
- The browser keeps it in IndexedDB per connection, on this device only, and sends it when a
  run starts. It stores a newer copy only if its generation is higher, in one IndexedDB
  transaction; one run per connection per device at a time (a Web Lock). It asks for
  persistent storage (`navigator.storage.persist`).
- **Saving during a run**: whenever the connector saves state (a rotated token), the next answer
  carries the new copy and the browser stores it at once. The run goes on when a continue request
  names that version as seen, so the device never falls more than one token behind. A crash
  between the bank rotating a token and the browser storing it can still lose the session; the
  user then signs in again. A connector author sees none of this: the shared library waits.
- `generation` only orders copies on one device. A completed `connect` replaces whatever the
  device holds for that connection, whatever its generation.
- A bridge without storage cannot tell an old copy from the current one, and a bank may
  still accept an old token. Econumo therefore keeps a revocation number per connection
  (`import_sources`, a new column) and makes it part of the connection id it sends
  (`<source id>.<number>`). To the bridge the id is opaque text that every copy is bound to, so
  after the number is raised no existing copy opens; the protocol has no field for it.
  Disconnect, and "Sign out other devices" for a connection, raise it; Econumo also
  cancels the connection's live runs and drops whatever they still return. The id comes
  from Econumo, so this holds for every caller that goes through Econumo. Someone with both a
  stolen copy and a leaked client secret could send the old id; a new client secret stops
  them.
- Key rotation: the bridge keeps old keys to open copies and reseals with the new key on the
  next run; dropping an old key signs those users out.
- Losing the device copy (cleared storage, a browser dropping an unused site's storage, a new
  device) means signing in again; mappings, history and seen transactions stay on the server.
  Sign-out and Disconnect delete the device copy.

Econumo remembers each bridge's answer-encryption key. It takes the
key from `/v1/info` over the pinned connection, so a changed key needs no `bridge:add`: Econumo
updates the stored copy, logs a warning, and an open step stays open for the browser to encrypt
its answer once more. Saved connections are not affected.

### Threat model

Stated in the user guide.

- **Protected:** leaks of Econumo's database, backups, logs and traces (they hold no
  credential); a bridge's disk (it has none); a stolen device copy alone (it is ciphertext,
  usable only through Econumo by that signed-in user, and it never yields the password: the
  bridge never returns credentials); replayed or altered traffic between Econumo and a
  bridge.
- **Limited:** a lost device that is still signed in can start syncs until its session is
  revoked or the connection's revocation number is raised; either stops it. Changing the bank
  password is still advised, because a bank may keep accepting an old session.
- **Not protected:** whoever controls Econumo's server and web app (it serves the page the
  password is typed into); a compromised bridge (it opens every connection it is sent and
  acts with the user's bank access); the connector code a bridge runs (it sees the
  credentials and could hide them in what it returns, so every enabled connector is reviewed
  as trusted code: step text, URLs, transaction text and diagnostics included); malware on
  the user's device. A leaked bridge sealing key together with a device copy exposes that
  connection. A leaked client secret (with Econumo's database, say) lets the holder call that
  bridge as Econumo, which yields no credential by itself; together with a stolen device copy
  it opens that connection, a revoked one included. A new client secret ends it.
- **Scope:** these guarantees cover connections made through the protocol. Until v2, a
  SimpleFIN connection on today's built-in path still sends its access URL through Econumo's
  server during a sync, as now.

### Safety on the Econumo side

- Every bridge answer is size-capped and checked field by field; text is plain; logos are
  PNG or JPEG only; error text is capped.
- A bridge can affect only its own connections.
- Limits per user per bridge on runs and concurrent runs; no automatic retry of anything
  that sends a code.
- Request and answer bodies are never logged; sealed connections never reach logs, traces,
  errors, analytics or the audit log.
- Analytics never carry a service's or bridge's name, as for bridges today.

### What the user sees

- **Settings, bank connections**: the connected ones (name and logo from the bridge, last
  sync, status), and "Connect": a searchable list of every service from every bridge, with
  logos and a country filter.
- **Connect**: the sign-in dialog walks the bridge's steps, then account mapping as today.
- **A connection's page**: Sync (interactive), history, Disconnect, the pending-holds switch,
  as today, plus "Sign out other devices" (raises the revocation number; this device signs in
  again at once). A device with no sealed copy shows "Sign in on this device" instead of
  Sync; the user's other devices keep working.
- **Sidebar sync**: non-interactive. A service that needs the user for every sync
  (`background: false`) is left out, and its page says that it syncs from there. A connection answering `needs_user` is marked
  "Sign-in needed" on its row and in the Inbox; no code was sent and the user was not asked.
- **Offline**: connect and sync are disabled, like other writes.
- **Desktop app, local mode**: no bank connections; the section says bank sync is available
  in Econumo Cloud and offers to switch. Cloud mode is the hosted app.

### Effect on today's database

**v1.x (additive; two new columns, two new tables):**

- A new connection is an `import_sources` row with `provider` = `ebridge:<bridge id>:<service
  id>` (free TEXT already) and `credential_ciphertext` NULL. Its id and
  revocation number make the protocol's `connection_id`. `name` keeps the last service name seen, for history while the bridge is
  down.
- `import_account_links`, `import_events`, `import_transaction_links`, `import_runs`,
  `import_pending_transactions`, rules and suggestions work unchanged: they key on
  `source_id`. A new event payload shape (the protocol's row) gets its own parser.
- `import_sources` gains the revocation number and the connection epoch (integers, default 0).
- A new bridges table: id, name, address, client id, client secret, TLS key fingerprint, answer public key, added
  at. Rows are made only by `bridge:add`; the answer public key follows `/v1/info`.
- The pseudonym instance key (random, created on first use) in a one-row table or an existing
  settings table (builder's call).
- Optional later columns (consent expiry) come with the features that need them.

**v2 (breaking):**

- SimpleFIN and SimpleFIN-style bridge sources are rewritten to the new bridges' provider ids
  (`simplefin` and `bridge:<id>` to `ebridge:...`), keeping their rows, mappings, history,
  seen transactions and runs.
- Transition of stored credentials: each device that unlocks with the passphrase decrypts the
  stored access URL in the browser and sends it, encrypted to the SimpleFIN bridge's key, as
  the answer to a `connect` that returns its own sealed copy (no reconnect, and Econumo's
  server never sees it readable). The server copy stays, unusable
  for syncing, for 90 days so the user's other devices can convert too; then
  `import_sources.credential_ciphertext` and `import_credential_keys` are dropped, with the
  passphrase.
- `ECONUMO_IMPORT_SIMPLEFIN`, `ECONUMO_IMPORT_BRIDGES` and `ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS`
  are removed; release notes tell self-hosters to run the SimpleFIN bridge.
- The migration's details are designed with v2.

### Effect on today's UI

**v1.x:**

- Settings gains the bank connections list and "Connect" picker beside today's SimpleFIN and
  bridge rows.
- New: the sign-in dialog, the callback page `/import/bridge-callback`, a connection page
  keyed by connection (`/settings/connections/:id`, with history and runs under it), "Sign in
  on this device", "Sign-in needed" in the Inbox.
- Reused unchanged: account mapping, import history and run pages, queue, rules, pending
  holds, the Import data page.
- Sidebar sync includes the new connections (non-interactive).
- Unchanged for now: SimpleFIN and bridge pages (`/settings/simplefin`, `/settings/bridges/...`),
  their token paste and passphrase screens.

**v2:**

- The SimpleFIN and bridge pages, the token paste screen (`PullSourceConnect`), the
  passphrase screens (`PullSourceUnlock`, `useImportKey`) and the bridge list
  (`BridgeListStatus`) go; SimpleFIN appears in the Connect picker like any service, and its
  setup token is the first field of its sign-in.
- Old routes redirect to the matching connection page.

**Desktop:** SimpleFIN is already off in every desktop build: the desktop shell starts its
local server with `ECONUMO_IMPORT_SIMPLEFIN=false` (`cmd/desktop/datadir.go`). Pointing the
empty section to Cloud mode comes with the connections list.

### Bridges

**One monorepo, many images.** A public AGPL-3 repository, `econumo/econumo-bridges`, separate
from Econumo, holds every provider and bridge, written in Go. It publishes one container image
per bridge, `ghcr.io/econumo/bridge-<name>` (`-simplefin`, `-zenmoney`, `-example`
first), each with its own version tags:

- `core/`: the shared library every bridge uses: the protocol server, reading the key folder,
  TLS with the pinned key, the bearer check, sealing, runs and steps, the network guard and the worker sandbox. A provider
  writes none of that itself.
- `providers/<id>/`: connectors written for Econumo, one folder each: the connector, its
  service data (name, countries, languages, logo, the hosts it may reach) and tests against
  recorded bank answers. A bank ZenPlugins lacks (Monobank, for one) is added here.
- `bridges/<name>/`: each bridge is a small program that picks which providers it carries and
  builds into its own binary and container image. The first ones are below. Separate images
  keep a JavaScript runtime or a risky connector away from the rest.
- `checker/`: the protocol checker; CI runs it against every bridge on every change.

**Contributions.** Anyone opens a pull request adding or fixing a provider. CI runs its tests
and the checker. Because a connector sees credentials, the maintainer reviews it as trusted
code before merging (a provider may name its own reviewer in CODEOWNERS for bank-specific
changes). Merged is not enabled: each deployment chooses which providers its bridges offer,
and the cloud offers a provider only after the maintainer switches it on. Contributions come
under AGPL-3 with a DCO sign-off on every commit, checked in CI.

Today's `econumo/bridge-example` stays for today's SimpleFIN-style bridges until v2; the new
example bridge lives in the monorepo.

The first bridges:

- **SimpleFIN bridge**: today's `simplefin` client behind the protocol. Sign-in is one field,
  the setup token; it also serves SimpleFIN-style bridges its operator lists. It keeps
  today's network rules: SimpleFIN itself only over https to public addresses, an
  operator-listed bridge only at its configured origin, no redirects, no environment proxy,
  addresses checked when connecting. Built in v1.x, required by v2.
- **ZenMoney bridge**: runs ZenPlugins connectors in goja (pure-Go JavaScript, MIT; checked:
  it runs the async/await, optional chaining, BigInt and private fields ZenPlugins bundles
  use). No Node.
  - **ZenPlugins as is.** The monorepo records one upstream ZenPlugins commit for this bridge. Its
    image build clones that commit, checks it, and runs ZenPlugins' own `yarn build <id>` for
    each enabled connector; Node exists only in that build stage. The built bundles and each
    connector's `ZenmoneyManifest.xml` and `preferences.xml` are embedded in the image
    unchanged, with their hashes recorded. Nothing in the clone is edited, with one exception:
  - **OAuth app details.** Four connectors sign in with OAuth and ship a `config.json` with empty or
    sandbox app details. The build replaces only those values with fixed placeholders, and the
    bridge puts in the operator's own at start, from `oauth/<connector>.json` in the read-only key
    folder. The return address comes from that file too, because a bank accepts only the one
    registered with it. When it equals the run's `callback_url`, the bank's page returns to
    Econumo's callback page; otherwise (another instance, or none public) the user pastes the
    address the page ended on. No app secret is ever in the public
    image, and a self-hoster uses their own registration without building one. Without that file the
    service is not offered.
  - Everything Econumo-specific lives in the bridge, outside the clone: the allowlist (which
    connectors are offered, service name, countries, logo, the hosts each may reach), the host
    shim and the data conversion. The sign-in fields come from `preferences.xml` as written:
    `textPassword` becomes a hidden field with the eye, `phone` and `date` their own field
    kinds, titles and hints as given; a `startDate` preference is filled from the history
    range instead of being asked.
  - A connector that does not work through the shim as it is (it needs something the shim
    cannot provide, such as the one that grabs cookies from a web view, or it has no stable
    transaction ids) is not offered. It is never patched in the bridge; a fix goes to
    ZenPlugins upstream, if at all, and arrives with the next pinned commit.
  - An automatic watch on ZenPlugins opens an update of the pinned commit with the diff of the
    enabled connectors;
    it is reviewed, never merged by itself. Any operator can switch one service off at once.
  - Each run in its own worker process: clean environment, no files, CPU, memory and time
    limits, kept alive across steps, killed on expiry. The connector reaches the network only
    through host functions that enforce its hosts (DNS and redirects included); in the cloud a
    firewall also blocks every other address, and the machine has no route to the database.
  - A host shim implements `ZenMoney.*`: `getData`/`setData` read and write the sealed
    connection and `saveData` saves it to the device; `fetch` and the cookie jar go through the
    network guard and persist cookies into it; `device` is generated once per connection and
    kept in it; `readLine` and `alert` become steps; `openWebView` and a `WebView`
    that only catches an OAuth redirect become a URL step; `isAccountSkipped` returns false; `isInBackground`
    mirrors `interactive: false`.
  - **OAuth `state`.** A connector may send none (`yandex-money` does not). The bridge then adds its
    own to the address before the page opens, checks it on return and removes it before the
    connector sees the result.
  - **No unattended codes.** 27 of the 52 connector codebases that use a code, a captcha or an
    approval never look at `isInBackground`, so an unattended sync could make the bank send an
    SMS. The allowlist marks a connector as able to sync in the background only after a review of
    its code; every other one is offered with `background: false`.
  - **Silent approvals.** `postal-savings-rs` and `raiffeisen-business-rs` wait for an approval in the
    bank's app without telling the user. Their allowlist entry names the request that starts the
    wait and a text; the bridge shows a waiting step from that request until the connector goes on.
  - **Accounts on connect.** A connector has one function that returns accounts and transactions
    together, so `connect` runs it over a short range and returns only the accounts.
  - Converts ZenMoney data: the stable account id comes from `syncIds` and movements that
    reference an account by data are resolved to it; `hold` rows become pending holds;
    transaction ids come from movement ids, or from fields that do not change after booking,
    and a connector without stable ids is not allowlisted; two-movement transfers share a
    `transfer_id`.
  - Logs nothing a connector prints by default; diagnostics go through ZenPlugins' sanitizers
    and stay off unless an operator turns them on for one run, and never contain credentials.
  - `trustCertificates` (banks with their own certificate authority) adds trust only for that
    connector's own hosts, from certificates in the reviewed connector code; it never turns
    checks off.
- **Example bridge and checker**: a fake bank exercising every step kind, token rotation,
  partial results and long runs; the checker tests a running bridge against the spec,
  security cases included (a wrong TLS key, a missing or wrong bearer secret, plain http
  off loopback, oversized answers, a copy sent under another connection id, secrets in logs or errors). The
  `build-econumo-bridge` skill is updated to the new protocol.

### Connector types

Every ZenPlugins connector, sorted by the hardest thing it asks of the user (read from the code at
commit `94b0b42`, not run; 104 connectors, without the shared `faktura` code and the `bootloader` and
`example` tools). This is what version 1 of the protocol is measured against.

| Type | Count | Connectors | Steps used |
|---|---|---|---|
| API key or wallet address | 19 | altyn-wallet-ab, bankofgeorgia-business-ge, binance, bingx, bitget, bscscan, bsb-business, btcscan, bybit, etherscan, interactive-brokers, mexc, okx, qiwi, solana, tonscan, trading212, tronscan, westernbid | fields |
| Login and password | 10 | forwardbank, kaspi-business, neobank-by, paritetbank-by, priorbank, rl360.com, rrbbank, statusbank, vtb-by, zepterbank-by | fields |
| Login, then a typed code | 47 | by SMS or push: akbank-tr, alfabank-by, alfabank-ua, apelsin-uz, artsakhbank-am, bankofgeorgia-ge, basisbank-ge, bcc-kz, beeline, belagroprombank, belinvestbank, belswissbank, belveb-by, bgpb, bnbank, chelinvest, cifrabank-ru, click-uz, credo-ge, dabrabyt, epayments, idbank-am, ininal-tr, isbankasi-tr, kapitalbank-az, kapitalbank-uz, kredobank-ua, kykyryza, levoberezhny-ru, maibank-md, moldindconbank, mtbank, oschadbank, otpbank-ua, primsocbank-ru, pumb, sberbank-by, skbbank, solutionbank, tbc-ge, timo-vn, ukrsibbank; from the bank's app or a token: altabanka-rs, otpbank-rs, raiffeisen-rs; by email: jupitercard, q-pay | fields |
| Approval in the bank's app | 4 | ameriabank-am, postal-savings-business-rs, postal-savings-rs, raiffeisen-business-rs | message, waiting |
| Captcha image | 2 | bidv-vn, vietcombank-vn | image with a field |
| OAuth on the bank's page | 4 | modulbank, tinkoff-business, tochka, yandex-money | returning URL; needs a registered app |
| Controlled browser | 6 | belarusbank, denizbank-tr, hapoalim, inecobank-am, papara-tr, zen-com | not possible on a website (some have another sign-in path) |
| Statement file | 11 | eubank, ffin-kz, fortebank, halyk, homecredit-kz, ibt-tj, kaspi, mbank-kg, oplati-by, simbank-kg, yettelbank-rs | not needed: Econumo imports statement files itself |
| Photo of the user | 1 | bancoguayaquil-ec | not supported |

So the steps cover the sign-in of 82 connectors as they are and of 4 more with a registered app. That
is not yet a promise that a connector works: a bank may block the bridge's address, and up to 46
connectors leave some movement ids empty. An empty id on the other side of a transfer (someone else's
account, or cash, as in `ukrsibbank`) does no harm; one on the user's own side has to be covered by
the stable-id rule or the connector is refused. `alfabank-ua` can ask for a card's CVV and is not offered.

### Build order

0. A throwaway test of unmodified ZenPlugins connectors in goja, one per kind of step, before the
   spec is written (step 1 plan, Task 0). What it finds changes this design, not finished code.
1. Protocol spec (`docs/econumo-bridge-protocol.md`), the monorepo with the shared library and
   the key script, example bridge and checker, skill.
   Security review of the spec before anything else is built.
2. Econumo v1.x: orchestration layer and HTTP client, the bridges table, `bridge:*`
   commands, device store, sign-in
   dialog, callback page, connections list and page, Inbox item. Today's SimpleFIN path
   untouched.
3. SimpleFIN bridge.
4. ZenMoney bridge with ZenPlugins' own `example` connector (for tests) and Ukrsibbank
   (password and SMS), tried against a real account by a volunteer.
   Steps 1 to 4 are one piece of work: the protocol stays a draft, and no Econumo release turns
   it on, until the SimpleFIN and ZenMoney bridges pass the checker and sync into Econumo.
5. More ZenPlugins connectors, one review each.
6. v2: remove the built-in provider code, migrate sources, the 90-day credential transition.


## Risks and open items for the maintainer

- **Bank terms and blocking.** Most ZenPlugins connectors use banks' private app APIs. From
  one cloud address for many users, a bank can block the address for everyone, and its terms
  may forbid this. Which services the cloud offers is the maintainer's call, service by service.
- **Who reviews connector updates** when a bank changes its API.
- **Licensing**: bridges are AGPL-3 and may include GPL-3 ZenPlugins code; publishing their
  source (the public repository) meets the obligations. Econumo ships none of it.

## Left to the builder

The access string format, the key script's options, the new commands' prefix until v2, provider id prefix, sealing
construction (reviewed), exact JSON names and limits, worker sandbox details, the service
list cache time and how services are grouped in Settings, error wording, analytics event
names, regression-plan items, and the monorepo's layout below the top level.

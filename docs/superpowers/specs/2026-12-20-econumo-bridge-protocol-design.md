# Econumo bridge protocol

Status: rewritten 2026-12-22 around today's bridge protocol, approved the same day, then corrected after a
test with real connectors (see "What the connector test showed"). The
first version (pinned TLS, a key folder, answers encrypted in the browser, versioned runs) was
approved the same day and then set aside as too hard to build bridges for. Step 1 plan:
`docs/superpowers/plans/2026-12-22-econumo-bridge-protocol-step-1.md`.

## Intent

Econumo cloud users should be able to import from many banks without paying an aggregator, and
without Econumo storing their bank credentials.

Today's bridges (`docs/import-bridges.md`) are easy to write: two requests, and an example whose
server and connector are about 11 KB of Go. They cannot do three things: serve more than one
person, offer more than one bank, and ask for an SMS code or another second step (issue #646).

This protocol is today's one plus what those three need: **a bridge may answer with a question.**

**The test of every rule here:** a bridge for a bank with an API token stays one short file, in
any language, with nothing but a web server and an encryption function from the standard library or
one common package. A rule that breaks this is dropped or made optional.

## Decided in the conversation

- **Simple to build for comes first.** Rare failures may cost the user a new sign-in.
- **Bank passwords and codes may pass through Econumo's server readable.** They are never stored or
  logged. Cheap protection at the infrastructure level is wanted (see "Keeping passwords safe").
- **A bridge may publish a public key, and the browser then encrypts the answers to it.** Optional for
  bridge authors, required for every bridge our cloud runs, because a CDN proxy stands in front of it.
- Integrations run as bridges: services Econumo calls. Bridges are not publicly reachable.
- Sign-in, second steps included, happens in Econumo's own dialog, drawn from the fields a bridge
  asks for (a password field has a show/hide eye). A bank's own page opens in a new tab only when
  the bank allows nothing else, OAuth for example. No command line for a bank sign-in.
- **One bank connection serves all the user's devices.** Econumo's server keeps it, encrypted twice: by the bridge's key
  and by a key that only the user's passphrase opens. Each device asks for the passphrase once. (Until 2026-12-24 the
  connection stayed on one device; see "One connection on all devices".)
- **A user can have several connections at one service**, such as two banks through the same intermediary.
- Econumo connects to each bridge directly, asks which services it offers and shows them, so a
  bridge can add one without Econumo being redeployed.
- **The user types the name of their bank and Econumo suggests how to connect it.** A bank reached
  through an intermediary is shown as "via SimpleFIN", so the user knows that they need a SimpleFIN
  account.
- An operator adds a bridge by command, not by an environment variable.
- Every bridge is an AGPL-3 repository of its own, `econumo/bridge-<name>`, with its own image
  (`ghcr.io/econumo/bridge-<name>`). What they share is in `econumo/bridge-kit`. A bridge kept elsewhere works too. The cloud
  runs only our bridges; self-hosters run their own.
- ZenPlugins connectors are used **as they are**, built from a pinned upstream commit. No fork and
  no patches. One exception: the empty OAuth app details some ship with are filled in.
- The protocol ships beside today's. In v2 Econumo holds no provider code and SimpleFIN is a bridge.
- No SimpleFIN in the desktop apps; desktop users who want bank sync use Cloud mode.

Everything else is the designer's call.

## Goals

- One bridge serves every user of an instance and many banks.
- Sign-in works with a password, a typed code, a captcha, a choice, an approval in the bank's app, a
  pasted token, and OAuth on the bank's page.
- A question can come while connecting or in the middle of a sync.
- Econumo's database, logs and backups never hold a password, a code or a readable connection.
- After the fetch, everything is today's import: mapping, matching, rules, holds, history, Inbox.

## Non-goals

- Background or scheduled syncs, and bank webhooks.
- Reading a bank page's cookies through a controlled browser (no website can).
- Investment and loan details, receipts, cashback.
- Protection against whoever controls Econumo's server.

## Anti-goals

- A bridge author having to learn a protocol before importing the first transaction.
- Provider-specific code in Econumo after v2, or GPL/AGPL code in it.
- An SMS sent without the user pressing something.

## Approaches

1. **Extend today's protocol with a question (chosen).** Few new ideas; today's transaction format
   and parser stay. Costs: without the optional key, passwords cross Econumo's server readable, and a connection lost at a bad
   moment can mean signing in again.
2. **A new protocol with versioned runs, answers encrypted to the bridge, pinned TLS and a key
   folder.** Hides passwords from Econumo's server and never loses a rotated token except in a
   crash. Every bridge outside our repository would have to build all of it. It does not protect
   against a taken-over Econumo server either, which serves the page the password is typed into.
3. **Today's protocol unchanged, with sign-in on a page of the bridge**, as SimpleFIN does. No new
   requests, but the bridge becomes public and stores credentials.

## The protocol

Two requests, and a third for a bridge that searches banks elsewhere, all with `Authorization: Bearer <secret>`. JSON in UTF-8. Unknown fields are ignored on
both sides; a missing optional field, `null` and an empty text mean the same. Every text from a bridge is shown as plain
text, never HTML, and every address a user can open (`link`, `banks_url`, `signup_url`) is https or ignored.

Ids: a service id has 1 to 64 characters from `a-z 0-9 -`; `connection_id`, `session`, `ask` and field ids have 1 to 128
from `A-Z a-z 0-9 . _ -`. So none of them can hold a line feed, which separates them in the encryption below.

### `GET /v1/services`

```json
{ "services": [
  { "id": "citybank", "name": "City Bank", "aliases": ["Сіті Банк"], "countries": ["UA"],
    "background": true },
  { "id": "simplefin", "name": "SimpleFIN", "countries": ["US", "CA"], "background": true,
    "bank_search": true,
    "banks_url": "https://hub.example.com/search",
    "signup_url": "https://hub.example.com" }
] }
```

A service is one way to connect: a bank itself, or an intermediary that reaches many banks.

- `id` never changes. `name` is shown as it is.
- `background: true` says a sync can run without the user. Left out means false: the service syncs
  only from its own page, never from the sidebar button.
- **An intermediary** says which banks it reaches in one of two ways: `banks`, a list of names (up to 20,000), or
  `bank_search: true`, when Econumo should ask the bridge (see `GET /v1/banks`). Econumo then shows
  "Lakeside Credit Union, via SimpleFIN". `banks_url` is a page where the user can check for themselves, linked when they choose the service itself, and
  `signup_url` is where they get an account with the intermediary. It is set only if the user needs one: an
  intermediary whose keys the admin put into the bridge's own settings leaves it out.
- Optional: `aliases` (other names people type, in other alphabets too), `countries`, `logo` (PNG or JPEG data URL, up to 32 KiB), `max_days` (longest history), `needs`
  (features Econumo must have, see "Growing").

### `GET /v1/banks` (only with `bank_search`)

`GET /v1/banks?service=simplefin&query=lake`

```json
{ "banks": [ { "name": "Lakeside Credit Union", "logo": "data:image/png;base64,..." },
             { "name": "Lakeside Savings" } ] }
```

At most 50 banks, best match first, within 5 seconds. `logo` is optional, a PNG or JPEG data URL up to 32 KiB. The query
has 3 to 100 characters. Any failure is an empty list for the user, with the `banks_url` link still in the service's dialog.

### `POST /v1/accounts`

```json
{
  "service": "citybank",
  "connection_id": "0197a1c2-....0",
  "connection": null,
  "session": "Jx0v...",
  "balances_only": false,
  "start_date": 1772316000,
  "end_date": 1772402400,
  "interactive": true,
  "language": "uk",
  "timezone": "Europe/Kyiv",
  "callback_url": "https://econumo.example.com/import/bridge-callback"
}
```

- `connection` is what the bridge returned last time, or `null` the first time.
- `connection_id` is opaque text, one per user and service.
- `balances_only: true` asks for the accounts without transactions, as today; Econumo sends it to
  connect and to show the mapping, and leaves the dates out. Otherwise the dates follow today's rules (the user's local midnights, exclusive end,
  at most 400 days).
- `interactive: false` is the sidebar sync: the bridge must not ask the user anything, start a
  sign-in or make the bank send a code. If it would need to, it answers `needs_user`. "Still working"
  (a question with nothing to answer) is allowed: some syncs take minutes.

The answer is one of three, with status 200 (400 for a request the bridge cannot read).

**1. Accounts**, exactly in today's format, `errors` and `pending` rows included:

```json
{ "accounts": [ { "id": "checking", "name": "Checking", "currency": "UAH",
                  "balance": "1520.37", "transactions": [] } ],
  "connection": "v1.9fQ..." }
```

`org.name` stays, for an intermediary whose accounts belong to different banks. Today's `pending=1` has no counterpart: a
bridge that knows the holds always returns them.

**2. A question:**

```json
{ "ask": { "id": "q2", "text": "Code from the SMS",
           "fields": [ { "id": "code", "type": "code", "label": "Code" } ] } }
```

Econumo shows it and sends **the same request again** with the answers added:

```json
{ "...": "everything above", "ask": "q2", "answers": { "code": "004217" } }
```

Only `connection` may differ from the first request: it is always the newest one the bridge returned.

**3. An error:** `{ "error": "sign_in_again" }`, one of

| Code | Means | Econumo |
|---|---|---|
| `sign_in_again` | the connection no longer works, whatever `interactive` says | asks the user to connect again, with `connection: null` |
| `needs_user` | a sidebar sync has no connection, or one that still works but the bank wants the user | marks the connection "Sign-in needed"; asks nothing. The next sync by hand sends the same connection |
| `try_later` | the bank or the bridge has a problem; optional `retry_after` in seconds | says so; also used for an unknown code, any status but 200 and 401, and no answer |
| `unsupported` | this account or bank cannot be used | says so |

Status 401 means the secret is wrong: an operator's problem, shown as "temporarily unavailable" to
users and logged for the operator.

Any of the three may carry `connection`. Whenever it does, Econumo stores it at once in
place of the old one. The codes carry no text: a message from the bank worth reading ("set a new password in
the app") is shown first, as a question with `ok`.

### Questions

`{id, text, title?, error?, fields?, image?, link?, ok?, resend?}`. Text is plain, never HTML.

- **`fields`**: up to 8 of `{id, type, label, hint?, options?}`. Types: `text`, `password`, `code`,
  `choice` (with `options: [{value, label}]`), `date`. An unknown type is shown as `text`. Values are strings,
  passed on unchanged (`004217` keeps its zeros). `resend` and `callback_url` are taken and cannot be field ids.
- Every question has a new id, also when the same one is asked again after a wrong answer. A bridge without sessions
  makes up a random one and need not look at the `ask` it gets back.
  A field left empty arrives as an empty text.
- **`error`**: `wrong_answer` or `code_expired`, worded by Econumo above the question. Allowed on every kind of question.
- **`image`**: a PNG or JPEG data URL up to 512 KiB, for a captcha.
- **`link`**: `{url, returns?}`, https only, opened in a new tab; the button names the site. With
  `returns: true` (OAuth) the bank sends the user back to Econumo's callback page, and the answer is
  `{"callback_url": "..."}`; the dialog also takes that address pasted. The `url` must carry a random
  `state`, new for each question. The dialog takes only an address with the same `state`, and the bridge
  checks it too and accepts it once. Econumo refuses a returning link whose `state` is missing or shorter than 22 characters.
  The bridge uses PKCE where the bank supports it.
- **`ok: true`**: a message with an OK button; the answer is `{}`.
- **`resend: true`**: shows "Send the code again", answered with `{"resend": "1"}`.
- **None of these**: the bridge is still working, or waits for an approval in the bank's app.
  Econumo shows the text and sends the request again with this `ask` id and no `answers`.

### Sessions

Every connect and every sync has a `session`: a random id (128 bits) the browser makes up before the first request, sends
with each request and keeps beside the connection until it has the final answer. **A bridge that needs nothing between two
requests ignores it**: it gets the whole request again, with the answers, and simply goes on. That is right only when
handling the same request twice does no harm, such as reading accounts with a token. **If a request can make the bank do
something, such as send a code, the bridge must use the session.**

A bridge that keeps a sign-in open (the bank waits for the code) keeps it in memory under the `service`,
`connection_id` and `session` together:

- The first request with a session starts it. The same request again joins it: it gets the open question or the
  final answer. So an answer that was lost, even the very first, is repaired by asking again.
- **A question is answered once.** A repeat of an answered `ask` id does nothing and gets what is open now,
  so a double click or a resend never sends a code twice. A wrong code
  comes back as a new question with a new id.
- To ask "what now?" after a question with nothing to answer, the browser sends its `ask` id without `answers`.
- A request with an `ask` for a session the bridge does not know gets `{"error": "try_later"}`, never a new sign-in. For
  the same reason the browser repeats a first request only when the user presses the button again.
- A bridge answers within 30 seconds; if it needs longer, it answers with a question that has
  no fields, and goes on working.
- It ends 10 minutes after the last request (or when the bank's code expires). The final answer is
  kept 5 minutes. A restart of the bridge ends all sessions.
- At most 3 sessions per `service` and `connection_id`, finished ones included (a new one ends the oldest), a limit in total, and
  30 minutes for each. After 5 wrong answers or 3 codes sent again the session ends with `try_later`.
- `"cancel": true` with the session ends it. The answer is `{}`, also for a session the bridge does not know.
  Econumo does not read it, so a bridge without sessions needs nothing for this. The browser sends it only when no request
  of that session is still on its way, so a delayed first request cannot start a sign-in after it.

Econumo keeps nothing about a session on its server: it checks on every request that the connection
belongs to the user and sends its current `connection_id`. It sets `callback_url` from its own configured address and never takes
it from the browser, and it checks `service` against the connection, the format of the ids and the length of the period.

### Encrypted answers (optional)

A bridge that wants its answers unreadable on the way adds a public key next to `services`:

```json
{ "answer_key": "mXb0...", "services": [ ] }
```

The browser then encrypts the answers, and the request carries `answers_sealed` in place of `answers`:

```json
{ "...": "everything above", "ask": "q2", "answers_sealed": "Zk3v..." }
```

- The scheme is HPKE (RFC 9180), base mode, with X25519, HKDF-SHA256 and AES-256-GCM. `answer_key` is the
  32-byte public key; `answers_sealed` is the 32-byte `enc` followed by the ciphertext; both base64url without padding.
- `info` is `econumo-bridge answers`, `service`, `connection_id`, `session` and the `ask` id, joined
  by line feeds; none of them may contain one. So a copied answer fits no other question or connection.
- The text inside is the JSON of `answers`, filled up with spaces to a multiple of 256 bytes, which hides the length
  of a password.
- A bridge with a key refuses readable `answers`. Once Econumo has seen a key from a bridge it requires one: if the
  key later goes missing, Econumo asks no question for that bridge, and `bridge:add` refuses it until the operator
  has run `bridge:remove`. So a
  mistake in a bridge's settings never turns into a readable password. An `answer_key` that is not a valid 32-byte key counts
  as seen and unusable: Econumo asks nothing, and `bridge:add` fails.
- Answers that do not open (the key changed) get the same question again with a new id and no `error`. Econumo reads
  `/v1/services` again before it shows it.
- `core` does all of this and derives the key pair from the first `BRIDGE_KEY` entry, so an operator sets up nothing
  more: HKDF-SHA256 over the entry's text as written, no salt, info `econumo-bridge answer key`, 32 bytes used as the X25519
  private key. Answers encrypted to the key of a later entry still open. A bridge author may make the key pair any other way.
  A bridge without a key works as described above.
- `docs/econumo-bridges-vectors.json` holds test vectors, opened by a Go and a web test.

This hides answers from a proxy, from Econumo's logs, memory and crash dumps. It does not stop someone
who controls Econumo's server or the proxy, because both deliver the page that encrypts. A bank's OAuth return
still passes the proxy as an address. Its code works once, and with PKCE only for the session that asked for it; without PKCE,
whoever reads an unused code in the proxy's log could use it.

### The connection

`connection` is any text up to 1 MiB that the bridge needs next time: a token, cookies, a device id.
Econumo keeps it for the user, locked with their passphrase ("One connection on all devices"), and passes it along.

- **The bridge MUST encrypt it** with a key only the bridge has, using authenticated encryption
  (AES-256-GCM or similar) with `service` and `connection_id` as additional data. One that does not open is
  `sign_in_again`. That is one function of about ten lines; the examples show it in Go and Python.
- **A bank that replaces its token at every use**: the bridge answers as soon as it has the new connection, with "still
  working", and does not wait for the end of the sync. Econumo's server stores it before
  it passes the answer on. If the answer is lost on the way to the server, the session's id brings it again for 5 minutes.
- A connection may be unfinished, for example hold only a device id the bank should see again. The bridge must be able to go on from
  it. The user is connected when accounts arrive, not when a `connection` does.
- So a copied database or a log alone reveals nothing, not even together with the bridge's key, and a copy cannot be used for
  another user.
- **Signing out**: `connection_id` is `<source id>.<number>`. Econumo deletes the connection and raises the number on
  "Sign out", and no older copy opens any more. The mappings and the history stay.

### Ending a connection at the bank

Some services must be told when a connection is over: Plaid bills for each one until it is removed. An answer that carries a
`connection` may also carry `disconnect_ticket`, a text up to 16 KiB that the bridge encrypts with its own key and another purpose in the
additional data, so a ticket never opens as a connection, nor a connection as a ticket. Econumo
stores it and, once that connection is over, sends

```json
POST /v1/disconnect
{ "service": "plaid", "connection_id": "0197a1c2-7d1e-7c44-9b0a-3f5d2c1b0a99.0", "ticket": "v1.p2Jx..." }
```

- The answer is `{}` with status 200 once the connection is over, also when it was gone already. Any other answer, `{"error": "try_later"}`
  for example, makes Econumo try again later. A ticket that does not open gets `{"error": "unsupported"}`: Econumo keeps it, tries once a day
  and logs it for the operator, because the bank may still be counting that connection.
- A ticket goes out together with the connection it ends. Without one, it belongs to a failed sign-in, and Econumo ends it at once.
- One connection has one ticket. A new one replaces the old one, and a bridge sends a new one when the old one would stop working.
- Econumo keeps a ticket even when it can no longer use the rest of the answer, for example after the user signed out meanwhile.
- A ticket can only end a connection. It never brings accounts or a new connection.
- A bridge that sends no ticket is never asked, so a simple bridge has nothing to write. `core` answers the route for all its
  services, and a service that needs it sets one function.

### Rules a bridge must follow

Today's rules stay: account and transaction ids never change, are trimmed, and are unique
(account ids ignoring case); every booked transaction is inside the requested dates; an answer
is under 16 MiB; no secrets in any text. New ones:

- Compare the secret in constant time; it has at least 32 characters.
- Encrypt `connection` as above. Write nothing about a user to a disk, and keep nothing in memory longer than a
  session and the 5 minutes after it.
- Never log a request or an answer.
- With `interactive: false`, never cause a code to be sent.
- Never repeat by itself a bank request that sends a code.

### Growing

A new optional feature gets a name. A service that cannot work without it lists the name in `needs`, and
an Econumo that does not know the name shows the service as "needs a newer Econumo". Nothing that
exists changes its meaning. Reserved now, built only when needed: `file` as a field type (statement upload).

## Keeping passwords safe

Passwords and codes start in the browser and end in the bridge. In between they pass Econumo's server and whatever
stands in front of it. Rules for our cloud, and advice in the self-hosting guide:

1. **A private network between Econumo and the bridge.** The bridge publishes no port. On one
   machine it is the Compose network; between machines a WireGuard or Tailscale link, or https.
   Plain http is allowed, as today, because the operator chose the address.
2. **Encrypted answers wherever a proxy stands in front.** A CDN proxy can read what passes, so every bridge of
   our cloud must publish an `answer_key`; `bridge:add` says whether one does. The guide recommends the same to
   self-hosters with a proxy.
3. **Nothing reaches a disk by accident.** Core dumps and swap are off for both services.
4. **A locked-down bridge.** Read-only container, no volume but its settings, no capabilities, no route to
   Econumo's database, and a firewall that lets it reach only the hosts of its enabled banks. This matters
   most: a bridge runs connector code written by others.
5. **A leak check in CI, on both sides.** It connects to the fake bank with a marker password
   and code, syncs, fails a sign-in and times one out, then searches Econumo's logs at debug level, its
   whole database and the audit log, and the bridge's logs. With a key it also searches the requests that reach Econumo. Any hit fails the build.

In Econumo, request and answer bodies of these routes are never logged, and the values are never
part of an error, trace, analytics event or audit entry.

**What this does not cover**, stated in the user guide: whoever controls Econumo's server, a
compromised bridge or connector (which is why every connector is reviewed before it is enabled), and malware
on the user's device. A stored connection opens only with all three: Econumo's database, the bridge's key and the user's
passphrase. A disconnect ticket is the exception the maintainer accepted: it has no passphrase lock, because it must work after a forgotten passphrase, so the database and the bridge's key
open it, and for Plaid it holds the token.

## Econumo's side

### Adding a bridge

```
openssl rand -hex 32            # BRIDGE_SECRET, given to both sides
openssl rand -hex 32            # BRIDGE_KEY, encrypts connections, stays in the bridge
econumo bridge:add "Example" http://example-bridge:8192     # asks for the secret on standard input
```

`bridge:add` calls `/v1/services`, shows what it found and only then saves. The same name again replaces
the address and secret. `bridge:remove` hides the bridge and keeps users' data. A running
server notices a change within a minute. The existing `bridge:list`, `bridge:rename` and `bridge:delete` cover today's
bridges until v2; how both kinds share the names is the builder's call.

`BRIDGE_KEY` may hold several keys, comma-separated: the first encrypts, all of them open. The secret sits in
Econumo's database: whoever steals it can call a bridge they can reach, but gets no user's bank
access from that.

Econumo never follows a redirect from a bridge, uses no proxy from the environment, and checks
certificates as usual on https. Service lists are cached for a few minutes; a service that disappears is hidden with
its data kept.

### Database

- A `bridges` table: id, name, address, secret, whether an answer key was seen, added at.
- A connection is an `import_sources` row: `provider` = `ebridge:<bridge id>:<service id>`,
  `credential_ciphertext` NULL, and two new columns: the number in `connection_id`, and the connection id the last accounts came through (below).
- Mappings, links, events, runs, rules and suggestions keep their tables: they key on `source_id`. But parser, name and
  enabled state are looked up by the exact provider and filled at start (`ingest.go`, `internal/server/services.go`), so services
  found at runtime need a lookup by the `ebridge:` prefix that is safe to use from several requests.
- Holds need changes wherever `isBridgeSource` is used (`internal/imports/pending.go`, `source.go`, `pending_read.go`,
  `sync.go`, `accountlink.go`, `service.go`). Today a reconnect changes `credential_ciphertext`, which clears the holds and
  rejects late answers of the old bank login. Here the connection's number does that: whatever ends a
  connection raises it and clears the holds, and nothing is written once it has changed.
- An accounts answer may carry `fetched_at` (Unix seconds; `core` sets it): when the bank was read. Without it, or with a time in the
  future, the answer is new. A final
  answer that is asked for again keeps its time, and holds older than those already applied are not applied.
- Before an import commits, the number is compared under the source lock, so a sync that was running
  when the user pressed Disconnect imports nothing.

### One connection on all devices

**The keys.** Econumo already has a passphrase for the access URLs of `simplefin` and today's bridges: it opens a data key,
which each device keeps in a form no script can read. The same passphrase serves here. Beside the data key the browser makes a key
pair (X25519). The server stores the public half as it is and the private half encrypted with the data key.

- **The server locks, a device opens.** When a bridge returns a connection, the server encrypts it to the public half (HPKE, as
  for the answers) and stores it, with its ticket in the same transaction, before it answers the browser. It cannot open what it stored.
  A request that has gone out to the bridge is finished and stored even if the tab closes. For a sync the browser opens the stored connection
  and sends it, still in the bridge's encryption, with each request; it keeps it in memory only.
- **Stored** in `import_bridge_connections`: source, connection id, ciphertext, and a revision that rises with every write.
  `get-bridge-connection` returns them to their owner, never cached; `get-source-list` says only whether there is a connection, because
  that list is kept in the browser's storage.
- **A new device** shows the connections with "Enter your passphrase". After that it syncs like the first one.
- **First connection**: choose a passphrase, at least 12 characters, typed twice. One passphrase for everything.
- **Forgotten passphrase**: a new one makes new keys. In the same transaction the server ends every stored bridge connection,
  because none can be opened any more. Mappings and history stay, and the user connects each bank again. `simplefin` and today's
  bridges need a reconnect too, as they do today; the form says so before.
- The stored key has a revision, and `set-credential-key` names the one it replaces. So two devices that choose a first passphrase, or add
  the pair to an older key, at the same moment do not overwrite each other. A browser too old to name one is refused once there are
  bridge connections to lose.

**The connection id is the sign-in.** Whatever ends a connection (Sign out, `sign_in_again`, a new passphrase) deletes it, raises the number and clears the holds in
one transaction. A sign-in from nothing therefore always has a number of its own, and every late request or answer with an older one is refused.
A `connection` that comes with `sign_in_again` is not used.

**One sync at a time.** The server, which is one process, gives a source to one session and handles that session's requests one after another. The first request of another
session gets `busy` while the first works, for at most 60 seconds after its last request. A sidebar sync then leaves the source alone; a user who pressed Sync waits.
A session that only waits for its user to type gives way to another device's user, and its next answer gets `try_later`. The first request names the revision it read;
if a newer one exists, the browser reads again. After a restart of the server only the revision protects, which can cost a new sign-in. The sidebar syncs a source only
once the interval its user chose (1 hour to 1 month, a day by default) has passed since the server's last sync,
whichever device made it (mapping an account is not a sync).

**Tickets** are in a table of their own, `import_bridge_tickets`, without foreign keys. A ticket is current while its connection id is stored. A worker sends every other
one to its bridge until the bridge confirms, waiting longer after each failure, up to a day.
So every way a connection can end is covered without a hook in each: Sign out, Disconnect, a new passphrase, `sign_in_again`, a
deleted account. Sources that never got accounts are deleted after a day. `bridge:remove` hides the bridge at once and ends its connections; Econumo keeps its address and secret
until the last ticket is confirmed, and `bridge:list` says how many are left, so the operator knows when the bridge can be stopped.

**Several connections at one service.** `start-bridge-connection` makes a new source every time, or goes on with the one it is given.
Pages go by source, not by provider. A source is named after its bank when all its accounts name one bank, with "via" the service below; otherwise after the
service. Somebody who picks a bank or a service that has a connection with that name is asked: open it, or connect another login.

### Server and browser

- A provider beside `simplefin` that speaks `/v1/accounts`; it shares today's parser for accounts and
  transactions. One new route relays a request from the browser and either returns the
  question or imports the accounts.
- The browser runs one request at a time per source over its tabs (a Web Lock) and keeps only the id of the running session.
  Econumo checks the number again before it passes any answer on, and stores a `connection` only while its source, number and session are
  current, so a late answer cannot bring back a deleted one. Accounts are imported on the same condition.
- Econumo checks the bridge's limits itself. Images and logos are taken only as PNG or JPEG data URLs, checked by content, size and
  dimensions, never as an address. At most 50 `errors` of 300 characters are kept. A question over a limit counts as `try_later`.
- The relay route takes request bodies up to 2 MiB; the shared JSON decoder stops at 1 MiB.
- `/v1/services` answers up to 4 MiB. Limits per user on starts, on requests held open and on requests
  that carry answers, so nobody can guess passwords or flood a phone through a bridge without sessions. The browser waits before asking "what now?"
  again if the bridge answered at once.

### What the user sees

- **Settings, Automatic import** (`/settings/institutions`): one page for every connector, in place of a Settings entry per provider. It lists
  the connected ones (SimpleFIN and today's bridges included), each with the first thing to do there: enter the passphrase, sign in, a sync problem,
  choose where its accounts go, or else its last sync. Below, "Available connectors": Apple Wallet, the services that reach many banks
  (SimpleFIN, Plaid) and today's bridges, as tiles, so that they do not read as more banks (on a phone one row, which scrolls sideways when there are more than three). They are always in sight, whatever is searched, because a bank may work through
  one without being listed. Then "Find your bank": one field where the user types a bank's name, and the list of banks. The
  built-in SimpleFIN is not offered: only who has it connected sees it, above, as "SimpleFIN (legacy)". The direct banks come first, then those that a service lists by name, each "via" it: at most 500, those of the user's countries first. Without such a service on offer, a line says when only a search finds the rest. Five rows show at first, and once a bank is connected the search and the list are folded behind "Show". Only what the operator offers is listed, never a directory of all banks. A connected service
  stays on offer only without a `signup_url`, where another bank is another connection. Each connector
  opens its own page, with its own import history. Apple Wallet is on this page too, always the first row: among the
  available ones until it is set up, then among the connected. Without a bridge it is the only row and there is no search. Getting started offers "Your bank", which opens this page, when a bridge offers one. Econumo searches the names, aliases and banks of all services of all bridges:

  ```
  Available connectors
  [icon]            [logo]            [logo]
  Apple Wallet      Plaid             SimpleFIN
  On your iPhone    US and Canada     US and Canada

  Find your bank
  [ lake                                   ]

  Lakeside Bank
  Lakeside Credit Union    via SimpleFIN
  Lakeside Savings         via SimpleFIN

  Can't find your bank? It may still work with one of the connectors above.
  ```

  - Every row also says which bridge it comes from ("TON via ZenMoney"), by the name the operator gave it, unless it has that
    name itself. Typing the start of that name, or of an intermediary's, finds everything it offers, below the banks with such a name.
  - A direct connection comes before one through an intermediary. When a bank can be reached both
    ways, both are shown.
  - Choosing a "via" row first says what is needed: "Lakeside Credit Union connects through SimpleFIN.
    You need a SimpleFIN account with this bank added to it", with a link to `signup_url` and
    Continue. Without a `signup_url` the user needs no account there, so it connects at once.
  - If the user already connected that intermediary, it says so and opens that connection: the
    bank is added on the intermediary's site and appears at the next sync. No second connection is made.
  - Services and their `banks` are matched on Econumo's server with the app's usual fuzzy search and appear at
    once. From 3 characters on, after a short pause in typing, Econumo also asks the services with
    `bank_search`, and their rows are added below when they arrive.
  - Only the typed text goes to such a bridge, and from there to the intermediary, with nothing about
    the user. It is not logged and not sent to analytics.
  - One line ends the list, also when nothing was found.
  - Choosing a service itself (Plaid, SimpleFIN) links to its `banks_url` in the dialog: "See which banks Plaid supports".
- **Connect**: the dialog walks the questions, then account mapping as today.
- **A connection's page**: Sync, history, Disconnect, pending holds as today, plus "Sign
  out", which ends the connection on every device and keeps mappings and history. A device without the key asks for the passphrase.
- **Accounts** a bank reports are saved as ignored: nothing of them is stored until the user maps them, and
  the next sync brings their transactions.
- **Sidebar sync**: only services with `background: true` and a mapped account, once the chosen interval has passed. `needs_user` marks the row and the Inbox.
- **Callback page** `/import/bridge-callback`: static, never from the service worker's cache, sent with
  `Referrer-Policy: no-referrer` and `no-store`. It hands the address to the open dialog over a
  same-origin `BroadcastChannel`; the bank's page is opened with `noopener`. It loads no analytics. If no open dialog takes the
  address, it says: "Paste this only into your own Econumo. Never send it to anybody. If you did not start this, close the page."
- Offline: connect and sync are disabled. Desktop local mode: a pointer to Cloud mode.
- Today's SimpleFIN and bridge pages keep their addresses and behavior until v2; the Automatic import page links to them.

### v2

SimpleFIN and today's bridges move to this protocol and Econumo's provider code goes. Sources keep
their rows, mappings and history under the new provider ids. A device that unlocks today's stored access URL
with the passphrase passes it to the SimpleFIN bridge as the answer to its first question; the
server copy is dropped after 90 days. Turning one of today's bridges into a new one means
moving `/claim` into a question and `/accounts` from GET to POST; its transaction code stays. Details are
designed with v2.

## Bridges

`econumo/bridge-kit`, AGPL-3, in Go, is what bridges are written with:

- `core/`: a helper library, not a requirement: secret check, encrypting the connection, sessions
  (a provider is a plain function that calls `Ask` and gets the answer back), and an HTTP client that reaches
  only listed hosts.
- `checker/`, the examples and the fake bank.
- Each real bridge (`econumo/bridge-simplefin`, `econumo/bridge-zenmoney`) imports it.
- Contributions: DCO sign-off, tests against recorded and anonymised answers, review as trusted code. Merged is
  not enabled: each deployment picks its services.

**Token example** (Go and Python): one file each, without `core`, for a made-up bank with an API token. It
is the page a new author reads first, and proves the test at the top of this design.

**Fake bank**: uses every kind of question; for tests and the checker.

**SimpleFIN bridge**: one question, the setup token; then today's requests, only to SimpleFIN's own hosts. A sync over
45 days is asked in pieces: SimpleFIN warns above that and cuts above 90. It has
`bank_search`, off until the admin turns it on: the bridge passes the query to SimpleFIN's public search page
(`https://beta-bridge.simplefin.org/search-institutions?query=...`), reads names and logos from the page and answers with
them. Checked on 2026-12-22: `rbc` gives 11 banks in 0.3 seconds.

- It is a page for people, not an API, so it can change without notice. The bridge treats a page it cannot read as a
  failure and logs that, a daily check of a known bank warns us, and the user still has the `banks_url` link.
- To be a polite guest: answers are cached for a day, at most one request a second goes out, and the bridge names itself in
  `User-Agent`. We tell SimpleFIN before the cloud uses it, and ask whether they would rather offer an API.
- The bridge fetches the logos itself, only from the host that page uses, and sends them inside the answer, so a user's
  browser never contacts a third party. The page's placeholder logo is left out.

**ZenMoney bridge**: ZenPlugins connectors in goja (pure-Go JavaScript).

- The bundles are built from the pinned commit with ZenPlugins' own build and committed with their hashes. Only the
  obfuscation is off, and big-number powers and argon2 come from the host: in goja they took up to minutes. CI builds them
  again and compares, so a reader can prove where they come from. They stay under ZenPlugins' GPL-3.
- Each session runs its connector in a separate process that has no network and no environment: the bridge makes every
  request for it, only to the hosts listed for that connector. A connector that hangs or eats memory is ended alone.
- 66 of the 104 connectors are offered; the bridge's README lists them and why the others are not. Five (`ukrsibbank`,
  `postal-savings-rs`, `trading212`, `etherscan` and `yandex-money`, which needs the operator's app) are tested with made-up banks that
  answer like the real ones. For the others a test proves that the form works and the connector reaches its bank. Of
  the real services only TON has been tried, with a public wallet address.
- `readLine`, `alert` and an OAuth `openWebView` become questions; the script stays paused in
  its session meanwhile. `getData`/`setData`/`saveData` and cookies live in `connection`; after a `saveData` the next
  answer carries the new copy. The sign-in fields come from `preferences.xml`.
- **Dates.** A connector takes no end date and starts at its own saved date minus 14 days. The bridge gives it the
  requested start as that saved date and drops the rows outside the range.
- **Accounts on connect.** A connector returns accounts and transactions together. For `balances_only` the bridge marks
  every account as skipped, asks for a short range and drops the rows.
- **Banks that want the user at every sign-in** (an approval or a captcha each time, as in `postal-savings-rs` and
  `bidv-vn`) would ask twice to connect: once for the accounts, once for the first sync. For these the bridge fetches
  400 days at once and keeps the result in memory for 5 minutes and for one sync, so the first sync asks nothing. A random id in the returned
  connection ties the result to that sign-in: a request with another connection does not get it. They get
  `background: false`.
- **Errors.** What the user typed into the sign-in form goes into the connection only after the bank accepted it, and a refusal
  removes it, so repeated syncs cannot lock an account. Wrong
  details bring the form again with `wrong_answer`. A wrong code ends the connector, so
  the user reads its message and starts again; the bridge never restarts it by itself, because that sends a new code.
- **Amounts.** A movement without an amount in the account's currency is left out and named in `errors`.
- **OAuth app details** (id, secret, registered return address) come from the operator's settings file, not
  from the public image: the build puts placeholders into `config.json` and the bridge replaces them at start. Without
  them the service is not offered. If the registered address is not this instance's callback page, the user pastes the
  address. The bridge always sets its own `state` in the address and checks it, and gives the connector back the one it
  sent, or none (`yandex-money`).
- **No unattended codes.** 27 of the 52 connector codebases that use a code, a captcha or an approval never
  check whether they run unattended. A connector gets `background: true` only after a review of its code found
  no way to a question or a code without the user.
- **Silent approvals.** `postal-savings-rs` and `raiffeisen-business-rs` wait for an approval without telling the
  user; the bridge's own list supplies the text and the request that starts the wait.
- Each session is its own process, which also gives it the user's time zone (goja has one for the whole process, and some
  connectors date rows by local midnight): no files, clean environment, limits on memory and time, network only to the connector's
  hosts. `trustCertificates` applies only to those hosts.
- Many connectors leave the id of a movement empty. The bridge makes one from the time, the amount and the payee, with
  a number for equal rows, so the next sync gives the same id unless the bank changes the row.
- A connector that does not work unchanged, or gives wrong amounts for ordinary payments, is not offered.
- Updates of the pinned commit arrive as a pull request with the diff of enabled connectors, and are reviewed.

### What the connector test showed

On 2026-12-22 four connectors from commit `94b0b42` ran unmodified in goja against a fake bank, behind a throwaway
`POST /v1/accounts`: `trading212`, `ukrsibbank`, `postal-savings-rs` and `yandex-money`. No real bank was contacted, so how
real banks behave (whether they replace tokens, or block a server) is still open.

**Works as designed**

- All four build without a network once dependencies are installed, in 7 to 14 seconds, to 0.7 to 1.7 MB. Loading one takes
  about 0.3 to 0.6 seconds, a paused session about 2 MB.
- A sign-in stayed paused for 5 minutes in the middle of a code question and then finished. A code with leading zeros and a
  password with quotes and Cyrillic arrived unchanged.
- The same answers sent twice at once, sent again later, and a lost answer: one code sent each time. A session or connection
  under another `connection_id` was refused. A session left open ended, and no more requests reached the bank.
- `ukrsibbank` in a sidebar sync without a working session: `needs_user`, no code sent. Connect and then sync: one code.
- OAuth: placeholders replaced in the built file, a forged `state` refused, the code reached the connector.
- The bridge can tell from the requests when `postal-savings-rs` starts and stops waiting for the approval.

**Changed because of it** (the rules above already say so)

- The browser makes up the session id. In the first version the bridge did, so a lost first answer could not be asked for again
  and a second try sent a second code. With the browser's id, three lost first requests sent one code.
- `trading212` waits at least a minute for its export, in every sync and even for `balances_only`.
- `ukrsibbank` replaces its tokens at each sync. If the bank refuses the old ones, as the fake one did, a tab closed
  mid-sync cost a new sign-in and a new code. Handing the connection out at once avoided it, and so did coming back with
  the same session. One case is left: that very answer is lost and the user returns after more than 5 minutes.
- `postal-savings-rs` asked for two approvals to connect; with the result kept, one.
- Dates by local midnight, failed sign-ins that still save, and wrong codes that end the connector.

**Open, for the connector's review**

- `ukrsibbank` gives the second half of a currency exchange the id `<first id>:<account>` while the bank lists only one half,
  and the bank's own id once both are there. A sync between the two would import that half twice. The volunteer's account
  must show whether the bank ever lists one half alone; if so, the bridge leaves such a half out until it has its own id.
- `bidv-vn` (read, not run): a captcha at every sync, once also an approval in the app, and never a sidebar sync.

### Connector types

Every ZenPlugins connector, sorted by the hardest thing it asks of the user (read from the code at
commit `94b0b42`, not run; 104 connectors, without the shared `faktura` code and the `bootloader` and
`example` tools).

| Type | Count | Connectors | Question used |
|---|---|---|---|
| API key or wallet address | 19 | altyn-wallet-ab, bankofgeorgia-business-ge, binance, bingx, bitget, bscscan, bsb-business, btcscan, bybit, etherscan, interactive-brokers, mexc, okx, qiwi, solana, tonscan, trading212, tronscan, westernbid | fields |
| Login and password | 10 | forwardbank, kaspi-business, neobank-by, paritetbank-by, priorbank, rl360.com, rrbbank, statusbank, vtb-by, zepterbank-by | fields |
| Login, then a typed code | 47 | by SMS or push: akbank-tr, alfabank-by, alfabank-ua, apelsin-uz, artsakhbank-am, bankofgeorgia-ge, basisbank-ge, bcc-kz, beeline, belagroprombank, belinvestbank, belswissbank, belveb-by, bgpb, bnbank, chelinvest, cifrabank-ru, click-uz, credo-ge, dabrabyt, epayments, idbank-am, ininal-tr, isbankasi-tr, kapitalbank-az, kapitalbank-uz, kredobank-ua, kykyryza, levoberezhny-ru, maibank-md, moldindconbank, mtbank, oschadbank, otpbank-ua, primsocbank-ru, pumb, sberbank-by, skbbank, solutionbank, tbc-ge, timo-vn, ukrsibbank; from the bank's app or a token: altabanka-rs, otpbank-rs, raiffeisen-rs; by email: jupitercard, q-pay | fields |
| Approval in the bank's app | 4 | ameriabank-am, postal-savings-business-rs, postal-savings-rs, raiffeisen-business-rs | message, waiting |
| Captcha image | 2 | bidv-vn, vietcombank-vn | image with a field |
| OAuth on the bank's page | 4 | modulbank, tinkoff-business, tochka, yandex-money | link that returns; needs a registered app |
| Controlled browser | 6 | belarusbank, denizbank-tr, hapoalim, inecobank-am, papara-tr, zen-com | not possible on a website (some have another sign-in path) |
| Statement file | 11 | eubank, ffin-kz, fortebank, halyk, homecredit-kz, ibt-tj, kaspi, mbank-kg, oplati-by, simbank-kg, yettelbank-rs | not needed: Econumo imports statement files itself |
| Photo of the user | 1 | bancoguayaquil-ec | not supported |

So the questions cover the sign-in of 82 connectors as they are, and of 4 more with a registered app.
Whether each one works is a separate matter: a bank may block the bridge's address, and up to 46 connectors
leave some movement ids empty. An empty id on the other side of a transfer (as in `ukrsibbank`) does no harm.
`alfabank-ua` can ask for a card's CVV and is not offered.

## Build order

0. A throwaway test of real connectors against this protocol, before the guide for bridge authors is written.
1. The guide, the kit with the examples, `core`, the checker, the skill.
2. Econumo's side.
3. The SimpleFIN bridge.
4. The ZenMoney bridge, first with `ukrsibbank`, tried on a real account by a volunteer.
   Steps 0 to 4 are one piece of work: the protocol stays a draft, and no release turns it on, until
   both bridges sync into Econumo.
5. More connectors, one review each.
6. v2.

## Risks for the maintainer

- **Bank terms and blocking.** Most ZenPlugins connectors use banks' private app APIs. From one cloud
  address a bank can block everyone, and its terms may forbid it. Which services the cloud offers is the
  maintainer's call, one by one.
- **Who reviews connector updates** when a bank changes its API.
- **The proxy in front of the cloud** still sees everything else Econumo shows, transactions included, as it does today.

## Left to the builder

Command names until v2, error wording, analytics event names, limits not given here, the settings file's
format, the kit's layout, regression-plan items.

# Transaction import

Apple Wallet, SimpleFIN, operator bridges, pending rows, rules, AI rule suggestions and CSV
import into shared accounts: `internal/imports`. Fuller sources: the specs named below; guide
`docs/import-bridges.md` and `docs/econumo-bridges.md`. The CSV import wizard (SPA) is in `frontend.md`; what the AI may see is
in `ai.md`; `ECONUMO_IMPORT_*` settings are in `configuration.md`.

Spec `2026-08-15-transaction-import-design.md`. 44 routes under `/api/v1/import/`; no MCP
surface.

- One `import_sources` row per user per provider. Apple Wallet is a push provider (scope
  `ingest` PATs): a card starts `unmapped` and its events queue until mapped to an OWNED
  account or ignored. Ingest never fails the request on a bad transaction.
- **Bank accounts are ignored by default** (`ignored.go`; every provider but Apple Wallet): an
  account a bank reports for the first time, at connect or at a sync, is saved as an `ignore`
  link with its name and currency, so every device lists it. A sync stores nothing of an account
  that is not mapped (no event, no ledger row), so the first sync after the mapping finds its
  rows new; mapping itself starts no run unless rows wait. Unmap and Ignore are the same here:
  back to ignored, waiting rows and their events deleted, seen rows kept as the dedupe memory.
  Only an account with rows still waiting from before is `unmapped`. Link, unlink and ignore
  take the source lock first.
- `import_sources.sync_interval_hours` (`update-source-sync-interval`, 1 to 720, default 24)
  limits only the app's own sync button: `sidebarSync.ts` syncs a source with a mapped account once
  that time has passed since `last_synced_at` (any device), and at least 10 minutes after the last
  attempt. There is no timer, and the source's own "Sync now" has no limit: the server cannot
  sync alone, because only the user's passphrase opens the access.
- SimpleFIN is a pull provider: the browser encrypts the access URL with a
  passphrase-wrapped key; the server stores only ciphertext. The plaintext URL travels in
  request bodies and is never persisted, logged or put in an error.
- **Bridges** (spec `2026-12-08-import-bridges-design.md`): enabled providers are a positive
  registry wired in `internal/server/services.go` (SimpleFIN, then each `bridge:<id>`, one
  `simplefin.Client` each); a source whose provider is not enabled is hidden and refused with
  `import.provider_unsupported`, its data kept. `claim-setup-token` takes an optional
  `provider` (empty = `simplefin`), the six pull routes mount while SimpleFIN or any bridge
  is enabled, and `get-bridge-list` (always mounted) returns names, never addresses. A bridge source is shown under its CONFIGURED name everywhere (the server
  fills it into results); one passphrase-wrapped key serves SimpleFIN and every bridge.
- **Econumo bridges** (guide `docs/econumo-bridges.md`, spec
  `2026-12-20-econumo-bridge-protocol-design.md`): bridges with questions, many users and many
  banks. Provider `ebridge:<bridge id>:<service id>`. An operator adds them with `bridge:add`
  (table `import_bridges`, read at most once a minute, no restart); `ebridge.Directory` keeps
  their service lists in memory and never waits for a bridge inside a DB transaction
  (`Find` answers from memory, `Get` may ask).
  - `call-bridge` relays ONE request of a sign-in or a sync: the answer is a question, an error or
    accounts. Econumo keeps no session: the browser chooses its id and repeats the request with
    the answer. **Answers, the sealed answers, `connection`, `session`, question and search texts
    are never logged, traced or put in an error**, and only the connection is stored, encrypted.
  - `connection_id` = `<source id>.<import_sources.connection_number>` IS the sign-in, one for all of the
    user's devices; a user may have several sources at one service. Whatever ends it (Sign out,
    `sign_in_again`, a new passphrase, `bridge:remove`) goes through `endConnection`: in one
    transaction it deletes the stored connection, raises the number and clears the holds. A request
    with an older number is refused (`import.bridge_connection_ended`) before it reaches the bridge;
    the relay checks it again after the bridge answered and once more under the source lock.
    `import_sources.login_id`: NULL = never connected (hidden from the source list, deleted after a day; a new sign-in abandoned at a signed-out source is ended after a day too),
    otherwise the connection id that brought accounts last; the source is connected while the two are equal.
  - The connection is stored in `import_bridge_connections` (`ebridge_seal.go`): the browser makes a key
    pair with the passphrase (`import_credential_keys.public_key`, `private_key_ciphertext`), the
    server encrypts to the public key and cannot open what it stored. It is saved, with its ticket in the
    same transaction, BEFORE the answer goes to the browser, because a bank may have replaced its
    token. `set-credential-key` names the revision it replaces (0 = none), so two devices cannot
    choose a passphrase over each other; replacing one ends every connection of the user.
  - One session per source at a time (`ebridge_lease.go`, in memory; the server is one process). Another gets
    `busy`, a first request with an older copy gets `outdated`; both carry `noAnswer`. A
    session that only waits for its user to type gives way to a new one started by a person.
  - Tickets (`ebridge_tickets.go`, table `import_bridge_tickets`, deliberately without foreign keys: a ticket outlives
    its connection, source and user). A ticket is due once its connection id is stored nowhere; a
    worker sends due ones every minute, one failure per bridge and pass, with pauses from 1 minute to 24
    hours. `ErrTicketRefused` keeps the ticket and tries daily. The ticket and its text are never logged.
  - `noAnswer` in an answer: the bridge did not answer the request, so its session may be open. The
    browser keeps the session's id then and a retry goes on with it instead of causing a second code.
  - Answers are sealed to the bridge's key when it has one (HPKE; `web/src/features/imports/bridge/answers.ts`).
    Once a key was seen (`answer_key_seen`) readable answers to that bridge are refused, and
    `bridge:add` refuses the bridge without a key, until `bridge:remove`. Go and the browser agree through `docs/econumo-bridges-vectors.json`
    (`internal/test/bridgevectors`, `web/src/test/bridge-vectors.test.ts`; `UPDATE_GOLDEN=1` on
    each test seals its half again).
  - `callback_url` is built from `ECONUMO_URL`, never from the browser; without it the bridge gets
    an empty one. A sync's rows go the same way as a pull provider's (`importFetched`), so mapping,
    rules, pending rows and history are shared.
  - `search-bank-list` matches the services and the banks they list in memory (50 by their own name at most); the start of the
    bridge's or the intermediary's name brings in all it offers, below those (500 in all). `bridge` is the operator's name of the
    bridge, which the rows, the sources and the page of a connection show (`viaNames`). Without a
    query it lists them (`listBanks`), 500 banks at most, and `moreBanks` says that a search finds more; `hub` marks a service
    that reaches many banks (`isHub`), which the page keeps above the search whatever is typed; `remote=1` asks the
    bridges that search elsewhere and returns only what they add.
- **Pending rows** (spec `2026-12-09-pending-bank-transactions-design.md`): bridges only
  (`simplefin.Options.Pending`); a snapshot of the bank's holds, not transactions (no
  revision bump, no counters, never in balances). Stored per mapping in
  `import_pending_transactions` (at most 200), written under the source-then-link lock with
  a server credential check and a per-source fetch number (`import_sources.pending_fetch_seq`
  vs `import_account_links.pending_applied_seq`). Removed by a complete view (every
  unreported row, whatever its date), by 14 days unreported (on every write), and by mapping
  changes, reconnect and disconnect. `import_sources.pending_enabled` (owner,
  `update-source-pending`) only hides: the sync still stores them.
  `get-pending-transaction-list` serves readable accounts' rows of active mappings.
- The matcher (a pure function of event, candidates and `ECONUMO_IMPORT_*` thresholds)
  adopts an existing transaction before creating one. Deleting an imported transaction leaves
  a tombstone so it never comes back; `reimport-link` undoes that.
- **Rules** belong to the account OWNER, not the importer. `classify` rules only fill empty
  fields; `skip` rules win. A rule's category reaches only transactions of its own kind.
- **AI rule suggestions** (spec `2026-11-11-ai-import-rule-suggestions-design.md`): after a
  live import leaves rows unclassified, a background job proposes a rule, landing in the
  owner's Inbox. One open suggestion per (owner, merchant, type); one owner's jobs run one at
  a time. The same AI pass also ASSIGNS the category and payee to those transactions that
  still have NO category (a rule- or hand-set category means nothing is assigned, even an
  empty payee; empty fields only, under a transaction row lock, like a rule's write; the link
  then reads `assigned_by = 'ai'`, which keeps an agreeing rule suggestion listed). The link's
  `assigned_by` (`rule`/`ai`/NULL) is rewritten by every write of its applied snapshot; a path
  that leaves the transaction's classification alone keeps it; a hand edit that changes any
  field the transaction carries (`update-transaction`, MCP update/bulk, a `move-transaction`
  into another day; a save with no change or a same-day reorder does not count) clears it via the transaction feature's `HandEditListener` (the importer's
  own writes use `AutomatedUpdateTransaction*`). The AI's payee also clears an Apple Pay tap's
  description while it is still the merchant text. A missing payee is created only for a merchant the AI flags `wellKnown`
  whose name no payee carries (an archived one included), and, for a row with similar payees
  (step 2's candidates), only when the payee decision answered "none" at or above its
  threshold; no decision model or no such answer = no new payee for that row. A rule
  suggestion may carry such a name (`payee_name`), created when the user saves the rule.
  A payee the user types in the suggestion's dialog is created the same way, on Save; its
  create-payee `Idempotency-Key` is kept per suggestion and name. Spec
  `2026-11-22-ai-import-suggestion-settings-design.md`. User options `ai_suggest_rules` and
  `ai_suggest_fill` (assign; `update-ai-suggestions`, absent = on); both off = no AI call.
- **CSV import** (`transaction/import-transaction-list`) into another user's shared account:
  only the owner or an admin of it may add categories, payees, tags or labels to the owner's
  lists; a user-role member's rows use the owner's existing names and leave a new one empty.

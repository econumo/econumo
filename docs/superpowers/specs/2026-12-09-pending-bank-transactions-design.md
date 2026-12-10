# Pending bank transactions

Date: 2026-12-09. Status: approved by the owner 2026-12-09.

## Why

Bank sync drops pending transactions. A user who sees a purchase in
their bank app and not in Econumo concludes that sync is broken. The goal is **trust that
sync works**, not accounting of holds.

## Goals

- A purchase the bank reports as pending is visible in Econumo right after a sync, on the
  account it belongs to, and it is obvious that it is there.
- It is equally obvious that it is the bank's view and is not counted yet.

## Non-goals (this version)

- Editing, categorizing, deleting or moving a pending row.
- Counting pending rows in the account balance, the budget, reports or low-balance warnings.
- Pairing a pending row with its settled transaction, or with an Apple Wallet tap.
- Pending rows offline after a cold start.

## Anti-goals

- A settled purchase imported twice, or a pending row that stays after the purchase settled.
- A hold that changes any number a person acts on.
- A failed sync that makes pending rows vanish.

## Approaches considered

1. **Pending as real transactions with a status.** Lets a user categorize a hold and keep
   that after settlement. Needs a guessed pairing of hold and settled row when ids differ
   (SimpleFIN promises no link, and id and amount may change), and touches balances, budget
   reads, reports, warnings, the offline queue and old clients. Rejected: the cost buys
   editing before settlement, which the owner does not need.
2. **A read-only snapshot of the bank's pending rows, shown on the account.** Chosen. No
   pairing: the snapshot is replaced by each sync and the settled row imports as today.
3. **Pending shown only on the bank connection page.** Cheapest, but the person wondering
   where a purchase went is looking at the account. Rejected.

## What the protocol gives

- `GET /accounts?pending=1` asks a SimpleFIN server for pending rows; the default excludes
  them. Econumo does not send it today. A bridge may ignore it, or return pending rows
  unasked.
- A pending row has `"pending": true`. Its `posted` may be 0. `transacted_at` (Unix seconds)
  is optional.
- Nothing links a pending row to its settled row: the id and the amount may change, and the
  row may disappear (declined, hold released).
- Whether a server applies `start-date` to pending rows is not specified.

## Behaviour

### Which providers

Owner decision: pending rows are read **only from operator bridges** (`bridge:<id>`).
SimpleFIN is unchanged: no `pending=1` is sent to it, and a pending row it returns is
dropped as today. This is one setting on the provider's client (set where
`internal/server/services.go` builds each client), so SimpleFIN can be switched on later
without another design.

### The per-connection switch

Owner decision (2026-12-09): each bridge connection has a user-facing switch, "Show
pending transactions", on its page in Settings. It is on by default.

- Stored on the source (`import_sources.pending_enabled`, default on). Only the source's
  owner changes it, through a new write route `POST /api/v1/import/update-source-pending`
  (`{"id", "enabled"}`), mounted with the pull routes; refused for a source that is not an
  enabled bridge.
- The switch decides only what is shown (owner decision): a sync asks for, stores and
  expires pending rows whatever its state. Off: the read route returns none of that
  source's rows, and a sync result reports `pendingCount` 0 for it, so the card, the hint,
  the marks and the sync messages stay silent. Other members of a shared account stop
  seeing that source's rows too: the connection's owner decides.
- On again: the stored rows show at once.
- The source's result gains an additive `pendingEnabled` (true for SimpleFIN too, where it
  has no effect and no switch is shown).
- SPA: a switch row on the bridge's page (not on SimpleFIN's), disabled offline
  (`useOnline`), with a one-line note "Purchases your bank has not booked yet. They are
  shown on the account and not counted." Changing it refreshes the pending list and the
  source list. One analytics event on a successful change, with the new state.

### Sync

- A transaction fetch to a bridge sends `pending=1`. `balances-only` requests are unchanged.
- The client looks at a row's `pending` flag before it decodes the booked fields, and
  returns pending rows apart from booked rows. They never become import events, never reach
  the matcher, rules or AI, and never count in a run's imported, matched, queued, skipped
  or failed numbers.
- A pending row is read leniently: id required (trimmed, non-empty), amount a signed decimal;
  `transacted_at`, else `posted`, is its time when above 0, otherwise it has no time. A
  pending row that cannot be read is dropped silently (it is not a failed event: the booked
  row will come).
- Pending rows are stored only for a mapping the importer would import through right now:
  mode "map", the Econumo account exists and is not deleted, and the source's owner still
  has write access to it (the dormant-mapping rule of `ingest.go`). A dormant mapping's
  stored rows are deleted.
- For each such mapping whose external account the fetch returned, in the same database
  transaction as that account's booked rows:
  - **Fence.** The write is skipped when the source's credential is no longer the one the
    fetch was made with (a reconnect happened), or when a later fetch already wrote this
    mapping. "Later" is a per-source number taken from the database before each fetch is
    sent; the mapping remembers the number of its last pending write, and only a higher
    one writes. The source row is locked before the mapping, everywhere pending rows change.
  - **Upsert.** Every reported pending row is upserted by `(mapping, external id)`: amount,
    currency (the bank account's, as fetched), payee, description, time and `last_seen_at`
    are replaced, `first_seen_at` is kept.
  - **Remove what the bank no longer reports**, only when the answer is a complete view of
    now: it carried no warnings (`errors` empty) and the request's end is at or after the
    current moment (or absent). Then every stored row that was not reported is deleted,
    whatever its date: a bridge returns the holds the bank shows now, not the holds of a
    date range (changed after review: holds often settle days later, and a date test kept
    them beside the booked purchase).
  - A fetch that is not a complete view of now (a historical range, or one with warnings)
    only upserts, and still deletes rows whose `last_seen_at` is more than 14 days old, so
    a bridge that always reports a warning cannot keep dead holds forever.
  - `pending_checked_at` is set when the complete-view removal ran.
- A pending amount with more than 8 fractional digits is dropped like any unreadable
  pending row (the app's money scale is 8).
- At most 200 pending rows are kept per mapping (the newest by time, undated first, then by
  id); payee and description are cut to 255 characters.
- A failed fetch, or an account missing from the answer, changes nothing stored.
- Unmapping or ignoring an external account, remapping it to another account,
  reconnecting or disconnecting the source, and deleting the source or its user remove the
  pending rows concerned.
- The sync result gains a top-level additive `pendingCount`: the rows stored, after removal
  and the cap, for the mappings this sync wrote.

### Read

- New route `GET /api/v1/import/get-pending-transaction-list`, always mounted (like
  `get-bridge-list`), answering `items: []` when no bridge is enabled. It returns
  the pending rows of every active mapping (as defined above) of an enabled bridge whose
  Econumo account the caller can **read** (own or an accepted share, read-only included;
  the account feature's `AvailableAccountIDs`, wired in `internal/server`):

  ```json
  {"items": [{
    "id": "…", "accountId": "…", "sourceId": "…", "sourceName": "Monobank",
    "payee": "Corner Coffee", "description": "Card payment",
    "amount": "-4.50", "currency": "USD",
    "date": "2026-12-09 13:40:00", "checkedAt": "2026-12-09 14:02:11"
  }]}
  ```

  `date` is empty for a row with no time. `currency` is the bank account's as fetched.
  `checkedAt` is the mapping's `pending_checked_at` (empty if never). The whole answer is
  read in one database snapshot, so a share revoked meanwhile cannot leak rows. Rows are ordered by
  account, then undated first, then time descending, then id.
- Everyone who can read the account sees its pending rows, like its transactions.
- No MCP surface.

### What the user sees

```
Checking                                   $1,520.37
                                    −$66.68 pending

┌ Pending at bank · 2 · not counted yet ─────────────┐
│ ◷  Corner Coffee        Card payment        −$4.50 │
│ ◷  Green Grocer         Card payment       −$62.18 │
│ Bank checked today at 14:02                        │
└────────────────────────────────────────────────────┘

Today
   Streamly             Subscription        −$12.99
```

- **Account page**: a tinted card pinned above the transaction list, always open, heading
  "Pending at bank · <sum>" (the number of holds when any is in another currency). Rows are
  muted with a clock mark, show payee, description, date (or "No date") and signed amount in
  the bank account's currency. They cannot be opened, selected, dragged or edited. The
  card's last line is "Last checked <time>" (the oldest `checkedAt` among its rows). When the rows come from
  more than one source, each row names its source. The card shows 5 rows; more are behind
  "Show all N", so the transaction list stays reachable on a phone. The Show all / Show
  fewer choice is remembered per device (`localStorage`), for every account. With several
  sources the last line still reads "Last checked", with the oldest check among them. No
  pending rows: no card.
- **Under the balance**: "<sum> pending", a hint only; the balance does not change. The sum
  covers rows in the account's own currency; when any row is in another currency the hint
  reads "N pending" instead.
- **Sidebar and account tile**: a clock mark beside an account that has pending rows, with
  an accessible label.
- **Sync message** (a source's page and the sidebar button): when `pendingCount` is above 0
  the message adds "N pending at bank". A sync that imports nothing but finds pending rows
  says so instead of "nothing new".
- Hierarchy is by card, tint and size, never bold.
- Phone: the card is full width above the list; the same marks apply.

### Client data

- One query for the whole list, kept in memory only (excluded in
  `web/src/lib/queryPersist.ts`), stale after 10 minutes, refetched on window focus, and
  invalidated after every sync from any surface (including one that changed no
  transaction) and after a mapping change, a reconnect and a disconnect.
- Offline: the card shows what the open page already has; a cold start offline shows none.
- The sidebar toast shows a sync that only found pending rows (today it needs imported or
  matched rows).
- Analytics: one event when a non-empty pending card is first shown in a page session, and
  the existing sync event gains a `pending` count property.

## Storage

One new table in both engines (same migration version):

`import_pending_transactions`: `id`, `account_link_id` (FK to `import_account_links`,
cascade), `external_id`, `amount` (text), `currency`, `payee`, `description`,
`transacted_at` (nullable datetime), `first_seen_at`, `last_seen_at`; unique
`(account_link_id, external_id)`.

`import_account_links` gains `pending_checked_at` (nullable datetime) and the number of its
last pending write; `import_sources` gains the fetch counter.

The Econumo account is resolved at read time through the account link, so a remap needs no
rewrite. The table has no foreign key to `users` (it cascades from the mapping, which cascades from
the source).

These rows are not transactions: no account revision bump, no sort keys, nothing in
IndexedDB.

## Bridges and the example repo

- `docs/import-bridges.md` and `econumo/bridge-example` `PROTOCOL.md`: `pending=1` is
  optional; a bridge that supports it returns rows with `"pending": true`, whose id may
  differ from the settled row's; without it, return booked rows only.
- The example bridge returns today's row as pending until its noon UTC (same id when it
  settles), so the feature can be tried.
- The checker accepts pending rows and checks that a pending id is not also returned as a
  booked row in the same answer.

## Known limits

- A bank that reports nothing as pending shows no card; Econumo cannot tell "no holds" from
  "no pending data".
- A hold and its Apple Wallet tap can show together until the bank settles the purchase.
- A hold the bank keeps reporting stays, however old.

## Left to the builder

Query and component names, the tint, the exact clock icon, how the sidebar mark is drawn.

## Rules of the repo this touches

Regression plan (section 5), every locale catalogue, apiparity goldens (the new route and
the changed sync answers), regenerated OpenAPI docs, a `METRICS` key, route count in
`CLAUDE.md` (37), `docs/import-bridges.md`.

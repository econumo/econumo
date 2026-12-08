# Account kinds: checking, savings, credit card

Status: design, 2026-12-07.

## Intent

Low balance warnings (spec `2026-12-04-low-balance-notifications-design.md`) decide
whether an account can cover an upcoming payment. Today they guess: an account whose
balance before today is negative is "tracked negative on purpose" and never warns;
any other account warns when a payment takes it below zero. The guess is wrong for an
overdrawn checking account (silenced forever) and for a credit card or an overdraft
(warned at zero when the user can go further).

The user tells Econumo what an account is, and the check uses it:

- **Checking**, with an optional overdraft.
- **Savings**.
- **Credit card**, with an optional credit limit.

The owner also wants a foundation for regional registered accounts (TFSA, RRSP, US
401(k)/IRA and the like), possibly cloud-only, which will later track **contribution
room and limits**. This change ships the three kinds and the shape those will slot
into; it builds none of the registered-account tracking.

## Goals

- An account carries a `kind`. Every account, existing and new, starts as `none`
  ("Not set"); only the user changes it (owner decision, 2026-12-07).
- Checking and credit card carry one optional amount: how far below zero the account
  may go ("Overdraft" / "Credit limit" in the UI).
- The low-balance check uses the kind's rule.
- Kinds are a server-side catalogue, so new (regional) kinds are added by declaring
  them, and an installation can switch extra kinds on by configuration.

## Non-goals

- Contribution room, yearly limits, tax treatment, reports by program (later; shape in
  "Future: registered accounts").
- Showing available credit / overdraft headroom on the account list or page.
- Any change to budgets. The per-budget savings flag (`budgets_accounts.is_savings`)
  stays as it is and is unrelated to the `savings` kind (owner decision, option 1).
- Automatic kind detection anywhere (onboarding's AI savings detection, CSV import,
  bank imports): they all leave `none`.
- An MCP `update_account` tool (none exists today).

## Anti-goals

- Guessing a kind for the user. (The "tracked negative on purpose" guess is removed,
  see Effect on existing warnings.)
- Removing the int `type` field from the wire (its value changes, see API).
- Storing per-person facts (contribution room) on an account.

## Approaches considered

- **A. One "may go below zero by" amount per account, one uniform rule (picked).**
  The UI labels it by kind. One column, one rule, one validation path.
- B. Separate overdraft and credit-limit columns. Clearer in isolation, but allows
  contradictory data (a savings account with an overdraft) and doubles every read and
  validation path.
- C. Keep the guess and use kinds only as labels. Leaves an overdrawn checking account
  silent, the case this change is for. Rejected.

## Design

### Catalogue

Go, in `internal/model` (`account_kind.go`): an ordered list of kinds, each

- `key`: stable text, never renamed (`none`, `checking`, `savings`, `credit_card`;
  later e.g. `ca_tfsa`, `ca_rrsp`, `us_401k`, `us_roth_ira`).
- `rule`: the balance rule (below).
- `limit`: whether the kind takes the below-zero amount (`checking`, `credit_card`).
- `region`: empty for universal kinds; an ISO country code for regional ones.
- `program`: empty now; reserved for registered-account programs.

Universal kinds are always enabled. Regional kinds (none yet) are enabled by an
installation setting (proposed `ECONUMO_ACCOUNT_REGIONS`, comma-separated country
codes, documented in `docs/full.env.example` when the first regional kind lands; not
added now). The enabled list reaches the SPA through the server-generated runtime
config (`window.econumoConfig.ACCOUNT_KINDS`: keys, `limit` flag, order). Labels are
i18n keys `accounts.kind.<key>` in every catalogue.

An account may hold a kind that is no longer enabled (an installation switched a
region off): it keeps its key and behaves by its rule; the picker shows it as the
current value but does not offer it for others.

### Balance rules

| Rule | Kinds | A payment is not covered when the balance after it is |
|---|---|---|
| `floor` | `none`, `checking`, `credit_card` | below `-limit`; with no limit set: `none` and `checking` use 0, `credit_card` never warns. `none` takes no limit (owner decision, 2026-12-07: Not set behaves like checking) |
| `nonnegative` | `savings` | below 0 (opening negative still warns) |

`needed` is `-(running + limit)` for `floor` (the amount to move in so the balance
stays within the limit), `-running` otherwise. Example: card at −1,800, limit 2,000,
payment 300 → running −2,100, not covered, needs 100.

Everything else in the check (window, event order, history vs payment, confirmation,
hours, dismissal, delivery) is unchanged. The rule is chosen in `notification.Project`
from inputs the account port provides; `WatchedAccount` gains `Kind` and `Limit`.

### Data

- `accounts.kind` TEXT NOT NULL DEFAULT `'none'`.
- `accounts.negative_limit` nullable, declared like `transactions.amount` on each
  engine (NUMERIC(19,8) on PostgreSQL), so 3-decimal currencies stay exact. NULL =
  not set.
- One migration per engine, version above every released one. No data rewrite: every
  existing row reads `none` / NULL.
- Changing kind or limit is an account update: it does NOT bump
  `transactions_revision` (the transaction list does not carry it).

### API

- `get-account-list` and every account result: additive `kind` (string) and
  `negativeLimit` (decimal string or `null`).
- The int `type` is retired (owner decision, 2026-12-07): the field stays on the wire
  so strict parsers keep working, but is always `0`. The migration sets
  `accounts.type = 0` on every row and new rows write 0 (column kept, no table
  rebuild); `model.AccountType` and its constants go away, and the SPA's
  `AccountType` DTO becomes a plain `type: number` marked deprecated. Nothing reads
  it today. `upgradetest` lists the value change under `intended`. Create/update
  ignore any `type` a client sends.
- `create-account` and `update-account`: optional `kind` and `negativeLimit`.
  Absent `kind` on create = `none`; absent on update = unchanged (old clients keep
  working). Likewise an absent `negativeLimit` on update keeps the stored one and
  `null` clears it, so a cached old PWA saving a name edit never wipes a card's limit
  (builder's call). Validation, with catalogue error codes in all 11 locales:
  - unknown or not-enabled kind (when changing to it) → field error on `kind`;
  - `negativeLimit` on a kind without `limit` → field error;
  - `negativeLimit` negative or unparsable → field error; 0 is allowed and stored;
  - switching to a kind without `limit` clears the stored limit.
- Who: whoever may update the account today (`requireOwnerAdmin`). No new rules.
- Goldens regenerated (`apiparity`, `mcpparity`); the OpenAPI docs regenerated.

### MCP

- `list_accounts` shows `kind` and `negativeLimit`.
- `create_account` accepts optional `kind` and `negative_limit` (snake_case like its
  other inputs; same validation) and returns both (`negative_limit` null when unset).
- A pending-invitation placeholder in `get-account-list` never carries the limit
  (`negativeLimit: null`, like its zero balance).

### SPA

- `AccountDialog` (create and edit): a "Type" select from `ACCOUNT_KINDS` (first entry
  "Not set"), then, for kinds with `limit`, an optional amount field in the account's
  currency labelled by kind ("Overdraft" / "Credit limit") with a one-line hint that
  without a credit limit a card is never warned about.

  ```
  Name          [ Visa            ]
  Type          [ Credit card   ▾ ]   Not set · Checking · Savings · Credit card
  Credit limit  [ 2,000.00    EUR ]   optional
  ```
- The field follows the dialog's existing offline handling (account writes are
  disabled offline through `useOnline`).
- Nothing else in the SPA shows the kind in this change.
- Analytics: `appAccountKindSet` fired when a save changes the kind or the limit,
  with the kind key as a property.

### Effect on existing warnings

The low-balance check's opening-negative skip (`notification.Project`) is removed:
every account follows its kind's rule. Accepted consequence (owner decision,
2026-12-07): an account that is negative before today and still `none` (a card or a
loan tracked negative) starts warning on its upcoming payments after the upgrade,
until the user sets it to Credit card. The warning copy is unchanged; the Inbox row
and the account dialog are where the user fixes it. When a user changes a kind or
limit, the next scheduled check reconciles that account under its new rule (resolving
or creating warnings through the normal confirmation path); no immediate re-check is
triggered. The low-balance spec's "tracked negative on purpose" paragraph and its
never-warns acceptance examples are updated in the same PR.

## Future: registered accounts (shape only, not built)

- A regional kind (`ca_tfsa`) names a `program`. Accounts sharing a program share
  room.
- Room belongs to the account's **owner**, per year, even on a shared account.
- A later program feature adds: per-program yearly limits as server data; each
  person's starting room (entered by the user); contributions = money entering an
  account of the program from outside it (a transfer between two of the owner's TFSAs
  is not one); withdrawals, which restore room the next year for some programs (TFSA)
  and not others (RRSP).
- Registered kinds use the `nonnegative` rule for low balance.
- Nothing in this change has to be redone: kind keys are stable text, the catalogue
  already has `region` and `program`, and the per-person data will live in its own
  tables, not on `accounts`.

## Testing

- `notification` projection: table tests for each rule, including the example above,
  a card without limit, checking with and without overdraft, savings opening negative,
  `none` behaving as checking without overdraft (an account opening at -50 with a
  payment of 20 now warns, needs 70), and the low-balance spec's other acceptance
  examples unchanged.
- Account create/update validation and the clearing rule; legacy clients omitting the
  fields.
- Engine parity for the new columns; `apiparity` / `mcpparity` goldens; upgrade test
  (existing rows read `none`).
- SPA: dialog shows/hides the amount by kind, sends the fields, offline disabled;
  metrics coverage.
- `docs/regression-test-plan.md`: account dialog type + limit; low-balance behaviour
  per kind.

## Left to the builder

- Exact Go names and file split, the error code names, i18n copy in each locale
  (respect each catalogue's register), the hint wording.
- How `ACCOUNT_KINDS` is serialized in the runtime config.

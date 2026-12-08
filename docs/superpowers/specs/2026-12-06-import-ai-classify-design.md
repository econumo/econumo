# Categories and payees for file imports: rules, then AI

## Why

Bank statements (PDF, Excel, CSV exports) almost never carry a category, and their payee is
the bank's raw text ("AMAZON.CA PRIME MEMBER AMAZON.CA/PRI"). After a file import every row
is uncategorized and the user sorts them by hand. Bank connections (Apple Wallet, SimpleFIN)
already get the owner's import rules and, with AI, **Auto-categorize**; file imports get
neither. Product owner, 2026-12-06: "It will help a lot."

## Decisions taken with the product owner (2026-12-06)

- **Approach A** (below): the wizard asks the server before the preview; the Check step shows
  each row's category and payee before anything is written.
- **Category step**, file without a category column, AI available: an option to match
  existing categories with AI, plus an optional checkbox to create new categories; new
  categories get a proper icon.
- **Payee step**, AI available: checkbox "match existing payees" (default on) and checkbox
  "create new payees" (default on since 2026-12-07, Dmitry's call).
- The AI options are shown only when AI is available (see Availability).
- The owner's **import rules apply** to file rows, first.
- Proposals accepted with A: rules apply with or without AI; only rules for every source
  apply; new payees only for well-known merchants, as Auto-categorize.

## Goals

- A statement without categories arrives categorized where the user's rules or the AI can
  tell, and the user sees and checks every row's category and payee before importing.
- Rules the user already wrote for bank connections work for file imports too.
- No AI request without the user's AI switches allowing it; nothing beyond the AI data
  allowlist leaves the server.

## Non-goals

- Editing one row's category inside the wizard (the existing step choices stay; per-row
  fixes happen after import, as today).
- Rule suggestions from file imports (the Inbox "Suggested rules" stays for bank connections).
- Tags/labels from AI (rules may still set them).
- Changing Auto-categorize for bank connections.

## Anti-goals

- A preview that differs from what is written.
- Amounts, dates, descriptions beyond the bank's transaction text, account names of other
  users, or ids reaching the AI.
- A new category or payee created without the user ticking the matching "create" box.

## Approaches considered

- **A. Classify before the preview (chosen).** The browser sends each row's bank text and
  type to a new server endpoint; the server applies rules then AI and answers a category and
  payee per row (existing id or a new name); the wizard turns them into Category/Payee
  columns, and the existing import find-or-creates by name. Preview stays truthful.
- **B. Import, then run the Auto-categorize job.** More reuse, but categories arrive after
  import, the preview lies, and skip rules would act on already-written rows.
- **C. Rules in the wizard, AI after.** Mixed; still uncategorized rows in the preview.

## Availability

- **Rules**: always (AI on or off), for every file import, once the account is chosen.
- **AI options**: shown when AI is active for the server (`AI_ENABLED`; payee matching among
  candidates also needs decisions, `AI_DECISIONS_ENABLED`), the user's `ai` option is on, the
  user's **Auto-categorize** option (`ai_suggest_fill`) is on, and the browser is online.
  Otherwise the steps behave as today and only rules apply.

## How it works

### Wizard

- **Category step** (only when no category column is chosen): today's "The file has no
  category" becomes one of: *Leave empty* / *Match my categories with AI* (with checkbox
  *Create new categories when none fits*, default on). With a category column chosen,
  nothing changes.
- **Payee step**, AI available: checkboxes *Match my payees with AI* (default on) and *Create
  new payees for well-known merchants* (default on), shown whether or not a payee column is
  chosen (decided 2026-12-06). With a payee column chosen and *Match* on, the column is treated
  as the bank's merchant text: it goes to rules (`external_payee`) and the AI, which maps it to
  one of the user's payees (or a new well-known one when *Create* is on); text nothing matches
  is left empty instead of becoming a payee. Unticking *Match* uses the column's values as
  payee names, as today. A chosen category column is always used as-is.
- **Rules** need no option. When at least one row is affected the Check step's summary says
  so ("12 categorized by your rules").
- **When the server is asked**: once, when the user moves to Check and Import (or opens it),
  after date/amount/description and the account are set; again only if one of those inputs or
  the AI options changed. A spinner on Check while waiting; a failure shows the rows without
  categories plus a notice "Couldn't categorize automatically" and a Retry; importing is never
  blocked by it.
- **Result in the file**: the wizard adds the answers as synthetic Category and Payee columns
  (header names localized) and maps them to the category/payee roles, overriding "leave
  empty". New names are what the import creates (find-or-create by name, existing behaviour);
  rules' tags/labels come back as names too and map to the tag/labels roles when the file has
  none. Rows a skip rule matches are left out with reason "Skipped by your rule". Check shows
  the category/payee per row as today, plus a small marker for AI-filled ones (the existing
  AI sparkle) and for rule-filled ones.
- Shared account (owned by someone else): the owner's rules apply (as for bank connections);
  AI matches against the owner's categories/payees; "create new" options are hidden unless the
  user may add to the owner's lists (owner or admin of the account), matching the CSV import's
  existing rule.

### Server

`POST /api/v1/import/classify-rows` in the `imports` feature (owns rules and the
Auto-categorize prompts). Read-like but POST (body can be large and holds bank text; same
reason as `list-external-accounts`).

- Request: `accountId` (existing account, or empty for a new one = the caller's own lists),
  `options` `{aiCategories, newCategories, aiPayees, newPayees}`, `rows`
  `[{key, type: expense|income, text, payee?}]` (`text` = the description cell, `payee` = the
  file's payee cell when a payee column is chosen and treated as merchant text; at most 2,000 rows; text trimmed to 200 chars).
- Gate: caller must have write access to the account (or none given); readonly → 402 as any
  POST. AI parts run only when the facts allow (AI active, `ai` on, `ai_suggest_fill` on,
  re-read before the call); otherwise only rules. Rate limit per user for the AI part (new
  scope, like `RateScopeSuggest`); over the limit → rules only, plus `aiSkipped: "limited"`.
- Rules: the owner's rules with `SourceID == nil`, priority order, existing `ruleSet.classify`
  (match on `description` = text, `external_payee` = payee or text). Category type must match
  the row type (existing `categoryFits`). Skip rules → `skip: true`.
- AI, for rows rules left without category / payee (and only those): reuse the
  Auto-categorize pipeline's chat step (category per merchant, `prompts.Suggest`-style, the
  allowlist: bank text, type, category names, language, opaque keys) and its payee decision
  step (pick among candidates or none; a new payee name only for `wellKnown` merchants when
  `newPayees`). Rows are grouped by normalized merchant text so one merchant is asked once.
  With `newCategories`, the AI may answer a new category name (with type) when none fits;
  names are reused across rows of one request. Batches respect the existing caps (≤100 items
  per request).
- Answer per row: `{key, skip, category: {id|name, by: rule|ai}|null, payee: {id|name,
  by}|null, tag, labels}`; plus `aiSkipped: ""|"off"|"limited"|"failed"`. Nothing written.
- Icons (product owner, 2026-12-06: whatever the import creates gets an icon automatically
  when the user's "Suggest icons" option is on): accounts the wizard creates already ask the
  icon AI before creating (`newAccountIconSuggester` in `ensureAccounts`), for CSV, Excel and
  statements alike; categories the import creates get AI icons through the import's own icon
  review (`ImportIconReviewer`). Both stay; add regression items and a test that a category
  created from an AI-proposed name and an account created by the wizard both end with a
  catalogue icon, not the placeholder, when the option is on, and keep the placeholder when off.
- Logging: ids, counts, outcome; never row text.

### After import

The import itself is unchanged (it receives names in the Category/Payee columns). Optional,
for parity with bank connections: mark AI-filled rows so the transaction shows the AI
sparkle — builder's call if cheap (CSV-imported transactions have no import link today).

## Rules every change carries

- AI allowlist (CLAUDE.md): file-import rows add nothing new to the allowed data (bank text,
  type, category/payee names); document `classify-rows` as a consumer.
- Analytics: `appTransactionImportClassify` (props: `rules`, `ai`, counts bucketed).
- i18n (11 catalogues), regression plan items (rules only; AI match; create categories with
  icons; create payees; skip rule; AI off; failure + retry; shared account), goldens for the
  new route, OpenAPI docs.

## Calls made after the builder check (mine, to confirm while reading)

- **One account only.** Rules and AI are offered when the file goes into one account (new or
  existing). With accounts from a column (several accounts, maybe several owners) the steps
  behave as today. Keeps one owner, one rule set and one list per request.
- **Consent on shared accounts: both.** On an account someone else owns, the AI runs only when
  both the caller's and the owner's `ai` and `ai_suggest_fill` allow it (the owner's names go
  to the AI; bank connections already check the owner). Re-read before each provider call.
- **Switch: Auto-categorize (`ai_suggest_fill`).** Sending row text to pick categories is what
  Auto-categorize does for bank connections; its Settings explanation gains "and of rows you
  import from a file". `ai_import_files` keeps governing reading files (column guess,
  statements).
- **Big files: synchronous, bounded.** One classify request counts once against a new
  per-user limit. The AI is asked about at most 300 distinct merchants per request (grouped by
  normalized text, ≤100 per provider call, a few calls in parallel); rows beyond get rules
  only and Check says "N rows weren't categorized automatically". The handler extends its
  write deadline like `read-statement`.
- **New categories follow the user's own pattern, no fixed cap** (decided by the product owner
  2026-12-06). The AI gets the user's existing categories (names and types) and proposes a new
  one only when no existing category fits AND a new one is consistent with how the user
  organizes: the same granularity (broad "Shopping" vs detailed "Clothes"/"Electronics"),
  naming style and language as the existing list. Someone with 5 broad categories gets few or
  no new ones; someone with 60 detailed ones may get more detailed ones. With no categories at
  all (Getting started) it proposes a small, broad starter set. One new name is reused for every
  row it fits. A separate prompt for file imports (the shared `suggest.md` stays untouched for
  bank connections), with eval cases for both a broad and a detailed existing list.
- **Skip rules:** rows a skip rule matches show as left out with the reason and an inline
  "Import anyway", so an Econumo export re-imported is never silently trimmed.

## Left to the builder

- Exact copy; the per-row markers' look; request batching details; the rate-limit number.
- Whether AI-filled rows get the sparkle after import.

## Revisions after the plan review (2026-12-06)

- **Merchant text, sanitized.** The AI never gets the raw description: it gets a merchant text
  (the chosen payee cell, else the description) with a trailing "(USD 12.50)", emails, long
  digit runs and decimal numbers removed, ≤100 characters; empty after that → rules only. Rules
  still see the full text, on the server.
- **Ids, not just names.** Existing categories/payees/tags/labels reach the import as id
  columns (new `categoryId`/`payeeId`/`tagId`/`labelIds` mapping keys on
  `import-transaction-list`, revalidated at write: owner, type, not deleted — an invalid id
  leaves the field empty, the row still imports). Name columns carry only new entities, and
  only with the matching create option and the right to add to the owner's lists (also checked
  on the server).
- **One effective row set.** Check and the upload use the same rows: rule skips are not
  uploaded unless "Import anyway"; Import waits for the current classification; with *Match
  payees* on, an unmatched row has no payee (the raw column is never uploaded as names), also
  after a failure.
- **Chunks.** The wizard sends ≤500 rows / ≤512 KiB per request under one run id; the rate
  limit counts a run once. Consent is checked before every provider attempt, for caller and
  owner, against the Auto-categorize switch.

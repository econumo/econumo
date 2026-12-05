# Statement file import (PDF, photos, text) through AI

## Why

The import wizard reads CSV only. A bank statement usually arrives as a PDF (emailed or
downloaded), sometimes as a paper statement photographed with a phone, sometimes as a text
export. Today such a user cannot import at all without converting the file by hand.

With AI on, the wizard should accept those files too: the user uploads the statement and
continues through the same steps as for a CSV, ending with the same preview. Use case:
"import a statement".

## Decisions taken with the product owner

- **The user decides whether their statement goes to AI.** Reading a PDF or photo means the
  AI sees the whole statement: dates, amounts, descriptions, possibly the holder's name and
  account number. That breaks the AI data allowlist, so this feature is the one explicit,
  user-initiated exception to it, asked per file.
- **All kinds of statement:** PDFs with selectable text, scanned PDFs, phone photos of paper
  statements, plain text files.
- **Approach A** (below): the server has the AI turn the file into fixed columns; the
  existing wizard does the rest.
- Excel, OFX and QIF are a separate follow-up (they can be read without AI, for everyone).

## Goals

- A user with AI available uploads a PDF/photo/text statement in the import wizard and
  reaches the Check and import step with date, amount and description already assigned.
- The user is told, before anything is sent, that the whole file goes to the AI service
  configured on this server, and can cancel.
- Nothing about the file is stored or logged on the server (the idempotency middleware's
  key row for the POST is the only row a read writes; it holds no file content).

## Non-goals

- Excel, OFX, QIF (follow-up, no AI).
- Remembering the consent ("don't ask again"); every file asks.
- Categories, payees, tags or labels read from the statement. The AI returns only the four
  columns below; category/payee stay the wizard's existing steps.
- Duplicate detection against existing transactions (unchanged from CSV import).
- An MCP surface.
- Running on the deprecated `openai://` / `anthropic://` schemes.

## Anti-goals

- Anything written to the database before the user presses Import in the wizard (except the
  idempotency middleware's key row, which holds no file content).
- A silent send: the file never leaves the browser without the consent dialog's "Read with
  AI" in this wizard session for this file.
- The file's bytes, the AI's reply or any cell value in logs, errors or analytics.
- A wrong preview: the wizard keeps showing exactly what will be written; problem rows keep
  their inline fix.

## Approaches considered

- **A. Server reads the file into fixed columns, wizard does the rest (chosen).** The
  server asks the AI for one row per transaction in fixed columns (ISO date, description,
  signed dot-decimal amount, optional currency) and returns them without storing anything;
  the wizard opens with the roles pre-assigned. Fewest clicks; the preview catches misreads.
- **B. AI copies the statement's own columns as printed.** More faithful, but the user then
  explains the bank's date and number formats as for a CSV. More clicks, no gain.
- **C. AI creates transactions directly, no wizard.** Rejected: nobody checks the rows
  before they are written, and the owner asked for the wizard.

## How it works

### 1. Availability

Statement reading is offered when all hold:

- AI is active for the server and the DSN has a chat model (`model=`) on a scheme that can
  carry files: `openrouter://` and `econumo://`. The server exposes this to the SPA as a new
  runtime-config flag `AI_STATEMENTS_ENABLED` (next to `AI_ENABLED`,
  `AI_DECISIONS_ENABLED`).
- The user's `ai` option is on and the **Import files** switch (`ai_import_files`,
  `AIFactsInfo.ImportFilesAIInactive()`) is on. CLAUDE.md already names "PDF statements
  later" as covered by this switch.
- The browser is online.

When not offered, the wizard behaves exactly as today (`accept=".csv,text/csv"`, CSV only).

### 2. File step

When offered, the File step's picker accepts `.csv, .pdf, .txt` and images, and the hint
text says so ("CSV, PDF, a photo of a statement or a text file"). The size cap stays
`MAX_FILE_SIZE` (10 MB).

Routing by file:

- `.csv` / `text/csv`: read locally as today (column guess and its first-row notice
  unchanged).
- `.txt`: read locally first; when it parses as a table of more than one column it takes
  the CSV path, otherwise the consent dialog.
- Images: the browser re-encodes them to JPEG (orientation from the image, long side at
  most 2400 px, quality 0.85) before consent; an image the browser cannot decode (HEIC on
  Chrome) is refused with an "unsupported" message. The server accepts JPEG, PNG and WebP
  only (OpenRouter's documented image types); HEIC never reaches it.
- Anything else accepted: the consent dialog.
- When the feature is not offered and a non-CSV file is dropped: the existing
  `unreadable` error, unchanged.

### 3. Consent dialog

Shown before any byte leaves the browser. Copy (en, wording is the builder's within this
meaning):

> **Read this statement with AI?**
> Econumo can't read this file directly. It can send it to the AI service set up on this
> server, which turns it into a list of transactions for you to check. The AI will see the
> whole file, including amounts, dates, descriptions and any names or account numbers on
> it. Econumo saves nothing until you press Import.
> [Cancel] [Read with AI]

Cancel returns to the File step with no file loaded. "Read with AI" posts the file and
shows the existing "reading" state on the File step, with a Cancel that aborts the request
(and the read token ignores a late answer, as today).

### 4. Server endpoint

`POST /api/v1/transaction/read-statement`, multipart, field `file`. A hand-written handler
like the multipart CSV import (the documented exception to `endpoint.Handle`), Swagger block
included, in the `transaction` feature next to `suggest_columns.go`.

- Gate, in order, BEFORE the upload is read: user exists and is not readonly (a POST, so readonly already gets 402 from
  the middleware; it is not added to the readonly allowlist); statement reading available
  (step 1, server side, re-reading the user's options right before the provider call);
  per-user rate limit (new scope `import-statement`, following `RateScopeImportColumns`).
- Content type is sniffed from the bytes (`http.DetectContentType` plus PDF magic), not
  trusted from the client: PDF, JPEG, PNG, WebP, or UTF-8 text. Anything else:
  `transaction.statement_unsupported`.
- PDF: sent as an OpenRouter `file` content part (`data:application/pdf;base64,…`) with the
  `file-parser` plugin. Engine: `native` (revised 2026-12-04: the configured model reads
  the PDF itself, scans included, billed as input tokens, so no third party such as an OCR
  service sees the statement; set explicitly so OpenRouter never falls back to
  `mistral-ocr` for a model without file input — such a model fails the read instead). Images: an `image_url` content part with a base64 data URL; this needs
  a vision-capable chat model. Text: sent as text.
- The system prompt is a new Markdown file in `prompts/` (e.g. `prompts/read-statement.md`)
  and the reply schema lives next to the handler, like `importColumnsSchema`:
  `{"rows": [{"date": string, "description": string, "amount": string, "currency": string|null}]}`.
  Prompt rules: one row per transaction (not balances, totals, opening/closing lines,
  headers repeated per page); `date` as `YYYY-MM-DD` (posting date when there are two);
  `amount` signed from the account holder's side, money out negative, dot decimal, no
  thousands separators or currency symbols, and always the amount in the account's own
  currency (what the account was charged or credited), never a foreign original amount
  (my call: a foreign purchase's original amount and currency go at the end of
  `description`, e.g. "… (USD 12.50)"); `currency` the account's ISO 4217 code when the
  statement shows it, else null; `description` the statement's text for the row.
- The `ai` client gets a new call for multimodal content (the current `Complete` takes only
  a string). It is used only by this endpoint; existing calls are unchanged.
- One synchronous request (my call): the handler extends its own write deadline
  (`http.ResponseController`) past the server's 60 s `WriteTimeout`, and the provider call
  gets its own timeout of about 90 s, below Cloudflare's ~100 s cut. No page splitting and
  no background job in this version.
- Truncation is detected, not self-reported (my call): the request sets an output-token
  cap; a reply ending with `finish_reason=length` keeps the rows that parsed completely
  (the server recovers the closed objects of the `rows` array) and answers `complete: 0`.
  `stop` is a full reply; any other or missing finish reason is `statement_unreadable`.
  The request disables OpenRouter's context compression (`transforms: []`), and neither
  hop follows redirects, so the file reaches only the configured service.
- Success: `200` envelope with `{"rows": [[date, description, amount]…], "currency": string|null, "complete": 0|1}` (`currency` = the code most rows carry).
  The server only checks the reply's shape and drops rows with every field empty. It does
  not parse dates or amounts: an unreadable value reaches the wizard as a problem row the
  user fixes or skips, which is what the CSV path already does.
- Failure answers carry catalogue codes (new entries in `errs.AllCodes`, every locale):
  - `transaction.statement_unavailable`: AI off, opted out, scheme cannot carry files.
  - `transaction.statement_unsupported`: not a PDF, image or text file.
  - `transaction.statement_unreadable`: provider failed, timed out, replied unusably, or
    found no transactions.
  - over the rate limit: the frozen 429 envelope.

  Unlike the other AI features this request is the AI call the user explicitly asked for,
  so failure is shown rather than swallowed; "AI never fails a request" keeps meaning that
  no other request depends on AI.
- Logging: the operation line gets `outcome`, `kind` (pdf/image/text), `bytes`, `rows`,
  `complete`; a failure logs a WARN with ids and `ai.LogAttrs` (error type, HTTP status or
  transport cause; never error text). Never the file, the reply,
  the filename or a cell.
- No statement content is persisted. No `Idempotency-Key` pin (a replay of a read changes nothing; the
  SPA's key on every POST still applies: a replay answers 409 and the wizard shows the
  unreadable error, which the user retries by choosing the file again).

### 4a. The `econumo://` gateway (billing repo)

Decided with the product owner: billing changes are part of this work and must not block
it. The hosted gateway (`billing/internal/aiproxy/proxy.go`) forwards the request body
verbatim, so the `file` / `image_url` parts and the `file-parser` plugin pass through, and
OpenRouter's reported `usage.cost` (OCR included) already feeds the weekly cost limit.
Its limits do not fit a statement:

- `maxRequestBytes` (1 MiB) → about 15 MiB, enough for a 10 MB file base64-encoded plus
  the prompt. ReadTimeout (30 s) must allow that body on a slow uplink; raise it if needed.
- `upstreamTimeout` (55 s) and the server's `WriteTimeout` (60 s) → room for the ~90 s
  read, the same way as in Econumo: either globally or for the proxy route only (builder's
  call; a per-route deadline is preferred so other billing routes keep their limits).
- `maxResponseBytes` (4 MiB) → 16 MiB for chat: OCR annotations can make the reply large.
- The upstream client never follows redirects.

The billing PR ships (deployed) before the Econumo PR is released; until then hosted
statement reads fail as `statement_unreadable`, which is acceptable on edge but not in a
release.

### 5. Into the wizard

The SPA turns the answer into the same `ParsedFile` the CSV path builds
(`csvImport/parse.ts`): a header of three localized names (Date, Description, Amount) and the rows; the statement's
currency travels beside the `ParsedFile`, not as a column. `rawLines` /
`rowLines` are synthesized so problem rows still point somewhere sensible ("row 12").

Starting answers: date → Date (order detected as ISO), amount → Amount (dot separator, no
flip), description → Description. The statement is one account, so the wizard's
column-of-accounts mode (the only one with a currency column) never applies. My call for the
currency: the Currency column is not shown as a column; the statement's currency (the
code most rows carry) preselects a NEW account's currency when it is a known currency, and
when the user picks an existing account in a different currency the Account step shows an
informational note ("This statement is in USD; the account is in EUR. Amounts are imported
as they are."). It never blocks. The column-guess AI call (`suggest-import-columns`) is not
made for a statement: the roles are known. The account step is asked as for any bank
statement (existing account or new). The wizard then opens on the step list / Account step
as for a CSV (not the Econumo-export shortcut to preview), so the user picks the account.

When `complete` is 0 the File step and the Check step show a notice: "This statement was too
long to read in full. Only the first N transactions were read; import the rest from a
shorter file." The rows that were read are importable.

The file name shown in the sidebar is the original file's name. The Amount step's existing
flip lets the user fix a credit-card statement read with the opposite sign.

### 6. Rules every change carries

- **AI allowlist** in CLAUDE.md and the AI integration section: add this as the explicit
  exception (whole statement file, only after the per-file consent, only with Import files
  on). The guard test on the prompt's key set covers the reply/request shape, not the
  file content.
- **Analytics** (`METRICS`): `appTransactionImportStatementRead` fired on a successful read
  (properties: `kind`, `complete`), `appTransactionImportStatementDeclined` on Cancel in the
  consent dialog.
- **Offline**: the picker accepts only CSV offline; the consent's "Read with AI" reads
  `useOnline`.
- **i18n**: consent dialog, hint, notices, the three error codes, in all 11 catalogues.
- **Env vars**: none new unless the rate limit is configurable like its siblings; then
  `docs/full.env.example`.
- **Regression plan**: new items for PDF (text), scanned PDF, photo, text file, consent
  Cancel, opted-out/AI-off (CSV only), incomplete statement, unreadable file.
- **Goldens**: apiparity scenarios for `read-statement` (the harness has no AI, so a valid
  file answers `statement_unavailable`; plus unsupported type, missing file, readonly 402).
- **Docs**: user-facing mention in the import docs, and the privacy wording in the AI
  settings dialog (`AiDialog`) so "Import files" says a statement may be sent in full when
  the user chooses to.

### 7. Tests

- Go: handler gates (opted out, unsupported sniffed type, rate limit, readonly), reply
  shape checks, nothing logged beyond the allowed attrs, request built with the right
  content part per kind (fake provider).
- SPA: routing by file type, consent Cancel sends nothing, answer → `ParsedFile` →
  starting answers, incomplete notice, error codes shown.
- AI eval (tag `aieval`): a small set of anonymized statements (text PDF, scanned PDF,
  photo, text; English and Russian; one credit card) scored on row count, dates, amounts
  and signs against expected rows, under `aieval.PassThreshold`. Test files contain no real
  personal data.

## Left to the builder

- Exact copy within the meaning above, and the localized column header names.
- The timeout value and whether the client's ceiling rises for this call.
- The rate-limit numbers (match the column-guess scope's style).

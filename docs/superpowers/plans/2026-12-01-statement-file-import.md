# Statement File Import Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** With AI available, the import wizard also accepts PDF statements (text or scanned), photos of statements and text files: after a per-file consent the server has the AI turn the file into date/description/amount rows, and the existing wizard continues from there.

**Architecture:** A new `POST /api/v1/transaction/read-statement` (multipart) in the `transaction` feature sends the file to OpenRouter (directly or through the `econumo://` gateway) as a multimodal chat completion and returns rows; no statement content or entity is stored. The SPA re-encodes photos to JPEG, then turns the rows into the same `ParsedFile` the CSV path builds, with roles pre-assigned. The billing repo's chat proxy raises its limits so hosted statements fit.

**Tech Stack:** Go (stdlib `net/http`, `internal/infra/ai`), React 19 + TypeScript (vitest), OpenRouter chat completions with the `file-parser` plugin.

**Spec:** `docs/superpowers/specs/2026-12-01-statement-file-import-design.md`

Execution notes: tasks run sequentially (3, 6, 7, 9 all edit the 11 locale files). Go is `/usr/local/go/bin/go` with `GOTOOLCHAIN=go1.27.1`. The Bash tool empties `${...}` inside heredocs: write TS/JS with the Write/Edit tools. Locally run only the targeted tests named per task; full suites (`make go-test`, `make test`) run in CI. Billing and website work happens in fresh worktrees from `origin/main` (`git -C <repo> worktree add`), never by switching the primary checkouts.

Revised after a Codex (gpt-6.2-astra, xhigh) review of the first draft: redirects, response size, finish reasons, gate order, upload bounding, deadlines through middleware, HEIC, rawLines, entry points, error display, test harness names.

## Global Constraints

- No statement content (bytes, AI reply, filename, any cell, provider error text) in logs, error envelopes, analytics or the database. The idempotency middleware's key row for the POST is the only row a read writes.
- The file never leaves the browser without the consent dialog's "Read with AI" for that file, while the user is known to be eligible.
- Gate, server side, re-read right before the provider call: `cfg.AIStatementsEnabled` AND NOT `AIFactsInfo.ImportFilesAIInactive()`. `AIStatementsEnabled = AIEnabled && AIDialect ∈ {openrouter, econumo}`.
- Server-accepted kinds, sniffed from bytes: PDF (`%PDF-`), JPEG, PNG, WebP (OpenRouter's documented image types, minus GIF), UTF-8 text without NUL. HEIC and everything else → `transaction.statement_unsupported`. The browser re-encodes every picked image to JPEG (long side ≤ 2400 px, quality 0.85); an image the browser cannot decode (HEIC on Chrome) is refused locally with the same message.
- Size cap 10 MiB (`maxImportUpload`, `MAX_FILE_SIZE`), enforced on the file part in bounded memory, never spilled to disk.
- Reply rows: `date` `YYYY-MM-DD`, `description`, `amount` signed (money out negative), dot decimal, no thousands separators/symbols, in the account's own currency; a foreign original amount and code go at the end of the description, e.g. "… (USD 12.50)".
- Finish reasons: `stop` = full; `length` = keep rows closed before the cut, `complete: 0`; anything else or missing = `statement_unreadable`. Request sets `transforms: []` (no OpenRouter context compression).
- Statement-bearing HTTP requests never follow redirects (Econumo → provider/gateway, gateway → OpenRouter).
- Error codes: `transaction.statement_unavailable`, `transaction.statement_unsupported`, `transaction.statement_unreadable`; over the limit = frozen 429 envelope. In `errs.AllCodes` and all 11 `locales/*.json`.
- PDF engine `native` (was `mistral-ocr` until 2026-12-04; the model reads the PDF itself). Provider call 90 s. Handler: read deadline now+60 s at entry; after the upload is read, write deadline now+100 s. SPA request timeout 180 s.
- Rate scope `import-statement`, limit 10, IP-exempt (like `RateScopeImportColumns`).
- Metrics: `appTransactionImportStatementRead` (props `kind`, `complete`), `appTransactionImportStatementDeclined`.
- Repo rules: comments only for the why; goldens via `UPDATE_GOLDEN=1`, never hand-edited; regression plan in the same PR; `make swagger` after the Swagger block; TypeScript checked with `pnpm -C web build` (bare `tsc --noEmit` checks nothing here, `make web-lint` is oxlint only).

## Review Focus

- A reply cut off for length: closed rows kept, `complete: 0`. → Task 3 `TestRecoverRows_Truncated`.
- Valid-looking rows with `finish_reason` `content_filter`/`error`/missing: `statement_unreadable`. → Task 3 `TestReadStatement_BadFinishReason`.
- The user opts out of "Import files" after consent: no provider call. → Task 3 `TestReadStatement_OptedOutAfterConsent`.
- A reply that silently loses a row (one malformed element among valid ones): `statement_unreadable`. → Task 3 `TestReadStatement_SchemaOffShapes`.
- A lying extension (`.pdf` that is a ZIP) or a genuine HEIC: unsupported, provider untouched. → Task 3 `TestReadStatement_SniffsNotTrusts`, Task 5 `refuses an image the browser cannot decode`.
- A late answer after cancel, close or a new pick: ignored. → Task 7 `ignores a statement answer after cancel` and `after close and reopen`.

---

### Task 1: billing chat proxy limits (billing repo)

Repo `/home/dmitry/dev/econumo/billing`, branch `feature/statement-file-limits`, its own draft PR (body mentions @dmtrkzntsv; link the Econumo PR once open).

**Files:**
- Modify: `internal/aiproxy/proxy.go`, `internal/server/server.go` (chat proxy options)
- Test: `internal/aiproxy/proxy_test.go`

**Interfaces:** Produces: `aiproxy.Options` gains `MaxRequestBytes int`, `MaxResponseBytes int`, `UpstreamTimeout time.Duration`, `HandlerDeadline time.Duration` (zero = today's 1 MiB / 4 MiB / 55 s / none). Server wiring sets them for the chat proxy only: 15 MiB, 16 MiB, 95 s, 100 s; the decisions proxy keeps defaults. With `HandlerDeadline > 0` the handler calls `http.NewResponseController(w).SetReadDeadline(now+60s)` then, after reading the body, `SetWriteDeadline(now+HandlerDeadline)`. The upstream client never follows redirects (`CheckRedirect` returns `http.ErrUseLastResponse`) for both proxies. The response-decode failure log carries `err_type` (`%T`) instead of `err`.

- [ ] **Step 1: Failing tests:** `TestProxy_ChatAcceptsLargeBody` (12 MiB body forwarded byte-identical with chat options), `TestProxy_RejectsOverLimit` (limit+1 → 413), `TestProxy_DefaultsUnchanged` (zero options → 1 MiB limit still 413), `TestProxy_LargeResponse` (8 MiB upstream reply with `usage.cost` is delivered and recorded), `TestProxy_NoRedirect` (upstream 307 to a second `httptest.Server`: second server receives nothing, caller gets 307), `TestProxy_DecodeErrorNotLogged` (reply with `"usage":{"cost":"MARKER"}` → captured log lacks `MARKER`).
- [ ] **Step 2: Run** `go test ./internal/aiproxy/` → FAIL.
- [ ] **Step 3: Implement.** Through `ResponseController`, ignore `http.ErrNotSupported` only in tests' plain recorders; check billing's middleware writers implement `Unwrap` and add it where missing.
- [ ] **Step 4: Run** `go test ./...`, `go vet ./...`, gofmt → PASS.
- [ ] **Step 5: Commit, push, open draft PR.** Release prerequisite (recorded in the Econumo PR body): billing deployed and a synthetic 5 MB PDF read through the hosted gateway before an Econumo release.

### Task 2: `ai` client multimodal call

**Files:**
- Create: `internal/infra/ai/parts.go`
- Test: `internal/infra/ai/parts_test.go`

**Interfaces:**
- Produces (package `ai`):
  ```go
  type Part struct {
      Text     string // a text part when FileData and ImageURL are empty
      FileName string // with FileData: a file part
      FileData string // data URL, "data:application/pdf;base64,..."
      ImageURL string // data URL of an image
  }
  type CallOptions struct {
      MaxTokens int    // 0 = provider default
      PDFEngine string // "" = no file-parser plugin
  }
  type Reply struct {
      Content      string
      FinishReason string // as the provider reported it, "" when absent
  }
  var ErrPartsUnsupported = errors.New("ai: multimodal content needs a chat-completions dialect")
  func (c *Client) CompleteParts(ctx context.Context, userID, system string, parts []Part, schema *Schema, opts CallOptions) (Reply, error)
  ```
- Body (openai-family dialects; anthropic → `ErrPartsUnsupported`, no request): `messages[1].content` array of `{"type":"text","text"}`, `{"type":"file","file":{"filename","file_data"}}`, `{"type":"image_url","image_url":{"url"}}`; `max_tokens` when > 0; `plugins:[{"id":"file-parser","pdf":{"engine"}}]` when `PDFEngine` set; `"transforms": []` always; `response_format` when `schema != nil && c.cfg.JSONSchema && !c.noSchema.Load()`. CompleteParts never retries and never sets `noSchema`.
- Transport: a dedicated `*http.Client` (built in `New`, timeout 100 s) with `CheckRedirect` returning `http.ErrUseLastResponse`; response read limit `maxPartsResponseBytes = 16 << 20` with overflow detected (`limit+1` read → `ErrMalformedResponse`, never a silent cut); decode only `choices[0].message.content` and `choices[0].finish_reason` (annotations ignored). Errors are the existing types (`*HTTPError` status only, `*TransportError`, `ErrMalformedResponse`, `ErrEmptyResponse`).

- [ ] **Step 1: Failing tests** (`httptest.Server`): `TestCompleteParts_Body` (three part shapes, `max_tokens`, plugin engine `mistral-ocr`, `transforms` empty array, `response_format.json_schema.name`), `TestCompleteParts_FinishReason` (`length` surfaced), `TestCompleteParts_Anthropic` (`ErrPartsUnsupported`, server not hit), `TestCompleteParts_NoRetryNoSharedFlag` (400 → `*HTTPError`, one request only; a following `Complete` call still sends its schema), `TestCompleteParts_NoRedirect` (307 to a second server: second server gets nothing), `TestCompleteParts_LargeAnnotations` (3 MiB of `annotations` plus small content → content returned), `TestCompleteParts_Oversize` (17 MiB → `ErrMalformedResponse`), `TestCompleteParts_HTTPErrorText` (500 with body `MARKER` → `Error()` lacks `MARKER`).
- [ ] **Step 2: Run** `go test ./internal/infra/ai/ -run CompleteParts` → FAIL.
- [ ] **Step 3: Implement** in `parts.go` (+ the extra client field in `New`).
- [ ] **Step 4: Run** `go test ./internal/infra/ai/` → PASS.
- [ ] **Step 5: Commit** `feat(ai): Multimodal chat completions for statement reading`.

### Task 3: `ReadStatement` use case

**Files:**
- Create: `internal/transaction/read_statement.go`, `prompts/read_statement.md`
- Modify: `prompts/embed.go` (`ReadStatement = load("read_statement.md")`), `prompts/embed_test.go` (9 files; `ReadStatement` in the non-empty checks), `internal/transaction/ports.go` (`StatementCompleter`), `internal/transaction/usecase.go` (fields + `SetStatementReader`), `internal/model/transaction_view.go` (DTOs), `internal/shared/errs/codes.go` (three codes + `AllCodes`), `locales/*.json` (`errors` entries for the codes, all 11, per `locale-register`: de Sie, nl u, fr vous, pt European)
- Test: `internal/transaction/read_statement_test.go`

**Interfaces:**
- Consumes: Task 2 types; existing `AIFacts`, `AttemptLimiter`.
- Produces:
  ```go
  type StatementCompleter interface {
      CompleteParts(ctx context.Context, userID, system string, parts []ai.Part, schema *ai.Schema, opts ai.CallOptions) (ai.Reply, error)
  }
  func (s *Service) SetStatementReader(c StatementCompleter, facts AIFacts, limiter AttemptLimiter)
  const RateScopeImportStatement = "import-statement"
  func DetectStatementKind(data []byte) (kind, mime string, ok bool) // "pdf"|"image"|"text"; images: image/jpeg|image/png|image/webp
  // CheckStatementAccess is the gate the handler runs BEFORE reading the upload: reader nil or
  // facts inactive -> statement_unavailable; facts error -> statement_unreadable; limiter -> 429.
  // It reserves the rate-limit slot.
  func (s *Service) CheckStatementAccess(ctx context.Context, userID vo.Id) error
  func (s *Service) ReadStatement(ctx context.Context, userID vo.Id, req model.ReadStatementRequest) (*model.ReadStatementResult, error)
  type ReadStatementRequest struct{ Data []byte }
  type ReadStatementResult struct {
      Rows     [][3]string `json:"rows"`     // date, description, amount
      Currency *string     `json:"currency"` // most frequent valid code, upper-case
      Complete int         `json:"complete"` // 0|1
  }
  ```
- `ReadStatement` order (the handler already ran `CheckStatementAccess`): reader nil → `statement_unavailable`; facts re-read now (error → `statement_unreadable`, WARN; `ImportFilesAIInactive()` → `statement_unavailable`), no second rate reservation; sniff (empty or `!ok`) → `statement_unsupported` (validation, field `file`); provider call under `context.WithTimeout(ctx, 90*time.Second)`. All errors returned are fixed-text coded errors, never wrapping a provider or decode error.
- Parts: leading text part `{"language":"<lang|en>"}`; pdf → `Part{FileName:"statement.pdf", FileData:"data:application/pdf;base64,…"}` + `PDFEngine:"mistral-ocr"`; image → `Part{ImageURL:"data:<mime>;base64,…"}`; text → `Part{Text: string(data)}`. `MaxTokens: 8000`.
- Schema `statement_rows`: `{"rows":[{"date":string,"description":string,"amount":string,"currency":string|null}]}`, all required, no additional properties. The prompt states this literal shape too (schema may be off).
- `recoverRows(content string, truncated bool) ([]statementRow, error)`: strip to outermost `{…}`; decode `rows` as `[]json.RawMessage`; when that fails and `truncated`, walk with `json.Decoder` to `rows`, consume `[`, decode elements until the first error. Each element is validated by key and JSON type (`date`/`description`/`amount` strings present, `currency` string or null); ANY invalid complete element → `statement_unreadable` (a transaction must never vanish silently); with `length`, only the unfinished last element is discarded. A row with all three strings blank after trim is dropped. Zero rows → `statement_unreadable`.
- Finish reason: `stop` → complete 1; `length` → recover, complete 0; other or `""` → `statement_unreadable`.
- Logging: `reqctx.AddLogAttr` `outcome` (`read|opted_out|no_ai|rate_limited|unsupported|failed|empty`), `kind`, `bytes`, `rows`, `complete`; failure WARN with `user_id` + `ai.LogAttrs(err)` (type/status/cause only, never text), none on `context.Canceled`.
- Prompt `prompts/read_statement.md`, ASCII only: one row per transaction, never balances/totals/opening/closing/repeated headers; posting date when two; sign from the holder's side (card charges negative, payments to the card positive); account-currency amount, foreign original appended to the description; `currency` the account's ISO code or null; description as printed; reply only the JSON shape.

- [ ] **Step 1: Failing tests** (fake completer recording calls, fake facts, fake limiter):
  - `TestDetectStatementKind`: `%PDF-1.7` → pdf; `FF D8 FF E0` → image/jpeg; PNG signature → image/png; `RIFF\x24\x00\x00\x00WEBPVP8 ` → image/webp; `\x00\x00\x00\x18ftypheic` → !ok; UTF-8 text → text; `PK\x03\x04` → !ok; text with NUL → !ok; empty → !ok.
  - `TestReadStatement_SniffsNotTrusts`: enabled reader, ZIP bytes → `statement_unsupported`, completer not called.
  - `TestReadStatement_OptedOutAfterConsent`: `ImportFilesOff`/`AIOff`/`Readonly` → `statement_unavailable`, not called, even for unsupported bytes; nil reader → `statement_unavailable`.
  - `TestReadStatement_PDFParts`, `TestReadStatement_ImageAndText`: part shapes, opts, `system == prompts.ReadStatement`.
  - `TestReadStatement_Rows`: 3 rows (one blank) + `stop` → 2 rows, complete 1, currency `EUR` from `eur`,`EUR`,`USD`.
  - `TestRecoverRows_Truncated`: one closed row then a cut → 1 row, complete 0.
  - `TestReadStatement_BadFinishReason`: valid rows with `content_filter`, `error`, `""` → `statement_unreadable`.
  - `TestReadStatement_SchemaOffShapes`: one valid row plus one missing `amount` → `statement_unreadable`; one valid row plus `amount: 12` (number) → `statement_unreadable`; `currency: null` kept; `date: "31.02.2026"` kept verbatim (the wizard fixes it).
  - `TestCheckStatementAccess`: nil reader / opted out → `statement_unavailable`; limiter refusing → `*errs.TooManyRequestsError`; allowed → nil and one reservation.
  - `TestReadStatement_NoRows`: `{"rows":[]}`, provider error, malformed untruncated → `statement_unreadable`.
  - `TestReadStatement_NoContentInErrorsOrLogs`: file text `FILEMARKER`, reply cell `CELLMARKER`, provider error message `ERRMARKER`: captured slog output and every returned error's `Error()` lack all three.
- [ ] **Step 2: Run** `go test ./internal/transaction/ -run 'Statement|RecoverRows'` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/transaction/ ./prompts/ ./internal/test/i18ntest/ ./internal/shared/errs/` → PASS.
- [ ] **Step 5: Commit** `feat(transaction): Read statement files into rows through AI`.

### Task 4: endpoint, config flag, wiring

**Files:**
- Create: `internal/transaction/api/read_statement.go`, `internal/test/apiparity/catalogue_transaction_statement.go`
- Modify: `internal/transaction/api/routes.go`, `internal/web/middleware/{accesslog,compress,idempotency}.go` (`Unwrap() http.ResponseWriter` on each wrapper lacking it), `internal/config/config.go` (`AIStatementsEnabled`), `internal/web/router/router.go` + `router_test.go` (`AI_STATEMENTS_ENABLED`), `internal/server/server.go` (seam `TransactionStatementReader apptransaction.StatementCompleter`; wiring like `SetColumnAdvisor` but only when `cfg.AIStatementsEnabled`; limit `RateScopeImportStatement: 10`; IP-exempt), committed OpenAPI docs (`make swagger`), apiparity goldens, `docs/full.env.example` (beside `ECONUMO_AI_DSN`: photo statements need a vision-capable `model=`; statements need `openrouter://` or `econumo://`)
- Test: `internal/config/config_test.go`, `internal/web/middleware/deadline_test.go`, `internal/server/statement_ai_test.go`

**Interfaces:**
- Consumes: Task 3.
- Produces: `POST /api/v1/transaction/read-statement` (auth, multipart field `file`), 200 envelope via `httpx.OK(w, result)`; runtime config `AI_STATEMENTS_ENABLED`.
- Handler: `RequireUser`; `CheckStatementAccess` (error → written, body never read); `rc := http.NewResponseController(w)`; `rc.SetReadDeadline(now+60s)`; `r.Body = http.MaxBytesReader(w, r.Body, maxImportRequest)`; `r.MultipartReader()`; take the first part named `file` and `io.ReadAll(io.LimitReader(part, maxImportUpload+1))`; more than `maxImportUpload` bytes, no `file` part, or any multipart error → `statement_unsupported` on field `file` (fixed text); then `rc.SetWriteDeadline(now+100s)`; call the service; errors via `httpx.WriteError` (all fixed-text). No `PinIdempotency`. Swagger block like `ImportTransactionList`, saying the whole file goes to the server's AI provider, only at the caller's explicit request, and nothing of it is stored.

- [ ] **Step 1: Failing tests:** rate-limited or opted-out caller → error written and the multipart body is never read (a body reader that fails the test when read); `TestConfig_AIStatementsEnabled` (openrouter+model, econumo+model → true; openai, anthropic, no model → false); `TestDeadlinesThroughMiddleware` (a handler behind the real API middleware chain calls `SetReadDeadline`/`SetWriteDeadline`: no `ErrNotSupported`); `internal/server/statement_ai_test.go` with the seam's fake completer: PDF upload → rows; exactly 10 MiB accepted; 10 MiB + 1 → `statement_unsupported` and fake not called; `ai_import_files` off → `statement_unavailable`, not called; readonly user → 402; log capture during a success and a failure lacks the filename marker and file-text marker; router test expects `"AI_STATEMENTS_ENABLED":false`.
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement.** apiparity scenarios (harness has no AI): `err:read-statement-unavailable` (tiny PDF, owner, 400), `err:read-statement-readonly` (402), `err:read-statement-missing-file` (400). No unsupported-bytes scenario: without AI it answers `unavailable`, which `err:read-statement-unavailable` already covers; unsupported bytes are tested in Task 3 with an enabled fake. Then `make swagger`, `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, inspect the diff.
- [ ] **Step 4: Run** `go test ./internal/transaction/... ./internal/config/ ./internal/web/... ./internal/server/ -run 'Statement|AIStatements|Deadline|Router'` and `go test ./internal/test/apiparity/` → PASS; `go vet` + gofmt on touched packages.
- [ ] **Step 5: Commit** `feat(transaction): read-statement endpoint and AI_STATEMENTS_ENABLED`.

### Task 5: SPA plumbing — config, API, upload preparation, statement → ParsedFile

**Files:**
- Modify: `web/src/lib/config.ts` (+ test), `web/src/api/transaction.ts`, `web/src/lib/metrics.ts`
- Create: `web/src/features/csvImport/statement.ts`, `statement.test.ts`

**Interfaces:**
- Produces:
  ```ts
  export function isAiStatementsEnabled(): boolean // AI_STATEMENTS_ENABLED === true
  export interface ReadStatementDto { rows: [string, string, string][]; currency: string | null; complete: 0 | 1 }
  export async function readStatement(file: File, opts?: { signal?: AbortSignal }): Promise<ReadStatementDto> // multipart POST, timeout 180000
  // metrics
  TRANSACTION_IMPORT_STATEMENT_READ: 'appTransactionImportStatementRead'
  TRANSACTION_IMPORT_STATEMENT_DECLINED: 'appTransactionImportStatementDeclined'
  // statement.ts
  export const STATEMENT_ACCEPT: string // ".csv,text/csv,.pdf,application/pdf,.txt,text/plain,image/*"
  export type FileRoute = 'csv' | 'statement' | 'other'
  export function routeFile(file: File): FileRoute // csv: .csv or text/csv; statement: .pdf/application/pdf, .txt/text/plain, image/* or .heic/.heif/.jpg/.jpeg/.png/.webp
  export interface StatementInfo { kind: 'pdf' | 'image' | 'text'; currency: string | null; complete: boolean; rows: number }
  export function statementKind(file: File): StatementInfo['kind']
  export async function prepareStatementUpload(file: File): Promise<File | { error: 'too_big' | 'unsupported' }>
  export function statementToParsed(dto: ReadStatementDto, headers: { date: string; description: string; amount: string }): ParsedFile
  export function statementAnswers(start: WizardAnswers, info: StatementInfo, currencies: ReadonlyArray<{ id: string; code: string }>): WizardAnswers
  export function statementCurrencyId(info: StatementInfo | undefined, currencies: ReadonlyArray<{ id: string; code: string }>): string | null
  ```
- `prepareStatementUpload`: images → `createImageBitmap(file, { imageOrientation: 'from-image' })` (failure → `unsupported`), draw scaled so the long side ≤ 2400 px, `canvas.toBlob(cb, 'image/jpeg', 0.85)`, new `File` named `<base>.jpg`; pdf/text unchanged; result > `MAX_FILE_SIZE` → `too_big`.
- `statementToParsed`: `header` = the three names; `rows` as given; `delimiter: ','`; `rawLines[i]` = row i as one quoted CSV record (via `@/lib/csv` quoting, embedded newlines kept); `rowLines[i] = i + 2`.
- `statementAnswers`: date `{column:0, order:'ymd'}`, description `1`, amount `{mode:'single', column:2, inColumn:null, outColumn:null, flip:false, sep:'.'}`, extras untouched; when `start.account?.kind === 'new'`, its `currencyId` = `statementCurrencyId(...) ?? start.account.currencyId`.

- [ ] **Step 1: Failing tests:** `routeFile` table (`a.CSV`, `text/csv`, `a.pdf`, `a.txt`, `IMG.HEIC` with empty type, `image/png`, `a.zip`); `statementToParsed` + `prepareRows(..., statementAnswers(...), new Map())` → signed amounts, ISO dates; a bad second row whose description holds a newline shows its own raw record (not the previous row's); currency `USD` preselected for a `new` start when USD exists, unchanged when unknown/null; existing-account answer unchanged; `prepareStatementUpload`: PDF passes through, `refuses an image the browser cannot decode` (mock `createImageBitmap` rejecting) → `unsupported`, a decodable image → JPEG `File`; `isAiStatementsEnabled`.
- [ ] **Step 2: Run** `pnpm -C web vitest run src/features/csvImport/statement.test.ts src/lib/config.test.ts` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same and `pnpm -C web build` → PASS.
- [ ] **Step 5: Commit** `feat(csv-import): Statement upload preparation and wizard file`.

### Task 6: consent dialog and File step

**Files:**
- Create: `web/src/features/csvImport/StatementConsent.tsx`, `StatementConsent.test.tsx`
- Modify: `web/src/features/csvImport/steps/FileStep.tsx` (+ test), `locales/*.json` (all 11)

**Interfaces:**
- Produces:
  ```ts
  export function StatementConsent(props: { open: boolean; fileName: string; eligible: boolean; onCancel: () => void; onConfirm: () => void }) // ResponsiveDialog
  // FileStep new props
  accept?: string            // default ".csv,text/csv"
  statements?: boolean       // hint_statement instead of hint
  incomplete?: number | null // rows read when cut short → notice
  serverError?: string | null // a translated server message, shown like `error`
  onCancelReading?: () => void // Cancel beside the reading status
  ```
  `FileError` gains `'unsupported'` (message: "This file can't be read. Choose a PDF, a photo (JPEG, PNG or WebP), a text file or a CSV.").
- Copy (en, keys `transactions.import_wizard.statement.*`): `title` "Read this statement with AI?"; `body` "Econumo can't read this file directly. It can send it to the AI service set up on this server, which turns it into a list of transactions for you to check. The AI will see the whole file, including amounts, dates, descriptions and any names or account numbers on it. Econumo saves nothing until you press Import."; `confirm` "Read with AI"; `cancel` "Cancel"; `incomplete` "This statement was too long to read in full. Only the first {count} transactions were read; import the rest from a shorter file."; `currency_mismatch` "This statement is in {statement}; the account is in {account}. Amounts are imported as they are."; `file.hint_statement` "CSV, PDF, a photo of a statement or a text file".
- Confirm is disabled unless `useOnline()` and `eligible`.

- [ ] **Step 1: Failing tests:** consent body shown; Cancel → `onCancel` only; confirm → `onConfirm`; confirm disabled offline and when `eligible` false. FileStep: `accept` reaches the input; `statements` swaps the hint; `incomplete={40}` shows the notice; `serverError` renders in the alert; `onCancelReading` renders Cancel while `reading`.
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `pnpm -C web vitest run src/features/csvImport src/lib/offline-coverage.test.ts` and `go test ./internal/test/i18ntest/` → PASS.
- [ ] **Step 5: Commit** `feat(csv-import): Statement consent and File step`.

### Task 7: wizard flow and entry points

**Files:**
- Modify: `web/src/features/csvImport/ImportWizard.tsx` (`LoadedFile` + flow), `web/src/features/csvImport/wizard.ts` (`LoadedWizardState.statement?: StatementInfo`), `steps/AccountStep.tsx` (statement currency in `newFallback`, no column mode for statements, mismatch note), `steps/PreviewStep.tsx` (incomplete notice), `web/src/features/onboarding/ImportStep.tsx` (+ test: drop uses `routeFile` + availability, hint), `web/src/features/imports/ImportsDataPage.tsx` (entry label "Import file" when statements are offered), `locales/*.json`
- Test: `web/src/features/csvImport/ImportWizard.test.tsx`, `web/src/features/onboarding/ImportStep.test.tsx`

**Interfaces:**
- Consumes: Tasks 5 and 6.
- Add `export function useStatementsOffered(): boolean` (in `statement.ts` or a hook file next to it): `online && isAiEnabled() && isAiStatementsEnabled() && user !== undefined && userAiImportFilesActive(user)` — a pending or failed user query is not eligible.
- Flow in `handleFile(picked)`:
  - `routeFile` = `csv` or `other` → existing CSV path, unchanged. `statement` while not offered → FileStep `unreadable` without parsing (spec: a non-CSV statement never goes through the CSV reader, so nothing of it can reach `suggest-import-columns`).
  - A `.txt`/`text/plain` while offered: `readCsvFile` first; a result with a header of 2+ columns takes the CSV path, anything else goes to consent.
  - `statement` while offered → `prepareStatementUpload` (error → FileStep `too_big`/`unsupported`), then hold `pendingStatement` and open `StatementConsent` with `eligible={useStatementsOffered()}`. Cancel → declined metric, empty File step. Confirm → reading state, `readStatement(prepared, {signal})` under `readToken`; Cancel while reading aborts and resets.
  - `reset()` and the dialog's `dismiss()` both bump `readToken`, abort the request and clear `pendingStatement`; losing eligibility while consent is open clears it too.
  - Success → `setLoaded({file: statementToParsed(dto, localized headers), fileName: picked.name, profiles, statement: info})`, read metric with `{kind, complete}`. `asksAi` is false with `loaded.statement`; starting answers pass through `statementAnswers`; opens like a CSV (Account step / phone list).
  - Failure → `serverError` = the envelope's translated message (`apiErrorMessage`), except HTTP 409 (replay) → the `statement_unreadable` text from i18n; 429 → its message.
- AccountStep for a statement: no "from a column" option; "New account" fallback currency = `statementCurrencyId(...)` unless the user already picked one; existing account with another currency code → `currency_mismatch` note.
- PreviewStep and FileStep: `incomplete` notice with `info.rows` when `!info.complete`.

- [ ] **Step 1: Failing tests** (msw): PDF with AI on → consent; Cancel → no request, declined metric; confirm → Check shows rows with roles assigned, no `suggest-import-columns` request; `complete:0` → notice; `shows unreadable and stays on file` (400 `statement_unreadable` envelope); 409 replay → unreadable text, not "Operation is locked"; 429 → rate message; `ignores a statement answer after cancel`; `after close and reopen` (late answer lands nowhere); user query pending → PDF goes the CSV path (consent not offered); option switched off while consent open → confirm disabled; `AI_STATEMENTS_ENABLED` false → input accepts CSV only; user with an existing EUR account picks New account for a USD statement → USD preselected; picks the EUR account → mismatch note; no column option for statements. ImportStep: a dropped PDF with statements offered opens the wizard; without → today's not-CSV message. With `AI_ENABLED` true and `AI_STATEMENTS_ENABLED` false, a dropped multi-line `.txt` shows `unreadable` and makes zero requests to `suggest-import-columns` and `read-statement`.
- [ ] **Step 2: Run** `pnpm -C web vitest run src/features/csvImport/ImportWizard.test.tsx src/features/onboarding` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `pnpm -C web vitest run src/features src/lib`, `pnpm -C web build`, `make web-lint` → PASS (`metrics-coverage` sees both keys).
- [ ] **Step 5: Commit** `feat(csv-import): Import PDF, photo and text statements`.

### Task 8: AI eval

**Files:**
- Modify: `internal/test/aieval/aieval.go` (`func (c *Completer) CompleteParts(ctx context.Context, userID, system string, parts []ai.Part, schema *ai.Schema, opts ai.CallOptions) (ai.Reply, error)` with the same one-retry and counters)
- Create: `internal/transaction/statement_aieval_test.go` (tag `aieval`, test `TestAIEvalReadStatement`), `internal/transaction/testdata/statements/` (fixtures + `expected.json`), `internal/transaction/testdata/statements/generate.mjs`

- Fixtures, synthetic only, rendered by `generate.mjs` with the pre-installed Playwright Chromium from inline HTML (run with node from the repo root, not from inside testdata): `text_en.pdf`, `text_ru.pdf`, `scan_en.pdf` (screenshot embedded as the only content of a PDF page), `photo_en.jpg` (screenshot with a slight CSS rotation), `credit_card_en.pdf` (charges positive on paper, one purchase in USD), `plain_en.txt`; 8-15 rows each. `expected.json`: per fixture rows `[date, amount]`, `currency`, and for the card the foreign row's original `"USD 12.50"`.
- Scoring per fixture: row count equal; each expected row matched on date + amount; currency equal; card foreign row's description contains the exact original amount and code. Area pass at `aieval.PassThreshold`.

- [ ] **Step 1: Write and run** the generator; commit fixtures.
- [ ] **Step 2: Write** the wrapper method and the eval.
- [ ] **Step 3: Run** `make ai-eval` if `ECONUMO_AI_DSN` is set; otherwise `go vet -tags aieval ./internal/transaction/ ./internal/test/aieval/` and report the eval as not run.
- [ ] **Step 4: Commit** `test(transaction): Statement reading AI eval`.

Real-provider check (needs a DSN from the product owner; blocks marking the PR ready, not building): run the fixtures plus one 4-5 page statement through `openrouter://` and confirm the image part, the `mistral-ocr` plugin, `transforms: []` and `max_tokens: 8000` are accepted and a long statement finishes inside 90 s; if the timeout fires before `length`, lower `MaxTokens` from measured throughput.

### Task 9: docs and rules

**Files:**
- Modify (econumo): `CLAUDE.md` (AI integration: statement reading is the explicit allowlist exception — whole file, per-file consent, Import files on, `openrouter://`/`econumo://` only; Import files bullet names `read-statement`; CSV import line mentions statements), `docs/regression-test-plan.md` (text PDF, scanned PDF, 📱 photo, text file, 📱 consent Cancel, AI off/opted out → CSV only, incomplete statement, unreadable/unsupported file, currency mismatch, onboarding drop of a PDF), `web/src/features/settings/AiDialog.tsx` + `locales/*.json` (`import_files_info` and `info_import_files_never` no longer say rows/amounts are never sent; state that a statement you choose to read with AI is sent in full), spec amendments (HEIC refused, JPEG re-encode, finish reasons, idempotency row, consent copy).
- Modify (website repo `/home/dmitry/dev/econumo/website`, branch `feature/statement-import-docs`, draft PR): `src/content/docs/en/user-guide/csv-import-export.mdx` (statement import section: formats, consent, what the AI sees, that OpenRouter/provider retention is the server operator's setting) and the other languages' copies of that page if the site keeps them.

- [ ] **Step 1: Edit** the files.
- [ ] **Step 2: Run** `pnpm -C web vitest run src/features/settings`, `go test ./internal/test/i18ntest/`, and the website's own build/lint → PASS.
- [ ] **Step 3: Commit** (both repos), push the website branch, open its draft PR.

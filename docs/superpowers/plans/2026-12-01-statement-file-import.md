# Statement File Import Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** With AI available, the CSV import wizard also accepts PDF statements (text or scanned), photos of statements and text files: after a per-file consent the server has the AI turn the file into date/description/amount rows, and the existing wizard continues from there.

**Architecture:** A new `POST /api/v1/transaction/read-statement` (multipart) in the `transaction` feature sends the file to OpenRouter (directly or through the `econumo://` gateway) as a multimodal chat completion and returns rows without storing anything. The SPA turns the rows into the same `ParsedFile` the CSV path builds, with roles pre-assigned. The billing repo's AI proxy raises its body size and time limits so hosted statements fit.

**Tech Stack:** Go (stdlib `net/http`, `internal/infra/ai`), React 19 + TypeScript (vitest), OpenRouter chat completions with the `file-parser` plugin.

**Spec:** `docs/superpowers/specs/2026-12-01-statement-file-import-design.md`

## Global Constraints

- Nothing is persisted by a statement read; the file bytes, the AI reply, the filename and any cell value never reach logs, errors or analytics.
- The file never leaves the browser without the consent dialog's "Read with AI" for that file, in that wizard session.
- Gate (server, re-read right before the provider call): `cfg.AIStatementsEnabled` AND NOT `AIFactsInfo.ImportFilesAIInactive()`. `AIStatementsEnabled = AIEnabled && AIDialect ∈ {openrouter, econumo}`.
- Accepted kinds, sniffed from bytes: PDF (`%PDF-`), JPEG, PNG, WebP, HEIC (`ftypheic`/`ftypheix`/`ftypmif1` at offset 4), UTF-8 text without NUL. Size cap 10 MB (`maxImportUpload`, `MAX_FILE_SIZE`).
- Reply rows: `date` `YYYY-MM-DD`, `description`, `amount` signed (money out negative), dot decimal, no thousands separators/symbols, always in the account's own currency (a foreign original amount goes at the end of the description, e.g. "… (USD 12.50)").
- Error codes: `transaction.statement_unavailable`, `transaction.statement_unsupported`, `transaction.statement_unreadable`; over the limit = frozen 429 envelope. All in `errs.AllCodes` and in all 11 `locales/*.json`.
- PDF engine `mistral-ocr`. Provider call timeout 90 s; handler write deadline extended to 110 s and read deadline to 60 s via `http.ResponseController`.
- Rate scope `import-statement`, limit 10, IP-exempt (same style as `RateScopeImportColumns`).
- Metrics: `appTransactionImportStatementRead` (props `kind`, `complete`), `appTransactionImportStatementDeclined`.
- Repo rules: comments only for the why; regenerate goldens with `UPDATE_GOLDEN=1`, never hand-edit; `.sql`/prompt rules as in CLAUDE.md; regression plan updated in the same PR; `make swagger` after the handler's Swagger block.

## Review Focus

- A reply cut off for length (`finish_reason: "length"`): rows closed before the cut are kept, `complete: 0`, never `statement_unreadable` when at least one row survived. → Task 2 test `TestRecoverRows_Truncated`.
- A file whose extension lies (a `.pdf` that is a ZIP, an `.txt` that is binary): sniffed as unsupported, nothing sent to the provider. → Task 3 test `TestReadStatement_SniffsNotTrusts`.
- The user toggles "Import files" off in another tab between consent and send: server re-reads facts and answers `statement_unavailable` without calling the provider. → Task 3 test `TestReadStatement_OptedOutAfterConsent`.
- A statement with zero transactions (a summary page, a blank photo): `statement_unreadable`, the wizard shows the error and stays on the File step. → Task 3 test `TestReadStatement_NoRows`, Task 7 test `shows unreadable and stays on file`.
- A late answer after the user cancelled or picked another file: ignored (read token), no step opens. → Task 7 test `ignores a statement answer after cancel`.

---

### Task 1: billing proxy limits (billing repo)

Separate repo `/home/dmitry/dev/econumo/billing`, branch `feature/statement-file-limits`, its own PR (draft, body mentions @dmtrkzntsv, links the econumo PR once open).

**Files:**
- Modify: `billing/internal/aiproxy/proxy.go` (`maxRequestBytes`, `upstreamTimeout`, handler deadlines)
- Modify: `billing/cmd/billing/main.go` only if the per-route deadline approach cannot cover ReadTimeout
- Test: `billing/internal/aiproxy/proxy_test.go`

**Interfaces:** Produces: the gateway accepts bodies up to 15 MiB (`maxRequestBytes = 15 << 20`) and waits up to 95 s upstream (`upstreamTimeout = 95 * time.Second`). The proxy handler extends its own deadlines via `http.NewResponseController(w)`: write deadline now+100 s, read deadline now+60 s; other billing routes keep the server-wide 30/60 s.

- [ ] **Step 1: Write failing tests** `TestProxy_AcceptsLargeBody` (a 12 MiB JSON body is forwarded, upstream sees identical bytes) and `TestProxy_RejectsOverLimit` (15 MiB + 1 → 413 `Request body too large`), and `TestProxy_SlowUpstreamWithinTimeout` (fake upstream sleeping beyond the old 55 s is impractical: inject `Options.Client` timeout and assert the default client built by the constructor has `Timeout == 95*time.Second`).
- [ ] **Step 2: Run** `go test ./internal/aiproxy/` → FAIL.
- [ ] **Step 3: Implement** the constants and the deadline extension at the top of the proxy handler (before reading the body). Update the `upstreamTimeout` comment to name the per-route write deadline.
- [ ] **Step 4: Run** `go test ./internal/aiproxy/` and the repo's lint (`go vet ./...`, gofmt) → PASS.
- [ ] **Step 5: Commit, push, open draft PR.**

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
      FileData string // data URL, e.g. "data:application/pdf;base64,..."
      ImageURL string // data URL of an image
  }
  type CallOptions struct {
      MaxTokens int    // 0 = provider default
      PDFEngine string // "" = no file-parser plugin
  }
  type Reply struct {
      Content   string
      Truncated bool // finish_reason == "length"
  }
  var ErrPartsUnsupported = errors.New("ai: multimodal content needs a chat-completions dialect")
  func (c *Client) CompleteParts(ctx context.Context, userID, system string, parts []Part, schema *Schema, opts CallOptions) (Reply, error)
  ```
- Wire format (openai dialect only; anthropic → `ErrPartsUnsupported` without a request): `messages[1].content` is an array of `{"type":"text","text":…}`, `{"type":"file","file":{"filename":…,"file_data":…}}`, `{"type":"image_url","image_url":{"url":…}}`; `max_tokens` when > 0; `plugins: [{"id":"file-parser","pdf":{"engine":…}}]` when `PDFEngine` set; `response_format` as `Complete` does, including the 400-retry-without-schema behaviour and `noSchema`. Bearer/signing through `setBearer`. Errors carry status only (same types as `Complete`).

- [ ] **Step 1: Write failing tests** against an `httptest.Server`: `TestCompleteParts_Body` (decoded body has the three part shapes, `max_tokens`, the plugin with engine `mistral-ocr`, `response_format.json_schema.name`), `TestCompleteParts_Truncated` (`finish_reason:"length"` → `Reply{Truncated:true}`), `TestCompleteParts_Anthropic` (returns `ErrPartsUnsupported`, server not hit), `TestCompleteParts_SchemaRetry` (first 400 → resent without `response_format`), `TestCompleteParts_HTTPError` (500 → `*HTTPError`, no body text in `Error()`).
- [ ] **Step 2: Run** `go test ./internal/infra/ai/ -run CompleteParts` → FAIL.
- [ ] **Step 3: Implement** in `parts.go`; extend the `response` struct's choice with `FinishReason string \`json:"finish_reason"\`` (shared with `Complete`, which ignores it). Use the existing `c.http` client; the caller's context carries the 90 s.
- [ ] **Step 4: Run** `go test ./internal/infra/ai/` → PASS.
- [ ] **Step 5: Commit** `feat(ai): Multimodal chat completions for statement reading`.

### Task 3: `ReadStatement` use case

**Files:**
- Create: `internal/transaction/read_statement.go`, `prompts/read_statement.md`
- Modify: `prompts/embed.go` (`ReadStatement = load("read_statement.md")`), `internal/transaction/ports.go` (`StatementCompleter`), `internal/transaction/usecase.go` (fields + `SetStatementReader`), `internal/model/transaction_view.go` (DTOs), `internal/shared/errs/codes.go` (three codes + `AllCodes`), `locales/*.json` (`errors.transaction.statement_*` in all 11)
- Test: `internal/transaction/read_statement_test.go`

**Interfaces:**
- Consumes: `ai.Part`, `ai.CallOptions`, `ai.Reply` (Task 2); existing `AIFacts`, `AttemptLimiter`.
- Produces:
  ```go
  // ports.go
  type StatementCompleter interface {
      CompleteParts(ctx context.Context, userID, system string, parts []ai.Part, schema *ai.Schema, opts ai.CallOptions) (ai.Reply, error)
  }
  // usecase.go
  func (s *Service) SetStatementReader(c StatementCompleter, facts AIFacts, limiter AttemptLimiter)
  // read_statement.go
  const RateScopeImportStatement = "import-statement"
  func DetectStatementKind(data []byte) (kind, mime string, ok bool) // kind: "pdf" | "image" | "text"
  func (s *Service) ReadStatement(ctx context.Context, userID vo.Id, req model.ReadStatementRequest) (*model.ReadStatementResult, error)
  // model
  type ReadStatementRequest struct { Data []byte }
  type ReadStatementResult struct {
      Rows     [][3]string `json:"rows"`     // date, description, amount
      Currency *string     `json:"currency"` // the code most rows carry, upper-case ISO 4217
      Complete int         `json:"complete"` // 0|1
  }
  ```
- Order of checks: empty data / `!ok` sniff → `statement_unsupported` (validation error, field `file`); reader nil → `statement_unavailable`; facts error → `statement_unreadable` (WARN); `ImportFilesAIInactive()` → `statement_unavailable`; limiter Allow/Reserve fails → `*errs.TooManyRequestsError`; provider call with `context.WithTimeout(ctx, 90*time.Second)`.
- Parts: pdf → `Part{FileName:"statement.pdf", FileData:"data:application/pdf;base64,…"}` + `PDFEngine:"mistral-ocr"`; image → `Part{ImageURL:"data:<mime>;base64,…"}`; text → `Part{Text: string(data)}`. Always a leading text part with the user's language (`{"language":"de"}`). `MaxTokens: 32000`.
- Reply schema `ai.Schema{Name:"statement_rows"}`: `{"rows":[{"date":string,"description":string,"amount":string,"currency":string|null}]}`, all required, no additional properties.
- `recoverRows(content string, truncated bool) (rows []statementRow, ok bool)`: full `json.Unmarshal` first (strip to outermost `{…}` like `askColumns`); if that fails and `truncated`, walk with `json.Decoder`: find the `rows` key, consume `[`, decode elements one by one, stop at the first error, keep what decoded. Drop rows whose three fields are all blank after trim. Zero rows → `statement_unreadable`. `Complete = 0` when `truncated`, else 1. `Currency` = the most frequent non-empty upper-cased `currency` matching `^[A-Z]{3}$`, nil when none.
- Logging: `reqctx.AddLogAttr` for `outcome` (`read|opted_out|no_ai|rate_limited|failed|unsupported|empty`), `kind`, `bytes`, `rows`, `complete`; failures WARN with `user_id` + `ai.LogAttrs(err)` only, skip WARN on `context.Canceled`.
- Prompt `prompts/read_statement.md`: the spec §4 rules (one row per transaction, not balances/totals/opening/closing/repeated headers; posting date when two; sign from the holder's side, credit-card charges negative; account-currency amount, foreign original appended to description; `currency` the account's code or null; description as printed; answer in the schema only). ASCII only.

- [ ] **Step 1: Write failing tests** with a fake `StatementCompleter` recording calls and fake facts/limiter:
  - `TestDetectStatementKind` table: `%PDF-1.7…`→pdf; JPEG `FF D8 FF`→image/jpeg; PNG sig→image/png; `RIFF????WEBP`→image/webp; HEIC `\x00\x00\x00\x18ftypheic`→image/heic; UTF-8 text→text/plain; ZIP `PK\x03\x04`→!ok; text with NUL→!ok; empty→!ok.
  - `TestReadStatement_SniffsNotTrusts`: ZIP bytes → `statement_unsupported`, completer not called.
  - `TestReadStatement_OptedOutAfterConsent`: facts `ImportFilesOff:true` → `statement_unavailable`, not called. Same for `AIOff`, `Readonly`; nil reader → `statement_unavailable`.
  - `TestReadStatement_RateLimited` → `*errs.TooManyRequestsError`, not called.
  - `TestReadStatement_PDFParts`: parts = language text + file part with `data:application/pdf;base64,` prefix; opts `PDFEngine=="mistral-ocr"`, `MaxTokens==32000`; system == `prompts.ReadStatement`.
  - `TestReadStatement_ImageAndText`: image → `ImageURL` with `data:image/png;base64,`; text → text part equal to the file content, no engine.
  - `TestReadStatement_Rows`: reply with 3 rows (one all-blank) → 2 rows, `Complete==1`, `Currency=="EUR"` when two rows say `eur` and one `USD`.
  - `TestRecoverRows_Truncated`: content `{"rows":[{"date":"2026-11-01","description":"A","amount":"-1.00","currency":null},{"date":"2026-11-02","desc` with truncated → 1 row, `Complete==0`.
  - `TestReadStatement_NoRows`: `{"rows":[]}` → `statement_unreadable`; provider error → `statement_unreadable`; malformed untruncated → `statement_unreadable`.
- [ ] **Step 2: Run** `go test ./internal/transaction/ -run 'Statement|RecoverRows'` → FAIL.
- [ ] **Step 3: Implement** codes, DTOs, port, setter, prompt + embed, `read_statement.go`, locale entries (translate per `locale-register`: de Sie, nl u, fr vous, pt European).
- [ ] **Step 4: Run** `go test ./internal/transaction/ ./prompts/ ./internal/test/i18ntest/ ./internal/shared/errs/` → PASS.
- [ ] **Step 5: Commit** `feat(transaction): Read statement files into rows through AI`.

### Task 4: endpoint, config flag, wiring

**Files:**
- Create: `internal/transaction/api/read_statement.go`
- Modify: `internal/transaction/api/routes.go`, `internal/config/config.go` (`AIStatementsEnabled`), `internal/web/router/router.go` (`AI_STATEMENTS_ENABLED`) + `router_test.go` expected document, `internal/server/server.go` (seam `TransactionStatementReader StatementCompleter`, `SetStatementReader` wiring, limit `RateScopeImportStatement: 10`, IP-exempt), `internal/test/apiparity/` (new `catalogue_transaction_statement.go` + goldens), committed OpenAPI docs (`make swagger`), `docs/full.env.example` (note on `model=` being vision-capable for photo statements, next to `ECONUMO_AI_DSN`)
- Test: `internal/transaction/api/read_statement_test.go`, `internal/config/config_test.go`, `internal/server/statement_ai_test.go`

**Interfaces:**
- Consumes: `Service.ReadStatement`, `RateScopeImportStatement` (Task 3).
- Produces: `POST /api/v1/transaction/read-statement`, auth, multipart field `file`; `200` envelope `data = model.ReadStatementResult`; runtime config key `AI_STATEMENTS_ENABLED` (bool). Handler: `RequireUser`; `rc := http.NewResponseController(w)`; `rc.SetReadDeadline(now+60s)`, `rc.SetWriteDeadline(now+110s)` (ignore `ErrNotSupported`); `MaxBytesReader(maxImportRequest)`; `ParseMultipartForm(maxImportUpload)`; missing/oversize/unparseable → `statement_unsupported` on field `file`; read the part, call service, `httpx.WriteOK`. No `reqctx.PinIdempotency`. Swagger block like `ImportTransactionList`, describing that the whole file goes to the server's AI provider and only on the caller's explicit request.

- [ ] **Step 1: Write failing tests:** `TestConfig_AIStatementsEnabled` (openrouter+model → true; econumo+model → true; openai/anthropic → false; no model → false); handler tests through the harness (missing file → 400 `statement_unsupported`; readonly → 402; no AI wired → 400 `statement_unavailable`); `internal/server/statement_ai_test.go` using the seam with a fake completer: a PDF upload returns rows, and `ai_import_files` off returns `statement_unavailable` without a call; router test expects `"AI_STATEMENTS_ENABLED":false` in the document.
- [ ] **Step 2: Run** the new tests → FAIL.
- [ ] **Step 3: Implement**; add apiparity scenarios: `read-statement` (valid tiny PDF, owner → `statement_unavailable` since the harness has no AI), `read-statement-readonly`, `err:read-statement-missing-file`, `err:read-statement-unsupported` (ZIP bytes). Then `make swagger` and `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, inspect the diff.
- [ ] **Step 4: Run** `make go-test` → PASS (coverage gate included).
- [ ] **Step 5: Commit** `feat(transaction): read-statement endpoint and AI_STATEMENTS_ENABLED`.

### Task 5: SPA plumbing — API, config, statement → ParsedFile

**Files:**
- Modify: `web/src/lib/config.ts` (+ test), `web/src/api/transaction.ts`, `web/src/lib/metrics.ts`
- Create: `web/src/features/csvImport/statement.ts`, `web/src/features/csvImport/statement.test.ts`

**Interfaces:**
- Produces:
  ```ts
  // config.ts
  export function isAiStatementsEnabled(): boolean            // AI_STATEMENTS_ENABLED === true
  // api/transaction.ts
  export interface ReadStatementDto { rows: [string, string, string][]; currency: string | null; complete: 0 | 1 }
  export async function readStatement(file: File, opts?: { signal?: AbortSignal }): Promise<ReadStatementDto> // multipart POST, timeout 120000 ms, throws axios errors like other calls
  // metrics.ts
  TRANSACTION_IMPORT_STATEMENT_READ: 'appTransactionImportStatementRead'
  TRANSACTION_IMPORT_STATEMENT_DECLINED: 'appTransactionImportStatementDeclined'
  // statement.ts
  export const STATEMENT_ACCEPT: string // ".csv,text/csv,.pdf,application/pdf,.txt,text/plain,image/jpeg,image/png,image/webp,image/heic,.heic"
  export function isCsvFile(file: File): boolean               // .csv extension or text/csv type
  export interface StatementInfo { kind: 'pdf' | 'image' | 'text'; currency: string | null; complete: boolean }
  export function statementKind(file: File): StatementInfo['kind'] // from type/extension, for analytics only
  export function statementToParsed(dto: ReadStatementDto, headers: { date: string; description: string; amount: string }): ParsedFile
  export function statementAnswers(start: WizardAnswers, info: StatementInfo, currencies: ReadonlyArray<{ id: string; code: string }>): WizardAnswers
  ```
- `statementToParsed`: header `[date, description, amount]`, rows as given, `delimiter: ','`, `rawLines` = header + one comma-joined line per row (via `buildCsvText` quoting from `@/lib/csv`), `rowLines[i] = i + 2`.
- `statementAnswers`: date `{column:0, order:'ymd'}`, description `1`, amount `{mode:'single', column:2, inColumn:null, outColumn:null, flip:false, sep:'.'}`, extras untouched; account untouched except `kind:'new'` gets `currencyId` of the currency whose code equals `info.currency`, when one exists.

- [ ] **Step 1: Write failing tests** in `statement.test.ts`: `statementToParsed` shape (header, rows, `rowLines`), `prepareRows(statementToParsed(dto), statementAnswers(...), new Map())` yields signed amounts and ISO dates for a 2-row DTO; new account currency preselected for `currency:'USD'` when USD exists, untouched when unknown or `null`; existing-account answer unchanged; `isCsvFile` for `a.CSV`, `text/csv`, not `a.pdf`. Config test for `isAiStatementsEnabled`.
- [ ] **Step 2: Run** `pnpm -C web vitest run src/features/csvImport/statement.test.ts src/lib/config.test.ts` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same → PASS; `pnpm -C web tsc --noEmit` (or `make web-lint`) clean.
- [ ] **Step 5: Commit** `feat(csv-import): Statement answer to wizard file`.

### Task 6: consent dialog and File step

**Files:**
- Create: `web/src/features/csvImport/StatementConsent.tsx`, `StatementConsent.test.tsx`
- Modify: `web/src/features/csvImport/steps/FileStep.tsx`, `locales/*.json` (all 11: `transactions.import_wizard.statement.*`, the alternative `file.hint_statement`)

**Interfaces:**
- Produces:
  ```ts
  export function StatementConsent(props: { open: boolean; fileName: string; onCancel(): void; onConfirm(): void }): JSX.Element
  // FileStep new props
  accept?: string          // default ".csv,text/csv"
  statements?: boolean     // hint says CSV, PDF, photo or text file
  incomplete?: number|null // rows read when the statement was cut short: shows the notice
  onCancelReading?: () => void // shows a Cancel button beside the reading status
  ```
- Copy (en, keys under `transactions.import_wizard.statement`): `title` "Read this statement with AI?", `body` "Econumo can't read this file directly. It can send it to the AI service set up on this server, which turns it into a list of transactions for you to check. The AI will see the whole file, including amounts, dates, descriptions and any names or account numbers on it. Nothing is saved until you press Import.", `confirm` "Read with AI", `cancel` "Cancel", `incomplete` "This statement was too long to read in full. Only the first {count} transactions were read; import the rest from a shorter file.", `currency_mismatch` "This statement is in {statement}; the account is in {account}. Amounts are imported as they are." `file.hint_statement` "CSV, PDF, a photo of a statement or a text file". The confirm button reads `useOnline` and is disabled offline.
- `StatementConsent` uses the project's `ResponsiveDialog`.

- [ ] **Step 1: Write failing tests:** consent renders the body, Cancel calls `onCancel` only, confirm calls `onConfirm`, confirm disabled offline; FileStep with `accept` sets the input's `accept`, `statements` swaps the hint, `incomplete={40}` shows the notice with 40, `onCancelReading` renders a Cancel while `reading`.
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement**; add the consent's confirm to `OFFLINE_VIA_SHARED` only if the coverage test cannot see `useOnline` directly.
- [ ] **Step 4: Run** `pnpm -C web vitest run src/features/csvImport src/lib/offline-coverage.test.ts` and `go test ./internal/test/i18ntest/` → PASS.
- [ ] **Step 5: Commit** `feat(csv-import): Statement consent and File step`.

### Task 7: wizard flow

**Files:**
- Modify: `web/src/features/csvImport/ImportWizard.tsx`, `steps/AccountStep.tsx` (mismatch note), `steps/PreviewStep.tsx` (incomplete notice)
- Test: `web/src/features/csvImport/ImportWizard.test.tsx`

**Interfaces:**
- Consumes: Tasks 5 and 6.
- Behaviour:
  - `statementsOffered = online && isAiEnabled() && isAiStatementsEnabled() && userAiImportFilesActive(user)`; FileStep gets `accept={statementsOffered ? STATEMENT_ACCEPT : undefined}` and `statements={statementsOffered}`.
  - `handleFile(picked)`: CSV (or not offered) → existing path. Otherwise: size > `MAX_FILE_SIZE` → `too_big`; else hold `pendingStatement: File` and open `StatementConsent`. Cancel → `trackEvent(TRANSACTION_IMPORT_STATEMENT_DECLINED)`, back to empty File step. Confirm → set reading, call `readStatement(file, {signal})` under the existing `readToken`; Cancel while reading aborts and resets.
  - Success → `setLoaded({file: statementToParsed(dto, localized headers), fileName: picked.name, profiles: profileColumns(parsed), statement: info})`, `trackEvent(TRANSACTION_IMPORT_STATEMENT_READ, {kind, complete})`. `LoadedWizardState` gains `statement?: StatementInfo`.
  - `asksAi` is false when `loaded.statement` is set (no `suggest-import-columns`); the starting-answers effect applies `statementAnswers(start, loaded.statement, currencies)`; opens like a CSV (`account` step / phone list), not the export shortcut.
  - Failure → FileStep error from the API code: `statement_unavailable` | `statement_unsupported` | `statement_unreadable` (render via `apiErrorMessage`, which already maps catalogue codes), 429 → its message; stays on File step.
  - AccountStep: when `statement.currency` and the chosen existing account's currency code differ, shows `currency_mismatch`. PreviewStep and FileStep show `incomplete` with the row count when `complete` is false.

- [ ] **Step 1: Write failing tests** in `ImportWizard.test.tsx` (msw handlers for `read-statement`): a PDF with AI on opens consent; Cancel sends no request and fires the declined metric; confirm → rows show on Check with date/amount/description assigned and no `suggest-import-columns` request; `complete:0` shows the notice; `shows unreadable and stays on file` for a 400 `transaction.statement_unreadable`; `ignores a statement answer after cancel` (delayed handler, cancel, then answer arrives → still File step, no rows); with `AI_STATEMENTS_ENABLED` false the input accepts CSV only and a dropped PDF shows `unreadable`; currency `USD` preselects the new account's currency; existing EUR account shows the mismatch note.
- [ ] **Step 2: Run** `pnpm -C web vitest run src/features/csvImport/ImportWizard.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `pnpm -C web vitest run src/features/csvImport src/lib` and `make web-lint` → PASS (`metrics-coverage` sees both keys fired).
- [ ] **Step 5: Commit** `feat(csv-import): Import PDF, photo and text statements`.

### Task 8: AI eval

**Files:**
- Create: `internal/transaction/statement_aieval_test.go` (tag `aieval`), `internal/transaction/testdata/statements/` (fixtures + `expected.json`), `internal/transaction/testdata/statements/generate.mjs`

**Interfaces:** Consumes `Service.ReadStatement` wired to a real `ai.Client` the way `aieval_test.go` builds one from `ECONUMO_AI_DSN`.

- Fixtures, synthetic only (made-up names, IBAN-like strings that are not real): rendered by `generate.mjs` with the pre-installed Playwright Chromium from HTML templates: `text_en.pdf` (page.pdf), `text_ru.pdf`, `scan_en.pdf` (screenshot → image-only PDF via `page.pdf` of an `<img>`), `photo_en.jpg` (screenshot, slight rotation via CSS), `credit_card_en.pdf` (charges shown positive, one foreign purchase), `plain_en.txt`. Each 8-15 rows. `expected.json` per fixture: rows `[date, amount]` and `currency`.
- Scoring per fixture: row-count match, and per expected row a match on date + amount (description ignored, except the credit-card foreign row must contain "USD"); an area passes at `aieval.PassThreshold`.

- [ ] **Step 1: Write** the generator and run it with node from outside the testdata directory; commit fixtures.
- [ ] **Step 2: Write** the eval test.
- [ ] **Step 3: Run** `make ai-eval` if `ECONUMO_AI_DSN` is available locally; otherwise `go vet -tags aieval ./internal/transaction/` and report that the eval was not run.
- [ ] **Step 4: Commit** `test(transaction): Statement reading AI eval`.

### Task 9: docs and rules

**Files:**
- Modify: `CLAUDE.md` (AI integration: statement reading as the explicit exception to the allowlist — whole file, only after per-file consent, only with Import files on, `openrouter://`/`econumo://` only; "Import files switch" bullet names `read-statement`; Transaction import/CSV section mentions statements), `docs/regression-test-plan.md` (items: text PDF, scanned PDF, photo, text file, consent Cancel, AI off/opted out → CSV only, incomplete statement, unreadable file, currency mismatch note; 📱 on photo and consent), `web/src/features/settings/AiDialog.tsx` + locales (Import files description says a statement is sent in full when the user chooses to read it with AI).

- [ ] **Step 1: Edit** the files.
- [ ] **Step 2: Run** `pnpm -C web vitest run src/features/settings` and `go test ./internal/test/i18ntest/` → PASS.
- [ ] **Step 3: Commit** `docs: Statement import rules, regression items, AI settings wording`.

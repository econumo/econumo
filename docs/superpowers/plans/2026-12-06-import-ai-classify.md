# Categories and Payees for File Imports Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** File imports (CSV, Excel, statements) get the owner's import rules and, with AI and Auto-categorize on, AI-chosen categories and payees (optionally new ones) before the preview, so Check shows each row's category and payee before anything is written.

**Architecture:** A new `POST /api/v1/import/classify-rows` in the `imports` feature applies the account owner's every-source rules, then (when allowed) a file-import AI prompt for categories and a file-import payee decision step, and answers per row without writing. The wizard calls it on the way to Check (in chunks), applies skips and results to ONE effective row set used by both Check and upload, and uploads chosen entities as id columns (new `*Id` mapping keys on `import-transaction-list`, revalidated at write) and new names as name columns only when the user allowed creating.

**Tech Stack:** Go (`internal/imports`, `internal/transaction`, `internal/infra/ai`), React 19 + TypeScript (vitest), OpenRouter chat + decisions.

**Spec:** `docs/superpowers/specs/2026-12-06-import-ai-classify-design.md`

Execution notes: tasks run sequentially (several edit `locales/*.json` and the wizard). Go: `/usr/local/go/bin/go`, `GOTOOLCHAIN=go1.27.1`. Write TS/Go with Write/Edit (the Bash tool empties `${...}` in heredocs). Run only the targeted tests named per task; full suites run in CI. Stacked on `feature/xlsx-import`. Revised after a Codex (gpt-6.2-astra) review of the first draft.

## Global Constraints

- `classify-rows` writes nothing. The import writes from id columns (existing entities, revalidated) and name columns (new entities, only with the matching create option).
- AI data per merchant: a **merchant text** only — the chosen payee cell if a payee column is chosen as merchant text, else the description cell — **sanitized** (`merchantText`, Task 1): drop a trailing parenthesized `(CUR 12.50)` / `(12.50 CUR)`, any email address, any run of ≥4 digits, any number with a decimal separator; collapse spaces; ≤100 runes; rows whose merchant text is empty after sanitizing get rules only. Plus `type` per batch, opaque keys, category names(+type), payee names, language. NEVER amounts, dates, ids, timezone, user names/emails, account names, the raw description.
- Rules see the full (unsanitized) description and payee cell locally (they never leave the server).
- Rules: the account owner's rules with `SourceID == nil`, priority order; skip evaluated first (`rs.skip`), then `rs.classify`; `categoryFits` by type; deleted/foreign targets filtered as today.
- AI gate before EVERY outbound provider attempt (each chat call, the schema-less retry, each decision part): nil completer/facts → off; for BOTH caller and owner: not readonly, `ai` on, `ai_suggest_fill` on (use a new `fillStopped(OwnerInfo)` = `Readonly || AIOff || !SuggestFill`, NOT `stopped`). A switch turned off between calls stops further calls; answers already received are kept.
- One account per import (`new` or `existing`), never `column` mode. Deleted account → treated as not found.
- Create options are honoured only when the caller may add to the owner's lists (owner, or admin of a shared account) — enforced on the server too.
- Limits: a request carries ≤500 rows and ≤512 KiB encoded; the wizard sends chunks and merges by row key. AI per request: ≤300 distinct merchant texts (counted by text across types), ≤100 per provider call, `DecideAllParts` with max 100 questions. One request counts once against rate scope `import-classify` (limit 20 per window, IP-exempt); a wizard classification (all chunks) uses one `runId` and only its first chunk counts. Over the limit → rules only, `aiSkipped:"limited"`.
- Total AI time per request ≤75 s (context deadline), handler write deadline 100 s.
- New categories: name 3–64 runes (the category invariant) else dropped; no fixed count cap; prompt follows the user's granularity, naming style, language; none → small broad starter set; one new name per (normalized name, type) reused.
- New payees: `newPayees` and (`wellKnown` and (no candidates OR a confident "none")), as Auto-categorize; payee-only requests still run merchant extraction. Match on with a chosen payee column → unmatched rows get an EMPTY payee (the raw column is never uploaded as names); same after a failure or for capped rows.
- Answer DTO fields declared one per line with their own JSON tags; tag/labels as `{id, name}` only.
- Metric `appTransactionImportClassify` with props `rules` (bool), `ai` (bool), `rulesCount`, `aiCount` bucketed (`0`, `1-9`, `10-49`, `50-199`, `200+`), counted on what Check actually applies.
- Logging: ids, counts, outcome; never row text. Icons: wizard-created accounts and import-created categories get catalogue icons when "Suggest icons" is on (existing paths, pinned by tests, incl. the shared-owner path).
- Repo rules: i18n in all 11 catalogues; regression plan; goldens via `UPDATE_GOLDEN=1`; `make swagger`; comments only for the why.

## Review Focus

- A skip rule matching rows of a re-imported export: left out with "Import anyway", never uploaded unless overridden. → Task 7 `skip rule rows are not uploaded unless imported anyway`.
- Inputs change while a classification is pending: Import disabled until the current request settles; stale answers never applied. → Task 6 `refetches when inputs change`, Task 7 `import waits for the current classification`.
- Provider failure/timeout: rules still applied, Retry offered, import allowed. → Task 4 `TestClassify_AIFailureKeepsRules`, Task 7 `failure keeps rules and offers retry`.
- Owner turned AI off on a shared account, or turns it off mid-request: no further provider call. → Task 4 `TestClassify_OwnerOptedOut`, `TestClassify_SwitchOffBetweenCalls`.
- Memo/amount text in a description: never reaches the provider. → Task 1 `TestMerchantText`, Task 4 `TestClassify_ProviderPayloadSanitized`.

---

### Task 1: rules for file rows (server, no AI)

**Files:**
- Create: `internal/imports/classify.go`, `internal/imports/classify_test.go`, `internal/imports/merchant_text.go` (+ test)
- Modify: `internal/model/imports.go` (DTOs), `internal/imports/rules.go` (extract an every-source rule-set builder)

**Interfaces:**
- Produces:
  ```go
  type ClassifyRowsRequest struct {
      AccountID *string            `json:"accountId"`
      RunID     string             `json:"runId"`   // UUID, same for all chunks of one classification
      Options   ClassifyOptions    `json:"options"`
      Rows      []ClassifyRowInput `json:"rows"`
  }
  type ClassifyOptions struct {
      AICategories  bool `json:"aiCategories"`
      NewCategories bool `json:"newCategories"`
      AIPayees      bool `json:"aiPayees"`
      NewPayees     bool `json:"newPayees"`
  }
  type ClassifyRowInput struct {
      Key   string  `json:"key"`   // the file row index as a string
      Type  string  `json:"type"`  // expense | income
      Text  string  `json:"text"`  // description cell, ≤500 runes
      Payee *string `json:"payee"` // payee cell when chosen as merchant text, ≤200 runes
  }
  type ClassifyEntity struct {
      ID    *string `json:"id"`
      Name  string  `json:"name"`
      By    string  `json:"by"`    // rule | ai
      IsNew bool    `json:"isNew"`
  }
  type ClassifyRef struct {
      ID   string `json:"id"`
      Name string `json:"name"`
  }
  type ClassifyRowResult struct {
      Key        string          `json:"key"`
      Skip       bool            `json:"skip"`
      SkipRuleID *string         `json:"skipRuleId"`
      Category   *ClassifyEntity `json:"category"`
      Payee      *ClassifyEntity `json:"payee"`
      Tag        *ClassifyRef    `json:"tag"`
      Labels     []ClassifyRef   `json:"labels"`
  }
  type ClassifyRowsResult struct {
      Rows      []ClassifyRowResult `json:"rows"`
      AISkipped string              `json:"aiSkipped"` // "" | off | limited | failed
      AICapped  int                 `json:"aiCapped"`
      CanCreate bool                `json:"canCreate"`
  }
  func (r ClassifyRowsRequest) Validate() error // 1–500 rows, runId UUID, unique non-empty keys, type valid, lengths trimmed
  func merchantText(s string) string            // sanitizer per Global Constraints
  func (s *Service) ClassifyRows(ctx context.Context, caller vo.Id, req model.ClassifyRowsRequest) (*model.ClassifyRowsResult, error)
  ```
- Owner: no account → caller (CanCreate true); else the account must exist, not be deleted (`AccountDeleted`), be writable by the caller (reuse the access checks `accountlink.go` uses); owner = account owner; CanCreate = caller is owner or admin of it.
- Rule events: `model.IngestEvent{Description: text, Payee: payee or text, Type}`.

- [ ] **Step 1: Failing tests:** `TestMerchantText` (`"COFFEE ROASTERS NYC (USD 12.50)"`→`"COFFEE ROASTERS NYC"`; `"Rent jane@example.com 1200.00"`→`"Rent"`; `"CARD 4111111111111111 SHELL"`→`"CARD SHELL"`; empty stays empty); `TestClassify_RulesOnly` (category+payee+tag+labels, `by:"rule"`, names+ids); `TestClassify_SkipRuleFirst`; `TestClassify_SourceScopedRuleIgnored`; `TestClassify_RuleCategoryTypeMismatch`; `TestClassify_PayeeFieldRule`; `TestClassify_SharedAccountUsesOwnerRules` (+ `CanCreate` false for a user-role member, true for admin); `TestClassify_DeletedAccount` and `TestClassify_NoWriteAccess` → coded errors; `TestClassifyRowsRequest_Validate`; `TestClassifyRowsResult_JSON` (exact JSON of a populated and an empty row: `category`/`payee` present, tag/labels `{id,name}` only).
- [ ] **Step 2: Run** `go test ./internal/imports/ ./internal/model/ -run 'Classify|MerchantText'` → FAIL.
- [ ] **Step 3: Implement** (AI fields empty; `AISkipped:"off"` until Task 4).
- [ ] **Step 4: Run** → PASS; vet/gofmt.
- [ ] **Step 5: Commit** `feat(imports): Apply import rules to file rows`.

### Task 2: id columns on the CSV import (server)

**Files:**
- Modify: `internal/model/transaction_view.go` (`ImportMapping` gains `CategoryID, PayeeID, TagID, LabelIDs string`), `internal/transaction/api/import.go` (mapping parse), `internal/transaction/import.go`, `internal/transaction/import_parse.go`, Swagger block, apiparity scenario/golden
- Test: `internal/transaction/import_test.go` (or the existing import tests file)

**Interfaces:** mapping keys `categoryId`, `payeeId`, `tagId`, `labelIds` name columns holding ids (labels: comma-joined ids). Per row: an id column value wins over the name column; the id must belong to the import's owner lists (same owner rule the name path uses), not be deleted/archived-for-new-use as the name path allows, and a category id must match the row type — otherwise the field is left empty (the row is NOT failed). Name columns keep today's find-or-create.

- [ ] **Step 1: Failing tests:** two categories named "Food" (expense) — `categoryId` of the second → that id written; a deleted category id → empty, row imported; an income category id on an expense row → empty; a foreign user's payee id → empty; labelIds with two ids → both; a name column still find-or-creates.
- [ ] **Step 2–4:** implement; `go test ./internal/transaction/... ./internal/test/apiparity/`; regenerate goldens + `make swagger`.
- [ ] **Step 5: Commit** `feat(transaction): CSV import accepts id columns for category, payee, tag and labels`.

### Task 3: file-import AI prompt and payee decision (pure parts)

**Files:**
- Create: `prompts/classify_file.md`, `internal/imports/classify_prompt.go`, `internal/imports/classify_prompt_test.go`
- Modify: `prompts/embed.go` (+ `embed_test.go` count/check)

**Interfaces:**
- Produces:
  ```go
  type classifyMerchant struct{ Key, Text string } // Key "m1".. per (merchant text, type)
  func buildClassifyPrompt(merchants []classifyMerchant, income bool, categories []model.ImportNamed, allowNew bool, language string) (system, user string, keys *ai.Keys)
  var classifySchema *ai.Schema // {"type": "expense"|"income", "rows":[{"key","categoryKey":string|null,"newCategory":string|null,"merchants":[string],"wellKnown":bool}]}
  func parseClassifyReply(reply string, keys *ai.Keys, allowNew bool) (answers map[string]classifyAnswer, unknown int, err error) // err on malformed JSON
  type classifyAnswer struct{ CategoryID, NewCategory string; Merchants []string; WellKnown bool }
  func buildFilePayeeDecision(items []filePayeeItem, language string) (ai.DecisionRequest, *ai.Keys) // state carries language only (no timezone)
  ```
- User payload carries exactly `{language, type, categories[{key,name}], rows[{key,text}]}` (type = "expense"|"income" of the batch). Prompt rules as the spec (existing first; new only when none fits and consistent with the list's granularity/style/language; starter set when empty; reuse new names; `merchants` + `wellKnown` as `suggest.md`). ASCII only.

- [ ] **Step 1: Failing tests:** `TestBuildClassifyPrompt_ExactKeys`; `TestBuildClassifyPrompt_TypeStated`; `TestBuildClassifyPrompt_NoNewWhenDisallowed`; `TestParseClassifyReply` (known key → id; unknown counted; `newCategory` dropped when `!allowNew`; name of 2 runes or >64 dropped; malformed → err); `TestBuildFilePayeeDecision_State` (state = `{language}` only; question ids opaque); `TestPromptFiles` count +1.
- [ ] **Step 2–4:** implement; `go test ./internal/imports/ ./prompts/ -run 'ClassifyPrompt|ParseClassify|FilePayeeDecision|PromptFiles'`.
- [ ] **Step 5: Commit** `feat(imports): File-import category prompt and payee decision`.

### Task 4: AI in ClassifyRows

**Files:**
- Modify: `internal/imports/classify.go`, `classify_test.go`, `internal/imports/ports.go` (`RateScopeClassify = "import-classify"`), `internal/server/server.go` (limit 20, IP-exempt)

**Interfaces:**
- Consumes: Tasks 1, 3; `s.completer`, `s.decider`, `s.facts`, `s.limiter`, `exactPayee`, `payeeCandidates`, `newPayeeName`, `ai.DecideAllParts`.
- Behaviour (rows rules left without category / payee; only rows with a non-empty merchant text):
  - Gate per Global Constraints via a `guard(ctx)` called before every provider attempt; the chat call goes through a local wrapper that re-checks before the schema-less retry (call `Complete` with `schema=nil` after a 400 only after `guard` passes; do not rely on the client's internal retry — use a completer method/option that disables it, or set schema nil when the client already dropped schemas).
  - Limiter: Allow+Reserve once per `runId` (the first chunk); later chunks of the same runId are not counted (keep a short-lived in-memory set of seen runIds per user, 10 min).
  - Merchants: key per (merchant text, type); count distinct texts; first 300 texts get AI, the rest count rows into `AICapped`. Batches ≤100 per call, per type.
  - Category answers per (text, type); `categoryFits`; new names per Task 3 rules, only with `NewCategories && CanCreate`.
  - Payee: exact → id; candidates → `buildFilePayeeDecision` via `DecideAllParts(..., 100, guardState)`; new name when `NewPayees && CanCreate && wellKnown && (no candidates || confident none)`; else nil.
  - Total AI context 75 s; any provider error/timeout → keep rules + received answers, `AISkipped:"failed"`, WARN `ai.LogAttrs`.

- [ ] **Step 1: Failing tests:** `TestClassify_AICategories`; `TestClassify_AICategoryTypeMismatch`; `TestClassify_RefundAndPurchaseSameMerchant` (same text, opposite types → separate answers); `TestClassify_NewCategoryOnlyWhenAllowed`; `TestClassify_NewCategoryHiddenWithoutCreateRight`; `TestClassify_NewCategoryReused`; `TestClassify_RulesWinOverAI`; `TestClassify_PayeeExactAndDecision`; `TestClassify_NewPayeeNoCandidates` (empty payee list, well-known → new name); `TestClassify_NewPayeeLowConfidence` → nil; `TestClassify_OwnerOptedOut`, `TestClassify_CallerOptedOut`, `TestClassify_SuggestFillOff` (SuggestRules on, SuggestFill off → no call); `TestClassify_SwitchOffBetweenCalls` (off after the first chat call → no second call, no decision part); `TestClassify_SchemaRetryGuarded`; `TestClassify_RateLimitedOncePerRun` (two chunks same runId → one reservation); `TestClassify_AIFailureKeepsRules`; `TestClassify_MerchantCap`; `TestClassify_ProviderPayloadSanitized` (captured provider payloads never contain `12.50`, an email, the raw description, a timezone); `TestClassify_NoRowTextInLogs`.
- [ ] **Step 2–4:** implement; `go test ./internal/imports/ -run Classify`; vet/gofmt.
- [ ] **Step 5: Commit** `feat(imports): AI categories and payees for file rows`.

### Task 5: endpoint, wiring, docs

**Files:**
- Modify: `internal/imports/api/routes.go` + handler (pattern of `ListExternalAccounts`), Swagger, apiparity scenarios + goldens (`classify-rows` rules only; `err:classify-rows-invalid`; `err:classify-rows-readonly`), `make swagger`; `CLAUDE.md` (AI consumers + allowlist note: file-import merchant text, sanitized; Auto-categorize also covers file imports).

**Interfaces:** `POST /api/v1/import/classify-rows` → `ClassifyRowsResult`. Handler extends its write deadline to 100 s via `http.ResponseController` after decoding; body limit = the shared JSON limit (requests are ≤512 KiB by contract). Readonly → 402. No `PinIdempotency`.

- [ ] **Step 1: Failing tests:** 200 with rules; exact JSON shape; 400 validation; 402 readonly; another user's account → coded error.
- [ ] **Step 2–4:** implement; `go test ./internal/imports/... ./internal/test/apiparity/ ./internal/test/i18ntest/`; goldens + swagger.
- [ ] **Step 5: Commit** `feat(imports): classify-rows endpoint`.

### Task 6: SPA plumbing — API, availability, classification state, effective rows

**Files:**
- Modify: the import API module in `web/src/api/`, `web/src/api/transaction.ts` (`ImportPoster` mapping supports the id keys), `web/src/features/csvImport/prepare.ts` (`WizardAnswers.ai`; `prepareRows` takes an optional classification overlay; `buildUpload` writes id columns + name columns + a synthetic labels separator), `guess.ts` (`initialAnswers`, `exportAnswers` set `ai`), `wizard.ts`, typed test fixtures that build `WizardAnswers`
- Create: `web/src/features/csvImport/classify.ts` (+ test), `web/src/features/csvImport/useClassify.ts` (+ test)

**Interfaces:**
- Produces:
  ```ts
  export async function classifyRows(req: ClassifyRowsRequestDto, opts?: { signal?: AbortSignal }): Promise<ClassifyRowsResultDto> // timeout 110000
  // WizardAnswers.ai: { categories: boolean; newCategories: boolean; payees: boolean; newPayees: boolean } — initial: false, false, true, false
  export function useClassifyOffered(answers: WizardAnswers): { rules: boolean; ai: boolean; create: boolean }
  //   rules: account kind new|existing; ai: online && AI_ENABLED && user known && ai on && ai_suggest_fill on; create: account new, or owned/admin
  export function classifyChunks(file: ParsedFile, answers: WizardAnswers, fixes, offered): ClassifyRowsRequestDto[] // readable rows only; key = String(fileRowIndex); type from the signed amount; options masked by `offered` (create flags false when !create; AI flags false when !ai); ≤500 rows and ≤512 KiB per chunk; [] when no readable row
  export type Classification = { byKey: Map<string, ClassifyRowResultDto>; aiSkipped: string; aiCapped: number; canCreate: boolean }
  export function useClassify(file, answers, fixes): { status: 'idle'|'loading'|'done'|'failed'; data?: Classification; retry(): void }
  //   key = JSON(chunks' rows + options + accountId); one runId per key; chunks fetched sequentially and merged; superseded runs aborted; HTTP failure → 'failed' (rules unknown); aiSkipped 'failed' → status 'done' with data (rules kept) and retry offered
  ```
- Effective rows: `prepareRows(file, answers, fixes, classification)` sets, per file row: `skip` (rule skip, unless a fix `{importAnyway: true}` for that row), category/payee/tag/labels from the classification when the file has no column for the role OR (payee) when `answers.ai.payees` treats the chosen payee column as merchant text — then a missing payee result means EMPTY payee, never the raw cell. `buildUpload` emits id columns (`categoryId`, `payeeId`, `tagId`, `labelIds`) for existing entities and name columns only for `isNew` entities; labels name column uses a separator absent from all names; rule-skipped rows are not uploaded and not counted as failures.

- [ ] **Step 1: Failing tests:** `classifyChunks` (no amounts/dates; keys are file-row indices across a blank/invalid row; options masked; chunking by count and bytes; empty → []); `prepareRows` overlay (skip; importAnyway; payee column replaced with empty when unmatched; a category column in the file untouched); `buildUpload` (id columns; new names only when isNew; label named `Home;Office` stays one label; rule-skipped rows absent; failed-classification with Match on → payee column empty, not raw); `useClassify` (`refetches when inputs change`; aborts superseded; merges chunks; one runId per run; `failed` + retry; `aiSkipped:"failed"` keeps rules); `useClassifyOffered` (column mode → rules false; user pending → ai false; switching to a shared user-role account turns create false).
- [ ] **Step 2–4:** implement; from web/ `pnpm exec vitest run src/features/csvImport/classify.test.ts src/features/csvImport/useClassify.test.ts src/features/csvImport/prepare.test.ts`; `pnpm build`.
- [ ] **Step 5: Commit** `feat(csv-import): Classification plumbing and effective rows`.

### Task 7: wizard UI — steps, Check, copy

**Files:**
- Modify: `steps/DetailStep.tsx`, `steps/PreviewStep.tsx`, `ImportWizard.tsx` (Check and `startImport` both use the effective rows from Task 6; Import disabled while the current classification is `loading`), `web/src/lib/metrics.ts`, `locales/*.json` (11), `web/src/features/settings/AiDialog.tsx` + `suggest_fill_info`, `docs/regression-test-plan.md`
- Test: `steps/DetailStep.test.tsx`, `steps/PreviewStep.test.tsx`, `ImportWizard.test.tsx`

**Behaviour:** as the spec — Category step (no category column, `offered.ai`): *Leave empty* / *Match my categories with AI* + (when `offered.create`) *Create new categories when none fits*. Payee step (`offered.ai`): *Match my payees with AI* (on) + (when `offered.create`) *Create new payees for well-known merchants* (off), with or without a payee column ("The column's text is matched to your payees"). Check: spinner while loading (Import disabled); failure → notice + Retry (import allowed with rules unknown = as today); `aiSkipped` limited/failed notices; `aiCapped` plural notice; summary "N by your rules · M by AI"; AI sparkle / rule mark per row; rule-skipped rows "Skipped by your rule" + "Import anyway". Metric per Global Constraints, fired once per landed result. Offline: options read `useOnline`.

- [ ] **Step 1: Failing tests:** options only when offered; defaults; `import waits for the current classification`; `failure keeps rules and offers retry`; `skip rule rows are not uploaded unless imported anyway` (assert the posted CSV, incl. a multiline record); markers + summary; metric props and buckets (0, 9, 10, 199, 200); AI off → only rules, no options; column-mode → no request; an account change while pending → stale answer ignored.
- [ ] **Step 2–4:** implement; from web/ `pnpm exec vitest run src/features/csvImport src/features/settings`; `pnpm build`; `go test ./internal/test/i18ntest/`.
- [ ] **Step 5: Commit** `feat(csv-import): Categories and payees by rules and AI in the wizard`.

### Task 8: icons pinned, AI eval, regression

**Files:**
- Test: wizard test (real `ensureAccounts` + `newAccountIconSuggester` wiring) — "Suggest icons" on → new account created with the suggested icon, off → placeholder; Go server test — a category created by a CSV import name column gets an icon via `ImportIconReviewer` when on, placeholder when off; the shared-owner path (`created_icons_test.go`) still passes.
- Create: `internal/imports/classify_aieval_test.go` (tag `aieval`, `TestAIEvalClassifyFile`): ~30 synthetic merchants vs (a) broad 6-category list, (b) detailed 40-category list, (c) none; English + Russian; scored at `aieval.PassThreshold` on existing-category picks; with `newCategories` (a) few broad names, (b) detailed names in style, (c) small starter set; payloads asserted sanitized.
- Modify: `docs/regression-test-plan.md`.

- [ ] **Step 1: Write** the icon tests; run `pnpm exec vitest run <the test file>` (from web/) and `go test ./internal/server/ -run 'Icon'` — they should pass on existing code; if one fails, fix the path and report it.
- [ ] **Step 2: Write** the eval; `go vet -tags aieval ./internal/imports/`; if `~/.config/openrouter.key` exists: `ECONUMO_AI_DSN="openrouter://$(tr -d '[:space:]' < ~/.config/openrouter.key)@openrouter.ai?model=openai/gpt-6-luna&decision_model=openai/gpt-6-luna-decisions" go test -tags aieval -run AIEvalClassify ./internal/imports/` (never print the key).
- [ ] **Step 3: Commit** `test: Icons for import-created items, file-import classify eval`.

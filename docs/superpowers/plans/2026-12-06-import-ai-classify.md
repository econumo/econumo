# Categories and Payees for File Imports Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** File imports (CSV, Excel, statements) get the owner's import rules and, with AI and Auto-categorize on, AI-chosen categories and payees (optionally new ones) before the preview, so Check shows each row's category and payee before anything is written.

**Architecture:** A new `POST /api/v1/import/classify-rows` in the `imports` feature applies the account owner's every-source rules, then (when allowed) a new file-import AI prompt for categories and the existing payee decision step, and answers per row without writing. The wizard calls it on the way to Check, turns the answers into synthetic Category/Payee/Tag/Labels columns mapped to those roles, and the existing import find-or-creates by name.

**Tech Stack:** Go (`internal/imports`, `internal/infra/ai`), React 19 + TypeScript (vitest), OpenRouter chat + decisions.

**Spec:** `docs/superpowers/specs/2026-12-06-import-ai-classify-design.md`

Execution notes: tasks run sequentially (several edit `locales/*.json` and the wizard). Go: `/usr/local/go/bin/go`, `GOTOOLCHAIN=go1.27.1`. Write TS/Go with Write/Edit (the Bash tool empties `${...}` in heredocs). Run only the targeted tests named per task; full suites run in CI. This branch is stacked on `feature/xlsx-import`.

## Global Constraints

- Nothing is written by `classify-rows`; the import writes, as today, from names in columns.
- AI data per row: the bank text (`text`, ≤200 chars, and `payee` when a payee column is chosen as merchant text), `type` (expense|income), opaque keys; plus category names+types, payee names, language. NEVER amounts, dates, ids, user names/emails, account names.
- Rules: the account owner's rules with `SourceID == nil`, priority order, existing `ruleSet.classify` semantics (match `description` = text, `external_payee` = payee or text; `categoryFits` by type; skip rules → skip). Rules apply with or without AI.
- AI gate: server AI active (chat for categories, decisions for payee picks among candidates), and for BOTH caller and account owner: `ai` on, not readonly, `ai_suggest_fill` on; re-read before every provider call. Otherwise rules only (`aiSkipped: "off"`).
- One account per import: classification is offered only for a `new` or `existing` account choice, never for `column` mode.
- Limits: ≤2,000 rows per request (more → 400 validation); AI asked about ≤300 distinct merchants (normalized text) per request, ≤100 per provider call; rows beyond get rules only (`aiCapped` count returned). One request counts once against new rate scope `import-classify` (limit 20, IP-exempt); over it → rules only (`aiSkipped: "limited"`).
- New categories only when `newCategories`; no fixed cap; the prompt follows the user's existing granularity, naming style and language; with none, a small broad starter set; one new name reused across rows.
- New payees only when `newPayees` and the merchant is `wellKnown`, as Auto-categorize. A chosen payee column with *Match* on is merchant text: unmatched → empty payee.
- Create options hidden on an account the caller may not add to (not owner/admin of a shared account).
- Answer: `{rows: [{key, skip, skipRuleId?, category: {id?, name, by: "rule"|"ai", isNew}|null, payee: {...}|null, tag: {id, name}|null, labels: [{id, name}]}], aiSkipped: ""|"off"|"limited"|"failed", aiCapped: int}`.
- Metric `appTransactionImportClassify` (props `rules`: bool any rule hit, `ai`: bool any AI fill). Logging: ids, counts, outcome only.
- Icons: wizard-created accounts and import-created categories end with a catalogue icon when "Suggest icons" is on, placeholder when off (existing paths, pinned by tests).
- Repo rules: i18n in all 11 catalogues; regression plan; goldens via `UPDATE_GOLDEN=1`; `make swagger`; comments only for the why.

## Review Focus

- A skip rule matching an Econumo export re-import: rows show "Skipped by your rule" with "Import anyway", never silently dropped. → Task 6 `skip rule rows can be imported anyway`.
- The user changes description/amount/account after Check was shown: answers are refetched, never stale. → Task 5 `refetches when inputs change`.
- Provider failure or timeout: rules still apply, notice + Retry, import not blocked. → Task 3 `TestClassify_AIFailureKeepsRules`, Task 6 `failure shows notice and retry`.
- Owner turned AI off on a shared account: no provider call even if the caller has AI on. → Task 3 `TestClassify_OwnerOptedOut`.
- Income row vs expense category from a rule or AI: never assigned across types. → Task 1 `TestClassify_RuleCategoryTypeMismatch`, Task 3 `TestClassify_AICategoryTypeMismatch`.

---

### Task 1: rules for file rows (server, no AI)

**Files:**
- Create: `internal/imports/classify.go`, `internal/imports/classify_test.go`
- Modify: `internal/model/imports.go` (DTOs)

**Interfaces:**
- Produces:
  ```go
  type ClassifyRowsRequest struct {
      AccountID *string            `json:"accountId"`
      Options   ClassifyOptions    `json:"options"`
      Rows      []ClassifyRowInput `json:"rows"`
  }
  type ClassifyOptions struct{ AICategories, NewCategories, AIPayees, NewPayees bool }
  type ClassifyRowInput struct {
      Key, Type, Text string
      Payee *string
  } // json: key, type ("expense"|"income"), text, payee
  type ClassifyNamed struct{ ID *string `json:"id"`; Name string `json:"name"`; By string `json:"by"`; IsNew bool `json:"isNew"` }
  type ClassifyRowResult struct {
      Key string `json:"key"`; Skip bool `json:"skip"`; SkipRuleID *string `json:"skipRuleId"`
      Category, Payee *ClassifyNamed `json:"category","payee"`
      Tag *ImportNamed `json:"tag"`; Labels []ImportNamed `json:"labels"`
  }
  type ClassifyRowsResult struct{ Rows []ClassifyRowResult `json:"rows"`; AISkipped string `json:"aiSkipped"`; AICapped int `json:"aiCapped"` }
  func (r ClassifyRowsRequest) Validate() error // 1–2000 rows, unique non-empty keys, type in {expense,income}, text trimmed to 200 runes
  // classify.go
  func (s *Service) ClassifyRows(ctx context.Context, caller vo.Id, req model.ClassifyRowsRequest) (*model.ClassifyRowsResult, error)
  ```
- Owner resolution: no `AccountID` → owner = caller; else the account must be writable by the caller (reuse the feature's existing account access port used by account links/rules; not found/no write → the existing not-found/forbidden coded error) and owner = account owner.
- Rules via `newRuleSet(owner rules, sourceID = nil-only)`: build the rule list with only `SourceID == nil` rules (reuse `rulesFor`/`ownedEntities` target filtering so a rule's deleted/foreign targets are dropped); evaluate each row as `model.IngestEvent{Description: text, Payee: payee or text, Type}`; map ids → names from the owner's lists.

- [ ] **Step 1: Failing tests** (fake repos/ports as other imports tests do): `TestClassify_RulesOnly` (category+payee+tag+labels from a contains rule, `by:"rule"`, names resolved); `TestClassify_SkipRule` (skip=true, skipRuleId set); `TestClassify_SourceScopedRuleIgnored` (rule with SourceID set does nothing); `TestClassify_RuleCategoryTypeMismatch` (income row, expense-category rule → category nil, payee still set); `TestClassify_PayeeFieldRule` (external_payee rule matches the payee cell); `TestClassify_SharedAccountUsesOwnerRules`; `TestClassify_NoWriteAccess` → coded error; `TestClassifyRowsRequest_Validate` (0 rows, 2001 rows, dup key, bad type → validation errors; 250-rune text trimmed to 200).
- [ ] **Step 2: Run** `go test ./internal/imports/ ./internal/model/ -run 'Classify'` → FAIL.
- [ ] **Step 3: Implement** (AI fields stay empty; `AISkipped: "off"` until Task 3).
- [ ] **Step 4: Run** the same → PASS; vet/gofmt.
- [ ] **Step 5: Commit** `feat(imports): Apply import rules to file rows`.

### Task 2: file-import category prompt (AI, pure part)

**Files:**
- Create: `prompts/classify_file.md`, `internal/imports/classify_prompt.go`, `internal/imports/classify_prompt_test.go`
- Modify: `prompts/embed.go` (+ `embed_test.go` count/check)

**Interfaces:**
- Produces:
  ```go
  type classifyMerchant struct{ Key, Type, Text string } // Key = opaque "m1".. per normalized merchant text
  func buildClassifyPrompt(merchants []classifyMerchant, income bool, categories []model.ImportNamed, allowNew bool, language string) (system, user string, keys *ai.Keys)
  var classifySchema *ai.Schema // {"rows":[{"key":string,"categoryKey":string|null,"newCategory":string|null,"merchants":[string],"wellKnown":bool}]}
  func parseClassifyReply(reply string, keys *ai.Keys, allowNew bool) (map[string]classifyAnswer, unknown int)
  type classifyAnswer struct{ CategoryID string; NewCategory string; Merchants []string; WellKnown bool }
  ```
- Prompt rules (ASCII): pick an existing category key when one fits; with `allowNew`, `newCategory` only when none fits and a new one matches the existing list's granularity, naming style and language; with no categories, a small broad starter set; reuse the same new name for every merchant it fits; `merchants` = clean merchant names for payee matching (as `suggest.md`); `wellKnown` as `suggest.md`. Category keys are opaque (`c1`…), never ids.
- The user payload carries only `{key, text}` per merchant + category `{key, name}` list + language; a guard test asserts the exact key sets.

- [ ] **Step 1: Failing tests:** `TestBuildClassifyPrompt_Keys` (payload JSON key set exactly `language, categories[key,name], rows[key,text]`; no ids, no amounts); `TestBuildClassifyPrompt_NoNewWhenDisallowed` (system text omits new-category instructions when `allowNew=false`); `TestParseClassifyReply` (known key → id; unknown key counted; `newCategory` dropped when `!allowNew`; trimmed, ≤60 runes; empty → none); `TestPromptFiles` count +1.
- [ ] **Step 2: Run** `go test ./internal/imports/ ./prompts/ -run 'ClassifyPrompt|ParseClassify|PromptFiles'` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(imports): File-import category prompt`.

### Task 3: AI in ClassifyRows (gate, merchants, categories, payees)

**Files:**
- Modify: `internal/imports/classify.go`, `internal/imports/classify_test.go`, `internal/imports/ports.go` (`RateScopeClassify = "import-classify"`), `internal/server/server.go` (limit 20, IP-exempt)

**Interfaces:**
- Consumes: Task 1 `ClassifyRows`, Task 2 prompt; existing `s.completer`, `s.decider`, `s.facts.OwnerFacts`, `s.limiter`, `exactPayee`, `payeeCandidates`, `ai.DecideAllParts`, `newPayeeNames`/well-known logic.
- Behaviour, for rows rules left without category (when `AICategories`) / payee (when `AIPayees`):
  - Gate: `stopped(OwnerFacts(caller))`, `stopped(OwnerFacts(owner))`, `!SuggestFill` for either, no completer → `AISkipped:"off"`; limiter Allow+Reserve once → `"limited"`.
  - Group rows by `NormalizeText(payee or text)`; first 300 groups get keys `m1..`; rows of later groups count into `AICapped`.
  - Category: one chat call per type (expense/income) per ≤100 merchants (`buildClassifyPrompt`), facts re-read before each call; answer → existing id (type must match via `categoryFits`) or new name (`NewCategories` only; same normalized name reused, `isNew:true`, `by:"ai"`).
  - Payee: `exactPayee` on the reply's merchants → id; else candidates → decision step (reuse the existing payee decision builder adapted to merchants instead of links; threshold as today); "none" + `NewPayees` + `wellKnown` → new name (`newPayeeName` rules); otherwise nil.
  - Any provider error → keep rules, `AISkipped:"failed"`, WARN with `ai.LogAttrs`; never an error response.
- Handler-level deadline: none here (Task 4).

- [ ] **Step 1: Failing tests** (fake completer/decider/facts/limiter): `TestClassify_AICategories` (two merchants → existing category ids, `by:"ai"`); `TestClassify_AICategoryTypeMismatch` (AI picks an income category for an expense row → dropped); `TestClassify_NewCategoryOnlyWhenAllowed`; `TestClassify_NewCategoryReused` (two merchants, same new name → one name, both `isNew`); `TestClassify_RulesWinOverAI` (rule-filled field never sent/overwritten); `TestClassify_PayeeExactAndDecision`; `TestClassify_NewPayeeWellKnownOnly`; `TestClassify_OwnerOptedOut` and `TestClassify_CallerOptedOut` → no completer call, `aiSkipped:"off"`; `TestClassify_SuggestFillOff`; `TestClassify_RateLimited`; `TestClassify_AIFailureKeepsRules`; `TestClassify_MerchantCap` (305 distinct merchants → 300 sent, `aiCapped` = rows of the other 5); `TestClassify_NoRowTextInLogs` (captured slog lacks a TEXTMARKER).
- [ ] **Step 2: Run** `go test ./internal/imports/ -run Classify` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS; vet/gofmt.
- [ ] **Step 5: Commit** `feat(imports): AI categories and payees for file rows`.

### Task 4: endpoint, wiring, docs

**Files:**
- Modify: `internal/imports/api/routes.go` + new handler in `internal/imports/api/` (pattern of `ListExternalAccounts`: auth, JSON body, `Validate`, `httpx.OK`), Swagger block; apiparity scenarios + goldens; `make swagger`; `CLAUDE.md` (AI consumers: `classify-rows`; Auto-categorize also covers file imports); `docs/full.env.example` only if a new variable appears (none expected).
- Test: handler tests in `internal/imports/api/` (harness), `internal/server/` seam test if the AI fakes need it.

**Interfaces:** `POST /api/v1/import/classify-rows` → `model.ClassifyRowsResult`. Handler extends its write deadline to 100 s via `http.ResponseController` after decoding (AI calls may take long). Readonly → 402 (middleware). No `PinIdempotency`.

- [ ] **Step 1: Failing tests:** valid request → 200 with rules applied; invalid body → 400 field errors; readonly → 402; another user's account → coded error.
- [ ] **Step 2–4:** implement; apiparity: `classify-rows` (rules only, harness has no AI), `err:classify-rows-invalid`, `err:classify-rows-readonly`; `make swagger`; `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, inspect diff; run `go test ./internal/imports/... ./internal/test/apiparity/ ./internal/test/i18ntest/`.
- [ ] **Step 5: Commit** `feat(imports): classify-rows endpoint`.

### Task 5: SPA plumbing — API, availability, classify state, synthetic columns

**Files:**
- Modify: `web/src/api/imports.ts` (or the file holding import API calls), `web/src/features/csvImport/prepare.ts` (answers), `web/src/features/csvImport/wizard.ts`
- Create: `web/src/features/csvImport/classify.ts`, `classify.test.ts`, `web/src/features/csvImport/useClassify.ts`, `useClassify.test.ts`

**Interfaces:**
- Produces:
  ```ts
  export async function classifyRows(req: ClassifyRowsRequestDto, opts?: { signal?: AbortSignal }): Promise<ClassifyRowsResultDto> // POST, timeout 120000
  // WizardAnswers gains:
  ai: { categories: boolean; newCategories: boolean; payees: boolean; newPayees: boolean } // defaults: categories false (Category step choice), newCategories false, payees true when offered, newPayees false
  export function useClassifyOffered(): { rules: boolean; ai: boolean; create: boolean } // rules: account kind new|existing; ai: online && AI_ENABLED && user known && ai on && ai_suggest_fill on (owner's switches are checked server-side); create: account is new or owned/admin
  export function classifyInput(file: ParsedFile, answers: WizardAnswers, fixes): ClassifyRowsRequestDto // rows from prepareRows' readable rows: key = row index, type from the signed amount, text = description cell, payee = payee cell when a payee column is chosen and answers.ai.payees
  export function withClassification(file: ParsedFile, answers: WizardAnswers, result: ClassifyRowsResultDto, headers: {...}): { file: ParsedFile; answers: WizardAnswers; skipped: Map<number, string> }
  // appends Category/Payee/Tag/Labels columns (only those with any value), maps them to the roles when the file has no column for the role (Payee: also when a payee column is chosen and answers.ai.payees — the synthetic column replaces it), labels joined with the answers' separator; skipped = row index → skip reason
  export function useClassify(state): { status: 'idle'|'loading'|'done'|'failed'; result?: ...; retry(): void } // fetches when Check opens; key = JSON of classifyInput + options + accountId; aborts superseded requests
  ```
- `prepareRows` consumes the synthetic columns unchanged; Check marks come from `result` (by row index → `by`).

- [ ] **Step 1: Failing tests:** `classifyInput` (no amounts/dates in the payload; type from sign; payee only when chosen + ai.payees); `withClassification` (columns appended and mapped; existing category column untouched; payee column replaced only with ai.payees; labels joined; skip map); `useClassify` (`refetches when inputs change`, superseded request aborted, failure → `failed` + retry); `useClassifyOffered` (column mode → rules false; user pending → ai false; shared account not admin → create false).
- [ ] **Step 2–4:** implement; from web/ `pnpm exec vitest run src/features/csvImport/classify.test.ts src/features/csvImport/useClassify.test.ts`; `pnpm build`.
- [ ] **Step 5: Commit** `feat(csv-import): Classification plumbing for file imports`.

### Task 6: wizard UI — steps, Check, copy

**Files:**
- Modify: `web/src/features/csvImport/steps/DetailStep.tsx` (Category/Payee AI options), `steps/PreviewStep.tsx` (spinner, notice + Retry, markers, summary line, skipped rows with "Import anyway"), `ImportWizard.tsx`, `web/src/lib/metrics.ts`, `locales/*.json` (11), `web/src/features/settings/AiDialog.tsx` + `suggest_fill_info` copy ("…and of rows you import from a file"), `docs/regression-test-plan.md`
- Test: `steps/DetailStep.test.tsx`, `steps/PreviewStep.test.tsx`, `ImportWizard.test.tsx`

**Behaviour:**
- Category step with no category column and `offered.ai`: radio *Leave empty* / *Match my categories with AI*; under the latter (when `offered.create`) checkbox *Create new categories when none fits*. Payee step with `offered.ai`: checkboxes *Match my payees with AI* (default on) and (when `offered.create`) *Create new payees for well-known merchants*; shown with or without a payee column, hint when a column is chosen: "The column's text is matched to your payees".
- Check: while `loading` a status line with spinner; `failed` → notice "Couldn't categorize automatically" + Retry; `aiSkipped:"limited"` → "Automatic categories are paused for a while"; `aiCapped>0` → "{count} rows weren't categorized automatically" (plural via `pluralPick`); summary "N categorized by your rules · M by AI"; per-row sparkle (existing AI mark) for `by:"ai"` and a rule mark for `by:"rule"`; skipped rows listed as left out "Skipped by your rule" with an "Import anyway" inline action (adds a fix that ignores the skip for that row).
- Metric `appTransactionImportClassify` fired when a result lands, props `{rules, ai}`.
- Offline: the AI options read `useOnline` (or are listed in the offline coverage with a reason).

- [ ] **Step 1: Failing tests:** options render only when offered; defaults (payees on, creates off); `failure shows notice and retry`; `skip rule rows can be imported anyway`; markers + summary; metric fired once with props; with AI off only rules apply and no options show; column-mode account → no classification request.
- [ ] **Step 2–4:** implement; from web/ `pnpm exec vitest run src/features/csvImport src/features/settings src/lib`; `pnpm build`; `go test ./internal/test/i18ntest/`.
- [ ] **Step 5: Commit** `feat(csv-import): Categories and payees by rules and AI in the wizard`.

### Task 7: icons pinned, AI eval, regression

**Files:**
- Test: `web/src/features/csvImport/upload.test.ts` (or the wizard test): a new account created by the wizard with "Suggest icons" on gets the suggested icon, off → placeholder; Go: a category created by an import (name from a synthetic column) gets an icon through `ImportIconReviewer` when on, placeholder when off (server test with fakes).
- Create: `internal/imports/classify_aieval_test.go` (tag `aieval`, test `TestAIEvalClassifyFile`): ~30 synthetic merchant rows against (a) a broad 6-category list, (b) a detailed 40-category list, (c) no categories; scored: correct existing category per row; with `newCategories` on (a) creates ≤ a few broad names, (b) detailed names in the list's style, (c) a small broad starter set; English and Russian. `aieval.PassThreshold`.
- Modify: `docs/regression-test-plan.md` (items per the spec's list).

- [ ] **Step 1: Write** the icon tests (they should pass against existing code — if one fails, fix the path and say so in the report).
- [ ] **Step 2: Write** the eval; `go vet -tags aieval ./internal/imports/`; if `~/.config/openrouter.key` exists run `ECONUMO_AI_DSN="openrouter://$(tr -d '[:space:]' < ~/.config/openrouter.key)@openrouter.ai?model=openai/gpt-6-luna&decision_model=openai/gpt-6-luna-decisions" go test -tags aieval -run AIEvalClassify ./internal/imports/` (never print the key).
- [ ] **Step 3: Commit** `test: Icons for import-created items, file-import classify eval`.

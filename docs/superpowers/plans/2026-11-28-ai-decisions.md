# AI decisions through OpenRouter — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a second kind of AI call — decisions on OpenRouter's `/api/alpha/decisions` — move savings, icons and the import payee pick onto it, make OpenRouter the only non-deprecated provider, and give billing a `/v1/decisions` pass-through.

**Architecture:** `ECONUMO_AI_DSN` is parsed into a chat URL and a decisions URL. `internal/infra/ai.Client` gains `Decide` next to `Complete`. Features declare their own `Decider` port, wired in `internal/server` only when a decision model is set. Billing's `internal/aiproxy` handler is parameterised by upstream URL and mounted twice.

**Tech Stack:** Go (stdlib net/http, slog), React 19 + TypeScript + vitest, GitHub Actions.

**Spec:** `docs/superpowers/specs/2026-11-28-ai-decisions-design.md`

## Global Constraints

- Follow the repo CLAUDE.md (econumo) and the billing README conventions; no comments restating code.
- Decision model `openai/gpt-6-luna-decisions`; chat model `openai/gpt-6-luna`.
- OpenRouter decisions limits: at most 200 questions per request; at most 255 options per choice; icon requests at most 25 questions; at most 4 parts of one job in flight.
- Thresholds (named constants beside each call): savings 0.5 on `noul`; payee 0.5 on confidence; icons 0.1 on confidence.
- A refusal, a missing answer or an unexpected type = not answered. No fallback to an LLM prompt anywhere.
- AI never fails a request; failures log WARN with ids and `ai.LogAttrs(err)` only. Never log a DSN, key, request or reply body.
- Data allowlist unchanged (spec "Data allowlist"); payee option keys are opaque (`p1`), icon option keys are icon names.
- Running evals: `K=$(cat ~/.config/econumo/openrouter.key)` then `ECONUMO_AI_DSN="openrouter://$K@openrouter.ai"`; never echo `$K`, pipe test output through `sed "s/$K/<key>/g"`. Go: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`.
- Local tests: only the packages you touched plus `go vet ./...` and `gofmt -l .`; full suites run in CI.
- Branch `feature/ai-decisions` (econumo); billing work on its own branch `feature/ai-decisions` in a billing worktree.

## Review Focus

1. A batch of more than 25 icon items (a large onboarding import): every item still gets an answer from some part; one failed part loses only its own items — pinned in Task 2 (`TestDecideAll_SplitsAndKeepsPartialAnswers`) and Task 6.
2. A reply missing a question id, or carrying `{"type":"refusal"}`, or an unknown type: that item is skipped, the rest apply — pinned in Tasks 5, 6, 7.
3. A DSN with `decision_model` but no `model` (decisions only): savings and icons run, rule suggestions and match text stay off, the SPA hides only the chat features — pinned in Tasks 1, 4, 8.
4. `openai://` / `anthropic://` deployments keep chat working after upgrade and log the deprecation once — pinned in Task 1.
5. Billing with BYOK: `cost` 0 plus `upstream_inference_cost` records the sum, and a non-BYOK reply records `cost` alone — pinned in Task 10.

---

### Task 1: Parse the new DSN shapes

**Files:**
- Modify: `internal/config/config.go` (parseAIDSN, parseAIDSNJSON, ParseAIDSN, Load, Config AI fields)
- Test: `internal/config/config_test.go`
- Modify: `docs/full.env.example`, `.env.example` (only if it shows the DSN)

**Interfaces:**
- Produces:
  - `const AIDialectOpenRouter = "openrouter"` (beside the existing dialect constants).
  - `type AIDSN struct { Dialect, ChatURL, DecisionsURL, APIKey, Model, DecisionModel string; JSONSchema bool }`
  - `func ParseAIDSN(dsn string) (AIDSN, error)` (replaces the 6-return version; empty DSN = zero value, nil).
  - `Config` fields: `AIDialect, AIChatURL, AIDecisionsURL, AIAPIKey, AIModel, AIDecisionModel string; AIJSON, AIEnabled, AIDecisionsEnabled bool`. `AIEndpoint` is removed. `AIEnabled = AIModel != ""`, `AIDecisionsEnabled = AIDecisionModel != ""`.

- [ ] **Step 1: Write the failing table test `TestParseAIDSN`** (replace the existing one) with these cases (`want` fields shown; unlisted = zero):

| dsn | want |
|---|---|
| `openrouter://k@openrouter.ai?model=openai/gpt-6-luna&decision_model=openai/gpt-6-luna-decisions` | Dialect openrouter, ChatURL `https://openrouter.ai/api/v1/chat/completions`, DecisionsURL `https://openrouter.ai/api/alpha/decisions`, APIKey k, Model, DecisionModel, JSONSchema true |
| `openrouter://k@localhost:9999?decision_model=d` | ChatURL `http://localhost:9999/api/v1/chat/completions`, DecisionsURL `http://localhost:9999/api/alpha/decisions`, Model "", JSONSchema true |
| `openrouter://k@proxy.test/custom?model=m` | ChatURL `https://proxy.test/custom/v1/chat/completions`, DecisionsURL `https://proxy.test/custom/alpha/decisions` |
| `openrouter://k@openrouter.ai?model=m&json=0` | JSONSchema false |
| `econumo://billing.econumo.com?model=m&decision_model=d` | Dialect econumo, ChatURL `https://billing.econumo.com/v1/chat/completions`, DecisionsURL `https://billing.econumo.com/v1/decisions`, APIKey "", JSONSchema true |
| `openai://k@api.openai.com?model=m` | ChatURL `https://api.openai.com/v1/chat/completions`, DecisionsURL "", JSONSchema false |
| `openai://localhost:11434?model=llama3.1` | ChatURL `http://localhost:11434/v1/chat/completions` |
| `anthropic://k@api.anthropic.com?model=m` | ChatURL `https://api.anthropic.com/v1/messages` |
| `openai://k@api.openai.com?model=m&decision_model=d` | error containing `decision_model needs openrouter:// or econumo://` |
| `anthropic://k@api.anthropic.com?decision_model=d` | same error |
| `openrouter://k@openrouter.ai` | error containing `model or decision_model` |
| `openrouter://openrouter.ai?model=m` | error containing `API key` |
| `econumo://k@billing.test?model=m` | the existing "carries no key" error |

Keep the existing cases for bad URLs, unknown schemes (message now lists `openrouter://, econumo://, openai://, anthropic://`), missing host, `json=` invalid, and `insecure=true`.

- [ ] **Step 2: Write `TestLoad_DeprecatedAIScheme`**: with `ECONUMO_AI_DSN=openai://k@api.openai.com?model=m` (and separately `anthropic://…`), `Load` succeeds and a captured slog default handler holds exactly one WARN with message `ai dsn scheme is deprecated` and attr `scheme` = the scheme; the record holds no `k`. With `openrouter://…` no such record. Add `TestLoad_AIFlags`: decisions-only DSN → `AIEnabled` false, `AIDecisionsEnabled` true.

- [ ] **Step 3: Run** `go test ./internal/config/ -run 'TestParseAIDSN|TestLoad_DeprecatedAIScheme|TestLoad_AIFlags'` — expect FAIL.

- [ ] **Step 4: Implement.** `openrouter://` requires a key; the path in the DSN replaces the `/api` root (`/api` + `/v1/chat/completions` and `/alpha/decisions`). `json` defaults true for openrouter and econumo, false otherwise. `Load` logs the deprecation with `slog.Warn`. The econumo admin-token check keeps using `AIDialect`.

- [ ] **Step 5: Run the tests again** — expect PASS. Then `go build ./...` — it fails in `internal/server/server.go` and `internal/test/aieval` (compile-only consumers); fix them minimally (server builds `ai.Config` from the new fields per Task 2's Interfaces; aieval calls the new `ParseAIDSN`, its full rework is Task 4). Task 2 lands the `ai.Config` change — do Tasks 1 and 2 back to back and commit them together if the build needs it.

- [ ] **Step 6: Docs.** `docs/full.env.example`: `openrouter://` example first (chat + decision model), `econumo://` second, `openai://`/`anthropic://` marked `# deprecated: no decisions; use openrouter://`. Document `decision_model` and `json` default.

- [ ] **Step 7: Commit** `feat(ai): openrouter:// and decision_model in ECONUMO_AI_DSN; deprecate openai:// and anthropic://`.

### Task 2: `ai.Client.Decide` and the split helper

**Files:**
- Modify: `internal/infra/ai/client.go` (Config: `Endpoint` → `ChatURL`, add `DecisionsURL`, `DecisionModel`)
- Create: `internal/infra/ai/decide.go`
- Test: `internal/infra/ai/decide_test.go`, update `client_test.go` for `ChatURL`
- Modify: `internal/server/server.go` (build `ai.Config` from Task 1's fields)

**Interfaces:**
- Consumes: Task 1 `Config.AIChatURL`, `AIDecisionsURL`, `AIDecisionModel`.
- Produces:
  - `ai.Config{Dialect, ChatURL, DecisionsURL, APIKey, Model, DecisionModel string; JSONSchema bool; Sign func(string) (string, error)}` — `Complete` posts to `ChatURL` exactly (no path appended).
  - `type Question struct { Type string; Instructions string; Criteria map[string]string }` (`Type` is `QuestionNoul = "noul"` or `QuestionChoice = "choice"`); JSON `{"type","instructions","criteria"}` (criteria omitted when nil).
  - `type DecisionRequest struct { State any; Questions map[string]Question }`
  - `type Answer struct { Type string; Noul float64; Choice string; Confidence float64 }` (JSON `type`, `noul`, `choice`, `confidence`); `func (a Answer) Refused() bool` (Type == "refusal").
  - `func (c *Client) Decide(ctx context.Context, userID string, req DecisionRequest) (map[string]Answer, error)` — one request.
  - `type Decider interface { Decide(ctx context.Context, userID string, req DecisionRequest) (map[string]Answer, error) }`
  - `const MaxDecisionQuestions = 200`
  - `func DecideAll(ctx context.Context, d Decider, userID string, req DecisionRequest, perRequest int) (map[string]Answer, error)` — splits questions (sorted by id, chunks of `perRequest`, capped at `MaxDecisionQuestions`), runs at most 4 parts concurrently with the same `State`, merges answers; returns the answers it got plus `errors.Join` of the failed parts (nil when all succeeded).

- [ ] **Step 1: Write failing tests** against an `httptest.Server`:
  - `TestDecide_SendsOpenRouterShape`: body is `{"model":"<DecisionModel>","state":{...},"questions":{"a1":{"type":"noul","instructions":"…","criteria":{"true":"x","false":"y"}}}}`; header `Authorization: Bearer key`; `Content-Type: application/json`; posted to `DecisionsURL`.
  - `TestDecide_ParsesAnswers`: reply `{"answers":{"a1":{"type":"noul","noul":0.11},"c1":{"type":"choice","choice":"card","probabilities":{"card":1},"confidence":0.91},"c2":{"type":"refusal"}},"usage":{}}` → `a1.Noul==0.11`, `c1.Choice=="card"`, `c1.Confidence==0.91`, `c2.Refused()`.
  - `TestDecide_SignsPerUser`: with `Sign`, the bearer is `Sign(userID)`.
  - `TestDecide_HTTPErrorHidesBody`: 400 with a body containing a secret → `*HTTPError{StatusCode:400}` whose `Error()` lacks the body.
  - `TestDecide_MalformedReply`: `{"answers":5}` → `ErrMalformedResponse`.
  - `TestDecide_NotConfigured`: empty `DecisionsURL` or `DecisionModel` → an error, no request made.
  - `TestDecideAll_SplitsAndKeepsPartialAnswers`: 60 questions, `perRequest` 25 → 3 calls of 25/25/10 with identical State; make the 2nd call fail → result holds the 35 answers of parts 1 and 3 and a non-nil error.
  - `TestDecideAll_CapsAt200`: `perRequest` 500 with 450 questions → parts of 200/200/50.
  - `TestDecideAll_AtMostFourInFlight`: a fake Decider counting concurrent calls never sees more than 4.
- [ ] **Step 2: Run** `go test ./internal/infra/ai/` — expect FAIL.
- [ ] **Step 3: Implement** in `decide.go`; reuse `TransportError`/`HTTPError`/`ResponseError` and `maxResponseBytes`; a decisions-only `http.Client` with a 30 s timeout. `HTTPError.Dialect` for decisions is `"decisions"`.
- [ ] **Step 4: Run** the ai package tests and `go build ./...` — expect PASS.
- [ ] **Step 5: Commit** `feat(ai): Decide on OpenRouter decisions, split helper`.

### Task 3: Icon catalogue 255 with descriptions

**Files:**
- Modify: `icons/icons.json` (remove `change_history`, `all_inclusive`, `extension`, `fingerprint`, `assistant_navigation`, `functions`, `blur_on`, `gesture`, `not_listed_location`, `my_location`, `near_me`)
- Already present: `icons/descriptions.json` (name → description, 255 entries; committed)
- Modify: `icons/embed.go`; Test: `icons/embed_test.go` (create if absent)
- Modify: `docs/regression-test-plan.md` (icon picker item: the 11 are gone from the picker; an account/category already using one still shows it)

**Interfaces:**
- Produces: `icons.Names []string` (255), `icons.Descriptions map[string]string`.

- [ ] **Step 1: Write failing tests**: `TestCatalogueFitsOneChoice` (`len(Names) <= 255`), `TestEveryIconHasADescription` (keys of `Descriptions` equal the set of `Names`, every value non-empty), `TestIconNamesAreValidOptionKeys` (each name matches `^[A-Za-z0-9_-]{1,64}$`).
- [ ] **Step 2: Run** `go test ./icons/` — FAIL (266 names).
- [ ] **Step 3: Trim `icons.json`, embed `descriptions.json`** (panic on malformed, like `Names`).
- [ ] **Step 4: Run** `go test ./icons/ ./internal/onboarding/ && (cd web && pnpm vitest run src/lib)` — PASS (the SPA picker reads the same list).
- [ ] **Step 5: Commit** `feat(icons): 255-icon catalogue with descriptions`.

### Task 4: Eval harness on OpenRouter, weekly run

**Files:**
- Modify: `internal/test/aieval/aieval.go`
- Modify: `.github/workflows/ai-evals.yml`

**Interfaces:**
- Consumes: Task 1 `config.ParseAIDSN`, Task 2 `ai.Client`, `ai.DecisionRequest`, `ai.Answer`.
- Produces:
  - `const EvalQuery = "model=openai/gpt-6-luna&decision_model=openai/gpt-6-luna-decisions"`
  - `(*Completer).Decide(ctx, userID string, req ai.DecisionRequest) (map[string]ai.Answer, error)` — retried once like `Complete`; counts calls.
  - `Provider(t)` skips econumo:// (unchanged) and also skips `Decide` users when the DSN has no decision model (`(*Completer).RequireDecisions(t)` calls `t.Skip`).

- [ ] **Step 1: Implement** (no unit test: this is test support under the `aieval` tag); `go vet -tags aieval ./internal/test/aieval/`.
- [ ] **Step 2: Workflow**: add `schedule: - cron: "17 6 * * 1"` (weekly, Monday) running on `main`; header comment example becomes `openrouter://<api-key>@openrouter.ai`.
- [ ] **Step 3: Run the current suite** on Luna to confirm the harness: `go test -tags aieval -count=1 ./internal/onboarding/ ./internal/imports/ ./internal/transaction/ -run TestAIEval` with the Global Constraints DSN — every area passes (baseline measured 2026-11-28).
- [ ] **Step 4: Commit** `test(aieval): OpenRouter defaults, Decide, weekly schedule`.

### Task 5: Savings detection as a decision

**Files:**
- Modify: `internal/onboarding/{ports.go,service.go,classify.go,prompts.go}`, `prompts/savings.md`, `prompts/embed.go`
- Modify: `internal/server/server.go` (`Options.OnboardingDecider apponboarding.Decider`; wire the ai client when `cfg.AIDecisionsEnabled`)
- Test: `internal/onboarding/classify_test.go` (or the existing savings test file), the prompt-key guard test, `internal/onboarding/aieval_test.go` (`TestAIEval_Savings`), `internal/server/onboarding_steps_test.go` (fake decider)

**Interfaces:**
- Consumes: Task 2 `ai.Decider`, `ai.DecideAll`, `ai.QuestionNoul`.
- Produces: `onboarding.Decider` (same method set as `ai.Decider`); `Service` gains `decider Decider` with a setter matching how `completer` is set today; `const savingsThreshold = 0.5`; `func buildSavingsDecision(facts promptFacts) ai.DecisionRequest` (state = `facts` with keys `timezone`, `language`, `accounts[{key,name,currency}]`; one `noul` per account key, instructions from the `prompts.Savings` template with `{{key}}`, `{{name}}`, `{{currency}}` filled, criteria `{"true":"a savings account","false":"an everyday account"}`).

- [ ] **Step 1: Failing tests**:
  - `TestBuildSavingsDecision_Keys`: state JSON has exactly `timezone`, `language`, `accounts`; each account exactly `key`, `name`, `currency`; one question per account, type `noul`; no question text holds an account id.
  - `TestClassify_MarksAccountsAtThreshold`: answers `a1` 0.5, `a2` 0.49, `a3` refusal, `a4` missing → only `a1` is marked.
  - `TestClassify_NoDeciderNoCall`: nil decider → nothing marked, no error.
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement**; delete the savings chat prompt, `savingsSchema`, `parseReply`. Savings now gates on `decider`, not `completer`. Rewrite `prompts/savings.md` as the per-account question (keep its definition of savings vs everyday).
- [ ] **Step 4: Server tests**: give `onboarding_steps_test.go` a recording decider and move the savings assertions onto it.
- [ ] **Step 5: Run** `go test ./internal/onboarding/ ./internal/server/ ./prompts/` — PASS. Then `TestAIEval_Savings` on Luna: both languages ≥ 90% (spike: 32/32).
- [ ] **Step 6: Commit** `feat(onboarding): savings detection as an AI decision`.

### Task 6: Icons as decisions

**Files:**
- Modify: `internal/onboarding/{suggest_icon.go,review.go,prompts.go}`, `prompts/{suggest_icon.md,category_icons.md,account_icons.md,icon_rules.md}`, `prompts/embed.go`
- Test: the onboarding icon tests, the prompt-key guard tests, `TestAIEval_CategoryIcons`, `TestAIEval_AccountIcons`, `internal/server/onboarding_steps_test.go`

**Interfaces:**
- Consumes: Task 2 `ai.DecideAll`, `ai.QuestionChoice`; Task 3 `icons.Descriptions`; Task 5 `Service.decider`.
- Produces: `const iconThreshold = 0.1`, `const iconQuestionsPerRequest = 25`; `func buildIconDecision(facts promptFacts, items []iconItem, kind string) ai.DecisionRequest` (state: `timezone`, `language`, `items[{key,name,type|currency}]`; one `choice` per item, criteria = `icons.Descriptions`).

- [ ] **Step 1: Failing tests**:
  - `TestBuildIconDecision_UsesCatalogue`: every question's criteria equals `icons.Descriptions` (255 keys); state keys exact; no ids.
  - `TestReviewIcons_SplitsAt25`: 60 categories → the fake decider gets 3 requests (25/25/10) and all 60 answers apply.
  - `TestReviewIcons_SkipsLowAndRefused`: confidence 0.09 → no icon; 0.1 → icon; refusal or a name outside the catalogue → no icon.
  - `TestSuggestIcon_OneQuestion`: the single-item suggestion sends one question and returns `""` below threshold.
  - Existing guarantees stay: an icon the user picked is never repainted (conditional update untouched).
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement**; delete the icon chat prompts' schemas and parsers; icon calls gate on `decider`.
- [ ] **Step 4: Run** `go test ./internal/onboarding/ ./internal/server/ ./prompts/` — PASS; then both icon eval tests on Luna ≥ 90% per language (spike with descriptions: 32/33 and 15–16/16).
- [ ] **Step 5: Commit** `feat(onboarding): icon suggestions as AI decisions`.

### Task 7: Import payee pick as a decision (conditional)

**Files:**
- Modify: `internal/imports/{ports.go,service.go,suggest_job.go,suggest.go,prompts.go}`, `prompts/payee.md`
- Modify: `internal/server/server.go` (`Options.ImportsDecider appimports.Decider`)
- Test: imports suggestion tests, prompt-key guard, `TestAIEval_Suggestions` (the `suggest-payee` areas), `internal/server/import_suggestions_test.go`

**Interfaces:**
- Consumes: Task 2 `ai.DecideAll`, `ai.QuestionChoice`.
- Produces: `imports.Decider`; `const payeeThreshold = 0.5`; `func buildPayeeDecision(rows []suggestRow, replies map[string]suggestReplyRow, candidates map[string][]model.ImportNamed, language, timezone string) (ai.DecisionRequest, *ai.Keys)` (one `choice` per row key; criteria = `p<n>` → payee name for that row's candidates, plus `"none": "none of these is the same merchant"`; question instructions carry the row's payee text and step-1 merchants).

- [ ] **Step 1: Failing tests**:
  - `TestBuildPayeeDecision_Keys`: criteria keys are only `p<n>` and `none`; no ids; state keys exact.
  - `TestPayeeDecision_Meaning`: candidate at 0.5 → assigned; candidate at 0.49 → nothing assigned and the row is NOT marked "none"; `none` at 0.5 → treated as none; refusal/missing → nothing.
  - `TestPayeeStep_NeedsBothPorts`: nil decider → step 2 skipped, step 1 results still apply.
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement**; delete `payeeSchema`, `buildPayeePrompt`, `parsePayeeReply`.
- [ ] **Step 4: Run** `go test ./internal/imports/ ./internal/server/` — PASS; then `TestAIEval_Suggestions` on Luna. If `suggest-payee` is < 90% in either language after tuning instructions and threshold, revert this task's commits, keep step 2 on chat, and add a line to the spec's Measurements with the numbers.
- [ ] **Step 5: Commit** `feat(imports): payee pick as an AI decision`.

### Task 8: Feature flags in the SPA

**Files:**
- Modify: `internal/web/router/router.go` (`AI_DECISIONS_ENABLED: deps.Cfg.AIDecisionsEnabled`), its test/golden if one covers `/econumo-config.js`
- Modify: `web/src/lib/config.ts` (+ `config.test.ts`), `web/public/econumo-config.js`
- Modify: `web/src/features/iconSuggestion/{inline.ts,useIconSuggestion.ts}`, `web/src/features/onboarding/finishImport.ts`, `web/src/features/settings/ProfilePage.tsx` (+ tests)

**Interfaces:**
- Produces: `isAiDecisionsEnabled(): boolean` in `web/src/lib/config.ts` (`window.econumoConfig?.AI_DECISIONS_ENABLED === true`).

- [ ] **Step 1: Failing tests**: `config.test.ts` for `isAiDecisionsEnabled`; icon suggestion does not fire with `AI_ENABLED` true and `AI_DECISIONS_ENABLED` false, and fires with only `AI_DECISIONS_ENABLED`; finishImport's review trigger follows `AI_DECISIONS_ENABLED`; ProfilePage shows the AI opt-out when either flag is true and hides it when both are false; Go test that the config document carries `AI_DECISIONS_ENABLED`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib/config.test.ts src/features/iconSuggestion src/features/onboarding src/features/settings` and `go test ./internal/web/router/` — FAIL.
- [ ] **Step 3: Implement.** Rule prompt match text and suggestion refresh keep `isAiEnabled()`.
- [ ] **Step 4: Run** the same commands plus `pnpm tsc --noEmit` (or the repo's typecheck script) and `make web-lint` — PASS.
- [ ] **Step 5: Commit** `feat(web): AI_DECISIONS_ENABLED gates icon and onboarding AI`.

### Task 9: Docs

**Files:** `CLAUDE.md` (AI integration: two kinds of call, no fallback, OpenRouter limits; Configuration: schemes, `decision_model`, deprecations), `docs/regression-test-plan.md` (icon suggestion, onboarding savings/icons, import payee items need `decision_model`), spec Measurements (the descriptions result: Jev 33/33 + 16/16, Luna 32/33 + 15–16/16, Luna single icon 275 ms, Jev 190 ms; descriptions add ~65% input tokens).

- [ ] **Step 1: Edit, keep CLAUDE.md compact (rules, not detail).**
- [ ] **Step 2: Run** `make go-lint` — PASS.
- [ ] **Step 3: Commit** `docs: AI decisions in CLAUDE.md and the regression plan`.

### Task 10: Billing `/v1/decisions` and BYOK cost (billing repo)

**Files (repo `/home/dmitry/dev/econumo/billing`, worktree on `feature/ai-decisions` from `origin/main`):**
- Modify: `internal/config/config.go` (derive `AIDecisionsEndpoint` for `openrouter` only: the chat prefix's last segment `v1` → `alpha`, e.g. `https://openrouter.ai/api/alpha`), `internal/aiproxy/proxy.go`, `internal/web/router/router.go`, the server wiring that builds `AIProxy`, `README.md` "AI proxy"
- Test: `internal/aiproxy/proxy_test.go`, `internal/config/config_test.go`, `internal/web/router/router_test.go`

**Interfaces:**
- Produces: `aiproxy.Options.UpstreamURL string` (full URL; replaces `Endpoint` + the hard-coded `/chat/completions`); router `Deps.AIDecisions http.Handler` mounted at `POST /v1/decisions`; when nil the route answers 404 `{"error":{"message":"Decisions are not available","type":"not_found_error"}}`.

- [ ] **Step 1: Failing tests**:
  - `TestDecisions_ForwardsBodyUnchanged`: body bytes reach the upstream `/api/alpha/decisions` unchanged with the provider key; status, content type and body are relayed.
  - `TestUsage_DecisionReply`: `{"id":"gen-dec-1","model":"openai/gpt-6-luna-decisions-20261006","usage":{"input_tokens":285,"output_tokens":0,"cost":0.000014994}}` → row InputTokens 285, OutputTokens 0, CostUSD `0.000014994`, GenerationID `gen-dec-1`.
  - `TestUsage_BYOKAddsUpstreamCost`: `"cost":0,"is_byok":true,"cost_details":{"upstream_inference_cost":0.0000285}` → CostUSD `0.0000285`; with `cost` 0.000001 → `0.0000295` (exact decimal sum, `math/big.Rat`, no float noise).
  - `TestUsage_ChatStillReadsPromptTokens`: an existing chat reply still records `prompt_tokens`/`completion_tokens`.
  - `TestRouter_DecisionsNotAvailable`: nil handler → 404 with the exact body above.
  - Config: `openrouter://k@openrouter.ai` → decisions endpoint `https://openrouter.ai/api/alpha`; `anthropic://…` → empty.
- [ ] **Step 2: Run** `go test ./internal/aiproxy/ ./internal/config/ ./internal/web/router/` — FAIL.
- [ ] **Step 3: Implement**; mount the decisions proxy only when the decisions endpoint is set.
- [ ] **Step 4: Run** the same — PASS; `go vet ./... && gofmt -l .` clean.
- [ ] **Step 5: README**: the route, that it needs `AI_DSN=openrouter://…`, the BYOK cost rule.
- [ ] **Step 6: Commit, push, open a draft PR in the billing repo** (`feat(aiproxy): /v1/decisions pass-through and BYOK cost`), body mentions @dmtrkzntsv and links econumo PR #520.

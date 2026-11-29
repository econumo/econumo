# AI decisions: a second kind of AI call, through OpenRouter

Status: design, 2026-11-28. Touches econumo and billing.

## Why

Some of Econumo's AI calls write nothing: they pick one item from a list we
supply, or answer yes/no. They go through a chat LLM today, which takes 2–4 s
per call. A decision model answers exactly this kind of question with typed
answers (a probability, one of the supplied options, or a score), per-option
probabilities and a confidence. Measured on our own eval cases (see
Measurements), OpenAI's `gpt-6-luna-decisions` is as accurate as the chat
model and 3–5× faster than even Luna as a chat model (one icon: 0.36 s vs
1.7 s; gpt-5-mini today: 3.7 s).

OpenRouter serves decision models through one format
(`POST /api/alpha/decisions`), including `openai/gpt-6-luna-decisions` and
`typesafe/jev-1.14`, reports `usage.cost` on every reply, and works with
Dmitry's own OpenAI key (BYOK). So Econumo standardises on OpenRouter for all
AI:

- **Completion** (existing `Complete`): writes text. OpenAI-compatible chat
  completions, OpenRouter's `/api/v1/chat/completions`.
- **Decision** (new `Decide`): picks from a list or answers yes/no.
  OpenRouter's `/api/alpha/decisions`.

References: <https://openrouter.ai/docs/guides/features/decisions>,
<https://openrouter.ai/openai/gpt-6-luna-decisions>.

## Goals

- Econumo talks to OpenRouter only, directly (`openrouter://`) or through
  billing (`econumo://`, a pass-through proxy for OpenRouter).
- One setting, `ECONUMO_AI_DSN`, configures both kinds of call.
- Billing's gateway serves `/v1/decisions` next to `/v1/chat/completions` and
  records usage and cost per user.
- Savings detection, the payee pick for imported rows, and the three icon
  calls become decisions, on `openai/gpt-6-luna-decisions`.
- The chat model becomes `openai/gpt-6-luna` (passes every eval, about twice
  as fast as gpt-5-mini).
- `openai://` and `anthropic://` are deprecated.

## Non-goals

- OpenAI's own `/v1/decisions` format (different shape; OpenRouter reaches
  the same model).
- Moving text-writing calls off the LLM: rule suggestions step 1
  (`suggest.md`), `suggest-match-text` (`match_text.md`), the CSV column
  guess (`transaction/suggest_columns.go`).
- Images, `score` and `box` questions, prompt caching, provider routing
  options.
- Removing the deprecated schemes (a later release).

## Anti-goals

- **No fallback.** A decision call never falls back to an LLM prompt. When no
  decision model is configured, those calls do not run. One prompt path per
  feature, one set of evals.
- AI still never fails a request: a decision failure changes nothing and logs
  a WARN with ids and `err_type` only.
- Decisions do not widen the AI data allowlist.

## Constraints from the API (verified in the spike)

- Path `POST https://openrouter.ai/api/alpha/decisions`, Bearer key. Alpha:
  "the shape may change". Guarded by the scheduled evals (below).
- Request: `model`, `state` (string, object or array: we send an object),
  `questions` (an object keyed by our question ids). Question types used:
  `noul` (`instructions`, optional `criteria: {"true": …, "false": …}`) and
  `choice` (`instructions`, `criteria: {"<option key>": "<description>"}`).
  Option keys: 1–64 chars of `A-Z a-z 0-9 _ -`.
- Response: `id`, `model`, `provider`, `answers` keyed by question id —
  `{"type":"noul","noul":0.11}`, `{"type":"choice","choice":"card","probabilities":{…},"confidence":0.91}`,
  or `{"type":"refusal"}` — and `usage` with `input_tokens`, `output_tokens`,
  `cost`, `is_byok`, `cost_details.upstream_inference_cost`.
- Limits for `openai/gpt-6-luna-decisions`: at most **200 questions** per
  request, at most **255 options** per choice (256 is refused). Nesting depth
  64.
- A refusal, a missing answer or an unexpected type means "not answered",
  never a verdict.

## Design: econumo

### Configuration

```
ECONUMO_AI_DSN=openrouter://<key>@openrouter.ai?model=openai/gpt-6-luna&decision_model=openai/gpt-6-luna-decisions
ECONUMO_AI_DSN=econumo://billing.econumo.com?model=openai/gpt-6-luna&decision_model=openai/gpt-6-luna-decisions
```

- New scheme `openrouter://<key>@host`: chat at
  `https://host/api/v1/chat/completions`, decisions at
  `https://host/api/alpha/decisions`. A path in the DSN overrides the `/api`
  root (loopback hosts and `?insecure=true` use plain http, as today).
- `econumo://host` (unchanged meaning, now documented as the OpenRouter
  proxy): chat at `https://host/v1/chat/completions`, decisions at
  `https://host/v1/decisions`, each call signed per user (`Config.Sign`).
- `model` and `decision_model` are each optional; at least one is required
  (today `model` is required). `model` alone = completions only;
  `decision_model` alone = decisions only.
- `decision_model` is allowed on `openrouter://` and `econumo://` only; on
  `openai://` or `anthropic://` it fails at boot.
- `json` (reply schemas) defaults to **on** for `openrouter://` and
  `econumo://` (`json=0` turns it off), off for the deprecated schemes as
  today. My call: the measured models support schemas, and the default is
  what self-hosters will copy.
- **Deprecated: `openai://` and `anthropic://`** (Dmitry, 2026-11-28). They
  keep working for completions in this release, never for decisions. At boot
  either logs one WARN (`ai dsn scheme is deprecated`, field `scheme`, never
  the DSN). `docs/full.env.example`, `.env.example` (if it shows the DSN),
  CLAUDE.md and the release notes mark them deprecated, with `openrouter://`
  as the replacement. A local model (Ollama) has no supported path after
  removal; release notes say so.
- Config fields: `AIEnabled` keeps meaning "completions configured"; add
  `AIChatURL`, `AIDecisionsURL` (full URLs, replacing the single endpoint for
  the new schemes), `AIDecisionModel`, `AIDecisionsEnabled`.
- Today's `parseAIDSN` ignores unknown query parameters, so production can
  set `decision_model` before this ships.

### Client (`internal/infra/ai`)

- `Complete` (unchanged behaviour) posts to the configured chat URL.
  `openrouter://` reuses the OpenAI-compatible chat code path.
- New `Decide(ctx, userID string, req DecisionRequest) (map[string]Answer, error)`
  posts `{model, state, questions}` to the decisions URL, Bearer key or
  per-user signed token exactly as `Complete`. `DecisionRequest` carries the
  `state` object (allowlisted facts, marshalled JSON) and the questions;
  `Answer` carries type, `Noul` probability, `Choice`, `Confidence`,
  `Refused`. Answers are matched by question id.
- Requests are split by a helper and the answer maps merged; a failed part
  loses only its own answers. Limits (my call, from the spike): at most 200
  questions per request, and at most **25 icon questions** per request, since
  each carries all 255 options with descriptions (about 15–20 KB and 2k
  tokens a question: 25 ≈ 500 KB, 55k tokens, about 1 s). Parts of one job
  run at most 4 at a time. This keeps every request under billing's 1 MiB
  body cap and every reply (255 probabilities × 25 answers ≈ 200 KB) under
  the client's 1 MiB reply cap, so neither cap changes. A large onboarding
  import with hundreds of categories just makes more parts.
- Errors reuse `HTTPError` (status only), `TransportError`, `ResponseError`;
  bodies are never logged. Decisions get a 30 s HTTP timeout (my call;
  completions keep 90 s).

Features declare a small `Decider` port in their own package, wired in
`internal/server/server.go` only when `AIDecisionsEnabled`; nil means the
feature's decision calls are off. The `ai` user option (re-read right before
each call), the access-level check and the per-user rate-limit scopes apply
unchanged.

### The calls that move

Each deletes its LLM prompt builder, schema and reply parser. The Markdown in
`prompts/` is rewritten as decision instructions.

| Call | Decision |
|---|---|
| Savings detection (`onboarding/classify.go`, `prompts/savings.md`) | `state`: timezone, language, accounts (key, name, currency). One `noul` per account (`a1`…): "is account a1 ("<name>", <currency>) a savings account?" plus the definition from `savings.md`, criteria true/false. Savings when `noul` ≥ 0.5. |
| Payee pick for imported rows (step 2 of `imports/suggest_job.go`, `prompts/payee.md`) | One `choice` per row: the row's candidates (already capped by `maxPayeeCandidates`) as option keys `p1…` with the payee name as description, plus `none`. Picked when the choice is a candidate and confidence ≥ threshold. |
| Icons: `onboarding/suggest_icon.go`, the category and account passes of `onboarding/review.go` (`suggest_icon.md`, `category_icons.md`, `account_icons.md`, `icon_rules.md`) | One `choice` per item, the 255 catalogue names as option keys, each with a short human description (not just the name: the spike showed Jev choosing `chair` for Salary from bare names). No `none` key (255 is the cap): an answer below the threshold means "no icon". |

Thresholds are named constants next to each call, tuned with the evals. Start
values from the spike: savings 0.5, payee 0.5, icons **0.1** (confidence
spreads across near-synonym icons; 5 of 6 Luna answers under 0.5 were right).

Payee answer meaning (my call, the conservative side): only a `none` answer
at or above the threshold means "none of the candidates is this merchant". A
candidate below the threshold, a refusal or a failed request means "no
answer": nothing is assigned and nothing downstream treats it as "none" (on
PR #501's branch that keeps `NoNewPayee=true`, so no duplicate payee is
created next to an existing one). The payee step depends on step 1's
merchants, so it runs only when both completions and decisions are
configured.

The payee decision is not measured yet. It lands as its own commit after
savings and icons (my call); if its eval area cannot reach the pass
threshold, step 2 stays on the chat model in this release (not a fallback:
the call simply does not move yet) and the spec is updated.

PR #501 (AI auto-assign of category and payee) reworks `suggest_job.go`;
whichever lands second rebases onto the other.

Option keys: payees use opaque keys (`p1`) — names are not unique and keys
keep ids out of the request. Icons use the icon names (unique, valid keys).

### Icon catalogue: 266 → 255

Remove from `icons/icons.json`: `change_history`, `fingerprint`,
`assistant_navigation`, `functions`, `not_listed_location`, `my_location`,
`near_me`, `navigation`, `time_to_leave`, `mode_edit`, `sports_kabaddi`
(`all_inclusive`, `extension`, `blur_on` and `gesture` stay: the avatar pool
uses them)
(`imagesearch_roller` stays: an eval fixture expects it for "Home
improvement"). The catalogue is also the SPA's picker list
(`web/src/lib/icons.ts` → `IconPicker`), so the 11 leave the picker too —
intended (Dmitry: "removing some questionable icons"); the regression plan
gets an icon-picker item. Stored icons are never rewritten; a removed name
keeps rendering where it is used. The avatar list (`internal/user/avatar.go`,
`web/src/lib/avatars.ts`) is separate and unchanged. A test guards
`len(icons) <= 255`. The icon descriptions live next to the catalogue (shape
is the builder's call) and every catalogue name must have one (test).

### Frontend

`/econumo-config.js` gains `AI_DECISIONS_ENABLED` next to `AI_ENABLED`
(`internal/web/router`, `web/src/lib/config.ts`, the
`web/public/econumo-config.js` fallback):

- Icon suggestion (`features/iconSuggestion/inline.ts`,
  `useIconSuggestion.ts`) and the onboarding finish-import review
  (`features/onboarding/finishImport.ts`): `AI_DECISIONS_ENABLED`.
- Rule prompt match text (`RulePromptDialog.tsx`), import suggestion refresh
  (`suggestionRefresh.ts`): `AI_ENABLED`, as today.
- The Profile AI opt-out shows when either flag is on.

No new user action, so no new analytics event.

### Data allowlist

Decisions carry the same allowlisted data: account names and currency codes,
payee names, the bank's payee text and the merchant names step 1 returned,
category names and types, language, timezone, opaque keys. Never amounts,
dates, descriptions, ids, user names or emails. Each decision request builder
gets a guard test on the exact key set of its `state` and that questions
carry only names and keys.

### Evals

- `ECONUMO_AI_EVAL_DSN` becomes `openrouter://<key>@openrouter.ai` (Dmitry
  updates the secret). `aieval.EvalQuery` becomes
  `model=openai/gpt-6-luna&decision_model=openai/gpt-6-luna-decisions`.
- The decision areas (savings, category icons, account icons, payee) drive
  the production decision builders and thresholds, English and Russian,
  `aieval.PassThreshold` (0.90) unchanged. The completion areas stay as they
  are, now on Luna.
- `ai-evals.yml` gains a weekly `schedule` run on `main`, the guard for the
  alpha endpoint changing shape. The header comment's example DSN changes to
  `openrouter://`.
- Every area must pass before merge; fix instructions or thresholds, never
  the pass threshold.

### Docs

- `docs/regression-test-plan.md`: icon, savings and payee items note they
  need `decision_model`.
- CLAUDE.md "AI integration": the two kinds of call, the no-fallback rule;
  "Configuration": the schemes, `decision_model`, the deprecations.

## Design: billing

- `AI_DSN` is unchanged (`openrouter://<key>@openrouter.ai`).
- New route `POST /v1/decisions`, the same handler as `/v1/chat/completions`
  (`internal/aiproxy`) parameterised by upstream URL: verify the
  econumo-ai:v1 token, read at most 1 MiB, require a JSON object, forward the
  body byte for byte to `https://openrouter.ai/api/alpha/decisions` (derived
  from the DSN host; `/api/v1` → `/api/alpha`), relay status, content type
  and body unchanged.
- Enabled only when the provider is `openrouter`; otherwise the route answers
  404 in OpenAI's error shape (`{"error":{"message":"Decisions are not available","type":"not_found_error"}}`).
- Usage: the decision reply has `usage.input_tokens` / `output_tokens`
  (chat: `prompt_tokens` / `completion_tokens`); the reader accepts both.
  Cost: `usage.cost`, plus `usage.cost_details.upstream_inference_cost` when
  `is_byok` is true (with BYOK `cost` is only OpenRouter's fee). The same
  rule fixes chat rows, which read `cost` alone today. `generation_id` is the
  reply's `id`. No schema change; `model` tells decision rows apart.
- Prompts and answers are never stored or logged.
- README "AI proxy" documents the route and the BYOK cost rule.
- Billing's own `anthropic://` scheme is out of scope.

## Rollout

Production follows `edge` (every push to `main` deploys):

1. Now, settings only: production `ECONUMO_AI_DSN` model →
   `openai/gpt-6-luna` (keep `json=1`). Measured win on its own.
2. Ship billing's `/v1/decisions` and the BYOK cost rule.
3. Add `&decision_model=openai/gpt-6-luna-decisions` to production's
   `ECONUMO_AI_DSN` (ignored by today's code).
4. Merge econumo.

Release notes: `openai://` and `anthropic://` are deprecated in favour of
`openrouter://`; icon, savings and payee suggestions need a decision model,
so a deployment on a deprecated scheme or a local model loses them.

## Measurements (spike, 2026-11-28, via OpenRouter `/api/alpha/decisions`)

Our eval fixtures as decision questions, one batched request per area and
language as production would send them, 3 runs each (latency from a homelab
client, so network included):

| Area (cases) | Luna decisions acc | Luna median | Jev 1.14 acc | Jev median |
|---|---|---|---|---|
| savings en / ru (32) | 32, 32 | 461 / 712 ms | 32, 32 | 243 / 245 ms |
| category icons en / ru (33) | 32, 32 | 998 / 1110 ms | 30, 30 | 904 / 843 ms |
| account icons en / ru (16) | 15, 16 | 681 / 747 ms | 16, 16 | 570 / 568 ms |

- Single icon (the call a user waits on while typing a name), 16 calls:
  Luna median 358 ms (p90 458, max 1127); Jev 238 ms (p90 258, max 278).
  The same call through chat today: `openai/gpt-5-mini` 3.7 s median,
  `openai/gpt-6-luna` chat 1.7 s.
- Chat baseline accuracy (current prompts, `openai/gpt-5-mini`): savings
  32/32 both languages, category icons 33/33 en, 31/33 ru.
- Cost per batched category-icon request (33 questions × 255 choices): Luna
  about $0.007 (≈70k input tokens), Jev about $0.005 (≈127k tokens).
- Limits through OpenRouter: Luna accepts at most **200 questions** per
  request (not OpenAI's 400) and 255 choices (256 is refused). Split
  requests at 200.
- Confidence spreads across near-synonym icons (`coffee` / `local_cafe`):
  in one Luna category run, 5 of 6 answers under 0.5 confidence were
  correct (Haircut→spa 0.05, Salary→payments 0.22). A 0.5 icon threshold
  would drop good answers; around 0.1 drops the one wrong pick. Jev showed a
  repeatable miss, Salary→`chair` (0.17–0.22); icon descriptions better than
  the bare name would likely help.
- BYOK: with an OpenAI key attached on OpenRouter, Luna replies carry
  `usage.cost: 0` and `is_byok: true`, and the real price in
  `usage.cost_details.upstream_inference_cost`. Billing must record
  `cost + upstream_inference_cost` when `is_byok` is true (also true for chat
  today, which reads `cost` only).
- **Luna as a chat model on today's prompts** (`openai/gpt-6-luna`, json=1,
  via OpenRouter, full `make ai-eval`): every area passes. Savings 32/32 both
  languages, category icons 33/33 both, account icons 16/16 both, import
  match 25/25 en and 23/23 ru, import category 30/30 both, import payee 30/30
  both, match text 15/16 both (PAYPAL *STEAMGAMES→STEAM, СБЕР ПЕРЕВОД→СБЕР).
  Median latency per call: savings 2.5 s, category icons 3.5 s, account
  icons 3.5 s, import suggestions 6.1 s, import payees 1.4 s, match text
  2.1 s; one icon 1.7 s (gpt-5-mini: 3.7 s).
- Decisions against Luna chat on the same work: savings 0.5–0.7 s vs 2.5 s,
  category icons 1.0–1.1 s vs 3.5 s, account icons 0.7 s vs 3.5 s, one icon
  0.36 s vs 1.7 s — 3–5× faster, with one more miss per icon area.
- Payee as decisions (`suggest-payee-decision` area, three runs): en 12/12,
  ru 12/12 (explicit none: en 3/3, ru 2/3); Suggestions payee 30/30 both
  languages.
- Icon descriptions (`icons/descriptions.json`): Jev category icons 30/33 ->
  33/33; Luna answers under 0.5 confidence 6-7 -> 0-1 per run; one icon
  275 ms on Luna, 190 ms on Jev (median). Luna decisions, spike prompts
  (2026-11-28): 32/33 category and 15-16/16 account icons. Production prompts
  with descriptions (Task 6 eval): Luna 33/33 and 16/16 in both languages;
  Jev with descriptions 33/33 category and 16/16 account icons.
  Descriptions add about 65% input tokens.
- Not measured: Jev cold start.

## Approaches considered

1. **OpenRouter everywhere, billing a pass-through proxy (chosen).** One
   provider and one key; decisions and chat both report cost; any decision
   model (Luna, Jev, others) is a model-id change; BYOK keeps OpenAI's
   inference behind Luna. Cost: the decisions path is alpha, guarded by
   scheduled evals; Luna decisions have no EU in-region routing on
   OpenRouter; self-hosters need an OpenRouter account.
2. **OpenAI's formats end to end (`/chat/completions` + OpenAI's
   `/v1/decisions`), billing on an `openai://` key.** GA API, OpenAI's data
   controls, self-hosters with an OpenAI key work directly. Dropped: OpenAI
   reports no per-call cost, so `cost_usd` would be empty for every call, and
   it rules out other decision models.
3. **Billing translates OpenAI's format to Jev.** Fastest model, but billing
   would own a two-way translation. Dropped once OpenRouter turned out to
   serve both Luna and Jev in one format.
4. **Keep the LLM prompts as a fallback when no decision model is set.**
   Rejected: no fallback, one path per feature.

A second DSN variable for decisions was also rejected: one setting.

Luna over Jev: as accurate as chat on our cases and ahead of Jev on category
icons (32/33 vs 30/33), runs on Dmitry's OpenAI key. Jev is faster (one icon
0.24 s vs 0.36 s) and stays one model-id change away.

## Left to the builder

- Exact Go types of `DecisionRequest` / `Answer` and the split-at-200 helper.
- Wording of the rewritten instructions and the icon descriptions, within
  the allowlist.
- Final threshold values, from the evals.
- How the imports service receives both ports.

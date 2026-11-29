# AI decisions: a second kind of AI call (OpenAI Decisions API)

Status: design, approved approach 2026-11-28. Touches econumo and billing.

## Why

Some of Econumo's AI calls are not writing anything: they pick one item from a
list we supply, or answer yes/no. They go through a chat LLM today, which takes
about 1–2 s per call and costs output tokens. OpenAI's Decisions API
(`POST /v1/decisions`, model `gpt-6-luna`, generally available) answers exactly
this kind of question: typed answers (a probability, one of the supplied
choices, or a score), with per-choice probabilities and a confidence. In
independent tests it answers in about 250–400 ms median, 4–10× faster than an
LLM, bills input tokens only ($0.10 per million), and supports zero data
retention and EU processing.

So Econumo gets two kinds of AI call:

- **Completion** (existing `Complete`): writes text. Stays on the chat LLM.
- **Decision** (new `Decide`): picks from a list or answers yes/no. Moves to the
  Decisions API.

Reference: <https://developers.openai.com/api/docs/guides/decisions>,
<https://developers.openai.com/api/reference/resources/decisions/methods/create>.

## Goals

- Econumo speaks OpenAI's formats only: `/chat/completions` (today) and
  `/decisions` (new). It never learns another provider's decision format.
- One setting, `ECONUMO_AI_DSN`, configures both kinds.
- Billing's `econumo://` gateway serves `/v1/decisions` next to
  `/v1/chat/completions` and records usage per user, as it does for chat.
- Savings detection, the payee pick for imported rows, and the three icon
  calls become decisions.

## Non-goals

- Jev (TypeSafe / OpenRouter) or any other decision provider. Considered and
  dropped: its wire format differs and billing would have to translate.
- Moving text-writing calls (rule suggestions' match text and merchants,
  `suggest-match-text`) off the LLM.
- Prompt caching, images, conversation history, `score` questions: unused.

## Anti-goals

- **No fallback.** A decision call never falls back to the old LLM prompt.
  When no decision model is configured, those calls do not run at all. There
  is one prompt path per feature and one set of evals. A self-hoster on
  Anthropic or a local model keeps the text-writing features and loses the
  decision ones (release-note item).
- AI still never fails a request (unchanged rule). A decision failure changes
  nothing and logs a WARN with ids and `err_type` only.
- No data leaves beyond the AI data allowlist. Decisions do not widen it.

## Constraints from the API

- `choice`: 2–255 choices, values unique strings. `predicate`: probability
  0–1. At most 400 questions per request. Answers come back in question order,
  each with the question's `name`; a `refusal` affects only its question.
- Input: a string or messages (`developer` / `user`), user parts may be
  `input_text` or `input_json` (≤ 256 KiB).
- The guide recommends a fallback choice ("none") for uncovered inputs and
  thresholds on probability / confidence tuned with labelled examples.

## Design: econumo

### Configuration

`ECONUMO_AI_DSN` gains one query parameter, `decision_model`:

```
ECONUMO_AI_DSN=openai://<key>@api.openai.com?model=gpt-5-mini&decision_model=gpt-6-luna
ECONUMO_AI_DSN=econumo://billing.econumo.com?model=gpt-5-mini&decision_model=gpt-6-luna
```

- `model` and `decision_model` are each optional; at least one is required
  (today `model` is required). `model` alone = completions only (today's
  behaviour); `decision_model` alone = decisions only.
- `decision_model` is allowed on `openai://` and `econumo://` only.
  `anthropic://…&decision_model=…` fails at boot (Anthropic has no Decisions
  API).
- `anthropic://` is **deprecated** (Dmitry, 2026-11-28): Anthropic has no
  Decisions API, so a deployment on it can never run the decision features.
  It keeps working for completions in this release. At boot, an
  `anthropic://` DSN logs one WARN (`ai dsn scheme is deprecated`, field
  `scheme=anthropic`, never the DSN), and `docs/full.env.example`,
  CLAUDE.md and the release notes mark it deprecated with the reason and the
  replacement (`openai://` with `decision_model`, or `econumo://`). Removal is
  a later release, not part of this work.
- Config fields: keep `AIEnabled` meaning "completions configured" (`model`
  set) and add `AIDecisionModel string` + `AIDecisionsEnabled bool`. The
  endpoint and key are shared.
- `parseAIDSN` today ignores unknown query parameters, so production can set
  `decision_model` before this ships (see Rollout).
- Document in `docs/full.env.example` (and the AI line of `.env.example` if it
  shows the DSN), with a note that the decision features need an endpoint
  implementing OpenAI's `/decisions`.

### Client (`internal/infra/ai`)

Add `func (c *Client) Decide(ctx, userID string, req DecisionRequest) ([]Answer, error)`:

- `POST {endpoint}/decisions` with `Authorization: Bearer` — the static key,
  or for `econumo://` the per-user signed token (`Config.Sign`), exactly as
  `Complete` does.
- Request body: `model` (`decision_model`), `input` (a `developer` message
  with the system instructions, a `user` message whose content is one
  `input_json` part with the allowlisted facts), `questions`.
- Question types used: `predicate` and `choice` only. Each question carries
  `name` (an opaque key, `a1`, `p1`, …) and `instructions`; `choice` carries
  `choices: [{value, description}]`.
- Answer type: name, type, probability (predicate), choice + confidence
  (choice), refused bool. Answers are matched by `name`, not position.
- Errors reuse the existing types (`HTTPError` with the status only,
  `TransportError`, `ResponseError`); a body is never logged. HTTP client
  timeout 30 s for decisions (my call; completions keep 90 s).
- A request with more than 400 questions is split by the caller's helper into
  several requests (only reachable with an unusually large onboarding import).

Features declare a small `Decider` port in their own package (like
`Completer`), wired in `internal/server/server.go` only when
`AIDecisionsEnabled`; a nil `Decider` means the feature's decision calls are
off, the same way a nil completer works today. The `ai` user option
(re-read right before each call), access level checks and per-user rate-limit
scopes apply unchanged.

### The calls that move

All three below delete their LLM prompt, schema and reply parser; the system
prompt Markdown in `prompts/` is rewritten as the decision instructions.

| Call | Today | Decision |
|---|---|---|
| Savings detection (`onboarding/classify.go`, `prompts/savings.md`) | one prompt, reply lists savings keys | one `predicate` per account: "is this a savings account?"; the account name and currency in the question's instructions. Selected when probability ≥ threshold. |
| Payee pick for imported rows (step 2 of `imports/suggest_job.go`, `prompts/payee.md`) | one prompt over rows with their candidate payees | one `choice` per row: the row's candidates (already capped by `maxPayeeCandidates`) as values `p1…` with the payee name as description, plus value `none`. Picked when not `none` and confidence ≥ threshold. |
| Icons: `onboarding/suggest_icon.go`, the category and account icon passes of `onboarding/review.go` (`prompts/suggest_icon.md`, `category_icons.md`, `account_icons.md`, `icon_rules.md`) | prompt with the catalogue list, reply names icons | one `choice` per item, the 255 catalogue names as values. No `none` value (255 is the cap): an answer below the confidence threshold means "no icon". |

Thresholds start at 0.5 and are tuned with the evals; they live next to each
call as named constants.

Choice values: payees use opaque keys (`p1`) with the name as description —
names are not unique, and keys keep ids out of the prompt. Icons use the icon
names themselves (unique, meaningful, and the guide recommends meaningful
values).

Unchanged and still on the LLM: rule suggestions step 1 (`suggest.md`: match
text, merchants, category) and `suggest-match-text` (`match_text.md`). The
payee step depends on step 1's merchants, so it runs only when both
completions and decisions are configured.

Payee answer meaning (my call, the conservative side): only a `none` answer
at or above the threshold means "none of the candidates is this merchant". A
real candidate below the threshold, a `refusal`, or a failed request means
"no answer": nothing is assigned and nothing downstream treats it as "none"
(on #501's branch that keeps `NoNewPayee=true`, so no duplicate payee is
created next to an existing one).

Note: PR #501 (AI auto-assign of category and payee) reworks
`suggest_job.go`; whichever lands second rebases onto the other. The payee
decision applies to whatever payee pick exists on `main` then.

### Icon catalogue: 266 → 255

Remove 11 icons from `icons/icons.json`:

`change_history`, `all_inclusive`, `extension`, `fingerprint`,
`assistant_navigation`, `functions`, `blur_on`, `gesture`,
`not_listed_location`, `my_location`, `near_me`

(`imagesearch_roller` stays: an eval fixture expects it for "Home
improvement".) Stored icons are never rewritten: an account or category that
already uses a removed name keeps rendering it (the icon font draws any name);
the name just leaves the picker and the AI's choices. The avatar list
(`internal/user/avatar.go`, `web/src/lib/avatars.ts`) is separate and keeps
its icons. A test guards `len(icons) <= 255`.

### Frontend

`/econumo-config.js` gains `AI_DECISIONS_ENABLED` next to `AI_ENABLED`
(`internal/web/router`, `web/src/lib/config.ts`, the
`web/public/econumo-config.js` fallback). Each SPA trigger checks the flag of
the calls it leads to:

- Icon suggestion (`features/iconSuggestion/inline.ts`,
  `useIconSuggestion.ts`): `AI_DECISIONS_ENABLED`.
- Onboarding finish-import review (`features/onboarding/finishImport.ts`,
  savings + icons): `AI_DECISIONS_ENABLED`.
- Rule prompt match text (`RulePromptDialog.tsx`) and import suggestion
  refresh (`suggestionRefresh.ts`): `AI_ENABLED`, as today.
- The Profile AI opt-out shows when either flag is on (a decisions-only DSN
  still sends data).

No new user action, so no new analytics event. No UI change beyond features
showing or not, by configuration.

### Data allowlist

Decisions carry the same allowlisted data: account names and currency codes,
payee names, the bank's payee text and the merchant names step 1 returned,
category names and types, language, timezone, opaque keys. Never amounts,
dates, descriptions, ids, user names or emails. Each decision request builder
gets the same kind of guard test the prompt builders have: the exact key set
of the `input_json` part, and that questions carry only names and keys.

### Evals

- The decision areas (savings, category icons, account icons, and a payee
  area if `TestAIEval_Suggestions` doesn't already score payees separately)
  drive the production decision builders against the real Decisions API, in
  English and Russian, threshold `aieval.PassThreshold` (0.90) unchanged.
- The completion areas move from Anthropic to OpenAI (my call, follows the
  deprecation and production's switch): `aieval.EvalQuery` becomes an OpenAI
  chat model, and the `ECONUMO_AI_EVAL_DSN` secret an `openai://` DSN.
- They read a second variable, `ECONUMO_AI_EVAL_DECISION_DSN`
  (`openai://<key>@api.openai.com`, default query
  `decision_model=gpt-6-luna`), and skip when it is unset; the completion
  areas keep `ECONUMO_AI_DSN`. `.github/workflows/ai-evals.yml` passes a new
  secret of that name.
- Before merge, the decision areas must pass. If one does not, tune the
  instructions or the threshold, never the pass threshold.

### Docs

- `docs/regression-test-plan.md`: AI items for icons, savings and payee note
  they need `decision_model`.
- CLAUDE.md "AI integration": the two kinds of call and the no-fallback rule;
  "Configuration": `decision_model`.

## Design: billing

### Configuration

`AI_DSN` accepts a third scheme:

```
AI_DSN=openai://<openai-key>@api.openai.com      # -> https://api.openai.com/v1
```

`openrouter://` and `anthropic://` stay supported for chat.

### `POST /v1/decisions`

- Same handler as `/v1/chat/completions` (`internal/aiproxy`), parameterised
  by upstream path: verify the econumo-ai:v1 token, read at most 1 MiB, require
  a JSON object, forward the body byte for byte to `{endpoint}/decisions`
  with the provider key, relay status, content type and body unchanged.
- Enabled only when the provider is `openai`. Otherwise the route answers 404
  in OpenAI's error shape, `{"error":{"message":"Decisions are not available","type":"not_found_error"}}`,
  and econumo logs it as any AI failure.
- Usage: the decision reply reports `usage.input_tokens` /
  `usage.output_tokens` (chat: `prompt_tokens` / `completion_tokens`). The
  usage reader accepts both. OpenAI reports no per-call cost, so `cost_usd`
  is NULL (as for Anthropic). The reply has no `id`; `generation_id` takes
  the `x-request-id` response header when present (my call). No schema
  change: `model` (`gpt-6-luna`) tells decision rows apart.
- Prompts and answers are never stored or logged (unchanged).
- README "AI proxy" section documents the route and the `openai://` scheme.

## Rollout

Production follows `edge` (every push to `main` deploys), so order matters:

1. Billing: ship `openai://` + `/v1/decisions` with `AI_DSN` still on
   OpenRouter.
2. Flip both env values together (my call; billing stays a byte-for-byte
   pass-through, no model-name mapping): billing `AI_DSN=openai://…`, and
   econumo `ECONUMO_AI_DSN=econumo://billing.econumo.com?model=gpt-5-mini&decision_model=gpt-6-luna`
   (the chat model name loses OpenRouter's `openai/` prefix). Chat calls
   made in the minute between the two fail, which is harmless: AI never fails
   a request. Today's econumo code ignores `decision_model`, so this is safe
   before step 3.
3. Merge econumo.

Release notes: `anthropic://` is deprecated. Self-hosters with an Anthropic
or local-model DSN lose icon, savings and payee suggestions; to keep them, use
OpenAI with `decision_model=gpt-6-luna`.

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
- Not measured yet: the payee area as decisions, Jev cold start.

## Approaches considered

1. **OpenAI's format end to end, billing passes through (chosen).** Econumo
   speaks `/chat/completions` and `/decisions`; billing forwards both to
   OpenAI. Least code, one format to test, self-hosters on OpenAI reach the
   real API directly.
2. **Billing translates OpenAI's format to Jev.** Faster model (≈160–270 ms
   median vs 240–420 ms) and cheaper, but billing would own a two-way
   translation (`input`→`state`, question list→map, `predicate`→`noul`,
   choices→`criteria`, answers back) and Jev's data handling (region,
   retention) is less clear. Dropped in favour of OpenAI only.
3. **Keep the LLM prompts as a fallback when no decision model is set.** Every
   moved feature keeps two paths and two eval sets. Rejected: no fallback;
   self-hosters need an OpenAI-compatible decisions endpoint.

A second DSN variable for decisions was also rejected: one setting.

## Left to the builder

- Exact Go types of `DecisionRequest` / `Answer` and the split-at-400 helper.
- Wording of the rewritten instructions, within the allowlist.
- Final threshold values, from the evals.
- Whether the payee step lives behind a separate `Decider` field or the
  imports service gets both ports.

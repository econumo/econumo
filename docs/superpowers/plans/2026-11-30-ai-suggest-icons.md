# AI icon assignment: implementation plan

Spec: `docs/superpowers/specs/2026-11-30-ai-suggest-icons-design.md` (binding). Branch
`feature/ai-suggest-icons`, stacked on `feature/ai-import-suggestion-settings`.

## Shape

- **Option** `ai_suggest_icons` (absent = on), written by `update-ai-suggestions` with a third
  required field `suggestIcons`.
- **Gate** (one predicate, `onboarding.Service.mayAskIcons`): a decider is configured AND the
  user's AI is active (opted in, full access) AND `ai_suggest_icons` is on. `UserFacts` gains
  `IconAIInactive` (one user read). Used by `suggest-icon`, the CSV/onboarding import icon review
  (reserve + per-part re-check) and the on-create job. The savings paths keep `AIInactive`.
- **After commit**: `backend.TxManager.AfterCommit(ctx, key, fn)` runs `fn` once per key after
  the outermost COMMIT (never on rollback; reports false without a transaction). Features never
  see it: each create calls its port inside its own transaction, and the server glue defers.
- **Ports** (called inside the create's transaction, only when the stored icon is the
  placeholder):
  - `category.CreatedIcons.CategoryCreated(ctx, ownerID, id)`
  - `account.CreatedIcons.AccountCreated(ctx, ownerID, id)`
  - `budget.CreatedIcons.EnvelopeCreated(ctx, ownerID, budgetID, id)` (owner = budget owner)
- **Glue** `server.CreatedIcons`: collects ids per (owner, kind, budget) per transaction through
  `TxValue` and registers one `AfterCommit` that calls
  `onboarding.AssignCreatedIcons(ctx, ownerID, kind, budgetID, ids)` per group. Creates a CSV
  import makes for the importing user (`transaction.ImportingUser(ctx)`) are skipped: the
  import's own icon review covers them (batched, one rate unit); a category it creates for a
  shared account's owner still goes through the on-create job.
- **Job** `AssignCreatedIcons`: gate + rate limit (`RateScopeSuggestIcon`, counted once per
  group), prompt facts from the request, then `runJob` (fresh context, timeout, panic recovery,
  injectable runner) running the existing reviews restricted to the ids:
  categories `reviewCategoryIcons` (per-owner lock, taken = owner's categories, threshold,
  conditional `ReplaceIcon`), accounts `reviewAccountIcons` (own top pick), envelopes a new
  `reviewEnvelopeIcons` (per-budget lock, taken = the budget's other live envelopes, conditional
  `ReplaceEnvelopeIcon`). Failures WARN with ids and `err_type` only.
- **Envelope conditional update**: sqlc `ReplaceBudgetEnvelopeIcon :execrows` (both engines),
  `Repo.ReplaceEnvelopeIcon`, budget service `EnvelopeIcons` / `ReplaceEnvelopeIcon` (owner
  access, not archived). Icon changes bump no revision for any kind (same as update-*).
- **SPA**: `UserOptions.AI_SUGGEST_ICONS`, `userAiSuggestIcons`, `userAiIconsActive`;
  `updateAiSuggestions` body + optimistic update carry three fields; AiDialog third switch with
  info under its own "Icons" heading; `useIconSuggestion` and `newAccountIconSuggester` read the
  icons gate (`scheduleAiRefresh` keeps the plain AI gate: it also shows savings flags);
  `inline.ts` (client post-create ask + apply) is replaced by
  `scheduleIconRefresh(queryClient, kind, icon)` (one refetch 15 s later, only for a placeholder
  icon with icons active), called from the create hooks of categories, accounts and envelopes
  and after the onboarding Categories/Accounts saves. METRICS: existing keys, `icons` prop on `USER_AI_SUGGESTIONS_UPDATE`, feature
  `suggest_icons` on `USER_AI_INFO_OPEN`.

## Tasks

1. Option + request + user service + apiparity scenario + swagger (tests first: model, user).
2. Gate: `IconAIInactive` port + glue + predicate in suggest-icon and the import review (tests:
   onboarding suggest/review with icons off, glue).
3. `TxManager.AfterCommit` (tests: fires after commit, not on rollback, once per key, nested).
4. Envelope conditional update (sqlc both engines, repo, budget service; repo test).
5. `AssignCreatedIcons` + envelope review + pool refactor (onboarding unit tests).
6. Ports in category/account/budget create paths + server glue + wiring (server tests with the
   recording decider: REST and MCP creates, user-picked icon survives, switch/AI off, readonly,
   no decider, exclusions, envelope per budget, CSV import asks once).
7. SPA switch, gating, delayed refetch (vitest).
8. i18n (11 catalogues), regression plan, CLAUDE.md AI-integration bullet.
9. Verify (go build/vet/gofmt, listed go tests, tsc, lint, vitest).

## Addendum: "Analyze import files"

1. Option `ai_import_files` + `importFiles` in `update-ai-suggestions` (model/user tests,
   apiparity body + golden, swagger).
2. `AIFactsInfo.ImportFilesOff` + `ImportFilesAIInactive()`; `SuggestImportColumns` gates on it;
   glue reads the option (transaction unit test, server test with the recording completer).
3. SPA: `userAiImportFiles`, mutation body/optimistic update/metric, AiDialog fifth switch with
   info modal, ImportWizard skips the column request and the AI notice while off.
4. i18n (11), regression plan, CLAUDE.md.

# Distinct AI icons and a neutral placeholder — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The AI never hands out an icon already in use (categories, accounts, envelopes-per-budget as separate pools), new items show an empty-ring placeholder, and the 255 AI icons lean toward accounts and common categories.

**Architecture:** The catalogue gains the placeholder as entry 256; the AI list is the catalogue minus it. Decision answers keep per-option probabilities; the import review assigns icons greedily across items; the typing suggestion drops taken icons (client-sent `exclude` plus the user's saved icons) from its choices.

**Tech Stack:** Go, React 19 + TypeScript + vitest.

**Spec:** `docs/superpowers/specs/2026-11-29-distinct-ai-icons-design.md`

## Global Constraints

- Placeholder icon: `radio_button_unchecked`. Never an AI choice; no description.
- "Same" = exact icon name. Old defaults (`star`, `credit_card`, `wallet`, `category`, `local_offer`) are regular icons and count as taken.
- Pools: categories (user's own non-archived categories, income + expense), accounts (user's own non-deleted accounts), envelopes (only the same budget's other envelopes, client-sent; server adds nothing). Categories and envelopes may share icons.
- Icon threshold 0.1 on `probabilities[icon]`; below it the item keeps the placeholder. If an answer has no probabilities, `{choice: confidence}` is its only candidate.
- Icons the user picked are never repainted (`ReplaceIcon` conditional update unchanged); users may reuse icons by hand.
- AI list ≤ 255 (`ai.MaxDecisionChoices`); every AI icon has a description.
- No extra AI calls. AI never fails a request. Data allowlist unchanged (icon names are not user data).
- Repo CLAUDE.md rules: regression plan updated, i18n parity, offline gating unchanged, comments only for non-obvious why, goldens regenerated with `UPDATE_GOLDEN=1` and inspected.
- Evals: `K=$(cat ~/.config/openrouter.key)`; `ECONUMO_AI_DSN="openrouter://$K@openrouter.ai" go test -tags aieval …`; never echo `$K`, filter output with `sed "s/$K/<key>/g"`. Go: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`.
- Branch `feature/distinct-ai-icons`. Local tests: touched packages only; full suites run in CI.

## Review Focus

1. A review whose items all want the same icon (three savings accounts): each gets a distinct icon or the placeholder, never a duplicate — Task 2 `TestAssignIcons_SameTopPick`.
2. A user whose existing categories already use every good icon for a new name: the suggestion returns "" (placeholder), not a far-fetched icon — Task 3 `TestSuggestIcon_AllGoodIconsTaken`.
3. A client `exclude` with unknown names, duplicates or 300 entries: unknown/duplicate ignored, >256 rejected by Validate — Task 3.
4. Retyping a name whose cached icon has since been taken: no stale icon from the server cache or the SPA `answers` cache — Tasks 3 and 4.
5. Existing items with `star` / `credit_card` / `wallet` keep them after upgrade (no migration touches stored icons) — Task 1 (no data migration; assert by absence in review).

---

### Task 1: Catalogue rebalance and the placeholder

**Files:**
- Modify: `icons/icons.json` (remove the 37 "Out" names, add the 37 "In" names from the spec table, append `radio_button_unchecked` as entry 256), `icons/descriptions.json` (drop the 37 out, add the 37 in with the spec's descriptions verbatim), `icons/embed.go`, `icons/embed_test.go`
- Modify: `internal/model/category.go` (`DefaultIcon`, `ImportCategoryIcon`), `internal/model/account.go` (`ImportAccountIcon`), add `PlaceholderIcon`; `internal/onboarding/review.go` repaintable sets; `internal/onboarding/prompts.go` (criteria come from the AI list)
- Modify: `web/src/lib/icons.ts` (`placeholderIcon`; `defaultCategoryIcon`, `defaultEnvelopeIcon`, `defaultAccountIcon` → it), any SPA icon picker that should show the placeholder (it's in the catalogue list already)
- Modify: `internal/onboarding/aieval_test.go` fixtures (drop removed names from accepted lists; add new in-icons where they fit, e.g. Haircut → `content_cut`, Dentist → `dentistry`)
- Modify: goldens via `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/` if a default icon shows; `docs/regression-test-plan.md` (new items show the empty ring; picker has the 37 new icons, not the 37 removed; existing icons still render)

**Interfaces:**
- Produces: `icons.Placeholder = "radio_button_unchecked"`; `icons.Names []string` (256, placeholder included); `icons.AIChoices []string` (255 = Names minus Placeholder, catalogue order); `icons.Descriptions map[string]string` (keys == AIChoices); `model.PlaceholderIcon = "radio_button_unchecked"` (model cannot import `icons`); `model.DefaultIcon`, `model.ImportCategoryIcon`, `model.ImportAccountIcon` all equal `model.PlaceholderIcon`; repaintable categories `{radio_button_unchecked, star, local_offer, category}`, accounts `{radio_button_unchecked, wallet}`; SPA `placeholderIcon = 'radio_button_unchecked'`.

- [ ] **Step 1: Failing tests** in `icons/embed_test.go`: `TestCatalogueHasPlaceholderLast` (len(Names)==256, Names[255]==Placeholder); `TestAIChoicesExcludePlaceholder` (len==255, no Placeholder, ≤ `ai`'s 255 — use the literal 255 if importing ai is a cycle); `TestEveryAIChoiceHasADescription` (key sets equal); `TestRebalance` (none of the 37 out names in Names; all 37 in names present); keep the option-key regex test. In `internal/server` (or onboarding) a test that `model.PlaceholderIcon == icons.Placeholder`. Category create test: creating a category without icon stores `radio_button_unchecked`.
- [ ] **Step 2: Run** `go test ./icons/ ./internal/category/... ./internal/onboarding/` — FAIL.
- [ ] **Step 3: Implement.** Avatar pool test (`web/src/lib/avatarSync.test.ts`) must still pass — none of the 37 out names is an avatar icon (verified).
- [ ] **Step 4: Run** the Go packages above, `go test ./internal/test/apiparity/ ./internal/test/mcpparity/` (regenerate + inspect goldens if they change), `cd web && pnpm vitest run src/lib src/features/accounts src/features/classifications src/features/budgets src/features/onboarding src/features/csvImport`, `go vet -tags aieval ./internal/onboarding/` — PASS.
- [ ] **Step 5: Commit** `feat(icons): rebalance the AI icons, empty-ring placeholder`.

### Task 2: Distinct icons in the import review

**Files:**
- Modify: `internal/infra/ai/decide.go` (+ test)
- Create: `internal/onboarding/assign.go`, `internal/onboarding/assign_test.go`
- Modify: `internal/onboarding/{ports.go,service.go,review.go}`, `internal/server/server.go` + a new `internal/server/glue_onboarding_icons.go` (+ test)
- Test: `internal/onboarding/icon_review_test.go`; eval `internal/onboarding/aieval_test.go`

**Interfaces:**
- Consumes: Task 1 `icons.AIChoices`.
- Produces:
  - `ai.Answer.Probabilities map[string]float64` (JSON `probabilities`).
  - `onboarding.IconUsage` port: `UsedIcons(ctx context.Context, userID vo.Id, kind string) ([]string, error)` for kind `model.SuggestIconCategory` (own non-archived categories) and `model.SuggestIconAccount` (own non-deleted accounts); `Service.SetIconUsage(u IconUsage)`; nil = nothing taken.
  - `func assignIcons(order []string, answers map[string]ai.Answer, taken map[string]bool, threshold float64) map[string]string` — returns item key → icon; candidates are each answered `choice` item's `Probabilities` entries (or `{Choice: Confidence}` when empty) whose icon is in `icons.AIChoices`, not taken, ≥ threshold; sort by probability desc, ties by position in `order` then icon name; assign when item and icon are both free.
- [ ] **Step 1: Failing tests:** `TestDecide_ParsesProbabilities`; `TestAssignIcons_SameTopPick` (3 items all top `savings` 0.9 with different runners-up → 3 distinct icons, highest-prob item keeps `savings`); `TestAssignIcons_TakenSkipped`; `TestAssignIcons_BelowThresholdKeepsPlaceholder` (only option 0.09 → item absent from result); `TestAssignIcons_NoProbabilitiesUsesChoice`; `TestAssignIcons_RefusedAndUnknownIgnored`; `TestAssignIcons_TieOrder`; `TestReviewIcons_DistinctAcrossParts` (60 categories over 3 parts, fake decider gives every item the same top icon → no duplicates written); `TestReviewIcons_UserIconsAreTaken` (existing category with `shopping_cart` → no new item gets it); `TestReviewIcons_PoolsSeparate` (a category and an account may both get `savings`); glue test for UsedIcons (archived categories and deleted accounts excluded, other users excluded).
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement.** `reviewIcons` collects all parts' answers, then calls `assignIcons` once per kind with the taken set from `IconUsage` minus the items under review; writes via the existing `ReplaceIcon`. Remove the per-answer `pickedIcon` threshold use there (keep `pickedIcon` only if the typing path still needs it; Task 3 decides).
- [ ] **Step 4: Run** `go test ./internal/infra/ai/ ./internal/onboarding/ && go test -run 'Onboarding' ./internal/server/`, vet, gofmt; then add eval `TestAIEval_DistinctIcons` (per language: accounts "Savings Account", "Emergency Fund", "High-Interest Savings", "Visa", "Mastercard", "Amex", "Debit Card"; categories "Groceries", "Supermarket", "Restaurants", "Cafe", "Coffee", "Takeout"; ru equivalents) scoring per kind: no duplicate icons AND each assigned icon in the case's accepted list (placeholder counts as a miss); run it plus the existing icon evals (they keep scoring each item's own top pick via `pickedIcon`/`Choice`, no assignment) — all ≥ 90%.
- [ ] **Step 5: Commit** `feat(onboarding): distinct AI icons in the import review`.

### Task 3: Distinct icons in the typing suggestion (+ envelopes)

**Files:**
- Modify: `internal/model/onboarding_dto.go` (+ test), `internal/onboarding/{suggest_icon.go,prompts.go}`, `prompts/` (new `envelope_icons.md` per-item instruction, wired in `prompts/embed.go` + its test), `internal/onboarding/api` swag if the request doc lists fields, apiparity scenario + golden for `exclude` and `kind: "envelope"`, eval `internal/onboarding/aieval_test.go`

**Interfaces:**
- Consumes: Task 1 `icons.AIChoices`, `icons.Descriptions`; Task 2 `IconUsage`.
- Produces: `model.SuggestIconEnvelope = "envelope"`; `OnboardingSuggestIconRequest.Exclude []string` (JSON `exclude`, optional); `Validate()`: kind category|account|envelope, `len(Exclude) <= 256` else a field error on `exclude`; unknown names ignored at use.
- [ ] **Step 1: Failing tests:** Validate (envelope ok with name only; 257 excludes → error on `exclude`); `TestSuggestIcon_ExcludedNotOffered` (criteria sent to the decider lack excluded and user-used icons); `TestSuggestIcon_AllGoodIconsTaken` (only remaining candidate < 0.1 → ""); `TestSuggestIcon_EnvelopeUsesClientExcludeOnly` (IconUsage not consulted for envelope); `TestSuggestIcon_CacheRespectsTaken` (same name, icon later excluded → asks again or returns a different icon, never the excluded one); threshold on `Probabilities[choice]` (fallback Confidence).
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement.** Cache key includes a stable hash of the sorted effective taken set.
- [ ] **Step 4: Run** `go test ./internal/model/ ./internal/onboarding/... ./prompts/ ./internal/test/apiparity/`, vet, gofmt; eval `TestAIEval_EnvelopeIcons` (per language ~12 names: Food, Housing, Transport, Fun, Kids, Health, Bills, Travel, Pets, Savings goals, Shopping, Education; ru equivalents; accepted lists) ≥ 90%.
- [ ] **Step 5: Commit** `feat(onboarding): typing suggestion skips taken icons; envelope suggestions`.

### Task 4: SPA sends `exclude`; envelope suggestions

**Files:**
- Modify: `web/src/features/iconSuggestion/{useIconSuggestion.ts,answers.ts,inline.ts}` (+ tests), `web/src/api/*` request type for suggest-icon, `web/src/features/onboarding/{AccountsStep.tsx,CategoriesStep.tsx}`, `web/src/features/accounts/AccountDialog.tsx`, `web/src/features/classifications/CategoryDialog.tsx`, `web/src/features/budgets/EnvelopeDialog.tsx` (+ their tests)

**Interfaces:**
- Consumes: Task 3 request field `exclude: string[]` and kind `'envelope'`.
- Produces: `useIconSuggestion({ kind: 'category' | 'account' | 'envelope', name, type?, currency?, enabled, exclude?: string[] })`; `IconSuggestion` component prop `exclude?: string[]`.
- [ ] **Step 1: Failing tests:** hook sends `exclude` in the request; cached answer whose icon is now in `exclude` is not returned (asks again); AccountsStep passes the other rows' icons (excluding the placeholder and the row's own icon); CategoriesStep likewise; AccountDialog passes cached accounts' icons; CategoryDialog passes cached categories' icons; EnvelopeDialog shows a suggestion for an envelope name (gated by `isAiDecisionsEnabled()`, online, user AI on) and passes the budget's other envelopes' icons; the applied-suggestion metric fires for envelopes too.
- [ ] **Step 2: Run** `cd web && pnpm vitest run <those files>` — FAIL.
- [ ] **Step 3: Implement.** Offline/opt-out gating as for categories; `offline-coverage` / metrics coverage tests stay green.
- [ ] **Step 4: Run** the files, `pnpm tsc --noEmit` (or the repo's typecheck script), `make web-lint` — PASS.
- [ ] **Step 5: Commit** `feat(web): send taken icons with icon suggestions; envelope suggestions`.

### Task 5: Docs

**Files:** `docs/regression-test-plan.md` (onboarding/import gives distinct icons per kind; a typed name never gets an icon another category/account already uses; envelopes get suggestions and avoid the budget's other envelopes' icons), CLAUDE.md "AI integration" (one line: distinct-icon rule per pool + placeholder outside AI choices), spec status line.

- [ ] **Step 1: Edit.** **Step 2:** `make go-lint` — PASS. **Step 3: Commit** `docs: distinct AI icons`.

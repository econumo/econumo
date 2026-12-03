# icons:reassign CLI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `econumo icons:reassign --categories (<email> | --all) [--dry-run]` throws away a user's category icons and assigns a fresh distinct set from the AI.

**Architecture:** A new `onboarding.Service.ReassignCategoryIcons` reuses `askIcons`, `assignIcons`, `lockCategoryIcons`, `mayAskIcons` and `ownerPromptContext`. The CLI gets the fully wired onboarding service from `internal/server` (a capture hook on `Build`), so the AI client and every port match `serve` exactly.

**Tech Stack:** Go stdlib, existing onboarding/AI infra.

**Spec:** `docs/superpowers/specs/2026-12-02-reassign-icons-cli-design.md`

## Global Constraints

- Go is at `/usr/local/go/bin/go`, run with `GOTOOLCHAIN=go1.27.1`.
- Features never import features (`internal/test/archtest`); the CLI may import `internal/server`.
- Comments only for the non-obvious why; no section dividers.
- Never print or log category names, emails or AI error text in `--all` output or logs: user ids, counts and `err_type` (`ai.LogAttrs(err)`) only.
- Threshold `iconThreshold` (0.1) and `model.PlaceholderIcon` (`radio_button_unchecked`) unchanged.
- Run only the touched packages' tests locally (`go test ./internal/onboarding/ ./internal/cli/ ./internal/server/ ./internal/user/...`) plus `go vet` and `gofmt -l` on them; full suites run in CI.

## Review Focus

- A user who changes a category icon while the AI call is in flight: their icon wins (conditional write misses → counted kept).
- The gate turning off between the up-front check and the answers (opt-out mid-run): write nothing, report skipped.
- A user with zero categories: no AI call, `0 changed, 0 kept`.
- Two categories below threshold sharing the same old icon: only the first keeps it, the second gets the placeholder.
- An unknown email: the command fails with the user feature's not-found error and exit 1, no AI call.

---

### Task 1: `ReassignCategoryIcons` service method

**Files:**
- Create: `internal/onboarding/reassign.go`
- Modify: `internal/model/onboarding_dto.go` (or the file holding onboarding DTOs) — result types
- Test: `internal/onboarding/reassign_test.go` (reuse fakes from `icon_review_test.go`, `service_test.go`, `created_icons_test.go`: `iconDecider`, `iconCategories`, `fakeTimezones`, `choice`, `cat1`.., `me`; add a categories fake whose `ReplaceIcon` applies the write to its rows and records it, with an optional hook to mutate a row between the AI call and the write)

**Interfaces:**
- Produces:
  ```go
  // internal/model
  type IconReassignChange struct{ ID, From, To string }
  type IconReassignResult struct {
      Skipped bool                 // gate off: nothing asked, nothing written
      Changes []IconReassignChange // applied (or, in a dry run, would apply)
      Kept    int                  // categories whose icon stays
  }
  // internal/onboarding
  func (s *Service) ReassignCategoryIcons(ctx context.Context, userID vo.Id, dryRun bool) (*model.IconReassignResult, error)
  ```

Algorithm (the part the signature does not determine):
1. `!s.mayAskIcons(ctx, userID)` → `{Skipped: true}`.
2. `cats := s.steps.Categories.OwnCategories` (archived included). None → `{}` with no AI call.
3. Items `c1..cN` (name + type, display order); `facts := s.ownerPromptContext(ctx, userID)`; `answers, err := s.askIcons(...)`. `err != nil` → return the error, write nothing.
4. Re-check `mayAskIcons`; off → `{Skipped: true}`, write nothing.
5. `defer s.lockCategoryIcons(userID)()`; re-read `OwnCategories`. `taken` = icons of categories present now but not in the asked set (created mid-run). A category whose icon differs from step 2's read, or that disappeared, is dropped from the assignment and counted kept.
6. `picked := assignIcons(order, answers, taken, iconThreshold)`.
7. Unpicked categories, in order: keep the old icon when it is the placeholder or not in `used` (picked icons ∪ taken ∪ icons already kept), adding it to `used`; else target = `model.PlaceholderIcon`.
8. Each target ≠ current: dry run → append change; else `ReplaceIcon(userID, id, from, to)`; applied → append change, miss → kept. Target = current → kept. First write error returned after trying the rest.

- [ ] **Step 1: Write the failing tests** in `reassign_test.go`:
  - `TestReassignCategoryIcons_OverwritesPickedIcons`: categories Food(`restaurant`, hand-picked), Rent(`home`), archived Gym(`fitness_center`); decider answers Food→`shopping_cart` 0.9, Rent→`house` 0.8, Gym→`sports` 0.7 (use catalogue names; check `icons/icons.json`). Assert three changes with exact from/to, rows updated, one request asking all three names.
  - `TestReassignCategoryIcons_NoDuplicates`: two categories both top-rating `shopping_cart` (0.9 / 0.8) with runner-ups; assert distinct icons, the 0.9 one gets `shopping_cart`.
  - `TestReassignCategoryIcons_BelowThresholdKeepsOrPlaceholder`: A answers below 0.1 with old icon `x` not assigned elsewhere → kept; B below threshold with old icon equal to an icon assigned to C → placeholder; D and E below threshold sharing old icon `y` → D keeps, E placeholder.
  - `TestReassignCategoryIcons_GateOffSkips`: `fakeTimezones{iconsOff: true}` → `Skipped`, zero requests, zero writes.
  - `TestReassignCategoryIcons_UserEditWins`: hook changes Rent's icon after the AI call → Rent not written, counted kept.
  - `TestReassignCategoryIcons_DryRunWritesNothing`: changes listed, rows unchanged, no `ReplaceIcon` call.
  - `TestReassignCategoryIcons_AIErrorWritesNothing`: decider returns an error → error returned, zero writes.
  - `TestReassignCategoryIcons_NoCategories`: empty → zero requests, empty result.
- [ ] **Step 2: Run** `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go test ./internal/onboarding/ -run TestReassignCategoryIcons` — FAIL (undefined).
- [ ] **Step 3: Implement** the types and `ReassignCategoryIcons` per the algorithm.
- [ ] **Step 4: Run** the same command plus the whole `./internal/onboarding/` package — PASS; `go vet`, `gofmt -l` clean.
- [ ] **Step 5: Commit** `feat: Reassign a user's category icons from scratch`.

### Task 2: Wiring and the `icons:reassign` command

**Files:**
- Modify: `internal/server/server.go` — unexported `Seams` field `captureOnboarding func(*apponboarding.Service)`, called in `Build` right after the onboarding service is wired; new exported `func OnboardingService(cfg config.Config, db *sql.DB) (*apponboarding.Service, error)` that calls `Build` with that hook and returns the captured service (error from `Build` passed through).
- Modify: `internal/user/admin.go` (+ repository interface/impl if `ListUserIDs` is not on `user.Repository` yet) — `func (s *Service) AdminActiveUserIDs(ctx context.Context) ([]vo.Id, error)`: every user with `IsActive`, sorted by id. Prefer reusing the existing `ListUserIDs` query + `GetByID`; add no new SQL unless needed.
- Create: `internal/cli/icon_commands.go`; register `iconCommands()` in `internal/cli/cli.go`.
- Test: `internal/cli/icon_commands_test.go`; `internal/server/` test for `OnboardingService` if cheap; `internal/user/` test for `AdminActiveUserIDs`.
- Modify: `CLAUDE.md` — CLI list gains `icons:reassign --categories (<email>|--all) [--dry-run]`.

**Interfaces:**
- Consumes: `(*onboarding.Service).ReassignCategoryIcons` and `model.IconReassignResult` from Task 1.
- Produces:
  ```go
  type reassignArgs struct{ categories, all, dryRun bool; email string }
  func parseReassignArgs(args []string) (reassignArgs, error) // usageErr on any violation
  ```

Behavior:
- Usage line: `icons:reassign --categories (<email> | --all) [--dry-run]`. Errors (usageErr): no `--categories`; both or neither of email/`--all`; unknown flag; more than one positional.
- Email → `c.user.AdminShowUser(ctx, email)` for the id (not found → return that error, no AI call).
- Build the service with `server.OnboardingService(c.cfg, c.db)` only after args parse.
- `--all`: `AdminActiveUserIDs`, sequentially. Lines: `<id>: N changed, M kept`, `<id>: skipped (AI off)`, `<id>: failed (<err_type>)` where err_type is the value after `"err_type"` in `ai.LogAttrs(err)`. With `--dry-run` additionally, per change, `  <category id>: <from> -> <to>`. Final line `Done: X users changed, Y skipped, Z failed` (wording builder's call). Any failure → return an error so the exit code is 1.
- Single user: same lines, prefix is the typed email instead of the id.
- No AI decision model configured → every user is skipped; print a one-line hint before starting: `AI decisions are not configured (ECONUMO_AI_DSN decision_model); nothing to do` and return nil.

- [ ] **Step 1: Write failing tests**: `TestParseReassignArgs` table (valid: `--categories a@b.c`, `--categories --all --dry-run`, flag order free; invalid: `[]`, `[a@b.c]`, `[--categories]`, `[--categories --all a@b.c]`, `[--categories --bogus x@y.z]`, `[--categories a@b.c d@e.f]`); `TestAdminActiveUserIDs` (inactive user excluded, order sorted); a CLI run test on a migrated sqlite DB (`cliEnvDB`) with no AI DSN: `icons:reassign --categories --all` exits 0 and prints the not-configured hint; unknown email exits 1.
- [ ] **Step 2: Run** the new tests — FAIL.
- [ ] **Step 3: Implement** the server hook, `AdminActiveUserIDs`, the command, CLAUDE.md line.
- [ ] **Step 4: Run** `go test ./internal/cli/ ./internal/server/ ./internal/user/... ./internal/test/archtest/` — PASS; vet/gofmt clean; `go build ./cmd/econumo`.
- [ ] **Step 5: Commit** `feat: icons:reassign --categories CLI command`.

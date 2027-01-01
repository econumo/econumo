# Apps Group Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task.

**Goal:** Keep apps without a place in a trailing group "Apps" instead of a real folder.

**Architecture:** Remove the placing of installed apps, its migration step and the folder mark; a
missing `app_placements` row means the group. The web gains one drop target, the group.

**Spec:** `docs/superpowers/specs/2027-01-01-apps-and-accounts-order-design.md`, section "Addendum
2027-01-01". The addendum wins over the text above it.

## Global Constraints

- "As on `main`" means the code of `origin/main`: take it with `git show origin/main:<path>`.
- Both engines; `.sql` files ASCII only; `sqlc generate` after query changes; goldens only by
  `UPDATE_GOLDEN=1`; `make swagger` after annotation changes.
- Comments only for a non-obvious why. Delete dead code, its tests and its queries; leave no
  compatibility shim, as nothing of this branch was released.
- Run only the focused packages and files locally; the full suites run in CI.

## Review Focus

- A reinstalled official app whose folder was deleted meanwhile: it is in the group, not lost.
- Upgrading a user with a saved `apps_order` and apps: same order, no folder added.
- An app dragged onto a folded "Apps" group: lands there.
- An account held over the group: no mark, no request.
- A user whose first visible folder holds only apps adds an account from the Budget page.

### Task 1: Server

**Files:** `internal/infra/storage/migrations/{sqlite,pgsql}/20270102000000.sql`,
`migrations/commands.go`, `sqlc/query/{sqlite,pgsql}/{folders,oauth_server}.sql` and generated code,
`internal/model/{account_folder,app_dto,user}.go`, `internal/account/{placement,create,folder_usecase,order,repository}.go`,
`internal/account/repo/{folder,placement}.go`, `internal/authserver/{placement,install,operator_install,apps,ports,repository}.go`
and `repo/`, `internal/authserver/place_existing.go` (delete), `internal/user/apps_order.go`,
`internal/server/glue_authserver_placement.go`, `internal/cli/{container,migration_commands}.go`, their tests.

**Produces:** `POST /api/v1/apps/move-app` `{id, afterId: string|null, folderId: string|null}`;
`AppPlacer` with `MoveApp(ctx, userID, appID, afterID string, folderID *vo.Id)` and
`AppPlacements(ctx, userID)`; `AppOrderStore` with Get and Set as on `main`.

- [ ] Write the failing tests of the addendum's server list, then implement its Storage and Server sections.
- [ ] Restore `internal/user/apps_order.go`, `SetAppOrder` and `installEachUser` to `origin/main`'s.
- [ ] `go build ./... && go vet ./...`, the tests of every touched package, `apiparity`, `archtest`,
      `wipeguard`, `i18ntest`; account, authserver and migrations also on PostgreSQL.
- [ ] Regenerate swagger and goldens, inspect the diff, commit.

### Task 2: Web

**Files:** `web/src/features/sidebar/*`, `web/src/features/accounts/{accountOrdering.ts,AccountsSettingsPage.tsx}`,
`web/src/features/apps/queries.ts`, `web/src/features/csvImport/{ImportWizard.tsx,upload.ts}`,
`web/src/api/apps.ts`, their tests.

**Consumes:** `move-app` with `folderId: null`.

- [ ] Write the failing tests of the addendum's web list, then implement its Web section.
- [ ] `pnpm exec tsc --noEmit` (the repo's typecheck), `pnpm exec oxlint`, the vitest files of the touched folders. Commit.

### Task 3: Words

**Files:** `docs/regression-test-plan.md`, `docs/internals/{database,embedded-apps,cli,frontend}.md`,
`docs/apps.md`, `locales/*.json` where a line speaks of the folder, and in the companion checkout
`skills/build-econumo-app/{SKILL.md,references/local-testing.md}`.

- [ ] Describe the group and drop every sentence about the marked folder, placing and the migration step. Commit in both repositories.

# CI: one run per change, shorter critical path — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Each test workflow runs once per PR push (superseded runs cancelled), and the Go and Web critical paths shrink by running PostgreSQL suites and vitest in parallel shards.

**Architecture:** Workflow triggers move to `push: main` + `pull_request` + `workflow_dispatch` with a PR-keyed concurrency group. The Go regression job splits into an engine-comparison job and a 4-shard repo-suite matrix driven by a new `PG_SHARD=i/n` Makefile variable; `test-engines` narrows to `./internal/test/enginecompare/`. vitest runs in a 3-shard matrix.

**Tech Stack:** GitHub Actions YAML, GNU Make + POSIX sh/awk, Go test, vitest.

**Spec:** `docs/superpowers/specs/2026-12-17-ci-no-duplicate-runs-design.md`

## Global Constraints

- Go toolchain locally: `PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; CI keeps `GOTOOLCHAIN: local`, `CGO_ENABLED: "0"`.
- Workflow YAML keeps the files' existing 4-space indentation and double-quoted path strings; pass `actionlint .github/workflows/go-tests.yml .github/workflows/web-tests.yml` (binary at `~/go/bin/actionlint`).
- Concurrency (both workflows, verbatim):
  `group: ${{ github.workflow }}-${{ github.event_name == 'pull_request' && github.event.pull_request.number || github.run_id }}`
  `cancel-in-progress: ${{ github.event_name == 'pull_request' }}`
- Triggers (both): `push: branches: [main]` with the existing `paths`; `pull_request` with the existing `paths`; `workflow_dispatch:`. Remove `branches-ignore: release/**` and its comment.
- Comments: only the non-obvious why (repo rule); no section dividers.
- Nothing committed may name a person, a session, a task tracker, or other branches.

## Review Focus

- `PG_SHARD` malformed/out of range (`x`, `0/4`, `5/4`, `1/0`, `2/1`) → target fails non-zero with a message, runs no tests (Task 1 checks).
- `go list` failing (e.g. a syntax error in a package) → `test-repo-pgsql` fails, not a partial green list (Task 1 check).
- `PG_SHARD` unset → exactly today's package set (plus any tag-only package) so local `make test` is unchanged (Task 1 check).
- Shards 1..4 together cover every package exactly once (Task 1 check).
- Durability step: a failing `ALTER SYSTEM` must fail the job (`ON_ERROR_STOP=1`, separate `-c` args), and `SHOW fsync` must read `off` (Task 2).

---

### Task 1: Makefile — narrow `test-engines`, shard `test-repo-pgsql`

**Files:**
- Modify: `Makefile` (targets `test-engines` ~line 432 and `test-repo-pgsql` ~line 443 with their comments)

**Interfaces:**
- Produces: `make test-repo-pgsql PG_SHARD=i/n` (empty = all packages); `make test-engines` runs only `./internal/test/enginecompare/`. Task 2 calls both.

- [ ] **Step 1: Change `test-engines`** to `go test -tags enginecompare -count=1 ./internal/test/enginecompare/` (keep `CGO_ENABLED=0` and the URL env). Rewrite its comment in one or two lines: the rest of the tagged tests run in `test-repo-pgsql`; outside this package a tagged test either skips on SQLite or opens both engines explicitly, so running `./...` here repeated the SQLite suite.

- [ ] **Step 2: Rewrite `test-repo-pgsql`** with `PG_SHARD ?=` declared above it. The recipe is one shell block:
  1. `pkgs=$$(CGO_ENABLED=0 go list -tags enginecompare ./internal/...) || exit 1` (no `$(shell)`; same build constraints as the test run);
  2. filter with `grep -vE '/sqlc/gen/|/test/enginecompare$$'`, `sort`;
  3. if `PG_SHARD` is non-empty it must match `^[1-9][0-9]*/[1-9][0-9]*$` with i ≤ n, else print `test-repo-pgsql: PG_SHARD must be i/n with 1 <= i <= n, got '<value>'` and exit 2; keep lines where `(NR-1) % n == i-1`;
  4. empty result → print `test-repo-pgsql: no packages for PG_SHARD='<value>'`, exit 1;
  5. run the existing `go test -tags enginecompare -count=1 -timeout 25m` with `DBTEST_ENGINE=pgsql` on `$$pkgs`.
  Add `PG_SHARD=1/4` usage to the comment (CI shards the suite; empty runs all).

- [ ] **Step 3: Verify through the real target with a `go` wrapper** (scratch dir outside the repo, not committed). The wrapper, first on `PATH`: for `go test ...` print `GOTEST <args>` and exit 0; for `go list -tags enginecompare ...` when `FAKE_LIST_FAIL=1`, print one package and exit 1; otherwise `exec /usr/local/go/bin/go "$@"`. With `GOTOOLCHAIN=go1.27.1`:
  - `PG_SHARD` in `x 0/4 5/4 1/0 2/1 9999/9999`: make exits non-zero, stderr contains `PG_SHARD must be` (or `no packages for` for `9999/9999`), and no `GOTEST` line is printed.
  - `FAKE_LIST_FAIL=1 make test-repo-pgsql`: non-zero, no `GOTEST` line.
  - `PG_SHARD` unset: one `GOTEST` line whose package arguments, sorted, equal the baseline `CGO_ENABLED=0 go list ./internal/... | grep -vE '/sqlc/gen/|/test/enginecompare'` sorted (the pre-change list; a difference is acceptable only for a tag-only package: report it).
  - `1/4` to `4/4`: union of the four `GOTEST` package lists = the unset list, `sort | uniq -d` empty.
  - `make -n test-engines` shows `./internal/test/enginecompare/` only.

- [ ] **Step 4: One real shard run** with PG skipped: `make test-repo-pgsql PG_SHARD=4/4 DATABASE_TEST_PGSQL_URL=` exits 0; its lines are `ok` or `?` (no test files) for exactly that shard's packages. (PostgreSQL execution is checked in CI, Task 5.)

- [ ] **Step 5: Commit** `ci: Narrow test-engines and shard the PostgreSQL repo suite`

### Task 2: `go-tests.yml`

**Files:**
- Modify: `.github/workflows/go-tests.yml`

**Interfaces:**
- Consumes: Task 1 Make targets.

- [ ] **Step 1: Triggers and concurrency** per Global Constraints. Header comment: runs on PRs and on `main` (not on branch pushes, so a PR commit runs once); dispatch for a branch without a PR.

- [ ] **Step 2: Jobs.**
  - `desktop-windows`, `smoke`: unchanged.
  - `engines` (name `Engine comparison (sqlite vs PostgreSQL)`): the current regression job's env, postgres service, checkout, setup-go, then the durability step, then `make test-engines` with `GOFLAGS: -v` (per-test lines in the log). No `needs`.
  - `repo-pgsql` (name `Repo suite on PostgreSQL (${{ matrix.shard }}/4)`): `strategy: { fail-fast: false, matrix: { shard: [1, 2, 3, 4] } }`, same env/service/setup, durability step, then `make test-repo-pgsql PG_SHARD=${{ matrix.shard }}/4` with `GOFLAGS: -v`. No `needs`.
  - `upgrade`: drop `needs: smoke`; no durability step.
  - Durability step (in `engines` and `repo-pgsql` only), named `Turn off PostgreSQL durability (throwaway database)`:

```yaml
run: |
    docker exec ${{ job.services.postgres.id }} psql -U econumo -d econumo_test -v ON_ERROR_STOP=1 \
        -c "ALTER SYSTEM SET fsync = off" \
        -c "ALTER SYSTEM SET synchronous_commit = off" \
        -c "ALTER SYSTEM SET full_page_writes = off" \
        -c "SELECT pg_reload_conf()"
```
  then a bounded check (reload is asynchronous): up to 10 tries, 1 s apart, of a fresh `psql -tAc "SELECT current_setting('fsync') || current_setting('synchronous_commit') || current_setting('full_page_writes')"` until it equals `offoffoff`; fail the step after the last try.
  Comment: the settings cost per-test schema setup most of its time; reloadable without restart.
  Remove the "Runs after smoke passes" comments.

- [ ] **Step 3: Verify** `~/go/bin/actionlint .github/workflows/go-tests.yml` → no output, exit 0.

- [ ] **Step 4: Commit** `ci: Run Go tests once per PR and in parallel PostgreSQL shards`

### Task 3: `web-tests.yml`

**Files:**
- Modify: `.github/workflows/web-tests.yml`

- [ ] **Step 1: Triggers and concurrency** per Global Constraints; add `"docs/apps/**"` to both `paths` lists (tests import/read files there). Update the header comment (no "every push").

- [ ] **Step 2: Matrix.** Job name `Lint + type-check + vitest (${{ matrix.shard }}/3)`, `strategy: { fail-fast: false, matrix: { shard: [1, 2, 3] } }`. Lint and type-check steps get `if: matrix.shard == 1`. Tests step: `pnpm test --shard=${{ matrix.shard }}/3 --testTimeout=15000` (keep the existing timeout comment).

- [ ] **Step 3: Verify** actionlint clean; locally in `web/` with `set -o pipefail`: `pnpm exec vitest list --filesOnly --shard=k/3` for k=1..3 each exits 0 and is non-empty; their sorted concatenation has no duplicates (`uniq -d` empty) and equals the sorted unsharded `vitest list --filesOnly`. If this vitest has no `list --filesOnly`, say so and leave the check to Task 5.

- [ ] **Step 4: Commit** `ci: Run web tests once per PR and in three vitest shards`

### Task 4: Docs

**Files:**
- Modify: `docs/internals/testing.md` (append a `## CI` section)

- [ ] **Step 1:** Add ≤12 lines: Go tests and Web tests run on `pull_request` and on pushes to `main` (a branch without a PR: open a draft PR or dispatch the workflow from the Actions tab); a new PR run (a push that matches the path filters) cancels that PR's previous run; Go jobs: smoke (coverage gate, one job), engine comparison (`make test-engines`), repo suite on PostgreSQL in 4 shards (`make test-repo-pgsql PG_SHARD=i/4`), upgrade, Windows desktop, all in parallel; the engine-comparison and repo-suite jobs turn PostgreSQL durability off (upgrade keeps the defaults); vitest runs in 3 shards; tag-gated (`enginecompare`) tests run only in the PostgreSQL repo suite and the engine comparison, so keep them under `internal/`.

- [ ] **Step 2: Commit** `docs: Describe the CI layout in the testing internals`

### Task 5: Verify on the PR's CI (done by the controller after the push, not a subagent)

- [ ] Each test workflow has exactly one run per push, event `pull_request`; pushing again while it runs cancels the earlier run.
- [ ] The four `Repo suite on PostgreSQL` shards together report `ok`/`?` for the 133 packages of the old step, and their total `--- SKIP` count is not above the old log's (PostgreSQL tests ran).
- [ ] `Engine comparison` reports `ok` for `internal/test/enginecompare`.
- [ ] The three vitest shards' `Test Files` counts add up to the 449 files of the unsharded run.
- [ ] Record wall time per workflow, creation to completion, queue included, for the PR body.

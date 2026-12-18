# CI: one run per change, and a shorter critical path

## Problem

1. **Every commit on a branch with an open PR runs the test workflows twice.** `go-tests.yml`
   and `web-tests.yml` trigger on `push` (every branch but `release/**`) and on
   `pull_request`, with the same path filters. Both runs do the same work.
2. **No superseded run is cancelled.** A second push to a PR leaves the first run going.
3. **The Go workflow takes 37–56 minutes**, measured on recent runs:

   | Job | Wall time | Of which |
   | --- | --- | --- |
   | Smoke (unit + sqlite) | 5.5–6.5 min | `make go-test` 5–6 min |
   | Regression (sqlite vs PostgreSQL), `needs: smoke` | 38–50 min | `test-engines` 11–15 min, then `test-repo-pgsql` 26–35 min |
   | Upgrade from published releases, `needs: smoke` | ~2 min | |
   | Desktop (Windows unit) | ~2 min | |

   The critical path is smoke → regression, serial: ~6 + ~44 min.
4. **The Web workflow takes 6–10 minutes**, of which vitest (449 jsdom files) is ~7.5 min.

CodeQL is GitHub's default setup: it runs per PR and on `main`, never on a branch push, so it
has no duplicate. `ai-evals.yml` runs on `pull_request` only.

`main` has no required status checks (its rulesets cover deletion, force pushes and linear
history), so renaming or splitting jobs breaks no merge rule. Nothing in the repository reads
branch-push runs (no `workflow_run` consumer).

## Where the PostgreSQL time goes

`test-repo-pgsql` package times are 5–10× their SQLite times (`internal/notification`: 65 s
on SQLite, 685 s on PostgreSQL). Measured on a local PostgreSQL 17 (net of client overhead):

- `dbtest.NewPostgres` migrates a fresh schema per test: ~490 ms (77 migrations; replaying them
  as one transaction costs the same, so it is the DDL itself);
- dropping the schema at cleanup: ~270 ms;
- for comparison, cloning a pre-migrated template database and dropping it: ~50 ms.

Turning off `fsync`/`synchronous_commit`/`full_page_writes` cut a package's time by 10–25 %
locally (more is likely on CI's slower disks).

`test-engines` runs `go test -tags enginecompare ./...` with SQLite as the default engine.
Outside `internal/test/enginecompare` every tag-gated test either skips on SQLite (the lock
and race tests) or opens both engines explicitly with `NewSQLite`/`NewPostgres` (which
`test-repo-pgsql` runs too, and whose SQLite side the untagged smoke suite runs). So beyond
`internal/test/enginecompare` (~380 s) it repeats the SQLite suite smoke has already run.

## Design

### Triggers (both test workflows)

- `push` only for `main` (it feeds the post-merge record and the edge channel).
- `pull_request` for every base branch, as now (hotfixes to `release/*` keep running).
- `workflow_dispatch`, so a branch without a PR can still be tested by hand.

A commit on a PR branch now runs once, on the PR's merge ref. Tradeoffs: a branch pushed
without a PR gets no automatic run (open a draft PR or dispatch the workflow), and GitHub does
not start `pull_request` runs while a PR has merge conflicts.

### Concurrency (both test workflows)

```yaml
concurrency:
    group: ${{ github.workflow }}-${{ github.event.pull_request.number || github.sha }}
    cancel-in-progress: ${{ github.event_name == 'pull_request' }}
```

A new push to a PR cancels that PR's previous run. On `main` each commit has its own group
(keyed by SHA, not ref), so a later merge never evicts the earlier commit's run.

### Go workflow

- **No `needs: smoke`.** Regression and upgrade start with smoke. Runners are free for this
  public repository; the cost is some wasted minutes when smoke fails.
- **Engine comparison becomes its own job**, and `make test-engines` runs only
  `./internal/test/enginecompare/` (the rest was the SQLite suite again; see above).
- **`test-repo-pgsql` is sharded four ways** in a matrix job (`fail-fast: false`, so one
  failing shard does not hide the others). The Makefile takes `PG_SHARD=i/n` and keeps every
  n-th package of the `go list` output starting at the i-th; empty means all packages, so a
  local `make test` is unchanged and a new package can never fall out of every shard. A
  malformed value, or a shard with no packages, fails the target instead of passing green.
  Simulated on the measured package times, an index-modulo split over 4 shards keeps every
  shard's summed time / 3.5 (the observed package parallelism) under the slowest package
  (685 s), which is the floor; 3 shards would not (one shard ~880 s).
- **PostgreSQL durability off** in the PostgreSQL jobs: a step runs `ALTER SYSTEM SET fsync =
  off`, `synchronous_commit = off`, `full_page_writes = off` and `pg_reload_conf()` through
  `docker exec` on the service container (all three are reloadable without a restart). A test
  database is thrown away with the runner.
- Smoke stays one job: the coverage gate needs one merged profile. The Windows job (~2 min,
  in parallel) keeps running on every Go change; it is not on the critical path.

Expected Go critical path: ~12–13 min (the slowest PostgreSQL shard: `internal/notification`
plus compile), down from ~44.

### Web workflow

- vitest runs in a 3-way matrix (`vitest run --shard=i/3`, `fail-fast: false`). Lint and the
  type-check run in the first shard only. Expected: ~3–4 min, down from ~8.
- `docs/apps/**` joins the path filters: `referenceClient.test.ts` imports
  `docs/apps/econumo-app.js` and another test reads `docs/apps/econumo-reset.html`, and a
  change there triggers nothing today.

### Docs

`docs/internals/testing.md` gains a short CI section (what runs when, the shards, how to run a
branch without a PR); the header comments of both workflows stop saying "every push".

## Out of scope (follow-up)

**Template-database test fixtures.** Cloning a migrated template database per test instead
of migrating a schema would take the PostgreSQL suite below the 685 s floor without sharding
(~760 ms → ~50 ms of setup per test). It is a `dbtest` redesign: the lock tests that reopen
`DATABASE_TEST_PGSQL_URL` and `SET search_path` need the test database's DSN, `NewPostgresAt`
needs a template per version or the current path, and building the template must be safe
across parallel package processes. Filed separately.

## Verification

- On this PR: each test workflow shows one run per push, event `pull_request`; a second quick
  push cancels the first run.
- The union of the four shards' `ok` lines equals the packages of the pre-change
  `test-repo-pgsql` step (120 `ok` + 13 `[no test files]` = 133 packages).
- The three vitest shards together run all test files (the counts add up to the unsharded run).
- Timings reported in the PR.

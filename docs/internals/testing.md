# Testing

The test suites and their guards. Commands are in the root `CLAUDE.md` (`make go-test`,
`make test`). Related guards named elsewhere: `internal/test/archtest` (the dependency rule),
`internal/test/wipeguard` (`user-deletion.md`), `internal/test/i18ntest` (i18n).

- `*_test.go` per package on sqlite through `internal/test/dbtest`. Always open test SQLite
  through `dbtest` (the production opener), never a raw `sql.Open`. `dbtest.New(t)` picks the
  engine by `DBTEST_ENGINE`; raw SQL in tests uses `db.Rebind`, and decimals compare as
  normalized `vo.Decimal`.
- On PostgreSQL (tag `enginecompare`) every `dbtest` test gets its own database, cloned with
  `CREATE DATABASE ... TEMPLATE` from `econumo_tpl_<format>_<hash of the role and migration
  set>` and dropped `WITH (FORCE)` at cleanup; the role in `DATABASE_TEST_PGSQL_URL` needs
  CREATEDB. The first process to need a template builds it under an advisory lock as
  `<name>_b<unix>_<random>`, closes it to connections and renames it only when complete, so a
  crashed build is never cloned; templates of older migration sets stay until dropped by hand.
  Test databases are `econumo_t_<unix>_<random>`; test and build databases older than six hours
  (killed runs) are dropped by the next build check. `NewPostgresAt` migrates an empty database
  instead. A test that needs a second session opens it with `db.OpenPool(t)`, never from
  `DATABASE_TEST_PGSQL_URL`, which names the base database, not the test's.
- `internal/test/apiparity/`: every registered route replayed against the real
  `server.BuildAPI` handler and diffed against goldens in `testdata/golden/`. Guards: every
  route has a scenario, counts never shrink, no orphan golden. If route files move, update
  `handlerGlobs` in `guard_test.go`.
- `internal/test/mcpparity/`: the same for `/mcp`.
- `internal/test/enginecompare/` (tag `enginecompare`): the catalogues on SQLite and
  PostgreSQL must answer byte-identically.
- `internal/test/revisionguard/`: fails when an account's transaction fingerprint changes
  without its revision moving, or a row is stored without sort keys.
- `internal/test/audittest/`: the audit log recorded end to end with real OAuth and personal tokens
  through `apiparity.WithAudit()` and `FlushAudit` (REST and MCP rows, resources,
  verbs, isolation), plus the per-grant request ceiling tests.
- `internal/test/upgradetest/` (tag `upgrade`, linux): boots each minor line's released
  binary, seeds it, then upgrades to this checkout and requires a schema equal to a fresh
  install's and the same reads. Intended behavior changes are listed in `intended`.
- AI evals (tag `aieval`): `internal/{imports,onboarding}/aieval_test.go` drive the production
  prompt builders against a real model, in English and Russian; an area fails under
  `aieval.PassThreshold` (0.90). Fix the prompt or the case, never lower the threshold.
- Helpers: `internal/test/fixture`, `authstub` (the bearer token IS the user id),
  `internal/infra/oidc/oidctest` (in-process fake OpenID provider).

## CI

- Go tests and Web tests run on `pull_request` and on pushes to `main`, not on other branch
  pushes. To test a branch without a PR, open a draft PR or dispatch the workflow from the
  Actions tab. A new run of a PR (a push that matches the path filters) cancels its previous run.
- Go jobs, all in parallel: smoke (`make go-test` with the coverage gate, one job), engine
  comparison (`make test-engines`), the repo suite on PostgreSQL in 2 shards
  (`make test-repo-pgsql PG_SHARD=i/2`), upgrade, and the Windows desktop unit tests. The
  engine-comparison and repo-suite jobs turn PostgreSQL durability off; upgrade keeps the defaults.
- Web: lint and type-check run once, vitest in 3 shards (`--shard=i/3`).
- Bank bridges (`bridge-e2e.yml`, script `web/e2e/bridges.mjs`): the built binary, the fake bank of
  `econumo/econumo-bridges` at a pinned commit (a separate program, AGPL: never copy from it) and
  the runner's Chrome, on both engines. It ends with a search of the logs and the database for what
  was typed. By hand: `ECONUMO_BIN=… BRIDGE_BIN=… node web/e2e/bridges.mjs`.
- Tag-gated (`enginecompare`) tests run only in the PostgreSQL repo suite and the engine
  comparison, both of which cover `./internal/...` only, so keep such tests under `internal/`.

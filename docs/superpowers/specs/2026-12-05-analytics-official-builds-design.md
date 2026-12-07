# Analytics only in official builds

## Why

Every build sends product analytics to Twillingate today: local `go run`, demo servers,
test instances. Those dev builds pollute the product-analytics project. Analytics should
come only from builds GitHub CI publishes through ship.

## Goals / non-goals

- On: binaries built by `publish-release.yml` (docker image and R2 `latest`/`vX.Y.Z`),
  `publish-edge.yml` (R2 `edge`, production) and `publish-dev.yml` (R2 `dev`), plus a
  local `make publish-dev` / `make ship-dist` (also the `dev` channel), and the macOS
  desktop dmg built by `desktop-mac.yml` (passes `DESKTOP_ANALYTICS_STAMP=on`).
- Off: everything else, including `go run`, `make go-build`, `make release-binaries`,
  `pnpm dev`, `make desktop-run` and a desktop dmg built by hand, and self-hosters building the Dockerfile or binaries
  from source.
- Non-goal: the feedback form (user-initiated, its own `ECONUMO_FEEDBACK` switch) and the
  per-user opt-out stay as they are. The opt-out still applies on top of the build flag.
- Anti-goal: a runtime env var, which a dev box could carry by accident and which
  self-hosters could flip. The decision belongs to the build.

## Approaches

1. **Link-time flag (picked).** `internal/version.Analytics` is stamped `on` through
   `-ldflags -X` in the CI build steps, the Dockerfile (`ECONUMO_ANALYTICS_BUILD` build arg,
   passed only by the release workflow) and `ship-dist`. The server emits `PRODUCT_ANALYTICS` in
   `econumo-config.js`; the SPA's `trackEvent` returns early without it. One binary
   carries the decision, matching how version and commit are already stamped.
2. Vite build-time env in the SPA bundle. Rejected: the SPA build and the Go build are
   separate steps, so two places must agree, and the embedded SPA is the same file for
   every build.
3. Runtime env var. Rejected (anti-goal above).

## Design

- `version.Analytics` string, default `""`; `version.AnalyticsEnabled()` is true only
  for `on`.
- `router.Deps.SPAAnalytics` bool → `PRODUCT_ANALYTICS` key, always present (not
  `ANALYTICS`, which belonged to the deprecated `ECONUMO_ANALYTICS` and stays absent).
  `web/public/econumo-config.js` fallback: `false`.
- SPA: `isProductAnalyticsBuild()` in `lib/config.ts` (`PRODUCT_ANALYTICS === true`,
  a runtime value only, so how the SPA bundle was built never matters); `trackEvent` and
  `billingAnalyticsFragment` check it, so the SDK is never injected.
- Makefile: `RELEASE_LDFLAGS` appends `-X …version.Analytics=$(ANALYTICS_STAMP)`, a plain
  assignment the environment cannot set; `ship-dist: override ANALYTICS_STAMP = on`
  (inherited by `release-binaries`, immune to a command-line value).
- Guard: `.github/scripts/check-analytics-build.sh` boots a build (clean environment,
  empty directory, free port) and requires `"PRODUCT_ANALYTICS":true` (an Econumo config
  with no key predates the gate and passes). `ship-dist` runs it on the staged
  linux/amd64 binary before every ship publish, CI and local; the release workflow runs
  it on a locally loaded amd64 image before the multi-arch push.
- Vite: `pnpm dev`/`vite preview` proxy the backend's config, so they send analytics only
  when fronting an official build (accepted: a local backend is unstamped). A build-mode
  check in the SPA was tried and dropped: it could silence an official SPA built with
  `NODE_ENV=development`, which the server-side guard cannot see.
- A local `SHIP_SKIP_BUILD` publish trusts the staged arm64 binary (only amd64 can be
  booted here), and an explicit `make release-binaries ANALYTICS_STAMP=on` stamps on
  request. Both are deliberate operator actions.
- Known limits (accepted): a publish workflow dispatched from a ref older than this change
  runs the old definition and stamps nothing; a release cut from such a ref predates the
  SPA gate, so its analytics still flow. A tab whose config fetch failed and fell back to
  the service worker's older cached copy stays silent until the next reload.
- Regression plan: note the analytics checks need an official build and that a local
  build sends nothing.

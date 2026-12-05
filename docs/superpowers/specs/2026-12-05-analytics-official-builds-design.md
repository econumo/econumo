# Analytics only in official builds

## Why

Every build sends product analytics to Twillingate today: local `go run`, demo servers,
test instances. Those dev builds pollute the product-analytics project. Analytics should
come only from builds GitHub CI publishes through ship.

## Goals / non-goals

- On: binaries built by `publish-release.yml` (docker image and R2 `latest`/`vX.Y.Z`),
  `publish-edge.yml` (R2 `edge`, production) and `publish-dev.yml` (R2 `dev`), plus a
  local `make publish-dev` / `make ship-dist` (also the `dev` channel).
- Off: everything else, including `go run`, `make go-build`, `make release-binaries`,
  `pnpm dev`, the desktop app, and self-hosters building the Dockerfile or binaries
  from source.
- Non-goal: the feedback form (user-initiated, its own `ECONUMO_FEEDBACK` switch) and the
  per-user opt-out stay as they are. The opt-out still applies on top of the build flag.
- Anti-goal: a runtime env var, which a dev box could carry by accident and which
  self-hosters could flip. The decision belongs to the build.

## Approaches

1. **Link-time flag (picked).** `internal/version.Analytics` is stamped `on` through
   `-ldflags -X` in the CI build steps, the Dockerfile (`ECONUMO_ANALYTICS_BUILD` build arg,
   passed only by the release workflow) and `ship-dist`. The server emits `ANALYTICS` in
   `econumo-config.js`; the SPA's `trackEvent` returns early without it. One binary
   carries the decision, matching how version and commit are already stamped.
2. Vite build-time env in the SPA bundle. Rejected: the SPA build and the Go build are
   separate steps, so two places must agree, and the embedded SPA is the same file for
   every build.
3. Runtime env var. Rejected (anti-goal above).

## Design

- `version.Analytics` string, default `""`; `version.AnalyticsEnabled()` is true only
  for `on`.
- `router.Deps.SPAAnalytics` bool → `ANALYTICS` key, always present.
  `web/public/econumo-config.js` fallback: `false`.
- SPA: `analyticsBuild()` in `lib/config.ts` (`ANALYTICS === true`); `trackEvent`
  checks it first, so the SDK is never injected.
- Makefile: `RELEASE_LDFLAGS` appends `-X …version.Analytics=$(ANALYTICS)`;
  `ship-dist: ANALYTICS = on` (target-specific, inherited by `release-binaries`).
- Regression plan: note the analytics checks need an official build and that a local
  build sends nothing.

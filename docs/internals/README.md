# Internals

Feature-level notes for people and AI agents changing the code: invariants, lock orders, limits,
names and error codes that are easy to break. The root `CLAUDE.md` holds the general layout, the
rules for every change and the frozen wire contract; this folder holds the detail per area. The
designs are in `docs/superpowers/specs/`; the user and operator guides are the other files in
`docs/`. Keep a file current in the same PR that changes its area.

| File | Covers |
| --- | --- |
| `api.md` | REST conventions: methods, paths, public routes, read-only allowlist, `Idempotency-Key` |
| `authentication.md` | Tokens, revocation, the credentials fence, provider sign-in |
| `database.md` | Engines, sqlc queries, migrations, datetimes, revisions, sort keys |
| `testing.md` | The test suites and guards |
| `configuration.md` | Non-obvious points of the settings, logging |
| `cli.md` | Management commands |
| `i18n.md` | Catalogues, languages, guards |
| `frontend.md` | SPA layout, runtime config, IndexedDB, offline writes, service worker, app lock, onboarding, CSV import, analytics |
| `mcp-oauth-server.md` | The `/mcp` endpoint and the OAuth 2.1 server for MCP clients |
| `embedded-apps.md` | Embedded apps: server rules, switches, app notifications, SPA |
| `audit-log.md` | The audit log (`audit_events`, the Activity page) |
| `budgets.md` | Budget behaviour, recurring |
| `debts.md` | Debts on budget elements |
| `user-deletion.md` | Mark and wipe |
| `notifications.md` | Low balance warnings, daily reminder, channels |
| `imports.md` | Transaction import: Apple Wallet, SimpleFIN, bridges, pending rows, rules, AI suggestions |
| `ai.md` | AI calls, the data allowlist, icons, switches |
| `publishing-and-deployment.md` | R2 channels, releases, image, desktop app |

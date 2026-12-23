# Audit log

What the audit log (`audit_events`, feature `internal/audit`) records, how rows are attributed,
folded and purged, and where the user reads them (the Activity page). It is not part of the
embedded apps switch. Related: `embedded-apps.md`, `mcp-oauth-server.md`; the per-grant request
ceiling is `ECONUMO_RATE_LIMIT_APP` in `configuration.md`. Tests: `internal/test/audittest`;
i18n keys `audit.subject.*`, `audit.subjects.*`, `audit.verb.*` (guard `i18ntest/audit_keys_test.go`).

**Audit log** (`audit_events`, owned by the `audit` feature, `internal/audit`; the UI calls it
Activity): every request made with an OAuth token that resolves to a grant (embedded apps and
MCP clients, `source` `app`) or with a live personal token, full or ingest (`source` `token`: the token id stands in
for client and grant, its label at request time for the name, no ceiling); never sessions, an app's
`set-app-launcher`, `/oauth/token`, `/oauth/introspect` or a token that does not resolve (expired,
revoked). An assistant connected to an app's own MCP server calls the app, not Econumo, so none of
that is here; what the app then asks Econumo for with its own grant is recorded as the app's.

- The accumulator `internal/shared/activity` is installed by `middleware.Activity` outside
  Recover (a panic is one `failed` row); the auth middleware attributes the request once the
  grant resolves, before the scope gate, the Origin check and the 402. A refusal before
  dispatch, or an app's request to an app-denied route, is the generic `request: denied`; a
  dispatched request keeps its route's action, an app-denied route's too (a personal token's
  "Category: added"). A personal token's admitted request to a route the table gives no
  action is `request: read`/`request: sent` (`activity.Unclassified`), and
  ingest is `import_event: received` (`middleware.TokenRouteAction`). MCP tool calls are recorded by receiving middleware
  (`internal/web/mcp/activity.go`), which also recovers a tool panic for every caller.
- Actions come from `AppAccessRoutes` and `webmcp.AddTool` (guards in apiparity and
  mcpparity). An app's AI calls are subject `ai`, verbs `asked` (`ask-ai`) and `decided`
  (`make-ai-decision`), kind write, naming no resource (so repeats fold into "AI: asked N
  times"); nothing of the prompt, questions or answers is recorded. A provider failure
  (`app_ai_failed`) is an HTTP 400, so it is recorded with outcome `refused` like any other
  400, not `failed`. A row names a resource only when one distinct resource was reported, of the
  action's subject or a transaction, after the OUTERMOST transaction commits
  (`activity.ReportCommitted`); only accounts become links.
- One bounded queue (4096) and one writer, batches of 200, ids minted at flush. Ceiling
  refusals fold in memory into one row per grant and minute. A row naming no resource folds
  with its repeats (same user, source, client or token, grant, subject, verb, kind, outcome
  and minute) into one row with a count (`fold_key` `r|…`: merged in the batch, then by the
  fold key's upsert), for apps and personal tokens alike; a row naming a resource stays one
  per request, and the SPA shows a count above 1 ("Transactions: added 3 times"). Best effort: a crash, a full
  queue or a full fold map loses entries, counted in a once-a-minute WARN; a request never
  waits. Purge after 90 days, on boot and hourly (`audit.Purger`). Rows are each viewer's own history: they
  outlive an uninstalled or deleted app (including one deleted with its owner's user wipe) or a
  deleted token, and go only with their own user.
- `GET /api/v1/audit/get-audit-event-list` is session only (`IsLiveSession`),
  keyset-paged under a watermark, days from `X-Timezone`; SPA (`web/src/features/audit`) at
  `/settings/profile/activity` (Profile → Security, on every install, desktop included; its only
  entry, crumbs Settings > Profile), queries never persisted and cleared by `endAuditSession`.

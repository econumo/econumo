# API conventions

The REST conventions in full: methods, paths, public routes, desktop routes, the read-only
allowlist and `Idempotency-Key`. The frozen wire contract (envelope, 401 messages, encodings) is
in the root `CLAUDE.md`. Which routes an `app` or `read` token may call: `embedded-apps.md` and
`mcp-oauth-server.md`.

- **Two methods**: `GET` for reads, `POST` for every write, deletes included. One POST read:
  `import/list-external-accounts` (the bridge access URL must never reach a query string).
- **Paths**: `/api/v1/{module}/{action}-{subject}`, kebab-case, verb first, lists end in
  `-list` (`get-account-list`, `create-category`, `set-limit`).
- **Auth**: `Authorization: Bearer <token>`. Public routes: login, register, remind-password,
  reset-password, confirm-email, resend-verification-code, `/api/doc`, `/api/doc.json`, and
  the six public `oauth` routes.
- **Desktop routes**: `/api/v1/desktop/*` is mounted only in desktop mode, behind
  `X-Econumo-Desktop-Key` (a per-launch key passed to the window in the URL fragment), checked
  before the body or bearer.
- **Read-only access**: a `readonly` caller gets HTTP 402 on any `POST` outside the
  middleware's allowlist (account security actions, `update-analytics`, `update-ai`,
  `update-ai-suggestions`, `update-number-format`, `update-last-seen-version`, `update-inactivity-period`,
  `request-user-deletion`/`confirm-user-deletion`/`schedule-user-deletion`,
  `delete-connection`, declining or approving a `read` authorization, the app routes
  `approve-app`, `uninstall-app`, `issue-app-code`, `set-app-order`, `move-app`, `set-app-launcher`,
  `set-app-notifications`, `set-app-permissions`, `send-app-notification`,
  `clear-app-notification`; NOT the app-only AI routes `ask-ai` and `make-ai-decision`,
  which answer 402). `GET` is never restricted.
- **App-only routes**: `apps/set-app-launcher`, `send-app-notification`,
  `clear-app-notification`, `ask-ai` and `make-ai-decision` take only an embedded app's own
  token; a session, any PAT, an `mcp` or a redirect-flow `read` token gets the frozen 401
  (`AppOnly` in `middleware.AppAccessRoutes`; `embedded-apps.md`). `scope=ai` (like every
  app permission) is refused with `invalid_scope` in the redirect flow.
- **`Idempotency-Key`** (`internal/web/middleware/idempotency.go`): the SPA sends a UUIDv7 on
  every `POST`. The server checks the table BEFORE the handler and records the key inside the
  request's own DB transaction. A replay answers HTTP 409 with `common.operation_locked` and
  an additive `resourceId`. A non-2xx releases the key unless the handler pinned it
  (`reqctx.PinIdempotency`: create/update/delete-transaction, `set-limit`, accept-suggestion,
  create-account/category/label/payee/tag/currency/recurring, post-recurring, create-comment).
  Those creates ignore a body `id` (the server mints it) and record the new id for the replay's
  `resourceId` (create-budget, clone-budget, folder, envelope and import-rule creates still take
  an entity id from the body); onboarding steps, CSV import chunks and other
  writes with no resource replay without one. Absent key = no guard (MCP, other clients).
- **Errors** are rendered in the caller's language when they carry a catalogue code
  (`internal/shared/errs/codes.go`); code-less errors keep literal English.
- **`GET /health`** (outside `/api`, no token): 200 with `data.database` `true`, or 503 with
  `{"success": false, "message": "", "data": {"database": false}}` when the database does not
  answer within 4 s. The `healthcheck` command looks only at the status and waits 5 s, so the
  ping limit must stay below that.
- Responses are gzipped (`middleware.Compress`) except small or already-compressed bodies.
- The private admin surface returns a real 404 for an unknown user; the public API does not.

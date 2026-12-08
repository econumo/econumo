# Notification test send Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A "Send test" button on each external notification channel (Telegram, and this device's web push), so a user can check that warnings reach them.

**Architecture:** One synchronous route sends a fixed test message through the existing `Sender` of the chosen provider to one of the caller's own destinations, and answers the outcome. It writes nothing: no delivery row, no Inbox entry, no destination state change. The SPA shows the outcome as a toast.

**Tech Stack:** Go (internal/notification, endpoint helpers, ratelimit), React (TelegramRow, PushRow), i18n catalogues.

**Spec:** this document's Design section; the web push spec `docs/superpowers/specs/2026-12-06-web-push-notifications-design.md` is the context (senders, device states, channel-neutral copy).

## Design

- **Route:** `POST /api/v1/notification/send-test-notification`, body `{provider, deviceId?}`. Answer `{result: 'sent'|'unreachable'|'failed'}`.
- **Validation** (exact envelopes, as the generic channel routes): blank provider → the same field error `provider` as `start-channel-link`; `inbox` or an unknown provider → `channelUnsupported()` (fieldless `notification.channel_unsupported`); `webpush` with a blank or malformed `deviceId` → field error `deviceId` ("This value should not be blank." / "This value is not a valid UUID."); `telegram` ignores `deviceId`.
- **Who:** the usual `endpoint.Handle` (full-scope token: session or full PAT; `read`/`ingest`/`mcp` tokens get the frozen 401). Readonly callers may use it (readonly allowlist, like the other notification routes).
- **Order of checks** (nothing before the gate spends quota or makes a provider call):
  1. validation;
  2. sender availability: telegram needs a configured sender whose `SenderInstance()` is known, else `notification.telegram_unavailable`; webpush needs a webpush sender (absent in desktop mode or without a key), else `notification.push_unavailable`;
  3. destination: telegram, the user's telegram destination verified under that instance; webpush, the requested id picked from `Destinations(ctx, userID, webpush)` (the caller's own rows only, never a lookup by id across users) with `deviceState` `active`. Missing, foreign, wrong provider, corrupt, signed out, expired, repair, other key, or a link under another bot → identical new `notification.test_not_connected`. Storage errors go through `deviceStorageError`;
  4. the gate: an in-memory map in the Service under one mutex, reading `s.clock`: at most one test in flight per user (refused with `Retry-After: 5`), and at least 5 s between two tests to the same destination (refused with the seconds left). A test answered retry-after pushes that destination's next allowed start to `max(5 s, retry-after)`. Idle entries (nothing in flight, spacing passed) are pruned on access. Refusals use `errs.NewTooManyRequestsRetryAfter`, the frozen 429 envelope and header;
  5. `Allow` + atomic `Reserve` on scope `notification-test`, limit 10 per window (15 min), IP-exempt; on refusal the gate entry is released.
- **No transaction.** The route writes no data. The idempotency middleware records the key after a 2xx on its no-transaction path. So a sequential replay answers the frozen 409, and a replay overlapping the send meets the in-flight gate (429). Either way there is one provider call per key.
- Telegram's own flood limit is not shared with the worker: a test answered retry-after reports `failed`; the worker's next send meets the same limit and backs off as today. The per-destination spacing keeps a test at most one message per 5 s per chat.
- **Message** (user's stored language, `s.language`; no financial data; ignores the notification hours and the low balance switch, since the user asked for it now):
  - keys `notifications.test.title` = "Test notification", `notifications.test.message` = "This is a test notification from Econumo.";
  - Telegram: the message text;
  - web push: `PushContent{Tag: "econumo-test-" + a new UUIDv7 per test, Title: test.title, Body: test.message, URL: "/settings/profile/notifications", Expires: now+10 min}`, `Deadline` = `Lifetime` = now+10 min.
- **Send:** synchronously through `s.senders[provider].Send`, context timeout 10 s, holding no lock or transaction (the gate's mutex is released before sending).
- **Outcome:** `nil` → `sent`; `ErrSendGone` / `ErrSendForbidden` → `unreachable`; anything else → `failed`. A non-`sent` outcome logs one WARN, static message `notification test send failed`, fields `provider`, `destination_id`, `err_type`, and `http_status` when the error implements `SendStatus` (same extraction as the dispatcher). No notification, delivery or destination data is written (only the idempotency key, as for any 2xx POST).
- **SPA:**
  - `sendTestNotification(body, auth?)`: the webpush branch passes the token captured with the displayed channel as `pushToken` (the Task 9 guard: same token, same origin) and a client timeout of 20000 ms; telegram is an ordinary call with the same timeout. `useSendTestNotification` mutation; a completion after a session switch (token no longer current) shows no toast and fires no metric; a client timeout shows the "Couldn't confirm" toast; a 401 on the guarded call shows no toast (the session is gone; ordinary requests sign out).
  - TelegramRow: a ghost "Send test" beside Disconnect while `connected && !reconnectNeeded`; the server answers `telegram_unavailable` when the bot identity is not known.
  - PushRow: "Send test" on this device's line while it is On, with no pending enrolment, no pending removal (`useThisDevice` gains `pendingRemoval`) and `Notification.permission === 'granted'`; and beside every other listed device whose state is `active` (each sends its own `deviceId`). Disabled while the device is busy or that row is being removed.
  - Toasts: `sent` → "Test sent. It should arrive in a few seconds."; `unreachable` → Telegram "Telegram can't reach you. Check that you haven't blocked the bot." / push "That device can't be reached. Turn push off and on again on that device."; `failed` → "Couldn't confirm the test was delivered. Try again later."; an error answer (429, not connected, unavailable) shows the server's message as other notification errors do, and a `test_not_connected` answer refreshes the channel.
  - Disabled offline (`useOnline`) and while the mutation is pending.
  - Metric `NOTIFICATION_TEST_SENT: 'appNotificationTestSent'` with `{provider}` on `sent` only.

## Global Constraints

- Frozen envelope and error rendering; the new code is in `errs.AllCodes` and every catalogue's `errors` namespace.
- Every catalogue (11) carries every new key; `en` is the reference; registers: de Sie, nl u, fr vous, pt European.
- Channel-neutral copy outside a channel's own row; the test message itself is neutral ("This is a test notification from Econumo.").
- Logging: static messages, ids only, no endpoint, chat id, key or text.
- No comments restating code; Swagger block on the handler; apiparity scenario + regenerated golden (`UPDATE_GOLDEN=1`, inspect the diff).
- `docs/regression-test-plan.md` gets the items; analytics key fired at the success point.

## Review Focus

1. A test for another user's device id, a Telegram row id, or a corrupt foreign row answers exactly like a missing device (no existence or state leak, no storage error).
2. A test to a device that is signed out, expired, needs repair, or was enrolled under another VAPID key is refused as not connected and sends nothing.
3. A hung push service or Telegram API answers `failed` within the 10 s server bound (the client waits 20 s) and never blocks other requests or the worker (no lock held while sending).
4. Ten tests in a window, then the 429; two tests to one destination within 5 s, or two at once, → the second gets the 429; Telegram then push right away both go out; limits are per user, not shared; a refused or misconfigured request spends no quota.
5. Desktop mode or a server without the key: webpush answers `notification.push_unavailable` and sends nothing.

---

### Task 1: Server route

**Files:**
- Create: `internal/notification/test_send.go`, `internal/notification/test_send_test.go`
- Modify: `internal/model/notification_dto.go` (request with `Validate()`, result), `internal/notification/api/*.go` (handler + Swagger + route), `internal/notification/ports.go` or `usecase.go` (rate-limiter port), `internal/server/server.go` (limit `notification-test: 10`, IP-exempt, wiring), `internal/server/idempotency_test.go`, `internal/web/middleware/auth.go` (readonly allowlist), `internal/shared/errs/codes.go`, `locales/*.json` (`errors.notification.test_not_connected`, `notifications.test.title`, `notifications.test.message`), `internal/test/apiparity` (scenario, golden), the committed OpenAPI docs (`make swagger`)

**Interfaces:**
- Consumes: `channelUnsupported()`, `deviceState`, `deviceStorageError`, `SendStatus`, `errs.NewTooManyRequestsRetryAfter`, the `Sender`s, the limiter (`Allow`, `Reserve`, `Release`).
- Produces: `func (s *Service) SendTest(ctx context.Context, userID vo.Id, req model.SendTestNotificationRequest) (model.SendTestNotificationResult, error)`; `model.SendTestNotificationRequest{Provider, DeviceId string}`; `model.SendTestNotificationResult{Result string}` with constants `TestSent = "sent"`, `TestUnreachable = "unreachable"`, `TestFailed = "failed"`; `errs.CodeNotificationTestNotConnected`.

- [ ] **Step 1: Failing tests** (`test_send_test.go`):
  - telegram connected under the current known bot → the fake receives exactly the Russian `notifications.test.message` for a Russian user; result `sent`; no notification, delivery or destination row changed.
  - telegram: bot identity not known yet → `notification.telegram_unavailable`; no telegram sender → `notification.telegram_unavailable`; link verified under another bot → `notification.test_not_connected`; a polling conflict with a matching known bot → still `sent`.
  - webpush active device → one push; decode the payload with the package's existing `payload` helper: `tag` starts with `econumo-test-` and differs between two tests, localized title and body (non-English user), `url: "/settings/profile/notifications"`, `expires` = now+600 s (Unix), deadline now+10 min.
  - webpush: missing id, another user's device, a Telegram row's id, a corrupt foreign row, signed out, expired, repair, other VAPID instance → identical error body `notification.test_not_connected`, zero sends.
  - send answers gone / forbidden → `unreachable`; temporary / retry-after / unknown / permanent → `failed`; the destination row is byte-identical afterwards; exactly one WARN with `provider`, `destination_id`, `err_type`, plus `http_status` for a push status error; sentinel endpoint, key, chat id and text never appear in logs or the response.
  - a sender that blocks until `ctx.Done()` → `failed`, and its context deadline is ≤ 10 s from the call.
  - no webpush sender (desktop, or no key) → `notification.push_unavailable`.
  - limits (on the test clock): 11th test in a window → rate-limit error; a second test to the same destination within 5 s → 429 with the seconds left, and allowed after 5 s; a test to another destination right away → allowed; two overlapping tests of one user → the second 429; a retry-after answer of 30 s → the next test to that destination refused for 30 s; validation, unavailable and not-connected answers spend no `Reserve` quota; another user unaffected.
  - validation envelopes exactly as the Design section (a telegram `deviceId` is ignored).
  - in `internal/server/idempotency_test.go` (real top-level transactions): a test answered `sent`, then a replay with the same `Idempotency-Key` → the frozen 409 and still one provider call; a request with a second key while a blocked send is in flight → 429 with `Retry-After`.
- [ ] **Step 2-4:** `go test ./internal/notification/...` FAIL → implement → PASS.
- [ ] **Step 5:** `make swagger` first; then apiparity scenarios for the route, each call that reaches the gate in its own scenario or by its own seeded user (the harness clock is frozen): sent (telegram), sent (webpush), not connected, unsupported provider, validation, a readonly account with a full token (allowed), a full-scope PAT (allowed), a read-scoped token (401), and a deterministic 429 from two calls to one destination in one scenario (apiparity pins status and body; the `Retry-After` header is asserted in the server test); `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, inspect the diff; `go test ./internal/test/i18ntest/ ./internal/test/archtest/ ./internal/web/...`; gofmt, vet.
- [ ] **Step 6: Commit** `feat: Send a test notification to a channel`.

### Task 2: Send test buttons

**Files:**
- Modify: `web/src/api/dto/notification.ts`, `web/src/api/notification.ts`, `web/src/features/notifications/queries.ts`, `TelegramRow.tsx`, `PushRow.tsx`, `push/useThisDevice.ts` (+ tests), `web/src/lib/metrics.ts`, `locales/*.json` (`notifications.settings.send_test` "Send test", `test_sent`, `test_unreachable_telegram`, `test_unreachable_push`, `test_failed`, with the Design section's English text), `docs/regression-test-plan.md`

**Interfaces:**
- Consumes: Task 1's route and result values.
- Produces: `sendTestNotification(body: {provider: 'telegram'|'webpush'; deviceId?: string}, auth?: PushAuth): Promise<{result: 'sent'|'unreachable'|'failed'}>` (auth required for webpush); `useSendTestNotification()`.

- [ ] **Step 1: Failing tests:** Telegram row connected → "Send test" visible, also during a polling conflict (`checking`); hidden while not connected or reconnect needed; click → request `{provider:'telegram'}`, toast per result; push row On → "Send test" sends `{provider:'webpush', deviceId: remembered}` with `Bearer <captured token>`; hidden with a pending enrolment, a pending removal, or permission not granted; disabled while busy; another listed `active` device has its own "Send test" sending its id, a non-active one has none; a token swap before interception → no request, and a completion after a session switch → no toast, no metric; `test_not_connected` refreshes the push channel; a client timeout → "Couldn't confirm" toast; a 401 on the push test → no toast; both disabled offline and while pending; metric with `{provider}` only on `sent`; `metrics-coverage.test.ts` and `offline-coverage.test.ts` pass.
- [ ] **Step 2-4:** `cd web && pnpm vitest run src/features/notifications src/api src/lib && pnpm exec tsc -b && pnpm lint`; `go test ./internal/test/i18ntest/`.
- [ ] **Step 5:** regression items: Telegram Send test arrives, titled as a test, outside the notification hours and with the low balance switch off; push Send test on this device arrives (📱), twice in a row shows twice; Send test on another listed device arrives there; blocked bot → "can't reach you" toast; offline → disabled; a second test to the same destination within 5 s and the 11th within 15 min → "Too many attempts".
- [ ] **Step 6: Commit** `feat: Send test buttons on Telegram and push`.

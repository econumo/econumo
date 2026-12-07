# Web Push Notifications Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a `webpush` low-balance delivery channel (per device, cloud default) and let an installation offer several channels at once, each configured by its own environment variables.

**Architecture:** A stdlib Web Push client (`internal/infra/webpush`: RFC 8291 encryption, RFC 8292 VAPID, endpoint allowlist, checked transport) becomes a second `Sender` of `internal/notification`, whose single-provider assumptions (one `provider`, one dispatch pass, Telegram error sentinels) are generalised. Push devices are `notification_destinations` rows (no schema change) bound to the session that enrolled them; the server renders the generic text for devices that report App lock. The SPA gets a push module (enrol, repair, cleanup under one Web Lock), a settings row, a one-time prompt, and service-worker `push`/`notificationclick` handlers.

**Tech Stack:** Go 1.27 stdlib (`crypto/ecdh`, `crypto/ecdsa`, `crypto/hkdf`, `crypto/aes`, `crypto/cipher`, `net/http`), sqlc (sqlite + pgsql), React 19 + TanStack Query + vitest, service worker (`web/sw/sw.js`).

**Spec:** `docs/superpowers/specs/2026-12-06-web-push-notifications-design.md` (builds on `docs/superpowers/specs/2026-12-04-low-balance-notifications-design.md`). Read both before any task.

## Global Constraints

- Go: run with `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go` (go is not on PATH).
- Env vars: `ECONUMO_NOTIFY_TELEGRAM_TOKEN`, `ECONUMO_NOTIFY_WEBPUSH_KEY`; a set `ECONUMO_NOTIFY_URL` fails boot with exactly `ECONUMO_NOTIFY_URL was replaced by ECONUMO_NOTIFY_TELEGRAM_TOKEN`. No config error repeats a value.
- Provider constant `model.ProviderWebPush = "webpush"`; channel kind `model.ChannelKindDevice = "device"`.
- Endpoint host allowlist (DNS-label suffix match): `fcm.googleapis.com`, `push.services.mozilla.com`, `push.apple.com`, `notify.windows.com`.
- Limits: 10 push devices per user; payload JSON ≤ 3,000 bytes; record size 4096; JWT `exp` now+12h, reused until 1 h before expiry; HTTP timeout 15 s; response body read ≤ 4 KiB; TTL floor 60 s; inactive devices deleted after 90 days; `failures >= 3` = repair.
- Device states (wire strings): `active`, `signedOut`, `expired`, `repair`. `add-channel-device` results: `ok`, `keyChanged`, `taken`, `replacedGone`. `update-channel-device` results: `ok`, `notBound`, `gone`.
- Never log or return an endpoint, `p256dh`, `auth`, the VAPID private key, a payload or a device label; tests use sentinel values and assert absence from logs/errors/responses.
- Channel order in `get-settings`: inbox, webpush, telegram. Push is never listed in desktop mode.
- Copy is channel-neutral outside a channel's own row; every new key in all 11 `locales/*.json` (`en` reference; de Sie, nl u, fr vous, pt European).
- Repo rules (CLAUDE.md): comments only for non-obvious why; regenerate swagger (`make swagger`) and goldens (`UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`) and inspect diffs; `.sql` files ASCII-only; new write controls read `useOnline`; new user actions fire a `METRICS` key.
- Local test runs: only the unit tests and typecheck for what a task changed; the full suites run in CI.

## Review Focus

1. **Shared browser, two users** — user A turns push on, signs out (explicitly, by forced 401, or by B signing in from another tab); B signs in. Expected: no push with A's details ever reaches the browser, and B's own enrolment does not fail permanently. Pinned in Task 10 (`cleanupPushFor` and rule 1 tests), Task 11 (401/`setToken`/LogoutPage tests) and Task 6 (`taken`/same-user replacement tests).
2. **App lock turned on with push enabled, offline** — expected: the browser subscription is dropped at once; after reconnect the device re-enrols with `hideDetails: true`; no detailed payload is ever rendered for it. Pinned in Task 10 (`onAppLockChanged` tests), Task 11 (AppLockPage awaits) and Task 5 (generic payload for `hideDetails`).
3. **Key rotation** — operator changes `ECONUMO_NOTIFY_WEBPUSH_KEY`. Expected: old devices show `repair`, are not sent to, and repair on next app start without a prompt. Pinned in Task 5 (instance mismatch skip) and Task 10 (rule 3, key differs).
4. **Telegram still unknown (no `getMe` yet) while push is configured** — expected: push deliveries flow; Telegram deliveries wait. Pinned in Task 4 (per-sender loops test).
5. **A damaged push row** (undecodable `data`) — expected: settings still load, the device is listed as `repair` and removable, other channels unaffected. Pinned in Task 4 (promotion refs) and Task 6 (listing/removal test).

---

### Task 1: Per-channel configuration

**Files:**
- Modify: `internal/config/notify.go`, `internal/config/config.go` (field `Notify`, `ApplyDesktopMode`), `internal/config/config_test.go`, `cmd/econumo/main_test.go`, `internal/server/server.go` (reads `cfg.Notify.TelegramToken`)
- Modify docs: `docs/full.env.example`, `.env.example` (only if it mentions `ECONUMO_NOTIFY_URL`), `docs/telegram-setup.md`, `CLAUDE.md` (Configuration bullet for `ECONUMO_NOTIFY_URL` → the two variables; Low balance section mentions of `ECONUMO_NOTIFY_URL`)
- Create: `docs/webpush-setup.md`

**Interfaces:**
- Produces:
  ```go
  type Notify struct {
      TelegramToken string
      WebPushKey    *ecdsa.PrivateKey // nil = push off
  }
  func (n Notify) Telegram() bool
  func (n Notify) WebPush() bool
  func ParseWebPushKey(raw string) (*ecdsa.PrivateKey, error) // base64url (no padding) 32-byte P-256 scalar; also validated with ecdh.P256().NewPrivateKey
  ```
  (`ParseWebPushKey` lives in `internal/config` so boot can validate; `internal/infra/webpush` receives the parsed key.)

- [ ] **Step 1: Write failing tests** in `config_test.go`, replacing `TestLoad_NotifyURL`:
  - `TestLoad_NotifyTelegramToken`: valid `123:abc_DEF` → `Notify.TelegramToken == "123:abc_DEF"`; malformed (`abc`, `123:`) → error containing `ECONUMO_NOTIFY_TELEGRAM_TOKEN` and not containing the value.
  - `TestLoad_NotifyURLRemoved`: `ECONUMO_NOTIFY_URL=telegram://1:x@telegram` → error exactly `ECONUMO_NOTIFY_URL was replaced by ECONUMO_NOTIFY_TELEGRAM_TOKEN` (and not containing `1:x`).
  - `TestLoad_NotifyWebPushKey`: with `ECONUMO_URL=https://app.example.test` and a key generated in the test (`ecdh.P256().GenerateKey`, encode `Bytes()` base64url) → `Notify.WebPush()` true and the parsed key's public point equals the generated one; with `ECONUMO_URL` empty or `http://x` → error naming both `ECONUMO_NOTIFY_WEBPUSH_KEY` and `ECONUMO_URL`; with `ECONUMO_URL=https://u:p@x` or a path `https://x/app` → same error; malformed key (`zz`, 31 bytes, zero scalar) → error naming the variable, without the value.
  - `TestApplyDesktopMode_ClearsWebPush`: desktop mode → `Notify.WebPushKey == nil`.
  - Update `cmd/econumo/main_test.go` to use `ECONUMO_NOTIFY_TELEGRAM_TOKEN` (keep its sentinel-not-logged assertion).
- [ ] **Step 2: Run** `go test ./internal/config/ ./cmd/econumo/` → FAIL.
- [ ] **Step 3: Implement.** Delete `parseNotifyURL`/`parseNotifyTelegram`; keep `telegramTokenRe` and `parseNotifyCheckInterval`. HTTPS-origin check: scheme `https`, no userinfo, path empty or `/`, no query/fragment.
- [ ] **Step 4: Update callers** (`server.go`: `cfg.Notify.Telegram()` / `cfg.Notify.TelegramToken` keep working) and docs. `docs/webpush-setup.md`: what push needs (https `ECONUMO_URL`), `econumo notify:webpush-key` (Task 3), setting the variable, that rotating the key makes devices re-enrol on their next start, that the desktop app never offers push. `docs/full.env.example`: both variables commented with one-line explanations.
- [ ] **Step 5: Run** `go test ./internal/config/ ./cmd/econumo/` and `go build ./...` → PASS.
- [ ] **Step 6: Commit** `feat: Per-channel notification configuration`.

### Task 2: Web Push crypto and VAPID (`internal/infra/webpush`)

**Files:**
- Create: `internal/infra/webpush/encrypt.go`, `internal/infra/webpush/vapid.go`, `internal/infra/webpush/keys.go`, `internal/infra/webpush/encrypt_test.go`, `internal/infra/webpush/vapid_test.go`

**Interfaces:**
- Produces:
  ```go
  // Encrypt seals plaintext for one subscription as a single RFC 8188 aes128gcm record (RFC 8291).
  func Encrypt(plaintext []byte, uaPublic *ecdh.PublicKey, authSecret []byte, rnd io.Reader) ([]byte, error)
  func ParseSubscriptionKeys(p256dhB64, authB64 string) (*ecdh.PublicKey, []byte, error) // base64url, padding tolerated; auth exactly 16 bytes; point via ecdh.P256().NewPublicKey
  func PublicKeyB64(k *ecdsa.PrivateKey) string                 // base64url uncompressed point (65 bytes)
  func SenderInstance(k *ecdsa.PrivateKey) string               // "v1:" + base64url(sha256(pub))[:16]
  func GenerateKey() (privB64, pubB64 string, err error)
  type Signer struct{ /* key, subject, clock, cache per audience */ }
  func NewSigner(k *ecdsa.PrivateKey, subject string, now func() time.Time) *Signer
  func (s *Signer) Authorization(audience string) (string, error) // "vapid t=<jwt>, k=<pub>"
  ```
- `Encrypt` takes `rnd` so the RFC vector can inject the ephemeral key and salt: it reads 16 salt bytes, then the ephemeral key via `ecdh.P256().GenerateKey(rnd)`. For the RFC test, write a test helper reader that yields the appendix A salt, and use an internal `encryptWith(plaintext, uaPublic, auth, asPriv *ecdh.PrivateKey, salt []byte)` that `Encrypt` wraps.

- [ ] **Step 1: Write failing tests.**
  - `TestEncrypt_RFC8291AppendixA`: inputs from RFC 8291 appendix A (plaintext "When I grow up, I want to be a watermelon", the UA key pair, auth secret, AS key pair, salt); assert the intermediate values (`ecdh_secret`, `PRK_key`, `IKM`, `PRK`, `CEK`, `NONCE`) via an internal `deriveKeys` and the exact final body bytes from the appendix (record size 4096, keyid = AS public key).
  - `TestEncrypt_RoundTrip`: a test-only decryptor (in the test file) opens `Encrypt`'s output with the UA private key and recovers plaintext; last plaintext byte before padding is `0x02`; two calls produce different salts and ephemeral keys.
  - `TestParseSubscriptionKeys`: a point not on the curve, 64-byte point, 15/17-byte auth → error; valid → ok.
  - `TestSigner_JWT`: header `{"typ":"JWT","alg":"ES256"}`; claims `aud` = given audience, `sub` = subject, `exp` = now+12h; signature is 64 bytes raw `r||s` and verifies with `ecdsa.Verify`; `k=` equals `PublicKeyB64`; the same audience within 11 h returns the identical token; at now+11h01m returns a new one; a different audience returns a different token.
  - `TestSenderInstance`: stable for one key, differs for another, prefix `v1:`, length 19.
- [ ] **Step 2: Run** `go test ./internal/infra/webpush/` → FAIL.
- [ ] **Step 3: Implement.** HKDF via `crypto/hkdf` exactly as RFC 8291 §3.3/§3.4 and RFC 8188 §2.2 (`"WebPush: info\x00" || ua_public || as_public`, `"Content-Encoding: aes128gcm\x00"`, `"Content-Encoding: nonce\x00"`). Header: salt(16) || rs(uint32 BE, 4096) || idlen(1, 65) || keyid(65).
- [ ] **Step 4: Run** → PASS. **Step 5: Commit** `feat: Web Push encryption and VAPID signing on the standard library`.

### Task 3: Endpoint validation, push HTTP client, CLI key command

**Files:**
- Create: `internal/infra/webpush/endpoint.go`, `internal/infra/webpush/client.go`, `internal/infra/webpush/errors.go`, `internal/infra/webpush/fake.go`, tests `endpoint_test.go`, `client_test.go`
- Modify: `internal/cli/` (register `notify:webpush-key`; find the command table next to `token:purge`), its test

**Interfaces:**
- Consumes: Task 2 (`Encrypt`, `Signer`).
- Produces:
  ```go
  func NormalizeEndpoint(raw string) (string, error) // allowlist, https, no userinfo/fragment, port absent|443, host lower-cased, ":443" dropped, path+query verbatim
  func Audience(endpoint string) string               // "https://" + host
  type Message struct {
      Endpoint string; P256dh *ecdh.PublicKey; Auth []byte
      Payload []byte; TTL int; // seconds
  }
  type Client interface{ Send(ctx context.Context, m Message) error }
  func New(signer *Signer, httpClient *http.Client) Client // nil httpClient = the checked transport
  var ErrPermanent, ErrTemporary, ErrUnknown, ErrGone error
  var ErrForbidden error // wraps ErrPermanent: a 403, counted against the device
  type RetryAfterError struct{ After time.Duration } // wraps ErrTemporary
  type Fake struct{ /* records messages; Result func(Message) error */ } // test double implementing Client
  ```
- Headers: `Content-Encoding: aes128gcm`, `Content-Type: application/octet-stream`, `TTL`, `Urgency: high`, `Authorization` from `Signer.Authorization(Audience(endpoint))`. No `Topic`.

- [ ] **Step 1: Write failing tests.**
  - `TestNormalizeEndpoint`: accept `https://fcm.googleapis.com/fcm/send/abc`, `https://web.push.apple.com/QK?x=1`, `https://wns2-par02p.notify.windows.com/w/?token=a`, `https://updates.push.services.mozilla.com:443/wpush/v2/x` (→ port dropped), `HTTPS://FCM.GOOGLEAPIS.COM/x` (→ lower host, path kept); reject `http://fcm.googleapis.com/x`, `https://evilfcm.googleapis.com.attacker.test/x`, `https://xfcm.googleapis.com/x` (not label boundary), `https://u:p@fcm.googleapis.com/x`, `https://fcm.googleapis.com:8443/x`, `https://fcm.googleapis.com/x#f`, `https://127.0.0.1/x`, `/relative`.
  - `TestClient_Classification` with an `httptest.NewTLSServer` and a `New(signer, server.Client())` client (allowlist bypassed at this layer: `Send` does not re-validate; normalization happens at enrolment): 201/200/202 → nil; 204 → `ErrUnknown`; 404, 410 → `ErrGone`; 429 with `Retry-After: 30` → `*RetryAfterError{30s}`; 429 with HTTP-date → duration until then; 503 with `Retry-After` → `RetryAfterError`; 503 without → `ErrUnknown`; 500/502/504/408 → `ErrUnknown`; 403 → `ErrForbidden` (and `errors.Is(err, ErrPermanent)`); 400/401/413/418 → `ErrPermanent`; a 301 → `ErrPermanent` (no redirect followed); request carries the headers above, TTL value, and a body decryptable by the Task 2 test decryptor.
  - `TestClient_TransportFailures`: a server closed before dialing (refused) → `ErrTemporary`; a handler that sleeps past a 100 ms client timeout after reading the body → `ErrUnknown`.
  - `TestClient_ErrorsCarryNoSecrets`: every returned error's `Error()` contains none of the endpoint, path token, auth or key.
  - `TestCheckedDial_RefusesPrivate`: the default transport's dialer refuses `127.0.0.1`, `10.0.0.1`, `::1` with `ErrTemporary`.
  - CLI: `notify:webpush-key` prints two lines `Private key: <b64>` / `Public key: <b64>`, the private one parses with `config.ParseWebPushKey`, and nothing goes to the logger.
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement.** Default transport: clone `http.DefaultTransport`, `Proxy: nil`, `DialContext` that resolves and refuses non-public IPs — reuse the address check from `internal/imports/simplefin/client.go` (move the IP predicate into a small shared helper only if it is unexported there; otherwise copy with a pointer comment). `CheckRedirect` returns `http.ErrUseLastResponse`. Body drained with `io.LimitReader(resp.Body, 4096)`. Map net errors: dial/DNS/TLS-handshake before write → `ErrTemporary`; anything after the request was written (use `httptrace.WroteRequest`) → `ErrUnknown`.
- [ ] **Step 4: Run** → PASS. **Step 5: Commit** `feat: Push endpoint allowlist, checked push client and notify:webpush-key`.

### Task 4: Generalise delivery to several providers

**Files:**
- Create: `internal/notification/senderr.go`
- Modify: `internal/notification/usecase.go`, `dispatch.go`, `reconcile.go` (`createDeliveries`), `sender.go`, `sender_telegram.go`, `worker.go`, `repository.go`, `repo/destination.go`, `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql` (+ `sqlc generate`), tests `dispatch_test.go`, `multidest_test.go`, `worker_test.go`, `fakes_test.go`

**Interfaces:**
- Produces:
  ```go
  // senderr.go: provider-neutral outcome classes every Sender returns
  var ErrSendPermanent, ErrSendTemporary, ErrSendUnknown, ErrSendGone error
  var ErrSendForbidden error // wraps ErrSendPermanent; counts against a push device
  type SendRetryAfter struct{ After time.Duration } // wraps ErrSendTemporary
  // repository.go
  type DestinationRef struct{ ID vo.Id; Provider string }
  DestinationRepository.DestinationRefs(ctx, userID vo.Id, providers []string) ([]DestinationRef, error) // no data decode
  // usecase.go
  func (s *Service) Providers() []string          // offered providers in fixed order: webpush, telegram
  func (s *Service) DispatchOnce(ctx context.Context, provider string, now time.Time, fence func(context.Context) error) error
  // sender.go: the job a sender receives
  type Recipient struct {
      UserID, DestinationID vo.Id; Provider, Address, SenderInstanceID string
      Data model.DestinationData // decoded for the claimed destination only
  }
  type Message struct {
      Text string               // telegram
      Push *PushContent         // webpush (Task 5)
      Deadline time.Time        // earlier of window close today and activatedAt+24h (Task 5 fills)
  }
  ```
- `telegramSender.Send` maps `telegram.ErrBlocked→ErrSendGone`, `ErrPermanent→ErrSendPermanent`, `ErrTemporary→ErrSendTemporary`, `*telegram.RetryAfterError→SendRetryAfter`, anything else → `ErrSendUnknown`.
- `dispatchOne` switches on the neutral classes. `gone`: Telegram removes the destination (unchanged); providers in `markExpiredOnGone` (`webpush`) call `destinations.MarkExpired(ctx, id)` (Task 5 adds it; here leave a provider hook `s.onGone(ctx, dest)`).
- `recordOutcome`: when `FinishDelivery` returns `ErrClaimLost`, log and RETURN nil (no destination effect).
- Worker `hold` starts one `dispatchLoop(provider)` per `svc.Providers()`; `ErrBotUnknown` only idles that loop; maintenance (`ExpireClaims` scoped to the provider, `retryOutcomes` filtered to the provider) runs before the instance check.
- `createDeliveries` uses `DestinationRefs(userID, s.Providers())`.
- `DueDeliveries` already takes a provider; add `ExpireClaims(ctx, provider, now)`.

- [ ] **Step 1: Write failing tests.**
  - `multidest_test.go` `TestPromotion_DeliversToEveryOfferedProvider`: a user with one Telegram destination and two webpush destinations (inserted directly in the fake repo), both providers offered → promotion creates 3 deliveries; with only Telegram offered → 1.
  - `TestPromotion_DoesNotDecodeData`: a destination whose stored data is invalid JSON → promotion still activates the warning and creates its delivery (use the sqlite repo integration test in `repo/destination_integration_test.go` for `DestinationRefs`).
  - `worker_test.go` `TestWorker_PushFlowsWhileTelegramUnknown`: Telegram sender with instance unknown, a fake push sender known → the push delivery is sent within one dispatch tick; the Telegram one stays pending.
  - `dispatch_test.go` `TestRecordOutcome_LostClaimTouchesNoDestination`: a `gone` outcome whose claim was taken over → destination still present, delivery row unchanged.
  - Existing Telegram dispatch tests keep passing after the error mapping (update fakes to return the telegram sentinels; assertions unchanged).
- [ ] **Step 2: Run** `go test ./internal/notification/...` → FAIL.
- [ ] **Step 3: Implement** as in Interfaces. `Deps` gains `WebPush webpush.Client`, `WebPushKey *ecdsa.PrivateKey` (nil = off) — wired in Task 5; here `Providers()` returns telegram only when its client is set.
- [ ] **Step 4: Run** `go test ./internal/notification/... ./internal/server/...` → PASS; `go vet ./internal/notification/...`.
- [ ] **Step 5: Commit** `refactor: Deliver low balance warnings through every offered provider`.

### Task 5: The web push sender and its claim checks

**Files:**
- Create: `internal/notification/sender_webpush.go`, `internal/notification/push_payload.go`, tests `sender_webpush_test.go`, `push_payload_test.go`
- Modify: `internal/model/notification.go` (`ProviderWebPush`, `DestinationData` fields), `internal/notification/dispatch.go` (`prepare`), `usecase.go` (`Deps`), `repo/destination.go` (+ queries: `MarkExpired`, `BumpFailures`, `ResetFailures`), `internal/server/server.go` (wire client + key), `locales/*.json` (`notifications.push.*`)

**Interfaces:**
- Consumes: Task 3 `webpush.Client`, `webpush.ParseSubscriptionKeys`, `webpush.SenderInstance`; Task 4 neutral errors.
- Produces:
  ```go
  // model
  const ProviderWebPush = "webpush"
  type DestinationData struct {
      P256dh string `json:"p256dh,omitempty"`; Auth string `json:"auth,omitempty"`
      SessionID string `json:"sessionId,omitempty"`; HideDetails bool `json:"hideDetails,omitempty"`
      Failures int `json:"failures,omitempty"`; Expired bool `json:"expired,omitempty"`
      InactiveSince *time.Time `json:"inactiveSince,omitempty"`
  }
  // push_payload.go
  type PushContent struct{ Tag, Title, Body, URL string; Expires int64 }
  func RenderPush(lang string, f MessageFacts, notificationID, accountID vo.Id, hide bool, expires time.Time) []byte // JSON, v:1, ≤3000 bytes (drops body only on the full variant if over)
  func pushTTL(now, deadline time.Time) (seconds int, ok bool) // floor(deadline-now); ok=false under 60
  // UserFacts gains nothing new: PresenterIsLiveSession(ctx, userID, tokenID) is reused for the session check
  ```
- `prepare` (webpush only), after the existing destination checks: skip with reason `"signedOut"` if `!PresenterIsLiveSession(userID, data.SessionID)`; `"expired"` if `data.Expired`; `"repair"` if `data.Failures >= 3`; `"instance"` on instance mismatch (existing); undecodable data → `FinishDelivery` failed `"data"`. Deadline = min(window close today in `view.loc` at hour `view.to`, `ActivatedAt+24h`); `pushTTL` not ok → `wait(nextWindowCheck(view, now))`. Full payload: title `t(notifications.push.title)`, body = `RenderLowBalance(lang, facts, "")`, url `/account/<accountId>`; generic (`HideDetails`): title `t(notifications.push.generic_title)`, body `t(notifications.push.generic_body)`, url `/`.
- Outcomes (webpush): sent → `ResetFailures` if `Failures>0`; `ErrSendGone` → `MarkExpired`; `ErrSendForbidden` → `BumpFailures`; other permanent → WARN log `status class` only; all in the fenced outcome transaction, conditioned on the delivery's destination id.
- `webpushSender.SenderInstance()` returns `webpush.SenderInstance(key), true`; `Send` parses keys and calls the client with `TTL` from the job.
- Locale keys (all 11): `notifications.push.title` "Low balance", `notifications.push.generic_title` "Econumo", `notifications.push.generic_body` "An account can't cover an upcoming payment."

- [ ] **Step 1: Write failing tests** (`sender_webpush_test.go` with `webpush.Fake`):
  - `TestPush_FullPayload`: device without `HideDetails` → decrypted-free check on the `Fake`'s recorded `Payload`: JSON has `v:1`, `tag` = notification id, `title` "Low balance", `body` contains the account name and needed amount, `url` = `/account/<id>`, `expires` = deadline unix.
  - `TestPush_GenericPayloadWhenHideDetails`: body is the generic text, no account name or amount anywhere in the payload, `url` `/`.
  - `TestPush_SkipsSignedOutSession`, `TestPush_SkipsExpired`, `TestPush_SkipsRepair`, `TestPush_SkipsOtherInstance` → delivery `skipped` with the reason, `Fake` saw nothing.
  - `TestPush_TTL`: at 21:59:30 with window to 22 → no send, delivery waits; at 21:00 → TTL 3600; activated 23h30m ago at 10:00 → TTL 1800.
  - `TestPush_Outcomes`: Fake returns `webpush.ErrGone` → delivery failed, destination `Expired` true; `ErrForbidden` ×3 → `Failures` 3 (state repair); then a sent → `Failures` 0; `ErrUnknown` → delivery `unknown`, not retried; `RetryAfterError{2m}` → pending at now+2m.
  - `TestPush_DamagedDataFailsOnlyThatDelivery`.
  - `TestPush_LogsNoSecrets`: capture slog; sentinel endpoint/auth never appear.
  - `push_payload_test.go`: a 5,000-rune account name keeps payload ≤ 3000 bytes (names are already cut to 64 runes; assert anyway), Russian locale renders.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** In `server.go`: `if cfg.Notify.WebPush() { deps.WebPush = webpush.New(webpush.NewSigner(cfg.Notify.WebPushKey, cfg.AppURL, clk.Now), nil); deps.WebPushKey = cfg.Notify.WebPushKey }` plus a `seams.WebPush` override for tests if `seams` has the Telegram precedent.
- [ ] **Step 4: Run** `go test ./internal/notification/... ./internal/test/i18ntest/` → PASS. **Step 5: Commit** `feat: Send low balance warnings as web push`.

### Task 6: Device routes and the settings entry

**Files:**
- Create: `internal/notification/device.go`, `internal/notification/device_test.go`, `internal/notification/api/device.go`
- Modify: `internal/model/notification_dto.go`, `internal/notification/settings.go`, `link.go` (`linkerFor` refuses device providers; `DisconnectChannel` handles `webpush` without a linker), `repo/destination.go` (+ queries: `ListDevices` without credential decode, `InsertDestinationIfAbsent ... ON CONFLICT DO NOTHING RETURNING id`, `UpdateDeviceInPlace`, `RemoveDestinationOfUser`, `CountDevices`, `OldestDevice`), `api/routes.go`, `internal/web/middleware/auth.go` (`ReadonlyAllowedPaths`), `internal/test/apiparity/catalogue_notification.go` + goldens, swagger (`make swagger`)

**Interfaces:**
- Consumes: Task 3 `NormalizeEndpoint`, `ParseSubscriptionKeys`, `PublicKeyB64`, `SenderInstance`; Task 5 `DestinationData`.
- Produces (wire = spec "API" section, exact names):
  ```go
  type PushDevice struct{ ID, Label, ConnectedAt, State string; HideDetails, ThisSession bool } // json: id,label,connectedAt,state,hideDetails,thisSession
  type WebPushChannel struct{ NotificationChannel; Available bool; PublicKey string; Devices []PushDevice } // kind "device"
  type AddChannelDeviceRequest struct{ Provider, PublicKey string; Subscription struct{ Endpoint string; Keys struct{ P256dh, Auth string } }; Label string; HideDetails bool; Replaces string }
  type AddChannelDeviceResult struct{ Result string; Device *PushDevice }
  type UpdateChannelDeviceRequest struct{ Provider, DeviceId string; HideDetails bool }
  type DeviceResult struct{ Result string }
  type RemoveChannelDeviceRequest struct{ Provider, DeviceId string }
  func (s *Service) AddChannelDevice(ctx, userID, tokenID vo.Id, req model.AddChannelDeviceRequest) (*model.AddChannelDeviceResult, error)
  func (s *Service) UpdateChannelDevice(ctx, userID, tokenID vo.Id, req model.UpdateChannelDeviceRequest) (*model.DeviceResult, error)
  func (s *Service) RemoveChannelDevice(ctx, userID vo.Id, req model.RemoveChannelDeviceRequest) (*struct{}, error)
  ```
- Routes: `POST /api/v1/notification/add-channel-device`, `update-channel-device`, `remove-channel-device` (handlers pass `middleware.TokenIDFromCtx` like `StartChannelLink`). Add/update are session-only via `lockedSessionGeneration`; update additionally requires `data.SessionID == tokenID` else `notBound`; `hideDetails: true` in an update request is a field error (only relaxing).
- `AddChannelDevice` order (one tx, user row lock): validate (field errors: `subscription` endpoint, `keys`, `label` 1-64 runes after trim, `provider` must be `webpush`), `publicKey != PublicKeyB64(key)` → `keyChanged`; `replaces` given and not a device of the user → `replacedGone`; endpoint owned by another user → `taken`; same user + same keys + same session + same instance → in-place update (label, hideDetails, failures=0, expired=false, inactiveSince=nil) → `ok`; else delete own same-endpoint row, insert new (`RETURNING id`; zero rows → rollback, `taken`), then remove `replaces`, then if count > 10 remove the oldest (`connected_at`) other than the new one. Record the result device id with `reqctx` idempotency resource (see `reqctx.WithIdempotencyResource` and how `create-account` sets it).
- `get-settings`: `webpush` entry after inbox when `s.webpushOffered() || hasDevices`, never when the service is in desktop mode (`Deps.Desktop bool`, wired from `cfg.DesktopMode`); `Available = webpushOffered`, `PublicKey` only when available; device `state` from data + session liveness + instance; undecodable data → `repair`.

- [ ] **Step 1: Write failing tests** (`device_test.go`, sqlite via `dbtest` where repo behaviour matters):
  - `TestAddDevice_OkReturnsActiveDevice` and listed in `GetSettings` with `thisSession` true, `hideDetails` echoed, order inbox→webpush→telegram.
  - `TestAddDevice_IdempotentRepeatKeepsIDAndPendingDeliveries`.
  - `TestAddDevice_KeyChanged`, `TestAddDevice_TakenByOtherUser` (other user's row untouched), `TestAddDevice_ReplacedGone` (nothing written).
  - `TestAddDevice_SameUserNewKeysGetsNewID` (old id gone; its pending deliveries `skipped`).
  - `TestAddDevice_ReplacesRemovesOld`, `TestAddDevice_CapRemovesOldestAfterReplace` (10 devices + replace → still 10, no unrelated eviction; 10 + new → oldest removed).
  - `TestAddDevice_ValidationErrors`: http endpoint, off-allowlist host, bad p256dh, 15-byte auth, empty label → 400 field errors, response/err text without the endpoint.
  - `TestAddDevice_RequiresSession`: PAT token → `sessionRequired`.
  - `TestUpdateDevice`: bound session `false` → ok; other session → `notBound`; unknown id → `gone`; `hideDetails: true` → field error.
  - `TestRemoveDevice_UnknownIsOk`, `TestDisconnectChannel_RemovesAllPushDevices`, `TestLinkRoutes_RefuseWebPush` (`notification.channel_unsupported`).
  - `TestSettings_DamagedDeviceListedAsRepairAndRemovable`.
  - `TestSettings_NoWebPushInDesktopMode`, `TestSettings_DevicesListedWhenProviderOff` (available false, empty publicKey).
  - apiparity: one scenario per new route (ok, keyChanged, taken) with fixed endpoint `https://fcm.googleapis.com/fcm/send/apiparity-1`, fixed keys generated once and hard-coded in the catalogue; regenerate goldens and inspect.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** `go test ./internal/notification/... ./internal/test/apiparity/ ./internal/web/...` and `make go-lint` → PASS. **Step 5: Commit** `feat: Push device routes and settings entry`.

### Task 7: Inactive device sweep

**Files:**
- Modify: `internal/notification/reconcile.go` or create `internal/notification/sweep.go` (+ test), `worker.go` (call after `reconcileAll` each tick), `repo/destination.go` (+ queries `PushDevicesForSweep`, `SetInactiveSince`, `DeleteDestinationIf`)

**Interfaces:**
- Produces: `func (s *Service) SweepDevices(ctx context.Context, now time.Time, fence func(context.Context) error) error`
- For every `webpush` destination of any user (independent of `UsersToReconcile`): inactive = session not live (`PresenterIsLiveSession`; a missing token row = not live) OR `Expired` OR `Failures>=3` OR instance mismatch OR provider not offered. Inactive and `InactiveSince==nil` → set now. Active and set → clear. `InactiveSince` older than 90 days → delete in a fenced transaction that re-reads the exact row and repeats the check.

- [ ] **Step 1: Failing tests** `TestSweep_SetsClearsDeletes`: token purged → set; rebind (new active row) unaffected; 90d+1s later → deleted and its pending deliveries skipped; active again before 90 days → cleared and kept; provider off → clock starts.
- [ ] **Step 2-4:** run FAIL → implement → PASS (`go test ./internal/notification/...`).
- [ ] **Step 5: Commit** `feat: Sweep push devices inactive for 90 days`.

### Task 8: Service worker push handlers

**Files:**
- Modify: `web/sw/sw.js`, `web/sw/sw.test.ts`

**Interfaces:**
- Produces (worker messages): `{type: 'capabilities'}` → reply via `event.ports[0]` `{push: 1}`.
- `push`: `event.waitUntil(showFromPush(event.data))`; parse `{v:1, tag, title, body, url, expires}`; unusable (no data, bad JSON, `v !== 1`, `Date.now()/1000 > expires`) → title `Econumo`, body `Open Econumo to see what's new.`, url `/`. Icon/badge: the PWA icons already in the manifest (`/icons/...`; check `web/public`).
- `notificationclick`: `event.notification.close()`; `event.waitUntil(openUrl(event.notification.data?.url))`: same-origin path only else `/`; focus an existing client and `navigate` it, else `clients.openWindow`.

- [ ] **Step 1: Failing tests** in `sw.test.ts` (it already loads `sw.js` with a fake `self`): full payload → `showNotification('Low balance', {body, tag, data: {url: '/account/1'}})` inside `waitUntil`; expired, empty, `v:2`, garbage → fallback text and `/`; click with `https://evil.test/x` → opens `/`; click with an open client → `focus` + `navigate('/account/1')`; capabilities message replies `{push: 1}`.
- [ ] **Step 2-4:** `cd web && pnpm vitest run sw/sw.test.ts` FAIL → implement → PASS.
- [ ] **Step 5: Commit** `feat: Service worker shows web push notifications`.

### Task 9: SPA API layer and push device store

**Files:**
- Modify: `web/src/api/dto/notification.ts`, `web/src/api/notification.ts`, `web/src/features/notifications/queries.ts` (+ test)
- Create: `web/src/features/notifications/push/store.ts` (+ `store.test.ts`), `web/src/features/notifications/push/support.ts` (+ test), `web/src/features/notifications/push/label.ts` (+ test)

**Interfaces:**
- Produces:
  ```ts
  // dto
  export interface PushDeviceDto { id: string; label: string; connectedAt: string; state: 'active'|'signedOut'|'expired'|'repair'; hideDetails: boolean; thisSession: boolean }
  export interface WebPushChannelDto extends NotificationChannelBaseDto { provider: 'webpush'; kind: 'device'; available: boolean; publicKey: string; devices: PushDeviceDto[] }
  export type AddChannelDeviceResult = { result: 'ok'; device: PushDeviceDto } | { result: 'keyChanged'|'taken'|'replacedGone' }
  // api/notification.ts
  addChannelDevice(body, idempotencyKey: string): Promise<AddChannelDeviceResult>
  updateChannelDevice(body: {provider:'webpush'; deviceId: string; hideDetails: false}): Promise<{result:'ok'|'notBound'|'gone'}>
  removeChannelDevice(body: {provider:'webpush'; deviceId: string}): Promise<void>
  // push/store.ts — localStorage, keyed `econumo.push.<location.origin>.<userId>` (page origin, never the selected API host); `econumo.push.offered` global
  export interface RememberedDevice { deviceId: string; endpointHash: string }
  export interface PendingEnrollment { endpointHash: string; replaces?: string; idempotencyKey: string }
  export function readPushState(userId: string): { remembered?: RememberedDevice; pending?: PendingEnrollment; pendingRemoval?: string }
  export function writePushState(userId: string, s: ReturnType<typeof readPushState>): void
  export function otherUsersEndpointHashes(userId: string): string[]
  export function isPushOffered(): boolean; export function markPushOffered(): void
  export async function endpointHash(endpoint: string): Promise<string> // SHA-256 hex via crypto.subtle
  // push/support.ts
  export type PushSupport = 'supported' | 'ios-install' | 'unsupported'
  export function pushSupport(): PushSupport // secure context, not desktop, own-origin backend (backendHost() === location.origin), Notification+PushManager+serviceWorker present; iOS non-standalone → 'ios-install'
  export async function workerSupportsPush(timeoutMs = 2000): Promise<boolean> // capabilities handshake with the active registration
  // push/label.ts
  export function deviceLabel(ua: string, platform?: string): string // "iPhone", "iPad", "Mac · Safari", "Windows · Chrome", "Android · Chrome", fallback "Browser"; ≤64 chars
  ```
- How the explicit `Idempotency-Key` header is passed: follow how `web/src/api/client.ts` adds it (it generates a UUIDv7 per POST); add an optional override for this call.

- [ ] **Step 1: Failing tests**: store round-trip and per-backend/per-user isolation; `otherUsersEndpointHashes` excludes the given user; `pushSupport` matrix (http → unsupported, desktop → unsupported, custom backend → unsupported, iOS Safari not standalone → ios-install, all present → supported); `deviceLabel` cases; DTO-typed query `channelOf(settings, 'webpush')`.
- [ ] **Step 2-4:** `pnpm vitest run src/features/notifications` FAIL → implement → PASS; `pnpm tsc --noEmit -p .` (or the repo's typecheck script) clean.
- [ ] **Step 5: Commit** `feat: Push API client, device store and support checks`.

### Task 10: Push operations (enrol, turn off, repair, cleanup)

**Files:**
- Create: `web/src/features/notifications/push/operations.ts` (+ `operations.test.ts`)

**Interfaces:**
- Consumes: Task 9.
- Produces:
  ```ts
  export async function turnOnPush(ctx: PushContext): Promise<'on'|'denied'|'failed'>
  export async function turnOffPush(ctx: PushContext): Promise<void>
  export async function repairPush(ctx: PushContext, settings: WebPushChannelDto): Promise<void> // Subscription health rules 1-4 + pending enrollment/removal recovery
  export async function cleanupPushFor(userId: string, opts: { forget: boolean; removeRemote: boolean; lock?: boolean }): Promise<void> // "local cleanup"; lock:false skips the Web Lock (forced logout); runs whatever API host is selected
  export async function onAppLockChanged(ctx: PushContext, locked: boolean): Promise<void>
  export interface PushContext { userId: string; token: string; publicKey: string; appLocked: () => boolean }
  ```
- Every operation runs inside `navigator.locks.request('econumo-push', ...)` and after each `await` aborts if `getToken() !== ctx.token`. `turnOnPush` calls `Notification.requestPermission()` first and synchronously from the caller's tap (the caller invokes it directly in the click handler; the lock is taken after permission). Unsubscribe-then-subscribe for every repair. `taken` → unsubscribe, subscribe afresh, retry once. `keyChanged` → resolve `failed` and let the caller refetch. A 409 replay: adopt `resourceId` only after a fresh `get-settings` lists it; a 409 without one → refetch and decide again with a new key. Closing notifications: `(await navigator.serviceWorker.ready).getNotifications()` then `close()` each.

- [ ] **Step 1: Failing tests** with fakes for `PushManager`, `Notification`, `navigator.locks`, and msw for the API:
  - turn on: permission granted → subscribe with `applicationServerKey` = publicKey → add (with stored pending enrolment written BEFORE the POST) → remembered set, pending cleared; denied → `'denied'`, nothing stored.
  - `taken` → one fresh-subscription retry; second `taken` → `'failed'`.
  - turn off: pending removal written before unsubscribe; remove fails → `repairPush` retries removal and never re-enrols.
  - repair rule 1: subscription matching another user's hash is unsubscribed; unknown subscription left alone.
  - rule 2: remembered not listed → forgotten and unsubscribed only when hashes match.
  - rule 3: `signedOut` / not `thisSession` / key differs / no subscription / hash differs / `hideDetails` false while locked → unsubscribe + subscribe + add with `replaces`; `replacedGone` → forget + unsubscribe.
  - rule 4: listed `hideDetails` true, unlocked → `update-channel-device` false.
  - pending enrolment found at start → re-POST with the same key; 409 with `resourceId` listed in fresh settings → adopted.
  - token changes mid-operation → stops before touching the subscription.
  - `cleanupPushFor` unsubscribes only a matching subscription, closes displayed notifications, keeps or forgets per `opts`.
  - `onAppLockChanged(true)` with provider currently unavailable but a remembered device → still unsubscribes and closes notifications.
- [ ] **Step 2-4:** FAIL → implement → PASS.
- [ ] **Step 5: Commit** `feat: Push enrolment, repair and cleanup`.

### Task 11: Settings row, prompt card, and app integration points

**Files:**
- Create: `web/src/features/notifications/PushRow.tsx` (+ test), `web/src/features/notifications/PushPromptCard.tsx` (+ test), `web/src/features/notifications/push/usePushHealth.ts`
- Modify: `web/src/features/notifications/ChannelsSection.tsx` (registry `webpush: PushRow`), `NotificationsPage.tsx` (prompt card on top, health on open), `web/src/features/inbox/LowBalanceSection.tsx` (prompt card when it has warnings), `web/src/api/client.ts` (401: clear only when the failed request's bearer equals `getToken()`, reject at once, and start a forced-logout routine that awaits `cleanupPushFor(prevUser, {forget:false, removeRemote:false, lock:false})` bounded to ~2 s before navigating to sign-in), `web/src/lib/storage.ts` (`setToken` with a different `userId` than the stored one queues cleanup for the previous user before storing), `web/src/features/auth/LogoutPage.tsx` (explicit sign-out: `await cleanupPushFor(user, {forget:true, removeRemote:true})` before `logout()`, bounded to ~3 s), `web/src/features/appLock/AppLockPage.tsx` (await `onAppLockChanged(true)` before reporting success when enabling; fire `onAppLockChanged(false)` on removal), app start (where other post-auth effects run, e.g. the authenticated layout) runs `usePushHealth`, `web/src/lib/metrics.ts` (`NOTIFICATION_PUSH_PROMPT_DISMISS: 'appNotificationPushPromptDismissed'`), `web/src/lib/offline-coverage.test.ts` lists if needed, `locales/*.json` (`notifications.settings.push_*`, `notifications.prompt.*`)

**Interfaces:**
- Consumes: Tasks 9-10.
- Copy keys (en): `notifications.settings.push` "Push notifications", `push_this_device` "This device", `push_turn_on` "Turn on", `push_turn_off` "Turn off", `push_on` "On", `push_turn_on_again` "Turn on again", `push_remove` "Remove", `push_connected_on` "Connected {date}", `push_state_signed_out` "Signed out", `push_state_expired` "Not reachable", `push_state_repair` "Needs to be turned on again", `push_denied` "Notifications are blocked for Econumo in this browser. Allow them in the browser settings, then try again.", `push_ios_install` "Add Econumo to your Home Screen to get notifications on this iPhone.", `push_unsupported` "This browser can't show notifications."; `notifications.prompt.title` "Get warnings on this device", `notifications.prompt.turn_on` "Turn on", `notifications.prompt.not_now` "Not now".
- Metrics: turning on/off and removing fire the existing `NOTIFICATION_CHANNEL_CONNECT` / `NOTIFICATION_CHANNEL_DISCONNECT` with `{provider: 'webpush'}`; [Not now] fires the new key.

- [ ] **Step 1: Failing tests**: PushRow renders this device (Turn on / On+Turn off / Turn on again), other devices with state text and Remove, iOS-install and unsupported lines, all writes disabled when offline; Turn on calls `Notification.requestPermission` synchronously inside the click handler; prompt card shows once (marked offered on first render), hidden when permission is not `default`, when not supported, or when this device is on; LowBalanceSection shows it only with ≥1 warning; client 401 for a stale bearer leaves the current token; `setToken` with a new user queues cleanup for the old one; LogoutPage calls cleanup before `logout()`; enabling App lock awaits `onAppLockChanged(true)`; `metrics-coverage.test.ts` passes.
- [ ] **Step 2-4:** FAIL → implement → PASS; `pnpm lint` and typecheck clean.
- [ ] **Step 5: Commit** `feat: Push notifications in Settings, the Inbox prompt and sign-out/App lock`.

### Task 12: Regression plan and docs

**Files:**
- Modify: `docs/regression-test-plan.md` (Notifications section), `CLAUDE.md` (Low balance notifications: several channels per installation, web push per device, generic text under App lock; any `ECONUMO_NOTIFY_URL` mention left from Task 1)

- [ ] **Step 1:** Add items (verifiable outcomes, 📱 where it applies): turn push on/off on this device; remove another device; App lock on → next warning shows generic text; sign-out stops pushes; password change elsewhere → device "Signed out", signing in again resumes; iOS Safari tab shows the Home Screen hint; cold iOS Home Screen receipt and tap opens the account; prompt shown once per device; Telegram + two push devices each get one copy; key rotation → device repairs on next start; plain-http server shows no push row and App lock/sign-out still work. Update Telegram items to `ECONUMO_NOTIFY_TELEGRAM_TOKEN`.
- [ ] **Step 2:** `grep -rn ECONUMO_NOTIFY_URL --exclude-dir=node_modules .` → only the boot-error message, its test and changelog-style mentions in specs remain.
- [ ] **Step 3: Commit** `docs: Regression items and guide updates for web push`.

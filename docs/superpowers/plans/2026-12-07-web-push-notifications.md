# Web Push Notifications Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a `webpush` low-balance delivery channel (per device, cloud default) and let an installation offer several channels at once, each configured by its own environment variables.

**Architecture:** A stdlib Web Push client (`internal/infra/webpush`: RFC 8291 encryption, RFC 8292 VAPID, endpoint allowlist, checked transport) becomes a second `Sender` of `internal/notification`, whose single-provider assumptions (one `provider`, one dispatch pass, Telegram error sentinels, fence without a generation) are generalised. Push devices are `notification_destinations` rows (no schema change) bound to the session that enrolled them; the server renders the generic text for devices enrolled with App lock on. The SPA gets a push module (enrol, repair, cleanup), a settings row, a one-time prompt, and service-worker `push`/`notificationclick` handlers.

**Tech Stack:** Go 1.27 stdlib (`crypto/ecdh`, `crypto/ecdsa`, `crypto/hkdf`, `crypto/aes`, `crypto/cipher`, `net/http`, `net/http/httptrace`), sqlc (sqlite + pgsql), React 19 + TanStack Query + vitest, service worker (`web/sw/sw.js`).

**Spec:** `docs/superpowers/specs/2026-12-06-web-push-notifications-design.md` (builds on `docs/superpowers/specs/2026-12-04-low-balance-notifications-design.md`). Read both before any task.

## Global Constraints

- Go: `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go` (go is not on PATH). Compile checks use `go vet ./...` (compiles test files; `go build` does not). Files with a build tag are vetted with that tag too: `go vet -tags enginecompare ./internal/...`.
- Env vars: `ECONUMO_NOTIFY_TELEGRAM_TOKEN`, `ECONUMO_NOTIFY_WEBPUSH_KEY`. A non-empty `ECONUMO_NOTIFY_URL` fails boot with exactly `ECONUMO_NOTIFY_URL was replaced by ECONUMO_NOTIFY_TELEGRAM_TOKEN`; an empty one is treated as unset. No config error repeats a value.
- Provider constants `model.ProviderWebPush = "webpush"` (added in Task 4); channel kind `model.ChannelKindDevice = "device"`.
- Endpoint host allowlist (DNS-label suffix match): `fcm.googleapis.com`, `push.services.mozilla.com`, `push.apple.com`, `notify.windows.com`.
- Limits: 10 push devices per user; payload JSON ≤ 3,000 bytes; record size 4096; JWT `exp` now+12h, reused until 1 h before expiry; HTTP timeout 15 s; response body read ≤ 4 KiB; TTL floor 60 s; inactive devices deleted after 90 days; `failures >= 3` = repair.
- Device states (wire): `active`, `signedOut`, `expired`, `repair`. `add-channel-device` results: `ok`, `keyChanged`, `taken`, `replacedGone`. `update-channel-device` results: `ok`, `notBound`, `gone`.
- Never log or put in an error an endpoint, `p256dh`, `auth`, the VAPID private key, a payload or a device label. The label is returned only to its owner in the device DTO. Outcome logs carry only `destination_id`, `notification_id`, `user_id`, a safe class (`err_type`) and, for HTTP answers, `http_status`. Tests use sentinel values and assert their absence from logs, errors and responses.
- Channel order in `get-settings`: inbox, webpush, telegram. Push is never listed in desktop mode (`cfg.Mode == config.ModeDesktop`).
- Copy is channel-neutral outside a channel's own row; every new key in all 11 `locales/*.json` (`en` reference; de Sie, nl u, fr vous, pt European). Frontend keys are used as literal `t('…')` calls (the coverage scanner reads literals).
- sqlc: edit `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql` (ASCII only, `;` at the end of the statement line), then `go generate ./internal/infra/storage/sqlc` from the repo root. A new query is not usable until it is added to the `querier` interface in `internal/notification/repo/repo.go`, passed through in `repo/sqlite.go`, converted in `repo/pgsql.go`, exposed on the service-facing interface in `internal/notification/repository.go`, and implemented by the in-memory fakes in `internal/notification/*_test.go`. Provider lists use the existing JSON-list pattern (`query/sqlite/notifications.sql` near line 20).
- Repo rules (CLAUDE.md): comments only for non-obvious why; regenerate swagger (`make swagger`) and goldens (`UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`) and inspect diffs; new write controls read `useOnline`; new user actions fire a `METRICS` key.
- Local test runs: only the unit tests and typecheck for what a task changed. PostgreSQL repo tests run locally only when `DATABASE_TEST_PGSQL_URL` is set (`DBTEST_ENGINE=pgsql go test -tags enginecompare ./internal/notification/...`); otherwise CI covers them. Web checks run from `web/`: `pnpm exec tsc -b`, `pnpm lint`, `pnpm vitest run <paths>`.
- CI checkpoints: after Task 7 and after Task 11, push the branch (CI runs on every branch push: `go-tests.yml` = `make go-test` with the 80% aggregate coverage gate, PostgreSQL repo suite, engine parity; `web-tests.yml`) and wait for green before continuing.

## Shared contracts (every implementer reads this)

Dependencies: Tasks 1+2 → 3; 4 → 5; 5 → 6, 7; 3 → 5, 6; 8+9 → 10 → 11; 6 → 9 (wire shapes).

```go
// internal/config (Task 1)
type Notify struct {
    TelegramToken string
    WebPushKey    *ecdsa.PrivateKey // nil = push off
}
func (n Notify) Telegram() bool
func (n Notify) WebPush() bool
func ParseWebPushKey(raw string) (*ecdsa.PrivateKey, error)

// internal/infra/webpush (Tasks 2-3)
func Encrypt(plaintext []byte, uaPublic *ecdh.PublicKey, authSecret []byte) ([]byte, error) // crypto/rand inside
func ParseSubscriptionKeys(p256dhB64, authB64 string) (*ecdh.PublicKey, []byte, error)
func PublicKeyB64(k *ecdsa.PrivateKey) string
func SenderInstance(k *ecdsa.PrivateKey) string // "v1:" + base64url(sha256(pub))[:16]
func GenerateKey() (privB64, pubB64 string, err error)
func NewSigner(k *ecdsa.PrivateKey, subject string, now func() time.Time) *Signer
func NormalizeEndpoint(raw string) (string, error)
type Message struct { Endpoint string; P256dh *ecdh.PublicKey; Auth []byte; Payload []byte; TTL int }
type Client interface { Send(ctx context.Context, m Message) error }
func New(signer *Signer) Client // production transport
var ErrPermanent, ErrTemporary, ErrUnknown, ErrGone, ErrForbidden error // ErrForbidden wraps ErrPermanent
type StatusError struct { Code int; Class error }           // Unwrap() = Class; Error() = "webpush: status <code>"
type RetryAfterError struct { Code int; After time.Duration } // Unwrap() = ErrTemporary

// internal/notification (Task 4)
var ErrSendPermanent, ErrSendTemporary, ErrSendUnknown, ErrSendGone, ErrSendForbidden error
var ErrSendNotAttempted error // the sender decided not to transmit (TTL under 60 s); nothing was sent
type SendRetryAfter struct { After time.Duration }           // Unwrap() = ErrSendTemporary
type SendStatus interface { HTTPStatus() int }               // optional, for the WARN log
type Lease struct { Generation int64; Fence func(context.Context) error }
type PushContent struct { Tag, Title, Body, URL string; Expires int64 }
type Message struct {
    Text     string       // telegram
    Push     *PushContent // webpush
    Deadline time.Time    // earlier of the window close today and Lifetime; senders that need a TTL compute it from this right before transmitting
    Lifetime time.Time    // activatedAt + 24h
}
type Recipient struct {
    UserID, DestinationID vo.Id
    Provider, Address, SenderInstanceID string
    Data model.DestinationData
}
func (s *Service) Providers() []string // registered senders in fixed order: webpush, telegram
func (s *Service) DispatchOnce(ctx context.Context, provider string, now time.Time, lease Lease) error
func (s *Service) MaintainOnce(ctx context.Context, now time.Time, lease Lease) error // ExpireClaims (all providers) + retryOutcomes
func (s *Service) AddSenderForTest(snd Sender) // additive; UseSenderForTest keeps replacing

// internal/model (Task 5)
type DestinationData struct {
    P256dh string `json:"p256dh,omitempty"`; Auth string `json:"auth,omitempty"`
    SessionID string `json:"sessionId,omitempty"`; HideDetails bool `json:"hideDetails,omitempty"`
    Failures int `json:"failures,omitempty"`; Expired bool `json:"expired,omitempty"`
    InactiveSince *time.Time `json:"inactiveSince,omitempty"`
}
// model.Destination gains: Corrupt bool // stored data did not decode; Data is zero
```

## Review Focus

1. **Shared browser, two users** — A turns push on, then leaves (explicit sign-out, forced 401, or B signing in from the login page or another tab). Expected: no push with A's details reaches the browser after B's session starts, and B's own enrolment succeeds. Pinned in Task 10 (`cleanupPushFor` forced mode, rule 1) and Task 11 (`prepareSessionSwitch` in both sign-in paths, 401 routine, completion-order tests).
2. **App lock turned on with push enabled, offline** — expected: the browser subscription (remembered or only pending) is dropped before the App lock page reports success; after reconnect the device re-enrols with `hideDetails: true`; a PIN-enabled but unlocked tab never relaxes it. Pinned in Task 10 (`onAppLockChanged`) and Task 11 (AppLockPage).
3. **Key rotation** — expected: old devices show `repair`, are not sent to, repair on next app start without a prompt; a first opt-in during rotation recovers through one `keyChanged` retry. Pinned in Tasks 5, 6 and 10.
4. **A queued outcome replayed under a newer lease** — expected: the delivery result is recorded, no destination effect is applied, nothing is re-sent. Pinned in Task 4.
5. **A damaged push row** (undecodable `data`) — expected: settings still load (device `repair`, removable), dispatch skips only that delivery, the sweep ages it out, other rows unaffected. Pinned in Tasks 4, 6 and 7.

---

### Task 1: Per-channel configuration

**Files:**
- Modify: `internal/config/notify.go`, `internal/config/config.go`, `internal/config/desktop.go` (`ApplyDesktopMode` clears `Notify.WebPushKey`), `internal/config/config_test.go`, `internal/config/desktop_test.go` (or wherever `ApplyDesktopMode` is tested), `cmd/econumo/main_test.go`, `internal/server/server.go`, `internal/server/notification_build_test.go` (builds `Notify{Provider: …}` today)
- Modify docs: `docs/full.env.example`, `.env.example` (only if it mentions `ECONUMO_NOTIFY_URL`), `docs/telegram-setup.md`, `CLAUDE.md` (Configuration bullet and Low balance mentions of `ECONUMO_NOTIFY_URL`)
- Create: `docs/webpush-setup.md`

**Interfaces:** Produces `config.Notify`, `ParseWebPushKey` (Shared contracts). `ParseWebPushKey`: base64url without padding (padding tolerated), exactly 32 bytes, validated with `ecdh.P256().NewPrivateKey` (rejects zero and ≥ n), returned as `*ecdsa.PrivateKey`.

- [ ] **Step 1: Write failing tests** in `config_test.go`, replacing `TestLoad_NotifyURL`:
  - `TestLoad_NotifyTelegramToken`: `123:abc_DEF` → `Notify.TelegramToken == "123:abc_DEF"`; `abc`, `123:` → error containing `ECONUMO_NOTIFY_TELEGRAM_TOKEN`, not the value.
  - `TestLoad_NotifyURLRemoved`: `ECONUMO_NOTIFY_URL=telegram://1:x@telegram` → error exactly `ECONUMO_NOTIFY_URL was replaced by ECONUMO_NOTIFY_TELEGRAM_TOKEN`; `ECONUMO_NOTIFY_URL=` (set, empty) → loads, both channels off.
  - `TestLoad_NotifyWebPushKey`: with `ECONUMO_URL=https://app.example.test` and a test-generated key → `WebPush()` true and the public point matches; `ECONUMO_URL` empty, `http://x`, `https://u:p@x`, `https://x/app`, `https://x?q=1` → error naming both `ECONUMO_NOTIFY_WEBPUSH_KEY` and `ECONUMO_URL`; `ECONUMO_URL=::bad` with a key set → the ECONUMO_URL error, and the message also names `ECONUMO_NOTIFY_WEBPUSH_KEY`; key `zz`, 31 bytes, 32 zero bytes → error naming the variable, without the value.
  - `TestApplyDesktopMode_ClearsWebPush`: a config with a key → after `ApplyDesktopMode`, `Notify.WebPushKey == nil`.
  - `cmd/econumo/main_test.go`: switch to `ECONUMO_NOTIFY_TELEGRAM_TOKEN`, keep the sentinel-not-logged assertion.
  - `internal/server/notification_build_test.go`: build `config.Notify{TelegramToken: …}`; behaviour assertions unchanged.
- [ ] **Step 2: Run** `go test ./internal/config/ ./cmd/econumo/ ./internal/server/ -run 'Notify|Desktop|Notification'` → FAIL.
- [ ] **Step 3: Implement.** Delete `parseNotifyURL`/`parseNotifyTelegram`; keep `telegramTokenRe`, `parseNotifyCheckInterval`. HTTPS-origin check for push: scheme `https`, no userinfo, path empty or `/`, no query or fragment. Update `server.go` callers.
- [ ] **Step 4: Docs.** `docs/webpush-setup.md`: what push needs (https `ECONUMO_URL` origin), `econumo notify:webpush-key` (Task 3), one key per installation kept permanently (rotating makes every device re-enrol on its next start), the desktop app never offers push. `docs/full.env.example`: both variables with one-line explanations; note that `ECONUMO_NOTIFY_URL` now fails boot.
- [ ] **Step 5: Run** the Step 2 command and `go vet ./...` → PASS.
- [ ] **Step 6: Commit** `feat: Per-channel notification configuration`.

### Task 2: Web Push crypto and VAPID (`internal/infra/webpush`)

**Files:**
- Create: `internal/infra/webpush/encrypt.go`, `vapid.go`, `keys.go`, `encrypt_test.go`, `vapid_test.go`, `testdecrypt_test.go` (test-only decryptor reused by Task 3 tests)

**Interfaces:** Produces `Encrypt`, `ParseSubscriptionKeys`, `PublicKeyB64`, `SenderInstance`, `GenerateKey`, `Signer` (Shared contracts). Internal: `encryptWith(plaintext []byte, uaPublic *ecdh.PublicKey, auth []byte, asPriv *ecdh.PrivateKey, salt []byte) ([]byte, error)`, which `Encrypt` calls with `ecdh.P256().GenerateKey(rand.Reader)` and 16 bytes from `crypto/rand` (Go 1.27's `GenerateKey` ignores a custom reader, so determinism comes only from `encryptWith`). `Signer.Authorization(audience string) (string, error)` returns `vapid t=<jwt>, k=<PublicKeyB64>`.

- [ ] **Step 1: Write failing tests.**
  - `TestEncryptWith_RFC8291`: load the RFC 8291 Appendix A values (UA public key, auth secret, AS private scalar via `ecdh.P256().NewPrivateKey`, salt, plaintext "When I grow up, I want to be a watermelon"); assert the intermediate values (`ecdh_secret`, `PRK_key`, `IKM`, `PRK`, `CEK`, `NONCE`) through an internal `deriveKeys`, and the whole output equals the decoded 145-byte body of RFC 8291 §5.
  - `TestEncrypt_RoundTrip`: the test decryptor opens `Encrypt`'s output with the UA private key; the byte after the plaintext is `0x02`; header rs = 4096, idlen = 65; two calls differ in salt and keyid.
  - `TestParseSubscriptionKeys`: off-curve point, 64-byte point, 15- and 17-byte auth → error; valid (padded and unpadded) → ok.
  - `TestSigner_JWT`: header `{"typ":"JWT","alg":"ES256"}`; claims `aud`, `sub`, `exp` = now+12h; 64-byte raw `r||s` verifies with `ecdsa.Verify`; `k=` = `PublicKeyB64`; same audience at +10h59m → identical token; at +11h01m → new token; other audience → other token.
  - `TestSenderInstance`: stable per key, differs between keys, prefix `v1:`, length 19.
- [ ] **Step 2: Run** `go test ./internal/infra/webpush/` → FAIL.
- [ ] **Step 3: Implement.** HKDF via `crypto/hkdf` per RFC 8291 §3.3/§3.4 and RFC 8188 §2.2 (`"WebPush: info\x00" || ua_public || as_public`, `"Content-Encoding: aes128gcm\x00"`, `"Content-Encoding: nonce\x00"`). Header salt(16) || rs(uint32 BE 4096) || idlen(65) || keyid(65).
- [ ] **Step 4: Run** → PASS. **Step 5: Commit** `feat: Web Push encryption and VAPID signing on the standard library`.

### Task 3: Endpoint validation, push HTTP client, CLI key command

**Files:**
- Create: `internal/infra/webpush/endpoint.go`, `client.go`, `transport.go`, `errors.go`, `fake.go`, tests `endpoint_test.go`, `client_test.go`, `transport_test.go`
- Modify: `cmd/econumo/main.go` (a `notify:webpush-key` case BEFORE the default branch: no `.env`, no database, no logging), `internal/cli` command listing (shown in `WriteCommandList` only), `cmd/econumo/main_test.go`

**Interfaces:**
- Consumes: Task 2 `Encrypt`, `Signer`.
- Produces: `NormalizeEndpoint`, `Audience(endpoint string) string` ("https://" + host), `Message`, `Client`, `New`, error types (Shared contracts), `Fake` (records messages; `Result func(Message) error`).
- Internal seam for tests: `newClient(signer *Signer, t transportConfig) Client` where `transportConfig{ resolve func(ctx context.Context, host string) ([]netip.Addr, error); allowed func(netip.Addr) bool; rootCAs *x509.CertPool; timeout time.Duration }`; `New` uses the system resolver, the public-address predicate, system roots and 15 s.
- Request headers: `Content-Encoding: aes128gcm`, `Content-Type: application/octet-stream`, `TTL`, `Urgency: high`, `Authorization` from `Signer.Authorization(Audience(endpoint))`. No `Topic`. `Send` does not re-validate the endpoint (enrolment normalised it).
- Classification order in callers: `RetryAfterError`, then `ErrForbidden`, then `ErrGone`, `ErrPermanent`, `ErrTemporary`, `ErrUnknown`. Every HTTP-answer error carries its status code (`StatusError` or `RetryAfterError`).
- Pre-transmission rule: `httptrace.ClientTrace.GotConn` never fired → `ErrTemporary` (DNS, refused address, dial, TLS handshake all happen before it); `GotConn` fired and no response → `ErrUnknown`.

- [ ] **Step 1: Write failing tests.**
  - `TestNormalizeEndpoint`: accept `https://fcm.googleapis.com/fcm/send/abc`, `https://web.push.apple.com/QK?x=1`, `https://wns2-par02p.notify.windows.com/w/?token=a`, `https://updates.push.services.mozilla.com:443/wpush/v2/x` (port dropped), `HTTPS://FCM.GOOGLEAPIS.COM/x` (host lowered, path kept); reject `http://fcm.googleapis.com/x`, `https://evilfcm.googleapis.com.attacker.test/x`, `https://xfcm.googleapis.com/x`, `https://u:p@fcm.googleapis.com/x`, `https://fcm.googleapis.com:8443/x`, `https://fcm.googleapis.com/x#f`, `https://127.0.0.1/x`, `/relative`.
  - `client_test.go` `TestClient_Classification` (response classes only, `httptest.NewTLSServer` with `allowed` returning true and `rootCAs` from the server certificate): 201/200/202 → nil; 204 → `ErrUnknown`; 404, 410 → `ErrGone`; 429 + `Retry-After: 30` → `RetryAfterError{429, 30s}`; 429 + HTTP-date → duration until it; 503 + `Retry-After` → `RetryAfterError`; 503 without, 500/502/504/408 → `ErrUnknown`; 403 → `ErrForbidden` and `errors.Is(err, ErrPermanent)`; 400/401/413/418 → `ErrPermanent`; 301 → `ErrPermanent` with the redirect not followed; every HTTP-answer error exposes its numeric status; request headers and TTL as above; body opens with the Task 2 decryptor.
  - `transport_test.go` (production transport through `newClient`): resolver answering `[8.8.8.8, 10.0.0.1]` with the real predicate → refused, `ErrTemporary`, no dial; `127.0.0.1`, `10.0.0.1`, `::1`, `169.254.1.1` alone → `ErrTemporary`; with a test predicate allowing loopback and the resolver mapping `example.com` to the test server, the dial goes to the checked address and TLS verifies `example.com` (the httptest certificate's name); `HTTPS_PROXY` set in the environment is ignored; a handler that streams 1 MiB is read at most 4 KiB (count through a test hook around the body reader); a handler that sleeps past a 200 ms `timeout` after reading the body → `ErrUnknown`; a server closed before the dial → `ErrTemporary`.
  - `TestClient_ErrorsCarryNoSecrets`: every error's `Error()` lacks the endpoint, its path token, auth and key.
  - `cmd/econumo/main_test.go` `TestWebPushKeyCommand`: build and run the binary as `econumo notify:webpush-key -vvv` with no `.env` and no `DATABASE_URL` → exit 0, exactly two stdout lines `Private key: <b64>` / `Public key: <b64>`, empty stderr, the private key parses with `config.ParseWebPushKey` and matches the public one.
- [ ] **Step 2: Run** `go test ./internal/infra/webpush/ ./cmd/econumo/` → FAIL.
- [ ] **Step 3: Implement.** Transport: new `http.Transport` with `Proxy: nil`, `TLSClientConfig{RootCAs}`, `DialContext` that resolves via `resolve`, refuses the whole answer when any address fails `allowed`, and dials the first checked address with the original host kept for TLS (`ServerName`). Public-address predicate: copy the one in `internal/imports/simplefin/client.go` (around line 82) with a one-line pointer comment, or move it to a shared unexported helper if both packages can reach it without breaking the dependency rule. `CheckRedirect` returns `http.ErrUseLastResponse`. Read the body through `io.LimitReader(resp.Body, 4096)`.
- [ ] **Step 4: Run** → PASS; `go vet ./internal/infra/webpush/ ./cmd/econumo/`.
- [ ] **Step 5: Commit** `feat: Push endpoint allowlist, checked push client and notify:webpush-key`.

### Task 4: Generalise delivery to several providers

**Files:**
- Create: `internal/notification/senderr.go`, `internal/notification/maintain.go`
- Modify: `internal/model/notification.go` (`ProviderWebPush`, `Destination.Corrupt`), `internal/notification/usecase.go`, `dispatch.go`, `reconcile.go` (`createDeliveries`), `sender.go` (`Message`, `Recipient`, `PushContent`), `sender_telegram.go`, `worker.go`, `repository.go`, `export_test.go`, `repo/destination.go`, `repo/repo.go`, `repo/sqlite.go`, `repo/pgsql.go`, sqlc queries (Global Constraints), tests `dispatch_test.go`, `multidest_test.go`, `reconcile_test.go` (the clientless fixture), `worker_test.go`, the in-memory fakes, `repo/destination_integration_test.go`, `repo/repo_integration_test.go`, and every `DispatchOnce` / `ExpireClaims` caller: `internal/server/glue_notification_recipients_test.go`, `glue_notification_facts_test.go`, `glue_notification_snapshot_pgsql_test.go` (`enginecompare` tag)

**Interfaces:**
- Produces: the `internal/notification` block of Shared contracts, plus `DestinationRepository.DestinationRefs(ctx, userID vo.Id, providers []string) ([]DestinationRef, error)` (`DestinationRef{ID vo.Id; Provider string}`, no data decode).
- `hydrateDestination` no longer fails on undecodable `data`: it returns the row with `Corrupt: true` and zero `Data`, so no list aborts on one bad row.
- `Providers()` lists every registered sender (Telegram when its client is set; others added in Task 5 or by `AddSenderForTest`) in the order webpush, telegram.
- `telegramSender.Send` maps `telegram.ErrBlocked→ErrSendGone`, `ErrPermanent→ErrSendPermanent`, `ErrTemporary→ErrSendTemporary`, `*telegram.RetryAfterError→SendRetryAfter`, anything else → `ErrSendUnknown`. Only this adapter knows Telegram errors; `dispatch.go` no longer imports `internal/infra/telegram` for classification.
- `dispatchOne` classifies neutral errors in this order: `SendRetryAfter`, `ErrSendNotAttempted`, `ErrSendForbidden`, `ErrSendGone`, `ErrSendPermanent`, `ErrSendTemporary`, else unknown. `ErrSendNotAttempted`: status pending, `NextAttemptAt = msg.Deadline`, attempts not incremented, not logged as a failure. Temporary/retry-after: when `now + wait >= msg.Lifetime` → status `skipped`, `ErrorKind "expired"` (applies to every provider), else pending at `now + wait`.
- `outcome` gains `generation int64` and a destination effect `effect` (`none`, `remove`, `markExpired`, `bumpFailures`, `resetFailures`; Task 4 implements `remove` for Telegram `gone` and declares the others, Task 5 implements them). `recordOutcome(ctx, o, lease)`: fence; `FinishDelivery`; on `ErrClaimLost` log and return nil with no effect; apply the effect only when `o.generation == lease.Generation`, otherwise leave the destination untouched (the delivery result is still recorded). Effects run in this transaction and are conditioned on the delivery's destination id and owner.
- `MaintainOnce`: `retryOutcomes(lease)` then `ExpireClaims(ctx, now)` (all providers, unchanged query). `DispatchOnce(provider)` no longer runs maintenance; returns `ErrBotUnknown` only for its own provider.
- Worker `hold`: `lease := Lease{generation, fence}`; one maintenance loop (every `dispatchEvery`, regardless of configured senders) plus one `dispatchLoop(provider)` per `svc.Providers()`; `ErrBotUnknown` idles only that loop.
- `createDeliveries` uses `DestinationRefs(userID, s.Providers())`.

- [ ] **Step 1: Write failing tests.**
  - `multidest_test.go` `TestPromotion_DeliversToEveryOfferedProvider`: two generic fake senders (`webpush`, `telegram`) registered with `AddSenderForTest`; a user with one Telegram and two webpush destinations → 3 deliveries; with only the Telegram sender registered → 1.
  - `repo/destination_integration_test.go` `TestDestinationRefs_NoDecode` and `TestDestinations_CorruptRowListed`: a row with `data = 'not json'` → `DestinationRefs` lists it; `Destinations` returns it with `Corrupt` true and the healthy row decoded.
  - `worker_test.go` `TestWorker_PushFlowsWhileTelegramUnknown`: Telegram sender instance unknown, generic `webpush` fake known → the push delivery is sent within one tick, the Telegram one stays pending; `TestWorker_ExpiresClaimsWithoutSenders`: a `sending` row whose claim expired and no sender registered → becomes `unknown` within one tick.
  - `dispatch_test.go`:
    - `TestRecordOutcome_LostClaimTouchesNoDestination`: a `gone` outcome whose claim was taken → destination present, delivery unchanged.
    - `TestRecordOutcome_OlderGenerationRecordsWithoutEffect`: same claim and destination, outcome produced under generation 1, first write fails, claim expires to `unknown` (claim id kept), retried by `MaintainOnce` under generation 2 → delivery `sent`/`failed` as produced, destination not removed (Telegram `gone`), the fake sender's send count unchanged. Task 5 extends this test for `markExpired`, `bumpFailures`, `resetFailures`.
    - `TestDispatch_NotAttemptedWaitsUntilDeadline`: fake returns `ErrSendNotAttempted` → pending at `Deadline`, attempts unchanged, no WARN.
    - `TestDispatch_RetryBeyondLifetimeExpires`: `SendRetryAfter{2h}` with 1 h of lifetime left → `skipped` / `expired`.
    - Existing Telegram dispatch tests: the fakes return neutral errors; assertions unchanged.
  - `sender_telegram_test.go` `TestTelegramSender_MapsErrors`: a stub `telegram.Client` returning each Telegram error → the neutral class.
- [ ] **Step 2: Run** `go test ./internal/notification/...` → FAIL.
- [ ] **Step 3: Implement** as in Interfaces; update every caller listed in Files (tests wrap their fence as `notification.Lease{Generation: 1, Fence: e.fence}` and call `MaintainOnce` where they relied on `DispatchOnce` maintenance).
- [ ] **Step 4: Run** `go test ./internal/notification/... ./internal/server/ -run Notification` and `go vet ./... && go vet -tags enginecompare ./internal/server/ ./internal/notification/...` → PASS.
- [ ] **Step 5: Commit** `refactor: Deliver low balance warnings through every offered provider`.

### Task 5: The web push sender and its claim checks

**Files:**
- Create: `internal/notification/sender_webpush.go`, `push_payload.go`, tests `sender_webpush_test.go`, `push_payload_test.go`
- Modify: `internal/model/notification.go` (`DestinationData` fields), `internal/notification/dispatch.go` (`prepare`, effects), `usecase.go` (`Deps.WebPush webpush.Client`, `Deps.WebPushKey *ecdsa.PrivateKey`, `Deps.Desktop bool`), `repo/destination.go` + queries (`UpdateDestinationData`), `internal/server/server.go` (`Seams.WebPush webpush.Client`, `Seams.WebPushKey *ecdsa.PrivateKey`; real client when `cfg.Notify.WebPush()` and not desktop), `locales/*.json` (`notifications.push.*`)

**Interfaces:**
- Consumes: Task 3 `Client`, `ParseSubscriptionKeys`, `SenderInstance`, error types; Task 4 contracts.
- Produces:
  ```go
  func RenderPush(lang string, f MessageFacts, notificationID, accountID vo.Id, hide bool, expires time.Time) PushContent
  func encodePush(c PushContent) ([]byte, error) // {"v":1,"tag","title","body","url","expires"}; if over 3000 bytes, body dropped; still over → error
  func pushTTL(now, deadline time.Time) (seconds int, ok bool) // floor(deadline-now); ok=false under 60
  // repo
  UpdateDestinationData(ctx, id vo.Id, fn func(d *model.DestinationData, corrupt bool) (model.DestinationData, bool)) (updated bool, err error)
  // reads the raw row, calls fn, writes with UPDATE ... WHERE id = ? AND data = <raw read>; on zero rows re-reads, at most 3 tries; fn returning false writes nothing
  ```
- `prepare` (webpush), after the existing destination checks: `Corrupt` → settle `failed`, `ErrorKind "data"` (inside the claim transaction, never a rollback); not `PresenterIsLiveSession(userID, parsed SessionID)` (unparseable id = not live) → skip `signedOut`; `Expired` → skip `expired`; `Failures >= 3` or missing keys → skip `repair`; instance mismatch → existing skip. `Deadline` = earlier of the window close today (hour `view.to` in `view.loc`) and `Lifetime = ActivatedAt + 24h`; `pushTTL(now, Deadline)` not ok → `wait(Deadline)`. Full content: title `notifications.push.title`, body `RenderLowBalance(lang, facts, "")`, url `/account/<accountId>` (whatever the Inbox switch), tag = notification id, expires = `Deadline` unix. Generic (`HideDetails`): `notifications.push.generic_title`, `notifications.push.generic_body`, url `/`.
- `webpushSender.Send`: parse keys (failure → `ErrSendPermanent`), recompute `pushTTL(now(), msg.Deadline)` immediately before the POST (not ok → `ErrSendNotAttempted`), encode, call the client, map `RetryAfterError→SendRetryAfter`, `ErrForbidden→ErrSendForbidden`, `ErrGone→ErrSendGone`, `ErrPermanent→ErrSendPermanent`, `ErrTemporary→ErrSendTemporary`, else `ErrSendUnknown`, keeping the HTTP status available through `SendStatus`. `SenderInstance()` = `webpush.SenderInstance(key), true`.
- Effects (webpush, via `UpdateDestinationData` inside the outcome transaction, generation rule from Task 4): sent with `Failures > 0` → `resetFailures`; `ErrSendGone` → `markExpired`; `ErrSendForbidden` → `bumpFailures`. Other permanent: delivery `failed`, no effect, WARN with `http_status`.
- Locale keys (all 11): `notifications.push.title` "Low balance", `notifications.push.generic_title` "Econumo", `notifications.push.generic_body` "An account can't cover an upcoming payment."

- [ ] **Step 1: Write failing tests** (`sender_webpush_test.go`, `webpush.Fake`, service clock under test control):
  - `TestPush_FullPayload`: the recorded payload has `v:1`, `tag`, `title` "Low balance", `body` with the account name and needed amount, `url` `/account/<id>`, `expires` = deadline unix; with the user's Inbox switch off → same `url`.
  - `TestPush_GenericPayloadWhenHideDetails`: generic title/body, no account name or amount anywhere in the payload bytes, `url` `/`.
  - `TestPush_Skips`: signed-out session, expired, `Failures` 3, other instance → delivery `skipped` with the reason, Fake saw nothing.
  - `TestPush_TTL`: 21:00 with window to 22 → TTL 3600; activated 23h30m ago → TTL 1800; deadline exactly 60 s ahead → sent with TTL 60; 61 s at claim and the clock moved to 59 s before the POST (advance it from a `PresenterIsLiveSession` stub) → Fake saw nothing, delivery pending at the deadline, attempts unchanged.
  - `TestPush_Outcomes`: `ErrGone` → delivery `failed`, destination `Expired`; one or two `ErrForbidden` then a sent → `Failures` back to 0; three distinct deliveries each `ErrForbidden` → `Failures` 3, a fourth delivery skipped `repair`; `ErrUnknown` → `unknown`, not retried; `RetryAfterError{2m}` → pending at now+2m; `RetryAfterError` past the lifetime → `skipped`/`expired`.
  - Extend `TestRecordOutcome_OlderGenerationRecordsWithoutEffect` for `markExpired`, `bumpFailures`, `resetFailures`: no change under a newer generation.
  - `TestUpdateDestinationData_CAS` (repo integration): a concurrent write between read and update → retried against the new value, no lost field.
  - `TestPush_CorruptDataFailsOnlyThatDelivery`: one corrupt and one healthy device → healthy sent, corrupt `failed`/`data`, no rollback loop.
  - `TestPush_LogsNoSecrets`: capture slog over a failing real `webpush` client pointed at an `httptest` TLS server answering 400 and 403 → no endpoint, auth, key, label or payload in logs or errors; the WARN carries `http_status`.
  - `push_payload_test.go`: `encodePush` with a 4,000-byte body → body dropped, `tag`/`title`/`url`/`expires` intact, ≤ 3000 bytes; Russian renders; `i18ntest` placeholder parity passes.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/notification/... ./internal/test/i18ntest/ ./internal/server/ -run Notification` and `go vet ./...` → PASS.
- [ ] **Step 5: Commit** `feat: Send low balance warnings as web push`.

### Task 6: Device routes and the settings entry

**Files:**
- Create: `internal/notification/device.go`, `device_test.go`, `internal/notification/api/device.go`
- Modify: `internal/model/notification_dto.go`, `internal/notification/settings.go`, `internal/notification/api/settings.go` (both handlers pass the token row id), `link.go` (`linkerFor` refuses device providers; `DisconnectChannel` handles `webpush`), `repo/destination.go` + queries + adapters + fakes (`PushDestinationByAddress(ctx, address)` across sender instances; `InsertDestinationIfAbsent ... ON CONFLICT DO NOTHING RETURNING id` → `(inserted bool, err)`; `RemoveDestinationOfUser(ctx, userID, provider, id)`; `RemoveDestinationsOfUser(ctx, userID, provider)`; `CountDestinations(ctx, userID, provider)`; `OldestDestinations(ctx, userID, provider, except vo.Id, n)`; all removals go through the existing skip-pending-then-delete `remove`), `api/routes.go`, `internal/web/middleware/auth.go` (`ReadonlyAllowedPaths`), `internal/shared/errs/codes.go` + `locales/*.json` `errors.*` (new codes), `internal/server/server.go` (pass `Desktop`), `internal/server/idempotency_test.go`, `internal/server/notification_device_test.go` (new), `internal/test/apiparity/` (`apiparity.go`, `harness.go`, `catalogue_notification.go`, goldens), swagger artifacts (`make swagger`)

**Interfaces:**
- Consumes: Task 3 `NormalizeEndpoint`, `ParseSubscriptionKeys`, `PublicKeyB64`, `SenderInstance`; Task 5 `DestinationData`, `UpdateDestinationData`.
- Produces (wire = spec "API" section):
  ```go
  type PushDevice struct{ ID, Label, ConnectedAt, State string; HideDetails, ThisSession bool } // id,label,connectedAt,state,hideDetails,thisSession
  type WebPushChannel struct{ NotificationChannel; Available bool; PublicKey string; Devices []PushDevice } // kind "device"
  type AddChannelDeviceRequest struct{ Provider, PublicKey string; Subscription struct{ Endpoint string; Keys struct{ P256dh, Auth string } }; Label string; HideDetails *bool; Replaces string }
  type AddChannelDeviceResult struct{ Result string; Device *PushDevice }
  type UpdateChannelDeviceRequest struct{ Provider, DeviceId string; HideDetails *bool }
  type DeviceResult struct{ Result string }
  type RemoveChannelDeviceRequest struct{ Provider, DeviceId string }
  func (s *Service) GetSettings(ctx context.Context, userID, tokenID vo.Id) (*model.NotificationSettings, error)
  func (s *Service) UpdateSettings(ctx context.Context, userID, tokenID vo.Id, req model.UpdateNotificationSettingsRequest) (*model.NotificationSettings, error)
  func (s *Service) AddChannelDevice(ctx context.Context, userID, tokenID vo.Id, req model.AddChannelDeviceRequest) (*model.AddChannelDeviceResult, error)
  func (s *Service) UpdateChannelDevice(ctx context.Context, userID, tokenID vo.Id, req model.UpdateChannelDeviceRequest) (*model.DeviceResult, error)
  func (s *Service) RemoveChannelDevice(ctx context.Context, userID vo.Id, req model.RemoveChannelDeviceRequest) (*struct{}, error)
  ```
- Handlers: closures like `StartChannelLink` passing `middleware.TokenIDFromCtx(ctx)`; `thisSession` = stored `SessionID` parses and equals the caller's token row id.
- New error codes: `notification.device_session_required` "Turn this on in the Econumo app you are signed in to." (channel-neutral; add/update with a non-session token) and `notification.push_unavailable` "Push notifications are not available on this server." (add/update while push is not offered). `remove-channel-device` and `disconnect-channel` work whenever the caller owns the row, push offered or not, any full-scope token.
- `AddChannelDevice` (one transaction, user row lock via `lockedSessionGeneration`): validation (field errors: `provider` must be `webpush`; `subscription` endpoint via `NormalizeEndpoint`; `subscription.keys` via `ParseSubscriptionKeys`; `label` 1-64 runes after trim; `hideDetails` required). Then: `publicKey != PublicKeyB64(key)` → `keyChanged`; `replaces` given and not the caller's webpush row → `replacedGone`; `PushDestinationByAddress` owned by another user → `taken`; same user + same keys + same session + same instance → in-place `UpdateDestinationData` (label stays in `display_name`; `hideDetails`, failures 0, expired false, inactiveSince nil) → `ok` with the kept id; otherwise remove the caller's own same-endpoint row, `InsertDestinationIfAbsent` (not inserted → return `taken` AND roll back the whole transaction, so `replaces` and own-row removals undo), remove `replaces`, then if the caller has more than 10 rows remove the oldest ones other than the new id. On `ok` (new or kept id) call `reqctx.SetIdempotencyResource(ctx, id.String())` inside the transaction. Refusals are 200 and record no resource.
- `UpdateChannelDevice`: session-only; `hideDetails` must be `false` (missing or `true` → field error); unknown id → `gone`; `SessionID != tokenID` → `notBound`; else `UpdateDestinationData` → `ok`.
- `get-settings`: `webpush` entry after inbox when push is offered or the user has webpush rows, never when `Deps.Desktop`; `Available` = offered; `PublicKey` only when offered (never call `PublicKeyB64(nil)`); state: `Corrupt` or missing keys or `Failures >= 3` or instance mismatch (or provider off) → `repair`; `Expired` → `expired`; session not live → `signedOut`; else `active`. `PresenterIsLiveSession` errors propagate.

- [ ] **Step 1: Write failing tests.**
  - `device_test.go` (service + sqlite repo): `TestAddDevice_OkReturnsActiveDevice` (listed by `GetSettings` with `thisSession`, `hideDetails` echoed, order inbox→webpush→telegram); `TestAddDevice_RepeatKeepsIDAndPendingDeliveries`; `TestAddDevice_KeyChanged`; `TestAddDevice_TakenByOtherUser` (other row untouched); `TestAddDevice_ReplacedGone` (nothing written); `TestAddDevice_SameUserNewKeysGetsNewID` (old id gone, its pending deliveries `skipped`); `TestAddDevice_ReplacesRemovesOld`; `TestAddDevice_Cap` (10 + replace → 10, no unrelated eviction; 10 + new → oldest removed); `TestAddDevice_ValidationErrors` (http endpoint, off-allowlist host, bad p256dh, 15-byte auth, empty label, missing `hideDetails` → field errors without the endpoint in text); `TestAddDevice_PATRefused` (`device_session_required`); `TestAddDevice_PushOff` (`push_unavailable`); `TestUpdateDevice` (bound `false` → ok; other session → `notBound`; unknown → `gone`; `true` or missing → field error); `TestRemoveDevice_UnknownIsOk`, `TestRemoveDevice_WorksWhenPushOff`; `TestDisconnectChannel_RemovesAllPushDevices` (only the caller's, only webpush); `TestLinkRoutes_RefuseWebPush` (`notification.channel_unsupported`); `TestSettings_CorruptDeviceListedAsRepairAndRemovable`; `TestSettings_NoWebPushInDesktopMode`; `TestSettings_DevicesListedWhenProviderOff` (available false, empty publicKey).
  - `internal/server/notification_device_test.go` (real `server.BuildAPI`, real `login-user` sessions, not authstub): two sessions of one user; session 1 adds a device → `get-settings` and `update-settings` from session 1 report `thisSession` true, from session 2 false; session 2's update → `notBound`; a validation failure's access-log line (captured slog) has no endpoint.
  - `internal/server/notification_device_pgsql_test.go` (`enginecompare` tag) `TestAddDevice_ConcurrentTakenRollsBack`: user B has an old device with a pending delivery and sends add with `replaces` = old for endpoint E; user A's add for E runs in a transaction that inserts and holds before commit; B's insert blocks on the unique index, A commits, B gets zero rows → `taken`; afterwards A owns E, B's old device and its pending delivery still exist.
  - `internal/server/idempotency_test.go`: add-channel-device `ok` replayed with the same key → 409 with top-level `resourceId` = device id (new and kept-id cases); a `taken` replay → 409 without `resourceId`; a 400 validation failure → the key is released and a corrected retry with it succeeds.
  - apiparity: `Scenario.WebPush bool` and a composable `WithWebPush()` option (fixed test VAPID key hard-coded in the catalogue, `webpush.Fake` through `Seams.WebPush`); `HarnessOptions` collects every option instead of returning early. Scenarios: `get-settings` with push on; add `ok`, `keyChanged`, `taken` (another user enrols E first), `replacedGone`; update `ok` and `notBound` using the captured `data.device.id`; remove (captured id); readonly user add/update/remove (allowlisted: not 402); PAT add → `device_session_required`, PAT remove ok. Fixed endpoint `https://fcm.googleapis.com/fcm/send/apiparity-1`, fixed subscription keys. Regenerate goldens and inspect.
  - Swagger: update the `get-settings` description (webpush entry), new routes document 200/400/401/500 and no 402.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/notification/... ./internal/server/ ./internal/test/apiparity/ ./internal/test/i18ntest/ ./internal/web/...`, `make swagger`, `make go-lint` → PASS, diffs inspected.
- [ ] **Step 5: Commit** `feat: Push device routes and settings entry`.

### Task 7: Inactive device sweep

**Files:**
- Create: `internal/notification/sweep.go`, `sweep_test.go`
- Modify: `worker.go` (sweep in the reconcile loop after `reconcileAll`, every tick), `repo/destination.go` + queries + adapters + fakes (`ListDestinationsByProvider(ctx, provider)` returning raw rows, `Corrupt` included)

**Interfaces:**
- Produces: `func (s *Service) SweepDevices(ctx context.Context, now time.Time, lease Lease) error`
- For every `webpush` row of every user (independent of `UsersToReconcile` and of whether push is offered): inactive = `Corrupt` OR missing keys OR session not live (missing token row = not live) OR `Expired` OR `Failures >= 3` OR instance mismatch OR push not offered. A `Corrupt` row is rewritten by `UpdateDestinationData` to the valid tombstone `{"failures":3,"inactiveSince":now}` (state `repair`, removable, ages out). Inactive with `InactiveSince == nil` → set now; active with it set → clear; `InactiveSince` older than 90 days → in a fenced transaction re-read the row, repeat the check, remove through `remove`. Every field write uses `UpdateDestinationData`, so a concurrent enrolment or privacy change wins.

- [ ] **Step 1: Failing tests** `TestSweep_SetsClearsDeletes`: token purged → set; a rebind (new active row) unaffected; 90 d + 1 s later → deleted, its pending deliveries skipped; active again before 90 days → cleared and kept; push off → clock starts; a user with the low-balance rule off (outside reconciliation) still swept. `TestSweep_CorruptAndHealthy`: one corrupt and one healthy row → corrupt becomes the tombstone, listed `repair`, removable through `remove-channel-device`, deleted after 90 days; healthy untouched. `TestSweep_LosesToConcurrentUpdate`: data changed between the sweep's read and write → the sweep's write does not overwrite it.
- [ ] **Step 2-4:** FAIL → implement → PASS (`go test ./internal/notification/...`, `go vet ./...`).
- [ ] **Step 5: Commit** `feat: Sweep push devices inactive for 90 days`.
- [ ] **Step 6: CI checkpoint.** `git push -u origin feature/web-push-notifications`; wait for `go-tests.yml` (coverage gate, PostgreSQL repo suite, engine parity) green; fix and push until it is.

### Task 8: Service worker push handlers

**Files:**
- Modify: `web/sw/sw.js`, `web/sw/sw.test.ts` (harness)

**Interfaces:**
- Produces: worker message `{type: 'capabilities'}` → reply on `event.ports[0]` `{push: 1}`; the existing `refresh` message keeps working (one `message` listener dispatching by type).
- `push`: `event.waitUntil(show(event.data))`; usable payload = JSON object with `v === 1`, string `title` and `tag`, numeric `expires` with `Date.now()/1000 <= expires`, and `url` a same-origin path; `body` optional (omitted → no body). Anything else (no data, bad JSON, `v` ≠ 1, missing or non-numeric `expires`, expired) → title `Econumo`, body `Open Econumo to see what's new.`, url `/`. Options: `body`, `tag`, `data: {url}`, `icon` and `badge` from the PWA icons in `web/public` (pick the manifest's 192 px icon and a monochrome badge if present, else the same icon).
- `notificationclick`: `event.notification.close()`; `event.waitUntil(open(url))`: accept only a string starting with `/` and not `//`, resolved against `self.location.origin` with the same origin, else `/`; focus a same-origin window client and `navigate` it, else `clients.openWindow`.

- [ ] **Step 1: Extend the harness**: listeners as arrays per event type; fake `self.registration.showNotification` / `getNotifications`; fake `self.clients.matchAll` / `openWindow` and window clients with `focus` / `navigate`; `waitUntil` collecting promises.
- [ ] **Step 2: Failing tests**: full payload → `showNotification('Low balance', {body, tag, data: {url: '/account/1'}, icon, badge})` awaited by `waitUntil`; payload without `body` → shown without body; expired, missing `expires`, `expires: "x"`, empty data, `v: 2`, garbage → fallback text and `/`; click with `https://evil.test/x` or `//evil.test/x` → opens `/`; click with an open client → `focus` + `navigate('/account/1')`; no client → `openWindow('/account/1')`; `capabilities` replies `{push: 1}` and `refresh` still replies.
- [ ] **Step 3-4:** `cd web && pnpm vitest run sw/sw.test.ts` FAIL → implement → PASS.
- [ ] **Step 5: Commit** `feat: Service worker shows web push notifications`.

### Task 9: SPA API layer, push store and support checks

**Files:**
- Modify: `web/src/api/dto/notification.ts`, `web/src/api/notification.ts`, `web/src/features/notifications/queries.ts` (+ test)
- Create: `web/src/features/notifications/push/store.ts`, `support.ts`, `label.ts`, `request.ts` (+ tests)

**Interfaces:**
- Produces:
  ```ts
  export interface PushDeviceDto { id: string; label: string; connectedAt: string; state: 'active'|'signedOut'|'expired'|'repair'; hideDetails: boolean; thisSession: boolean }
  export interface WebPushChannelDto extends NotificationChannelBaseDto { provider: 'webpush'; kind: 'device'; available: boolean; publicKey: string; devices: PushDeviceDto[] }
  export type AddChannelDeviceResult = { result: 'ok'; device: PushDeviceDto } | { result: 'keyChanged'|'taken'|'replacedGone' }
  // api/notification.ts (use writeConfig({ idempotencyKey }) from api/client.ts)
  addChannelDevice(body: AddChannelDeviceBody, idempotencyKey: string): Promise<AddChannelDeviceResult>
  updateChannelDevice(body: { provider: 'webpush'; deviceId: string; hideDetails: false }): Promise<{ result: 'ok'|'notBound'|'gone' }>
  removeChannelDevice(body: { provider: 'webpush'; deviceId: string }): Promise<void>
  // push/store.ts: localStorage key `econumo.push.<location.origin>.<userId>` (page origin, never the API host); `econumo.push.offered` global
  export interface RememberedDevice { deviceId: string; endpointHash: string }
  export interface PendingEnrollment { endpointHash: string; replaces?: string; idempotencyKey: string }
  export interface PushState { remembered?: RememberedDevice; pending?: PendingEnrollment; pendingRemoval?: string }
  export function readPushState(userId: string): PushState
  export function writePushState(userId: string, s: PushState): void
  export function otherUsersEndpointHashes(userId: string): string[] // remembered + pending hashes of every other user stored for this origin
  export function isPushOffered(): boolean; export function markPushOffered(): void
  export async function endpointHash(endpoint: string): Promise<string> // SHA-256 hex via crypto.subtle
  // push/support.ts
  export type PushSupport = 'supported' | 'ios-install' | 'unsupported'
  export function pushSupport(): PushSupport // secure context, not desktop, new URL(backendHost()).origin === location.origin (fails closed on a bad host), Notification + PushManager + serviceWorker + navigator.locks present; iOS not standalone → 'ios-install'
  export async function workerSupportsPush(timeoutMs?: number): Promise<boolean> // default 2000; navigator.serviceWorker.getRegistration() (never .ready), active worker must answer {push: 1}
  // push/request.ts
  export function pushRequestAllowed(token: string): boolean // getToken() === token && pushSupport() === 'supported' (origin check at the request boundary)
  // push/label.ts
  export function deviceLabel(ua: string, platform?: string): string // "iPhone", "iPad", "Mac · Safari", "Windows · Chrome", "Android · Chrome", fallback "Browser"; ≤ 64 chars
  ```

- [ ] **Step 1: Failing tests**: store round-trip; per-user isolation; the same state is read after `backendHost()` changes (custom host set and cleared); `otherUsersEndpointHashes` excludes the given user and includes pending hashes; `pushSupport` matrix (http → unsupported; desktop → unsupported; other API host → unsupported; malformed stored host → unsupported; no `navigator.locks` → unsupported; iOS Safari not standalone → ios-install; all present → supported); `workerSupportsPush` false for no registration, a worker that never answers (timeout), an answer without `push`; true for `{push: 1}`; `pushRequestAllowed` false after a token or host change; `deviceLabel` cases; `channelOf(settings, 'webpush')` typed; `addChannelDevice` sends the given `Idempotency-Key`.
- [ ] **Step 2-4:** `cd web && pnpm vitest run src/features/notifications src/api` FAIL → implement → PASS; `pnpm exec tsc -b` clean.
- [ ] **Step 5: Commit** `feat: Push API client, device store and support checks`.

### Task 10: Push operations (enrol, turn off, repair, cleanup, App lock)

**Files:**
- Create: `web/src/features/notifications/push/operations.ts`, `operations.test.ts`

**Interfaces:**
- Consumes: Tasks 8-9.
- Produces:
  ```ts
  export interface PushContext { userId: string; token: string }
  export type TurnOnResult = 'on' | 'denied' | 'failed'
  export async function turnOnPush(ctx: PushContext, permission: Promise<NotificationPermission>): Promise<TurnOnResult>
  export async function turnOffPush(ctx: PushContext): Promise<void>
  export async function repairPush(ctx: PushContext): Promise<void> // fetches fresh settings itself
  export async function cleanupPushFor(userId: string, opts: { forget: boolean; removeRemote: boolean; forced?: boolean }): Promise<void>
  export async function onAppLockChanged(ctx: PushContext): Promise<void>
  export function appLockOn(userId: string): boolean // activeConfig()?.userId === userId: App lock ENABLED for this user, whether or not the tab is locked
  ```
- Locking: normal operations run inside `navigator.locks.request('econumo-push', …)`. After every `await` and before every request they stop unless `pushRequestAllowed(ctx.token)`. A browser without the push APIs makes every operation a no-op that resolves (plain HTTP keeps App lock and sign-out working).
- Fresh state: `repairPush`, the `keyChanged` path and 409 handling call `notificationApi.getNotificationSettings()` under the lock (never the TanStack cache, which may be hydrated from storage) before any unsubscribe or remove decision; a failed fetch changes nothing.
- `turnOnPush`: the caller passes `Notification.requestPermission()` started synchronously in the tap; the button is enabled only after `workerSupportsPush()` resolved true. Inside the lock: re-check `workerSupportsPush()`; fresh settings (`available`, `publicKey`); `pushManager.subscribe({userVisibleOnly: true, applicationServerKey: publicKey})`; write `pending {endpointHash, replaces?, idempotencyKey: uuidv7()}` BEFORE the POST; POST `hideDetails: appLockOn(userId)`.
- Enrolment recovery (all bounded, one retry each):
  - `ok` → remembered `{deviceId, endpointHash}`, pending cleared.
  - `keyChanged` → fresh settings, unsubscribe, subscribe with the new key, new pending with a new key, POST once more; a second `keyChanged` → `failed`.
  - `taken` → unsubscribe, subscribe afresh (new endpoint), new pending and key, POST once more; a second `taken` → `failed`.
  - `replacedGone` → drop `replaces`, forget remembered, retry once as a fresh enrolment.
  - Network error or timeout (outcome unknown) → keep pending; a later attempt reuses its key only while the live subscription's hash equals `pending.endpointHash`; a different or missing live subscription → drop pending, start fresh with a new key.
  - 409 with `resourceId` → adopt only if fresh settings list that id with `thisSession`; not listed (removed meanwhile) → forget, unsubscribe a matching subscription, result `failed`, no automatic re-enrolment.
  - 409 without `resourceId` (the first request ended in a refusal) → fresh settings, decide again with a new key.
- `turnOffPush`: write `pendingRemoval = deviceId` before anything; unsubscribe a matching subscription; close displayed notifications; `remove-channel-device`; clear remembered and `pendingRemoval` only after the remove succeeds. A remaining `pendingRemoval` is retried by `repairPush` even when permission is denied or push is unavailable, and that device id is never re-enrolled or adopted.
- `repairPush` (spec "Subscription health" rules 1-4, then pending recovery): rule 1 unsubscribes a live subscription whose hash is in `otherUsersEndpointHashes`; rule 2 forgets a remembered device missing from fresh settings and unsubscribes only a matching subscription; rule 3 re-enrols with `replaces` when the remembered device is `signedOut`, not `thisSession`, the key differs, there is no or a different subscription, or `hideDetails` is false while `appLockOn`; rule 4 sends `update-channel-device {hideDetails: false}` when listed `hideDetails` is true and `!appLockOn`. Runs no analytics events.
- `cleanupPushFor` (local cleanup): retires (unsubscribes) a live subscription whose hash matches that user's remembered OR pending hash, re-reading `getSubscription()` right before unsubscribing; closes displayed notifications through `navigator.serviceWorker.getRegistration()`; `removeRemote` sends `remove-channel-device` best effort while `pushRequestAllowed`; `forget` drops that user's stored state, else keeps remembered for later repair. `forced: true` (session already gone) takes no lock, ignores token checks, never sends a request, and is used only with a captured outgoing `userId`; it may run while a locked operation is waiting.
- `onAppLockChanged`: if `appLockOn(userId)`: `cleanupPushFor(userId, {forget: false, removeRemote: false})` (remembered or pending) and close notifications, then, only if online and supported, re-enrol with `hideDetails: true` and `replaces` = the remembered id; offline → stop, `repairPush` re-enrols at the next start or reconnect. If App lock is off: run `repairPush` (rule 4 relaxes).

- [ ] **Step 1: Failing tests** (fakes for `PushManager`, `Notification`, `navigator.locks`, `serviceWorker.getRegistration`; msw for the API):
  - turn on: granted → subscribe with `userVisibleOnly: true` and the fresh key; pending written before the POST; `ok` → remembered, pending cleared; denied → `denied`, nothing stored; a silent old worker → `failed`, nothing subscribed.
  - first opt-in during rotation: `keyChanged` then `ok` with the new key; two `keyChanged` → `failed`.
  - `taken` → one fresh-subscription retry with a new idempotency key; two → `failed`.
  - ambiguous POST then retry with the same live subscription → same key; live hash changed → new key, old pending dropped.
  - 409 with a listed `resourceId` → adopted; with an unlisted one → forgotten, unsubscribed, no re-enrolment; 409 without → decided again with a new key.
  - turn off: `pendingRemoval` written before unsubscribe; remove fails → `repairPush` retries the removal with permission denied and with push unavailable, never re-enrols that id; the removed device stays removed.
  - repair with stale hydrated settings in the query cache but a fresh fetch listing the device → no unsubscribe.
  - two overlapping `repairPush` calls (start-up and settings page) → one add request.
  - rules 1-4 as in Interfaces; rule 4 does not fire for a PIN-enabled, currently unlocked tab.
  - token changes, or `backendHost()` changes, while an operation awaits → no further request, no state write, and a subscription created for a pending enrolment is retired by the next `cleanupPushFor`.
  - `cleanupPushFor` forced while a locked enrolment of the same user is awaiting its POST (the POST then 401s) → cleanup completes without the lock and retires the pending subscription; the enrolment does not write remembered state.
  - `onAppLockChanged` with only a pending enrolment, offline → subscription retired, notifications closed, no request; online → re-enrolled with `hideDetails: true`.
  - plain HTTP (no push APIs) → every operation resolves without throwing.
- [ ] **Step 2-4:** `cd web && pnpm vitest run src/features/notifications/push` FAIL → implement → PASS; `pnpm exec tsc -b`.
- [ ] **Step 5: Commit** `feat: Push enrolment, repair and cleanup`.

### Task 11: Settings row, prompt card, and app integration points

**Files:**
- Create: `web/src/features/notifications/PushRow.tsx` (+ test), `PushPromptCard.tsx` (+ test), `push/usePushHealth.ts` (+ test), `push/session.ts` (+ test)
- Modify: `web/src/features/notifications/ChannelsSection.tsx` (registry `webpush: PushRow`), `NotificationsPage.tsx` (prompt card on top, health on open), `web/src/features/inbox/LowBalanceSection.tsx` (prompt card when it has warnings), `web/src/api/client.ts` (401), `web/src/features/auth/queries.ts` (`startSession`), `web/src/features/auth/oauthQueries.ts` (`useExchangeHandoff`), `web/src/features/auth/LogoutPage.tsx`, `web/src/features/appLock/AppLockPage.tsx`, the authenticated layout (where other post-auth effects run) for `usePushHealth`, `web/src/lib/metrics.ts`, `web/src/lib/offline-coverage.test.ts` (only if a direct push call needs listing), `locales/*.json`

**Interfaces:**
- Consumes: Tasks 9-10.
- Produces (`push/session.ts`):
  ```ts
  export async function prepareSessionSwitch(nextUserId: string): Promise<void> // before setToken: if getSessionUserId() differs from nextUserId (or a forced cleanup is still running), await the forced cleanup of the outgoing user, bounded 2 s
  export function forcedSignOut(outgoingUserId: string | null): Promise<void> // the 401 routine: forced cleanupPushFor bounded 2 s; tracked so prepareSessionSwitch can await it
  ```
- `client.ts` 401: keep the existing `ownsIts401` exceptions; act only when the failed request's `Authorization` bearer equals the current `getToken()`; capture `getSessionUserId()` BEFORE `removeToken()`; reject at once; start `forcedSignOut(outgoing)` and navigate to `/login?reason=expired` after it settles, only if `getToken()` is still null (no newer session).
- `startSession` and `useExchangeHandoff.onSuccess`: `await prepareSessionSwitch(user.id)` before `setToken`. `setToken` itself stays synchronous and unchanged.
- `LogoutPage`: capture the user id, `await cleanupPushFor(user, {forget: true, removeRemote: true})` bounded 3 s, then the existing logout.
- `AppLockPage`: after `writeConfig(…)` on enable, `await onAppLockChanged(ctx)` before reporting success; after disabling, fire `onAppLockChanged(ctx)` without awaiting.
- `usePushHealth`: runs `repairPush` once per authenticated app start, again on the `online` event and when the notifications page opens; does nothing unless `pushSupport() === 'supported'` and the user has a remembered device, a pending enrolment or a pending removal.
- `PushRow`: this-device line states `checking` (button disabled until `workerSupportsPush()` resolves), Turn on / On + Turn off / Turn on again; other devices with state text and Remove (Remove works on any browser, push support not needed); `ios-install` and `unsupported` lines; `denied` text after a denied permission. Turn on calls `Notification.requestPermission()` synchronously in the click handler and passes the promise to `turnOnPush`.
- `PushPromptCard`: shown when supported, worker check true, permission `default`, this device not on, and `isPushOffered()` false; `markPushOffered()` runs in an effect after the card actually rendered.
- Offline: every push write control (row buttons, prompt Turn on) disabled when `!useOnline()`.
- Copy keys (en): `notifications.settings.push` "Push notifications", `push_this_device` "This device", `push_turn_on` "Turn on", `push_turn_off` "Turn off", `push_on` "On", `push_turn_on_again` "Turn on again", `push_remove` "Remove", `push_connected_on` "Connected {date}", `push_state_signed_out` "Signed out", `push_state_expired` "Not reachable", `push_state_repair` "Needs to be turned on again", `push_denied` "Notifications are blocked for Econumo in this browser. Allow them in the browser settings, then try again.", `push_ios_install` "Add Econumo to your Home Screen to get notifications on this iPhone.", `push_unsupported` "This browser can't show notifications."; `notifications.prompt.title` "Get warnings on this device", `notifications.prompt.turn_on` "Turn on", `notifications.prompt.not_now` "Not now". All 11 catalogues, `{date}` kept.
- Metrics: a successful manual turn on / turn off / remove fires `NOTIFICATION_CHANNEL_CONNECT` / `NOTIFICATION_CHANNEL_DISCONNECT` with `{provider: 'webpush'}`; [Not now] fires the new `NOTIFICATION_PUSH_PROMPT_DISMISS: 'appNotificationPushPromptDismissed'`; silent repair fires nothing.

- [ ] **Step 1: Failing tests**:
  - PushRow states and texts above; button disabled while `checking` and when the worker check is false; Turn on calls `requestPermission` synchronously inside the click; remove of another device works with `pushSupport() === 'unsupported'`; every write disabled offline; events fired with `{provider: 'webpush'}` on success only.
  - PushPromptCard: shown once (offered marked after render, not before), hidden when permission is not `default`, unsupported, worker check false, or this device on; offline → Turn on disabled; [Not now] fires the metric; LowBalanceSection shows it only with ≥ 1 warning.
  - `client.ts`: a 401 for a stale bearer leaves the current token; a 401 for the current bearer removes it, runs forced cleanup for the captured user and navigates only if no new token appeared meanwhile; `ownsIts401` routes untouched.
  - `prepareSessionSwitch`: user B signing in while A's forced cleanup is pending → B's `setToken` happens after A's subscription was retired; B's subscription survives; same-user sign-in does not wait.
  - `useExchangeHandoff` and `startSession` await it before `setToken`.
  - LogoutPage calls cleanup with `{forget: true, removeRemote: true}` before `logout()`; it still logs out when cleanup times out.
  - AppLockPage enable awaits `onAppLockChanged` before success; works on a plain-HTTP fake (no push APIs).
  - `metrics-coverage.test.ts` and `offline-coverage.test.ts` pass; the i18n key test passes for all 11 catalogues.
- [ ] **Step 2-4:** FAIL → implement → PASS: `cd web && pnpm vitest run src/features/notifications src/features/auth src/features/appLock src/features/inbox src/api src/lib && pnpm exec tsc -b && pnpm lint`; `go test ./internal/test/i18ntest/`.
- [ ] **Step 5: Commit** `feat: Push notifications in Settings, the Inbox prompt and sign-out/App lock`.
- [ ] **Step 6: CI checkpoint.** Push; wait for `go-tests.yml` and `web-tests.yml` green.

### Task 12: Regression plan, docs and rollout handoff

**Files:**
- Modify: `docs/regression-test-plan.md` (Notifications), `CLAUDE.md` (Low balance notifications: several channels per installation, web push per device, generic text under App lock; any `ECONUMO_NOTIFY_URL` mention left), `docs/webpush-setup.md` (operator rollout section)

- [ ] **Step 1: Regression items** (verifiable outcomes, 📱 where it applies): turn push on/off on this device; remove another device; App lock on → next warning shows generic text, and an unlocked tab with App lock on still gets generic text; explicit sign-out stops pushes; a password change (`update-password`) on another device → this device "Signed out", signing in again repairs it; a password reclaim (`reset-password`) → the device row is gone and the next start does not re-create it without Turn on; iOS Safari tab shows the Home Screen hint; cold iOS Home Screen receipt, tap opens the account; prompt shown once per browser profile; Telegram + two push devices each get one copy; key rotation → device repairs on next start; plain-http server shows no push row while App lock and sign-out still work; two users on one browser: A's warnings never appear after B signs in. Telegram items use `ECONUMO_NOTIFY_TELEGRAM_TOKEN`.
- [ ] **Step 2: Rollout handoff** in `docs/webpush-setup.md` and the PR body: generate one key per environment (test, beta, production) with `econumo notify:webpush-key`, store `ECONUMO_NOTIFY_WEBPUSH_KEY` in that environment's persistent env file or secret store (never regenerated on deploy); BEFORE the deploy that carries this change, replace `ECONUMO_NOTIFY_URL=telegram://<token>@telegram` with `ECONUMO_NOTIFY_TELEGRAM_TOKEN=<token>` on every edge/production installation (a leftover non-empty `ECONUMO_NOTIFY_URL` fails boot); after the deploy, `get-settings` on each environment lists `webpush` with `available: true`.
- [ ] **Step 3:** `grep -rn ECONUMO_NOTIFY_URL --exclude-dir=node_modules --exclude-dir=superpowers internal cmd web/src docs deploy deployment .env.example CLAUDE.md` → only the boot-error message, its test and the rollout note.
- [ ] **Step 4: Commit** `docs: Regression items, guides and rollout for web push`.

# Web Push Notifications Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a `webpush` low-balance delivery channel (per device, cloud default) and let an installation offer several channels at once, each configured by its own environment variables.

**Architecture:** A stdlib Web Push client (`internal/infra/webpush`: RFC 8291 encryption, RFC 8292 VAPID, endpoint allowlist, checked transport) becomes a second `Sender` of `internal/notification`, whose single-provider assumptions (one `provider`, one dispatch pass, Telegram error sentinels, fence without a generation) are generalised. Push devices are `notification_destinations` rows (no schema change) bound to the session that enrolled them; every push carries the full warning (App lock does not affect push, owner decision 2026-12-07) and the server sends only to devices whose bound session is live. The SPA gets a push module (enrol, repair, sign-out), a settings row, a one-time prompt, and service-worker `push`/`notificationclick` handlers.

**Tech Stack:** Go 1.27 stdlib (`crypto/ecdh`, `crypto/ecdsa`, `crypto/hkdf`, `crypto/aes`, `crypto/cipher`, `net/http`, `net/http/httptrace`), sqlc (sqlite + pgsql), React 19 + TanStack Query + vitest, service worker (`web/sw/sw.js`).

**Spec:** `docs/superpowers/specs/2026-12-06-web-push-notifications-design.md` (builds on `docs/superpowers/specs/2026-12-04-low-balance-notifications-design.md`). Read both before any task.

## Global Constraints

- Go: `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go` (go is not on PATH). Compile checks use `go vet ./...` (compiles test files; `go build` does not). Files with a build tag are vetted with that tag too: `go vet -tags enginecompare ./internal/...`.
- Env vars: `ECONUMO_NOTIFY_TELEGRAM_TOKEN`, `ECONUMO_NOTIFY_WEBPUSH_KEY`. A non-empty `ECONUMO_NOTIFY_URL` fails boot with exactly `ECONUMO_NOTIFY_URL was replaced by ECONUMO_NOTIFY_TELEGRAM_TOKEN`; an empty one is treated as unset. No config error repeats a value.
- Provider constants `model.ProviderWebPush = "webpush"` (added in Task 4); channel kind `model.ChannelKindDevice = "device"`.
- Endpoint host allowlist (DNS-label suffix match): `fcm.googleapis.com`, `push.services.mozilla.com`, `push.apple.com`, `notify.windows.com`.
- Limits: 10 push devices per user; payload JSON ≤ 3,000 bytes; record size 4096; JWT `exp` now+12h, reused until 1 h before expiry; HTTP timeout 15 s; response body read ≤ 4 KiB; TTL floor 60 s; inactive devices deleted after 90 days; `failures >= 3` = repair.
- Device states (wire): `active`, `signedOut`, `expired`, `repair`. `add-channel-device` results: `ok`, `keyChanged`, `taken`, `replacedGone`. There is no `update-channel-device` route.
- Never log or put in an error an endpoint, `p256dh`, `auth`, the VAPID private key, a payload or a device label. The label is returned only to its owner in the device DTO. A web push outcome WARN carries exactly `destination_id`, the outcome class (`err_type`) and, for HTTP answers, `http_status`; existing Telegram log lines are unchanged. Storage errors on the device routes reach the HTTP layer only as an error whose text is the error's type (`deviceStorageError(err)`), because the access logger records error text. Tests use sentinel values and assert their absence from logs, errors and responses.
- The SPA build exposes no `ECONUMO_*` environment variable wholesale: `web/vite.config.ts` drops `ECONUMO_` from `envPrefix` and defines only `import.meta.env.ECONUMO_VERSION` and `import.meta.env.ECONUMO_COMMIT` explicitly (Task 1), so a server credential in the dev shell never reaches a client module.
- Channel order in `get-settings`: inbox, webpush, telegram. Push is never listed in desktop mode (`cfg.Mode == config.ModeDesktop`).
- Copy is channel-neutral outside a channel's own row; every new key in all 11 `locales/*.json` (`en` reference; de Sie, nl u, fr vous, pt European). Frontend keys are used as literal `t('…')` calls (the coverage scanner reads literals).
- sqlc: edit `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql` (ASCII only, `;` at the end of the statement line), then `go generate ./internal/infra/storage/sqlc` from the repo root. A new query is not usable until it is added to the `querier` interface in `internal/notification/repo/repo.go`, passed through in `repo/sqlite.go`, converted in `repo/pgsql.go`, exposed on the service-facing interface in `internal/notification/repository.go`, and implemented by the in-memory fakes in `internal/notification/*_test.go`. Provider lists use the existing JSON-list pattern (`query/sqlite/notifications.sql` near line 20).
- Repo rules (CLAUDE.md): comments only for non-obvious why; regenerate swagger (`make swagger`) and goldens (`UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`) and inspect diffs; new write controls read `useOnline`; new user actions fire a `METRICS` key.
- Local test runs: only the unit tests and typecheck for what a task changed. PostgreSQL repo tests run locally only when `DATABASE_TEST_PGSQL_URL` is set (`DBTEST_ENGINE=pgsql go test -tags enginecompare ./internal/notification/...`); otherwise CI covers them. Web checks run from `web/`: `pnpm exec tsc -b`, `pnpm lint`, `pnpm vitest run <paths>`.
- Test commands name whole packages without `-run` filters (a filter applies to every listed package). Swagger and goldens are regenerated BEFORE running the guards that check them.
- CI checkpoints: after Task 7 and after Task 11, push the branch and wait for green before continuing. `go-tests.yml` (`make go-test` with the 80% aggregate coverage gate, PostgreSQL repo suite, engine parity) runs only when `cmd/`, `internal/`, `icons/`, `prompts/`, `go.*` or `Makefile` change; `web-tests.yml` runs for `web/`, `locales/`, `icons/`, `cmd/`, `internal/`. A push that changes only `web/` or `locales/` starts no Go run, so the Go-side guards it affects (`go test ./internal/test/i18ntest/`) run locally in that task.

## Shared contracts (every implementer reads this)

Dependencies: Tasks 1+2 → 3; 4 → 5; 3 → 5, 6; 5 → 6 → 7; 8+9 → 10 → 11; 6 → 9 (wire shapes). Run in numeric order.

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
type Message struct { Endpoint string; P256dh *ecdh.PublicKey; Auth []byte; Payload []byte; Deadline time.Time }
type Client interface { Send(ctx context.Context, m Message) error }
func New(signer *Signer, now func() time.Time) Client // production transport; TTL = floor(Deadline - now()) computed after encryption and signing, immediately before http.Client.Do
var ErrPermanent, ErrTemporary, ErrUnknown, ErrGone, ErrForbidden error // ErrForbidden wraps ErrPermanent
var ErrNotAttempted error // TTL under 60 s at the moment of transmission; no request was made
type StatusError struct { Code int; Class error }           // Unwrap() = Class; Error() = "webpush: status <code>"
type RetryAfterError struct { Code int; After time.Duration } // Unwrap() = ErrTemporary

// internal/notification (Task 4)
var ErrSendPermanent, ErrSendTemporary, ErrSendUnknown, ErrSendGone, ErrSendForbidden error
var ErrSendNotAttempted error // the sender decided not to transmit (TTL under 60 s); nothing was sent
type SendRetryAfter struct { After time.Duration }           // Unwrap() = ErrSendTemporary
type SendStatus interface { HTTPStatus() int }               // optional, for the WARN log
// The existing `Lease` interface (repository.go, Acquire/Renew/Release/Fence) is unchanged; the held lease is:
type LeaseHold struct { Generation int64; Fence func(context.Context) error }
type PushContent struct { Tag, Title, Body, URL string; Expires int64 }
type Message struct {
    Text     string       // telegram
    Push     *PushContent // webpush
    Lifetime time.Time    // activatedAt + 24h; set by common prepare for EVERY provider (Task 4)
    Deadline time.Time    // webpush: earlier of the window close today and Lifetime (Task 5); other providers: = Lifetime
}
type Recipient struct {
    UserID, DestinationID vo.Id
    Provider, Address, SenderInstanceID string
    Data model.DestinationData
}
func (s *Service) Providers() []string // registered senders in fixed order: webpush, telegram
func (s *Service) DispatchOnce(ctx context.Context, provider string, now time.Time, lease LeaseHold) error
func (s *Service) MaintainOnce(ctx context.Context, now time.Time, lease LeaseHold) error // ExpireClaims (all providers) + retryOutcomes
func (s *Service) AddSenderForTest(snd Sender) // additive; UseSenderForTest keeps replacing

// internal/model (Task 5)
type DestinationData struct {
    P256dh string `json:"p256dh,omitempty"`; Auth string `json:"auth,omitempty"`
    SessionID string `json:"sessionId,omitempty"`
    Failures int `json:"failures,omitempty"`; Expired bool `json:"expired,omitempty"`
    InactiveSince *time.Time `json:"inactiveSince,omitempty"`
}
// model.Destination gains: Corrupt bool // stored data did not decode; Data is zero
```

## Review Focus

1. **Explicit sign-out with push on** (online, offline, or with a hung request) — expected: the push cleanup finishes within its 3 s bound (the logout request itself keeps today's behaviour); the browser subscription is unsubscribed when it is this user's remembered or pending one (offline too); online, the server row is removed with the captured token, then the existing logout ends the session, so later warnings are not sent to this browser; after the token is gone a second local pass unsubscribes a subscription an enrolment in another tab finished meanwhile; a subscription that is not this user's is left alone. Pinned in Task 10 (`signOutPush`) and Task 11 (LogoutPage).
2. **Lost enrolment answer** (the add committed, its answer never arrived), then: the app restarts, the same user signs in again, or the user taps Turn off. Expected: health sends the same live subscription again and adopts the device it created (re-bound to the current session when the session changed); Turn off first finishes that enrolment, then removes the device it created, so nothing is left listed. Pinned in Task 6 (endpoint-idempotent add) and Task 10.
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
  - `web/vite.config.test.ts` (new): with `ECONUMO_NOTIFY_WEBPUSH_KEY=sentinel-key`, `ECONUMO_NOTIFY_TELEGRAM_TOKEN=1:sentinel-token`, `ECONUMO_VERSION=9.9.9`, `ECONUMO_COMMIT=abc123` in `process.env`, start Vite with `createServer` (middleware mode) from this config and `transformRequest` a fixture module that reads `import.meta.env` → the output contains `9.9.9` and `abc123` and neither sentinel.
- [ ] **Step 2: Run** `go test ./internal/config/ ./cmd/econumo/ ./internal/server/` and `cd web && pnpm vitest run vite.config.test.ts` → FAIL.
- [ ] **Step 3: Implement.** Delete `parseNotifyURL`/`parseNotifyTelegram`; keep `telegramTokenRe`, `parseNotifyCheckInterval`. HTTPS-origin check for push: scheme `https`, no userinfo, path empty or `/`, no query or fragment. Update `server.go` callers. In `web/vite.config.ts`: `envPrefix: ['VITE_', 'WEBSITE_']` plus `define` entries for `import.meta.env.ECONUMO_VERSION` and `import.meta.env.ECONUMO_COMMIT` read from `process.env` (the only two the SPA reads; `web/src/lib/config.ts`).
- [ ] **Step 4: Docs.** `docs/webpush-setup.md`: what push needs (https `ECONUMO_URL` origin), `econumo notify:webpush-key` (Task 3), one key per installation kept permanently (rotating makes every device re-enrol on its next start), the desktop app never offers push. `docs/full.env.example`: both variables with one-line explanations; note that `ECONUMO_NOTIFY_URL` now fails boot.
- [ ] **Step 5: Run** the Step 2 commands, `go vet ./...` and `cd web && pnpm exec tsc -b` → PASS.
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
- Internal seam for tests: `newClient(signer *Signer, now func() time.Time, t transportConfig) Client` where `transportConfig{ resolve func(ctx context.Context, host string) ([]netip.Addr, error); allowed func(netip.Addr) bool; rootCAs *x509.CertPool; timeout time.Duration; beforeDo func() }` (`beforeDo` is a test hook run after encryption and signing, just before the TTL is computed); `New` uses the system resolver, the public-address predicate, system roots, 15 s and no hook.
- `Send` order: encrypt, sign, run `beforeDo`, compute `TTL = floor(Deadline - now())`; under 60 → `ErrNotAttempted` with no request; else set the header and call `Do`.
- Request headers: `Content-Encoding: aes128gcm`, `Content-Type: application/octet-stream`, `TTL`, `Urgency: high`, `Authorization` from `Signer.Authorization(Audience(endpoint))`. No `Topic`. `Send` does not re-validate the endpoint (enrolment normalised it).
- Classification order in callers: `RetryAfterError`, then `ErrForbidden`, then `ErrGone`, `ErrPermanent`, `ErrTemporary`, `ErrUnknown`. Every HTTP-answer error carries its status code (`StatusError` or `RetryAfterError`).
- Pre-transmission rule: `httptrace.ClientTrace.GotConn` never fired → `ErrTemporary` (DNS, refused address, dial, TLS handshake all happen before it); `GotConn` fired and no response → `ErrUnknown`.

- [ ] **Step 1: Write failing tests.**
  - `TestNormalizeEndpoint`: accept `https://fcm.googleapis.com/fcm/send/abc`, `https://web.push.apple.com/QK?x=1`, `https://wns2-par02p.notify.windows.com/w/?token=a`, `https://updates.push.services.mozilla.com:443/wpush/v2/x` (port dropped), `HTTPS://FCM.GOOGLEAPIS.COM/x` (host lowered, path kept); reject `http://fcm.googleapis.com/x`, `https://evilfcm.googleapis.com.attacker.test/x`, `https://xfcm.googleapis.com/x`, `https://u:p@fcm.googleapis.com/x`, `https://fcm.googleapis.com:8443/x`, `https://fcm.googleapis.com/x#f`, `https://127.0.0.1/x`, `/relative`.
  - `client_test.go` `TestClient_Classification` (response classes only, `httptest.NewTLSServer` with `allowed` returning true and `rootCAs` from the server certificate): 201/200/202 → nil; 204 → `ErrUnknown`; 404, 410 → `ErrGone`; 429 + `Retry-After: 30` → `RetryAfterError{429, 30s}`; 429 + HTTP-date → duration until it; 503 + `Retry-After` → `RetryAfterError`; 503 without, 500/502/504/408 → `ErrUnknown`; 403 → `ErrForbidden` and `errors.Is(err, ErrPermanent)`; 400/401/413/418 → `ErrPermanent`; 301 → `ErrPermanent` with the redirect not followed; every HTTP-answer error exposes its numeric status; request headers as above; body opens with the Task 2 decryptor.
  - `TestClient_TTLAtTransmission`: Deadline 61 s ahead and `beforeDo` advancing the clock 2 s → `ErrNotAttempted`, zero requests reached the server; Deadline exactly 60 s ahead at `beforeDo` → one request with `TTL: 60`; Deadline 3600.9 s ahead → `TTL: 3600`.
  - `transport_test.go` (production transport through `newClient`): resolver answering `[8.8.8.8, 10.0.0.1]` with the real predicate → refused, `ErrTemporary`, no dial; `127.0.0.1`, `10.0.0.1`, `::1`, `169.254.1.1` alone → `ErrTemporary`; with a test predicate allowing loopback and the resolver mapping `example.com` to the test server, the dial goes to the checked address and TLS verifies `example.com` (the httptest certificate's name); `HTTPS_PROXY` set in the environment is ignored; a handler that streams 1 MiB is read at most 4 KiB (count through a test hook around the body reader); a handler that sleeps past a 200 ms `timeout` after reading the body → `ErrUnknown`; a server closed before the dial → `ErrTemporary`.
  - `TestClient_ErrorsCarryNoSecrets`: through the real HTTP path (400, 403, 410, 429, a refused dial, a timeout), every error's `Error()` lacks the endpoint, its path token, auth, key and payload. This is the HTTP-level secrecy test; Task 5 only feeds these error values through the notification adapter.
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
- Produces: the `internal/notification` block of Shared contracts, plus `DestinationRepository.DestinationRefs(ctx context.Context, userID vo.Id, providers []string) ([]DestinationRef, error)` (`DestinationRef{ID vo.Id; Provider string}`, no data decode). The existing `Lease` interface keeps its name; the held value is `LeaseHold`.
- `hydrateDestination`: a `webpush` row whose `data` does not decode is returned with `Corrupt: true` and zero `Data`, so no list aborts on one bad push row. Other providers keep today's behaviour (a malformed Telegram row still fails, as `repo/destination_integration_test.go` near line 127 asserts).
- `Providers()` lists every registered sender (Telegram when its client is set; others added in Task 5 or by `AddSenderForTest`) in the order webpush, telegram.
- `telegramSender.Send` maps `*telegram.RetryAfterError→SendRetryAfter` (checked FIRST: it wraps `telegram.ErrTemporary`), `telegram.ErrBlocked→ErrSendGone`, `ErrPermanent→ErrSendPermanent`, `ErrTemporary→ErrSendTemporary`, anything else → `ErrSendUnknown`. Only this adapter knows Telegram errors; `dispatch.go` no longer imports `internal/infra/telegram` for classification. Tests of Telegram behaviour keep returning Telegram errors from a fake `telegram.Client`; tests that stand in a whole fake `Sender` return neutral errors.
- `prepare` (common part, every provider) sets `msg.Lifetime = ActivatedAt + 24h` and `msg.Deadline = msg.Lifetime`; Task 5 narrows `Deadline` for webpush.
- `dispatchOne` classifies neutral errors in this order: `SendRetryAfter`, `ErrSendNotAttempted`, `ErrSendForbidden`, `ErrSendGone`, `ErrSendPermanent`, `ErrSendTemporary`, else unknown. `ErrSendNotAttempted`: status pending, `NextAttemptAt = msg.Deadline`, attempts not incremented, no failure WARN. Temporary/retry-after: when `now + wait >= msg.Lifetime` → status `skipped`, `ErrorKind "expired"`, else pending at `now + wait`.
- `outcome` gains `generation int64` and a destination effect `effect` (`none`, `remove`, `markExpired`, `bumpFailures`, `resetFailures`; Task 4 implements `remove` for Telegram `gone` and declares the others, Task 5 implements them). `recordOutcome(ctx, o, lease LeaseHold)`: fence; `FinishDelivery`; on `ErrClaimLost` log and return nil with no effect; apply the effect only when `o.generation == lease.Generation`, otherwise leave the destination untouched (the delivery result is still recorded). Effects run in this transaction, conditioned on the delivery's destination id and owner.
- Outcome order is per destination: `DispatchOnce` first retries the queue (under the queue mutex, in order); a due delivery whose destination still has an unwritten outcome in the queue is claimed and settled `pending` at `now + parkRecheck` with no send (the existing park), so it leaves the head of the due list and deliveries to other destinations proceed even when more than a batch of rows wait for the blocked one. So a later send's effect on a destination never lands before an earlier one's, and one device's failing write never stops the others.
- `MaintainOnce`: `retryOutcomes(lease)` then `ExpireClaims(ctx, now)` (all providers, unchanged query). `DispatchOnce(provider)` no longer expires claims; returns `ErrBotUnknown` only for its own provider.
- Worker `hold`: `lease := LeaseHold{generation, fence}`; one maintenance loop (every `dispatchEvery`, regardless of configured senders) plus one `dispatchLoop(provider)` per `svc.Providers()`; `ErrBotUnknown` idles only that loop.
- `createDeliveries` uses `DestinationRefs(userID, s.Providers())`. In server fixtures that promote warnings on one service and dispatch on another (`glue_notification_facts_test.go` near line 135), the fake sender is registered on the PROMOTING service too, or it creates no deliveries.

- [ ] **Step 1: Write failing tests.**
  - `multidest_test.go` `TestPromotion_DeliversToEveryOfferedProvider`: two generic fake senders (`webpush`, `telegram`) registered with `AddSenderForTest`; a user with one Telegram and two webpush destinations → 3 deliveries; with only the Telegram sender registered → 1.
  - `repo/destination_integration_test.go` `TestDestinationRefs_NoDecode` and `TestDestinations_CorruptPushRowListed`: a webpush row with `data = 'not json'` → `DestinationRefs` lists it; `Destinations` returns it with `Corrupt` true next to a decoded healthy row; the existing malformed-Telegram test still passes.
  - `worker_test.go` `TestWorker_PushFlowsWhileTelegramUnknown`: Telegram sender instance unknown, generic `webpush` fake known → the push delivery is sent within one tick, the Telegram one stays pending; `TestWorker_ExpiresClaimsWithoutSenders`: a `sending` row whose claim expired and no sender registered → becomes `unknown` within one tick.
  - `dispatch_test.go`:
    - `TestRecordOutcome_LostClaimTouchesNoDestination`: a `gone` outcome whose claim was taken → destination present, delivery unchanged.
    - `TestRecordOutcome_OlderGenerationRecordsWithoutEffect`: same claim and destination, outcome produced under generation 1, first write fails, claim expires to `unknown` (claim id kept), retried by `MaintainOnce` under generation 2 → delivery result recorded as produced, destination not removed (Telegram `gone`), the fake sender's send count unchanged. Task 5 extends this test for `markExpired`, `bumpFailures`, `resetFailures`.
    - `TestDispatch_OutcomesApplyInOrder` (Task 5 makes it concrete with webpush effects): delivery 1's outcome write fails (injected), delivery 2 is due for the same destination → delivery 2 is parked (no send, attempts unchanged, pending at `now + parkRecheck`) until delivery 1's outcome is written; with (403 below the repair threshold, then success) and (success, then 403) the final `Failures` is 0 and 1 respectively, one send per delivery.
    - `TestDispatch_FailingWriteDoesNotBlockOthers`: device X's outcome write keeps failing → a delivery to device Y in the same and the next tick is sent and recorded; with 60 due rows for X ordered before Y's row (more than `dispatchBatch`), Y is sent within two ticks and X's rows are pending at `now + parkRecheck` with zero sends and unchanged attempts.
    - `TestDispatch_NotAttemptedWaitsUntilDeadline`: fake returns `ErrSendNotAttempted` → pending at `Deadline`, attempts unchanged, no WARN.
    - `TestDispatch_RetryBeyondLifetimeExpires`: `SendRetryAfter{2h}` with 1 h of lifetime left → `skipped` / `expired`; a Telegram `ErrTemporary` with 23 h left → pending at the backoff (Telegram retries keep working).
    - Existing Telegram dispatch tests: unchanged assertions (Telegram errors still come from the fake `telegram.Client`).
  - `sender_telegram_test.go` `TestTelegramSender_MapsErrors`: a stub `telegram.Client` returning each Telegram error (retry-after included) → the neutral class.
- [ ] **Step 2: Run** `go test ./internal/notification/...` → FAIL.
- [ ] **Step 3: Implement** as in Interfaces; update every caller listed in Files (tests wrap their fence as `notification.LeaseHold{Generation: 1, Fence: e.fence}` and call `MaintainOnce` where they relied on `DispatchOnce` expiring claims).
- [ ] **Step 4: Run** `go test ./internal/notification/... ./internal/server/` and `go vet ./... && go vet -tags enginecompare ./internal/server/ ./internal/notification/...` → PASS.
- [ ] **Step 5: Commit** `refactor: Deliver low balance warnings through every offered provider`.

### Task 5: The web push sender and its claim checks

**Files:**
- Create: `internal/notification/sender_webpush.go`, `push_payload.go`, tests `sender_webpush_test.go`, `push_payload_test.go`
- Modify: `internal/model/notification.go` (`DestinationData` fields), `internal/notification/dispatch.go` (`prepare`, effects), `usecase.go` (`Deps.WebPush webpush.Client`, `Deps.WebPushKey *ecdsa.PrivateKey`, `Deps.Desktop bool`), `repo/destination.go` + queries (`UpdateDestinationData`), `internal/server/server.go` (`Seams.WebPush webpush.Client`, `Seams.WebPushKey *ecdsa.PrivateKey`; real client when `cfg.Notify.WebPush()` and not desktop), `locales/*.json` (`notifications.push.*`)

**Interfaces:**
- Consumes: Task 3 `Client`, `ParseSubscriptionKeys`, `SenderInstance`, error types; Task 4 contracts.
- Produces:
  ```go
  func RenderPush(lang string, f MessageFacts, notificationID, accountID vo.Id, expires time.Time) PushContent
  func encodePush(c PushContent) ([]byte, error) // {"v":1,"tag","title","body","url","expires"}; if over 3000 bytes, body dropped; still over → error
  func pushTTL(now, deadline time.Time) (seconds int, ok bool) // floor(deadline-now); ok=false under 60
  // repo
  UpdateDestinationData(ctx context.Context, id vo.Id, fn func(d model.DestinationData, corrupt bool) (next model.DestinationData, label *string, write bool)) (updated bool, err error)
  // reads the raw row, calls fn, writes data (and display_name when label != nil) with UPDATE ... WHERE id = ? AND data = <raw read>;
  // on zero rows re-reads, at most 3 tries; write=false writes nothing
  ```
- `prepare` (webpush), after the existing destination checks: `Corrupt` → settle `failed`, `ErrorKind "data"` (inside the claim transaction, never a rollback); not `PresenterIsLiveSession(userID, parsed SessionID)` (unparseable id = not live) → skip `signedOut`; `Expired` → skip `expired`; `Failures >= 3` or missing keys → skip `repair`; instance mismatch → existing skip. `Deadline` = earlier of the window close today (hour `view.to` in `view.loc`) and `Lifetime = ActivatedAt + 24h`; `pushTTL(now, Deadline)` not ok → `wait(Deadline)`. Content (always the full warning): title `notifications.push.title`, body `RenderLowBalance(lang, facts, "")`, url `/account/<accountId>` (whatever the Inbox switch), tag = notification id, expires = `Deadline` unix.
- `webpushSender.Send`: parse keys (failure → `ErrSendPermanent`), encode, call the client with `Deadline: msg.Deadline` (the client computes the TTL at transmission, Task 3), map `ErrNotAttempted→ErrSendNotAttempted`, `RetryAfterError→SendRetryAfter`, `ErrForbidden→ErrSendForbidden`, `ErrGone→ErrSendGone`, `ErrPermanent→ErrSendPermanent`, `ErrTemporary→ErrSendTemporary`, else `ErrSendUnknown`, keeping the HTTP status available through `SendStatus`. `SenderInstance()` = `webpush.SenderInstance(key), true`.
- Effects (webpush, via `UpdateDestinationData` inside the outcome transaction, generation rule from Task 4): sent with `Failures > 0` → `resetFailures`; `ErrSendGone` → `markExpired`; `ErrSendForbidden` → `bumpFailures`. Other permanent: delivery `failed`, no effect, WARN with `http_status`.
- Locale key (all 11): `notifications.push.title` "Low balance".

- [ ] **Step 1: Write failing tests** (`sender_webpush_test.go`, `webpush.Fake`, service clock under test control):
  - `TestPush_FullPayload`: the recorded payload has `v:1`, `tag`, `title` "Low balance", `body` with the account name and needed amount, `url` `/account/<id>`, `expires` = deadline unix; with the user's Inbox switch off → same `url`.
  - `TestPush_Skips`: signed-out session, expired, `Failures` 3, other instance → delivery `skipped` with the reason, Fake saw nothing.
  - `TestPush_Deadline`: 21:00 with window to 22 → Fake's `Deadline` = 22:00; activated 23h30m ago → `Deadline` = activation + 24h; 59 s before the deadline at claim → not sent, pending at the deadline; the Fake returning `webpush.ErrNotAttempted` → delivery pending at the deadline, attempts unchanged, no WARN (the at-transmission TTL itself is tested in Task 3).
  - `TestPush_Outcomes`: `ErrGone` → delivery `failed`, destination `Expired`; one or two `ErrForbidden` then a sent → `Failures` back to 0; three distinct deliveries each `ErrForbidden` → `Failures` 3, a fourth delivery skipped `repair`; `ErrUnknown` → `unknown`, not retried; `RetryAfterError{2m}` → pending at now+2m; `RetryAfterError` past the lifetime → `skipped`/`expired`.
  - Extend `TestRecordOutcome_OlderGenerationRecordsWithoutEffect` for `markExpired`, `bumpFailures`, `resetFailures`: no change under a newer generation.
  - `TestUpdateDestinationData_CAS` (repo integration): a concurrent write between read and update → retried against the new value, no lost field.
  - `TestPush_CorruptDataFailsOnlyThatDelivery`: one corrupt and one healthy device → healthy sent, corrupt `failed`/`data`, no rollback loop.
  - `TestPush_LogsNoSecrets`: capture slog while the Fake returns the real error values (`&webpush.StatusError{Code: 400, Class: webpush.ErrPermanent}`, `&webpush.StatusError{Code: 403, Class: webpush.ErrForbidden}`, `&webpush.RetryAfterError{Code: 429, After: time.Minute}`) for a device with sentinel endpoint/keys/label → the WARN line has exactly the allowed fields (UUIDs, `err_type`, `http_status` 400/403/429) and no sentinel.
  - `TestPush_SameIDEnrolmentKeepsLabelInSync` lives in Task 6; here `TestUpdateDestinationData_Label`: a write with a label updates `display_name` and data together.
  - `push_payload_test.go`: `encodePush` with a 4,000-byte body → body dropped, `tag`/`title`/`url`/`expires` intact, ≤ 3000 bytes; Russian renders; `i18ntest` placeholder parity passes.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/notification/... ./internal/test/i18ntest/ ./internal/server/` and `go vet ./...` → PASS.
- [ ] **Step 5: Commit** `feat: Send low balance warnings as web push`.

### Task 6: Device routes and the settings entry

**Files:**
- Create: `internal/notification/device.go`, `device_test.go`, `internal/notification/api/device.go`
- Modify: `internal/model/notification_dto.go`, `internal/notification/settings.go`, `internal/notification/api/settings.go` (both handlers pass the token row id), `link.go` (`linkerFor` refuses device providers; `DisconnectChannel` handles `webpush`), `repo/destination.go` + queries + adapters + fakes (`PushDestinationByAddress(ctx, address)` across sender instances; `InsertDestinationIfAbsent ... ON CONFLICT DO NOTHING RETURNING id` → `(inserted bool, err)`; `RemoveDestinationOfUser(ctx, userID, provider, id)` (ownership in the SQL, then skip-pending-then-delete; a foreign or other-provider id touches nothing); `RemoveDestinationsOfUser(ctx, userID, provider)`; `CountDestinations(ctx, userID, provider)`; `OldestDestinations(ctx, userID, provider, except vo.Id, n)`), `api/routes.go`, `internal/web/middleware/auth.go` (`ReadonlyAllowedPaths`), `internal/shared/errs/codes.go` + `locales/*.json` `errors.*` (new codes), `internal/server/server.go` (pass `Desktop`), `internal/server/idempotency_test.go`, `internal/server/notification_device_test.go` (new), `internal/notification/settings_test.go` and `link_test.go` (direct `GetSettings`/`UpdateSettings` callers), `internal/test/apiparity/` (`apiparity.go`, `harness.go`, `fixture.go`, `catalogue_notification.go`, goldens), `internal/test/revisionguard/guard.go` (pass each scenario's `HarnessOptions()`), swagger artifacts (`make swagger`)

**Interfaces:**
- Consumes: Task 3 `NormalizeEndpoint`, `ParseSubscriptionKeys`, `PublicKeyB64`, `SenderInstance`; Task 5 `DestinationData`, `UpdateDestinationData`.
- Produces (wire = spec "API" section):
  ```go
  type PushDevice struct{ ID, Label, ConnectedAt, State string; ThisSession bool } // id,label,connectedAt,state,thisSession
  type WebPushChannel struct{ NotificationChannel; Available bool; PublicKey string; Devices []PushDevice } // kind "device"
  type AddChannelDeviceRequest struct{ Provider, PublicKey string; Subscription struct{ Endpoint string; Keys struct{ P256dh, Auth string } }; Label string; Replaces string }
  type AddChannelDeviceResult struct{ Result string; Device *PushDevice }
  type RemoveChannelDeviceRequest struct{ Provider, DeviceId string }
  func (s *Service) GetSettings(ctx context.Context, userID, tokenID vo.Id) (*model.NotificationSettings, error)
  func (s *Service) UpdateSettings(ctx context.Context, userID, tokenID vo.Id, req model.UpdateNotificationSettingsRequest) (*model.NotificationSettings, error)
  func (s *Service) AddChannelDevice(ctx context.Context, userID, tokenID vo.Id, req model.AddChannelDeviceRequest) (*model.AddChannelDeviceResult, error)
  func (s *Service) RemoveChannelDevice(ctx context.Context, userID vo.Id, req model.RemoveChannelDeviceRequest) (*struct{}, error)
  ```
- Handlers: closures like `StartChannelLink` passing `middleware.TokenIDFromCtx(ctx)`; `thisSession` = stored `SessionID` parses and equals the caller's token row id.
- `lockedSessionGeneration(ctx, userID, tokenID, notSession func() error)`: the caller chooses the error for a non-live presenter (Telegram passes `sessionRequired`, devices pass `deviceSessionRequired`); database errors still propagate unchanged.
- Device storage failures are returned as `deviceStorageError(err)` (text = the error's type), so the access log never carries driver text that could quote a value.
- New error codes: `notification.device_session_required` "Turn this on in the Econumo app you are signed in to." (channel-neutral; add with a non-session token) and `notification.push_unavailable` "Push notifications are not available on this server." (add while push is not offered). `remove-channel-device` and `disconnect-channel` work whenever the caller owns the row, push offered or not, any full-scope token.
- `AddChannelDevice` (one transaction, user row lock via `lockedSessionGeneration`): validation (field errors: `provider` must be `webpush`; `subscription` endpoint via `NormalizeEndpoint`; `subscription.keys` via `ParseSubscriptionKeys`; `label` 1-64 runes after trim). Then: `publicKey != PublicKeyB64(key)` → `keyChanged`; `replaces` given, not the caller's webpush row, AND the caller holds no row for this endpoint → `replacedGone` (a caller row for the endpoint means an earlier attempt of this enrolment committed: the add is idempotent by endpoint, which is how the SPA recovers a lost answer); `PushDestinationByAddress` owned by another user → `taken`; same user + same keys + same session + same instance → in-place `UpdateDestinationData` (label stays in `display_name`; failures 0, expired false, inactiveSince nil) → `ok` with the kept id; otherwise remove the caller's own same-endpoint row, `InsertDestinationIfAbsent` (not inserted → return `taken` AND roll back the whole transaction, so `replaces` and own-row removals undo), remove `replaces`, then if the caller has more than 10 rows remove the oldest ones other than the new id. On `ok` (new or kept id) call `reqctx.SetIdempotencyResource(ctx, id.String())` inside the transaction. Refusals are 200 and record no resource.
- In-place re-enrolment writes the new label to `display_name` and the data in one `UpdateDestinationData` call (label argument), keeping id and `connected_at`; `updated == false` (the row vanished under the lock, which only a bug could cause) → proceed as a new insert.
- `RemoveChannelDevice` and the webpush branch of `DisconnectChannel` run in one transaction that first takes the same user row lock as enrolment (`s.users.LockRow`), so a removal and an enrolment's `replaces` check plus insert never interleave: `remove-channel-device` calls `RemoveDestinationOfUser(userID, webpush, id)` and always answers `{}`; `disconnect-channel` with `webpush` calls `RemoveDestinationsOfUser(userID, webpush)`.
- `get-settings`: `webpush` entry after inbox when push is offered or the user has webpush rows, never when `Deps.Desktop`; `Available` = offered; `PublicKey` only when offered (never call `PublicKeyB64(nil)`); state: `Corrupt` or missing keys or `Failures >= 3` or instance mismatch (or provider off) → `repair`; `Expired` → `expired`; session not live → `signedOut`; else `active`. `PresenterIsLiveSession` errors propagate.

- [ ] **Step 1: Write failing tests.**
  - `device_test.go` (service + sqlite repo): `TestAddDevice_OkReturnsActiveDevice` (listed by `GetSettings` with `thisSession`, order inbox→webpush→telegram); `TestAddDevice_RepeatKeepsIDAndPendingDeliveries`; `TestAddDevice_KeyChanged`; `TestAddDevice_TakenByOtherUser` (other row untouched); `TestAddDevice_ReplacedGone` (nothing written); `TestAddDevice_SameUserNewKeysGetsNewID` (old id gone, its pending deliveries `skipped`); `TestAddDevice_ReplacesRemovesOld`; `TestAddDevice_ReplayAfterCommit` (an add with `replaces: D` committed; the same request again → `ok` with the same id, not `replacedGone`; the same subscription again from a NEW session of the same user → `ok`, device re-bound to the new session, one row; the device removed, then the same request again → `replacedGone`); `TestAddDevice_Cap` (10 + replace → 10, no unrelated eviction; 10 + new → oldest removed); `TestAddDevice_ValidationErrors` (http endpoint, off-allowlist host, bad p256dh, 15-byte auth, empty label → field errors without the endpoint in text); `TestAddDevice_PATRefused` (`device_session_required`); `TestAddDevice_PushOff` (`push_unavailable`); `TestRemoveDevice_UnknownIsOk`, `TestRemoveDevice_WorksWhenPushOff`; `TestDevice_RemovalSerializedWithEnrolment` (`enginecompare`, two pools): a removal of device D waits while an enrolment with `replaces: D` holds the user lock and vice versa; removal first → the enrolment answers `replacedGone` and inserts nothing; enrolment first → the removal then deletes the NEW device only if it names it, D is already gone; `TestDevice_ForeignAndTelegramIDs` (another user's real device id and the caller's own Telegram destination id: remove → `{}`, both rows and their pending deliveries untouched); `TestAddDevice_SameIDNewLabel` (repeat enrolment with a changed label → same id and `connectedAt`, new label returned and listed, pending deliveries unchanged); `TestDisconnectChannel_RemovesAllPushDevices` (only the caller's, only webpush); `TestLinkRoutes_RefuseWebPush` (`notification.channel_unsupported`); `TestSettings_CorruptDeviceListedAsRepairAndRemovable`; `TestSettings_NoWebPushInDesktopMode`; `TestSettings_DevicesListedWhenProviderOff` (available false, empty publicKey).
  - `internal/server/notification_device_test.go` (real `server.BuildAPI`, real `login-user` sessions, not authstub): two sessions of one user; session 1 adds a device → `get-settings` and `update-settings` from session 1 report `thisSession` true, from session 2 false; a validation failure's access-log line (captured slog) has none of the sentinel endpoint, `p256dh`, `auth` or label.
  - `internal/server/notification_device_pgsql_test.go` (`enginecompare` tag; two pools on the same schema like `debt_lock_pgsql_test.go` near line 150, since the default test pool has one connection) `TestAddDevice_ConcurrentInsertLoses`: both adds pass the preliminary lookup (hook between lookup and insert); A's transaction inserts E and holds; B's `InsertDestinationIfAbsent` blocks on the unique index; A commits; B gets zero rows → `taken`, B's transaction rolled back; A owns E.
  - `internal/notification/device_test.go` `TestAddDevice_RollsBackOnLateFailure`: a test hook failing after the caller's own same-endpoint row was removed, the insert done and `replaces` removed → error; afterwards the old same-endpoint row, the `replaces` row and their pending deliveries (status `pending`) are all still there.
  - `internal/server/idempotency_test.go`: add-channel-device `ok` replayed with the same key → 409 with top-level `resourceId` = device id (new and kept-id cases); a `taken` replay → 409 without `resourceId`; a forced failure registered with the transaction's `BeforeCommit` (`internal/infra/storage/backend/tx.go`) that first asserts the device row AND the `idempotency_keys` row are visible inside the transaction, then fails → 500; afterwards neither row exists in storage, and a retry with the same key succeeds.
  - `internal/server/notification_device_test.go` also: a device-route storage error whose text contains the sentinel endpoint (fake repo) → 500 and the captured access-log line has no sentinel.
  - apiparity: `Scenario.WebPush bool` and a composable `WithWebPush()` option (fixed test VAPID key hard-coded in the catalogue, `webpush.Fake` through `Seams.WebPush`); `HarnessOptions` collects every option instead of returning early; `revisionguard.Check` passes `sc.HarnessOptions()` too. Fixture additions: a second owner session (`OwnerSession2ID`/`OwnerToken2`) and a full-scope owner PAT (`OwnerPATID`/`OwnerPAT`). Scenarios: `get-settings` with push on; add `ok` from owner session 1, then `get-settings` from owner session 2 (`thisSession` false), `keyChanged`, `taken` (guest enrols E first), `replacedGone`; remove (captured `data.device.id`) then `get-settings` shows it gone; guest removing the owner's device id → `{}` and the owner's device still listed; readonly user add/remove (allowlisted: not 402); PAT add → 400 `device_session_required`; PAT remove deletes (checked by a following `get-settings`). Fixed endpoint `https://fcm.googleapis.com/fcm/send/apiparity-1`, fixed subscription keys. Regenerate goldens and inspect.
  - Swagger: update the `get-settings` description (webpush entry), new routes document 200/400/401/500 and no 402.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.**
- [ ] **Step 4: Regenerate first:** `make swagger` and `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`; inspect the diffs. **Then run** `go test ./internal/notification/... ./internal/server/ ./internal/test/... ./internal/web/...` and `make go-lint` → PASS.
- [ ] **Step 5: Commit** `feat: Push device routes and settings entry`.

### Task 7: Inactive device sweep

**Files:**
- Create: `internal/notification/sweep.go`, `sweep_test.go`
- Modify: `worker.go` (sweep in the reconcile loop after `reconcileAll`, every tick), `repo/destination.go` + queries + adapters + fakes (`ListDestinationsByProvider(ctx, provider)` returning raw rows, `Corrupt` included)

**Interfaces:**
- Produces: `func (s *Service) SweepDevices(ctx context.Context, now time.Time, lease LeaseHold) error`; repo `DeleteDestinationIfData(ctx context.Context, id vo.Id, rawData string) (deleted bool, err error)`: in one transaction, in the same order as `remove` (skip the destination's pending deliveries, then delete), with the delete conditioned on `data = ?`; when the delete matches nothing the transaction is rolled back (the skips undone) and `deleted` is false. One lock order everywhere avoids a PostgreSQL deadlock with a concurrent manual removal.
- For every `webpush` row of every user (independent of `UsersToReconcile` and of whether push is offered): inactive = `Corrupt` OR missing keys OR session not live (missing token row = not live) OR `Expired` OR `Failures >= 3` OR instance mismatch OR push not offered. A `Corrupt` row is rewritten by `UpdateDestinationData` to the valid tombstone `{"failures":3,"inactiveSince":now}` (state `repair`, removable, ages out). Inactive with `InactiveSince == nil` → set now; active with it set → clear; `InactiveSince` older than 90 days → in a fenced transaction re-read the row, repeat the check, and delete with `DeleteDestinationIfData` against the raw data just read: a repair or re-enrolment that committed in between changed `data` (it always clears `inactiveSince`), so the delete matches nothing and the device stays. Every field write uses `UpdateDestinationData`, so a concurrent enrolment wins.

- [ ] **Step 1: Failing tests** `TestSweep_SetsClearsDeletes`: token purged → set; a rebind (new active row) unaffected; 90 d + 1 s later → deleted, its pending deliveries skipped; active again before 90 days → cleared and kept; push off → clock starts; a user with the low-balance rule off (outside reconciliation) still swept. `TestSweep_CorruptAndHealthy`: one corrupt and one healthy row → corrupt becomes the tombstone, listed `repair`, removable through `remove-channel-device`, deleted after 90 days; healthy untouched. `TestSweep_LosesToConcurrentUpdate`: data changed between the sweep's read and write → the sweep's write does not overwrite it. `TestDeleteDestinationIfData_StaleData` (sqlite): a stale raw value → `deleted` false, row and pending deliveries unchanged. `TestSweep_RacesOnPostgres` (`enginecompare`, two pools): (1) an in-place re-enrolment commits between the sweep's re-read and its delete → device and pending deliveries survive; (2) a manual `remove-channel-device` and the sweep's delete of the same row run concurrently → both finish without deadlock, the row is gone once.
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
- Modify: `web/src/api/dto/notification.ts`, `web/src/api/notification.ts`, `web/src/api/client.ts` (request interceptor honours the push guard), `web/src/features/notifications/queries.ts` (+ tests)
- Create: `web/src/features/notifications/push/store.ts`, `support.ts`, `label.ts` (+ tests)

**Interfaces:**
- Produces:
  ```ts
  export interface PushDeviceDto { id: string; label: string; connectedAt: string; state: 'active'|'signedOut'|'expired'|'repair'; thisSession: boolean }
  export interface WebPushChannelDto extends NotificationChannelBaseDto { provider: 'webpush'; kind: 'device'; available: boolean; publicKey: string; devices: PushDeviceDto[] }
  export type AddChannelDeviceResult = { result: 'ok'; device: PushDeviceDto } | { result: 'keyChanged'|'taken'|'replacedGone' }
  // api/notification.ts: push calls carry the token they were decided under
  export interface PushAuth { token: string }
  addChannelDevice(auth: PushAuth, body: AddChannelDeviceBody): Promise<AddChannelDeviceResult> // a fresh Idempotency-Key per call (the client default)
  removeChannelDevice(auth: PushAuth, body: { provider: 'webpush'; deviceId: string }): Promise<void>
  getPushSettings(auth: PushAuth): Promise<NotificationSettingsDto> // get-settings under the guard, never the query cache
  // api/client.ts: the request config field `pushToken?: string`. When present the request interceptor (where Axios
  // attaches authorization) rejects the request unless getToken() === pushToken AND both the resolved URL's origin and
  // new URL(backendHost()).origin === location.origin (checked at interception), and uses `Bearer ${pushToken}`.
  // push/store.ts: localStorage key `econumo.push.<location.origin>.<userId>` (page origin, never the API host); `econumo.push.offered` global
  export interface RememberedDevice { deviceId: string; endpointHash: string }
  export interface PendingEnrollment { opId: string; endpointHash?: string; replaces?: string; startedAt: number } // endpointHash absent until subscribe() returned
  export interface PushState { remembered?: RememberedDevice; pending?: PendingEnrollment; pendingRemoval?: string }
  export function readPushState(userId: string): PushState
  export function writePushState(userId: string, s: PushState): void
  export function forgetPushState(userId: string): void
  export function isPushOffered(): boolean; export function markPushOffered(): void
  export async function endpointHash(endpoint: string): Promise<string> // SHA-256 hex via crypto.subtle
  // push/support.ts
  export type PushSupport = 'supported' | 'ios-install' | 'unsupported'
  export function pushSupport(): PushSupport // secure context, not desktop, new URL(backendHost()).origin === location.origin (fails closed on a bad host), Notification + PushManager + serviceWorker + navigator.locks present; iOS not standalone → 'ios-install'
  export async function workerSupportsPush(timeoutMs?: number): Promise<boolean> // default 2000; navigator.serviceWorker.getRegistration() (never .ready), active worker must answer {push: 1}
  // push/label.ts
  export function deviceLabel(ua: string, platform?: string): string // "iPhone", "iPad", "Mac · Safari", "Windows · Chrome", "Android · Chrome", fallback "Browser"; ≤ 64 chars
  ```

- [ ] **Step 1: Failing tests**: store round-trip; per-user isolation; the same state is read after `backendHost()` changes (custom host set and cleared); `forgetPushState` removes only that user's key; `pushSupport` matrix (http → unsupported; desktop → unsupported; other API host → unsupported; malformed stored host → unsupported; no `navigator.locks` → unsupported; iOS Safari not standalone → ios-install; all present → supported); `workerSupportsPush` false for no registration, a worker that never answers (timeout), an answer without `push`; true for `{push: 1}`; a push call whose token no longer equals `getToken()` when the interceptor runs (token swapped between the call and the interceptor) is rejected without a network request, and one issued after `backendHost()` moved to another origin is rejected; a guarded call sends `Bearer <pushToken>`; `deviceLabel` cases; `channelOf(settings, 'webpush')` typed; `addChannelDevice` sends a different `Idempotency-Key` on each call.
- [ ] **Step 2-4:** `cd web && pnpm vitest run src/features/notifications src/api` FAIL → implement → PASS; `pnpm exec tsc -b` clean.
- [ ] **Step 5: Commit** `feat: Push API client, device store and support checks`.

### Task 10: Push operations (enrol, turn off, repair, sign-out)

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
  export async function repairPush(ctx: PushContext): Promise<void>
  export async function signOutPush(ctx: PushContext, boundMs?: number): Promise<string[]> // default 3000; never throws, never takes the lock; returns the user's remembered + pending hashes read synchronously at its start
  export async function signOutPushLocal(userId: string, hashes: string[]): Promise<void> // after the token is gone: unsubscribe a live subscription whose hash is in `hashes` or in the user's stored state, then forgetPushState; no request, never throws
  export type PushChannelRead = { ok: true; channel: WebPushChannelDto | null } | { ok: false }
  export async function fetchPushChannel(auth: PushAuth): Promise<PushChannelRead> // guarded get-settings; `channel` null = a successful read with no webpush entry
  ```
- Model (the server stops sending once the bound session is dead; the client keeps one browser subscription in step with one server row):
  - **Lock.** `turnOnPush`, `turnOffPush` and `repairPush` each take `navigator.locks.request('econumo-push', …)` exactly once; everything they call inside is lock-free (`enrollInner`, `repairInner`, `unsubscribeIfOwned`). `signOutPush` never takes the lock, so a sign-out is never stuck behind an operation awaiting a hung request.
  - **Requests** go through the Task 9 push calls with `{token: ctx.token}`; the interceptor refuses them after a token or host change. After every `await` an operation re-checks `getToken() === ctx.token` and that the backend is still the page origin (`pushSupport() === 'supported'`), and stops making decisions if either changed.
  - **`unsubscribeIfOwned(userId)`** re-reads `getSubscription()` and unsubscribes it only when its hash equals that user's remembered or pending `endpointHash`.
  - **Subscriptions an operation creates are its own.** Before `subscribe()` an enrolment writes `pending {opId, replaces?, startedAt}` (no hash yet), and after it adds `endpointHash`. It publishes a result (remembered, cleared pending) only while the stored pending still carries its `opId`; when it does not (`signOutPush` or Turn off forgot it), or the token changed while it awaited, it unsubscribes the subscription it created (hash still matching the live one), leaves the stored state alone, and returns `failed`. Terminal branches unsubscribe the matching subscription BEFORE clearing the pending that identifies it.
  - **Fresh state.** Decisions in `turnOnPush`, `turnOffPush` and `repairPush` that unsubscribe, remove or re-enrol use `getPushSettings(auth)` fetched under the lock (`signOutPush` and `signOutPushLocal` act on local state only and need no settings), never the TanStack cache (possibly hydrated from storage); a failed fetch changes nothing.
  - **Silent enrolment** (rule 3) requires `Notification.permission === 'granted'`, fresh settings with `available`, and `workerSupportsPush()` true; it always unsubscribes any existing subscription first, then subscribes with the fresh key.
  - Browsers without the push APIs: every function resolves without throwing (plain HTTP keeps sign-out working).
- `turnOnPush`: the caller starts `Notification.requestPermission()` synchronously in the tap and enables the button only after `workerSupportsPush()` resolved true. Inside the lock: re-check `workerSupportsPush()`; fresh settings; unsubscribe an existing subscription; `pushManager.subscribe({userVisibleOnly: true, applicationServerKey: publicKey})`; POST.
- Enrolment answers (bounded, one retry each):
  - `ok` → remembered `{deviceId, endpointHash}`, pending cleared.
  - `keyChanged` → fresh settings, unsubscribe, subscribe with the new key, new pending, POST once more; a second `keyChanged` → `failed`.
  - `taken` → unsubscribe, subscribe afresh, new pending, POST once more; a second `taken` → `failed`.
  - `replacedGone` → terminal: unsubscribe the live subscription only when its hash positively matches the remembered or pending hash (then, and only then, clear); forget remembered, clear pending, `failed`; only a manual Turn on enrols again.
  - Network error, timeout or any other error → keep pending; `failed`.
- `finishPending` (lock-free, used by repair step 2 and Turn off): a pending with `endpointHash` equal to the live subscription's hash and `startedAt` under one hour old is replayed by POSTing that live subscription again with `publicKey` = the key it was made with (`subscription.options.applicationServerKey`, base64url) and `replaces` from the pending; the answers are handled as above (`ok` adopts the device, re-bound by the server to this session when it changed). Any other pending (no hash, hash mismatch, older than one hour) is dropped after unsubscribing a subscription whose hash equals its hash.
- `turnOffPush`: inside the lock, first `finishPending` when a pending exists (a network failure there → keep everything, `failed` reported to the row, nothing removed); then write `pendingRemoval = remembered.deviceId`; unsubscribe locally; `remove-channel-device`; clear remembered and `pendingRemoval` only after the remove succeeds.
- `repairPush` order: (1) a `pendingRemoval` is retried (even with permission denied or push unavailable) and that id is never re-enrolled or adopted; (2) `finishPending`; (3) rule 2: a remembered device missing from fresh settings is forgotten and its matching subscription unsubscribed; rule 3: a remembered device listed `signedOut`, `expired` or `repair`, or not `thisSession`, or with a different key, no or a different live subscription → silent re-enrolment with `replaces`. No remembered device, no pending, no pending removal → nothing (rule 1). Repair fires no analytics events.
- `signOutPush(ctx, boundMs)`: one race against `boundMs`: `remove-channel-device` for the remembered id under `ctx.token` (skipped offline, with no remembered id, or when the guard refuses) in parallel with `unsubscribeIfOwned(ctx.userId)` and closing this app's displayed notifications (`(await navigator.serviceWorker.getRegistration())?.getNotifications()` → `close()`); then `forgetPushState(ctx.userId)` whatever finished. The local steps do not wait for the request.

- [ ] **Step 1: Failing tests** (fakes for `PushManager`, `Notification`, a NON-reentrant `navigator.locks`, `serviceWorker.getRegistration`; msw for the API):
  - turn on: granted → subscribe with `userVisibleOnly: true` and the fresh key; pending written before `subscribe()` and before the POST; `ok` → remembered, pending cleared; denied → `denied`, nothing stored; a silent old worker → `failed`, nothing subscribed.
  - first opt-in during rotation: `keyChanged` then `ok` with the new key; two `keyChanged` → `failed`.
  - `taken` → one fresh-subscription retry with a new idempotency key; two → `failed`.
  - `replacedGone` → remembered forgotten, subscription unsubscribed, no further POST.
  - ambiguous POST then repair with the same live subscription → the same subscription POSTed again (new `Idempotency-Key`), `ok` adopted; pending older than one hour with the matching live subscription → pending dropped and that subscription unsubscribed, no POST; live hash different from the pending hash, or pending without a hash → pending dropped, NOTHING unsubscribed, no POST.
  - lost successful replacement: the POST with `replaces` succeeded but its answer was lost, so the old id is gone from settings → repair replays first, the server answers `ok` with the new id, remembered = it; nothing is unsubscribed. The same after the user signed in again (new session) → `ok`, same outcome. A key rotation between the lost POST and the replay → the replay sends the old key, gets `keyChanged`, re-subscribes with the new key.
  - Turn off right after a lost first enrolment (remembered absent, pending present) → the pending is finished first, then the created device is removed; settings afterwards list no device for this browser.
  - a late `ok` arriving after `signOutPush` forgot the pending → no remembered state written, the created subscription unsubscribed.
  - turn off: `pendingRemoval` written before the local unsubscribe and the request; `finishPending` failing offline → nothing removed, `failed`; remove fails → repair retries the removal with permission denied and with push unavailable, never re-enrols that id; a removal committed elsewhere during repair stays removed.
  - stale hydrated settings in the query cache, fresh fetch listing the device → no unsubscribe.
  - two overlapping `repairPush` calls → one add request.
  - rule 3 for each of `signedOut`, `expired` (after a 410) and `repair` (after three 403s) with unchanged endpoint and key → unsubscribe, subscribe, add with `replaces`; a live subscription made with the old key → unsubscribed before subscribing with the new one; permission not granted or worker check false → no silent enrolment.
  - token change while an enrolment awaits its POST → the enrolment unsubscribes the subscription it created, writes no remembered state.
  - `signOutPush`: online → remove sent with `Bearer <ctx.token>`, subscription unsubscribed, notifications closed, state forgotten; a remove that never answers → resolves by the bound with the subscription already unsubscribed; offline → no request, still unsubscribed and forgotten; a live subscription whose hash is not this user's → left subscribed; only a pending enrolment with a hash → that subscription unsubscribed; while a locked enrolment of the same user awaits a POST that never answers → `signOutPush` still completes (no lock); the host moved to another origin → no request, local steps still run.
  - plain HTTP (no push APIs) → every function resolves without throwing.
- [ ] **Step 2-4:** `cd web && pnpm vitest run src/features/notifications/push` FAIL → implement → PASS; `pnpm exec tsc -b`.
- [ ] **Step 5: Commit** `feat: Push enrolment, repair and sign-out`.

### Task 11: Settings row, prompt card, and app integration points

**Files:**
- Create: `web/src/features/notifications/PushRow.tsx` (+ test), `PushPromptCard.tsx` (+ test), `push/usePushHealth.ts` (+ test), `push/usePushChannel.ts` (+ test)
- Modify: `web/src/features/notifications/ChannelsSection.tsx` (registry `webpush: PushRow`), `NotificationsPage.tsx` (prompt card on top, health on open), `web/src/features/inbox/LowBalanceSection.tsx` (prompt card when it has warnings), `web/src/api/client.ts` (401 only for the current bearer), `web/src/features/auth/LogoutPage.tsx`, the authenticated layout (where other post-auth effects run) for `usePushHealth`, `web/src/lib/metrics.ts`, `web/src/lib/offline-coverage.test.ts` (only if a direct push call needs listing), `locales/*.json`

**Interfaces:**
- Consumes: Tasks 9-10.
- `usePushHealth` (once per authenticated start, on `online`, and when the notifications page opens), when `pushSupport() === 'supported'` and the user has a remembered device, a pending enrolment or a pending removal: `repairPush(ctx)`.
- `client.ts` 401: keep the existing `ownsIts401` exceptions; clear the token and navigate to `/login?reason=expired` only when the failed request's bearer equals the current `getToken()` (a late 401 for an earlier session changes nothing). Nothing push-specific runs.
- `LogoutPage`: capture the user id and token before anything is cleared; `await signOutPush({userId, token})` always (bounded 3 s, never throws; it skips what the browser lacks, so local cleanup runs even where enrolment is no longer offered); then the existing logout flow, unchanged; after it removed the token, `signOutPushLocal(userId, hashes)` with the hashes `signOutPush` returned (not awaited past 1 s).
- `usePushChannel()` (memory only, never the query cache or its persisted copy): calls `fetchPushChannel` on mount and after every push operation for the current token; `ok: true` replaces the held channel (with `null` when the read listed none), `ok: false` keeps the last successful one; nothing is held before the first success. `PushRow` and `PushPromptCard` decide their controls from it, never from `useNotificationSettings()`.
- `PushRow`: no push control is enabled until `usePushChannel()` returned a channel; enrolment (Turn on, Turn on again) also needs `available` and a non-empty `publicKey`; Turn off of this device and Remove of another device need only that channel and being online (they work with push off on the server); Turn off is offered only when no enrolment is pending (with one pending, the row shows `checking` and runs `repairPush`); this-device line states `checking` (button disabled until `workerSupportsPush()` resolves), Turn on / On + Turn off / Turn on again; other devices with state text and Remove (works on any browser); `ios-install` and `unsupported` lines; `denied` text after a denied permission. Turn on calls `Notification.requestPermission()` synchronously in the click handler and passes the promise to `turnOnPush`.
- `PushPromptCard`: rendered only when `usePushChannel()` returned a channel with `available: true` and a non-empty `publicKey`, `pushSupport() === 'supported'`, the worker check is true, permission is `default`, this device is not on, and `isPushOffered()` is false; `markPushOffered()` runs in an effect after the card rendered.
- Offline: every push write control (row buttons, prompt Turn on) disabled when `!useOnline()`.
- Copy keys (en): `notifications.settings.push` "Push notifications", `push_this_device` "This device", `push_turn_on` "Turn on", `push_turn_off` "Turn off", `push_on` "On", `push_turn_on_again` "Turn on again", `push_remove` "Remove", `push_connected_on` "Connected {date}", `push_state_signed_out` "Signed out", `push_state_expired` "Not reachable", `push_state_repair` "Needs to be turned on again", `push_denied` "Notifications are blocked for Econumo in this browser. Allow them in the browser settings, then try again.", `push_ios_install` "Add Econumo to your Home Screen to get notifications on this iPhone.", `push_unsupported` "This browser can't show notifications."; `notifications.prompt.title` "Get warnings on this device", `notifications.prompt.turn_on` "Turn on", `notifications.prompt.not_now` "Not now". All 11 catalogues, `{date}` kept.
- Metrics: a successful manual turn on / turn off / remove fires `NOTIFICATION_CHANNEL_CONNECT` / `NOTIFICATION_CHANNEL_DISCONNECT` with `{provider: 'webpush'}`; [Not now] fires the new `NOTIFICATION_PUSH_PROMPT_DISMISS: 'appNotificationPushPromptDismissed'`; repair and health fire nothing.

- [ ] **Step 1: Failing tests**:
  - PushRow states and texts above; button disabled while `checking` and when the worker check is false; Turn on calls `requestPermission` synchronously inside the click; removing another device works with `pushSupport() === 'unsupported'`; with push off on the server (`available: false`), Turn off of this device and Remove still work while Turn on is hidden; every write disabled offline; events fired with `{provider: 'webpush'}` on success only.
  - PushPromptCard: hidden while `fetchPushChannel` is in flight; hidden with restored (persisted) settings saying `available: true` when the guarded fetch fails or answers `available: false`; hidden after an optimistic `setQueryData` from the settings mutation while no guarded fetch succeeded; when there is no `webpush` channel, and when it is `available: false` (offered flag untouched in all of these); shown once (offered marked after render); hidden when permission is not `default`, unsupported, worker check false, or this device on; offline → Turn on disabled; [Not now] fires the metric; LowBalanceSection shows it only with ≥ 1 warning.
  - `client.ts`: a 401 for a stale bearer leaves the current token and does not navigate; a 401 for the current bearer behaves as today; `ownsIts401` routes untouched.
  - LogoutPage: calls `signOutPush` with the captured user and token before `logout`, and `signOutPushLocal` with its returned hashes after the token is removed (a subscription created by a racing enrolment meanwhile is unsubscribed; a subscription lookup that stalled past the first bound is still unsubscribed by the second pass); still logs out when `signOutPush` hits its bound; on a plain-HTTP fake (no push APIs) no push request and the logout works.
  - `usePushHealth`: no push state → no request; remembered device → `repairPush` once per start and on `online`.
  - repair started by `usePushHealth` fires no `trackEvent` (spy).
  - `metrics-coverage.test.ts` and `offline-coverage.test.ts` pass.
- [ ] **Step 2-4:** FAIL → implement → PASS: `cd web && pnpm vitest run src/features/notifications src/features/auth src/features/inbox src/api src/lib && pnpm exec tsc -b && pnpm lint`; `go test ./internal/test/i18ntest/` (locales changed; a web-only push starts no Go CI run).
- [ ] **Step 5: Commit** `feat: Push notifications in Settings, the Inbox prompt and sign-out`.
- [ ] **Step 6: CI checkpoint.** Push; wait for `web-tests.yml` green (Go CI does not run for these paths; its last run, from Task 7, must be green).

### Task 12: Regression plan, docs and rollout handoff

**Files:**
- Modify: `docs/regression-test-plan.md` (Notifications), `CLAUDE.md` (Low balance notifications: several channels per installation, web push per device, always the full warning (App lock does not affect push); any `ECONUMO_NOTIFY_URL` mention left), `docs/webpush-setup.md` (operator rollout section)

- [ ] **Step 1: Regression items** (verifiable outcomes, 📱 where it applies): turn push on/off on this device; remove another device; with App lock on, a push still shows the full warning; explicit sign-out stops pushes (online: the device disappears from the list on another device); a password change (`update-password`) on another device → this device "Signed out", signing in again repairs it; a password reclaim (`reset-password`) → the device row is gone and the next start does not re-create it without Turn on; iOS Safari tab shows the Home Screen hint; cold iOS Home Screen receipt, tap opens the account; prompt shown once per browser profile; Telegram + two push devices each get one copy; key rotation → device repairs on next start; plain-http server shows no push row while sign-out still works; two users on one browser, online: after A signs out and B signs in, the next warning for A is not delivered to that browser. Telegram items use `ECONUMO_NOTIFY_TELEGRAM_TOKEN`.
- [ ] **Step 2: Rollout handoff** in `docs/webpush-setup.md` and the PR body: generate one key per environment (test, beta, production) with `econumo notify:webpush-key`, store `ECONUMO_NOTIFY_WEBPUSH_KEY` in that environment's persistent env file or secret store (never regenerated on deploy); BEFORE the deploy that carries this change, replace `ECONUMO_NOTIFY_URL=telegram://<token>@telegram` with `ECONUMO_NOTIFY_TELEGRAM_TOKEN=<token>` on every edge/production installation (a leftover non-empty `ECONUMO_NOTIFY_URL` fails boot); after the deploy, `get-settings` on each environment lists `webpush` with `available: true`.
- [ ] **Step 3:** `grep -rn ECONUMO_NOTIFY_URL --exclude-dir=node_modules --exclude-dir=superpowers internal cmd web/src docs deploy deployment .env.example CLAUDE.md` → only the boot-error message, its test and the rollout note.
- [ ] **Step 4: Commit** `docs: Regression items, guides and rollout for web push`.

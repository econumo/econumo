# Econumo bridge protocol, step 1: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A frozen, security-reviewed protocol spec; a public monorepo with the shared Go library, the key script, an example bridge and a checker; the bridge skill extended with the new protocol.

**Architecture:** The spec and its test vectors live in `econumo/econumo` and are the contract. `econumo/econumo-bridges` implements the bridge side: `core/` owns everything a provider must not write itself, a provider is a blocking Go function that asks the user through a session, and `checker/` tests a running bridge over the wire only. No Econumo server or web code changes.

**Tech Stack:** Go 1.27 (standard library only: `crypto/hpke`, `crypto/hkdf`, `crypto/tls`), POSIX sh + `openssl`, vitest with `@hpke/core` for the browser-side vectors, Docker (distroless static).

**Spec:** `docs/superpowers/specs/2026-12-20-econumo-bridge-protocol-design.md` ("the design").

## Global Constraints

- Three repositories, one PR each: `econumo/econumo` (Tasks 1-2), `econumo/econumo-bridges` (Tasks 3-9, new, public, AGPL-3), `econumo/skills` (Task 10, MIT).
- **Gate:** Tasks 3-10 start only after the security review of the spec (Task 2) has no open finding.
- Econumo stays MIT: nothing from `econumo-bridges` is copied into it. The vectors are written in `econumo` and copied from there.
- A bridge never writes to disk. It logs no request or answer body, header, step text, field value, sealed connection or connector error text.
- TLS 1.3 only. Plain http only on a loopback address. Redirects are never followed.
- Nothing that could make a bank send a code is retried automatically.
- The Go module `github.com/econumo/econumo-bridges` has no third-party dependency in step 1.
- Every commit in `econumo-bridges` carries `Signed-off-by` (`git commit -s`).
- The skill and docs say that no released Econumo speaks this protocol until build-order step 2 ships. Today's SimpleFIN-style protocol, its docs and `econumo/bridge-example` stay as they are.
- Out of scope: Econumo server and web code, the SimpleFIN and ZenMoney bridges, the worker sandbox and `trustCertificates` (both arrive with the ZenMoney bridge, their first user).

## Protocol values fixed by this plan

The spec (Task 1) states these; every later task uses them.

**Access string:** `ecb1.<client id>.<client secret>.<fingerprint>`. The client id is also the instance id. Secret and fingerprint are 32 bytes in unpadded base64url (43 characters). The fingerprint is SHA-256 over the DER SubjectPublicKeyInfo of `tls.key`.

**Key folder:** `tls.key` (PEM PKCS#8, P-256), `tls.crt` (PEM), `answers.key`, `sealing/<key id>.key`, `clients/<client id>.secret`. The last three hold 32 random bytes as one line of unpadded base64url. Ids match `[a-z0-9-]{1,32}`. A sealing key id is its UTC creation time, `20261222t161500z`; the greatest id in byte order seals, all of them open.

**Binding encoding:** each string as a 2-byte big-endian length followed by its UTF-8 bytes, concatenated; integers as decimal strings.

**Answer encryption:** HPKE base mode, DHKEM(X25519, HKDF-SHA256) / HKDF-SHA256 / AES-256-GCM. `info` = binding encoding of `econumo-bridge/1 answer`, answer key id, service, connection id, run id, step id. AAD is empty. The key id is the first 8 bytes of SHA-256 of the public key, in lowercase hex. Wire form: `<key id>.<base64url(enc || ciphertext)>`. The plaintext is JSON, `{"fields":{"<id>":"<value>"}}` or `{"callback_url":"..."}`, padded with trailing spaces to a multiple of 256 bytes, so its length does not reveal a password's length.

**Sealed connection** (opaque to Econumo; the reference construction): `v1.<key id>.<base64url(salt || ciphertext)>`. The salt is 32 random bytes; HKDF-SHA256(sealing key, salt, `econumo-bridge/1 seal`) gives 44 bytes: an AES-256-GCM key and a 12-byte nonce. AAD = binding encoding of `v1`, key id, instance id, user, service, connection id, revocation, generation.

**Requests:** `GET /v1/info`, `POST /v1/runs`, `GET /v1/runs/<id>?have=<generation>`, `POST /v1/runs/<id>/answer`, `POST /v1/runs/<id>/cancel`, all with `Authorization: Bearer <client secret>` and `Econumo-Bridge-Version: 1`.

- A start body is the design's example plus `"capabilities": []` and `"revocation": 0`. `connection` is `null` or `{"sealed","generation"}`.
- A run answer is `{"id","state","step"?,"connection"?,"result"?,"error"?}`.
- `have` is the generation the device has stored (0 for none). A run that saved state goes on only once `have` reaches that generation.
- A start for a connection that already has a live run cancels the older run.

**HTTP errors:** `{"error":{"code","retryable","retry_after"?}}` with 400 `invalid_request` or `unsupported_version`, 401 `unauthorized`, 404 `not_found` (also another instance's run), 409 `step_closed`, 413 `too_large`, 429 `rate_limited`, 503 `bridge_error`. Errors of a run use the design's code list. A sealed copy that does not open, or carries another revocation number, fails the run with `credentials_rejected`.

**Limits:** request body 2 MiB; `/v1/info` answer 8 MiB; run answer 16 MiB; sealed connection 1 MiB; logo 32 KiB; step image 512 KiB; step title 120 and text 2000 characters; 8 fields; field value 4096 bytes; 100 options; range 400 days; inactivity 10 minutes (30 for a URL step); terminal result kept 5 minutes; 4 live runs per user, 200 per bridge.

## Review Focus

1. The user closes the app in the middle of a sign-in, just after the bank rotated a token: the run must wait, then expire, and never go on with a token no device holds. Test in Task 5.
2. The user double-clicks Submit, or the browser resends the answer: the bank gets one code, not two. Test in Task 5.
3. The key folder was made by another user, so the container cannot read it: the bridge says which file and what to do, and exits. Test in Task 3.
4. A code with leading zeros, or a password with spaces, quotes or non-Latin letters: it arrives unchanged. Vectors in Task 1, test in Task 7.
5. A sync that crosses a clock change, or has rows exactly on a range edge: no row is lost or doubled. Test in Task 7, checker rule in Task 8.

---

## PR 1: `econumo/econumo`, branch `feature/econumo-bridge-protocol-spec`

### Task 1: The protocol spec and its test vectors

**Files:**
- Create: `docs/econumo-bridge-protocol.md`
- Create: `docs/econumo-bridge-protocol-vectors.json`
- Create: `internal/test/bridgevectors/vectors_test.go`
- Create: `web/src/test/bridge-vectors.test.ts`
- Modify: `web/package.json` (devDependency `@hpke/core`), `CLAUDE.md` ("Bridge protocol" rule and the "Where the detail lives" table), `docs/internals/imports.md`, `docs/import-bridges.md` (one paragraph: a new protocol is coming, today's stays until v2)

**Interfaces:**
- Produces: the vector file, copied unchanged by Task 4: `{"answer":[...],"seal":[...],"binding":[...],"access_string":[...]}`.
  - `answer`: `name, private_key, public_key, key_id, service, connection, run, step, info, plaintext, wire, made_by` (`go` or `js`)
  - `seal`: `name, key, key_id, salt, instance, user, service, connection, revocation, generation, plaintext, wire`
  - `binding`: `parts, hex`; `access_string`: `value, client, secret, fingerprint, valid`

- [ ] **Step 1: Write the spec.** Sections, in order: Status and versions; Terms; Key folder and access string; Transport; Requests; Runs and their states; Steps and fields; Answer encryption; The sealed connection; Data; Errors; Limits; Rules for a connector; Checking a bridge. Every value above appears once, every message has one complete JSON example on made-up data, and every rule uses MUST or MUST NOT and has an id (`T1`, `R4`...) that the checker prints. The state table names each allowed transition:

```
running        -> awaiting_input | completed | failed
awaiting_input -> running (answer, resend, or the bank approved) | failed
completed, failed: terminal, readable for 5 minutes, then 404
```

- [ ] **Step 2: Write the failing Go test.** `TestAnswerVectorsOpen` opens every `answer` entry with `hpke.Open` and compares the plaintext byte for byte; `TestSealVectors` recomputes `wire` from `salt`; `TestBindingVectors`; `TestAccessStringVectors`. `TestVectorsCoverTheHardCases` requires entries named `leading-zeros` (`"code":"004217"`), `unicode-password` (`"password":"pä ss\"wörd-пароль"`), `callback`, and `empty-field`, and at least one `answer` made by each of `go` and `js`.
- [ ] **Step 3:** Run `go test ./internal/test/bridgevectors/`. Expected: FAIL, the vector file does not exist.
- [ ] **Step 4: Create the vectors.** `UPDATE_VECTORS=1 go test ./internal/test/bridgevectors/` writes the Go-made entries and keeps the `js` ones; `UPDATE_VECTORS=1 pnpm vitest run src/test/bridge-vectors.test.ts` does the reverse. Private keys in the file are made for it and labelled as test-only.
- [ ] **Step 5: Write the vitest side.** It opens every `answer` entry, `go` ones included, with `@hpke/core` over WebCrypto, checks the padding is a multiple of 256 and trims it.
- [ ] **Step 6:** Run `go test ./internal/test/bridgevectors/` and, in `web/`, `pnpm vitest run src/test/bridge-vectors.test.ts`. Expected: PASS in both.
- [ ] **Step 7: Commit** `docs(bridges): Specify the Econumo bridge protocol with test vectors`.

### Task 2: Security review of the spec (gate)

**Files:** Modify: `docs/econumo-bridge-protocol.md`, vectors if a construction changes.

- [ ] **Step 1:** Run the `agent-review` skill with `--security` on the PR. Ask each reviewer to attack: the binding fields of both constructions, key rotation, `have` and checkpoints, revocation, answer repeats, instance isolation, what a compromised Econumo database gives, callback handling, and error or log leaks.
- [ ] **Step 2:** Fix each finding in the spec and the vectors, or decline it in writing with a reason. A declined finding rated P0 or P1 stays open until the maintainer decides.
- [ ] **Step 3:** Run both vector suites again (Task 1, step 6). Expected: PASS.
- [ ] **Step 4:** Commit `docs(bridges): Close the security review of the bridge protocol`, wait for green CI. The PR is merged before Task 3 publishes anything.

---

## PR 2: `econumo/econumo-bridges`, branch `feature/core-and-example`

### Task 3: Repository, key script and key loading

**Files:**
- Create on `main` as the first commit: `LICENSE` (AGPL-3.0), `README.md` (purpose, "not supported by any Econumo release yet")
- Create: `go.mod`, `.gitignore`, `CONTRIBUTING.md`, `.github/{workflows/ci.yml,dependabot.yml,CODEOWNERS}`, `scripts/check-dco.sh`
- Create: `scripts/gen-bridge-keys.sh`, `scripts/gen_bridge_keys_test.go`
- Create: `core/keys/keys.go`, `core/keys/keys_test.go`

**Interfaces:**
- Produces:

```go
package keys
type SealingKey struct { ID string; Key [32]byte }
type Set struct {
    TLS      tls.Certificate
    Answers  *ecdh.PrivateKey
    Sealing  []SealingKey        // sorted by ID, the last one seals
    Clients  map[string]string   // client id -> secret (base64url text)
}
func Load(dir string) (*Set, error)
func (s *Set) MatchClient(secret string) (clientID string, ok bool) // constant time, compares with every client
func Fingerprint(cert tls.Certificate) string
func AnswerKeyID(pub *ecdh.PublicKey) string
```

- Script usage: `gen-bridge-keys.sh <folder>`; `--add-client <id>`, `--rotate-client <id>`, `--rotate-sealing`, `--rotate-tls`, each followed by `<folder>`. The default client id is `econumo`. The access string is the only line on stdout; notes go to stderr.

- [ ] **Step 1: Write the failing script tests** (Go, running the script in `t.TempDir()`): `TestGenerate` (the folder loads with `keys.Load`; the printed fingerprint equals `keys.Fingerprint`; files are 0600, folders 0700), `TestRefusesExistingFolder` (exit 1, nothing changed), `TestRotateClientKeepsIDAndOtherClients`, `TestRotateSealingAddsNewestKeepsOld`, `TestRotateTLSChangesFingerprintOnly`, `TestFolderNameWithSpaces`.
- [ ] **Step 2: Write the failing key tests:** `TestLoadNamesTheUnreadableFile` (mode 0000: the error contains the path and `run the bridge as the user that owns the key folder`), `TestLoadRejects` (wrong length, bad id, no sealing key, no client, certificate not matching `tls.key`), `TestMatchClient`. Skip the mode test when running as root.
- [ ] **Step 3:** Run `go test ./...`. Expected: FAIL.
- [ ] **Step 4: Implement** the script (`set -eu`, `umask 077`, POSIX sh, only `openssl` besides standard tools; it builds in a temporary folder next to the target and renames it at the end) and `core/keys`.
- [ ] **Step 5: CI.** Jobs: `gofmt`, `go vet`, `go test -race ./...`; `shellcheck scripts/*.sh`; the script tests on `ubuntu-latest` and `macos-latest` (its `openssl` is LibreSSL); DCO on pull requests (each commit has a `Signed-off-by` matching its author; Dependabot is exempt). Dependabot: `github-actions`, `gomod`, `docker`, weekly.
- [ ] **Step 6:** Run `go test ./...`. Expected: PASS. Commit `feat(core): Generate and load bridge keys`.

### Task 4: Protocol types, sealing and answer decryption

**Files:**
- Create: `core/protocol/{types.go,validate.go,binding.go}`, `core/seal/seal.go`, `core/answer/answer.go`, tests beside each
- Create: `testdata/vectors.json` (copied; a first-line note in `testdata/README.md` names the source commit)

**Interfaces:**
- Consumes: `keys.Set`, `keys.SealingKey`.
- Produces:

```go
package protocol // Service, Info, StartRequest, Range, Connection, Run, Step, Field, Option, Result, Account, Transaction, Hold, RunError
type State string // StateRunning, StateAwaitingInput, StateCompleted, StateFailed
type Code string  // CodeCredentialsRejected, CodeConsentExpired, CodeNeedsUser, ... one per design code
func Binding(parts ...string) []byte
func (r StartRequest) Validate(now time.Time) error
func (s Step) Validate() error
func (r Result) Validate(rng Range) error

package seal
type Subject struct { Instance, User, Service, Connection string; Revocation, Generation int64 }
func Seal(set *keys.Set, sub Subject, state []byte) (string, error)
func Open(set *keys.Set, sub Subject, sealed string) ([]byte, error) // every failure is ErrRejected

package answer
type Target struct { Service, Connection, Run, Step string }
type Answer struct { Fields map[string]string; CallbackURL string }
func Open(set *keys.Set, t Target, wire string) (Answer, error)
```

- [ ] **Step 1: Write the failing tests.** The vectors pass. `TestOpenRejectsEveryChangedField` changes each `Subject` field in turn, and each `Target` field, and expects `ErrRejected`. `TestSealTwiceDiffers`. `TestOpenWithRotatedKey`. `TestSealedErrorsAreIndistinguishable` (unknown key id, cut text and wrong binding return the same error value). `Validate` tests cover each limit at its value and one above, an unknown field type, an `http:` URL, an SVG logo, a non-decimal amount, a row outside the range (`from` included, `to` excluded), duplicate row ids, and a `status` outside the list.
- [ ] **Step 2:** Run `go test ./core/...`. Expected: FAIL.
- [ ] **Step 3: Implement.** JSON decoding ignores unknown fields; amounts are strings matched by `^-?\d+(\.\d+)?$`.
- [ ] **Step 4:** Run `go test ./core/...`. Expected: PASS. Commit `feat(core): Add protocol types, connection sealing and answer decryption`.

### Task 5: Runs

**Files:** Create: `core/provider.go`, `core/runs/{manager.go,session.go}`, tests beside each

**Interfaces:**
- Consumes: Task 4.
- Produces:

```go
package core
type Provider interface {
    Services() []protocol.Service
    Connect(ctx context.Context, s Session) error
    Fetch(ctx context.Context, s Session, r protocol.Range) (protocol.Result, error)
}
type Session interface {
    Service() string
    Language() string
    Timezone() *time.Location
    Interactive() bool
    State() []byte                                     // opened connection, nil on a first connect
    Save(ctx context.Context, state []byte) error      // checkpoint: blocks until the device has stored it
    Ask(ctx context.Context, step protocol.Step) (answer.Answer, error)
    Wait(ctx context.Context, step protocol.Step, every time.Duration, done func(context.Context) (bool, error)) error
    HTTP() *http.Client                                // Task 6
}
var ErrResend error // returned by Ask when the user pressed "Send the code again"
type Failure struct { Code protocol.Code; Retryable bool; RetryAfter time.Duration }

package runs
func New(set *keys.Set, p core.Provider, opts Options) *Manager // Options: Now func() time.Time, limits, HTTPFor func(service string) *http.Client
func (m *Manager) Start(instance string, req protocol.StartRequest) (protocol.Run, error)
func (m *Manager) Get(instance, id string, have int64) (protocol.Run, error)
func (m *Manager) Answer(instance, id, step, wire, action string) error
func (m *Manager) Cancel(instance, id string) error
func (m *Manager) Close() // ends every run
```

- [ ] **Step 1: Write the failing tests**, using `testing/synctest` for time and a scripted provider:
  - `TestConnectWalksSteps`, `TestCompletedConnectCarriesSealedConnection`
  - `TestSaveWaitsForTheDevice`: after `Save`, the provider stays blocked while polls say `have=1` and goes on at `have=2`
  - `TestSaveWithNoDeviceExpires`: no poll for 10 minutes gives `failed`/`expired`, and the provider made no call after `Save` (Review Focus 1)
  - `TestSameAnswerTwiceReachesTheProviderOnce`, `TestDifferentSecondAnswerIsRefused` (409 `step_closed`) (Review Focus 2)
  - `TestResendGivesANewStepID`, `TestCorrectedAnswerGivesANewStepID`
  - `TestNonInteractiveAskFailsWithNeedsUser`: the step never becomes visible; the same for `Wait`
  - `TestOtherInstanceGetsNotFound` for Get, Answer and Cancel
  - `TestStaleRevocationIsRejectedBeforeTheProviderRuns`
  - `TestNewRunCancelsTheOlderOneOfTheConnection`, `TestRunLimits`
  - `TestPanicBecomesBridgeError`: neither the run nor the log contains the panic text
  - `TestTerminalResultIsReadableForFiveMinutes`, `TestInvalidStepOrResultBecomesBridgeError`
- [ ] **Step 2:** Run `go test ./core/...`. Expected: FAIL.
- [ ] **Step 3: Implement.** One goroutine per run; ids are 32 random bytes in base64url. A repeat is recognised by equal `wire` bytes. An error that is not a `Failure` becomes `bridge_error`, and only its Go type is logged. Decrypted state and answers are dropped when the run ends.
- [ ] **Step 4:** Run `go test -race ./core/...`. Expected: PASS. Commit `feat(core): Run providers with steps, checkpoints and expiry`.

### Task 6: Server and network guard

**Files:** Create: `core/server/server.go`, `core/netguard/netguard.go`, `core/main.go`, tests beside each

**Interfaces:**
- Consumes: Tasks 3-5.
- Produces:

```go
package server
func Handler(set *keys.Set, m *runs.Manager, info func() protocol.Info, log *slog.Logger) http.Handler
package netguard
func Client(hosts []string) *http.Client // exact host names, or "*.bank.example" for its subdomains
package core
func Main(p Provider) // reads KEYS_DIR (default /keys) and PORT (default 8443); serves until SIGTERM
```

- [ ] **Step 1: Write the failing server tests:** `TestRequiresBearer` (missing, wrong and lowercase-scheme headers; the answer is the same 401 for each), `TestRequiresVersion`, `TestTLS13Only`, `TestBodyLimit`, `TestUnknownRouteIs404WithAnErrorBody`, `TestLogsCarryNoSecrets` (a full sign-in at debug level: the log contains none of the secret, the password, the code, the sealed text, or the step text).
- [ ] **Step 2: Write the failing guard tests:** a host off the list, `http:`, an IP literal, a listed name resolving to loopback, private, link-local, CGNAT or IPv6 unique-local addresses, a redirect to a host off the list, and `HTTPS_PROXY` in the environment (ignored). The address is checked in `net.Dialer.Control`, after DNS, so a second lookup cannot change it.
- [ ] **Step 3:** Run `go test ./core/...`. Expected: FAIL. Implement both and `core.Main`. When `PLAIN_HTTP=1`, `Main` listens on `127.0.0.1` only.
- [ ] **Step 4:** Run `go test -race ./core/...`. Expected: PASS. Commit `feat(core): Serve the protocol over pinned TLS and guard outgoing requests`.

### Task 7: The example bridge

**Files:**
- Create: `providers/fakebank/{provider.go,bank.go,logo.png}`, `providers/fakebank/provider_test.go`
- Create: `bridges/example/{main.go,Dockerfile,compose.example.yml,README.md}`

**Interfaces:**
- Consumes: `core.Provider`, `core.Main`.
- Produces: services used by the checker, with these sign-in values (documented in the README):

| Service id | Shows | Values |
|---|---|---|
| `fake-sms` | password, then a code with resend; a wrong code comes back with `error` | `demo` / `pä ss"wörd`, code `004217` |
| `fake-approval` | a waiting step that ends by itself after 3 seconds | none |
| `fake-captcha` | an image with a field, then a choice of customer | `7K2M`, `personal` |
| `fake-redirect` | a URL step returning a callback address with `state` | `code=demo` |
| `fake-token` | a link with instructions and one field | `demo-token` |
| `fake-trouble` | token rotation on each fetch, one `partial` and one `failed` account, holds, a 20-second fetch, a code needed in the middle of a sync | `demo`, code `004217` |

- [ ] **Step 1: Write the failing tests:** one sign-in per service through `runs.Manager`; `TestPasswordArrivesUnchanged` (Review Focus 4); `TestRangeEdges`: for Europe/Kyiv local midnights across the March 2026 clock change, two adjoining ranges return every row exactly once, and a row at `to` belongs to the second (Review Focus 5); `TestIDsAreStableAcrossFetches`; `TestTransferLegsShareAnID`.
- [ ] **Step 2:** Run `go test ./providers/...`. Expected: FAIL. Implement; the bank is generated from a fixed seed relative to today and needs no network.
- [ ] **Step 3: Container.** Build stage plus `gcr.io/distroless/static:nonroot`. The Compose example uses `user: "${UID:-1000}:${GID:-1000}"`, `read_only: true`, `cap_drop: [ALL]`, `./keys:/keys:ro` and no published port.
- [ ] **Step 4:** Run `go test ./...`, then build the image, generate keys and start it with that Compose file. Expected: PASS; the container stays up and `curl` with the pinned key and the bearer secret gets `/v1/info`. Commit `feat(example): Add a fake bank bridge covering every step kind`.

### Task 8: The checker

**Files:** Create: `checker/{main.go,rules.go,client.go}`, `checker/{answers.example.json,mutants_test.go,README.md}`; modify `.github/workflows/ci.yml`

**Interfaces:**
- Consumes: the wire protocol, `core/protocol` types, `testdata/vectors.json`. It never imports `core/runs` or `core/server`.
- Produces: `go run ./checker --url https://host:8443 --access-string-file <file> [--answers answers.json] [--log-file <file>]`. It prints `PASS|FAIL|SKIP <rule id> <text>` per rule and exits 1 on any FAIL. Without `--answers` only the rules needing no sign-in run, the rest are SKIP. It never prints a secret.

- [ ] **Step 1: Write the failing mutant tests.** Each wraps the example's handler, breaks one thing, and expects exactly the named rule to fail: another TLS key; TLS 1.2 accepted; no bearer check; an oversized answer; a stale revocation accepted; a sealed copy accepted for another user; a repeated answer processed twice; a step shown to a non-interactive run; a row at `to` returned; an id that changes between fetches; an unknown state name; the password echoed in a step; a secret in the log file. `TestExampleIsClean` expects no FAIL and no SKIP.
- [ ] **Step 2:** Run `go test ./checker/`. Expected: FAIL.
- [ ] **Step 3: Implement.** The client pins the key in `tls.Config.VerifyConnection` (it also runs on a resumed session) and refuses redirects.
- [ ] **Step 4:** Run `go test ./checker/`. Expected: PASS.
- [ ] **Step 5: CI** builds the example image, starts it from the Compose example and runs the checker against it with `--answers` and `--log-file`. Expected: no FAIL, no SKIP. Commit `feat(checker): Check a running bridge against the protocol`.

### Task 9: Docs and the image

**Files:** Create: `docs/writing-a-provider.md`, `.github/workflows/publish.yml`; modify `README.md`, `CONTRIBUTING.md`

- [ ] **Step 1:** `docs/writing-a-provider.md`: the `Provider` and `Session` rules with one complete minimal provider that a test compiles (`docs/example_test.go`), stable ids, when to call `Save`, what never to log. `CONTRIBUTING.md`: DCO, tests against recorded and anonymised bank answers, review as trusted code, merged does not mean enabled.
- [ ] **Step 2:** `publish.yml`: a tag `example/vX.Y.Z` runs the tests and the checker job, then pushes `ghcr.io/econumo/bridge-example:vX.Y.Z` and `:latest` for amd64 and arm64. Permissions: `contents: read`, `packages: write`, for that job only.
- [ ] **Step 3:** Run the `agent-review` skill with `--security` on the PR, fix the findings, wait for green CI. Commit `docs: Explain how to write a provider`.
- [ ] **Step 4 (after the merge):** tag `example/v0.1.0`, check that the workflow is green and that `docker run` of the published image passes the checker.

---

## PR 3: `econumo/skills`, branch `feature/econumo-bridge-protocol`

### Task 10: The bridge skill

**Files:**
- Modify: `skills/build-econumo-bridge/SKILL.md`
- Create: `skills/build-econumo-bridge/references/econumo-protocol.md`, `references/econumo-protocol-testing.md`

- [ ] **Step 1:** `SKILL.md` gets a first decision: **today's protocol** (SimpleFIN-style; works with every current Econumo; the default) or **the Econumo bridge protocol** (services that need an SMS code or serve many users; no released Econumo supports it yet; for writing and checking only). Keep the existing workflow for the first. Add the terms "SMS code", "second factor" and "ZenPlugins" to the description.
- [ ] **Step 2:** `econumo-protocol.md`: the contract in short with the spec's rule ids; the spec wins on any difference. Two routes: a provider in `econumo-bridges`, or a bridge elsewhere in any language. For another language it lists what must be built (pinned TLS from `tls.key` and `tls.crt`, HPKE, sealing) and points to the vectors. `econumo-protocol-testing.md`: the key script, running the example, the checker.
- [ ] **Step 3: Test the skill.** Two fresh agents get only the skill: one is asked for a bridge for a bank with a static API token (expected: today's protocol), one for a bank with password and SMS (expected: a provider in `econumo-bridges` that the checker passes, and a clear note that no released Econumo can use it yet). Fix what misled them.
- [ ] **Step 4:** Commit `feat(bridge): Cover the Econumo bridge protocol`. Merge after PR 2.

## Done when

- The spec is merged with no open security finding, and its vectors pass in Go and in JavaScript.
- The published example image passes the checker with no FAIL and no SKIP, and every mutant is caught.
- The skill leads both test agents to the right protocol.
- Build-order step 2 (Econumo's side) can be planned from the spec alone.

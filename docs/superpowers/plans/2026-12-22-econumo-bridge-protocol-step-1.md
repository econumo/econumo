# Econumo bridge protocol, step 1: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A security-reviewed protocol spec, checked on paper against SimpleFIN and ZenPlugins and still open to change until both run on it; a public monorepo with the shared Go library, the key script, an example bridge and a checker; the bridge skill extended with the new protocol.

**Architecture:** The spec and its test vectors live in `econumo/econumo` and are the contract. `econumo/econumo-bridges` implements the bridge side: `core/` owns everything a provider must not write itself, a provider is a blocking Go function that asks the user through a session, and `checker/` tests a running bridge over the wire only. No Econumo server or web code changes.

**Tech Stack:** Go 1.27 (standard library only: `crypto/hpke`, `crypto/hkdf`, `crypto/tls`), POSIX sh + `openssl`, vitest with `@hpke/core` for the browser-side vectors, Docker (distroless static).

**Spec:** `docs/superpowers/specs/2026-12-20-econumo-bridge-protocol-design.md` ("the design").

## Global Constraints

- Task 0 comes first and publishes nothing.
- Three repositories, one PR each: `econumo/econumo` (Tasks 1-2), `econumo/econumo-bridges` (Tasks 3-9, new, public, AGPL-3), `econumo/skills` (Task 10, MIT).
- **Gate:** Tasks 3-10 start only after the security review of the spec (Task 2) has no open finding.
- Econumo stays MIT: nothing from `econumo-bridges` is copied into it. The vectors are written in `econumo` and copied from there.
- A bridge never writes to disk. It logs no request or answer body, header, URL, run id, step text, field value, sealed connection or connector error text.
- TLS 1.3 only. Plain http only on a loopback address. Redirects are never followed.
- Nothing that could make a bank send a code is retried automatically.
- The Go module `github.com/econumo/econumo-bridges` has no third-party dependency in step 1.
- Every commit in `econumo-bridges` carries `Signed-off-by` (`git commit -s`); Dependabot's commits are the one exception, stated in `CONTRIBUTING.md`.
- The skill and docs say that no released Econumo speaks this protocol until build-order step 2 ships. Today's SimpleFIN-style protocol, its docs and `econumo/bridge-example` stay as they are.
- **The spec is version 1 draft until the SimpleFIN and ZenMoney bridges pass the checker** (build-order steps 3 and 4). Until then a change to it is allowed, goes to the spec, vectors, core, checker and skill together, and gets a security review when it touches authentication, encryption, sealing, runs or callbacks. No Econumo release turns the protocol on before that.
- Not in this plan, but in the same piece of work, each with its own plan: Econumo's server and web code, the SimpleFIN bridge, the ZenMoney bridge with the worker sandbox and `trustCertificates`.

## Protocol values fixed by this plan

The spec (Task 1) states these; every later task uses them.

**Access string:** `ecb1.<client id>.<client secret>.<fingerprint>`. The client id is also the instance id. Secret and fingerprint are 32 bytes in unpadded base64url (43 characters). The fingerprint is SHA-256 over the DER SubjectPublicKeyInfo of `tls.key`.

**Key folder:** `tls.key` (PEM PKCS#8, P-256), `tls.crt` (PEM), `answers.key`, `sealing/<key id>.key`, `clients/<client id>.secret`. The last three hold 32 random bytes as one line of unpadded base64url. Ids match `[a-z0-9-]{1,32}`. Sealing key ids are a counter, `k0001`, `k0002`...; the greatest in byte order seals, all of them open. Changes to the folder take effect when the bridge restarts.

**Binding encoding:** each string as a 2-byte big-endian length followed by its UTF-8 bytes, concatenated; integers as decimal strings without sign or leading zeros. Protocol ids (service, connection, user, run, step, key) match `[A-Za-z0-9._-]{1,128}`; account, transaction, hold and transfer ids are opaque text of 1 to 512 bytes, with no leading or trailing spaces (account ids no repeated ones either), and are part of no binding, so ids Econumo already stores stay valid. Every protocol id is checked, every integer is below 2^53, both before encoding; `Binding` panics on a longer part, which no checked input can reach.

**Answer encryption:** HPKE base mode, DHKEM(X25519, HKDF-SHA256) / HKDF-SHA256 / AES-256-GCM. `info` = binding encoding of `econumo-bridge/1 answer`, answer key id, service, connection id, run id, step id. AAD is empty. The key id is the first 8 bytes of SHA-256 of the public key, in lowercase hex. Wire form: `<key id>.<base64url(enc || ciphertext)>`. The plaintext is JSON, `{"fields":{"<id>":"<value>"}}` or `{"callback_url":"..."}`, padded with trailing spaces to a multiple of 256 bytes, so its length shows only which 256-byte step it falls in. The spec states that remainder.

**Sealed connection** (opaque to Econumo; the reference construction): `v1.<key id>.<base64url(salt || ciphertext)>`. The salt is 32 random bytes; HKDF-SHA256(sealing key, salt, `econumo-bridge/1 seal`) gives 44 bytes: an AES-256-GCM key and a 12-byte nonce. AAD = binding encoding of `v1`, key id, instance id, user, service, connection id, generation.

**Requests:** `GET /v1/info`, `POST /v1/runs` and `POST /v1/runs/<id>` (continue), all with `Authorization: Bearer <client secret>` and `Econumo-Bridge-Version: 1`.

- A start body is the design's example. `callback_url` is the instance's `https://.../import/bridge-callback`, or `null` without a public URL. `connection_id` is opaque to the bridge; Econumo sends `<source id>.<revocation number>`. `connection` is `null` or `{"sealed","generation"}`. A `connect` with `interactive: false`, or a `fetch` with `connection: null`, is a 400. A non-interactive `fetch` of a service with `background: false` fails with `needs_user` before the provider runs.
- A continue body is `{"seen","wait"?,"answer"?,"cancel"?}`: `seen` from 0 to the run's version (a greater one is a 400 and changes nothing), `wait` from 0 (the default) to 20 seconds, `answer` either `{"step","sealed"}` or `{"step","action"}`, and `cancel: true`; `answer` and `cancel` together are a 400.
- A run answer, from start and continue alike, is `{"id","version","state","step"?,"connection"?,"result"?,"error"?}`. `connection` is `{"sealed","generation"}`. `version` starts at 1 and goes up by 1 with every change of the state, step or connection. `connection` and `result` are present only when they changed after `seen` (completing a run counts as a change of both); the rest always.
- **Waiting.** A continue request is answered at once when the run's version is above `seen`, and otherwise when it changes or `wait` ends. One request waits per run: a newer one makes the earlier one answer with the current state. A waiting request whose caller went away is dropped.
- **Saving.** When a connector saves state, the version goes up with the new `connection`, and `Save` blocks until a continue request names that version or a later one as `seen`. For releasing a save the greatest `seen` so far counts, so a late repeat with a smaller one takes nothing back; what an answer includes depends only on that request's own `seen`. Meanwhile the state stays `running`. The caller names a version only after its `connection` is stored. A `connect` that started with `connection: null` keeps these copies staged (stored on the device apart from the connection in use), which replace the device's connection when the run completes and are dropped when it fails. A `fetch`, and a `connect` that renews a saved connection, write each copy straight to the device's connection, because the bank may already have cancelled the token in the old one. The `connection` in a `completed` answer holds nothing back; the answer stays readable for 5 minutes, also after it was seen, by asking again with a smaller `seen`.
- **Results.** A completed `connect` has `{"accounts":[...]}` with the design's account fields and no rows; a completed `fetch` has the accounts with their rows, status and covered range.
- **Generations.** A first connect starts from 0. Each save and each reseal with a newer key adds exactly 1; a `completed` answer repeats the latest copy, or a resealed one. A completed `connect` or `fetch` always has a `connection`; a first `connect` that never saved state fails with `bridge_error`.
- **One terminal transition.** Completion, failure, cancel and expiry race for it once; the first wins, cancels the run's context, releases every waiter and drops later saves, answers and results.
- Runs are per device: a new run does not touch another run of the same connection. One run per connection on a device is the browser's lock.
- **Answers.** A submission is the step id plus its exact `sealed` text or `action`. Its acceptance is recorded before the connector wakes. The same submission again gets the same treatment as a plain continue until the run is forgotten; any other one gets 409, also after the run ended; 404 only once it is forgotten. The bridge remembers a SHA-256 of the binding encoding of step, action and SHA-256 of `sealed` (in hex), not the text. Before accepting, it checks the submission against the open step: an offered `resend`, `ok` for a step with `ack: true`, or an answer with exactly the step's field ids and values that fit their type, or a `callback_url` for a step that returns; nothing for a waiting step. A misfit is 400 and leaves the step open. A client that retries MUST resend the stored bytes, not encrypt again. `cancel` on an ended run changes nothing and answers with its final state.
- **URL steps.** `"url": {"href","returns"}`. With `returns: true` the answer is a `callback_url`: from the callback page, or pasted by the user, which a bridge accepts always. With `returns: false` it is a plain link beside fields. The connector checks the address's scheme, host and path against the one it asked for, refuses repeated parameters, and checks `state` (single use, bound to run and step), PKCE and issuer where the bank has them. A failed check is a new step with `error` and new `state` and PKCE values. `core/callback` does all of this, so a connector does not write it itself.
- **Expiry.** A step's `expires_at` passes: the run fails with `expired`, and a late answer gets 409. A continue request does not extend a step; it does extend inactivity, from the moment it arrives. Deadlines are compared with the clock when an answer, a save or a result arrives, not only by a timer. A run accepts at most 20 submissions and lives at most 60 minutes; then it fails with `expired`.
- **Duties of Econumo**, in the spec and built in step 2: a 404 for a run it recorded as live means `expired`; raising a revocation number cancels the connection's live runs, and their later answers and results are dropped, with the number checked again before an import commits; live run ids stay in memory, never in the database, logs or audit log (with the client secret they would open a live run); the browser names a version as seen only after the IndexedDB transaction with its connection committed, and cancels the run when it cannot store it; a service with `background: false` is never synced from the sidebar; each device run holds an ownership token, checked in the same transaction as every write and cleared by Disconnect, sign-out and a new connect, so a late answer cannot bring a connection back; after `credentials_rejected` or a raised revocation number the next `connect` sends `connection: null`; a connection epoch, raised by every completed `connect`, is compared before an import commits; the callback page is served with `Referrer-Policy: no-referrer` and `Cache-Control: no-store`.
- A step's `error` is one of `wrong_answer`, `code_expired`, `too_many_attempts`, `callback_rejected`, `try_again`; an unknown value reads as `try_again`. Econumo words it in the user's language.
- Field types: `text`, `password`, `code`, `number`, `choice`, `phone`, `date` (`YYYY-MM-DD`).

**HTTP errors:** `{"error":{"code","retryable","retry_after"?}}` with 400 `invalid_request`, `unsupported_version` or `unknown_key` (the answer names another answer key: Econumo reads `/v1/info` again and the browser encrypts once more; the step stays open), 401 `unauthorized`, 404 `not_found` (also another instance's run), 409 `step_closed`, 413 `too_large`, 429 `rate_limited`, 503 `bridge_error`. Errors of a run use the design's code list. A sealed copy that does not open, one sent under another connection id included, fails the run with `credentials_rejected`.

**Limits:** request body 2 MiB; `/v1/info` answer 8 MiB; run answer 16 MiB; sealed connection 1 MiB; logo 32 KiB; step image 512 KiB; step title 120 and text 2000 characters; 8 fields; field value 4096 bytes; `callback_url` 8192 bytes; `answer` text 256 KiB; 100 options; range 401 days plus 2 hours for clock changes (400 days, plus the day the exclusive end adds); inactivity 10 minutes (30 for a URL step); terminal result kept 5 minutes; 4 live runs and 20 starts in 10 minutes per user, 200 live runs per bridge; retained results take at most 256 MiB in total, and a run whose result does not fit fails with `service_unavailable`, retryable. No result is dropped early.

## Review Focus

1. The user closes the app in the middle of a sign-in, just after the bank rotated a token: the run must wait, then expire, and never go on with a token no device holds. Test in Task 5.
2. The user double-clicks Submit, or the browser resends the answer: the bank gets one code, not two. Test in Task 5.
3. The key folder was made by another user, so the container cannot read it: the bridge says which file and what to do, and exits. Tests in Tasks 3 and 7.
4. A code with leading zeros, or a password with spaces, quotes or non-Latin letters: it arrives unchanged. Vectors in Task 1, test in Task 7.
5. A sync that crosses a clock change, or has rows exactly on a range edge: no row is lost or doubled. Test in Task 7, checker rule in Task 8.

---

## Before any PR

### Task 0: Try real connectors before the spec is written (throwaway)

**Goal:** find what would change the protocol while changing it costs an edit. The code is a spike: no tests, not reviewed, not published, deleted at the end. Only its findings are kept.

**Files:** all code in a scratch folder outside every repository. Modify: the design (each finding that changes a rule; a short "What the connector test showed" section).

The connectors, at one ZenPlugins commit, built with its own `yarn build <id>` and loaded in goja unchanged. No real bank and no real account: a local fake server gives the answers, taken from each connector's own `__tests__` where they exist and written from its code where they do not.

| Connector | Stands for | Must show |
|---|---|---|
| `trading212` | API key | the bundle loads and runs; accounts and rows convert |
| `ukrsibbank` | password and a typed code | the script stays paused in `readLine` for 5 minutes and then goes on; how often it saves in one sync; that every movement on the user's own account has an id, and that only the other side of a transfer lacks one |
| `postal-savings-rs` | silent approval | the bridge can tell from its requests when the wait begins and ends; nothing is sent in the background when the run is refused first |
| `yandex-money` | OAuth | app details put in place of placeholders in the built bundle; an added `state` that the connector never sees; the code reaches the connector |

- [ ] **Step 1:** Build the four bundles. Note the size, build time and anything the build needs from the network.
- [ ] **Step 2:** Write the smallest host shim that runs them, with the three requests in front of it over plain local http and no encryption. A small script plays Econumo: it starts a run, continues with `seen` and `wait`, answers steps and stores the connection.
- [ ] **Step 3:** Run every row of the table. For `ukrsibbank` count the saves and the time they add at 20 and 200 ms per round trip. If saving takes more than a fifth of the sync, waiting on every save is reconsidered before Task 1.
- [ ] **Step 4:** For each connector, also stop the script in the middle: drop an answer and ask again with the same `seen`; go away while a save waits; cancel while a step is open. Also run `connect` and then `fetch` with the connection it returned: `connect` runs the connector's whole function, so the `fetch` must not ask for a second code. Read `bidv-vn`, which wants a captcha for every login, and say what its user would see.
- [ ] **Step 5:** Write the findings into the design and correct this plan. A finding that breaks one of the maintainer's decisions (connectors used as they are, credentials only on the device) goes to the maintainer before Task 1. If `ukrsibbank` has no usable ids, choose another connector of its type for build-order step 4.
- [ ] **Step 6:** Delete the scratch folder. Commit `docs(bridges): Record what real connectors need from the protocol`.

---

## PR 1: `econumo/econumo`, branch `feature/econumo-bridge-protocol-spec`

### Task 1: The protocol spec and its test vectors

**Files:**
- Create: `docs/econumo-bridge-protocol.md`
- Create: `docs/econumo-bridge-protocol-vectors.json`
- Create: `internal/test/bridgevectors/{vectors_test.go,generate_test.go}`
- Create: `web/src/test/bridge-vectors.test.ts`
- Modify: `web/package.json` and the lockfile (devDependency `@hpke/core`), `CLAUDE.md` ("Bridge protocol" rule and the "Where the detail lives" table), `.github/workflows/go-tests.yml` and `web-tests.yml` (the vector file in their `push` and `pull_request` paths), `docs/internals/imports.md`, `docs/import-bridges.md` (one paragraph: a new protocol is coming, today's stays until v2)

**Interfaces:**
- Produces: the vector file, copied unchanged by Task 4: `{"answer":[...],"seal":[...],"binding":[...],"access_string":[...]}`.
  - `answer` (keys are the raw 32 bytes in hex; Go wraps them with `hpke.NewDHKEMPrivateKey`, JavaScript with the suite's `deserializePrivateKey`): `name, private_key, public_key, key_id, service, connection, run, step, info, plaintext, wire, made_by` (`go` or `js`)
  - `seal`: `name, key, key_id, salt, instance, user, service, connection, generation, plaintext, wire`
  - `binding`: `parts, hex`; `access_string`: `value, client, secret, fingerprint, valid`

- [ ] **Step 1: Write the spec.** Sections, in order: Status and versions; Terms; Key folder and access string; Transport; Requests; Runs and their states; Steps and fields; Answer encryption; The sealed connection; Data; Errors; Limits; Rules for a connector; Checking a bridge. Every value above appears once, every message has one complete JSON example on made-up data, and every rule uses MUST or MUST NOT and has an id (`T1`, `R4`...); each is marked as visible from outside, which the checker prints, or internal, which it does not. The state table names each allowed transition:

```
running        -> awaiting_input | completed | failed
awaiting_input -> running (answer, resend, or the bank approved) | failed
completed, failed: terminal, readable for 5 minutes, then 404 (404 also after a restart)
```

- [ ] **Step 2: Prove on paper that the two real bridges fit.** Add an appendix, "Compatibility", with two tables; every row names the protocol message that carries it, or a decision to drop it with the reason. A row that fits nowhere changes the spec now.
  - SimpleFIN: the setup token claim, the access URL, `balances-only`, date ranges, `pending`, account and connection errors, every field `internal/imports/simplefin/client.go` reads, account and transaction ids exactly as Econumo stores them today (spaces collapsed in account ids as `NormalizeExternalAccountID` does, transaction ids trimmed, otherwise unchanged; existing mappings and seen rows depend on them), and SimpleFIN-style bridges listed by an operator.
  - ZenPlugins, read at the commit to be pinned: every `ZenMoney.*` function and option its connectors call, every `preferences.xml` input type and attribute (a checkbox becomes a `choice` of two), every account and transaction field in `src/types/zenmoney.ts`, and its error classes. Count the connectors that use each one, and list by name those that cannot work, starting from the design's "Connector types".
- [ ] **Step 3: Write the failing Go test.** `TestAnswerVectorsOpen` opens every `answer` entry with `hpke.Open` and compares the plaintext byte for byte; `TestSealVectors` recomputes `wire` from `salt`; `TestBindingVectors`; `TestAccessStringVectors`. `TestVectorsCoverTheHardCases` requires entries named `leading-zeros` (`"code":"004217"`), `unicode-password` (`"password":"pä ss\"wörd-пароль"`), `callback`, and `empty-field`, and at least one `answer` made by each of `go` and `js`.
- [ ] **Step 4:** Run `go test ./internal/test/bridgevectors/`. Expected: FAIL, the vector file does not exist.
- [ ] **Step 5: Write the vitest side.** It opens every `answer` entry, `go` ones included, with `@hpke/core` over WebCrypto, checks that the padded UTF-8 length is a multiple of 256, and trims it.
- [ ] **Step 6: Generate the vectors.** Both suites have a separate generator that runs only with `UPDATE_VECTORS=1`, checks nothing, and replaces only its own language's entries: `UPDATE_VECTORS=1 go test -run TestGenerate ./internal/test/bridgevectors/`, then `UPDATE_VECTORS=1 pnpm vitest run src/test/bridge-vectors.test.ts -t generate`. Private keys in the file are made for it and labelled as test-only. Include plaintexts whose JSON is 255, 256 and 257 bytes.
- [ ] **Step 7:** Run `go test ./internal/test/bridgevectors/` and, in `web/`, `pnpm vitest run src/test/bridge-vectors.test.ts`. Expected: PASS in both.
- [ ] **Step 8: Commit** `docs(bridges): Specify the Econumo bridge protocol with test vectors`.

### Task 2: Security review of the spec (gate)

**Files:** Modify: `docs/econumo-bridge-protocol.md`, vectors if a construction changes.

- [ ] **Step 1:** Run the `agent-review` skill with `--security` on the PR. Ask each reviewer to attack: the binding fields of both constructions, key rotation, saves and the `seen` number, revocation through the connection id, answer repeats, instance isolation, what a compromised Econumo database gives, callback handling, and error or log leaks.
- [ ] **Step 2:** Fix each finding in the spec and the vectors, or decline it in writing with a reason. A declined finding rated P0 or P1 stays open until the maintainer decides.
- [ ] **Step 3:** Run both vector suites again (Task 1, step 7). Expected: PASS.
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

- Script usage: `gen-bridge-keys.sh <folder>`; `--add-client <id>`, `--rotate-client <id>`, `--rotate-sealing`, `--rotate-tls`, `--rotate-answers`, `--print <id>`, each followed by `<folder>`. The default client id is `econumo`. Stdout holds only access strings: one for a new folder, an added, rotated or printed client; one line per client after `--rotate-tls`; nothing after `--rotate-sealing` or `--rotate-answers`. Notes go to stderr, with the reminder to restart the bridge.

- [ ] **Step 1: Write the failing script tests** (Go, running the script in `t.TempDir()`): `TestGenerate` (the folder loads with `keys.Load`; the printed fingerprint equals `keys.Fingerprint`; files are 0600, folders 0700), `TestRefusesExistingFolder` (exit 1, nothing changed), `TestRotateClientKeepsIDAndOtherClients`, `TestRotateSealingAddsNewestKeepsOld`, `TestRotateTLSChangesFingerprintOnly`, `TestRotateAnswersChangesOnlyThatKey`, `TestTwoSealingRotationsInOneSecond`, `TestConcurrentRunsRefuse`, `TestTLSKeyIsPKCS8`, `TestFailingOpensslLeavesNothing` (a stub `openssl` on PATH that fails or prints too little), `TestFolderNameWithSpaces`.
- [ ] **Step 2: Write the failing key tests:** `TestLoadNamesTheUnreadableFile` (an unreadable file, and an unreadable folder: the error contains the path and `run the bridge as the user that owns the key folder`), `TestLoadRejects` (wrong length, bad id, no sealing key, no client, certificate not matching `tls.key`), `TestMatchClient`. Skip the mode test when running as root.
- [ ] **Step 3:** Run `go test ./...`. Expected: FAIL.
- [ ] **Step 4: Implement** `core/keys` (all functions above) and the script (`set -eu`, `umask 077`, POSIX sh, only `openssl` besides standard tools; a new folder is built beside the target and renamed; changes to an existing folder write each file beside its target and rename it, under a `mkdir` lock; no pipeline whose first command could fail unseen, and every generated value has its length checked). A half-replaced TLS pair is caught by `Load`.
- [ ] **Step 5: CI.** Jobs: `gofmt`, `go vet`, `go test -race ./...`; `shellcheck scripts/*.sh`; the script tests on `ubuntu-latest` and `macos-latest` (once with `/usr/bin/openssl`, which is LibreSSL, first on PATH, once with Homebrew's OpenSSL; each prints `openssl version`); DCO on pull requests (each commit has a `Signed-off-by` matching its author; Dependabot is exempt). Dependabot: `github-actions`, `gomod`, `docker`, weekly.
- [ ] **Step 6:** Run `go test ./...`. Expected: PASS. Commit `feat(core): Generate and load bridge keys`.

### Task 4: Protocol types, sealing and answer decryption

**Files:**
- Create: `core/protocol/{types.go,validate.go,binding.go}`, `core/seal/seal.go`, `core/answer/answer.go`, tests beside each
- Create: `testdata/vectors.json` (copied; a first-line note in `testdata/README.md` names the source commit)

**Interfaces:**
- Consumes: `keys.Set`, `keys.SealingKey`.
- Produces:

```go
package protocol // Service, Info, StartRequest, ContinueRequest, Range, Connection, Run, Step, Field, Option, Result, Account, Transaction, Hold, RunError
type State string // StateRunning, StateAwaitingInput, StateCompleted, StateFailed
type Code string  // CodeCredentialsRejected, CodeConsentExpired, CodeNeedsUser, ... one per design code
func Binding(parts ...string) []byte
func (r StartRequest) Validate(now time.Time) error
func (r ContinueRequest) Validate() error // all but seen against the run's version, which the manager checks
func (s Step) Validate() error
func (r Result) Validate(rng Range) error

package seal
type Subject struct { Instance, User, Service, Connection string; Generation int64 }
func Seal(set *keys.Set, sub Subject, state []byte) (string, error)
func Open(set *keys.Set, sub Subject, sealed string) (state []byte, oldKey bool, err error) // every failure is ErrRejected

package answer
type Target struct { Service, Connection, Run, Step string }
type Answer struct { Fields map[string]string; CallbackURL string }
func Open(set *keys.Set, t Target, wire string) (Answer, error)
```

- [ ] **Step 1: Write the failing tests.** The vectors pass. `TestOpenRejectsEveryChangedField` changes each `Subject` field in turn, and each `Target` field, and expects `ErrRejected`. `TestSealTwiceDiffers`. `TestOpenWithRotatedKey`. `TestSealedErrorsAreIndistinguishable` (unknown key id, cut text and wrong binding return the same error value). `Validate` tests cover a `fetch` without a connection, each limit at its value and one above, an unknown field type, an `http:` URL, an SVG logo, a non-decimal amount, a row outside the account's covered range (`from` included, `to` excluded), a covered range outside the requested one, duplicate row ids in one account (allowed across accounts), duplicate account ids (`aB3x` and `Ab3X` are duplicates), an account id with a double space, an id or integer over its limit, and a `status` outside the list.
- [ ] **Step 2:** Run `go test ./core/...`. Expected: FAIL.
- [ ] **Step 3: Implement.** JSON decoding ignores unknown fields; amounts are strings matched by `^-?\d+(\.\d+)?$`.
- [ ] **Step 4:** Run `go test ./core/...`. Expected: PASS. Commit `feat(core): Add protocol types, connection sealing and answer decryption`.

### Task 5: Runs

**Files:** Create: `core/provider.go`, `core/callback/callback.go`, `core/runs/{manager.go,session.go}`, tests beside each

**Interfaces:**
- Consumes: Task 4.
- Produces:

```go
package core
type Registration struct { // one per service; Hosts and Origins are private to the bridge, both empty means no network
    Service  protocol.Service
    Hosts    []string
    Origins  []string // exact scheme://host:port the operator listed, such as a SimpleFIN-style bridge
    Provider Provider
}
type Provider interface {
    Connect(ctx context.Context, s Session) ([]protocol.Account, error) // the accounts, without rows
    Fetch(ctx context.Context, s Session, r protocol.Range) (protocol.Result, error)
}
type Session interface {
    Service() string
    Language() string
    Timezone() *time.Location
    Interactive() bool                                 // check before any request that can make the bank send a code
    Range() protocol.Range                             // also on connect, for connectors that ask for a start date
    CallbackURL() string                               // empty: the user pastes the address
    State() []byte                                     // opened connection, nil on a first connect
    Save(ctx context.Context, state []byte) error      // blocks until the device has stored it
    Ask(ctx context.Context, step protocol.Step) (answer.Answer, error)
    Wait(ctx context.Context, step protocol.Step, every time.Duration, done func(context.Context) (bool, error)) error
    HTTP() *http.Client                                // Task 6
}
var ErrResend = errors.New("resend") // returned by Ask when the user pressed "Send the code again"
type Failure struct { Code protocol.Code; Retryable bool; RetryAfter time.Duration }
func (f Failure) Error() string // the code only

package callback
type Flow struct { State, Verifier, Challenge string }           // one per step, made with crypto/rand
type Expect struct { RedirectURL, Issuer string }               // Issuer empty: the bank sends none
func New() Flow
func (f *Flow) Check(callbackURL string, want Expect) (url.Values, error) // succeeds at most once

package runs
func New(set *keys.Set, regs []core.Registration, opts Options) *Manager // Options: limits, HTTPFor func(hosts, origins []string) *http.Client
func (m *Manager) Start(instance string, req protocol.StartRequest) (protocol.Run, error)
func (m *Manager) Continue(ctx context.Context, instance, id string, req protocol.ContinueRequest) (protocol.Run, error) // waits up to req.Wait
func (m *Manager) Close() // ends every run
var ErrNotFound, ErrStepClosed, ErrInvalid, ErrUnknownKey, ErrRateLimited, ErrCapacity error // Task 6 maps them to 404, 409, 400, 400, 429, 503
```

- [ ] **Step 1: Write the failing tests**, using `testing/synctest` for time (everything is created inside the bubble, no real network) and a scripted provider:
  - `TestConnectWalksSteps`, `TestCompletedConnectCarriesConnectionAndAccounts`
  - `TestContinueReturnsAtOnceWhenBehind`, `TestContinueWaitsForAChange`, `TestContinueAnswersWhenWaitEnds`, `TestNewerContinueReleasesTheEarlierOne`, `TestCallerGoneLeavesNoGoroutine`
  - `TestLostAnswerIsRepeated`: the same `seen` twice gives the same step, connection and result
  - `TestSaveWaitsForTheDevice`: after `Save`, the provider stays blocked and each continue with an older `seen` repeats the connection, until one names its version or a later one; a `seen` above the run's version is `ErrInvalid` and releases nothing
  - `TestSaveWithNoDeviceExpires`: no continue request for 10 minutes gives `failed`/`expired`, and the provider made no call after `Save` (Review Focus 1)
  - `TestSameAnswerTwiceReachesTheProviderOnce`, `TestDifferentSecondAnswerIsRefused` (`ErrStepClosed`), `TestRepeatAfterTheNextStepOpened`, `TestResendTwiceSendsOneCode`, `TestSimultaneousAnswers` (Review Focus 2)
  - `TestResendGivesANewStepID`, `TestCorrectedAnswerGivesANewStepID`
  - `TestNonInteractiveAskFailsWithNeedsUser`: the step never becomes visible; the same for `Wait`; `TestNonInteractiveConnectIsRefused`; `TestServiceWithoutBackgroundIsNotRun`: a non-interactive fetch gives `needs_user` and the provider is never called
  - `TestOtherInstanceGetsNotFound`, for a plain continue, an answer and a cancel
  - `TestCopyOfAnotherConnectionIDIsRejectedBeforeTheProviderRuns`
  - `TestTwoDevicesRunSideBySide`, `TestRunLimits`, `TestStartLimit`, `TestRetainedResultsStayUnderTheByteCap`
  - `TestTerminalTransitionHappensOnce`: cancel, expiry and `Close` against `Save`, `Ask`, `Wait` and a returning provider, under `-race`; no goroutine is left
  - `TestStepExpiry`: a continue request does not extend it, a late answer gets `ErrStepClosed`, also before the timer fired
  - `TestMisfitAnswerLeavesTheStepOpen`: an unknown or missing field, a value off the choice list, fields for a URL step, `resend` or `ok` where none is offered, any answer to a waiting step
  - `TestMessageStep`: `Ask` with `Ack` returns after `ok`
  - `TestSubmissionLimit`, `TestRunLifetime`, `TestGenerationsCountUp`, `TestFirstConnectWithoutStateFails`
  - `TestOldSealingKeyIsReplaced`: a fetch that never calls `Save` still completes with a connection sealed by the newest key, generation plus one
  - `callback.TestCheck` refuses another scheme, host, port or path, a repeated parameter, a missing, wrong or already used `state`, and a wrong or missing issuer when one is expected; it accepts the values in the query or in the fragment, not in both
  - `TestCallbackURLStep`: with a callback address, and pasted without one
  - `TestServicesDoNotShareHosts`, `TestUnknownServiceIsRefused`
  - `TestPanicBecomesBridgeError`: neither the run nor the log contains the panic text
  - `TestTerminalResultIsReadableForFiveMinutes`, `TestInvalidStepOrResultBecomesBridgeError`
- [ ] **Step 2:** Run `go test ./core/...`. Expected: FAIL.
- [ ] **Step 3: Implement.** One goroutine per run; ids are 32 random bytes in base64url. A repeat is recognised by equal step, action and `sealed` bytes. An error that is not a `Failure` becomes `bridge_error`, and only its Go type is logged. Decrypted state and answers are dropped when the run ends.
- [ ] **Step 4:** Run `go test -race ./core/...`. Expected: PASS. Commit `feat(core): Run providers with steps, saves and expiry`.

### Task 6: Server and network guard

**Files:** Create: `core/server/server.go`, `core/netguard/netguard.go`, `core/bootstrap/bootstrap.go` (apart from `core`, which `core/runs` imports), tests beside each

**Interfaces:**
- Consumes: Tasks 3-5.
- Produces:

```go
package server
func Handler(set *keys.Set, m *runs.Manager, info func() protocol.Info, log *slog.Logger) http.Handler
package netguard
func Client(hosts, origins []string) *http.Client // hosts: exact names, or "*.bank.example" for its subdomains
// origins: http, an IP address, a custom port and a private address are allowed, for exactly that origin
package bootstrap
func Main(regs ...core.Registration) // reads KEYS_DIR (default /keys) and PORT (default 8443); serves until SIGTERM
```

- [ ] **Step 1: Write the failing server tests:** `TestRequiresBearer` (missing, wrong and lowercase-scheme headers; the answer is the same 401 for each), `TestRequiresVersion`, `TestTLS13Only` (a real listener with bootstrap's own TLS configuration), `TestManagerErrorsMapToStatus`, `TestBodyLimit`, `TestUnknownRouteIs404WithAnErrorBody`, `TestLogsCarryNoSecrets` (a full sign-in at debug level: the log contains none of the secret, the password, the code, the sealed text, the step text or the run id), `TestServerTimeoutsOutliveTheLongestWait` (a 20-second continue is answered, not cut).
- [ ] **Step 2: Write the failing guard tests** (an unexported constructor takes the resolver, dialer and trusted roots, so they can use local servers; the address rule itself is tested on the exported `Client`): a host off the list, `http:`, an IP literal, a listed name resolving to anything but a globally routable unicast address (IPv4-mapped IPv6 is unwrapped first; cases: `127.0.0.1`, `0.0.0.0`, `::`, `10.0.0.1`, `169.254.169.254`, `100.64.0.1`, `224.0.0.1`, `255.255.255.255`, `192.0.2.1`, `::ffff:127.0.0.1`, `fd00::1`, `fe80::1`, `64:ff9b::7f00:1`, `2002:7f00:1::`), a redirect to a host off the list, and `HTTPS_PROXY` in the environment (ignored). The address is checked in `net.Dialer.Control`, after DNS, so a second lookup cannot change it. `TestOperatorOrigin`: `http://localhost:8192` listed as an origin is reached, while another port, another scheme, a redirect away from it, and the same address as a mere host are refused. `TestNoSilentRetry`: a server that reads a request and drops the connection sees it once; the client sets `DisableKeepAlives`, because Go repeats some requests on a reused connection.
- [ ] **Step 3:** Run `go test ./core/...`. Expected: FAIL. Implement both and `bootstrap.Main`. After it starts listening, `Main` logs one JSON line with `"msg":"bridge ready"` and the port. When `PLAIN_HTTP=1`, `Main` listens on `127.0.0.1` only.
- [ ] **Step 4:** Run `go test -race ./core/...`. Expected: PASS. Commit `feat(core): Serve the protocol over pinned TLS and guard outgoing requests`.

### Task 7: The example bridge

**Files:**
- Create: `providers/fakebank/{provider.go,bank.go,logo.png}`, `providers/fakebank/provider_test.go`
- Create: `bridges/example/{main.go,Dockerfile,compose.example.yml,compose.check.yml,README.md}`

**Interfaces:**
- Consumes: `core.Registration`, `bootstrap.Main`. `fakebank.New(now func() time.Time) *Bank` counts the codes it sent (`CodesSent() int`).
- Produces: services used by the checker, with these sign-in values (documented in the README); `fake-redirect` uses `core/callback` and has a test for a refused address:

| Service id | Shows | Values |
|---|---|---|
| `fake-sms` | password, then a code with resend; a wrong code comes back with `error` | `demo` / `pä ss"wörd`, code `004217` |
| `fake-approval` | a waiting step that ends by itself after 3 seconds | none |
| `fake-captcha` | an image with a field, then a choice of customer | `7K2M`, `personal` |
| `fake-redirect` | a URL step returning a callback address with `state` | `code=demo` |
| `fake-token` | a link with instructions and one field | `demo-token` |
| `fake-manual` | `background: false`: every sync needs a code | `demo`, code `004217` |
| `fake-trouble` | token rotation on each fetch, one `partial` and one `failed` account, holds, a 20-second fetch, a code needed in the middle of a sync | `demo`, code `004217` |

- [ ] **Step 1: Write the failing tests:** one sign-in per service through `runs.Manager`; `TestPasswordArrivesUnchanged` (Review Focus 4); `TestRangeEdges`: for Europe/Kyiv local midnights across the March 2026 clock change, two adjoining ranges return every row exactly once, and a row at `to` belongs to the second (Review Focus 5); `TestIDsAreStableAcrossFetches` (also with the clock moved past midnight); `TestSidebarSyncSendsNoCode` (`fake-trouble` and `fake-manual` with `interactive: false` end in `needs_user` and `CodesSent()` is 0); `TestTransferLegsShareAnID`.
- [ ] **Step 2:** Run `go test ./providers/...`. Expected: FAIL. Implement; each calendar day's rows come from that date and a fixed seed, so a row never changes; no network.
- [ ] **Step 3: Container.** Build stage (`CGO_ENABLED=0`, `-tags timetzdata`, target architecture from `TARGETARCH`) plus `gcr.io/distroless/static:nonroot`. The build context is the repository root (`context: ../..`, `dockerfile: bridges/example/Dockerfile`). The Compose example uses `user: "${BRIDGE_UID:?set to id -u}:${BRIDGE_GID:?set to id -g}"`, `read_only: true`, `cap_drop: [ALL]`, `./keys:/keys:ro` and no published port. `compose.check.yml` is a test-only override that publishes `127.0.0.1:8443`.
- [ ] **Step 4:** Run `go test ./...`, then build the image, generate keys and start it with both Compose files, once as the owner of the keys (expected: it stays up and `openssl s_client -tls1_3` connects) and once with another uid (expected: it exits and names the folder and the fix). Commit `feat(example): Add a fake bank bridge covering every step kind`.

### Task 8: The checker

**Files:** Create: `internal/testbridge/testbridge.go` (starts the example on a real listener for tests; it may import `core/runs` and `core/server`), `checker/{main.go,rules.go,client.go}`, `checker/{Dockerfile,answers.example.json,mutants_test.go,README.md}`, `.github/workflows/checks.yml`; modify `.github/workflows/ci.yml` (calls `checks.yml`), `bridges/example/compose.check.yml` (the checker service)

**Interfaces:**
- Consumes: the wire protocol, `core/protocol` types, `testdata/vectors.json`. Its non-test code never imports `core/runs` or `core/server`.
- Produces: `go run ./checker --url https://host:8443 --access-string-file <file> [--second-access-string-file <file>] [--answers answers.json] [--log-file <file>]`. It prints `PASS|FAIL|SKIP <rule id> <text>` per rule and exits 1 on any FAIL. Rules whose option is missing, or that depend on a failed rule, are SKIP. The README lists the spec rules it cannot see from outside (an answer processed twice, a write to disk, a log it was not given); `core/runs` tests cover those for bridges built on `core`. It never prints a secret.

- [ ] **Step 1: Write the failing mutant tests.** Each starts the example on a real TLS listener, breaks one thing (in the listener or in a wrapping handler) and expects the named rule to FAIL, with nothing else failing except dependent rules that SKIP: another TLS key; TLS 1.2 accepted; plain http answered off loopback (a plaintext listener on the host's own address; the checker's probe carries no secret and is SKIP for a loopback address); no bearer check; a wrong secret accepted; another client's run readable; a redirect; an oversized answer; a sealed copy accepted under another connection id; one accepted for another user; account ids that differ only by case; a different second answer accepted; a save released by a `seen` above the run's version (it must be a 400, and the next continue must repeat the same connection; the example shows a new step at once after a real one); a continue that ignores `wait`; a connection left out although `seen` is older; a completed connect without accounts; a step shown to a non-interactive run; a row at `to` returned; an id that changes between fetches; an unknown state name; a secret in an error answer; the password echoed in a step; a secret in the log file. `TestExampleIsClean` expects no FAIL and no SKIP (on loopback, one: the plain http probe). `TestRenewedCertificateSameKey` expects PASS.
- [ ] **Step 2:** Run `go test ./checker/`. Expected: FAIL.
- [ ] **Step 3: Implement.** The client sets `InsecureSkipVerify` (the certificate is self-signed) together with `VerifyConnection`, which compares the key's fingerprint and also runs on a resumed session; both sit in one function that cannot return a client without the pin. The client never follows redirects.
- [ ] **Step 4:** Run `go test ./checker/`. Expected: PASS.
- [ ] **Step 5: CI** builds the example image, starts it with Compose and runs the checker as a second container on the same network, so the plain http probe is real, with every option. Log capture (`docker compose logs -f`) starts first; the checker waits for the `bridge ready` line in the file, reads what was added after its last request, and fails if the file is missing or stays empty. These jobs are a reusable workflow (`checks.yml`, `workflow_call`); DCO stays in the pull request workflow, with full history, over base..head. Expected: no FAIL, no SKIP. Commit `feat(checker): Check a running bridge against the protocol`.

### Task 9: Docs and the image

**Files:** Create: `docs/writing-a-provider.md`, `.github/workflows/publish.yml`; modify `README.md`, `CONTRIBUTING.md`

- [ ] **Step 1:** `docs/writing-a-provider.md`: the `Provider` and `Session` rules with one complete minimal provider that a test compiles (`docs/example_test.go`), stable ids, when to call `Save`, what never to log. `CONTRIBUTING.md`: DCO, tests against recorded and anonymised bank answers, review as trusted code, merged does not mean enabled.
- [ ] **Step 2:** `publish.yml`: a tag `example/vX.Y.Z` calls `checks.yml`, then pushes `ghcr.io/econumo/bridge-example:vX.Y.Z`, and `:latest` when it is the highest version, for amd64 and arm64. Permissions: `contents: read`, `packages: write`, for that job only.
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

## Left for build-order step 2 (Econumo's side)

- The browser and server duties listed under "Duties of Econumo" above.
- The service worker (`web/sw/sw.js`) must not answer `/import/bridge-callback` from its cached shell: that would drop the page's `no-referrer` and `no-store` headers. Add the path to its bypass list, with a test.
- Econumo holds a continue request open for up to 20 seconds: its server's write timeout must be longer on that route, held requests are limited per user, and the request to the bridge ends when the browser goes away.

## Done when

- Task 0's findings are in the design, and none of them is open.
- The spec is merged with no open security finding, its vectors pass in Go and in JavaScript, and no row of its compatibility tables is without an answer.
- The published example image passes the checker with no FAIL and no SKIP, and every mutant is caught.
- The skill leads both test agents to the right protocol.
- Econumo's side and the SimpleFIN and ZenMoney bridges can be planned from the spec alone.

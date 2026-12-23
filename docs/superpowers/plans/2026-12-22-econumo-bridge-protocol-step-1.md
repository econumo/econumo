# Econumo bridge protocol, steps 0 and 1: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Prove the protocol on real connectors, write the guide for bridge authors, and publish a monorepo with two one-file examples, a helper library, a fake bank and a checker.

**Architecture:** The guide in `econumo/econumo` is the contract. The one-file examples use nothing but the guide. `core/` is a convenience for bridges in the monorepo. The checker tests a running bridge over the wire only. No Econumo server or web code changes, only tests of the encryption vectors.

**Tech Stack:** Go 1.27 (standard library only), `crypto/hpke` for the optional encrypted answers, Python 3 with `cryptography` for one example, Docker (distroless static).

**Spec:** `docs/superpowers/specs/2026-12-20-econumo-bridge-protocol-design.md` ("the design").

## Global Constraints

- Task 0 comes first and publishes nothing. Then three repositories, one PR each: `econumo/econumo` (Tasks 1-2), `econumo/econumo-bridges` (Tasks 3-7, new, public, AGPL-3), `econumo/skills` (Task 8, MIT).
- **Gate:** Tasks 3-8 start only after the security review of the guide (Task 2) has no open finding.
- **Simplicity check:** each token example is one file of at most 150 lines, comments included. If a rule makes one longer, the rule is questioned first.
- The guide stays a draft until the SimpleFIN and ZenMoney bridges sync into Econumo. A change goes to the guide, examples, `core`, checker and skill together.
- A bridge logs no request, answer, header, session id or connector error text.
- Nothing that could make a bank send a code is repeated automatically.
- Econumo stays MIT: nothing is copied into it from `econumo-bridges`.
- Every commit in `econumo-bridges` carries `Signed-off-by`; Dependabot is the one exception.
- No released Econumo speaks this protocol yet: guide, README and skill say so. Today's bridges, their docs and `econumo/bridge-example` stay as they are.
- Not in this plan, each with its own plan in the same piece of work: Econumo's side, the SimpleFIN bridge, the ZenMoney bridge.

## Review Focus

1. The user double-clicks Submit, or the browser repeats the request: the bank gets one code. Tests in Tasks 4 and 6.
2. The answer gets lost on the way, the first one included: asking again returns the same question or result. Tests in Tasks 4 and 6.
3. A sidebar sync of a bank that needs a code: nothing is sent, the answer is `needs_user`. Tests in Tasks 5 and 6.
4. A code with leading zeros, a password with spaces, quotes or non-Latin letters: it arrives unchanged. Tests in Tasks 5 and 6.
5. One user's connection or session sent under another `connection_id`: refused. Tests in Tasks 3, 4 and 6.

---

### Task 0: Try real connectors (throwaway)

**Goal:** find what would change the protocol while changing it costs an edit. A spike: no tests, no review, nothing published, all code in a scratch folder and deleted at the end. Modify only the design.

The connectors come from one ZenPlugins commit, are built with its own `yarn build <id>` and run in goja unchanged. No real bank or account: a local fake server answers, from each connector's own `__tests__` where they have answers and from reading its code where they do not.

| Connector | Stands for | Must show |
|---|---|---|
| `trading212` | API key | the bundle runs; accounts and rows convert to today's format |
| `ukrsibbank` | password and a typed code | the script stays paused in `readLine` for 5 minutes between two requests, then goes on; how often it saves in one sync; every movement on the user's own account has an id |
| `postal-savings-rs` | silent approval | the bridge can tell from its requests when the wait begins and ends |
| `yandex-money` | OAuth | app details replace placeholders in the built bundle; the bridge adds `state` and removes it again; the code reaches the connector |

- [x] **Step 1:** Build the four bundles. Note size, build time and what the build downloads.
- [x] **Step 2:** Write the smallest host shim, with `POST /v1/accounts` in front of it. A small script plays Econumo.
- [x] **Step 3:** Run every row of the table. Also: drop an answer and ask again; send the same answers twice; go away while a question is open; run `ukrsibbank` with `interactive: false` and no saved session, where the fake bank must count no code sent; connect with `balances_only` and sync straight after, which must not ask for a second code. Read `bidv-vn`, which wants a captcha at every login, and note what its user would see.
- [x] **Step 4:** Stop asking in the middle of an `ukrsibbank` sync, just after it saved, then sync again with the connection the device has. Note whether the user must sign in again. If an ordinary closed tab does it, the maintainer decides whether that is acceptable.
- [x] **Step 5:** Write a short section "What the connector test showed" into the design and correct both documents. A finding that breaks a decision of the maintainer goes to the maintainer before Task 1.
- [x] **Step 6:** Delete the scratch folder. Commit `docs(bridges): Record what real connectors need from the protocol`.

---

## PR 1: `econumo/econumo`, branch `feature/econumo-bridge-guide`

### Task 1: The guide for bridge authors

**Files:**
- Create: `docs/econumo-bridges.md`, `docs/econumo-bridges-vectors.json`, `internal/test/bridgevectors/vectors_test.go`, `web/src/test/bridge-vectors.test.ts`
- Modify: `docs/import-bridges.md` (one paragraph: a protocol for many users and second steps is coming; today's stays until v2), `docs/internals/imports.md`, `CLAUDE.md` ("Bridge protocol" rule and the "Where the detail lives" table)

- [ ] **Step 1: Write the guide** in this order: what a bridge is; the token example, whole, with a sentence per part; the two requests; questions; sessions ("you need this only if the bank waits for a code"); the connection; encrypted answers (optional, after everything a first bridge needs); rules (each with a short id such as `Q3`, used by the checker); running a bridge safely (the design's five points, for an operator); moving one of today's bridges over. Every message has one full JSON example on made-up data.
- [ ] **Step 2: Test vectors for encrypted answers.** `docs/econumo-bridges-vectors.json`, with made-up keys labelled test-only: a code with leading zeros, a password with quotes and Cyrillic, a callback address, texts of 255, 256 and 257 bytes, and the key pair derived from one `BRIDGE_KEY` entry. `internal/test/bridgevectors/` (Go, `crypto/hpke`) and `web/src/test/bridge-vectors.test.ts` (`@hpke/core`, a new devDependency until Econumo's side uses it) each open what the other made. Add the file to the paths of both CI workflows.
- [ ] **Step 3: Check it on paper** against what `internal/imports/simplefin/client.go` reads and sends, and against the design's connector types. Anything without a place changes the design first.
- [ ] **Step 4: Test it on a fresh agent** that gets only the guide: "write a bridge in a language of your choice for a bank with an API token", then "for a bank with a password and an SMS code". Note every question it had and every rule it broke, and fix the guide.
- [ ] **Step 5:** Commit `docs(bridges): Add the guide for bridges with second steps and many users`.

### Task 2: Security review of the guide (gate)

- [ ] **Step 1:** Run the `agent-review` skill with `--security` on the PR. Ask each reviewer to attack: the connection's encryption and what it is bound to, sessions used by another user, repeated answers, `interactive: false`, the callback page and `state`, what a stolen Econumo database gives, and leaks through errors and logs. Include the encrypted answers: what they are bound to, a changed key, and any way to make Econumo or a bridge fall back to readable ones. Tell them what is accepted: without a key Econumo's server sees answers readable, and with one whoever delivers the page can still catch them.
- [ ] **Step 2:** Fix each finding or decline it in writing with a reason. A declined P0 or P1 stays open until the maintainer decides. A fix that makes the token example longer than 150 lines goes to the maintainer.
- [ ] **Step 3:** Wait for green CI and merge.

---

## PR 2: `econumo/econumo-bridges`, branch `feature/examples-and-core`

### Task 3: Repository and the token examples

**Files:**
- Create on `main` as the first commit: `LICENSE` (AGPL-3.0), `README.md`
- Create: `go.mod`, `.gitignore`, `CONTRIBUTING.md`, `.github/{workflows/ci.yml,dependabot.yml,CODEOWNERS}`, `scripts/check-dco.sh`
- Create: `examples/token-go/{main.go,main_test.go}`, `examples/token-python/{bridge.py,test_bridge.py,requirements.txt}`

**Interfaces:**
- Both read `BRIDGE_SECRET`, `BRIDGE_KEY` and `PORT` (default 8192) and offer one service, `token-bank`. With no connection they ask for the token (`demo-token`), ignoring the session; then they return two accounts with fixed rows and the encrypted token.
- Connection format, used by every example and by `core`, opaque to Econumo: `v1.` + base64url(12-byte nonce + AES-256-GCM ciphertext). Key: SHA-256 of one `BRIDGE_KEY` entry. Additional data: `service + "\n" + connection_id`.

- [ ] **Step 1: Write the failing tests**, the same list for both: no or wrong secret gives 401; the first request asks for the token; the right token gives accounts and a connection; a wrong one asks again with a new id and `wrong_answer`; the connection works in the next request; one changed byte, another `connection_id` or another service gives `sign_in_again`; `interactive: false` without a connection gives `needs_user`; a row at `end_date` is left out; two keys in `BRIDGE_KEY` open an old connection and encrypt with the first; the log holds no token.
- [ ] **Step 2:** Run `go test ./...` and `python -m pytest examples/token-python`. Expected: FAIL. Implement both. Expected: PASS.
- [ ] **Step 3: CI:** `gofmt`, `go vet`, `go test -race ./...`, pytest, a check that each example has at most 150 lines, DCO on pull requests. Dependabot weekly for `github-actions`, `gomod`, `pip`, `docker`.
- [ ] **Step 4:** Commit `feat(examples): Add a one-file bridge in Go and in Python`.

### Task 4: The helper library

**Files:** Create: `core/{types.go,server.go,session.go,connection.go,answers.go,client.go}`, tests beside each

**Interfaces:**

```go
package core

type Service struct { // Hosts stays private to the bridge; empty means no network
    ID, Name, Logo      string
    Aliases, Countries  []string
    Banks               []string // set for an intermediary, or:
    SearchBanks         func(ctx context.Context, query string) ([]Bank, error)
    BanksURL, SignupURL string
    Background     bool
    MaxDays        int
    Hosts          []string // exact names, or "*.bank.example"
    Run            func(ctx context.Context, c *Call) (Result, error)
}
type Result struct {
    Accounts []Account
    Errors   []string // what could not be read; Econumo then keeps holds it does not see
}
type Call struct { // Request holds the dates, BalancesOnly, Interactive, Language, Timezone, CallbackURL
    Request Request
    State   []byte // the opened connection, nil the first time
}
func (c *Call) Save(state []byte)                                              // answers at once with it if it replaces one
func (c *Call) Ask(ctx context.Context, q Question) (map[string]string, error) // ErrNeedsUser when not interactive
func (c *Call) Waiting(text string)                                            // shown while Run goes on
func (c *Call) HTTP() *http.Client                                             // only the service's hosts

type TryLater struct{ RetryAfter time.Duration } // an error
var ErrSignInAgain, ErrNeedsUser, ErrUnsupported error // any other error is try_later; only its Go type is logged

func Serve(services ...Service) // reads BRIDGE_SECRET, BRIDGE_KEY, PORT; until SIGTERM
```

- [ ] **Step 1: Write the failing tests**, with `testing/synctest` for time:
  - `TestAskPausesAndGoesOn`, `TestFirstRequestTwiceIsOneSession` (at the same moment, and after a lost answer), `TestAnswerReachesRunOnce` (the same answers twice, and at the same moment), `TestWrongCodeGetsANewID`
  - `TestAskingAgainRepeatsTheQuestion`, `TestAskingAgainRepeatsTheResultForFiveMinutes`
  - `TestSlowRunAnswersWithinThirtySeconds` with a question that has no fields, and the result comes later
  - `TestSessionOfAnotherConnectionIsRefused`, `TestAskForAnUnknownSessionStartsNothing`, `TestSessionEndsAfterTenMinutes`, `TestCancel`: `Run`'s context ends and no goroutine is left
  - `TestReplacedConnectionIsAnsweredAtOnce`, `TestRepeatedResultKeepsFetchedAt`
  - `TestSaveIsInTheNextAnswer`, also when that is a question or an error; `TestErrorsComeWithAccounts`; `TestRetryAfter`
  - `TestLinkThatReturnsNeedsState`, `TestStateIsAcceptedOnce`
  - `TestNotInteractiveAsksNothing`: `Ask` returns `ErrNeedsUser` and no question is seen, while `Waiting` still works. A provider must check `Interactive` before the bank request that sends a code; `Ask` alone comes too late, and the docs say so
  - `TestLimits`: request 2 MiB, answer 16 MiB, connection 1 MiB, 8 fields, 200 sessions
  - `TestAnswerVectors` (copied from `econumo/econumo`), `TestReadableAnswersAreRefused`, `TestSealedAnswerFitsOnlyItsQuestion` (service, connection, session and question changed in turn), `TestUnopenableAnswerAsksAgain`, `TestAnswerKeyIsStableAcrossRestarts`, `TestAnswerKeyRotation` (a new first entry publishes a new key; an answer to the old one still opens). `core` always publishes a key; a provider never sees any of this
  - `TestBankSearch`: limits on the query, 50 banks and 5 seconds; a failure is an empty list; the query is not logged
  - `TestPanicIsTryLater`, `TestLogsHoldNoSecrets` (a full sign-in at debug level: no secret, password, code, connection, session id or question text)
  - `TestClientReachesOnlyListedHosts`: another host, `http:`, an IP address, a redirect elsewhere, a listed name that resolves to a private address (checked when connecting) and `HTTPS_PROXY` (ignored); `TestClientDoesNotRepeatARequest`: a server that reads and hangs up sees it once
- [ ] **Step 2:** Run `go test ./core/...`. Expected: FAIL. Implement: one goroutine per session, keyed by service, `connection_id` and the browser's session id. Run `go test -race ./core/...`. Expected: PASS.
- [ ] **Step 3:** Commit `feat(core): Add sessions, connections and a guarded client for bridges`.

### Task 5: The fake bank

**Files:** Create: `providers/fakebank/{fakebank.go,fakebank_test.go}`, `bridges/example/{main.go,Dockerfile,compose.example.yml,README.md}`

| Service id | Shows | Values |
|---|---|---|
| `fake-sms` | password, then a code with "send again"; a wrong code | `demo` / `pä ss"wörd`, code `004217` |
| `fake-approval` | a message with OK, then a wait of 3 seconds | none |
| `fake-captcha` | an image with a field, then a choice | `7K2M`, `personal` |
| `fake-oauth` | a link that returns, with `state` checked | `code=demo` |
| `fake-hub` | an intermediary: `banks` with 5,000 made-up names, and a second service `fake-search` with `bank_search`; `banks_url`, `signup_url`; one question for a token | `demo-token` |
| `fake-trouble` | a new token on each sync, `errors`, pending rows, a 40-second sync, a code in the middle | `demo`, code `004217` |

- [ ] **Step 1: Write the failing tests:** one sign-in per service; `TestPasswordArrivesUnchanged`; `TestRangeEdges` (Europe/Kyiv midnights across the March 2026 clock change: two adjoining ranges return every row once); `TestIDsAreStable`; `TestSidebarSyncSendsNoCode` (the bank counts the codes it sent: 0).
- [ ] **Step 2:** Run `go test ./providers/...`. Expected: FAIL. Implement; rows come from the date and a fixed seed. Expected: PASS.
- [ ] **Step 3: Container:** distroless static, `nonroot`. The Compose example is the design's locked-down bridge: `read_only: true`, `cap_drop: [ALL]`, no published port, an `env_file`, core dumps off (`ulimits: core: 0`) and no swap (`memswap_limit` equal to `mem_limit`).
- [ ] **Step 4:** Commit `feat(example): Add a fake bank with every kind of question`.

### Task 6: The checker

**Files:** Create: `checker/{main.go,rules.go,mutants_test.go,Dockerfile,README.md}`; modify `.github/workflows/ci.yml`

**Interfaces:** `BRIDGE_SECRET=... go run ./checker --url http://host:8192 [--answers answers.json] [--log-file <file>]`. It prints `PASS|FAIL|SKIP <rule id> <text>` and exits 1 on a FAIL; a rule it has no answers or log for is SKIP. It uses the wire only, never prints a secret, and its README lists the rules it cannot see.

- [ ] **Step 1: Write the failing mutant tests.** Each runs the fake bank with one thing broken and expects the named rule to fail: no secret check; a connection accepted under another `connection_id`; a readable connection (the token or password found in it, also base64-decoded); another connection's session accepted; the same answers used twice; the first request sent twice sending two codes; a question with something to answer for a non-interactive request; a row outside the dates; an id that changes; account ids that differ only by case; a redirect; an answer after 30 seconds; a password echoed in a question; readable answers accepted by a bridge with a key; an encrypted answer accepted for another question; a secret in the log; a service id that is not unique; an `http:` address in `link`, `banks_url` or `signup_url`; a returning link without `state`. `TestFakeBankIsClean` and `TestTokenExamplesAreClean` (both languages) expect no FAIL.
- [ ] **Step 2:** Run `go test ./checker/`. Expected: FAIL. Implement. Expected: PASS.
- [ ] **Step 3: CI** builds the example image, starts it with Compose, runs the checker as a second container on the same network with every option, and runs it against both token examples.
- [ ] **Step 4:** Commit `feat(checker): Check a running bridge against the guide`.

### Task 7: Docs and the image

**Files:** Create: `docs/writing-a-provider.md`, `.github/workflows/publish.yml`; modify `README.md`, `CONTRIBUTING.md`

- [ ] **Step 1:** The README sends a new author to the token example first and to `core` second. `writing-a-provider.md`: one complete provider with `Ask` and `Save` that a test compiles. `CONTRIBUTING.md`: DCO, anonymised recorded answers, review as trusted code, merged does not mean enabled.
- [ ] **Step 2:** `publish.yml`: a tag `example/vX.Y.Z` runs the checks, then pushes `ghcr.io/econumo/bridge-example:vX.Y.Z` and `:latest` for amd64 and arm64, with `packages: write` for that job only.
- [ ] **Step 3:** Run the `agent-review` skill with `--security`, fix the findings, wait for green CI. Commit `docs: Explain how to write a provider`.
- [ ] **Step 4 (after the merge):** tag `example/v0.1.0` and run the checker against the published image.

---

## PR 3: `econumo/skills`, branch `feature/econumo-bridges`

### Task 8: The bridge skill

**Files:** Modify: `skills/build-econumo-bridge/SKILL.md`; create: `skills/build-econumo-bridge/references/econumo-bridges.md`

- [ ] **Step 1:** `SKILL.md` gets a first choice: **today's protocol** (one person, no second step; works with every current Econumo; the default) or **the new one** (an SMS code or many users; no released Econumo supports it yet). The reference holds the rules in short with the guide's ids, the token example and how to run the checker; the guide wins on any difference.
- [ ] **Step 2:** Two fresh agents get only the skill: a bank with an API token (expected: today's protocol) and one with a password and SMS (expected: a bridge the checker passes, and a note that no release can use it yet). Fix what misled them.
- [ ] **Step 3:** Commit `feat(bridge): Cover bridges with second steps and many users`. Merge after PR 2.

## Left for build-order step 2 (Econumo's side)

- The bank search: names, aliases, "via" rows, an intermediary that is already connected, nothing found.
- The SimpleFIN bridge's search through SimpleFIN's public page, and a message to SimpleFIN about it before the cloud uses it.
- Tests for the login id: a connection returned with the first question, a sign-in resumed later, and a second device signing in during a sync.
- Everything under "Econumo's side" in the design, and Econumo's half of the leak check in CI.
- The service worker (`web/sw/sw.js`) must not answer `/import/bridge-callback` from its cache.
- The server's 60-second write timeout covers a bridge's 30 seconds; the request to the bridge ends when the browser goes away.
- The deployment rules for our cloud: an answer key on every bridge, core dumps and swap, the bridge's firewall. Checked on the servers with the maintainer.

## Done when

- The connector test's findings are in the design, and none is open.
- The guide is merged with no open security finding, and a fresh agent built a working bridge from it alone.
- Both token examples have at most 150 lines and pass the checker; every mutant is caught.
- The published example image passes the checker.

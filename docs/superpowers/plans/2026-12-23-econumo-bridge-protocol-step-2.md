# Econumo's Side of the Bridge Protocol: Implementation Plan (build-order step 2)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An operator adds a bridge by command; a user types the name of their bank, answers its questions in Econumo, maps the accounts and syncs.

**Architecture:** A new package `internal/imports/ebridge` speaks the protocol. One relay route passes each browser request to the bridge and returns a question, an error or imported accounts; the server keeps nothing between two requests. The browser keeps the connection in IndexedDB, encrypts the answers and walks the questions. From the fetched accounts on, everything is today's import.

**Tech Stack:** Go (stdlib `net/http`), sqlc for both engines, React 19, TanStack Query, `@hpke/core`.

**Spec:** `docs/superpowers/specs/2026-12-20-econumo-bridge-protocol-design.md` ("Econumo's side"); the wire contract is `docs/econumo-bridges.md`.

**Test partner:** the fake bank in `econumo/econumo-bridges` (`bridges/example`). It is AGPL: run it as a separate program, never import or copy its code here.

## Global Constraints

- Everything stays in the branch of the design's pull request. Nothing is merged before the maintainer has tested it.
- With no row in `import_bridges` a user sees nothing new. There is no setting for it.
- SimpleFIN and today's bridges (`simplefin`, `bridge:<id>`) keep their routes, pages and behavior.
- Never stored on the server, logged, put in an error, trace, analytics event or audit entry: `answers`, `answers_sealed`, `connection`, `session`, the texts of a question, the search text.
- Texts from a bridge are plain text. `link`, `banks_url`, `signup_url` are https or ignored. Images are PNG or JPEG data URLs, checked by content.
- Requests to a bridge: no redirect, no proxy from the environment, 35 s limit, ended when the browser goes away.
- Limits: service list 4 MiB, other answers 16 MiB, relay request 2 MiB, connection 1 MiB, logo 32 KiB, question image 512 KiB, 8 fields, text 2,000 characters, 50 errors of 300 characters, period 400 days. A question over a limit is `try_later`.
- `callback_url` comes from the configured address, never from the browser.
- 11 languages, regression plan, offline and analytics rules of `CLAUDE.md` apply to every task that touches them.

## Review Focus

1. **The tab is closed or the network drops during a sync that replaced a token.** The next try with the same session brings the new connection; no new sign-in within 5 minutes. (Task 6)
2. **Disconnect or "Sign out all devices" while a sync runs.** Nothing is imported afterwards and the deleted copy does not come back. (Tasks 4, 6)
3. **Two tabs, or a double click.** One request at a time per source; no second code. (Task 6)
4. **The bank's page comes back without an open dialog**, or with another `state`. The page warns and passes nothing on. (Task 7)
5. **The bridge is down, or lost its `answer_key`.** The user reads "try later" and is never asked for a password that would travel readable. (Tasks 2, 4)

---

### Task 1: The bridges table and the commands

**Files:**
- Create: a migration for both engines, numbered above every existing one; `internal/infra/storage/sqlc/query/{sqlite,pgsql}/import_ebridge.sql`; `internal/imports/repo/ebridge.go` and its test
- Modify: `internal/model/import_bridge.go`, `internal/cli/bridge_commands.go`, `docs/internals/cli.md`

**Interfaces — produces:**
- Table `import_bridges(id, name UNIQUE, address, secret, answer_key_seen, removed_at, created_at, updated_at)`; `import_sources` gets `connection_number INTEGER NOT NULL DEFAULT 0` and `login_id TEXT NULL`; `import_account_links` gets `pending_fetched_at` NULL.
- `model.EBridge{ID, Name, Address, Secret string; AnswerKeySeen bool}`
- `model.EBridgeProvider(bridgeID, serviceID string) string` → `ebridge:<bridge id>:<service id>`; `model.EBridgeProviderIDs(provider string) (bridgeID, serviceID string, ok bool)`
- Repository: `ListEBridges(ctx)`, `UpsertEBridge(ctx, model.EBridge)`, `RemoveEBridge(ctx, name)`, `MarkEBridgeAnswerKeySeen(ctx, id)`

- [ ] **Step 1: Write failing tests.** Repository, on both engines: adding the same name again keeps the id and replaces address, secret and `answer_key_seen`; a removed bridge is not listed; its sources stay. `EBridgeProviderIDs` refuses `ebridge:x`, `bridge:x` and a service id with a capital letter. Commands: `bridge:add` with a secret under 32 characters, an address that is not http(s) or carries a user, path or query, an invalid `answer_key`, or a 401 saves nothing and exits 1; the secret is read from standard input and never printed.
- [ ] **Step 2:** Run `go test ./internal/imports/repo ./internal/cli ./internal/model`. Expected: FAIL.
- [ ] **Step 3: Implement.** `bridge:add <name> <address>` calls `ebridge.Client.Services` (Task 2; write that method first), prints the services and whether answers are encrypted, then saves. `bridge:remove <name>` sets `removed_at`. `bridge:list` shows both kinds with a `protocol` column. `bridge:rename` and `bridge:delete` keep serving today's bridges and say so when given a new one.
- [ ] **Step 4:** Tests pass on both engines (PostgreSQL in CI). Commit `feat(imports): Add bridges by command`.

### Task 2: The protocol client

**Files:** Create `internal/imports/ebridge/{client.go,wire.go,directory.go}` with tests.

**Interfaces — produces:**
- `New(http *http.Client) *Client`; `nil` builds the transport described in the constraints
- `(*Client) Services(ctx, model.EBridge) (ServiceList, error)`; `ServiceList{AnswerKey string; Services []model.EBridgeService}`
- `(*Client) SearchBanks(ctx, model.EBridge, serviceID, query string) []model.EBridgeBank`; any failure is an empty list
- `(*Client) Call(ctx, model.EBridge, Request) (Answer, error)`; `Answer` holds exactly one of `Accounts *imports.FetchResult`, `Ask *model.EBridgeQuestion`, `Error string`, and always `Connection string`, `RetryAfter int`, `FetchedAt time.Time`
- `(*Client) Cancel(ctx, model.EBridge, service, connectionID, session string)`
- `Directory`: `Get(ctx, provider string) (model.EBridge, model.EBridgeService, answerKey string, ok bool)`, `All(ctx)`, `Refresh(ctx, bridgeID)`. It reads the table at most once a minute and each service list every 5 minutes, one request at a time per bridge. A failed refresh keeps the last list for an hour.

- [ ] **Step 1: Write failing tests** against `httptest` servers that answer like the guide: each limit; a redirect, a 500, HTML, two kinds at once and an unknown code are `try_later`; a 401 is `ErrBridgeSecret`; an `image` with SVG content, an `http:` link, a returning link with a `state` under 22 characters are `try_later`; a bad logo or `banks_url` is dropped and the service kept; `needs` with an unknown name marks the service unusable; a service id twice drops the second; a `null` field equals a missing one; no answer text appears in any error (`strings.Contains(err.Error(), "hunter2")` is false).
- [ ] **Step 2: Write the key tests.** A bridge seen with a key and now without one, or with an invalid key: `Directory.Get` still returns the service, with `answerKey == ""` and `KeyMissing: true`; a call that would return a question returns `try_later` instead.
- [ ] **Step 3:** Run `go test ./internal/imports/ebridge`. Expected: FAIL. Implement. Transaction and account parsing is shared with `simplefin`: move `document` and the row readers to `internal/imports/sfdoc` without changing them; the existing SimpleFIN tests stay green.
- [ ] **Step 4:** Commit `feat(imports): Speak the bridge protocol`.

### Task 3: Providers found at runtime, and one import path

**Files:** Modify `internal/imports/{service.go,provider.go,ingest.go,sync.go,pending.go,pending_read.go,source.go,accountlink.go}`, `internal/server/services.go`; create `internal/server/glue_imports_ebridge.go`.

**Interfaces — produces:**
- `(*Service) SetEBridges(EBridges)`, a port with `Get`, `All`, `Refresh`, `Call`, `Cancel`, `SearchBanks` in `model` types
- `providerEnabled`, `providerName` and the parser lookup answer for `ebridge:` through that port. The registries filled at start stay unchanged and are never written later.
- `isBridgeSource` is true for both kinds; `isEBridgeSource` for the new one
- `(*Service) importFetched(ctx, src, run, *FetchResult, *pendingSync) error`: the part of `Sync` after the fetch

- [ ] **Step 1: Write failing tests.** An `ebridge:` source is listed under its service's name, hidden when the bridge is removed and back when it is added again; a queued event of it can be reprocessed; concurrent `Get` and `Refresh` under `-race` (CI).
- [ ] **Step 2:** Extract `importFetched` with no change in behavior: all existing `internal/imports` tests and goldens pass unedited. Commit `refactor(imports): Split the fetch from the import`.
- [ ] **Step 3:** Implement the lookups. Run `go test ./internal/imports/... ./internal/test/archtest`. Expected: PASS. Commit `feat(imports): Look up bridge services at runtime`.

### Task 4: The relay route

**Files:** Create `internal/imports/{ebridge.go,ebridge_test.go}`, `internal/imports/api/ebridge.go`, `internal/model/imports_ebridge_dto.go`; modify `routes.go`, `middleware.AppAccessRoutes` (not reachable by apps), `config.go` and `docs/full.env.example` (limits), `internal/shared/errs/codes.go`, goldens.

**Interfaces — produces:**
- `POST /api/v1/import/start-bridge-connection {provider}` → `{sourceId, connectionId, answerKey}`. Creates the source if there is none. A source with `login_id` NULL is not connected and stays out of `get-source-list`.
- `POST /api/v1/import/call-bridge {sourceId, connectionId, loginId, session, connection, balancesOnly, startDate, endDate, interactive, ask, answers, answersSealed}` → `{kind: "ask"|"accounts"|"error", ask, error, retryAfter, connection, answerKey, accounts, run, pendingCount}`
- `POST /api/v1/import/cancel-bridge-session {sourceId, connectionId, session}`
- `POST /api/v1/import/sign-out-bridge {sourceId}`: raises `connection_number`, clears `login_id` and the holds, keeps mappings and history
- Limits per user: `ECONUMO_RATE_LIMIT_BRIDGE_START` (30 sessions an hour), `ECONUMO_RATE_LIMIT_BRIDGE_ANSWER` (60 answers an hour), at most 3 requests held open at once

- [ ] **Step 1: Write failing tests** with a fake `EBridges`:
  - a foreign source, an outdated `connectionId`, a removed service and a period over 400 days never reach the bridge;
  - `callback_url`, `language` and `timezone` come from the server and the user, whatever the browser sends;
  - readable `answers` for a bridge with a key are refused before they leave Econumo;
  - `balancesOnly` accounts set `login_id`, and clear the holds only when it changed;
  - accounts with dates import through `importFetched` and create one finished run; a final `try_later` creates a failed run with its code; a question creates none;
  - `connection_number` raised between the call and the commit: nothing is imported, no `connection` in the answer;
  - holds with an older `fetched_at` than the applied ones, or from another `loginId`, are not written; booked rows are;
  - a body of 1.5 MiB passes, one over 2 MiB gets 413 or 400;
  - `needs_user` marks the source "Sign-in needed" (last run code `import.bridge_needs_user`), which the next successful sync clears.
- [ ] **Step 2: Write the leak test.** Connect and sync with the password `leak-marker-pw`, code `leak-marker-code`, connection `leak-marker-conn` and one failing call, at debug level. None of them is in the log, in any table (dump every text column) or in the audit log.
- [ ] **Step 3:** Run `go test ./internal/imports/...`. Expected: FAIL. Implement; run `make swagger`; regenerate goldens and read the diff. Expected: PASS.
- [ ] **Step 4:** Commit `feat(imports): Relay a bank sign-in to a bridge`.

### Task 5: The bank search

**Files:** Create `internal/imports/banksearch.go` with a test; modify `routes.go`, goldens.

**Interfaces — produces:** `GET /api/v1/import/search-bank-list?query=&remote=0|1` → `{items: [{provider, name, via, logo, needsNewerVersion, connectedSourceId, signupUrl}], links: [{name, url}]}`

- [ ] **Step 1: Write failing tests:** `lake` finds "Lakeside Bank" (direct) before "Lakeside Credit Union" via "Fake Hub"; an alias in Cyrillic; a bank reachable both ways appears twice; an empty query returns the direct services and intermediaries only, at most 50 items ever; services for the user's countries are not hidden, only sorted first; `remote=1` asks only services with `bank_search`, only from 3 characters, all at once within 5 seconds, and one that fails does not hide the others; `links` has every `banks_url`, also when nothing was found.
- [ ] **Step 2:** Implement with the fuzzy ranking of the app ported to Go in the smallest form the tests need (prefix of a word, then substring, then subsequence). 20,000 names answer in under 50 ms (benchmark). Commit `feat(imports): Search banks across bridges`.

### Task 6: The connection in the browser

**Files:** Create `web/src/features/imports/bridge/{connectionStore.ts,answers.ts,runSession.ts}` with tests; modify `web/src/lib/db.ts`, `web/src/api/imports.ts`, `web/src/api/dto/imports.ts`, sign-out cleanup, `sidebarSync.ts`. Move `@hpke/core` from dev to normal dependencies.

**Interfaces — produces:**
- `connectionStore`: `get(sourceId)`, `put(sourceId, {connectionId, loginId, connection, session?})`, `remove(sourceId)`, `clear()`. `put` writes only if the stored `connectionId` and `loginId` are the ones the request began with, in one IndexedDB transaction.
- `sealAnswers(key, {service, connectionId, session, ask}, answers): Promise<string>`, the function the vectors test already covers, moved here
- `runSession(options, {onAsk, signal}): Promise<BridgeResult>`: the loop from the first request to accounts or an error. `onAsk` returns the answers. It holds the Web Lock `bridge:<sourceId>`.

- [ ] **Step 1: Write failing tests:** a `connection` in any answer is stored before the next request; a waiting question is asked again after 2 s if the bridge answered at once, and shows nothing twice; an interrupted session is joined with the same `session` when the user presses the button again within 5 minutes, otherwise a new one starts; two calls for one source run one after the other; `remove` during a request: its late answer stores nothing; `sign_in_again` deletes the copy and keeps the source; closing sends `cancel` only after the request in flight has ended; sign-out clears the store; a user change never reads another user's copies; readable answers are never sent when `answerKey` was given.
- [ ] **Step 2:** Implement. Run the vitest files, `tsc` and oxlint. Expected: PASS.
- [ ] **Step 3:** Sidebar sync includes services with `background: true` that have a copy on this device, with `interactive: false`; `needs_user` marks the row and puts one item in the Inbox. Commit `feat(imports): Keep bank connections in the browser`.

### Task 7: What the user sees

**Files:** Create `web/src/features/imports/bridge/{BankSearch.tsx,BridgeDialog.tsx,BridgeQuestion.tsx,BridgeSourcePage.tsx,BridgeCallbackPage.tsx}` with tests; modify `routes.tsx`, `router-pages.ts`, `ImportCards.tsx`, `ConnectStep.tsx`, `web/sw/sw.js`, `internal/web/spa` (headers), `locales/*.json`, `metrics.ts`, `docs/regression-test-plan.md`.

- [ ] **Step 1: Mock-ups first.** Screenshots of the search with "via" rows, a question with fields, a code with "Send again", a captcha, the waiting text and the callback page, on phone and desktop, shown to the maintainer.
- [ ] **Step 2: Write failing tests:**
  - `BridgeQuestion` for every kind; values are passed exactly as typed (`004217`, `pä ss"wörd`); password managers can fill login and password; a `<b>` in a text is shown as characters; `wrong_answer` and `code_expired` are worded by Econumo; fields are emptied after sending and never reach the query cache or `localStorage`;
  - the link button names the site's host and opens with `noopener`; the dialog takes only an address with the same `state`, from the page or pasted;
  - choosing a "via" row says "You need a … account" with the sign-up link; an intermediary that is already connected opens its page instead;
  - the page of a source: Sync, history, holds, Disconnect, "Sign out all devices"; without a copy "Sign in on this device"; Connect and Sync are disabled offline.
- [ ] **Step 3: The callback page** `/import/bridge-callback`: `Referrer-Policy: no-referrer`, `Cache-Control: no-store`, never answered from the service worker, no analytics. It removes the query from the address bar first, then offers the address over `BroadcastChannel('bridge-callback')`. Without an answer within 2 s it says: "Paste this only into your own Econumo. Never send it to anybody. If you did not start this, close the page." Tests for the headers (Go) and both outcomes (web).
- [ ] **Step 4:** Implement; 11 catalogues; events `appBridgeConnected`, `appBridgeSynced`, `appBridgeSignedOut` without bank names; regression items. Commit `feat(imports): Connect a bank through a bridge`.

### Task 8: End to end, documents, and a place to test it

**Files:** Create `web/e2e/bridge.spec.ts` (where the existing specs live), a CI step; modify `docs/internals/{imports,configuration,cli,frontend}.md`, `docs/import-bridges.md`, the `docs/econumo-bridges.md` note that says "draft, not built".

- [ ] **Step 1:** CI builds `bridges/example` from a pinned commit of `econumo/econumo-bridges`, starts it beside Econumo and connects each fake service in a browser: password and code, approval, captcha, the bank's page with a pasted address, the hub found by a bank's name, trouble. Then one sync, one sidebar sync, "Sign out all devices", and the search for the markers in Econumo's log and database and in the bridge's log.
- [ ] **Step 2:** `agent-review --security` on the branch; fix the findings; CI green.
- [ ] **Step 3:** Start a test instance with the fake bank for the maintainer, with a short list of what to try and which answers to type. Remove it afterwards.

## Not in this plan

The SimpleFIN and ZenMoney bridges (steps 3 and 4), the skill, the firewall and settings of the cloud, and v2.

## Done when

- Every fake service connects and syncs in a browser, on both database engines, and the leak search finds nothing.
- With no bridge added, the goldens of the existing import routes are unchanged.
- The maintainer has tried it on the test instance.

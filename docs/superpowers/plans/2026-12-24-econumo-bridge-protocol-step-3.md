# One Connection on All Devices: Implementation Plan (build-order step 3)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A user connects a bank once and syncs it from every device after entering one passphrase there; a user can have several connections at one service; a bridge can be told that a connection is over.

**Architecture:** The relay encrypts each returned `connection` to the user's public key and stores it before it answers. A device opens it with the private key, which the existing passphrase-wrapped data key protects. A lease in memory plus a revision keep two devices apart. Disconnect tickets live in a table without foreign keys, and a worker sends the ones whose connection is gone.

**Tech Stack:** Go (`crypto/hpke`), sqlc for both engines, React 19, TanStack Query, `@hpke/core`.

**Spec:** `docs/superpowers/specs/2026-12-20-econumo-bridge-protocol-design.md` ("Ending a connection at the bank", "One connection on all devices"); the wire contract is `docs/econumo-bridges.md`.

## Global Constraints

- Everything stays in the draft pull requests. Nothing is merged before the maintainer has tested it.
- `simplefin` and `bridge:<id>` keep their behavior. The stored formats of `web/src/lib/importCrypto.ts` stay as they are; the key pair is added beside them.
- The server stores a `connection` only as an HPKE ciphertext and a ticket only as the bridge sealed it. Neither one, nor `answers`, `session`, question or search texts, appears in a log, error, trace, analytics event or audit entry.
- Limits: connection 1 MiB, ticket 16 KiB, new passphrase at least 12 characters, lease 60 s, unfinished source 1 day, retry of a disconnect from 1 minute up to 1 day.
- HPKE: base mode, X25519, HKDF-SHA256, AES-256-GCM. `info` is `econumo bridge connection`, a line feed, and the connection id. Ciphertext: `v1.` + base64url of the encapsulated key and the encrypted text. Public key: 32 bytes in base64url. Private key: the 32 bytes in base64url, encrypted by `encryptCredential`.
- 11 languages, regression plan, offline, analytics and `AppAccessRoutes` rules of `CLAUDE.md` apply. The new routes are closed to apps.

## Review Focus

1. **The tab closes right after the bridge replaced a token.** The server has the new connection; another device goes on with it. (Task 2)
2. **Two devices sync at the same moment.** One asks the bank, the other gets `busy` or reads the newer revision. (Task 2)
3. **The passphrase is reset, also from the legacy SimpleFIN form.** Every stored bridge connection ends and its ticket is sent. (Tasks 1, 3)
4. **An account is deleted, or a bridge is down, when a connection ends.** The ticket survives and is sent later. (Task 3)
5. **A device holds the key of an earlier passphrase.** It asks for the passphrase and never deletes a connection it cannot open. (Task 5)

---

### Task 1: Keys and stored connections

**Files:** Create a migration for both engines above every existing one; modify `internal/infra/storage/sqlc/query/{sqlite,pgsql}/import_ebridge.sql`, `internal/imports/repo/`, `internal/imports/credential.go`, `internal/model/imports_dto.go`, `internal/test/wipeguard`. Test: `internal/imports/repo/ebridge_test.go`, `internal/imports/credential_test.go`.

**Interfaces — produces:**
- `import_credential_keys` gets `revision INTEGER NOT NULL DEFAULT 1`, `public_key TEXT NOT NULL DEFAULT ''`, `private_key_ciphertext TEXT NOT NULL DEFAULT ''`.
- `import_bridge_connections(source_id PK, FK import_sources ON DELETE CASCADE, connection_id, ciphertext, revision, updated_at)`
- `import_bridge_tickets(connection_id PK, provider, ticket, attempts, next_attempt_at, created_at)`, no foreign key.
- `import_sources.login_id` keeps its three states; its value is now the connection id accounts last came through. `loginId` leaves the wire.
- `SetImportCredentialKeyRequest` gets optional `publicKey`, `privateKeyCiphertext`, `replaces *int64` (the key's revision the browser knows, 0 for none). Results carry the first two and `revision`. Without `replaces` a key can be set only while the user has no stored bridge connection.
- Repository: `GetBridgeConnection`, `PutBridgeConnection` (raises the revision), `EndBridgeConnection` and `EndBridgeConnectionsByUser` (delete it, raise the number, clear the holds).

- [ ] **Step 1: Write failing tests.** `replaces` that differs from the stored revision, or two first pairs for one key: 400 `import.credential_key_changed`, nothing written. A new `wrappedDataKey`: the user's bridge connections are ended and their numbers raised, another user's stay. A first pair for the same `wrappedDataKey`: nothing ends. Deleting a source removes its connection and keeps its ticket.
- [ ] **Step 2:** `go test ./internal/imports/...`. Expected: FAIL.
- [ ] **Step 3: Implement**, under the user row lock.
- [ ] **Step 4:** Tests pass. Commit `feat(imports): Store bridge connections under the user's key`.

### Task 2: The relay stores, one session at a time

**Files:** Create `internal/imports/ebridge_lease.go`, `internal/imports/ebridge_seal.go` with tests; modify `ebridge_relay.go`, `internal/model/import_ebridge_dto.go`, `internal/imports/api/{ebridge,routes}.go`, the apiparity catalogue, `appaccess.go`, `docs/econumo-bridges-vectors.json`.

**Interfaces — produces:**
- `GET /api/v1/import/get-bridge-connection?sourceId=` → `{connectionId, revision, ciphertext, lastRunAt}` for the owner only, `Cache-Control: no-store`; empty `ciphertext` when there is none.
- `CallBridgeRequest.Revision int64`, checked on a session's first request only; `CallBridgeResult.Error` can also be `busy` or `outdated`, with `noAnswer: true` and `retryAfter`; neither writes a run or counts as an attempt.
- `ImportSourceResult.Connected bool` (a stored connection exists).
- `sealConnection(publicKey, connectionID, connection string) (string, error)`; the vectors get a `connection` case that Go and the browser both open.
- `leases.take(ctx, source vo.Id, session string, first, interactive bool) (done func(state), ok bool)`: one request at a time per session; holds a hash of the session.

- [ ] **Step 1: Write failing tests.** Every answer with a `connection` stores it, sealed, with the next revision, before the result is returned, for questions, errors and accounts alike; the database holds no readable copy. No public key: `start-bridge-connection` and `call-bridge` answer 400 `import.credential_key_required`. A second session gets `busy` during the first and `outdated` after it with the old revision; the bridge is asked once. A session at a question with fields gives way to an interactive one, and its next request gets `try_later`. The browser goes away while the bank replaces its token: the new connection is stored. An answer with a bad question or ticket still stores its connection. `sign_in_again` ends the connection. After Sign out a late answer stores its ticket and nothing else, and an old connection id never reaches the bridge.
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4:** Tests and goldens pass. Commit `feat(imports): Keep one bridge connection for all devices`.

### Task 3: Tickets

**Files:** Create `internal/imports/ebridge_tickets.go` with tests; modify `internal/imports/ebridge/{client,wire}.go`, `ebridge_relay.go`, `internal/cli/bridge_commands.go`, `internal/server/`, `cmd/econumo/main.go`.

**Interfaces — produces:**
- `EBridgeAnswer.Ticket string`; `EBridges.Disconnect(ctx, t EBridgeTarget, connectionID, ticket string) error`
- `(*Service) EndBridgeConnections(ctx) (left int, err error)`: one pass over tickets that are due and not current. A loop in `serve` runs it every minute and once after a call that ended a connection.

- [ ] **Step 1: Write failing tests.** A ticket over 16 KiB is dropped and logged for the operator, without its text. A current ticket is never sent. Each of these sends it once: Sign out, Disconnect, passphrase reset, `sign_in_again`, deleting the user, an unfinished source after a day. A bridge that is down gets it later, with growing pauses; `{}` deletes it, an `error` or another status keeps it. Two passes at once send it once. A removed bridge keeps its secret until its last ticket is gone, and `bridge:list` counts them.
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3: Implement.** Claim a ticket by moving `next_attempt_at`; delete it only if its text is still the one that was sent.
- [ ] **Step 4:** Tests pass on both engines. Commit `feat(imports): Tell a bridge when a connection is over`.

### Task 4: Several connections per service

**Files:** Modify `ebridge_relay.go`, `banksearch.go`, `web/src/app/{router-pages.ts,routes.tsx}`, `web/src/features/imports/{providers.ts,PullSourceHistoryPage.tsx,ImportRunPage.tsx}`, `web/src/features/imports/bridge/{InstitutionPage,InstitutionsPage,AvailableConnectors}.tsx`.

**Interfaces — produces:**
- `StartBridgeConnectionRequest.SourceId string` (optional: go on with this unfinished or signed-out source).
- Address `/settings/institutions/:source`, `/history`, `/history/:id`. `BankSearchResult.connectedSourceId` goes; the page compares with the source list.
- `ImportSourceResult.Via string`: the service's name when the source is named after a bank.

- [ ] **Step 1: Write failing tests.** Two connections at one service have their own accounts, runs, holds and pages. A retry after a failed sign-in does not make a second source. Accounts of one `org` name the source after it; of two, after the service. Picking a connected bank asks "Open" or "Connect another login".
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4:** Tests pass. Commit `feat(imports): Allow several connections at one service`.

### Task 5: The browser

**Files:** Modify `web/src/lib/importCrypto.ts`, `web/src/lib/db.ts`, `useImportKey.ts`, `sidebarSync.ts`, `PullSourceConnect.tsx`, `PullSourceUnlock.tsx`, `bridge/{runSession,useBridgeSession,InstitutionPage,InstitutionsPage,BridgeDialog}`; create `bridge/PassphraseStep.tsx`; replace `bridge/connectionStore.ts` with `bridge/sessionMarks.ts`; all `locales/`.

**Interfaces — produces:**
- `prepareKey(passphrase)` also returns the key pair, its private half encrypted with the prepared key and not the stored one; `ensureKeyPair(wrapped)` adds one to a key made before there were pairs; `openConnection(ciphertext, connectionId)`.
- `ImportKeyState` stays; `PassphraseStep` shows "choose", "enter" or "forgotten" and continues with the sign-in.

- [ ] **Step 1: Write failing tests.** First connection: passphrase of 11 characters refused, 12 accepted, then the bank's first question. A second device: enter the passphrase, then sync without a sign-in. An old key on the device: asked again, nothing deleted. `busy`: a pressed Sync waits and goes on, the sidebar skips. `outdated`: reads again once. A reload during a sign-in joins the same session. The sidebar skips a source another device synced 5 minutes ago. IndexedDB holds no connection.
- [ ] **Step 2:** `make web-test`. Expected: FAIL.
- [ ] **Step 3: Implement.** Drop the old IndexedDB store.
- [ ] **Step 4:** Tests, lint, build pass. Commit `feat(imports): Unlock bank connections with one passphrase`.

### Task 6: Guide, kit, bridges

**Files:** `docs/econumo-bridges.md`, `docs/internals/{imports,frontend,cli,database}.md`, `docs/regression-test-plan.md`, `web/e2e/bridges.mjs`; `econumo/bridge-kit` (`core`, `checker`, `bridgetest`, the fake bank); the vendored kit in `bridge-simplefin` and `bridge-zenmoney`.

**Interfaces — produces:** `core.Service.Disconnect func(ctx context.Context, call *core.Call) error`, `(*core.Call).Ticket(data []byte)`; checker rules **D1** (`/v1/disconnect` answers `{}` for a ticket of its own, twice), **D2** (a changed ticket, a connection in place of a ticket, or a ticket of another connection gets an `error` and ends nothing). Both run only for a service that sends tickets.

- [ ] **Step 1:** Failing tests in the kit, then `core` and the checker.
- [ ] **Step 2:** The fake bank sends tickets; the browser test connects on one device, unlocks on a second, syncs there, signs out, and checks that the bank was told.
- [ ] **Step 3:** The guide says where a connection is kept, what "Sign out" does and how a ticket works.
- [ ] **Step 4:** CI green in every repository; security review; demo rebuilt.

The Plaid bridge has a plan of its own in its repository.

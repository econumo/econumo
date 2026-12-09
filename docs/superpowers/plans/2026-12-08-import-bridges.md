# Import Bridges Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An operator lists bank bridges in `ECONUMO_IMPORT_BRIDGES`; each shows up as its own
import provider with SimpleFIN's connect flow, mapping, sync, history and disconnect, on the
same backend and UI code SimpleFIN runs on.

**Architecture:** A bridge is a `simplefin.Client` instance pinned to one configured origin
(own transport, no proxy, no redirects). The imports service swaps its provider denylist for a
positive registry filled by `internal/server` from config (Apple Wallet, SimpleFIN, each
`bridge:<id>`). The SPA's SimpleFIN screens become provider-neutral components driven by a
descriptor; the bridge list comes from one new read, `get-bridge-list`. An example bridge
lives in its own repository.

**Tech Stack:** Go (stdlib `net/http`, sqlc, SQLite + PostgreSQL), React 19 + TypeScript
(TanStack Query, vitest, oxlint), Go stdlib only for the example bridge.

**Spec:** `docs/superpowers/specs/2026-12-08-import-bridges-design.md`. Every decision in it
stands; where this plan had to choose a reading, the choice is listed under Open points.

**Task packets:** an executor receives one task section plus Global Constraints. Each task
therefore repeats what it needs (file lists, contracts, rules) and never points at another
task for content.

## Global Constraints

- Setting `ECONUMO_IMPORT_BRIDGES`, empty by default: comma-separated `Name=URL`. Split on
  `,`, then on the first `=`; spaces around name and URL trimmed. An empty entry (doubled or
  trailing comma) fails boot. At most 10 entries. A whitespace-only value is the empty
  setting.
- Name: 1-32 characters, ASCII letters, digits, spaces and dashes, starting with a letter or
  digit (`^[A-Za-z0-9][A-Za-z0-9 -]{0,31}$`). Shown as written.
- Id: the name lowercased with spaces turned into dashes; matches `^[a-z0-9][a-z0-9-]{0,31}$`.
  Ids are unique in the setting. Request validation uses the same regex.
- URL: scheme `http` or `https`; host a DNS name (letters, digits and dashes in each label,
  no underscore) or an IP literal, no trailing dot, no IPv6 zone; optional port 1-65535; no
  user, password, query or fragment; path empty or `/`. Two entries may not share an origin.
  Docs and fixtures use hyphenated host names.
- Bridge token: Econumo trims the pasted value as it does today, never checks its
  characters, and path-escapes a bare value once when it builds the claim URL. The rule on
  the token itself is the bridge's: at least 32 characters from `[A-Za-z0-9._~-]`
  (URL-unreserved), enforced by the example bridge at start and stated in the author guide.
- Names shown for a source: a SimpleFIN source shows its stored name wherever it does
  today; the constant `SimpleFIN` is used only as a provider label and as the `{name}`
  value. A bridge source shows the configured display name everywhere: the server puts it
  into every result that carries a source name (Task 6), so the SPA renders the name it is
  given and resolves a name itself only where no source exists (Settings rows, route
  titles, `{name}` in texts).
- Origin = (scheme, lowercased host, effective port); missing port is 80 for `http`, 443 for
  `https`; IP literals compare by value. One comparison (`model.BridgeOrigin`, Task 1) serves
  the setting and every client check.
- A violation fails boot as `ECONUMO_IMPORT_BRIDGES: entry N: <reason>` (N is 1-based); the
  message never contains the entry's URL.
- Provider string: `bridge:<id>`, stored in `import_sources.provider` and
  `import_runs.provider`. No migration. SimpleFIN's display name is the constant `SimpleFIN`.
- Error codes (existing, unchanged): `import.provider_unsupported`,
  `import.setup_token_rejected` (403), `import.provider_unavailable`,
  `import.access_url_invalid`. The last three take the message parameter `name`.
- Routes: `GET /api/v1/import/get-bridge-list` always mounted; data
  `{"items":[{"provider":"bridge:monobank","name":"Monobank"}]}` in the setting's order, `[]`
  when none; the address is never returned. The five pull routes (`claim-setup-token`,
  `get-credential-key`, `set-credential-key`, `list-external-accounts`, `sync-source`) are
  mounted when SimpleFIN or at least one bridge is enabled. `claim-setup-token` takes an
  optional `provider`; absent or empty means `simplefin`.
- Access to `get-bridge-list`: a `full`-scope token gets 200 on a full or `readonly`
  account; no token, `read`, `ingest` and `mcp` tokens get the frozen 401. A `readonly`
  account gets 402 on the mounted pull POSTs.
- Anti-goals: no bank-specific code, name or logo in this repository (tests and docs use
  `Monobank`/`Citybank`/`Example` only as sample setting values, as the spec does); nothing
  entered for a bridge, nor its access URL, goes to a host other than its origin; enabling
  bridges never switches on anything of a disabled SimpleFIN; a bridge's name never appears
  in analytics (the `provider` property is the literal `bridge`).
- SPA routes: `/settings/bridges/:bridge`, `/settings/bridges/:bridge/history`,
  `/settings/bridges/:bridge/history/:id`, mounted always; `:bridge` is the id without the
  prefix. SimpleFIN's paths `/settings/simplefin...` keep working.
- One implementation: no copied client, parser, screen, hook or catalogue namespace. The 55
  `imports.simplefin.*` strings are reused; the literal `SimpleFIN` in them becomes `{name}`
  in all 11 catalogues (`de en es fr it nl pl pt ru uk zh`), nothing reworded. SimpleFIN's
  rendered texts stay identical.
- i18n: `en` is the reference, every catalogue carries every key with the same placeholders
  (`internal/test/i18ntest`). Registers: de Sie, nl u, fr vous, pt European.
- SQL files ASCII-only, a `;` never on its own line; regenerate with
  `(cd internal/infra/storage/sqlc && ~/go/bin/sqlc generate)` after every query edit.
- Comments: only non-obvious why; none restating a name or signature. Leave Swagger `// @…` blocks intact; regenerate the
  OpenAPI docs with `make swagger` whenever a handler block or a request/result DTO changes
  (`make go-test` fails on stale docs).
- Goldens only via `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, then inspect the
  diff. SimpleFIN's existing goldens must not change.
- Working directories: Go, `make` and `git` commands run from the repo root; `pnpm`
  commands run from `web/`. Go: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`
  first. PostgreSQL-only tests carry `//go:build enginecompare` and run in CI; `dbtest.New`
  tests run on both engines in CI. `dbtest` names a database after `t.Name()`, so two
  databases in one test need two subtests with different names.
- Local verification is narrow (the touched Go packages, the named vitest files, the
  typecheck); `make test` and the full vitest suite run in CI on the PR.
- Non-goals stay untouched: onboarding Connect step, desktop mode config, SimpleFIN's own
  network rules, the 16 MiB body cap, several connections per bridge per user.

## Review Focus

1. A bare bridge token that is also valid Base64 (a 32-character hex string) is claimed at
   `<origin>/claim/<token>`, never taken for a setup token. A token using every allowed
   punctuation character (`._~-`) round-trips through the real claim path unchanged. A
   pasted value outside the allowed set (`/`, `+`, `=`, `?`, `#`, an inner space) is
   path-escaped once, stays one path segment, and is simply rejected by the bridge. Tests
   in Task 2 (client), Task 4 (the real claim path) and Task 13 (example bridge).
2. `claim-setup-token` with a provider that is malformed (`bridge:`, `bridge:UPPER`), a push
   provider (`apple-wallet`), or a well-formed bridge that is not configured answers
   `import.provider_unsupported` and sends nothing anywhere: through HTTP, with a counter on
   every claimer. Tests in Task 4.
3. A bridge the operator named `SimpleFIN` (provider `bridge:simplefin`) next to the real
   SimpleFIN: two independent connections, two Settings rows, neither one's routes, sync
   timer or stored source reaches the other. Tests in Task 6 (server), Task 9 (pages and the
   two Settings links by exact `href`) and Task 11 (timers).
4. A bridge list cached from an earlier visit (persisted query cache) after the operator
   removed or renamed the bridge, or after the app was pointed at another server: the stale
   row disappears on the next successful read, an open page of it returns to Settings, and a
   list fetched from one API address is never shown for another, and a failed read never
   reads as "no bridges". Tests in Tasks 8 and 9.
5. Sidebar sync after the upgrade and under partial failure: the old global timer key
   `econumo.simplefinSyncAt` is ignored; a source whose credential this device cannot decrypt
   is skipped without counting as failed and without delaying the others; with the timer
   storage unusable it still syncs and still rotates through the sources. Tests in Task 11.

---

## File Structure

Backend:
- `internal/model/import_bridge.go` (new): bridge name/id grammar, provider string helpers,
  `BridgeOrigin`. `internal/model/imports_dto.go`: request validation, bridge list DTOs.
- `internal/config/config.go`: `ImportBridges`, `parseImportBridges`.
- `internal/imports/simplefin/client.go`: `Options.Origin`, `Options.Dial`, bridge policy.
- `internal/imports/{service.go,provider.go,source.go,credential.go,ingest.go,accountlink.go,sync.go,ports.go}`:
  registry, claim provider, named errors, lock port, narrowed writes, `GetBridgeList`.
- `internal/imports/repo/{repo.go,sqlite.go,pgsql.go,bridge.go}` + both `imports.sql`.
- `internal/imports/api/{routes.go,credential.go,source.go}`.
- `internal/shared/errs/errs.go`, `internal/web/httpx/errors.go`: 403 message params.
- `internal/server/services.go`: the pull-provider loop, lock wiring, route flags.
- `internal/cli/{bridge_commands.go,cli.go,container.go}`.
- `docs/superpowers/specs/2026-12-08-import-bridges-design.md`: already carries the token
  character set (the one spec change made with this plan).

Frontend (`web/src`):
- `api/dto/imports.ts`, `api/imports.ts`, `app/{queryKeys.ts,router-pages.ts,routes.tsx}`.
- `features/imports/providers.ts` (new), `useBridges.ts` (new), `usePullCredential.ts` (new),
  `PullProviderRoute.tsx` (new), `lib/importCrypto.ts` (`prepareKey`), `test/fixtures.ts`.
- Renames (git mv, one implementation): `SimpleFINPage.tsx` → `PullSourcePage.tsx`,
  `SimpleFINConnect.tsx` → `PullSourceConnect.tsx`, `SimpleFINUnlock.tsx` →
  `PullSourceUnlock.tsx`, `SimpleFINHistoryPage.tsx` → `PullSourceHistoryPage.tsx`,
  `SimpleFINPage.test.tsx` → `PullSourcePage.test.tsx`. `ImportRunPage.tsx` keeps its name.
- `features/imports/{useImportKey.ts,sidebarSync.ts,ImportsDataPage.tsx,ImportCards.tsx,MapAccountDialog.tsx,QueueSections.tsx,queries.ts}`,
  `features/inbox/{useInbox.ts,SyncProblemsSection.tsx}`, `features/settings/SettingsPage.tsx`,
  `features/transactions/TransactionDialog.tsx`, `lib/metrics.ts`, `locales/*.json`.

Docs: `docs/import-bridges.md` (new), `docs/full.env.example`, `docs/regression-test-plan.md`,
`CLAUDE.md`. Example bridge: `/home/dmitry/dev/econumo/bridge-example` (its own repository).

**Why the suggested i18n task is gone:** `TestPlaceholderParity` forces all 11 catalogues to
change together, and a `{name}` with no value renders literally, so each string changes in
the task that starts passing `name` to it: the three `errors.import.*` strings in Task 4,
the `imports.simplefin.*` strings and `connect.token_help_bridge` in Task 9, the
forgot-passphrase sentence in Task 10, `imports.data_page.sync_all` and the two queue
strings for pull sources in Task 11. Placeholder parity only compares variable sets: it
cannot see a call site that omits the value or a second literal `SimpleFIN` left in a
string, so each of those tasks keeps rendered-text assertions.

**Why the screens task is split in two:** Task 9 is a behaviour-preserving generalization
(SimpleFIN renders as before, bridges get the same screens); Task 10 changes behaviour
(claim order, key-read error state, what an access URL and an account list are bound to). A reviewer can accept
one and reject the other, and a regression in SimpleFIN's flow points at one of them.

---

### Task 1: Bridge names, ids, origins and the setting

**Rules:** commands run from the repo root unless a step says `web/`; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; comments only for a non-obvious
why, never one restating a name or signature.

**Files:**
- Create: `internal/model/import_bridge.go`, `internal/model/import_bridge_test.go`
- Modify: `internal/config/config.go` (field next to `ImportAllowPrivateHosts`, line 80;
  parsing after line 376), `internal/config/config_test.go`, `docs/full.env.example` (after
  line 139)

**Interfaces:**
- Produces:
  ```go
  // internal/model
  const (
      ImportBridgeProviderPrefix  = "bridge:"
      ImportBridgesMax            = 10
      ImportProviderSimpleFINName = "SimpleFIN"
  )
  type BridgeOrigin struct {
      Scheme string // "http" | "https"
      Host   string // lowercased DNS name, or the IP literal in netip canonical form (no brackets)
      Port   int    // effective port
  }
  type ImportBridge struct {
      ID, Name string
      Origin   BridgeOrigin
  }
  func (b ImportBridge) Provider() string                        // "bridge:" + ID
  func ImportBridgeID(name string) (id string, ok bool)          // ok=false when name breaks the grammar
  func ValidImportBridgeID(id string) bool
  func ImportBridgeProvider(id string) string
  func ImportBridgeProviderID(provider string) (id string, ok bool) // "bridge:<valid id>" only
  func ParseBridgeOrigin(raw string) (BridgeOrigin, error)       // the setting's URL rules; error text never echoes raw
  func BridgeOriginOf(u *url.URL) (BridgeOrigin, bool)           // origin of any absolute http(s) URL; ignores user, path, query, fragment
  func (o BridgeOrigin) BaseURL() string                         // "scheme://host:port", IPv6 bracketed, port always written
  // internal/config
  // Config.ImportBridges []model.ImportBridge  (ECONUMO_IMPORT_BRIDGES, setting order)
  func parseImportBridges(raw string) ([]model.ImportBridge, error)
  ```
  `BridgeOriginOf` returns false for a host with a trailing dot, an IPv6 zone, an empty
  host, a host that is neither an IP literal nor a DNS name, an explicitly empty port
  (`http://h:`, where `u.Host` ends in `:`), a port outside 1-65535 or another scheme.
  `ParseBridgeOrigin` is `BridgeOriginOf` plus: no userinfo, no query
  (`RawQuery`/`ForceQuery`), no `#` anywhere in the raw text (`url.Parse` drops an empty
  fragment, so the raw string is checked), path `""` or `"/"`. IPv4-mapped IPv6 literals
  are unmapped before comparing. Callers always check the returned `ok`; a bare
  `BridgeOriginOf(u) == origin` does not compile, and must not be worked around by
  ignoring `ok`.

- [ ] **Step 1: Write failing model tests** in `import_bridge_test.go`:
  - `TestImportBridgeID`: `"Monobank"`→`monobank`; `"City Bank"`→`city-bank`;
    `"City-Bank"`→`city-bank`; `"9 lives"`→`9-lives`; a 32-character name ok; refused: `""`,
    33 characters, `" Mono"`, `"-mono"`, `"Mono_bank"`, `"Mönö"`, `"a=b"`, `"a,b"`.
  - `TestImportBridgeProviderID`: `bridge:monobank` ok; refused: `bridge:`, `bridge:Mono`,
    `bridge:a b`, `simplefin`, `bridge:` + 33 characters.
  - `TestBridgeOrigin_Table` (the spec's origin table), each pair compared with `==`:
    `http://Bridge:8192` = `http://bridge:8192/`; `https://bank.example` =
    `https://BANK.example:443`; `http://h` = `http://h:80`; `http://h` ≠ `https://h`;
    `http://h:80` ≠ `http://h:8080`; `http://127.0.0.1:8192` = `http://127.0.0.1:8192`;
    `http://[::1]:8192` = `http://[0:0:0:0:0:0:0:1]:8192`; `http://[::ffff:127.0.0.1]` =
    `http://127.0.0.1`; `http://my-bridge:8192` parses.
  - `TestParseBridgeOrigin_Rejects`: `ftp://h`, `h:8192` (no scheme), `http://`,
    `http://h.` (trailing dot), `http://[fe80::1%25eth0]`, `http://h:0`, `http://h:65536`,
    `http://u@h`, `http://u:p@h`, `http://h/x`, `http://h?x=1`, `http://h/#f`,
    `http://h/?`, `http://h:` (empty port), `http://h#` and `http://h/#` (empty fragment),
    `http://my_bridge:8192` and `http://-h` (not DNS names). For `http://u:secret@h` assert
    the error text contains neither `secret` nor `h`.
  - `TestBridgeOriginOf_Rejects`: for `http://h:`, `http://h.`, `http://my_bridge`,
    `ftp://h` the second result is false.
  - `TestBridgeOrigin_BaseURL`: `{http bridge 8192}`→`http://bridge:8192`;
    `{https ::1 443}`→`https://[::1]:443`.
- [ ] **Step 2: Run** `go test ./internal/model/ -run 'ImportBridge|BridgeOrigin' -count=1`.
  Expected: FAIL (undefined).
- [ ] **Step 3: Implement `import_bridge.go`.** Parse with `net/url` and `net/netip`; a host
  that `netip.ParseAddr` rejects must match
  `^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$` after
  lowercasing and be at most 253 characters.
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Write failing config tests** in `config_test.go`
  (`TestParseImportBridges`):
  - valid: `""` and `"  "` → nil; `"Monobank=http://localhost:8192,Citybank=http://localhost:8193"`
    → two entries in order with ids `monobank`, `citybank`; ` Mono Bank = https://b.example `
    → name `Mono Bank`, id `mono-bank`; ten entries ok.
  - each rejected shape, asserting the message equals `entry N: …` with the right N:
    `"A=http://a,,B=http://b"` (entry 2), `"A=http://a,"` (entry 2), `"A"` (no `=`),
    `"=http://a"`, `"A="`, `"A_1=http://a"`, `"A=http://a/x"`, `"A=http://a,a=http://b"`
    (entry 2 repeats an id), `"City Bank=http://a,City-Bank=http://b"` (entry 2),
    `"A=http://my_bridge:8192"` (invalid address),
    `"A=http://a:80,B=http://A"` (entry 2 repeats an origin), eleven entries (entry 11).
  - `TestParseImportBridges_ErrorNeverContainsURL`: for
    `"A=http://user:hunter2@secret-host/x"` the error contains none of `hunter2`,
    `secret-host`, `http://`.
  - `TestLoad_ImportBridges`: with the env var set (plus the required `DATABASE_URL` and
    `PORT`, as the neighbouring `TestLoad_*` do) `Load()` fills `ImportBridges`; a bad value
    makes `Load()` fail with an error starting `ECONUMO_IMPORT_BRIDGES: entry 1:`.
- [ ] **Step 6: Run** `go test ./internal/config/ -run 'ImportBridges' -count=1`. Expected: FAIL.
- [ ] **Step 7: Implement.** `parseImportBridges` reads the raw value itself
  (`strings.Split`, not `getStringList`, which drops empties). Reasons are fixed strings:
  `is empty`, `is not Name=URL`, `has an invalid name`, `has an invalid address`,
  `repeats a name`, `repeats an address`, `is over the limit of 10`. `Load()` wraps them as
  `ECONUMO_IMPORT_BRIDGES: %w`. `config/desktop.go` is not touched.
- [ ] **Step 8: Document** in `docs/full.env.example` under the SimpleFIN lines: a comment
  block (what a bridge is, `Name=URL` list, name rules, at most 10, plain `http://` and
  private addresses allowed because the operator chose them, host names without
  underscores, pointer to `docs/import-bridges.md`) and
  `#ECONUMO_IMPORT_BRIDGES=Monobank=http://localhost:8192`.
- [ ] **Step 9: Run** `go test ./internal/config/ ./internal/model/ -count=1`. Expected: PASS.
- [ ] **Step 10: Commit** `feat: ECONUMO_IMPORT_BRIDGES setting and bridge origin`.

### Task 2: SimpleFIN client: pinned origin, own transport, bare token

**Rules:** commands run from the repo root unless a step says `web/`; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; comments only for a non-obvious
why, never one restating a name or signature.

**Files:**
- Modify: `internal/imports/simplefin/client.go:26-59` (`Options`, `Client`, `New`),
  `:167-197` (`ClaimSetupToken`), `:218-252` (`decodeSetupToken`, `schemeOK`,
  `splitAccessURL`)
- Create: `internal/imports/simplefin/bridge_test.go` (package `simplefin_test`),
  `internal/imports/simplefin/bridge_internal_test.go` (package `simplefin`)
- Test (existing, must stay green untouched): `client_test.go`, `guard_test.go`
- `simplefin.New` and `simplefin.Options` have these users only: ten keyed literals in
  `client_test.go` (lines 59-219) and `internal/server/services.go:543`. `Options` only
  gains a field and `New` keeps its signature, so all of them compile unchanged.

**Interfaces:**
- Consumes (already in `internal/model/import_bridge.go`):
  `type BridgeOrigin struct{ Scheme, Host string; Port int }` (comparable with `==`),
  `func BridgeOriginOf(u *url.URL) (BridgeOrigin, bool)`,
  `func (o BridgeOrigin) BaseURL() string` (`scheme://host:port`, port always written).
- Produces:
  ```go
  type Options struct {
      AllowHTTP         bool
      AllowPrivateHosts bool
      Client            *http.Client
      // Origin pins the instance to one bridge. Set: the client builds its own
      // transport and Client, AllowHTTP and AllowPrivateHosts must be zero.
      Origin *model.BridgeOrigin
      // Dial replaces the bridge transport's dialer (tests record and redirect it).
      Dial func(ctx context.Context, network, addr string) (net.Conn, error)
  }
  func New(opts Options) *Client // panics when Origin is set together with Client
  ```
  Method set and sentinels unchanged (`imports.Provider`, `imports.SetupTokenClaimer`).

Behaviour to implement:
- **Bridge instance (`Origin != nil`)**: `http.Client{Timeout: 60s}` over a fresh
  `http.Transport` with `Proxy: nil`, `DialContext` = `opts.Dial` or a plain
  `net.Dialer{Timeout: 10s, KeepAlive: 30s}` (no `guardTransport`), default TLS config,
  `CheckRedirect` returning `http.ErrUseLastResponse`.
- **Origin check**, one helper used by every bridge check:
  `o, ok := model.BridgeOriginOf(u); onOrigin := ok && o == *c.origin`. `ok` is always read.
- **Claim URL for a bridge.** The pasted value is trimmed as today, then decoded as today
  (std, then raw Base64). The value "decodes to a URL" when the decoded bytes are valid
  UTF-8 and `url.Parse` gives a non-empty scheme and host. Then it is a setup token:
  accepted only when it is on the origin, `u.User == nil` and the decoded text contains no
  `#` (checked on the text: `url.Parse` drops an empty fragment); otherwise
  `imports.ErrSetupTokenRejected` with no request. Any other value is a bare token: the
  claim URL is `Origin.BaseURL() + "/claim/" + url.PathEscape(token)`, the trimmed value
  escaped exactly once. The client never checks the token's characters.
- **Access URL for a bridge** (the claim's answer and every list/sync): today's checks plus
  on the origin, no query (`RawQuery == "" && !ForceQuery`), no `#` in the text; otherwise
  `imports.ErrCredentialInvalid` before any request (the claim path maps that to
  `ErrProviderUnavailable`, as line 193-195 does today).
- **Where a bridge request goes.** In every bridge request URL only the scheme and the
  authority are replaced by the configured origin's (`Origin.BaseURL()`); everything else
  of the validated URL is kept as it was: its escaped path and, for a claim URL, its
  `RawQuery` and `ForceQuery` (a standard setup token may encode `/activate?ticket=abc`;
  the no-query rule applies to access URLs only). So the dialled address, the `Host`
  header and the TLS server name are always the configured host and port, whatever
  spelling of the same origin the token or access URL used.
- **SimpleFIN instance**: unchanged, except that an injected `Client` is copied and its
  `CheckRedirect` replaced by the refusing one (never mutate the caller's client).
- No per-provider branch in `fetch`, the status mapping or the parser: the two instances
  differ only in `claimURL`/`splitAccessURL` policy and the transport.

- [ ] **Step 1: Write failing tests** in `bridge_test.go`. Helpers: `newPinned(t, origin
  string, dial)` (`client_test.go` already defines `newBridge(t)`, so the name must differ)
  and a recording dial hook that counts connections per `addr` and connects them to an
  `httptest.Server`. Every "sends nothing" assertion checks both the dial count and the
  number of requests the server received (connections are reused, so dials alone
  undercount). Origins are parsed with `model.ParseBridgeOrigin`.
  - `TestBridge_BareTokenClaimedAtOwnClaimPath`: token `tok-123` → one `POST` with path
    `/claim/tok-123`, empty body, `Content-Length: 0`; the answer
    `http://bridge:pw@<origin host:port>` is returned.
  - `TestBridge_BareTokenThatIsValidBase64` (Review Focus 1): the 32-character hex token
    `0123456789abcdef0123456789abcdef` is claimed at `/claim/<token>`, not rejected.
  - `TestBridge_UnreservedTokenNeedsNoEscaping` (Review Focus 1): for
    `Ab0._~-Ab0._~-Ab0._~-Ab0._~-Ab0._~-` the server sees `r.URL.EscapedPath()` equal to
    `/claim/` + the token, character for character.
  - `TestBridge_OtherBareValueIsEscapedOnce` (Review Focus 1): for `a/b+c=d?e#f g` the
    server sees `r.URL.EscapedPath() == "/claim/" + url.PathEscape(value)`, one path
    segment after `/claim/`, no query and no fragment; a 403 answer is
    `ErrSetupTokenRejected`.
  - `TestBridge_PastedValueIsTrimmed`: `"  tok-123\n"` is claimed at `/claim/tok-123`.
  - `TestBridge_StandardSetupTokenOnOrigin`: Base64 of `<origin>/claim/abc` → one POST there.
  - `TestBridge_SetupTokenKeepsItsPathAndQuery`: Base64 of
    `<origin>/activate%2Fx?ticket=abc` → the server sees `r.URL.EscapedPath() ==
    "/activate%2Fx"` and `r.URL.RawQuery == "ticket=abc"`; written with another spelling of
    the origin's host, the dial address and `r.Host` are still the configured ones.
  - `TestBridge_OffOriginSetupTokenSendsNothing`: Base64 of `http://other.example/claim/x`,
    of `https://<origin host>/claim/x` (scheme differs), of `<origin>:1/claim/x`, of
    `http://u:p@<origin host:port>/claim/x`, of `<origin>/claim/x#f`, of
    `<origin>/claim/x#` (empty fragment) → each `ErrSetupTokenRejected`, zero dials, zero
    requests.
  - `TestBridge_OffOriginClaimAnswer`: the bridge answers `http://u:p@other.example/` → one
    POST to the bridge, zero dials to `other.example`, `ErrProviderUnavailable`.
  - `TestBridge_AccessURLMustBeOnOrigin`: `ListAccounts` and `FetchTransactions` with an
    off-origin URL, a URL with `?x=1`, with `#f`, with a trailing `#` →
    `ErrCredentialInvalid`, zero dials, zero requests.
  - `TestBridge_OriginTableOnRequests`: configured `http://Bridge.Local:8192`; access URLs
    `http://u:p@bridge.local:8192`, `http://u:p@BRIDGE.LOCAL:8192/` accepted, and for each
    the dial `addr` is exactly `bridge.local:8192` and the server sees
    `r.Host == "bridge.local:8192"`; configured `http://h` accepts `http://u:p@h:80` (dial
    `h:80`); configured `http://[::1]:8192` accepts `http://u:p@[0:0:0:0:0:0:0:1]:8192`
    (dial `[::1]:8192`).
  - `TestBridge_HTTPSUsesTheConfiguredServerNameAndVerifies`: origin `https://bank.test`,
    the dial hook connects to an `httptest.NewTLSServer` whose `tls.Config.GetConfigForClient`
    records the ClientHello: the recorded server name is `bank.test`, and the call fails
    with `ErrProviderUnavailable` because the test certificate is not trusted (default
    verification is on; there is no way to switch it off for a bridge).
  - `TestBridge_HTTPAndPrivateAddressWork`: an `httptest` server on `127.0.0.1` over plain
    http, origin = its URL, no dial hook → `ListAccounts` succeeds; a second private
    address not equal to the origin is refused with zero dials.
  - `TestBridge_RedirectsRefused`: the bridge answers 302 to another host on claim and on
    accounts → `ErrProviderUnavailable`, zero dials to the target.
  - `TestBridge_NoEnvironmentProxy`: origin `http://bridge.test:8192` (a non-loopback
    name: Go never proxies loopback, which would make the test pass for the wrong reason),
    `t.Setenv("HTTP_PROXY", <a recording server>)` and `HTTPS_PROXY`, the dial hook connects
    `bridge.test:8192` to the bridge: the bridge gets the request, the proxy sees nothing.
    Go reads the proxy environment once per process, so this alone is not proof: in
    `bridge_internal_test.go`, `TestBridgeTransport_HasNoProxyAndRefusesRedirects` asserts
    the pinned client's `*http.Transport` has `Proxy == nil` and its `CheckRedirect` is
    set, and that a SimpleFIN instance still gets the guard transport.
  - `TestBridge_NewPanicsWithInjectedClient`.
  - `TestSimpleFIN_InjectedClientRefusesRedirects`: `New(Options{Client: c, AllowHTTP: true,
    AllowPrivateHosts: true})` against a redirecting server → the redirect is not followed,
    and `c.CheckRedirect` is still nil afterwards.
- [ ] **Step 2: Run** `go test ./internal/imports/simplefin/ -run 'Bridge|InjectedClient' -count=1`.
  Expected: FAIL (unknown field `Origin`).
- [ ] **Step 3: Implement** as described above.
- [ ] **Step 4: Run** `go test ./internal/imports/simplefin/ -count=1`. Expected: PASS, the
  existing `client_test.go` and `guard_test.go` unchanged.
- [ ] **Step 5: Commit** `feat: SimpleFIN client pinned to a bridge origin`.

### Task 3: Enabled-provider registry and pull-provider wiring

**Rules:** commands run from the repo root unless a step says `web/`; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; comments only for a non-obvious
why, never one restating a name or signature.

**Files:**
- Modify: `internal/imports/service.go:33,45-67` (drop `disabled`, `DisableProvider`),
  `internal/imports/provider.go:69-91`, `internal/imports/source.go:14`,
  `internal/imports/credential.go:21,74-85` (`pullSource`),
  `internal/imports/ingest.go:201-208` (`requireEnabled`),
  `internal/imports/accountlink.go` (`LinkAccount`, right after its `ownedSource`),
  `internal/imports/api/routes.go:10-15,57` (`Providers.SimpleFIN` → `Pull`),
  `internal/server/services.go:533-547,650-656`, `internal/server/server.go:48-51` (seam
  comment)
- Modify (tests): `internal/imports/ingest_test.go:447-450` (`registerParsers`),
  `internal/imports/api/harness_test.go:246-252` (two `EnableProvider` calls and the keyed
  literal `Providers{Pull: true, AppleWallet: true}`, in this same commit as the rename),
  `internal/imports/link_lock_pgsql_test.go:77-78`,
  `internal/test/wipetest/import_lock_pgsql_test.go:253`,
  `internal/server/transaction_import_test.go` (helper, route table)
- Every other caller of what changes here, to be updated in this task so `go build ./...`
  and `go vet ./...` stay green. The default flips from "every provider is on" to "only
  enabled providers are on", so every `imports.NewService(` site in a test must enable the
  providers it uses, and `RegisterParser` no longer enables anything:
  `internal/imports/ingest_test.go:429,436,443` (constructors next to `registerParsers`),
  `internal/imports/classify_test.go:437,1294`,
  `internal/imports/suggest_job_test.go:328,528,555,972`,
  `internal/imports/suggestion_test.go:203,847,901,918`. Production callers:
  `internal/server/services.go:518` (the constructor), `:534-541` (`DisableProvider`
  calls, removed) and `:653` (`Providers{SimpleFIN: …}`). Run
  `grep -rn "DisableProvider\|Providers{\|\.SimpleFIN\b" internal/ --include=*.go` before
  the commit: it must list only what this task wrote.
- Test: `internal/imports/source_test.go`, `internal/server/transaction_import_test.go`

**Interfaces:**
- Consumes (already in the tree): `config.Config.ImportBridges []model.ImportBridge`,
  `model.ImportBridge{ID, Name string; Origin model.BridgeOrigin}` with `Provider()`
  (`"bridge:" + ID`), `model.ImportProviderSimpleFINName` (`"SimpleFIN"`),
  `simplefin.Options.Origin *model.BridgeOrigin` (a client pinned to that origin).
- Produces:
  ```go
  // internal/imports
  func (s *Service) EnableProvider(name, displayName string, parser EventParser)
  func (s *Service) RegisterProvider(name string, p Provider) // unchanged: the pull client
  func (s *Service) providerEnabled(name string) bool
  func (s *Service) providerName(name string) string          // display name, "" when not enabled
  // internal/imports/api
  type Providers struct{ Pull, AppleWallet bool } // Pull mounts the five pull routes
  // internal/server (services.go)
  type importPullProvider struct{ name, displayName string; options simplefin.Options }
  func importPullProviders(cfg config.Config) []importPullProvider
  // internal/server tests (transaction_import_test.go), reused by later tasks
  func newImportServerWith(t *testing.T, mutate func(*config.Config), seams server.Seams) importServer
  func (s importServer) reopen(mutate func(*config.Config), seams server.Seams) importServer // same database, new handler
  func (s importServer) doAs(token, method, path, body string, headers ...string) (int, string) // token "" sends no Authorization header; headers are key, value pairs
  type stubPull struct {
      claims, lists, syncs int
      accounts []model.ExternalAccount     // nil = one account, ACT-1
      rows     []model.ExternalTransaction
      err      error                        // when set, every call returns it
  }
  ```
  `RegisterParser` and `DisableProvider` are removed. A provider is enabled only through
  `EnableProvider` (which also records what coded errors show as `{name}`); an unknown
  provider is not enabled. (`model.ImportProviderCSV` is a constant nothing stores or
  reads, so no existing source loses its provider.) `importServer` gains the `*dbtest.DB`
  it serves, and `newImportServer(t, simpleFIN)` stays as a thin caller. `stubPull`
  implements `imports.Provider` and `imports.SetupTokenClaimer`.

The default flips from "everything enabled" to "nothing enabled", so every place that
builds a `Service` must enable what its test uses. `registerParsers` becomes two
`EnableProvider` calls (`apple-wallet` as `"Apple Wallet"`, `simplefin` as
`model.ImportProviderSimpleFINName`). Check every `imports.NewService(` site (`grep -rn
'imports.NewService(' internal`) is followed by `registerParsers` or an `EnableProvider`;
the two PostgreSQL-only sites above do not fail in a local sqlite run, so fix them by
reading: `wipetest/import_lock_pgsql_test.go:253` needs
`svc.EnableProvider(model.ImportProviderAppleWallet, "Apple Wallet", nil)` (its
`ImportQueuedEvent` passes `requireEnabled`).

Callers that move to the registry, all answering the existing
`import.provider_unsupported` shape each uses today: `CreateSource` (field error on
`provider`), `enabledSources`, `requireEnabled` (`RetryEvent`, `ReimportLink`,
`ImportQueuedEvent`), `pullSource` (enabled AND a registered client AND not push),
`LinkAccount` (new `requireEnabled` call before it reads or writes anything else).
`ClaimSetupToken` keeps reading SimpleFIN's claimer here; it moves in the next task.

Wiring in `services.go` (replaces lines 533-547):
```go
if !cfg.AppleWalletDisabled {
    importsSvc.EnableProvider(model.ImportProviderAppleWallet, "Apple Wallet", applewallet.Parser{})
}
for _, p := range importPullProviders(cfg) {
    importsSvc.EnableProvider(p.name, p.displayName, simplefin.Parser{})
    client := seams.ImportProviders[p.name]
    if client == nil {
        client = simplefin.New(p.options)
    }
    importsSvc.RegisterProvider(p.name, client)
}
```
`importPullProviders` returns SimpleFIN first (unless `SimpleFINDisabled`,
`options: {AllowPrivateHosts: cfg.ImportAllowPrivateHosts}`), then one entry per
`cfg.ImportBridges` in order: `{name: b.Provider(), displayName: b.Name, options:
simplefin.Options{Origin: &b.Origin}}` (take the address of a per-iteration copy). The
routes mount with
`Providers{Pull: !cfg.SimpleFINDisabled || len(cfg.ImportBridges) > 0, AppleWallet: !cfg.AppleWalletDisabled}`;
update the `Disabled means unrouted` comment at `services.go:650`. Config decides which
providers exist; a seam entry only replaces the client of an enabled provider, and an
entry for a provider that is not enabled is ignored (update the `Seams.ImportProviders`
comment). Today a non-nil seam map without `simplefin` leaves SimpleFIN with no client; no
test relies on that (`internal/test/apiparity/harness.go:173` supplies `simplefin`).

- [ ] **Step 1: Write failing tests.**
  - `internal/imports/source_test.go`: `TestProviderRegistry_UnknownProviderIsNotEnabled`:
    a service with only `apple-wallet` enabled and a seeded `simplefin` source with a queued
    link and a tombstoned link: `CreateSource{provider: simplefin}` → validation field error code
    `import.provider_unsupported`; `GetSourceList` and `GetQueue` (the service method;
    `GetQueuedEventList` is its HTTP handler) omit it; also seed one `failed` event for
    that source and pass its id to `RetryEvent` (without an event the call fails on the
    event lookup, `ingest.go:69`, before the provider check);
    `RetryEvent`, `ReimportLink`, `ImportQueuedEvent`, `LinkAccount`,
    `ListExternalAccounts`, `Sync` each → `MsgCode == errs.CodeImportProviderUnsupported`;
    the source and link rows are still in the table afterwards.
  - same file: `TestProviderRegistry_EnabledWithoutClientIsRefusedOnPull`: `simplefin`
    enabled, no `RegisterProvider` → `ListExternalAccounts` is `provider_unsupported`.
  - `internal/server/transaction_import_test.go`: write the helper, `reopen`, `doAs` and
    `stubPull` (signatures above), then
    `TestImportProviders_SeamCannotEnableDisabledSimpleFIN`: `SimpleFINDisabled` with
    `Seams.ImportProviders{simplefin: stub}` and no bridge: the pull routes answer 404, a
    seeded simplefin source stays out of `get-source-list`, and the stub's counters stay 0.
  - same file: extend `simpleFINRoutes` to all five pull routes (add `set-credential-key`
    and `list-external-accounts`) and `TestImportProviders_RoutesFollowTheFlags` with a
    fourth case: SimpleFIN off and `ImportBridges` holding
    `Monobank=http://bridge-a.test:8192` (stub injected as `bridge:monobank`) → all five
    are mounted (not 404).
- [ ] **Step 2: Run** `go test ./internal/imports/ -run ProviderRegistry -count=1`.
  Expected: FAIL (`EnableProvider` undefined).
- [ ] **Step 3: Implement** the registry (`enabled map[string]string`, name → display
  name), move the callers, rewrite the wiring and the route flag, fix the test helpers.
- [ ] **Step 4: Run** `go test ./internal/imports/... ./internal/server/ -count=1` and
  `go vet -tags enginecompare ./internal/imports/... ./internal/test/wipetest/ ./internal/server/`.
  Expected: PASS; vet compiles the PostgreSQL-only files.
- [ ] **Step 5: Commit** `refactor: imports enables providers through a positive registry`.

### Task 4: Claim takes a provider; errors name the provider

**Rules:** commands run from the repo root unless a step says `web/`; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; comments only for a non-obvious
why, never one restating a name or signature.

**Files:**
- Modify: `internal/model/imports_dto.go:75-103` (`CreateImportSourceRequest.Validate`,
  `ClaimSetupTokenRequest`), `internal/imports/credential.go:15-45` (`ClaimSetupToken`,
  `mapProviderErr`), `internal/imports/sync.go:63` and `credential.go:27,94` (the three
  callers of `mapProviderErr`, all of which gain the display name), `internal/shared/errs/errs.go:70-80` (`AccessDeniedError`),
  `internal/web/httpx/errors.go:50`, `internal/imports/api/credential.go:16-42` (two
  Swagger blocks), `internal/imports/api/source.go:14-22` (Swagger block), `locales/*.json` (three `errors.import.*` strings, 11 files),
  `internal/web/apidoc/docs/*` (regenerated)
- Create: `internal/server/import_claim_test.go`
- Test: `internal/model/imports_dto_test.go`, `internal/imports/credential_test.go`,
  `internal/web/httpx/errors_test.go`
- Existing tests that call what changes here and must be adapted in this task:
  `internal/imports/credential_test.go:16,20,29` (`ClaimSetupToken` requests gain
  `Provider`), `internal/model/imports_dto_test.go:101` (`ClaimSetupTokenRequest`
  validation), `internal/web/httpx/errors_test.go:127,249` (`AccessDeniedError` literals
  and the rendered message). The parity stub
  (`internal/test/apiparity/stubprovider.go:68`) already implements `ClaimSetupToken` and
  needs no change.

**Interfaces:**
- Consumes (already in the tree): `(*imports.Service).providerEnabled(name) bool`,
  `providerName(name) string`, `claimer(name)`;
  `model.ImportBridgeProviderID(provider string) (id string, ok bool)` (true only for
  `bridge:<valid id>`); the server test helpers `newImportServerWith(t, mutate, seams)`,
  `(importServer).doAs(token, method, path, body, headers...)` and `stubPull` (counters
  `claims, lists, syncs`; field `err`) in `internal/server/transaction_import_test.go`.
  Bridges are already wired from `cfg.ImportBridges`, each as provider `bridge:<id>` with
  its display name, and a `Seams.ImportProviders` entry replaces the client of a configured
  bridge.
- Produces:
  ```go
  type ClaimSetupTokenRequest struct {
      SetupToken string `json:"setupToken"`
      Provider   string `json:"provider"` // optional; "" = simplefin
  }
  // errs.AccessDeniedError gains: Params map[string]any (message interpolation values)
  func mapProviderErr(err error, displayName string) error
  ```
  `ClaimSetupTokenRequest.Validate`: `setupToken` non-blank; `provider` empty, `simplefin`,
  or `bridge:<valid id>`, else the field error on `provider` with
  `errs.CodeImportProviderUnsupported`. `CreateImportSourceRequest.Validate` accepts
  `bridge:<valid id>` and applies the SimpleFIN branch's rules to it (ciphertext required,
  `importCredentialFieldMax`, `v1:` prefix).
  `mapProviderErr` sets `Params`/`MsgParams` to `{"name": displayName}` on the three coded
  errors. `httpx.WriteError` passes `v.Params` on the 403 branch; the 403 envelope's shape
  is frozen and does not change (today `AccessDeniedError` has no params field and the
  renderer passes `nil`).

`ClaimSetupToken` keeps `countAttempt` first, then resolves the provider (`""` →
`simplefin`), requires `providerEnabled` and a `SetupTokenClaimer`, else
`import.provider_unsupported` as a message error. It passes the token trimmed, as today.

Catalogue change, all 11 files, the same mechanical replacement of the literal `SimpleFIN`
by `{name}` in `errors.import.setup_token_rejected`, `provider_unavailable`,
`access_url_invalid` (so "SimpleFIN Bridge" becomes "{name} Bridge", "SimpleFIN-Verbindung"
becomes "{name}-Verbindung"). `en` becomes:
- `{name} rejected this setup token. It may have been used already; create a new one in {name} Bridge.`
- `{name} could not be reached. Try again in a few minutes.`
- `The saved {name} connection is not valid. Reconnect {name} with a new setup token.`

Before editing, copy the current `en` and `de` texts of `errors.import.setup_token_rejected`
into the test below as its expected SimpleFIN strings.

- [ ] **Step 1: Write failing tests.**
  - `imports_dto_test.go`: `TestClaimSetupTokenRequest_Provider` (ok: absent, `""`,
    `simplefin`, `bridge:monobank`; refused with code `import.provider_unsupported`:
    `apple-wallet`, `csv`, `bridge:`, `bridge:Mono`, `bridge:a b`, `monobank`);
    `TestCreateImportSourceRequest_Bridge` (ok with a `v1:` ciphertext; refused: missing
    ciphertext, no `v1:` prefix, over the cap, `bridge:` malformed).
  - `credential_test.go`:
    `TestClaimSetupToken_DefaultsToSimpleFIN` (no provider → the simplefin claimer is
    called);
    `TestClaimSetupToken_UsesTheNamedBridge` (two claimers registered, `bridge:monobank`
    named → only that one is called, with the trimmed token);
    `TestProviderErrors_CarryTheDisplayName`: with `bridge:monobank` enabled as `Monobank`,
    a claimer returning `ErrSetupTokenRejected` → `AccessDeniedError` with
    `Params["name"] == "Monobank"`; `ListExternalAccounts` with `ErrCredentialInvalid` and
    `Sync` with `ErrProviderUnavailable` → `MsgParams["name"] == "Monobank"`; with
    `simplefin` → `"SimpleFIN"`.
  - `internal/server/import_claim_test.go`, through `server.BuildAPI` (the production
    router, so the language middleware runs), bridges `Monobank=http://bridge-a.test:8192`
    and `Citybank=http://bridge-b.test:8193`, a `stubPull` on SimpleFIN and on each bridge:
    - `TestClaim_RefusedProviderSendsNothing` (Review Focus 2), a table of request bodies.
      Refused by validation, HTTP 400 with `errors.provider` holding
      `This import provider is not supported.`: `bridge:`, `bridge:UPPER`, `apple-wallet`.
      Refused by the service, HTTP 400 with that text as `message` and an empty `errors`
      object: `bridge:nope` (well-formed, not configured); provider omitted on a server
      with SimpleFIN off and the two bridges on. After every case all three stubs' `claims`
      are 0.
    - `TestClaim_MessageNamesTheProvider`: SimpleFIN's 403 `message` is byte-identical to
      the `en` text copied above; the Monobank stub's rejection reads
      `Monobank rejected this setup token. It may have been used already; create a new one in Monobank Bridge.`;
      with `Accept-Language: de` SimpleFIN's message equals the copied German text.
    - `TestClaim_RealClientRoundTrip` (Review Focus 1), no seam: the setting is
      `Example=<an httptest server's URL>`. The server answers 200 with
      `http://bridge:pw@<its host:port>` when the last path segment equals its token and
      403 otherwise, and records `r.URL.EscapedPath()`. Run the accepting case
      for two tokens: `0123456789abcdef0123456789abcdef` (32 hex characters, the only one
      that takes the client's successful Base64-decoding branch and must still be claimed
      as a bare token) and `Ab0._~-Ab0._~-Ab0._~-Ab0._~-Ab0._~-`. For each: `claim-setup-token` (`provider:
      bridge:example`, the token surrounded by spaces) answers 200 with that access URL and
      the recorded path is `/claim/` + the token unchanged. Pasting `a/b+c=d?e#f g`
      instead: the recorded path is `/claim/` + `url.PathEscape` of it (one segment, no
      query), and the answer is 403 `Example rejected this setup token…`.
  - `httpx/errors_test.go`: `TestWriteError_AccessDeniedParams`: a coded
    `AccessDeniedError` with `Params` renders the interpolated catalogue text.
- [ ] **Step 2: Run** `go test ./internal/model/ ./internal/imports/... ./internal/web/httpx/ ./internal/server/ -run 'ClaimSetupToken|CreateImportSourceRequest_Bridge|ProviderErrors|AccessDeniedParams|TestClaim_' -count=1`.
  Expected: FAIL.
- [ ] **Step 3: Implement.** Update three Swagger blocks, then run `make swagger`:
  `claim-setup-token` (summary "Claim a setup token", the `provider` field, bridges);
  `create-source` (`internal/imports/api/source.go:17` says "currently only the
  "apple-wallet" provider": list `apple-wallet`, `simplefin` and `bridge:<id>`, the last
  two with a credential ciphertext); `get-credential-key`
  (`internal/imports/api/credential.go:38-42` advertises a 400 when no key is set: the
  real answer is 200 with an empty `wrappedDataKey`, so fix the description and drop that
  `@Failure 400` line).
- [ ] **Step 4: Edit the 11 catalogues.** Then run
  `go test ./internal/test/i18ntest/ ./internal/test/apiparity/ -count=1`. Expected: PASS
  with zero golden diff (SimpleFIN's rendered messages are unchanged).
- [ ] **Step 5: Run** `go test ./internal/model/ ./internal/imports/... ./internal/web/... ./internal/shared/... ./internal/server/ -count=1`
  and `make swagger-check`. Expected: PASS. Then
  `grep -rn "CodeImportSetupTokenRejected\|CodeImportAccessUrlInvalid\|CodeImportProviderUnavailable" internal --include=*.go`:
  outside `codes.go` and tests the only emit site is `mapProviderErr` (true today,
  `credential.go:38-42`); any other site found must pass `name` too.
- [ ] **Step 6: Commit** `feat: claim-setup-token takes a provider, import errors name it`.

### Task 5: Source writes: user row lock and narrowed updates

**Rules:** commands run from the repo root unless a step says `web/`; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; comments only for a non-obvious
why, never one restating a name or signature. SQL files are ASCII-only with no `;` on its
own line; after a query edit run `(cd internal/infra/storage/sqlc && ~/go/bin/sqlc generate)`.

**Files:**
- Modify: `internal/infra/storage/sqlc/query/sqlite/imports.sql:152-153` and the same query
  in `query/pgsql/imports.sql`; generated `gen/{sqlite,pgsql}`;
  `internal/imports/repo/repo.go:38,96,676-681`, `repo/sqlite.go:131-133`,
  `repo/pgsql.go:190-192`; `internal/imports/repository.go:16`;
  `internal/imports/ports.go`; `internal/imports/service.go` (field + setter);
  `internal/imports/source.go:12-48`; `internal/imports/sync.go:57-64,95-109`;
  `internal/server/services.go` (after the `NewService` call)
- Create: `internal/server/import_source_lock_pgsql_test.go` (`//go:build enginecompare`,
  modelled on `internal/server/debt_lock_pgsql_test.go`)
- Test: `internal/imports/repo/repo_integration_test.go:618-634` (`TestRepo_UpdateSource`
  calls the removed method: replace it in this task), `internal/imports/source_test.go`,
  `internal/imports/sync_test.go`
- `UpdateSource` has exactly these callers, all listed above: `source.go:36`,
  `sync.go:106`, the interface at `repository.go:16`, the implementation at
  `repo/repo.go:676`, and the test at `repo_integration_test.go:618,628`. The test
  repositories in `internal/imports` wrap the real one by embedding the interface, so
  none of them implements `UpdateSource` by hand.

**Interfaces:**
- Produces:
  ```go
  // internal/imports/ports.go
  // UserRowLocker is the user feature's row lock; CreateSource takes it before its
  // first read so two connects cannot insert two sources for one provider.
  type UserRowLocker interface {
      LockRow(ctx context.Context, userID vo.Id) error
  }
  func (s *Service) SetUserRowLocker(l UserRowLocker) // nil (tests) = no lock

  // internal/imports/repository.go: UpdateSource is removed
  MarkSourceSynced(ctx context.Context, id vo.Id, at time.Time) error // last_synced_at and updated_at
  TouchSource(ctx context.Context, id vo.Id, at time.Time) error      // updated_at only
  ReconnectSource(ctx context.Context, id vo.Id, name, credentialCiphertext string, at time.Time) error
  ```
  SQL (both engines, replacing `UpdateImportSource`; pgsql uses `$1…`):
  `-- name: MarkImportSourceSynced :exec` →
  `UPDATE import_sources SET last_synced_at = ?, updated_at = ? WHERE id = ?;`
  `-- name: TouchImportSource :exec` →
  `UPDATE import_sources SET updated_at = ? WHERE id = ?;`
  `-- name: ReconnectImportSource :exec` →
  `UPDATE import_sources SET name = ?, credential_ciphertext = ?, updated_at = ? WHERE id = ?;`
  Wiring: `importsSvc.SetUserRowLocker(userRepo)` (the user repo's existing `LockRow`
  satisfies the port; no glue struct needed).

`CreateSource`: inside `WithTx`, call the locker first, then today's
`GetSourceByUserProvider`; a reconnect calls `ReconnectSource` and updates the in-memory
`src` for the result. Lock order stays user row first (the wipe takes the user row before
any import row).

`Sync` writes the source once on every closed run, with one narrow statement and no
re-read (today a failed run writes nothing to the source; the spec asks for `updated_at`
on every closed sync):
- the fetch-error return (`sync.go:57-64`): after `finishRun`, `TouchSource(fin, src.ID, now)`;
  a failure of it adds the log attribute `touch_source_error` and does not replace the
  provider error;
- a run that ends `failed` because the fetch returned errors and no accounts:
  `TouchSource`;
- every other run: `MarkSourceSynced(fin, src.ID, now)`.
`SyncImportSourceResult` carries only `run` and `accounts`
(`internal/model/imports_dto.go:189-192`), so nothing of the source is returned: tests
read the source's timestamps from the stored row.

- [ ] **Step 1: Write failing tests.** Seeded and written times always differ (seed at
  `T`, write at `T+1h`).
  - `repo_integration_test.go` (`dbtest.New`, both engines in CI), replacing
    `TestRepo_UpdateSource`:
    `TestRepo_MarkSourceSynced_LeavesNameAndCredential` (seed name `A`, ciphertext `v1:a`;
    after the call `last_synced_at` and `updated_at` equal `at`, name and ciphertext
    unchanged);
    `TestRepo_TouchSource_WritesOnlyUpdatedAt` (seeded name, ciphertext and
    `last_synced_at` unchanged, `updated_at` equals `at`);
    `TestRepo_ReconnectSource_LeavesLastSyncedAt` (name and ciphertext new,
    `last_synced_at` and `status` unchanged).
  - `source_test.go`: `TestCreateSource_LocksTheUserRowBeforeReading`: a recording locker
    and a repository wrapper record call order: `LockRow(userID)` precedes
    `GetSourceByUserProvider`, both inside one transaction; a locker error aborts with no
    insert. `TestCreateSource_ReconnectKeepsLastSyncedAt`.
  - `sync_test.go`:
    `TestSync_ReconnectRightBeforeTheClosingWriteKeepsTheNewCredential`: a repository
    wrapper performs a reconnect (the real `ReconnectSource` with `v1:new`, `New`)
    immediately before it delegates the first `MarkSourceSynced` or `TouchSource`, which is
    the boundary a read-then-write-back loses at. After `Sync` the row has `v1:new`, `New`
    and `last_synced_at` equal to the sync time. The wrapper also fails the test if `Sync`
    calls `GetSource` after the fetch or any writer of name or ciphertext.
    `TestSync_FetchErrorTouchesTheSource` (the provider returns `ErrProviderUnavailable`:
    the coded error is returned, `updated_at` moved, `last_synced_at`, name and ciphertext
    as seeded);
    `TestSync_FailedRunWithNoAccountsTouchesTheSource` (warnings and no accounts: run
    `failed`, `updated_at` moved, `last_synced_at` as seeded);
    `TestSync_CompletedRunMarksTheSourceSynced`.
  - `import_source_lock_pgsql_test.go`:
    `TestCreateSource_SecondConnectWaitsForTheFirst`: one PostgreSQL database and four
    separate connections to it, because `dbtest`'s pool is capped at one connection
    (`internal/test/dbtest/pgsql.go:61`) and two calls sharing it could never both wait in
    PostgreSQL: a blocker connection whose transaction holds the user row (`SELECT … FOR
    UPDATE`, as `debt_lock_pgsql_test.go:149-188` holds its row); two more pools, each
    behind its own `BuildWithServices` instance, one `CreateSource` call for that user and
    `simplefin` on each; and an observer connection that polls
    `pg_stat_activity.wait_event_type = 'Lock'` (the helper at
    `debt_lock_pgsql_test.go:171`) until it sees both waiting. Then the blocker releases;
    afterwards there is exactly one `import_sources` row, both calls returned the same id
    and no error.
- [ ] **Step 2: Run** `go test ./internal/imports/... -run 'MarkSourceSynced|TouchSource|ReconnectSource|CreateSource_|TestSync_' -count=1`.
  Expected: FAIL.
- [ ] **Step 3: Edit both `imports.sql`, run sqlc, implement** repo methods (params aliases
  `markSourceSyncedParams`, `touchSourceParams`, `reconnectSourceParams` in the canonical
  sqlite types), the port, the service changes and the wiring line.
- [ ] **Step 4: Run** `go test ./internal/imports/... ./internal/server/ -count=1`,
  `go vet -tags enginecompare ./internal/server/ ./internal/imports/...` and
  `grep -rn "UpdateSource" internal --include=*.go` (expected: no match). Expected: PASS.
- [ ] **Step 5: Commit** `fix: create-source locks the user row; sync and reconnect write only their columns`.

### Task 6: Bridge list route, source names, wiring tests, parity

**Rules:** commands run from the repo root unless a step says `web/`; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; comments only for a non-obvious
why, never one restating a name or signature. Goldens only through
`UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, never by hand.

**Files:**
- Modify: `internal/model/imports_dto.go` (two DTOs), `internal/imports/service.go`
  (bridge list; `sourceResult` at line 282), `internal/imports/queue.go:319`
  (`linkResult`), `internal/imports/api/source.go` (handler + Swagger block),
  `internal/imports/api/routes.go` (one always-mounted route),
  `internal/server/services.go` (`SetBridgeList`),
  `internal/test/apiparity/harness.go:141-173`,
  `internal/test/apiparity/catalogue_import.go`,
  `internal/test/apiparity/catalogue_test.go:10` (scenario floor 101 → 103, with a dated
  comment line like its neighbours), `internal/test/apiparity/guard_test.go:121`
  (`minRoutes` 155 → 156), `internal/web/apidoc/docs/*` (regenerated)
- Create: `internal/server/import_bridges_test.go`, golden files (generated)
- Test: `internal/imports/source_test.go`

**Interfaces:**
- Consumes (already in the tree): `cfg.ImportBridges []model.ImportBridge` (`ID`, `Name`,
  `Origin`, `Provider()`), wired as providers `bridge:<id>` with a pinned
  `simplefin.Client` each; `(*imports.Service).providerName(name) string` (the configured
  display name, `""` when the provider is not enabled); `model.ImportBridgeProviderID`;
  the five pull routes mounted when SimpleFIN or any bridge is on; `claim-setup-token`'s
  optional `provider`; the server test helpers `newImportServerWith(t, mutate, seams)`,
  `(importServer).reopen(mutate, seams)`, `doAs(token, method, path, body, headers...)`
  (token `""` = no header) and `stubPull` (`claims, lists, syncs`, `accounts`, `rows`,
  `err`) in `internal/server/transaction_import_test.go`.
- Produces:
  ```go
  // internal/model/imports_dto.go
  type ImportBridgeResult struct {
      Provider string `json:"provider"`
      Name     string `json:"name"`
  }
  type GetImportBridgeListResult struct {
      Items []ImportBridgeResult `json:"items"` // never nil
  }
  // internal/imports
  func (s *Service) SetBridgeList(items []model.ImportBridgeResult)
  func (s *Service) GetBridgeList(ctx context.Context, userID vo.Id) (*model.GetImportBridgeListResult, error)
  func (s *Service) sourceDisplayName(src *model.ImportSource) string
  // internal/imports/api
  func (h *Handlers) GetBridgeList(w http.ResponseWriter, r *http.Request) // endpoint.HandleNoBody
  ```
  `GET /api/v1/import/get-bridge-list` is registered with the always-mounted routes;
  wiring calls `SetBridgeList` with the setting's entries in order.

**Source names on the wire.** `sourceDisplayName` returns `providerName(src.Provider)` for
a source whose provider is an enabled bridge, and the stored `src.Name` otherwise
(SimpleFIN, Apple Wallet, a provider that is no longer enabled). It fills the only two
results that carry a source name: `ImportSourceResult.Name` (`sourceResult`: source list,
create-source, the lists returned by link, unlink and delete) and
`TransactionImportLinkResult.SourceName` (`linkResult`: transaction provenance). Queue and
run results carry no name. So a display-only rename in the setting (same id) shows at once
everywhere, and the stored name is never rewritten by a read.

- [ ] **Step 1: Write failing tests.** In `source_test.go`:
  `TestSourceDisplayName` (bridge enabled as `Mono Bank` with the stored name `Old` →
  `Mono Bank` in `GetSourceList` and in `GetTransactionImportList`'s `sourceName`, and the
  stored row still says `Old`; a `simplefin` source stored as `Bank 2` → `Bank 2`; a bridge
  source whose provider is not enabled, read through the provenance list → its stored
  name).
  In `import_bridges_test.go`, bridges `Monobank=http://bridge-a.test:8192` and
  `Citybank=http://bridge-b.test:8193` with `stubPull` clients injected by name:
  - `TestImportBridges_FourSetups`, table over (SimpleFIN, bridges): neither → the five
    pull routes answer 404, `get-bridge-list` 200 with `"items":[]`; SimpleFIN only → pull
    routes mounted, list `[]`; bridges only → pull routes mounted, list has both in setting
    order with no address anywhere in the body, `claim-setup-token` without `provider` →
    400 `This import provider is not supported.`, a seeded `simplefin` source is absent
    from `get-source-list` and its `sync-source` is refused; both → `claim-setup-token`
    without `provider` reaches the SimpleFIN stub, with `bridge:monobank` only Monobank's.
  - `TestImportBridges_RemovedBridge`: with both bridges configured, connect Monobank
    (`create-source`), map `ACT-1`, leave `ACT-2` unmapped, sync once with a stub that
    returns two rows per account (so there are imported links and queued links), delete one
    imported transaction (its link becomes a tombstone) and seed one `failed`
    `import_events` row for the source through the fixture builder. Keep the ids of the
    source, the failed event, one queued link and the tombstoned link. Reopen with only
    Citybank (the pull routes stay mounted): the source is absent from `get-source-list`
    and `get-queued-event-list`; `claim-setup-token` (`provider: bridge:monobank`),
    `list-external-accounts`, `sync-source`, `retry-event` (the failed event),
    `reimport-link` (the tombstoned link), `import-queued-event` (the queued link) and
    `link-account` each answer `This import provider is not supported.`; Monobank's stub
    counters did not move; the rows with the kept ids are all still in their tables.
    Reopen with both: the source is listed again with its mapping and run, and
    `retry-event`, `reimport-link` and `import-queued-event` on the kept ids are no longer
    refused as unsupported.
  - `TestImportBridges_DisplayNameFollowsTheSetting`: connect under `Mono Bank=…`, import
    one transaction; reopen with `Mono-Bank=…` (same id `mono-bank`): `get-source-list`'s
    `name` and the transaction's `sourceName` read `Mono-Bank`, `get-bridge-list` too.
  - `TestImportBridges_AccessMatrix`, on a config with `AppURL = "https://app.example.test"`
    (read tokens are refused everywhere without it, which would make the `read` case pass
    for the wrong reason): `get-bridge-list` with a full PAT → 200; the same user made
    `readonly` → 200; no header → 401 `Access token not found`; `ingest` PAT and `mcp`
    OAuth token → 401 `Invalid access token`; a `read` OAuth token → 401
    `Invalid access token` on `get-bridge-list` and 200 on
    `/api/v1/currency/get-currency-list` (the control that proves the token is valid).
    Token fixtures as in `internal/server/readscope_oauth_test.go:20-44`. The `readonly`
    user gets 402 on `claim-setup-token`, `set-credential-key`, `list-external-accounts`
    and `sync-source`, and 200 on `get-credential-key`.
  - `TestImportBridges_TwoUsersOneBridge` (each has their own source; one's sync and
    disconnect leave the other's rows alone) and `TestImportBridges_OneUserTwoBridges`
    (two sources, each sync calls only its own stub, `get-source-list` returns both).
  - `TestImportBridges_BridgeNamedSimpleFIN` (Review Focus 3): setting
    `SimpleFIN=http://bridge-a.test:8192` with real SimpleFIN on: the list shows
    `{"provider":"bridge:simplefin","name":"SimpleFIN"}`; create-source for `simplefin` and
    for `bridge:simplefin` gives two sources; each claim and sync reaches only its own
    stub; with SimpleFIN switched off and the bridge kept, the `simplefin` source is
    hidden and the bridge's stays.
  - `TestImportBridges_DesktopMode`: `config.ApplyDesktopMode` on a config that has a
    bridge and a database holding an old `apple-wallet` source: the wallet source is
    hidden and its retry refused, the bridge connects and syncs.
  - `TestImportBridges_RealClientIsPinned`: no seam; setting
    `Example=<httptest server URL>`; claim with a bare token, `create-source` with a `v1:`
    ciphertext and keep the returned source id; `list-external-accounts` for that source
    with the claimed access URL reaches the server's `/accounts`; with an access URL on
    another `httptest` server it answers
    `The saved Example connection is not valid. Reconnect Example with a new setup token.`
    and that other server received no request.
- [ ] **Step 2: Run** `go test ./internal/server/ ./internal/imports/ -run 'ImportBridges|SourceDisplayName' -count=1`.
  Expected: FAIL.
- [ ] **Step 3: Implement** DTOs, the service list, `sourceDisplayName` at its two call
  sites, the handler with its Swagger block (Summary "List the configured import
  bridges"; 200, 401, 500), the route and the `SetBridgeList` wiring. Run `make swagger`.
- [ ] **Step 4: Run** `go test ./internal/server/ ./internal/imports/... -count=1`.
  Expected: PASS.
- [ ] **Step 5: Add parity scenarios.** In `harness.go` add
  `ImportBridges: []model.ImportBridge{{ID: "example", Name: "Example", Origin: model.BridgeOrigin{Scheme: "https", Host: "bridge.example", Port: 443}}}`
  to the config and `"bridge:example": stubProvider{}` to the seam map. In
  `catalogue_import.go` register two scenarios; every negative call sets `ExpectStatus`
  (an `err:` label alone switches the 2xx check off and proves nothing):
  - `import_bridge_list`: `get-bridge-list` as `owner`, as `readonly`,
    `err:get-bridge-list-no-token` (401), `err:get-bridge-list-ingest` (401),
    `err:get-bridge-list-read` (401).
  - `import_bridge_connect_sync` (as `guest`), with the clock-relative window the existing
    `import_simplefin_sync` scenario uses
    (`day := func(offset int) string { return ClockTime.AddDate(0, 0, offset).Format("2006-01-02") }`,
    `start, end := day(-30), day(0)`): `claim-setup-token` with `provider: bridge:example`;
    `err:claim-setup-token-used` (403; the message names `Example`);
    `err:claim-setup-token-unknown-bridge` (`bridge:nope`, 400);
    `err:claim-setup-token-bad-provider` (`bridge:`, 400); `create-source` (`provider:
    bridge:example`, name `Example`, ciphertext `v1:aXY=:Y3Q=`, `CaptureIDInto:
    &bridgeSource`, which reads `data.item.id`); `get-source-list`;
    `list-external-accounts` with `stubAccessURL` and `"sourceId": &bridgeSource` (a
    `*string` body value, as `catalogue_budget_debts.go` does); `sync-source` with
    `"sourceId": &bridgeSource`, `stubAccessURL`, `"startDate": start`, `"endDate": end`;
    `err:sync-source-down` (400) with `"sourceId": &bridgeSource`, `stubDownURL` and the
    same dates. `sourceId` and `startDate` are both required
    (`internal/model/imports_dto.go:170`): without either, both sync calls record a
    validation error and never reach the provider. No fixture row is added.
- [ ] **Step 6: Generate and inspect goldens.**
  `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ -count=1`, then
  `git status --short internal/test/apiparity/testdata/golden`: only the two new files; no
  existing golden may change, `import_simplefin_*` included. Open both new files and check
  the bodies, not just the names: the list holds `bridge:example`/`Example` and no
  address; `sync-source` is a 200 with a run, not a validation error on `startDate`;
  `err:sync-source-down` reads `Example could not be reached. Try again in a few minutes.`;
  the unknown-bridge call has the text in `message`, the bad-provider call in
  `errors.provider`.
- [ ] **Step 7: Run** `go test ./internal/test/apiparity/ ./internal/server/ -count=1` and
  `make swagger-check`. Expected: PASS.
- [ ] **Step 8: Commit** `feat: get-bridge-list; bridge sources carry the configured name`.

### Task 7: CLI `bridge:list`, `bridge:rename`, `bridge:delete`

**Rules:** commands run from the repo root unless a step says `web/`; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; comments only for a non-obvious
why, never one restating a name or signature. SQL files are ASCII-only with no `;` on its
own line; after a query edit run `(cd internal/infra/storage/sqlc && ~/go/bin/sqlc generate)`.

**Files:**
- Modify: both `internal/infra/storage/sqlc/query/{sqlite,pgsql}/imports.sql` (four
  queries), generated code, `internal/imports/repo/{repo.go,sqlite.go,pgsql.go}` (querier
  entries), `internal/cli/cli.go:23-34`, `internal/cli/container.go:36-49,158-170`
  (fields + wiring; the `Container` literal at 158-170 is keyed and is the only one, so
  new fields break no other constructor)
- Create: `internal/imports/repo/bridge.go`, `internal/imports/repo/bridge_test.go`,
  `internal/cli/bridge_commands.go`, `internal/cli/bridge_commands_test.go`

**Interfaces:**
- Consumes (already in the tree): `model.ImportBridgeID(name) (id string, ok bool)` (the
  name lowercased with spaces as dashes; false for an invalid name),
  `model.ImportBridgeProvider(id) string`, `cfg.ImportBridges []model.ImportBridge`
  (`ID`, `Name`), `(*importsrepo.Repo).DeleteSource(ctx, id)` (bumps the transaction
  revision of every affected account, then deletes; the FK cascade removes mappings,
  queue, events, runs and links, and transactions stay), `newContainerFor(cfg, db)`
  (`internal/cli/container.go:82`).
- Produces:
  ```go
  // internal/imports/repo/bridge.go: on *Repo, not on imports.Repository (CLI only)
  type BridgeConnections struct {
      Provider string
      Count    int
  }
  func (r *Repo) ListBridgeConnections(ctx context.Context) ([]BridgeConnections, error) // provider LIKE 'bridge:%', ordered by provider
  func (r *Repo) ListSourceIDsByProvider(ctx context.Context, provider string) ([]vo.Id, error) // ordered by id
  func (r *Repo) RenameSourcesProvider(ctx context.Context, from, to, name string) (moved int, err error)
  func (r *Repo) RenameRunsProvider(ctx context.Context, from, to string) error
  // internal/cli
  type bridgeStore interface {
      ListBridgeConnections(ctx context.Context) ([]importsrepo.BridgeConnections, error)
      ListSourceIDsByProvider(ctx context.Context, provider string) ([]vo.Id, error)
      RenameSourcesProvider(ctx context.Context, from, to, name string) (int, error)
      RenameRunsProvider(ctx context.Context, from, to string) error
      DeleteSource(ctx context.Context, id vo.Id) error
  }
  // container gains: bridges bridgeStore (an *importsrepo.Repo); tx (the backend.TxManager newContainerFor already builds)
  func bridgeCommands() []command
  func bridgeList(ctx context.Context, c *container, w io.Writer) error
  func bridgeRename(ctx context.Context, c *container, w io.Writer, oldName, newName string) error
  func bridgeDelete(ctx context.Context, c *container, w io.Writer, name string, force bool) error
  ```
  SQL: `ListImportBridgeConnections :many` (`SELECT provider, COUNT(*) … WHERE provider LIKE
  'bridge:%' GROUP BY provider ORDER BY provider`), `ListImportSourceIDsByProvider :many`,
  `RenameImportSourcesProvider :execrows` (`UPDATE import_sources SET provider = ?, name = ?
  WHERE provider = ?`), `RenameImportRunsProvider :exec` (`UPDATE import_runs SET provider =
  ? WHERE provider = ?`).

Decisions:
- **Delete is Disconnect, per source.** `bridge:delete --force` runs, in one transaction
  (`c.tx.WithTx`), `DeleteSource` for every id `ListSourceIDsByProvider` returned. There is
  no bulk `DELETE`: it would skip the revision bump and leave offline clients with stale
  import badges.
- **Rename is one transaction** over `RenameSourcesProvider` then `RenameRunsProvider`; a
  failure of the second rolls the first back.
- The commands read the setting from `c.cfg.ImportBridges` and never talk to a bridge.
- The store is an interface only so the rollback test can make the second write fail.

Exact output (stdout through `w`):
- `bridge:list`: one line per bridge, `fmt.Fprintf(w, "%-32s  %-14s  %d connection(s)\n", …)`:
  configured bridges first in setting order with their name and `configured`; then stored
  providers absent from the setting, by id, with the id and `not configured`. Nothing
  configured and nothing stored: `No bridges.`
- `bridge:rename <old> <new>`: `Moved %d connection(s) from bridge:%s to bridge:%s.` then
  `Order: stop the server, run this command, change the name in ECONUMO_IMPORT_BRIDGES, start the server.`
  Errors: `%q is not a valid bridge name` (either argument);
  `both names have the id %q: only the setting needs changing`;
  `no connection uses bridge:%s`; `bridge:%s already has connections`. Usage error when the
  argument count is not 2: `usageErr("bridge:rename <old name> <new name>")`.
- `bridge:delete <name> [--force]`: refused while listed, comparing the derived id
  (`ImportBridgeID(name)`) with the ids in the setting, never the name text, so
  `City-Bank` is refused while `City Bank` is configured:
  `%q is still listed in ECONUMO_IMPORT_BRIDGES: remove the entry first`. Otherwise it
  always prints, with or without `--force`,
  `%d connection(s) to bridge:%s will be deleted: mappings, queue and import history go, imported transactions stay.`
  then `Order: stop the server, remove the entry from ECONUMO_IMPORT_BRIDGES, run this command, start the server.`
  Without `--force` it ends with `Run again with --force.` and changes nothing; with
  `--force` it deletes and ends with `Deleted %d connection(s).` `--force` may stand before
  or after the name.

- [ ] **Step 1: Write failing repo tests** in `bridge_test.go` (`dbtest.New`, both engines
  in CI): `TestListBridgeConnections` (two users on `bridge:monobank`, one on
  `bridge:citybank`, one `simplefin` source → `[{bridge:citybank 1} {bridge:monobank 2}]`);
  `TestListSourceIDsByProvider` (only that provider's ids, in id order);
  `TestRenameProvider_MovesSourcesRunsAndName` (two users' sources and three runs move to
  `bridge:mono`, source names become `Mono`, account links, transaction links and
  ciphertexts are byte-identical, `simplefin` rows untouched, the sources call returns 2).
- [ ] **Step 2: Run** `go test ./internal/imports/repo/ -run 'Bridge|RenameProvider|SourceIDsByProvider' -count=1`.
  Expected: FAIL.
- [ ] **Step 3: Add the queries, run sqlc, implement `bridge.go`** and the querier adapters.
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Write failing CLI tests** in `bridge_commands_test.go`. They call the
  handlers directly on both engines: `db := dbtest.New(t)`,
  `c := newContainerFor(config.Config{DatabaseDriver: db.Engine, ImportBridges: …}, db.Raw)`,
  output captured in a `bytes.Buffer`, rows seeded with `fixture.New(t, db)`. A test that
  needs two databases opens each in its own `t.Run` with a different name.
  - `TestBridgeList_ConfiguredAndNotConfigured` (setting `Monobank=…,Citybank=…`, stored
    sources for `bridge:monobank` ×2 and `bridge:oldbank` ×1 → three lines: `Monobank …
    configured … 2 connection(s)`, `Citybank … configured … 0 connection(s)`, `oldbank … not
    configured … 1 connection(s)`); `TestBridgeList_Empty`.
  - `TestBridgeRename_MovesEveryUsersConnections` (prints the count and the order line).
  - `TestBridgeRename_Refusals` (invalid new name; `City Bank` → `City-Bank`; no connection
    on the old id; the new id already connected: each leaves the tables unchanged).
  - `TestBridgeRename_RollsBackWhenTheRunsWriteFails`: `c.bridges` is replaced by a wrapper
    that delegates everything and returns an error from `RenameRunsProvider`; the command
    returns that error and every source still has its old provider and name.
  - `TestBridgeDelete_RefusedWhileConfigured` (also `City-Bank` with `City Bank`
    configured, with and without `--force`: refused, rows untouched).
  - `TestBridgeDelete_DryPrintWithoutForce` (rows untouched; the count line, the order line
    and `Run again with --force.`).
  - `TestBridgeDelete_ForcePrintsThePlanThenDeletes` (the count line and the order line
    come before `Deleted 2 connection(s).`; a wrapper failing the second `DeleteSource`
    leaves both sources in place).
  - `TestBridgeDelete_EqualsDisconnect`: two subtests, `cli` and `disconnect`, seed the same
    data in their own databases: a bridge source with imported links on transactions of
    account A, one of them a transfer whose recipient is account B, an unrelated account C
    with its own transaction, and a `simplefin` source. `cli` runs `bridge:delete --force`;
    `disconnect` calls `(*importsrepo.Repo).DeleteSource` for the source. Both assert:
    `accounts.transactions_revision` of A and of B each moved by exactly 1, C's did not;
    every transaction id, `sort_key` and `recipient_sort_key` is unchanged; the source, its
    account links, events, runs and links are gone; the `simplefin` source is intact. The
    parent compares the two subtests' per-table row counts.
  - `TestBridgeCommands_Registered` (`index(commandList())` has the three names; this one
    needs no database).
- [ ] **Step 6: Run** `go test ./internal/cli/ -run Bridge -count=1`. Expected: FAIL.
- [ ] **Step 7: Implement `bridge_commands.go`**, add `bridgeCommands()` to `commandList`,
  the container fields. Summaries: `List import bridges and their connections`,
  `Move every connection of a bridge to a new name`,
  `Delete every connection of a bridge that is no longer configured`.
- [ ] **Step 8: Run** `go test ./internal/cli/ ./internal/imports/repo/ ./internal/test/revisionguard/ -count=1`.
  Expected: PASS.
- [ ] **Step 9: Commit** `feat: bridge:list, bridge:rename and bridge:delete commands`.

### Task 8: SPA foundation: types, descriptors, the bridge list, analytics

**Rules:** `pnpm` commands run from `web/`, `git` and Go commands from the repo root;
comments only for a non-obvious why, never one restating a name or signature. Code with
JS template interpolation is written with the Edit/Write tools, never through a shell
heredoc.

**Files:**
- Modify: `web/src/api/dto/imports.ts:5`, `web/src/api/imports.ts` (two functions),
  `web/src/app/queryKeys.ts:29-39`, `web/src/app/router-pages.ts:35-39`,
  `web/src/lib/metrics.ts:280-286,401-409`,
  `web/src/features/imports/queries.ts:290,295-305,352-358,385,526-528`,
  `web/src/features/imports/SimpleFINConnect.tsx:68` (the claim call),
  `web/src/test/fixtures.ts:417` (shared MSW handlers)
- Create: `web/src/features/imports/providers.ts`, `providers.test.ts`, `useBridges.ts`,
  `useBridges.test.tsx`
- Test: `web/src/lib/metrics.test.ts`, `web/src/features/imports/queries.test.tsx`
- Every user of what changes here, to be checked or updated in this task so
  `pnpm exec tsc -b` (which compiles the tests) stays green:
  - `ImportProvider` (widened): `web/src/api/dto/imports.ts:5,26,54,170`,
    `web/src/api/imports.ts:12,39,48`, `queries.ts:11,283`, `MapAccountDialog.tsx:4,16,19`,
    `SimpleFINConnect.tsx:34`. No `Record<ImportProvider, …>` exists in the tree
    (`ConnectStep.tsx:17-20` is keyed by `ConnectOption`; `analyticsProfile.ts:100`
    compares strings), so the widening breaks no exhaustive map.
  - `claimSetupToken` / `useClaimSetupToken` (a required `provider`):
    `web/src/api/imports.ts:48`, `queries.ts:526-527`, `SimpleFINConnect.tsx:68`.
  - `useDeleteImportSource` (its analytics event depends on the provider):
    `queries.ts:295-305`, `AppleWalletSetup.tsx:420`, `SimpleFINPage.tsx`,
    `queries.test.tsx:74`.
  - Metrics keys: `web/src/lib/metrics.ts:284,403-408`, asserted at
    `metrics.test.ts:154,201-211` and `analytics.test.ts:136`.

**Interfaces:**
- Consumes (the server already answers): `GET /api/v1/import/get-bridge-list` →
  `{"items":[{"provider":"bridge:monobank","name":"Monobank"}]}` in the operator's order,
  `[]` when none, 404 on an older server; `POST /api/v1/import/claim-setup-token` takes an
  optional `provider` (absent = `simplefin`).
- Produces:
  ```ts
  // api/dto/imports.ts
  export type BridgeProvider = `bridge:${string}`
  export type PullProvider = 'simplefin' | BridgeProvider
  export type ImportProvider = 'apple-wallet' | PullProvider
  export interface ImportBridgeDto { provider: BridgeProvider; name: string }
  // api/imports.ts
  export function getBridgeList(apiBase: string): Promise<ImportBridgeDto[]>
  export function claimSetupToken(setupToken: string, provider: PullProvider): Promise<string>
  // app/queryKeys.ts
  importBridges: (apiBase: string) => ['importBridges', apiBase] as const
  // app/router-pages.ts
  SETTINGS_BRIDGE: '/settings/bridges/:bridge'
  SETTINGS_BRIDGE_HISTORY: '/settings/bridges/:bridge/history'
  SETTINGS_BRIDGE_RUN: '/settings/bridges/:bridge/history/:id'
  // features/imports/providers.ts
  export function isPullProvider(p: ImportProvider | undefined): p is PullProvider   // anything but 'apple-wallet'
  export function isBridgeProvider(p: ImportProvider | undefined): p is BridgeProvider
  export function bridgeId(p: BridgeProvider): string
  export function analyticsProvider(p: ImportProvider): 'apple-wallet' | 'simplefin' | 'bridge'
  export interface PullProviderDescriptor {
    provider: PullProvider
    name: string            // the provider label and the {name} value: 'SimpleFIN' or the bridge's listed name
    page: string            // '/settings/simplefin' | '/settings/bridges/<id>'
    history: string
    run: (id: string) => string
    site?: string           // SimpleFIN only: SIMPLEFIN_BRIDGE_URL
  }
  export const simplefinDescriptor: PullProviderDescriptor
  export function bridgeDescriptor(bridge: ImportBridgeDto): PullProviderDescriptor
  // null: the provider is not available here (SimpleFIN off, bridge not in the list, apple-wallet)
  export function descriptorFor(provider: ImportProvider, bridges: ImportBridgeDto[]): PullProviderDescriptor | null
  // features/imports/useBridges.ts
  export function bridgesQueryOptions(apiBase?: string): { queryKey; queryFn; staleTime }  // shared with non-hook code; default backendHost()
  export function useBridges(): {
    bridges: ImportBridgeDto[]   // [] until a list has loaded
    loaded: boolean              // a list is held (fresh or restored from the persisted cache)
    confirmed: boolean           // the held list is this mount's own successful answer: isSuccess && isFetchedAfterMount
    isPending: boolean
    isError: boolean             // the last read failed; true with a held list too (React Query keeps stale data)
    refetch: () => void
    query: UseQueryResult<ImportBridgeDto[]>
  }
  // lib/metrics.ts
  export function pageViewPath(pathname: string): string
  ```

Decisions:
- **One address per list.** `bridgesQueryOptions(apiBase)` captures the base once and uses
  it for both the key (`queryKeys.importBridges(apiBase)`) and the request
  (`getBridgeList(apiBase)` builds `${apiBase}/api/v1/import/get-bridge-list` itself and
  does not call `apiUrl()`, which would read the address again when the function finally
  runs). A 404 resolves to `[]`; `staleTime: TEN_MINUTES`.
- **A failed read is not an empty list, held data or not.** React Query v5 keeps a held
  list when a refetch fails, so `loaded` alone says nothing about the server's present
  answer (a restored `[]` followed by a 500 is still `loaded`). The rule, the same one the
  Inbox follows (`web/src/features/inbox/InboxPage.tsx:38-40`, which checks its error flag
  next to its loaded flag): while online, `isError` always shows the error with Retry,
  beside whatever is held; a bridge counts as removed only when `confirmed` is true and
  the list lacks it.
- `claimSetupToken` sends `provider` for a bridge and omits it only for `'simplefin'`, whose
  request body stays `{ setupToken }` as an older server expects and the existing tests
  assert. Its parameter is `PullProvider`: `'apple-wallet'` does not compile.
  `useClaimSetupToken`'s mutation takes `{ setupToken, provider }`; `SimpleFINConnect.tsx`
  (still the old file here) passes `provider: 'simplefin'` so the tree compiles.
- `descriptorFor('simplefin', …)` is null when `isSimpleFINImportEnabled()` is false.
- **Analytics.** `scrubbedPage` templates the bridge segment before the UUID replacement
  (`settings/bridges/:bridge`, `…/history`, `…/history/:id`), which covers `$path` on every
  event. `pageViewPath(pathname)` is what the page-view call passes as the SDK's pathname
  argument: on a bridge route (`/settings/bridges/…`) the fully templated path, the same
  value as `$path`; on every other route the raw pathname, as today (the SDK dedupes on it,
  and `/account/1` → `/account/2` must stay two views). The `provider` property of
  `IMPORT_SOURCE_CONNECT`, `IMPORT_SOURCE_DISCONNECT`, `IMPORT_ACCOUNT_MAP`,
  `IMPORT_ACCOUNT_REMAP`, `IMPORT_ACCOUNT_UNMAP` goes through `analyticsProvider`.
  `useDeleteImportSource` reads the source's provider in `onMutate` and carries it in the
  mutation context: today's `onSuccess` looks the source up after the request and tracks
  `{}` when the cache lost it meanwhile.
- **Shared MSW fixtures.** `coreHandlers` in `web/src/test/fixtures.ts` gains
  `*/api/v1/import/get-bridge-list` answering `data.importBridges` (default `[]`).
  Unhandled requests are test errors, so without it every later suite that renders
  Settings, the Inbox or the Data page breaks.

- [ ] **Step 1: Write failing tests.**
  - `providers.test.ts`: `isPullProvider` (`simplefin`, `bridge:x` true; `apple-wallet`,
    `undefined` false); `analyticsProvider('bridge:monobank') === 'bridge'`;
    `bridgeDescriptor({provider:'bridge:monobank',name:'Monobank'})` gives page
    `/settings/bridges/monobank`, history `/settings/bridges/monobank/history`,
    `run('r1')` `/settings/bridges/monobank/history/r1`, no `site`; `simplefinDescriptor`
    keeps `/settings/simplefin…` and `name: 'SimpleFIN'`; `descriptorFor('bridge:gone', [])`
    and `descriptorFor('apple-wallet', …)` are null; `descriptorFor('bridge:simplefin',
    [{provider:'bridge:simplefin',name:'SimpleFIN'}])` is the bridge's, not SimpleFIN's.
  - `useBridges.test.tsx` (msw): `lists bridges in server order`; `a 404 counts as no
    bridges and is loaded, not an error`; `a 500 while online is an error with retry and is
    not loaded` (`isError`, `loaded` false, `refetch` re-requests);
    `a restored list followed by a failed refetch is loaded, an error, and not confirmed`
    (hydrate `[]`, the server answers 500: `loaded` true, `isError` true, `confirmed`
    false; after a successful `refetch` `confirmed` is true);
    `a list from one API address is never shown for another` (Review Focus 4: seed the
    cache under address A, switch `backendHost` to B → `loaded` is false until B's own
    answer, and the request URL starts with B);
    `a query built for A still goes to A after the app switched to B` (build
    `const a = bridgesQueryOptions()` while the address is A, switch `backendHost` to B,
    and only then run it with `queryClient.fetchQuery(a)`: the request URL starts with A
    and the data lands under A's key only. Switching after the request has started proves
    nothing: the URL is already chosen and the old mutable-address code passes);
    `a restored list that the server has since shortened loses the row after the refetch`
    (Review Focus 4: hydrate `[Monobank, Citybank]`, the server answers `[Citybank]`).
  - `metrics.test.ts`: `scrubbedPage('/settings/bridges/monobank') ===
    'settings/bridges/:bridge'`; with `/history` → `settings/bridges/:bridge/history`; with
    `/history/<uuid>` → `settings/bridges/:bridge/history/:id`. Page views: on each of
    those three paths the SDK is called with the templated path as its pathname argument
    and the same value as `$path`; on `/account/<uuid>` the pathname argument is still the
    raw path. A product event fired while on `/settings/bridges/monobank/history/<uuid>`
    carries `$path` `/settings/bridges/:bridge/history/:id`, and nothing in its payload
    contains `monobank`.
  - `queries.test.tsx`: connecting a `bridge:monobank` source tracks
    `IMPORT_SOURCE_CONNECT` with `{ provider: 'bridge' }`; map, remap and unmap likewise;
    `simplefin` and `apple-wallet` values unchanged; `a disconnect tracks the provider even
    when the source list changed during the request` (the sources cache is replaced before
    the response arrives: the event still has `{ provider: 'bridge' }`).
  - A compile-time check in `providers.test.ts`: `// @ts-expect-error` on
    `claimSetupToken('t', 'apple-wallet')`, inside a function that is declared and never
    called (a bare call would send a real POST when Vitest evaluates the file).
- [ ] **Step 2: Run** (in `web/`) `pnpm vitest run src/features/imports/providers.test.ts src/features/imports/useBridges.test.tsx src/lib/metrics.test.ts src/features/imports/queries.test.tsx`.
  Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** (in `web/`) the same vitest command plus
  `pnpm vitest run src/features/imports/SimpleFINPage.test.tsx src/lib/metrics-coverage.test.ts`,
  `pnpm exec tsc -b`, `pnpm lint`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): pull provider descriptors and the bridge list`.

### Task 9: SPA: provider-neutral screens, bridge routes, one set of texts

**Rules:** `pnpm` commands run from `web/`, `git` and Go commands from the repo root;
comments only for a non-obvious why, never one restating a name or signature. Code with
JS template interpolation is written with the Edit/Write tools, never through a shell
heredoc.

**Files:**
- Rename with `git mv` in `web/src/features/imports/` and generalize (one implementation,
  no copy left behind): `SimpleFINPage.tsx` → `PullSourcePage.tsx`,
  `SimpleFINConnect.tsx` → `PullSourceConnect.tsx`, `SimpleFINUnlock.tsx` →
  `PullSourceUnlock.tsx`, `SimpleFINHistoryPage.tsx` → `PullSourceHistoryPage.tsx`,
  `SimpleFINPage.test.tsx` → `PullSourcePage.test.tsx`. `ImportRunPage.tsx` keeps its name.
- Create: `web/src/features/imports/PullProviderRoute.tsx`,
  `web/src/features/imports/PullProviderRoute.test.tsx`
- Modify: `web/src/features/imports/ImportRunPage.tsx`, `ImportRunPage.test.tsx`,
  `ImportCards.tsx:36-38`, `MapAccountDialog.tsx:16-19`,
  `web/src/app/routes.tsx:36-37,48-49,100-106`,
  `web/src/features/settings/SettingsPage.tsx:197`, `SettingsPage.test.tsx`,
  `locales/*.json` (12 strings + 1 new key, 11 files)
- Every importer of a renamed file or user of a changed prop, to be updated in this task
  so `pnpm exec tsc -b` stays green:
  - Imports of the renamed modules: `web/src/app/routes.tsx:36-39,48,102-104`,
    `ImportRunPage.tsx` (the history page's breadcrumb helpers),
    `ImportRunPage.test.tsx:9-10` (imports `SimpleFINHistoryPage`),
    `SimpleFINPage.test.tsx:12,31,235` (moves with its file).
  - The new required `descriptor` prop: every render of the four screens and of
    `ImportRunPage`, in `routes.tsx` (through the route wrappers) and in the tests
    (`ImportRunPage.test.tsx:36` renders `<ImportRunPage />` with no props;
    `PullSourcePage.test.tsx` renders the page directly).
  - `appRoutes()` is new and `createRouter()` keeps its signature, so
    `web/src/main.tsx:27` needs no change.
  - Call sites of the 12 rewritten strings: `SimpleFINConnect.tsx:88-89`,
    `SimpleFINPage.tsx:35,37,206,209,229,230,241`, `SimpleFINUnlock.tsx:48`,
    `SimpleFINHistoryPage.tsx:25`, `ImportRunPage.tsx:35`, `SettingsPage.tsx:197`.
  - `RouterPage.SETTINGS_SIMPLEFIN` stays (used by
    `web/src/features/onboarding/ConnectStep.tsx:19`).

**Interfaces:**
- Consumes (already in the tree):
  `PullProviderDescriptor { provider: PullProvider; name; page; history; run(id); site? }`,
  `simplefinDescriptor`, `bridgeDescriptor(bridge)`,
  `descriptorFor(provider, bridges): PullProviderDescriptor | null`, `isPullProvider`
  (`features/imports/providers.ts`);
  `useBridges(): { bridges, loaded, confirmed, isPending, isError, refetch, query }`
  (`loaded` = a list is held, possibly restored; `confirmed` = the held list is this
  mount's own successful answer; `isError` = the last read failed, with or without a held
  list. A bridge counts as removed only when `confirmed` and absent);
  `RouterPage.SETTINGS_BRIDGE`, `SETTINGS_BRIDGE_HISTORY`, `SETTINGS_BRIDGE_RUN`;
  `useClaimSetupToken` mutating `{ setupToken, provider }`; the MSW `coreHandlers` option
  `importBridges`. The server returns a bridge source's configured display name as
  `source.name`.
- Produces:
  ```tsx
  export function PullSourcePage({ descriptor }: { descriptor: PullProviderDescriptor })
  export function PullSourceConnect(props: {
    descriptor: PullProviderDescriptor
    keyState: Exclude<ImportKeyState, { status: 'loading' }>
    onConnected: (source: ImportSourceDto) => void   // the saved source: its id and new ciphertext
    onCancel?: () => void
    reconnect?: boolean
  })
  export function PullSourceUnlock(props: { descriptor: PullProviderDescriptor; wrapped: ImportCredentialKeyDto; stale: boolean; onUnlocked: () => void; onReconnect: () => void })
  export function PullSourceHistoryPage({ descriptor }: { descriptor: PullProviderDescriptor })
  export function ImportRunPage({ descriptor }: { descriptor: PullProviderDescriptor })
  // PullProviderRoute.tsx
  export function SimpleFINRoute({ screen }: { screen: 'page' | 'history' | 'run' })
  export function BridgeRoute({ screen }: { screen: 'page' | 'history' | 'run' })
  // app/routes.tsx
  export function appRoutes(): RouteObject[]   // createRouter() = createBrowserRouter(appRoutes())
  // ImportCards gains: providerName?: string (fills {name} in imports.simplefin.accounts.empty)
  ```

Decisions:
- Every `source` lookup becomes `sources.find((s) => s.provider === descriptor.provider)`;
  every `RouterPage.SETTINGS_SIMPLEFIN*` use becomes `descriptor.page` / `.history` /
  `.run(id)`; the connect form saves with `provider: descriptor.provider`,
  `name: descriptor.name` (so SimpleFIN still saves `SimpleFIN`) and claims with
  `descriptor.provider`.
- **The form hands back the saved source**, not the access URL: `onConnected(saved)` with
  what `create-source` returned. The page then clears its decrypted URL so its existing
  decrypt effect derives it again from the saved source's ciphertext. This is the one
  credential contract: an access URL is always derived from an acknowledged source.
- Texts: every `t('imports.simplefin.…')` call whose string carries `{name}` passes
  `{ name: descriptor.name }`. The token help is
  `descriptor.site ? <TokenHelp …/> (unchanged, links to descriptor.site) :
  t('imports.simplefin.connect.token_help_bridge', { name })`.
- The connected card's heading keeps showing `source.name` (old `SimpleFINPage.tsx:162`):
  a SimpleFIN source named `Bank 2` still reads `Bank 2`, and a bridge source's name is
  already the configured one.
- Element ids in the forms lose the `simplefin-` prefix in favour of `pull-…`.
- `BridgeRoute` reads `:bridge` and calls `useBridges()`. Nothing held and pending → a
  `<SettingsShell backTo={RouterPage.SETTINGS} title=…>` with the loading line (and
  `<OfflineUnavailable />` when `useUnavailableOffline(query)`); the held list has the id →
  the screen with `key={descriptor.provider}`, so nothing carries over when moving between
  two providers. When the id is absent, the first matching rule of these four applies, in
  this order: (1) offline (`useOnline()` false or the query's `fetchStatus` is `'paused'`)
  and not `confirmed` → the shell with `<OfflineUnavailable />` (the helper
  `useUnavailableOffline` answers false for a query that holds data,
  `web/src/lib/offlineQuery.ts:17-22`, so this case is checked here); (2) `isError` → the
  shell with the error line and a retry button, never a redirect; (3) `confirmed` →
  `<Navigate to={RouterPage.SETTINGS} replace />`; (4) otherwise (a restored list, or one
  cached within its stale time, with no failure yet) → the loading line while one
  `refetch()` runs, started once in an effect and not again after a failure, and no
  redirect until it succeeded.
  `SettingsShell` requires `title`: the bridge's name when known, otherwise
  `t('settings.page.header')`. The loading line is `common.app.modal.loading.data_loading`
  (what the page shows today), the error line is `apiErrorMessage(query.error)` and the
  retry button's label is `t('imports.queue.retry')`: no new string. `SimpleFINRoute`
  renders the same screens with `simplefinDescriptor` and the same `key`.
- `routes.tsx`: the route array moves into the exported `appRoutes()` so tests can mount
  the real table in a memory router. The three SimpleFIN paths stay inside the
  `isSimpleFINImportEnabled()` spread with `<SimpleFINRoute screen=… />`; the three bridge
  paths are added unconditionally with `<BridgeRoute screen=… />`. Both components live in
  `PullProviderRoute.tsx`, which contains `<SettingsShell`, so
  `offline-notice-coverage.test.ts` passes without a new exemption. Import them on two
  lines (`import { SimpleFINRoute } from …` and `import { BridgeRoute } from …`): the
  guard's regex resolves only single-name imports and would skip a combined one silently.
  That guard only sees that the wrapper contains `<SettingsShell>`, so the offline tests
  below are the real check.
- Run page: once the run has loaded, if `run.provider !== descriptor.provider` render
  `<Navigate replace to=…>`: for a pull provider, its own descriptor's `run(id)` when the
  held bridge list has it (or the run is SimpleFIN's) and `descriptorFor` is non-null;
  `RouterPage.SETTINGS_APPLE_WALLET` for an `apple-wallet` run while
  `isAppleWalletImportEnabled()`; `RouterPage.SETTINGS` for a bridge run only when the
  list is `confirmed` and lacks that bridge. A bridge run whose bridge is absent from the
  held list follows `BridgeRoute`'s four rules in the same order (offline notice, error
  with retry, redirect only when `confirmed`, otherwise the loading line with one
  `refetch()`).
- Settings: under SimpleFIN's row, one `MenuRow` per bridge from `useBridges().bridges`,
  label `t('imports.simplefin.menu_item', { name: bridge.name })`, to the bridge's page.
  When the read failed while online (`isError`), with or without a held list, a row under
  the held rows shows `apiErrorMessage(query.error)` with a `t('imports.queue.retry')`
  action: a restored empty list plus a failed refresh must not read as "no bridges".
  SimpleFIN's own row passes `{ name: 'SimpleFIN' }`.
- `ImportCards`: `ns` is chosen by `variant` as today; `accounts.empty` gets
  `{ name: providerName }`. `MapAccountDialog.tsx:19` picks `ns` with
  `isPullProvider(provider)` instead of `provider === 'simplefin'`: this task owns that
  change, because a bridge page opens the dialog from here on.
- `ImportsDataPage.tsx`, `SyncProblemsSection.tsx` and `sidebarSync.ts` keep their current
  behaviour in this task; only the call sites of the 12 changed strings are touched.

Catalogue change (all 11 files): in exactly these 12 keys the literal `SimpleFIN` becomes
`{name}`, nothing else changes: `imports.simplefin.` `menu_item`, `title`, `intro`,
`disclaimer`, `insecure`, `disconnect_full`, `disconnect_modal.title`,
`disconnect_modal.question`, `connect.reconnect_intro`, `unlock.intro`,
`unlock.stale_intro`, `accounts.empty`. New key `imports.simplefin.connect.token_help_bridge`:
`en` = `Paste the token set in {name} Bridge's configuration.`, translated in the other ten
with each catalogue's register (de Sie, nl u, fr vous, pt European) and its existing word
for "token". The parity guard cannot see a call site that forgot `name`, so the tests
assert rendered text.

- [ ] **Step 1: Rename the test file and write failing tests.**
  `PullSourcePage.test.tsx` (the moved suite, rendering
  `<PullSourcePage descriptor={simplefinDescriptor} />`): every existing test stays, with
  its assertions on rendered `SimpleFIN` texts unchanged (that is the "rendered texts stay
  identical" check), and no rendered text contains `{name}`. Add:
  - `a SimpleFIN source keeps its stored name in the heading` (a source named `Bank 2`);
  - `a bridge page shows the bridge's name in every text and the bridge token help`
    (descriptor Monobank: title `Monobank`, intro contains `Monobank Bridge`, help reads
    `Paste the token set in Monobank Bridge's configuration.`, no link to
    `bridge.simplefin.org`, the empty account list reads
    `Monobank has not reported any accounts yet.`);
  - `a bridge connect claims and saves under its own provider` (claim body
    `provider: 'bridge:monobank'`, while SimpleFIN's claim body has no `provider`;
    create-source body `provider: 'bridge:monobank'`, `name: 'Monobank'`; the account list
    then loads with the access URL decrypted from the saved ciphertext);
  - `one unlock serves SimpleFIN and two bridges` (unlock on the SimpleFIN page, then
    render Monobank's and Citybank's pages: neither asks for the passphrase and each
    loads its own account list);
  - `a bridge named SimpleFIN keeps its own page and source` (Review Focus 3: sources for
    `simplefin` and `bridge:simplefin`; each descriptor's page shows its own source's last
    sync and syncs its own source id).
  `PullProviderRoute.test.tsx` (`createMemoryRouter(appRoutes(), { initialEntries })`;
  seed a signed-in session first, the way the other real-router suites do, or
  `RequireAuth` (`web/src/app/RequireAuth.tsx:15`) sends every test to the login page):
  - `a restored list without the bridge waits for the refresh: it redirects after a
    successful answer and shows the error with retry after a failed one`;
  - `both bridges' pages render and switching between them carries nothing over` (type a
    token on Monobank's connect form, navigate to Citybank: the field is empty; with both
    connected, the account list of one is not shown on the other);
  - `shows the loading state while the bridge list loads`;
  - `offline with nothing cached shows the offline notice`;
  - `offline with a cached list and source the page renders with its write controls
    disabled`;
  - `an unknown bridge id goes back to Settings`;
  - `a restored bridge that the server no longer lists returns to Settings after the
    refetch` (Review Focus 4: the list is hydrated with Monobank, the page is open, the
    refetch answers without it);
  - `a restored bridge that the server renamed shows the new name after the refetch`;
  - `a failed bridge list offers retry and does not leave the page`.
  `ImportRunPage.test.tsx`: `a run opened under the wrong provider redirects to its own
  page` (a `bridge:monobank` run under `/settings/simplefin/history/:id` →
  `/settings/bridges/monobank/history/:id`; a `simplefin` run under a bridge URL → the
  SimpleFIN URL; an `apple-wallet` run → `/settings/apple-wallet`, and → `/settings` when
  Apple Wallet is off; a run of a bridge that a confirmed list lacks → `/settings`; a run of
  a bridge that a restored list lacks, with the refresh failed → the error with retry and
  no redirect; with the bridge list failed and nothing held → no redirect); breadcrumbs
  show the descriptor's name.
  `SettingsPage.test.tsx`: `lists one row per bridge under SimpleFIN, titled with its
  name`; `a bridge named SimpleFIN gives two rows with different links` (Review Focus 3:
  two links named `SimpleFIN`, `href` exactly `/settings/simplefin` and
  `/settings/bridges/simplefin`); `no bridge rows with an empty list`; `a failed bridge
  list shows an error row with Retry, and Retry loads the rows`; `a restored empty list
  whose refresh fails still shows the error row with Retry`; `restored rows stay next to
  the error row when the refresh fails`; `a restored row disappears after the server stops
  listing it` (Review Focus 4).
- [ ] **Step 2: Run** (in `web/`) `pnpm vitest run src/features/imports/PullSourcePage.test.tsx src/features/imports/PullProviderRoute.test.tsx src/features/imports/ImportRunPage.test.tsx src/features/settings/SettingsPage.test.tsx`.
  Expected: FAIL.
- [ ] **Step 3: Rename and generalize the components, add the routes, edit the 11
  catalogues.** No second copy of any component or hook may remain (from the repo root,
  `git grep -n "SimpleFINPage\|SimpleFINConnect\|SimpleFINUnlock\|SimpleFINHistoryPage" web/src`
  returns nothing).
- [ ] **Step 4: Run** (in `web/`) the same vitest command plus
  `pnpm vitest run src/lib/offline-coverage.test.ts src/lib/offline-notice-coverage.test.ts src/features/imports src/features/inbox src/features/settings src/app`,
  `pnpm exec tsc -b`, `pnpm lint`; then from the repo root
  `go test ./internal/test/i18ntest/ -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): SimpleFIN screens serve every pull provider`.

### Task 10: SPA: key and credential safety in the forms

**Rules:** `pnpm` commands run from `web/`, `git` and Go commands from the repo root;
comments only for a non-obvious why, never one restating a name or signature. Code with
JS template interpolation is written with the Edit/Write tools, never through a shell
heredoc.

**Files:**
- Modify: `web/src/features/imports/useImportKey.ts`, `useImportKey.test.tsx`,
  `PullSourcePage.tsx`, `PullSourceConnect.tsx`, `PullSourcePage.test.tsx`,
  `queries.ts:526-549` (`useExternalAccounts`, `useSyncImportSource`),
  `sidebarSync.ts` (`afterPullSync`, the sync loop), `sidebarSync.test.ts`,
  `ImportsDataPage.tsx:28-84`, `ImportsDataPage.test.tsx`,
  `web/src/app/queryKeys.ts:38`, `web/src/lib/importCrypto.ts:209-214`,
  `web/src/lib/importCrypto.test.ts`, `locales/*.json` (1 new key)
- Callers of what changes here, all to be updated in this task so `pnpm exec tsc -b`
  (which compiles the tests) stays green:
  - `useSyncImportSource`'s variables gain the required `binding`:
    `queries.test.tsx:211,228,440,455` (add `binding` to each `mutate` argument; the HTTP
    body assertion at line 212 stays as it is, `binding` never leaves the client),
    `PullSourcePage.tsx` (old `SimpleFINPage.tsx:105`), `ImportsDataPage.tsx:60`.
  - `afterPullSync` gains `binding`: `queries.ts:548`, `sidebarSync.ts:97`.
  - `queryKeys.importExternalAccounts` gains `binding`: `queries.ts:534`,
    `sidebarSync.ts:38`, `PullSourcePage.tsx` (old `SimpleFINPage.tsx:131`, which becomes
    the prefix invalidation).
  - `useExternalAccounts`'s second parameter: `PullSourcePage.tsx` (old line 68).
  - `ImportKeyState` gains `'error'`: `PullSourcePage.tsx`, `ImportsDataPage.tsx:36`,
    `PullSourceConnect.tsx:27` (its `Exclude`), `useImportKey.test.tsx`.
  - `createKey` keeps its signature (used by `PullSourcePage.test.tsx`,
    `importCrypto.test.ts`, `queryPersist.test.ts:285`).
- Create: `web/src/features/imports/usePullCredential.ts`, `usePullCredential.test.tsx`

**Interfaces:**
- Consumes (already in the tree): `PullSourcePage({ descriptor })`,
  `PullSourceConnect({ descriptor, keyState, onConnected: (source: ImportSourceDto) => void, onCancel?, reconnect? })`,
  `useImportKey(): { state, refresh, remote }` with states `loading`, `none`,
  `locked { wrapped, stale }`, `unlocked { wrapped }`; `getImportCredentialKey()` returns
  null for the server's "no key" answer, which is **200 with an empty `wrappedDataKey`**;
  `decryptCredential`, `encryptCredential`, `unlockKey`, `loadStoredKey` in
  `lib/importCrypto.ts`.
- Produces:
  ```ts
  // useImportKey.ts: ImportKeyState gains
  | { status: 'error' }   // the key request failed and nothing is cached
  // and the hook's result gains: retry: () => void   (refetches the remote key)
  // PullSourceConnect's keyState prop excludes 'loading' and 'error'.

  // usePullCredential.ts
  // A non-secret tag of what a decrypted access URL was made from.
  export function credentialBinding(source: Pick<ImportSourceDto, 'credentialCiphertext'>, keyTag: string): string
  export function usePullCredential(source: ImportSourceDto | null, keyTag: string | null): {
    accessUrl: string | null
    binding: string | null     // set together with accessUrl
    undecryptable: boolean     // this key cannot decrypt the stored ciphertext
  }
  // app/queryKeys.ts
  importExternalAccounts: (sourceId: string, binding: string) => ['importExternalAccounts', sourceId, binding] as const
  // queries.ts
  export function useExternalAccounts(sourceId: Id, credential: { accessUrl: string; binding: string } | null)
  // useSyncImportSource's variables gain: binding: string
  // sidebarSync.ts
  export function afterPullSync(queryClient: QueryClient, sourceId: Id, binding: string, result: SyncImportSourceResultDto, from: 'settings' | 'sidebar'): void
  // lib/importCrypto.ts
  export function prepareKey(passphrase: string): Promise<{ wrapped: WrappedKey; commit: () => Promise<void> }>
  ```

Decisions:
- **One credential contract.** An access URL exists only as the decryption of an
  acknowledged source's ciphertext under this device's key. `usePullCredential` derives it
  for the triple (source id, ciphertext, key tag = `wrapped.wrappedDataKey` while
  unlocked, else null) and replaces the `accessUrl`/`setAccessUrl` state and the decrypt
  effect in `PullSourcePage.tsx`. When any of the three changes it drops the URL at once
  and decrypts again; a decrypt that resolves for an older triple is discarded; a failed
  decrypt sets `undecryptable` and the page shows the reconnect form. After a connect the
  saved source reaches the page through `onConnected` and the sources cache, and the hook
  decrypts the new ciphertext. The page's `onConnected` keeps its existing `refreshKey()`
  call (old `SimpleFINPage.tsx:133`), and the unlock form keeps `onUnlocked={refreshKey}` (old
  line 152): `commit()` and `unlockKey()` write IndexedDB, the key
  mutation updates only the remote query, and the local-key query has
  `staleTime: Infinity`, so without the refresh a first connect shows Unlock again and
  never asks for the accounts.
- **Reads and writes carry the binding.** `credentialBinding` is the ciphertext and the
  key tag joined (both are server-stored values already in the query cache, neither is the
  access URL). It is part of the account-list query key, so a list requested with an older
  credential lands under a key nobody reads. Every sync passes the binding it decrypted
  with, and `afterPullSync` writes `result.accounts` only under
  `importExternalAccounts(sourceId, binding)`: a slow manual, Data-page or sidebar sync
  that finishes after a reconnect or key change cannot put the old accounts back. Code
  that invalidates a source's account list uses the prefix
  `['importExternalAccounts', sourceId]`. The sidebar and the Data page compute the binding
  from the source row and key tag they decrypted with.
- **A failed key read is an error, 404 included.** `remote.isError` with no data is
  `'error'`; "no key" is only the 200 with an empty `wrappedDataKey`. Pages render an alert
  (`apiErrorMessage(remote.error)`) with a `t('imports.queue.retry')` button for `'error'`
  and never the "create a passphrase" fields; no new string. So that a
  server with no pull provider (the key route is not mounted) never shows that error, the
  Data page reads the key only inside a child component mounted when it has pull sources
  to show; the pull pages are reachable only when their provider is available.
- **Connect order** in `PullSourceConnect.submit`, with one `attempt` ref
  `{ token, accessUrl, passphrase, prepared, keyAcked }`:
  1. field checks;
  2. when the key is locked and the user is not replacing it, `unlockKey` (local, no
     request: a wrong passphrase must not spend a one-time setup token);
  3. claim, unless `attempt.token` is this exact token text, in which case
     `attempt.accessUrl` is reused;
  4. only now, when a new key is needed and `attempt.keyAcked` is false:
     `attempt.prepared ??= await prepareKey(passphrase)`, send `prepared.wrapped` with
     `set-credential-key`, and after the server acknowledged it `await prepared.commit()`
     and set `keyAcked`;
  5. `encryptCredential`; 6. `create-source`; 7. `onConnected(saved)`.
  `prepareKey` generates and wraps a key without touching the device's stored key;
  `commit` stores it. Today `createKey` replaces the device key before the server has the
  wrapped one, so a failed `set-credential-key` leaves the device holding a key the server
  never saw. `createKey` stays as `prepareKey` + `commit` for its existing tests. A retry
  after a failed `set-credential-key` resends the same `prepared.wrapped`; a retry after a
  failed `create-source` sends no `set-credential-key` at all. `attempt.prepared` is
  dropped when the passphrase text changes (before `keyAcked`), the claimed pair when the
  token text changes, and the whole ref when the form unmounts.
- New key `imports.simplefin.connect.forgot_passphrase_note`: `en` =
  `Every bank connection will need to be connected again.` Shown directly under the
  "I forgot my passphrase" checkbox while it is offered, and in its place once it is
  checked. Translate in the other ten catalogues (de Sie, nl u, fr vous, pt European).

- [ ] **Step 1: Write failing tests.**
  - `importCrypto.test.ts`: `prepareKey leaves the stored key alone until commit`.
  - `useImportKey.test.tsx`: `a failed key read with nothing cached is an error, not "no
    key"` (500 → `status: 'error'`; `retry()` refetches and reaches `locked`);
    `a 404 from the key route is an error too`; `200 with an empty wrappedDataKey is no
    key`.
  - `usePullCredential.test.tsx`: `decrypts once per (source, ciphertext, key)`;
    `a reconnect elsewhere (new ciphertext) drops the URL at once and decrypts again`;
    `a key change elsewhere drops the URL`; `a decrypt that resolves after the ciphertext
    changed is discarded`; `a ciphertext under an old key reports undecryptable`.
  - `PullSourcePage.test.tsx`: `a failed key read offers retry and no passphrase fields`;
    `a source under an old key shows the reconnect form`;
    `a first connect goes straight to the account list` (no key yet: after Connect the
    page shows the accounts, not the unlock form, and `list-external-accounts` was
    requested);
    `connect claims before replacing the key` (with "forgot passphrase" checked and the
    claim answering 403: `set-credential-key` was never called and the device key is
    unchanged);
    `a wrong passphrase does not spend the setup token` (no claim request);
    `a claimed access URL survives a failed save` (create-source fails once; pressing
    Connect again sends no second `claim-setup-token` and the second create-source
    succeeds);
    `a failed key save is retried with the same key` (`set-credential-key` fails once: the
    device key is unchanged after the failure; the second press sends the identical
    `wrappedDataKey`, one claim in total, and the source is saved);
    `a failed save after a new key does not rotate the key again` (create-source fails
    once: across both presses `set-credential-key` was called exactly once);
    `changing the token after a failed save claims again`;
    `an account list that arrives after a reconnect is not shown` (hold the first
    `list-external-accounts` response, reconnect with a new ciphertext, release: the page
    shows the second list);
    `a sync that finishes after a reconnect does not put the old accounts back` (hold
    `sync-source`, change the source's ciphertext in the cache, release);
    `the forgot-passphrase choice says every bank connection must be connected again`.
  - `ImportsDataPage.test.tsx`: `with no pull source the key is never requested`: the
    suite's `coreHandlers()` already answers `get-credential-key`
    (`web/src/test/fixtures.ts:423`), so override that handler with one that counts
    requests, wait until the source list has resolved and the page has rendered, and
    assert the count is 0.
  - `sidebarSync.test.ts`: the existing tests pass with the new `afterPullSync` signature;
    `a sidebar sync writes the account list under the credential it used`.
- [ ] **Step 2: Run** (in `web/`) `pnpm vitest run src/lib/importCrypto.test.ts src/features/imports/useImportKey.test.tsx src/features/imports/usePullCredential.test.tsx src/features/imports/PullSourcePage.test.tsx src/features/imports/ImportsDataPage.test.tsx src/features/imports/sidebarSync.test.ts`.
  Expected: FAIL.
- [ ] **Step 3: Implement**, add the key to the 11 catalogues.
- [ ] **Step 4: Run** (in `web/`) the same command, `pnpm vitest run src/features/imports src/app`,
  `pnpm exec tsc -b`, `pnpm lint`; then from the repo root
  `go test ./internal/test/i18ntest/ -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `fix(web): connect form claims first and never mistakes a failed key read for no key`.

### Task 11: SPA: every other pull-provider surface

**Rules:** `pnpm` commands run from `web/`, `git` and Go commands from the repo root;
comments only for a non-obvious why, never one restating a name or signature. Code with
JS template interpolation is written with the Edit/Write tools, never through a shell
heredoc.

**Files:**
- Modify: `web/src/features/imports/sidebarSync.ts`, `sidebarSync.test.ts`,
  `queries.ts:540-549` (`useSyncImportSource`), `ImportsDataPage.tsx`,
  `ImportsDataPage.test.tsx`,
  `QueueSections.tsx:25-32,46,93,126-131`, `QueueSections.test.tsx`,
  `web/src/app/uiStore.ts:16-34` (`ImportQueuedPrefill`),
  `web/src/features/transactions/TransactionDialog.tsx:630`,
  `web/src/features/inbox/useInbox.ts:49-57`, `useInbox.test.tsx`,
  `SyncProblemsSection.tsx:14-31`, `InboxPage.test.tsx`,
  `web/src/app/layouts/ApplicationLayout.test.tsx` (only if its sync expectations name the
  old storage key), `locales/*.json` (`imports.data_page.sync_all` and two new keys, 11
  files)
- Callers of what changes here, all to be updated in this task so `pnpm exec tsc -b`
  (which compiles the tests) and the existing suites stay green:
  - `ImportQueuedPrefill.pull` is required. Producers: `QueueSections.tsx:46` (from the
    row's source) and `AppleWalletHistoryPage.tsx:86` (`pull: false`). Fixtures that build
    the object, each gaining `pull: false`: `TransactionDialog.test.tsx:960,988,1356`,
    `TransactionDialog.keptKey.test.tsx:157`, `useTransactionForm.test.ts:328,344,353,362`.
    The exact-object assertion at `QueueSections.test.tsx:64` gains `pull: false`
    (`AppleWalletHistoryPage.test.tsx:105` uses `toMatchObject` and needs no change).
  - `notePullSync` takes a source id: `sidebarSync.test.ts:42`, `sidebarSync.ts`.
  - Rendered texts that existing tests assert: `Sync SimpleFIN` at
    `ImportsDataPage.test.tsx:62,68,86` (still true for a SimpleFIN source);
    `Card not mapped` at `QueueSections.test.tsx:59` and `Card amount: …` at
    `TransactionDialog.test.tsx:966,994` (wallet fixtures: unchanged).
  - `provider === 'simplefin'` tests that become `isPullProvider` or a descriptor lookup:
    `useInbox.ts:55`, `SyncProblemsSection.tsx:21`,
    `ImportsDataPage.tsx:40`, `sidebarSync.ts:79`.

**Interfaces:**
- Consumes (already in the tree): `isPullProvider`, `descriptorFor(provider, bridges)`
  (null when the provider is not available), `simplefinDescriptor`
  (`features/imports/providers.ts`); `bridgesQueryOptions()` and
  `useBridges(): { bridges, loaded, confirmed, isError, … }`
  (`features/imports/useBridges.ts`; a bridge is gone only when `confirmed` and absent);
  `credentialBinding(source, keyTag)` (`usePullCredential.ts`);
  `afterPullSync(queryClient, sourceId, binding, result, from)`;
  `useSyncImportSource` with variables `{ sourceId, accessUrl, binding, startDate, endDate? }`;
  `useImportKey()` with the `'error'` state. The server returns a bridge source's
  configured display name as `source.name`.
- Produces:
  ```ts
  // sidebarSync.ts
  export function notePullSync(sourceId: Id, now?: number): void
  export function lastPullSync(sourceId: Id): number
  export function syncPullSourcesIfDue(queryClient: QueryClient, now?: number): Promise<SidebarSyncTotals | null>
  // app/uiStore.ts: ImportQueuedPrefill gains: pull: boolean
  ```
  Storage key per source: `econumo.pullSyncAt.<sourceId>`. The old `econumo.simplefinSyncAt`
  is neither read nor written.

Decisions:
- **Timers.** `notePullSync` always writes an in-memory `Map<Id, number>` and then tries
  `localStorage`; `lastPullSync` is the larger of the two. Without the memory copy, a
  device whose storage throws would start every pass at the same source and, under 429,
  never reach the last one. Every attempt the server answered is noted for its source,
  from any surface: a success (through `afterPullSync`) and a failure other than HTTP 429
  (`useSyncImportSource`'s `onError`, and the sidebar loop).
- `syncPullSourcesIfDue`: returns null unless secure context and online. Candidates:
  sources with a ciphertext whose `descriptorFor(source.provider, bridges)` is non-null,
  the bridge list coming from `queryClient.fetchQuery(bridgesQueryOptions())` (a failed
  list leaves only SimpleFIN's sources). No candidate: null, and no key request. With the
  key locked or missing on this device: null, nothing noted. For each candidate whose last
  attempt is at least `SIDEBAR_SYNC_INTERVAL_MS` old, ordered by last attempt ascending
  (never-attempted first, ties by list order): decrypt (failure → skip, not failed, not
  noted); sync with the binding; note the attempt after the server answered; on HTTP 429
  stop the pass quietly: that source is not noted, not counted as failed, and the rest
  wait for the next pass. Returns null when no source was attempted.
- Data page: one `ActionRow` per connected pull source that has a descriptor (secure
  context only), label `t('imports.data_page.sync_all', { name: descriptor.name })`
  (`Sync SimpleFIN`, `Sync Monobank`), showing `imports.simplefin.sync.running` while that
  source syncs; one sync at a time. A key that is not unlocked, or a credential that does
  not decrypt, opens that source's own page (`descriptor.page`) instead of syncing; the
  spec's "the first eligible source's page" was written for today's single button. The
  result toast is the existing `sync_all_done` with that source's counts; the error toast
  keeps `source.name` as its prefix. A source without a descriptor gets no button, and
  nothing reads `.page` of a null descriptor.
- `imports.data_page.sync_all`: the literal `SimpleFIN` becomes `{name}` in all 11
  catalogues (`en`: `Sync {name}`).
- Inbox: `isSyncProblem` is `isPullProvider(source.provider) && (failed || partial)`; the
  title keeps `source: s.name` (a SimpleFIN source named `Bank` still reads
  `Bank sync failed`); the link goes to the source's own page
  (`descriptorFor(provider, bridges)?.page`, Settings when null).
- **Queue wording** (decided: the spec lists it as the third change SimpleFIN users see,
  and the two English strings below are final). A queued row and the review dialog say
  "card" for every source today.
  For a pull source they use two new keys, added to all 11 catalogues:
  `imports.queue.reason.unmapped_account` (`en`: `Account not mapped`) in `reasonText`, and
  `imports.queue.account_amount` (`en`: `Bank amount: {amount} {currency}`) in
  `TransactionDialog`, chosen by `ImportQueuedPrefill.pull`, which `QueueSections` sets
  from the row's source. The row's Map button takes its label from the same namespace as
  the dialog (`imports.simplefin.accounts.map` for a pull source). Apple Wallet rows keep
  `Card not mapped` and `Card amount: …`. `MapAccountDialog` already picks `ns` by
  `isPullProvider(provider)` (Task 9); its English header is the same string in both namespaces, so
  a header assertion proves nothing.

- [ ] **Step 1: Write failing tests.**
  - `sidebarSync.test.ts` (existing tests adapted to the per-source key; the API module
    stays mocked here, and its explicit `vi.mock('@/api/imports', …)` list at lines 10-14
    gains `getBridgeList`, resolved to `[]` by default). The timers now also live in
    memory, which the suite's `localStorage.clear()` does not reach: give each test its own
    source ids (or export a test-only reset of the in-memory map and call it in
    `beforeEach`). Add
    `syncs SimpleFIN and bridge sources when any pull provider is enabled`;
    `with SimpleFIN off and one bridge listed it still syncs`;
    `with SimpleFIN off and no bridges it does nothing and requests no key`;
    `a source whose bridge is no longer listed is left alone`;
    `takes sources by oldest attempt first` (three sources whose last attempts were 30
    minutes ago, 20 minutes ago and never: the request order is the never-attempted one,
    then the 30-minute-old, then the 20-minute-old);
    `stops quietly on 429 and starts with the left-out sources next time` (second source
    answers 429: third is not requested, totals count no failure, neither is noted; a
    second pass ten minutes later requests the second and third before the first);
    `a failing early source does not starve the later ones` (the first source answers 500
    on every pass and the third 429 on the first pass: the second pass starts with the
    third);
    `more sources than the allowance are all reached within two passes` (twelve sources;
    the mock grants ten syncs per pass and answers 429 after them, and its allowance is
    refilled before the second pass, which runs later than the interval. A 429 that never
    lifts would stop pass two at the same source as pass one and leave the twelfth
    unreachable. After the second pass every source was requested at least once);
    `a source this device cannot decrypt is skipped, not failed, and does not delay the
    others` (Review Focus 5);
    `the old global timer key is ignored` (Review Focus 5: `econumo.simplefinSyncAt` set to
    now → the pass still runs, and the key is not written);
    `with the timer storage throwing it still syncs and still rotates` (Review Focus 5:
    `Storage.prototype.getItem`/`setItem` throw only for keys starting with
    `econumo.pullSyncAt.`; two passes under 429 reach every source);
    `a manual sync that failed counts as that source's attempt, a 429 does not`;
    `a bridge named SimpleFIN and SimpleFIN keep separate timers` (Review Focus 3);
    `a sync from a source's page counts for that source only`.
  - One test through MSW with the real API client (in `ImportsDataPage.test.tsx`):
    `with the timer storage throwing a sync request still carries the bearer token`.
  - `ImportsDataPage.test.tsx`: `one Sync button per connected pull source, named by its
    provider` (`Sync SimpleFIN` for a SimpleFIN source stored as `Bank`, `Sync Monobank`);
    `a button syncs only its source`; `with the key locked a button opens its own source's
    page`; `a source under an old key opens its page instead of syncing`; `a source whose
    bridge is not listed has no button`; `a failed sync's toast starts with the source's
    name`; `no buttons on a plain-http page`.
  - `useInbox.test.tsx` / `InboxPage.test.tsx`: the existing `Bank sync failed` and
    `Bank synced with errors` assertions stay as they are; add `a failed bridge sync is a
    sync problem`; `its link opens the bridge's page and its title uses the source's
    name`; `an Apple Wallet partial run is still not a sync problem`.
  - `QueueSections.test.tsx`: `a pull source's unmapped row reads "Account not mapped" and
    a wallet row "Card not mapped"`; `a pull source's row opens the map dialog for that
    source` (the dialog's submit calls `link-account` with the bridge source's id).
  - `TransactionDialog`'s test: `a queued pull row shows "Bank amount" and a wallet row
    "Card amount"`.
- [ ] **Step 2: Run** (in `web/`) `pnpm vitest run src/features/imports/sidebarSync.test.ts src/features/imports/ImportsDataPage.test.tsx src/features/imports/QueueSections.test.tsx src/features/inbox src/features/transactions`.
  Expected: FAIL.
- [ ] **Step 3: Implement**, edit the 11 catalogues.
- [ ] **Step 4: Run** (in `web/`) `pnpm vitest run src/features/imports src/features/inbox src/features/settings src/features/transactions src/app src/lib/offline-coverage.test.ts src/lib/metrics-coverage.test.ts`,
  `pnpm exec tsc -b`, `pnpm lint`; then from the repo root
  `go test ./internal/test/i18ntest/ -count=1` and
  `git grep -n "=== 'simplefin'\|!== 'simplefin'" web/src` (expected: no match outside
  `providers.ts`, `api/imports.ts` and the onboarding Connect step, a non-goal).
  Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): inbox, sync, queue and data page treat every pull provider alike`.

### Task 12: Docs

**Rules:** commands run from the repo root; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`. Take every name, message and
command output from the code as shipped, not from memory.

**Files:**
- Create: `docs/import-bridges.md`
- Modify: `docs/regression-test-plan.md` (a new section `## 5d. Imports — Bridges` after
  "5c. Imports — Rules" and before "6. Recurring transactions"; the preconditions line
  under "5a. Imports — Apple Wallet", line 1459; fixes inside 5b and the lines
  1462-1468, 1690-1691 that name "Sync SimpleFIN" and the Inbox link), `CLAUDE.md`
  (Configuration; Transaction import: 35 routes, the registry, `claim-setup-token`'s
  provider, bridges, source names; the CLI command list), `docs/full.env.example` (check
  the existing `ECONUMO_IMPORT_BRIDGES` block against the guide)

**Interfaces:**
- Consumes: the shipped behaviour. The wire contract a bridge implements, to be written
  into the guide's author part:
  - Claim: `POST <origin>/claim/<token>` with an empty body and `Content-Length: 0`.
    Econumo trims what the user pasted and path-escapes it once. It reads up to 16 MiB of
    the answer, trims it, and requires an absolute URL with user and password on the
    bridge's configured origin, without query or fragment. 403 = "token rejected"; any
    other non-2xx = "temporarily unavailable".
  - Accounts: `GET <access URL path>/accounts` with `Authorization: Basic` built from the
    access URL's user and password and `Accept: application/json`. Query:
    `balances-only=1` (account list), or `start-date` and `end-date` in Unix seconds, end
    exclusive; the bounds are the user's local midnights, so they rarely fall on UTC
    midnight. 401 or 403 = "reconnect"; any other non-2xx = "temporarily unavailable".
    Redirects are never followed.
  - JSON read:
    `{"errors": [string], "accounts": [{"org": {"name"}, "id", "name", "currency", "balance", "transactions": [{"id", "posted" (Unix seconds), "amount" (signed decimal string, negative = expense), "description", "payee", "pending" (true rows are skipped)}]}]}`.
  - Token: at least 32 characters, all from `[A-Za-z0-9._~-]`, so it is one URL path
    segment that needs no escaping.

`docs/import-bridges.md`, three parts, covering exactly the spec's Docs section:
- Operators: the setting and its rules (host names without underscores); a Compose sidecar
  example with a hyphenated service name
  (`ECONUMO_IMPORT_BRIDGES=Example=http://example-bridge:8192`); `http://` sends the
  bridge's token in clear text over that network; the origin must be dedicated to the
  bridge (the claim path comes from what is pasted); a name stands for one feed (keep
  names stable; when an entry is pointed at a different bank pick a name with a different
  id, `City Bank` and `City-Bank` share one); disconnecting deletes mappings and import
  history in Econumo and revokes nothing at the bridge or the bank; two feeds mapped to
  one account are matched against each other like any two sources; not available in the
  desktop app.
- Bridge authors: the contract above; the claim needs the operator-owned token, accounts
  need the access password the claim returned; the token rule; one instance serves one
  person's feed; account ids stable, no leading, trailing or repeated spaces, unique
  ignoring case; transaction ids stable, no surrounding spaces, unique within an account;
  rows inside the requested dates; responses under 16 MiB; no secrets in any response or
  error text other than the claim's access URL; differences from full SimpleFIN (two
  endpoints, a repeatable claim, `http` allowed); the bare-token and
  standard-setup-token forms.
- Maintenance: `bridge:list`, `bridge:rename`, `bridge:delete` with the two orders the
  commands print, and "rename only the same bridge".

Regression plan. Rewrite the shared preconditions line so it reads: §5a–5c need
`ECONUMO_IMPORT_SIMPLEFIN` unset or `true`; §5d needs two bridges in
`ECONUMO_IMPORT_BRIDGES` and is run once with SimpleFIN on and, for the items marked so,
once with `ECONUMO_IMPORT_SIMPLEFIN=false`. New section `## 5d. Imports — Bridges` (📱 on
every item that has a phone layout): Settings rows; connect with a bare token (first key,
existing key, forgot passphrase with its new sentence); wrong token message naming the
bridge; mapping; sync from the page, the Data page's per-source buttons and the sidebar;
the Inbox sync problem and its link; a queued row reading "Account not mapped" and the
review dialog's "Bank amount"; history and a run opened under another provider's URL;
transaction provenance showing the bridge's name; disconnect; two bridges plus SimpleFIN
with one unlock; bridges with SimpleFIN off (rows, connect, sync; no SimpleFIN row); a
renamed bridge with the same id (new name everywhere after a reload); a removed bridge
(row gone, page returns to Settings, data back when the name returns); the empty setting
(no rows, SimpleFIN unchanged apart from the forgot-passphrase sentence, the key-read
retry and the queue wording); a failed key read offering retry; a failed bridge list
offering retry in Settings; plain-http page; offline; the three CLI commands. Update the
existing 5a/5b items that the queue wording and the forgot-passphrase sentence change.

- [ ] **Step 1: Write `docs/import-bridges.md`.**
- [ ] **Step 2: Update the regression plan and `CLAUDE.md`** (keep `CLAUDE.md` compact:
  one `ECONUMO_IMPORT_BRIDGES` bullet under Configuration, three sentences under
  Transaction import, one line `bridge:list|rename|delete` in the command list).
- [ ] **Step 3: Verify** `make go-lint` (build, vet, gofmt, OpenAPI docs fresh). Expected:
  PASS. `git grep -n "34 routes" CLAUDE.md` returns nothing;
  `grep -c "^## 5d\. Imports — Bridges" docs/regression-test-plan.md` prints 1, and so does
  `grep -c "^## 5c\. Imports — Rules" docs/regression-test-plan.md`.
- [ ] **Step 4: Commit** `docs: import bridges guide, regression plan, CLAUDE.md`.

### Task 13: Example bridge repository

**Rules:** everything here happens in `/home/dmitry/dev/econumo/bridge-example`, its own
repository; commands run from that directory unless a step names the Econumo worktree. Go
needs `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`. Comments only for a
non-obvious why, except that `connector.go` carries the short guidance an author needs to
replace it.

**Files (all new):**
- `go.mod` (`module github.com/econumo/bridge-example`, `go 1.22`, no requirements),
  `connector.go`, `main.go`, `main_test.go`, `connector_test.go`, `Dockerfile`,
  `compose.example.yml`, `.github/workflows/ci.yml`, `README.md`, `LICENSE` (MIT,
  `Copyright (c) 2026 Econumo`), `.gitignore`

**Interfaces:**
- Consumes, the wire contract Econumo's client speaks (this is all of it):
  - Claim: `POST <origin>/claim/<token>` with an empty body and `Content-Length: 0`.
    Econumo trims what the user pasted and path-escapes it once (`url.PathEscape`), so a
    mistyped value may arrive as `%2F`, `%3F`, `%23`, `%20` inside the one segment.
    Econumo reads up to 16 MiB of the answer, trims it, and requires an absolute URL with
    user and password on the bridge's configured origin, without query or fragment. 403 =
    "token rejected"; any other non-2xx = "temporarily unavailable".
  - Accounts: `GET <access URL path>/accounts` with `Authorization: Basic` built from the
    access URL's user and password and `Accept: application/json`. Query:
    `balances-only=1` (account list), or `start-date` and `end-date` in Unix seconds, end
    exclusive. The bounds are the user's local midnights, so they usually fall inside a
    UTC day. 401 or 403 = "reconnect"; any other non-2xx = "temporarily unavailable".
    Redirects are never followed.
  - JSON read:
    `{"errors": [string], "accounts": [{"org": {"name"}, "id", "name", "currency", "balance", "transactions": [{"id", "posted" (Unix seconds), "amount" (signed decimal string, negative = expense), "description", "payee", "pending" (true rows are skipped)}]}]}`.
- Produces:
  ```go
  // connector.go: the only file an author replaces
  type Account struct{ ID, Name, Currency, Balance, Org string }
  type Transaction struct {
      ID                  string
      Posted              time.Time
      Amount              string // signed decimal, negative = money out
      Payee, Description  string
  }
  func ListAccounts(ctx context.Context) ([]Account, error)
  // every row has from <= Posted < to
  func ListTransactions(ctx context.Context, accountID string, from, to time.Time) ([]Transaction, error)
  // main.go
  type settings struct{ token, port string }
  func loadSettings(getenv func(string) string) (settings, error) // BRIDGE_TOKEN, PORT (default "8192")
  func newHandler(token string) http.Handler
  func accessPassword(token string) string // hex(HMAC-SHA256(key = token, message = "bridge-access-v1"))
  ```

Decisions:
- About 300 lines without tests, one package `main`, standard library only, no flags, no
  subcommands, no files written.
- **Token rule.** `loadSettings` refuses to start unless `BRIDGE_TOKEN` matches
  `^[A-Za-z0-9._~-]{32,}$` (URL-unreserved characters, at least 32); the error names the
  rule and never echoes the value. Such a token is one path segment that needs no
  escaping, which is why the bridge compares the decoded segment and a setup token can be
  built by plain concatenation.
- Routes on an `http.ServeMux`: `POST /claim/{token}` and `GET /accounts`; anything else
  404, wrong method 405.
- Claim: constant-time compare of `r.PathValue("token")` with `BRIDGE_TOKEN`; 403 on a
  mismatch; else 200 `text/plain` with
  `<scheme>://bridge:<accessPassword>@<r.Host>`: scheme `https` when `r.TLS != nil` or
  `X-Forwarded-Proto: https`, else `http`; no path. Repeatable.
- Accounts: Basic auth user `bridge`, password compared in constant time with
  `accessPassword(token)`; 403 otherwise. `balances-only=1` returns accounts with empty
  `transactions`. Without it both dates are required (400 when missing or not integers).
  `"errors": []` always present.
- The fictional bank ("Example Bank"): two accounts, `checking` (`Checking`, `USD`) and
  `savings` (`Savings`, `USD`), balances fixed strings. `ListTransactions` is a pure
  function of the bounds. It generates candidates per UTC day touched by the range
  (`checking`: one row at 12:00 UTC, id `checking-YYYYMMDD`, amount and payee picked by
  `day-of-year % 5` from a five-entry table of four expenses and one income; `savings`:
  one row at 12:00 UTC on the 1st of each month, id `savings-YYYYMM01`, amount `100.00`,
  payee `Transfer`) and then keeps exactly the rows with `from <= Posted < to`. The filter
  is on the timestamp, never on the day: Econumo's bounds are local midnights.
- Error bodies are fixed strings (`forbidden`, `bad request`); nothing derived from the
  token or the request.
- `Dockerfile`: `golang:1.22-alpine` build stage, `CGO_ENABLED=0`, final
  `gcr.io/distroless/static`, `EXPOSE 8192`.
- `compose.example.yml`: service `econumo` with
  `image: ${ECONUMO_IMAGE:?set ECONUMO_IMAGE to an Econumo image that supports import bridges}`
  under a comment saying bridges need an Econumo release that contains
  `ECONUMO_IMPORT_BRIDGES` and that no published release does yet (name the first one
  here when it exists); environment `DATABASE_URL=sqlite:///app/var/db/db.sqlite` and
  `ECONUMO_IMPORT_BRIDGES=Example=http://bridge:8192`; ports `8181:80` (the image listens
  on 80); a named volume on `/app/var/db`. Service `bridge`: `build: .`,
  `BRIDGE_TOKEN: ${BRIDGE_TOKEN:?set BRIDGE_TOKEN}`. The file does not use `:latest`.
- `ci.yml`: on push and pull request, `actions/setup-go` with `go-version-file: go.mod`,
  `go vet ./...`, `go test ./...`.
- README sections, in order: what a bridge is; quick start (generate a token with
  `openssl rand -hex 32`, run, set `ECONUMO_IMPORT_BRIDGES`, paste the token in Econumo;
  the Compose example and its `ECONUMO_IMAGE`); writing a connector (replace
  `connector.go`, keep `main.go`; filter rows by timestamp); the protocol rules (the
  contract above plus: one instance serves one person's feed; account ids stable, no
  leading, trailing or repeated spaces, unique ignoring case; transaction ids stable, no
  surrounding spaces, unique within an account; rows inside the requested bounds;
  responses under 16 MiB; no secrets in any response or error text other than the claim's
  access URL; the token rule); making a standard setup token for other SimpleFIN clients
  (`printf '%s' "https://host/claim/$BRIDGE_TOKEN" | base64`, valid as written because
  the token rule leaves nothing to escape); security notes (one bridge = one feed = one
  operator-owned token; changing `BRIDGE_TOKEN` cuts every connection off; `http://`
  exposes the token on that network; a TLS-terminating proxy must send
  `X-Forwarded-Proto`; a second person's bank is a second instance with its own entry);
  Community bridges (empty list, "open a pull request").

- [ ] **Step 1: `git init`** the directory (branch `main`) and write `go.mod`.
- [ ] **Step 2: Write failing tests.** `main_test.go` (`httptest`, token
  `0123456789abcdef0123456789abcdef` unless stated):
  `TestLoadSettings` (a missing token → an error; 31 characters, 40 characters with a
  `/`, with a space, with `+`, with `=` → an error whose text does not contain the value,
  an assertion that would be empty for the missing token; 32 hex characters ok;
  `Ab0._~-Ab0._~-Ab0._~-Ab0._~-Ab0._~-` ok; `PORT` default `8192`);
  `TestClaim_ReturnsAccessURLForTheRequestHost` (`Host: bridge:8192` → body
  `http://bridge:<accessPassword>@bridge:8192`); `TestClaim_HTTPSBehindProxy`
  (`X-Forwarded-Proto: https` → `https://…`); `TestClaim_WrongToken` (403, body
  `forbidden`); `TestClaim_IsRepeatable`;
  `TestClaim_TokenWithEveryAllowedPunctuation` (Review Focus 1: a server whose token is
  `Ab0._~-Ab0._~-Ab0._~-Ab0._~-Ab0._~-` accepts `POST /claim/<token>` written as is);
  `TestClaim_EscapedGarbageIsRejected` (Review Focus 1: `POST /claim/` +
  `url.PathEscape("a/b+c=d?e#f g")` → 403, not 404 and not a panic); `TestClaim_GetIs405`;
  `TestAccessPassword_IsNotTheToken` (differs from the token, 64 hex characters, stable);
  `TestAccounts_WrongCredential` (no header, wrong user, wrong password → 403);
  `TestAccounts_BalancesOnly` (two accounts, each `transactions` empty, `errors` is `[]`);
  `TestAccounts_BoundsAreTimestamps` (`start-date` = 2026-03-01T05:00Z and `end-date` =
  2026-03-03T05:00Z, the local midnights of a UTC-5 user → `checking-20260301`,
  `checking-20260302`, `savings-20260301`, and no `20260303`; with `start-date` =
  2026-03-01T13:00Z the row posted at 12:00Z that day is absent; with `end-date` exactly
  2026-03-02T12:00Z the row posted at that instant is absent, one second later it is
  present); `TestAccounts_MissingDates` (400); `TestAccounts_ResponseShape` (decodes into
  the JSON shape above; every `posted` satisfies `start <= posted < end`; every `amount`
  matches `^-?[0-9]+\.[0-9]{2}$`; `pending` false); `TestUnknownPath` (404).
  `connector_test.go`: `TestListTransactions_Deterministic` (two calls equal);
  `TestListTransactions_IDsUniqueAndStable` (a 400-day range: unique ids per account; a
  sub-range returns the same rows for its span);
  `TestListTransactions_RowsAreInsideTheBounds` (bounds at odd hours);
  `TestListAccounts_IDsAreClean` (no leading, trailing or repeated spaces, unique ignoring
  case).
- [ ] **Step 3: Run** `go test ./...`. Expected: FAIL (undefined).
- [ ] **Step 4: Implement** `connector.go` and `main.go`.
- [ ] **Step 5: Run** `go vet ./... && go test ./... -count=1`. Expected: PASS. Run
  `wc -l connector.go main.go`: about 300 lines together.
- [ ] **Step 6: Write** `Dockerfile`, `compose.example.yml`, `ci.yml`, `README.md`,
  `LICENSE`, `.gitignore`. Verify `docker build -t bridge-example .` succeeds.
- [ ] **Step 7: Run the Compose example.** Build an Econumo image from the branch, in the
  Econumo worktree: `docker build -f deployment/docker/Dockerfile -t econumo:bridges .`
  Every `docker compose` command parses the file's required `${…:?…}` expressions again
  (`up`, `exec` and `down` alike), and variables do not carry from one command to the
  next here, so write both to a file outside the repository, once and without printing
  the token: `<scratch>/compose.env` with `ECONUMO_IMAGE=econumo:bridges` and
  `BRIDGE_TOKEN=` followed by `openssl rand -hex 32`'s output, and pass
  `--env-file <scratch>/compose.env` to every command of this step:
  `docker compose --env-file <scratch>/compose.env -f compose.example.yml up -d --build`.
  Check `curl -fsS localhost:8181/health`, then that Econumo reaches the bridge by its
  service name: create a user
  (`docker compose --env-file <scratch>/compose.env -f compose.example.yml exec econumo /app/econumo user:create "Demo" demo@example.test secret123`),
  sign in through the API and `GET /api/v1/import/get-bridge-list` returns `Example`;
  `claim-setup-token` with `provider: bridge:example` and the token returns an access URL
  on `bridge:8192`. Then `docker compose --env-file <scratch>/compose.env -f compose.example.yml down -v`. If port 8181 is
  taken on this machine, map another host port for the check only.
- [ ] **Step 8: Commit** `Example import bridge for Econumo`, then create the private
  repository and push: `gh repo create econumo/bridge-example --private --source . --push`.
  If `gh` refuses (no permission to create in the organization), stop and report: Dmitry
  creates it, and this deliverable stays open until the repository is pushed and its CI
  run is green. Otherwise wait for the CI run to pass.

### Task 14: End-to-end acceptance with two example bridges

**Rules:** nothing is committed in either repository (screenshots and logs go to the
session scratchpad, referred to below as `<scratch>`). Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`. Tokens stay in shell
variables and are never printed. Stop servers by pid and working directory, never with
`pgrep -f`.

**Files:** none.

**Interfaces:**
- Consumes: this branch's binary with the embedded SPA (built in the Econumo worktree);
  the example bridge binary (built in `/home/dmitry/dev/econumo/bridge-example`), which
  needs `BRIDGE_TOKEN` (32+ characters from `[A-Za-z0-9._~-]`) and `PORT`.

What this run proves and what it does not: it checks behaviour a person can see, for two
bridges at once. It does not prove that Econumo contacts no other host: that guarantee
comes from the client's dial-hook and transport tests (the pinned-origin tests in
`internal/imports/simplefin`), and a process-wide "no other host" claim would be false
anyway, since Econumo polls its release feed at boot. Do not report on it from logs.

- [ ] **Step 1: Build.** In the Econumo worktree: `make web-install web-bundle`, then
  `CGO_ENABLED=0 go build -o <scratch>/demo/econumo ./cmd/econumo`. In
  `/home/dmitry/dev/econumo/bridge-example`: `go build -o <scratch>/demo/bridge .`
- [ ] **Step 2: Start two bridges** from `<scratch>/demo` (detached with `setsid nohup`,
  two distinct tokens from `openssl rand -hex 32`): `PORT=8292` and `PORT=8293`. Port 8192
  is taken by another demo on this machine. Check both with a `curl` claim.
- [ ] **Step 3: Start Econumo** from `<scratch>/demo`. The binary loads a `.env` file from
  its working directory (`cmd/econumo/main.go:137`), and variables do not carry from one
  command to the next here, so the settings go into `<scratch>/demo/.env` and every later
  `./econumo` command (serve, `user:create`, the `bridge:*` commands, each restart) is run
  from that directory; changing the setting means editing that file. `.env` holds
  `DATABASE_URL=sqlite://<scratch>/demo/db.sqlite`, `PORT=8281`,
  `ECONUMO_IMPORT_BRIDGES="Example One=http://localhost:8292,Example Two=http://127.0.0.1:8293"`,
  SimpleFIN left on. After `curl localhost:8281/health` answers, create the user:
  `./econumo user:create "Demo" demo@example.test secret123`.
- [ ] **Step 4: Drive a real browser** (the `debugging-in-browser` skill; Playwright is
  installed) at `http://localhost:8281` (a secure context), desktop 1280×800 and phone
  390×844. Sign in, create two accounts (USD), then verify and screenshot each state:
  1. Settings lists `SimpleFIN`, `Example One`, `Example Two` in that order.
  2. `Example One`: the connect form shows the bridge token help and both passphrase
     fields; a wrong token shows `Example One rejected this setup token…`; the right token
     with a new passphrase connects and lists `Checking` and `Savings`.
  3. Map `Checking` to the first account; Sync now imports rows; the run summary, the
     history list and a run's page show them; an imported transaction's details name
     `Example One`.
  4. `Example Two`: no passphrase is asked for (one unlock serves all); connect with its
     own token; map `Checking` to the second account and sync; its history list and a
     run's page show its rows.
  5. Leave `Savings` unmapped on one bridge and sync: the Inbox row reads
     `Account not mapped`.
  6. Settings → Import & export shows `Sync Example One` and `Sync Example Two`; each
     syncs its own source. The sidebar sync button runs without error.
  7. Open `Example One`'s run id under `/settings/bridges/example-two/history/<id>`: it
     redirects to `Example One`'s URL, and the other way round. `/settings/bridges/nope`
     returns to Settings.
  8. Disconnect `Example Two`: its page returns to the connect form, its mappings and
     history are gone, the imported transactions remain on the account, `Example One` is
     untouched. Then disconnect `Example One` and check the same for it.
  9. Reconnect `Example One` (the existing passphrase is only unlocked, never re-created),
     map and sync again: this connection is what Step 5's commands work on.
  10. SimpleFIN's page still reads as before (title, intro, the link to SimpleFIN Bridge).
- [ ] **Step 5: CLI.** Every command here and in Step 7 runs from `<scratch>/demo`, so it
  reads the same `.env`; "change the setting" means editing that file. Stop Econumo;
  `bridge:list` shows both configured with their
  counts (1 and 0); run `bridge:rename "Example One" "Example Bank With A Very Long Nm"`
  (32 characters), change the setting to that name, start: the connection, mappings and
  history are under the new name, and the imported transactions' details show it.
- [ ] **Step 6: UI review with the long name.** At both sizes, screenshot the Settings
  row, the page title, the `Sync …` row, the Inbox sync-problem row (stop that bridge and
  sync once to produce one) and a transaction's import details: the name must truncate or
  wrap inside its row, never overflow, at 390 px in particular. Collect every screenshot
  of Steps 4-6 with a one-line caption. Report any defect as a fix task before the PR is
  marked ready.
- [ ] **Step 7: CLI delete.** Stop Econumo; remove the long-named entry from the setting;
  `bridge:delete "Example Bank With A Very Long Nm"` prints the count and the order and
  changes nothing; with `--force` it deletes; start: the row is gone, the imported
  transactions remain, and their revision-driven reload in the browser shows no import
  badge left behind.
- [ ] **Step 8: Stop** the three processes and report: each of connect, mapping, sync,
  history and disconnect, for each of the two bridges, as passed or failed, plus rename
  and delete, with the screenshot paths (complete absolute paths).

After the last task: push `feature/import-bridges`, open a draft PR (body mentions
`@dmtrkzntsv`), wait for CI (`make test`, the engine-compare and upgrade suites, the full
vitest run) to be green, run the `agent-review` skill and address its findings, then mark
the PR ready.

---

## Open points

1. **Transaction provenance of a removed bridge shows the stored name.** The server
   substitutes the configured name wherever a result carries a source name
   (`internal/imports/service.go:282`, `internal/imports/queue.go:319`); those are the only
   two. For a source whose bridge is no longer in the setting there is no configured name,
   so the provenance line keeps the name stored at connect or at the last `bridge:rename`.
   No result was found where the substitution is impractical.
2. **Connect order.** The spec says "claim the setup token first". Task 10 checks the
   passphrase of an existing key locally (`unlockKey`, no request) before the claim, so a
   mistyped passphrase does not spend a one-time SimpleFIN token; everything the spec
   orders (claim, then key replacement, then save) is unchanged. Task 10 also stops
   replacing the device key before the server has acknowledged the new one
   (`web/src/lib/importCrypto.ts:209-214` does that today), which the retry rule needs.
3. **Creating `econumo/bridge-example` on GitHub** needs organization rights; Task 13 stops
   and reports if `gh repo create` is refused. Local two-bridge acceptance (Task 14) can
   still run; the repository deliverable stays open until it is pushed and its CI is green.
4. **The Compose example has no published image to point at.** No Econumo release contains
   this feature yet (`docker-compose.yml:10` in this repository uses `:latest`), so the
   example takes the image from `ECONUMO_IMAGE` and says so. Its comment should name the
   first release with bridges once that release exists.

---

## Amendments (third review round)

These override the task text above where they differ. Each is handed to the task's implementer with its brief.

- **Task 2 (applied as a fix round):** `fetch` appends `/accounts` while keeping the access URL's escaped path (`/feed%2Fone` is requested as `/feed%2Fone/accounts`), for SimpleFIN and bridges alike. Request URLs built from the configured origin leave out the scheme's default port, so `Host` is `h`, not `h:80`.
- **Task 7:** the CLI trims `<old>`, `<new>` and `<name>` before deriving ids and before storing the new display name, exactly as the config parser trims names.
- **Task 8:**
  - `getBridgeList(apiBase)` sends nothing when the app's current API base differs from `apiBase` at the moment the request would run (the query is cancelled, not failed), so a request built for one server never carries a session of another.
  - The bridge-list read retries a failure without an HTTP response at most twice and then reports `isError`, so Retry appears while the browser is online and the server is unreachable. (Task 10 does the same for the credential-key read.)
  - The compile-only `@ts-expect-error` helper is referenced with `void checkProviderType` so `noUnusedLocals` passes.
- **Task 9:**
  - When the cached list contains the open bridge and a refresh fails, the page stays mounted (form input kept) and shows the error row with Retry beside it.
  - A run whose provider has no descriptor (SimpleFIN switched off, a removed bridge) redirects to Settings.
  - A bridge's heading uses the current descriptor's name; SimpleFIN keeps the stored source name.
- **Task 10:** the credential-key read is bounded the same way as the bridge list (two retries on no-response failures, then the error state with Retry).
- **Task 11:** Inbox rows and sync-error toasts name a bridge by its current descriptor; SimpleFIN keeps the stored source name. A locked key sends the user to the page of the source whose button was pressed (the spec is aligned to this).

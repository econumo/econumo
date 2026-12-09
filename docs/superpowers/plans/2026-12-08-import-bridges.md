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

## Global Constraints

- Setting `ECONUMO_IMPORT_BRIDGES`, empty by default: comma-separated `Name=URL`. Split on
  `,`, then on the first `=`; spaces around name and URL trimmed. An empty entry (doubled or
  trailing comma) fails boot. At most 10 entries. A whitespace-only value is the empty
  setting.
- Name: 1-32 characters, ASCII letters, digits, spaces and dashes, starting with a letter or
  digit (`^[A-Za-z0-9][A-Za-z0-9 -]{0,31}$`). Shown as written.
- Id: the name lowercased with spaces turned into dashes; matches `^[a-z0-9][a-z0-9-]{0,31}$`.
  Ids are unique in the setting. Request validation uses the same regex.
- URL: scheme `http` or `https`; host a DNS name or IP literal (no trailing dot, no IPv6
  zone); optional port 1-65535; no user, password, query or fragment; path empty or `/`.
  DNS labels may contain `_` (Compose service names). Two entries may not share an origin.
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
- Comments: only non-obvious why. Leave Swagger `// @…` blocks intact; regenerate the
  OpenAPI docs with `make swagger` whenever a handler block or a request/result DTO changes
  (`make go-test` fails on stale docs).
- Goldens only via `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, then inspect the
  diff. SimpleFIN's existing goldens must not change.
- Go: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1` first. PostgreSQL-only tests
  carry `//go:build enginecompare` and run in CI. Frontend: `cd web`, then
  `pnpm vitest run <file>`, `pnpm lint`, `pnpm exec tsc -b`.
- Local verification is narrow (the touched Go packages, the named vitest files, the
  typecheck); `make test` and the full vitest suite run in CI on the PR.
- Non-goals stay untouched: onboarding Connect step, desktop mode config, SimpleFIN's own
  network rules, the 16 MiB body cap, several connections per bridge per user.

## Review Focus

1. A bare bridge token that is also valid Base64 (a 32-character hex string, a Base64
   secret) or that contains `/`, `+`, `=`, `?`, `#` or a space is claimed at
   `<origin>/claim/<escaped token>` and reaches the bridge byte for byte; it is never taken
   for a setup token. Tests in Task 2 (client) and Task 13 (example bridge).
2. `claim-setup-token` with a provider that is malformed (`bridge:`, `bridge:UPPER`), a push
   provider (`apple-wallet`), or a well-formed bridge that is not configured answers
   `import.provider_unsupported` and sends nothing anywhere. Tests in Task 4.
3. A bridge the operator named `SimpleFIN` (provider `bridge:simplefin`) next to the real
   SimpleFIN: two independent connections, two Settings rows, neither one's routes, sync
   timer or stored source reaches the other. Tests in Task 6 (server) and Task 9 (SPA).
4. A bridge list cached from an earlier visit (persisted query cache) after the operator
   removed or renamed the bridge, or after the app was pointed at another server: the stale
   row disappears on the next successful read, an open page of it returns to Settings, and a
   list fetched from one API address is never shown for another. Tests in Tasks 8 and 9.
5. Sidebar sync after the upgrade and under partial failure: the old global timer key
   `econumo.simplefinSyncAt` is ignored; a source whose credential this device cannot decrypt
   is skipped without counting as failed and without delaying the others; no `localStorage`
   still syncs. Tests in Task 11.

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

Frontend (`web/src`):
- `api/dto/imports.ts`, `api/imports.ts`, `app/{queryKeys.ts,router-pages.ts,routes.tsx}`.
- `features/imports/providers.ts` (new), `useBridges.ts` (new), `usePullCredential.ts` (new),
  `PullProviderRoute.tsx` (new).
- Renames (git mv, one implementation): `SimpleFINPage.tsx` → `PullSourcePage.tsx`,
  `SimpleFINConnect.tsx` → `PullSourceConnect.tsx`, `SimpleFINUnlock.tsx` →
  `PullSourceUnlock.tsx`, `SimpleFINHistoryPage.tsx` → `PullSourceHistoryPage.tsx`,
  `SimpleFINPage.test.tsx` → `PullSourcePage.test.tsx`. `ImportRunPage.tsx` keeps its name.
- `features/imports/{useImportKey.ts,sidebarSync.ts,ImportsDataPage.tsx,ImportCards.tsx,MapAccountDialog.tsx,queries.ts}`,
  `features/inbox/{useInbox.ts,SyncProblemsSection.tsx}`, `features/settings/SettingsPage.tsx`,
  `lib/metrics.ts`, `locales/*.json`.

Docs: `docs/import-bridges.md` (new), `docs/full.env.example`, `docs/regression-test-plan.md`,
`CLAUDE.md`. Example bridge: `/home/dmitry/dev/econumo/bridge-example` (its own repository).

**Why the suggested i18n task is gone:** `TestPlaceholderParity` forces all 11 catalogues to
change together, and a `{name}` with no value renders literally, so each string changes in
the task that starts passing `name` to it: the three `errors.import.*` strings in Task 4,
the `imports.simplefin.*` strings and `connect.token_help_bridge` in Task 9, the
forgot-passphrase sentence in Task 10, `imports.data_page.sync_all` in Task 11.

**Why the screens task is split in two:** Task 9 is a behaviour-preserving generalization
(SimpleFIN renders as before, bridges get the same screens); Task 10 changes behaviour
(claim order, key-read error state, what the page keeps in memory). A reviewer can accept
one and reject the other, and a regression in SimpleFIN's flow points at one of them.

---

### Task 1: Bridge names, ids, origins and the setting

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
  host, a port outside 1-65535 or another scheme. `ParseBridgeOrigin` is `BridgeOriginOf`
  plus: no userinfo, no query (`RawQuery`/`ForceQuery`), no fragment, path `""` or `"/"`.
  IPv4-mapped IPv6 literals are unmapped before comparing.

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
    `http://127.0.0.1`; `http://my_bridge:8192` parses.
  - `TestParseBridgeOrigin_Rejects`: `ftp://h`, `h:8192` (no scheme), `http://`,
    `http://h.` (trailing dot), `http://[fe80::1%25eth0]`, `http://h:0`, `http://h:65536`,
    `http://u@h`, `http://u:p@h`, `http://h/x`, `http://h?x=1`, `http://h/#f`,
    `http://h/?`. For `http://u:secret@h` assert the error text contains neither `secret`
    nor `h`.
  - `TestBridgeOrigin_BaseURL`: `{http bridge 8192}`→`http://bridge:8192`;
    `{https ::1 443}`→`https://[::1]:443`.
- [ ] **Step 2: Run** `go test ./internal/model/ -run 'ImportBridge|BridgeOrigin' -count=1`.
  Expected: FAIL (undefined).
- [ ] **Step 3: Implement `import_bridge.go`.** Parse with `net/url` and `net/netip`; a host
  that `netip.ParseAddr` rejects must match
  `^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?)*$` after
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
  private addresses allowed because the operator chose them, pointer to
  `docs/import-bridges.md`) and `#ECONUMO_IMPORT_BRIDGES=Monobank=http://localhost:8192`.
- [ ] **Step 9: Run** `go test ./internal/config/ ./internal/model/ -count=1`. Expected: PASS.
- [ ] **Step 10: Commit** `feat: ECONUMO_IMPORT_BRIDGES setting and bridge origin`.

### Task 2: SimpleFIN client: pinned origin, own transport, bare token

**Files:**
- Modify: `internal/imports/simplefin/client.go:26-59` (`Options`, `Client`, `New`),
  `:167-197` (`ClaimSetupToken`), `:218-252` (`decodeSetupToken`, `schemeOK`,
  `splitAccessURL`)
- Create: `internal/imports/simplefin/bridge_test.go`
- Test (existing, must stay green untouched): `client_test.go`, `guard_test.go`

**Interfaces:**
- Consumes: `model.BridgeOrigin`, `model.BridgeOriginOf`, `(BridgeOrigin).BaseURL` (Task 1).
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
- **Claim URL for a bridge.** Decode as today (std, then raw Base64). The value "decodes to
  a URL" when the decoded bytes are valid UTF-8 and `url.Parse` gives a non-empty scheme
  and host. Then it is a setup token: accepted only when `BridgeOriginOf(u) == *Origin`,
  `u.User == nil` and it has no fragment; otherwise `imports.ErrSetupTokenRejected` with no
  request. Any other value is a bare token: the claim URL is
  `Origin.BaseURL() + "/claim/" + url.PathEscape(token)`.
- **Access URL for a bridge** (the claim's answer and every list/sync): today's checks plus
  `BridgeOriginOf(u) == *Origin`, no query (`RawQuery == "" && !ForceQuery`), no fragment;
  otherwise `imports.ErrCredentialInvalid` before any request (the claim path maps that to
  `ErrProviderUnavailable`, as line 193-195 does today).
- **SimpleFIN instance**: unchanged, except that an injected `Client` is copied and its
  `CheckRedirect` replaced by the refusing one (never mutate the caller's client).
- No per-provider branch in `fetch`, the status mapping or the parser: the two instances
  differ only in `claimURL`/`splitAccessURL` policy and the transport.

- [ ] **Step 1: Write failing tests** in `bridge_test.go`. Helper: `newBridge(t, origin
  string, dial)` and a recording dial hook that counts connections per `addr` and connects
  them to an `httptest.Server`.
  - `TestBridge_BareTokenClaimedAtOwnClaimPath`: token `tok-123` → one `POST` with path
    `/claim/tok-123`, empty body, `Content-Length: 0`; the answer
    `http://bridge:pw@<origin host:port>` is returned.
  - `TestBridge_BareTokenThatIsValidBase64` (Review Focus 1): the 32-character hex token
    `0123456789abcdef0123456789abcdef` and `c2VjcmV0LXRva2VuLXZhbHVlLTEyMzQ1Njc4OTA=` are
    each claimed at `/claim/<token>`, not rejected.
  - `TestBridge_BareTokenIsEscaped` (Review Focus 1): for `a/b+c=d?e#f g` the server sees
    `r.URL.EscapedPath() == "/claim/" + url.PathEscape(token)` and the unescaped last
    segment equals the token.
  - `TestBridge_StandardSetupTokenOnOrigin`: Base64 of `<origin>/claim/abc` → one POST there.
  - `TestBridge_OffOriginSetupTokenSendsNothing`: Base64 of `http://other.example/claim/x`,
    of `https://<origin host>/claim/x` (scheme differs), of `<origin>:1/claim/x`, of
    `http://u:p@<origin host:port>/claim/x`, of `<origin>/claim/x#f` → each
    `ErrSetupTokenRejected`, zero dials.
  - `TestBridge_OffOriginClaimAnswer`: the bridge answers `http://u:p@other.example/` → one
    POST to the bridge, zero dials to `other.example`, `ErrProviderUnavailable`.
  - `TestBridge_AccessURLMustBeOnOrigin`: `ListAccounts` and `FetchTransactions` with an
    off-origin URL, a URL with `?x=1`, with `#f` → `ErrCredentialInvalid`, zero dials.
  - `TestBridge_OriginTableOnRequests`: configured `http://Bridge.Local:8192`; access URLs
    `http://u:p@bridge.local:8192`, `http://u:p@BRIDGE.LOCAL:8192/` accepted (dial `addr`
    is `bridge.local:8192` case-insensitively); configured `http://h` accepts
    `http://u:p@h:80`; configured `http://[::1]:8192` accepts
    `http://u:p@[0:0:0:0:0:0:0:1]:8192`.
  - `TestBridge_HTTPAndPrivateAddressWork`: an `httptest` server on `127.0.0.1` over plain
    http, origin = its URL, no dial hook → `ListAccounts` succeeds; a second private
    address not equal to the origin is refused with zero dials.
  - `TestBridge_RedirectsRefused`: the bridge answers 302 to another host on claim and on
    accounts → `ErrProviderUnavailable`, zero dials to the target.
  - `TestBridge_NoEnvironmentProxy`: `t.Setenv("HTTP_PROXY", <a recording server>)` (and
    `HTTPS_PROXY`), the request goes straight to the bridge and the proxy sees nothing.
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

### Task 3: Enabled-provider registry

**Files:**
- Modify: `internal/imports/service.go:33,45-67` (drop `disabled`, `DisableProvider`),
  `internal/imports/provider.go:69-91`, `internal/imports/source.go:14`,
  `internal/imports/credential.go:21,74-85` (`pullSource`),
  `internal/imports/ingest.go:201-208` (`requireEnabled`),
  `internal/imports/accountlink.go` (`LinkAccount`, right after its `ownedSource`),
  `internal/server/services.go:533-547`, `internal/server/server.go:48-51` (seam comment)
- Modify (tests): `internal/imports/ingest_test.go:447-450` (`registerParsers`),
  `internal/imports/api/harness_test.go:246-249`,
  `internal/imports/link_lock_pgsql_test.go:77-78`,
  `internal/test/wipetest/import_lock_pgsql_test.go:253`
- Test: `internal/imports/source_test.go`, `internal/server/transaction_import_test.go`

**Interfaces:**
- Produces:
  ```go
  // EnableProvider marks the provider as switched on and registers its parser.
  // displayName is what coded errors show as {name}.
  func (s *Service) EnableProvider(name, displayName string, parser EventParser)
  func (s *Service) RegisterProvider(name string, p Provider) // unchanged: the pull client
  func (s *Service) providerEnabled(name string) bool
  func (s *Service) providerName(name string) string          // display name, "" when not enabled
  ```
  `RegisterParser` and `DisableProvider` are removed. A provider is enabled only through
  `EnableProvider`; an unknown provider is not enabled. (`model.ImportProviderCSV` is a
  constant nothing stores or reads, so no existing source loses its provider.)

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
`ClaimSetupToken` moves in Task 4.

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
with `type importPullProvider struct{ name, displayName string; options simplefin.Options }`
and `func importPullProviders(cfg config.Config) []importPullProvider` in `services.go`
returning SimpleFIN (unless `SimpleFINDisabled`,
`options: {AllowPrivateHosts: cfg.ImportAllowPrivateHosts}`); Task 6 appends the bridges. A
seam entry now only replaces the client of an enabled provider; an entry for a provider
that is not enabled is ignored (update the `Seams.ImportProviders` comment).

- [ ] **Step 1: Write failing tests.**
  - `internal/imports/source_test.go`: `TestProviderRegistry_UnknownProviderIsNotEnabled` —
    a service with only `apple-wallet` enabled and a seeded `simplefin` source with a queued
    link: `CreateSource{provider: simplefin}` → validation field error code
    `import.provider_unsupported`; `GetSourceList` and `GetQueuedEventList` omit it;
    `RetryEvent`, `ReimportLink`, `ImportQueuedEvent`, `LinkAccount`,
    `ListExternalAccounts`, `Sync` each → `MsgCode == errs.CodeImportProviderUnsupported`;
    the source and link rows are still in the table afterwards.
  - same file: `TestProviderRegistry_EnabledWithoutClientIsRefusedOnPull` — `simplefin`
    enabled, no `RegisterProvider` → `ListExternalAccounts` is `provider_unsupported`.
  - `internal/server/transaction_import_test.go`:
    `TestImportProviders_SeamCannotEnableDisabledSimpleFIN` — `SimpleFINDisabled` with
    `Seams.ImportProviders{simplefin: stub}`: `create-source` for `simplefin` is still
    refused and a seeded simplefin source stays hidden. Add the `stubPull` type here
    (implements `imports.Provider` and `imports.SetupTokenClaimer`; fields
    `claims, lists, syncs int`; returns one account `ACT-1` and no rows); Task 6 reuses it.
- [ ] **Step 2: Run** `go test ./internal/imports/ -run ProviderRegistry -count=1`.
  Expected: FAIL (`EnableProvider` undefined).
- [ ] **Step 3: Implement** the registry (`enabled map[string]string`, name → display
  name), move the callers, rewrite the wiring, fix the test helpers.
- [ ] **Step 4: Run** `go test ./internal/imports/... ./internal/server/ -count=1` and
  `go vet -tags enginecompare ./internal/imports/ ./internal/test/wipetest/ ./internal/server/`.
  Expected: PASS; vet compiles the PostgreSQL-only files.
- [ ] **Step 5: Commit** `refactor: imports enables providers through a positive registry`.

### Task 4: Claim takes a provider; errors name the provider

**Files:**
- Modify: `internal/model/imports_dto.go:75-103` (`CreateImportSourceRequest.Validate`,
  `ClaimSetupTokenRequest`), `internal/imports/credential.go:15-45` (`ClaimSetupToken`,
  `mapProviderErr`), `internal/imports/sync.go:64` and `credential.go:94` (callers of
  `mapProviderErr`), `internal/shared/errs/errs.go:70-80` (`AccessDeniedError`),
  `internal/web/httpx/errors.go:50`, `internal/imports/api/credential.go:16-33` (Swagger
  block), `locales/*.json` (three `errors.import.*` strings, 11 files),
  `internal/web/apidoc/docs/*` (regenerated)
- Test: `internal/model/imports_dto_test.go`, `internal/imports/credential_test.go`,
  `internal/imports/api/credential_test.go`, `internal/web/httpx/errors_test.go`

**Interfaces:**
- Consumes: `EnableProvider`, `providerEnabled`, `providerName` (Task 3);
  `model.ImportBridgeProviderID` (Task 1).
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
  errors. `httpx.WriteError` passes `v.Params` on the 403 branch.

Catalogue change, all 11 files, the same mechanical replacement of the literal `SimpleFIN`
by `{name}` in `errors.import.setup_token_rejected`, `provider_unavailable`,
`access_url_invalid` (so "SimpleFIN Bridge" becomes "{name} Bridge", "SimpleFIN-Verbindung"
becomes "{name}-Verbindung"). `en` becomes:
- `{name} rejected this setup token. It may have been used already; create a new one in {name} Bridge.`
- `{name} could not be reached. Try again in a few minutes.`
- `The saved {name} connection is not valid. Reconnect {name} with a new setup token.`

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
    `TestClaimSetupToken_RefusedProviderSendsNothing` (Review Focus 2): `simplefin` not
    enabled with provider omitted; `bridge:citybank` not enabled; `apple-wallet` enabled →
    each `MsgCode == import.provider_unsupported` and every registered claimer's call count
    stays 0;
    `TestProviderErrors_CarryTheDisplayName`: with `bridge:monobank` enabled as `Monobank`,
    a claimer returning `ErrSetupTokenRejected` → `AccessDeniedError` with
    `Params["name"] == "Monobank"`; `ListExternalAccounts` with `ErrCredentialInvalid` and
    `Sync` with `ErrProviderUnavailable` → `MsgParams["name"] == "Monobank"`; with
    `simplefin` → `"SimpleFIN"`.
  - `api/credential_test.go`: `TestClaimSetupToken_MessageNamesTheProvider` — through the
    HTTP handler, SimpleFIN's 403 message is byte-identical to today's `en` text
    (`SimpleFIN rejected this setup token. It may have been used already; create a new one in SimpleFIN Bridge.`),
    a bridge enabled as `Monobank` reads `Monobank rejected … in Monobank Bridge.`; with
    `Accept-Language: de` the SimpleFIN message equals today's German string.
  - `httpx/errors_test.go`: `TestWriteError_AccessDeniedParams` — a coded
    `AccessDeniedError` with `Params` renders the interpolated catalogue text.
- [ ] **Step 2: Run** `go test ./internal/model/ ./internal/imports/... ./internal/web/httpx/ -run 'ClaimSetupToken|CreateImportSourceRequest_Bridge|ProviderErrors|AccessDeniedParams' -count=1`.
  Expected: FAIL.
- [ ] **Step 3: Implement.** `ClaimSetupToken` keeps `countAttempt` first, then resolves the
  provider (`""` → `simplefin`), requires `providerEnabled` and a `SetupTokenClaimer`, else
  `import.provider_unsupported`. Update the Swagger block (summary "Claim a setup token",
  the `provider` field, bridges) and run `make swagger`.
- [ ] **Step 4: Edit the 11 catalogues.** Then run
  `go test ./internal/test/i18ntest/ ./internal/test/apiparity/ -count=1`. Expected: PASS
  with zero golden diff (SimpleFIN's rendered messages are unchanged).
- [ ] **Step 5: Run** `go test ./internal/model/ ./internal/imports/... ./internal/web/... ./internal/shared/... -count=1`
  and `make swagger-check`. Expected: PASS. Then
  `grep -rn "CodeImportSetupTokenRejected\|CodeImportAccessUrlInvalid\|CodeImportProviderUnavailable" internal --include=*.go`:
  outside `codes.go` and tests the only emit site is `mapProviderErr` (true today,
  `credential.go:38-42`); any other site found must pass `name` too.
- [ ] **Step 6: Commit** `feat: claim-setup-token takes a provider, import errors name it`.

### Task 5: Source writes: user row lock and narrowed updates

**Files:**
- Modify: `internal/infra/storage/sqlc/query/sqlite/imports.sql:152-153` and the same query
  in `query/pgsql/imports.sql`; generated `gen/{sqlite,pgsql}`;
  `internal/imports/repo/repo.go:38,96,676-681`, `repo/sqlite.go:131-133`,
  `repo/pgsql.go:190-192`; `internal/imports/repository.go:16`;
  `internal/imports/ports.go`; `internal/imports/service.go` (field + setter);
  `internal/imports/source.go:12-48`; `internal/imports/sync.go:95-109`;
  `internal/server/services.go` (after the `NewService` call)
- Create: `internal/server/import_source_lock_pgsql_test.go` (`//go:build enginecompare`,
  modelled on `internal/server/debt_lock_pgsql_test.go`)
- Test: `internal/imports/repo/repo_integration_test.go`, `internal/imports/source_test.go`,
  `internal/imports/sync_test.go`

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

  // internal/imports/repository.go — UpdateSource is removed
  MarkSourceSynced(ctx context.Context, id vo.Id, at time.Time) error
  ReconnectSource(ctx context.Context, id vo.Id, name, credentialCiphertext string, at time.Time) error
  ```
  SQL (both engines, replacing `UpdateImportSource`):
  `-- name: MarkImportSourceSynced :exec` →
  `UPDATE import_sources SET last_synced_at = ?, updated_at = ? WHERE id = ?;`
  `-- name: ReconnectImportSource :exec` →
  `UPDATE import_sources SET name = ?, credential_ciphertext = ?, updated_at = ? WHERE id = ?;`
  (pgsql uses `$1…`). Wiring: `importsSvc.SetUserRowLocker(userRepo)` (the user repo's
  existing `LockRow` satisfies the port; no glue struct needed).

`CreateSource`: inside `WithTx`, call the locker first, then today's
`GetSourceByUserProvider`; a reconnect calls `ReconnectSource` and updates the in-memory
`src` for the result. Lock order stays user row first (the wipe takes the user row before
any import row). `Sync` (lines 95-109): on a run that did not fail call
`MarkSourceSynced(fin, src.ID, now)`; the re-read and whole-row write-back go. A failed run
still writes nothing to the source (today's behaviour; see Open points).

- [ ] **Step 1: Write failing tests.**
  - `repo_integration_test.go` (`dbtest.New`, so it runs on both engines in CI):
    `TestMarkSourceSynced_LeavesNameAndCredential` (seed name `A`, ciphertext `v1:a`; after
    the call `last_synced_at` and `updated_at` equal `at`, name and ciphertext unchanged);
    `TestReconnectSource_LeavesLastSyncedAt` (seed `last_synced_at`; after the call name
    and ciphertext are new, `last_synced_at` unchanged, `status` unchanged).
  - `source_test.go`: `TestCreateSource_LocksTheUserRowBeforeReading` — a recording locker
    and a repository wrapper record call order: `LockRow(userID)` precedes
    `GetSourceByUserProvider`, both inside one transaction; a locker error aborts with no
    insert. `TestCreateSource_ReconnectKeepsLastSyncedAt`.
  - `sync_test.go`: `TestSync_ClosingDuringAReconnectKeepsTheNewCredential` — the provider
    stub's `FetchTransactions` calls `CreateSource` with ciphertext `v1:new` and name
    `New`; after `Sync` returns the row has `v1:new`, `New` and a non-nil
    `last_synced_at`. `TestSync_FailedRunLeavesTheSourceUntouched` (`updated_at` and
    `last_synced_at` as seeded).
  - `import_source_lock_pgsql_test.go`:
    `TestCreateSource_ConcurrentConnectsLeaveOneRow` — two `BuildWithServices` instances
    over two pools on one PostgreSQL database, 8 goroutines calling
    `Built.Imports.CreateSource` for one user and `simplefin`: exactly one
    `import_sources` row, no error.
- [ ] **Step 2: Run** `go test ./internal/imports/... -run 'MarkSourceSynced|ReconnectSource|CreateSource_|TestSync_Closing|TestSync_FailedRun' -count=1`.
  Expected: FAIL.
- [ ] **Step 3: Edit both `imports.sql`, run sqlc, implement** repo methods (params aliases
  `markSourceSyncedParams`, `reconnectSourceParams` in the canonical sqlite types), the
  port, the service changes and the wiring line.
- [ ] **Step 4: Run** `go test ./internal/imports/... ./internal/server/ -count=1` and
  `go vet -tags enginecompare ./internal/server/ ./internal/imports/...`. Expected: PASS.
- [ ] **Step 5: Commit** `fix: create-source locks the user row; sync and reconnect write only their columns`.

### Task 6: Bridge list route, wiring, route mounting, parity

**Files:**
- Modify: `internal/model/imports_dto.go` (two DTOs), `internal/imports/service.go`
  (bridge list), `internal/imports/api/source.go` (handler + Swagger block),
  `internal/imports/api/routes.go:10-63`, `internal/server/services.go`
  (`importPullProviders`, `Providers{…}` at 653-656),
  `internal/test/apiparity/harness.go:141-173`,
  `internal/test/apiparity/catalogue_import.go`, `internal/test/apiparity/guard_test.go:121`
  (`minRoutes` 155 → 156), `internal/web/apidoc/docs/*` (regenerated)
- Create: `internal/server/import_bridges_test.go`, golden files (generated)
- Test: `internal/server/transaction_import_test.go` (helper), `internal/imports/api`

**Interfaces:**
- Consumes: `cfg.ImportBridges`, `ImportBridge.Provider()`, `simplefin.Options.Origin`,
  `EnableProvider`, `importPullProviders`, `stubPull` (Tasks 1-3).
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
  // internal/imports/api
  type Providers struct{ Pull, AppleWallet bool } // SimpleFIN field renamed to Pull
  func (h *Handlers) GetBridgeList(w http.ResponseWriter, r *http.Request) // endpoint.HandleNoBody
  ```
  `importPullProviders(cfg)` appends, per `cfg.ImportBridges` entry in order,
  `{name: b.Provider(), displayName: b.Name, options: simplefin.Options{Origin: &b.Origin}}`
  (take the address of a per-iteration copy). Wiring calls `SetBridgeList` with the same
  entries and mounts with
  `Providers{Pull: !cfg.SimpleFINDisabled || len(cfg.ImportBridges) > 0, AppleWallet: !cfg.AppleWalletDisabled}`.
  `GET /api/v1/import/get-bridge-list` is registered with the always-mounted routes.

- [ ] **Step 1: Write failing wiring tests** in `import_bridges_test.go`. Generalize the
  helper in `transaction_import_test.go` to
  `newImportServerWith(t, mutate func(*config.Config), seams server.Seams) importServer`
  (keep `newImportServer(t, simpleFIN)` as a thin caller) and let it open a server over an
  existing `*dbtest.DB` (`reopen(mutate, seams)`), so one database can be served by two
  configurations. Bridges in tests are `Monobank=http://bridge-a.test:8192` and
  `Citybank=http://bridge-b.test:8193` with `stubPull` clients injected by name.
  - `TestImportBridges_FourSetups`, table over (SimpleFIN, bridges): neither → the pull
    routes answer 404, `get-bridge-list` 200 with `"items":[]`; SimpleFIN only → pull routes
    mounted, list `[]`; bridges only → pull routes mounted, list has both in setting order
    with no address anywhere in the body, `claim-setup-token` without `provider` → 400
    `This import provider is not supported.`, a seeded `simplefin` source is absent from
    `get-source-list` and its `sync-source` is refused; both → `claim-setup-token` without
    `provider` reaches the SimpleFIN stub, with `bridge:monobank` only Monobank's.
  - `TestImportBridges_RemovedBridge`: with Monobank configured, connect (create-source),
    map an account, sync once. Reopen without Monobank: the source is absent from
    `get-source-list` and `get-queued-event-list`; `claim-setup-token`
    (`provider: bridge:monobank`), `list-external-accounts`, `sync-source`, `retry-event`,
    `reimport-link`, `link-account` each answer `import.provider_unsupported`'s text; the
    stub saw no further call; the `import_sources`, `import_account_links`, `import_runs`
    rows are still there. Reopen with Monobank: the source is listed with its mapping and
    run.
  - `TestImportBridges_AccessMatrix`: `get-bridge-list` with a full PAT → 200; the same
    user made `readonly` → 200; no header → 401 `Access token not found`; `ingest` PAT,
    `read` and `mcp` OAuth tokens → 401 `Invalid access token` (token fixtures as in
    `readscope_oauth_test.go`). The `readonly` user gets 402 on `claim-setup-token`,
    `set-credential-key`, `list-external-accounts`, `sync-source`.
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
    `Example=<httptest server URL>`; `claim-setup-token` with a bare token reaches that
    server at `/claim/<token>`, and `list-external-accounts` with an access URL on another
    host answers `import.access_url_invalid`'s text naming `Example`, the other server
    seeing no request.
- [ ] **Step 2: Run** `go test ./internal/server/ -run ImportBridges -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** DTOs, service list, handler with its Swagger block (Summary
  "List the configured import bridges"; 200, 401, 500), the `Providers` rename, the wiring
  loop. Update the `Disabled means unrouted` comment at `services.go:650`. Run `make swagger`.
- [ ] **Step 4: Run** `go test ./internal/server/ ./internal/imports/... -count=1`.
  Expected: PASS.
- [ ] **Step 5: Add parity scenarios.** In `harness.go` add
  `ImportBridges: []model.ImportBridge{{ID: "example", Name: "Example", Origin: model.BridgeOrigin{Scheme: "https", Host: "bridge.example", Port: 443}}}`
  to the config and `"bridge:example": stubProvider{}` to the seam map. In
  `catalogue_import.go` register:
  - `import_bridge_list`: `get-bridge-list` as `owner`, as `readonly`,
    `err:get-bridge-list-no-token`, `err:get-bridge-list-ingest`, `err:get-bridge-list-read`.
  - `import_bridge_connect_sync` (as `guest`): `claim-setup-token` with
    `provider: bridge:example`; `err:claim-setup-token-used` (the message names `Example`);
    `err:claim-setup-token-unknown-bridge` (`bridge:nope`); `err:claim-setup-token-bad-provider`
    (`bridge:`); `create-source` (`provider: bridge:example`, name `Example`, ciphertext
    `v1:aXY=:Y3Q=`, `CaptureIDInto: &bridgeSource`, which reads `data.item.id`);
    `get-source-list`; `list-external-accounts` and `sync-source` with `stubAccessURL` and
    `"sourceId": &bridgeSource` (a `*string` body value, as `catalogue_budget_debts.go`
    does); `err:sync-source-down` with `stubDownURL`. No fixture row is added.
  Raise `minRoutes` to 156.
- [ ] **Step 6: Generate and inspect goldens.**
  `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ -count=1`, then
  `git status --short internal/test/apiparity/testdata/golden`: only new files for the two
  scenarios. No existing golden may change, `import_simplefin_*` included.
- [ ] **Step 7: Run** `go test ./internal/test/apiparity/ ./internal/server/ -count=1` and
  `make swagger-check`. Expected: PASS.
- [ ] **Step 8: Commit** `feat: bridges are wired as import providers; get-bridge-list`.

### Task 7: CLI `bridge:list`, `bridge:rename`, `bridge:delete`

**Files:**
- Modify: both `imports.sql` (four queries), generated code,
  `internal/imports/repo/{repo.go,sqlite.go,pgsql.go}` (querier entries),
  `internal/cli/cli.go:23-34`, `internal/cli/container.go` (fields + wiring)
- Create: `internal/imports/repo/bridge.go`, `internal/imports/repo/bridge_test.go`,
  `internal/cli/bridge_commands.go`, `internal/cli/bridge_commands_test.go`

**Interfaces:**
- Consumes: `model.ImportBridgeID`, `model.ImportBridgeProvider`, `cfg.ImportBridges`.
- Produces:
  ```go
  // internal/imports/repo/bridge.go — on *Repo, not on imports.Repository (CLI only)
  type BridgeConnections struct {
      Provider string
      Count    int
  }
  func (r *Repo) ListBridgeConnections(ctx context.Context) ([]BridgeConnections, error) // provider LIKE 'bridge:%', ordered by provider
  func (r *Repo) CountSourcesByProvider(ctx context.Context, provider string) (int, error)
  // RenameProvider must run inside the caller's transaction.
  func (r *Repo) RenameProvider(ctx context.Context, from, to, name string) (moved int, err error)
  func (r *Repo) DeleteSourcesByProvider(ctx context.Context, provider string) (deleted int, err error)
  // internal/cli — container gains: imports *importsrepo.Repo; tx (the backend.TxManager newContainerFor already builds)
  func bridgeCommands() []command
  func bridgeList(ctx context.Context, c *container, w io.Writer) error
  func bridgeRename(ctx context.Context, c *container, w io.Writer, oldName, newName string) error
  func bridgeDelete(ctx context.Context, c *container, w io.Writer, name string, force bool) error
  ```
  SQL: `ListImportBridgeConnections :many` (`SELECT provider, COUNT(*) … WHERE provider LIKE
  'bridge:%' GROUP BY provider ORDER BY provider`), `CountImportSourcesByProvider :one`,
  `RenameImportSourcesProvider :execrows` (`UPDATE import_sources SET provider = ?, name = ?
  WHERE provider = ?`), `RenameImportRunsProvider :exec` (`UPDATE import_runs SET provider =
  ? WHERE provider = ?`), `DeleteImportSourcesByProvider :execrows`. Deletion relies on the
  same FK cascade `DeleteImportSource` uses (mappings, queue, events, runs, links go;
  transactions stay).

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
  `%q is still listed in ECONUMO_IMPORT_BRIDGES: remove the entry first`. Without
  `--force`: `%d connection(s) to %s will be deleted: mappings, queue and import history go, imported transactions stay. Run again with --force.`
  then `Order: stop the server, remove the entry from ECONUMO_IMPORT_BRIDGES, run this command, start the server.`
  With `--force`: `Deleted %d connection(s).` `--force` may stand before or after the name.
- Neither command talks to a bridge. `rename` runs the two updates in one transaction.

- [ ] **Step 1: Write failing repo tests** in `bridge_test.go` (`dbtest.New`, both engines
  in CI): `TestListBridgeConnections` (two users on `bridge:monobank`, one on
  `bridge:citybank`, one `simplefin` source → `[{bridge:citybank 1} {bridge:monobank 2}]`);
  `TestRenameProvider_MovesSourcesRunsAndName` (two users' sources and three runs move to
  `bridge:mono`, source names become `Mono`, account links, transaction links and
  ciphertexts are byte-identical, `simplefin` rows untouched, returns 2);
  `TestDeleteSourcesByProvider_EqualsDisconnect` (after it the source, its account links,
  events, runs and links are gone, the imported transaction row is still in
  `transactions`, another provider's source is intact; compare the remaining row counts
  with a twin database where `imports.Service.DeleteSource` was called instead).
- [ ] **Step 2: Run** `go test ./internal/imports/repo/ -run 'Bridge|RenameProvider|DeleteSourcesByProvider' -count=1`.
  Expected: FAIL.
- [ ] **Step 3: Add the queries, run sqlc, implement `bridge.go`** and the querier adapters.
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Write failing CLI tests** in `bridge_commands_test.go` (`cliEnvDB`,
  `t.Setenv("ECONUMO_IMPORT_BRIDGES", …)`, output captured in a `bytes.Buffer`):
  `TestBridgeList_ConfiguredAndNotConfigured` (setting `Monobank=…,Citybank=…`, stored
  sources for `bridge:monobank` ×2 and `bridge:oldbank` ×1 → three lines: `Monobank …
  configured … 2 connection(s)`, `Citybank … configured … 0 connection(s)`, `oldbank … not
  configured … 1 connection(s)`); `TestBridgeList_Empty`;
  `TestBridgeRename_MovesEveryUsersConnections` (prints the count and the order line);
  `TestBridgeRename_Refusals` (invalid new name; `City Bank` → `City-Bank`; no connection
  on the old id; the new id already connected — each leaves the tables unchanged);
  `TestBridgeDelete_RefusedWhileConfigured` (also `City-Bank` with `City Bank`
  configured, with and without `--force`: refused, rows untouched);
  `TestBridgeDelete_DryPrintWithoutForce` (rows
  untouched, count and order line printed); `TestBridgeDelete_Force` (rows gone,
  transactions kept); `TestBridgeCommands_Registered` (`index(commandList())` has the
  three names).
- [ ] **Step 6: Run** `go test ./internal/cli/ -run Bridge -count=1`. Expected: FAIL.
- [ ] **Step 7: Implement `bridge_commands.go`**, add `bridgeCommands()` to `commandList`,
  the container fields. Summaries: `List import bridges and their connections`,
  `Move every connection of a bridge to a new name`,
  `Delete every connection of a bridge that is no longer configured`.
- [ ] **Step 8: Run** `go test ./internal/cli/ ./internal/imports/repo/ -count=1`. Expected: PASS.
- [ ] **Step 9: Commit** `feat: bridge:list, bridge:rename and bridge:delete commands`.

### Task 8: SPA foundation: types, descriptors, the bridge list, analytics

**Files:**
- Modify: `web/src/api/dto/imports.ts:5`, `web/src/api/imports.ts` (two functions),
  `web/src/app/queryKeys.ts:29-39`, `web/src/app/router-pages.ts:35-39`,
  `web/src/lib/metrics.ts:280-286,401-409`,
  `web/src/features/imports/queries.ts:290,305,352-358,385,526-528`
- Create: `web/src/features/imports/providers.ts`, `providers.test.ts`, `useBridges.ts`,
  `useBridges.test.tsx`
- Test: `web/src/lib/metrics.test.ts`, `web/src/features/imports/queries.test.tsx`

**Interfaces:**
- Consumes: `GET /api/v1/import/get-bridge-list`, `claim-setup-token`'s `provider` (Tasks 4, 6).
- Produces:
  ```ts
  // api/dto/imports.ts
  export type BridgeProvider = `bridge:${string}`
  export type ImportProvider = 'apple-wallet' | 'simplefin' | BridgeProvider
  export interface ImportBridgeDto { provider: BridgeProvider; name: string }
  // api/imports.ts
  export function getBridgeList(): Promise<ImportBridgeDto[]>
  export function claimSetupToken(setupToken: string, provider: ImportProvider): Promise<string>
  // app/queryKeys.ts
  importBridges: (apiBase: string) => ['importBridges', apiBase] as const
  // app/router-pages.ts
  SETTINGS_BRIDGE: '/settings/bridges/:bridge'
  SETTINGS_BRIDGE_HISTORY: '/settings/bridges/:bridge/history'
  SETTINGS_BRIDGE_RUN: '/settings/bridges/:bridge/history/:id'
  // features/imports/providers.ts
  export function isPullProvider(p: ImportProvider | undefined): boolean   // anything but 'apple-wallet'
  export function isBridgeProvider(p: ImportProvider | undefined): p is BridgeProvider
  export function bridgeId(p: BridgeProvider): string
  export function analyticsProvider(p: ImportProvider): 'apple-wallet' | 'simplefin' | 'bridge'
  export interface PullProviderDescriptor {
    provider: ImportProvider
    name: string            // display name: 'SimpleFIN' or the bridge's name from the list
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
  export function bridgesQueryOptions(): { queryKey; queryFn; staleTime }  // shared with non-hook code
  export function useBridges(): { bridges: ImportBridgeDto[]; isPending: boolean; isError: boolean; isSuccess: boolean; refetch: () => void; query: UseQueryResult<ImportBridgeDto[]> }
  // lib/metrics.ts
  export function maskBridgeSegment(pathname: string): string
  ```
  `bridgesQueryOptions`: key `queryKeys.importBridges(backendHost())`, `queryFn` calling
  `getBridgeList` (which uses `apiUrl`, so the request goes to that same address), a 404
  resolving to `[]`, `staleTime: TEN_MINUTES`. `useBridges().bridges` is `[]` while pending
  or errored. `maskBridgeSegment` turns `/settings/bridges/<anything>` (with or without a
  tail) into `/settings/bridges/:bridge…`; `scrubbedPage` applies it before the UUID
  replacement; the page-view call passes `maskBridgeSegment(pathname)` as the SDK's
  pathname argument (UUIDs stay raw there, as the comment in `lib/analytics.ts:111` needs).
  `descriptorFor('simplefin', …)` is null when `isSimpleFINImportEnabled()` is false.
  `queries.ts`: the `provider` property of `IMPORT_SOURCE_CONNECT`,
  `IMPORT_SOURCE_DISCONNECT`, `IMPORT_ACCOUNT_MAP`, `IMPORT_ACCOUNT_REMAP`,
  `IMPORT_ACCOUNT_UNMAP` goes through `analyticsProvider`; `useClaimSetupToken`'s mutation
  takes `{ setupToken, provider }`.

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
    bridges and is not an error`; `a 500 while online is an error with retry` (`isError`,
    `refetch` re-requests); `a list from one API address is never shown for another`
    (Review Focus 4: seed the cache under `backendHost()` A, switch `backendHost` to B →
    `bridges` is `[]` until B's own answer, and the request URL starts with B).
  - `metrics.test.ts`: `scrubbedPage('/settings/bridges/monobank') ===
    'settings/bridges/:bridge'`; with `/history` and with `/history/<uuid>` →
    `settings/bridges/:bridge/history/:id`; a page view on `/settings/bridges/monobank`
    calls the SDK with pathname `/settings/bridges/:bridge` and `$path`
    `/settings/bridges/:bridge`; a page view on `/account/<uuid>` still passes the raw
    pathname.
  - `queries.test.tsx`: connecting a `bridge:monobank` source tracks
    `IMPORT_SOURCE_CONNECT` with `{ provider: 'bridge' }`; disconnect, map, remap and
    unmap likewise; `simplefin` and `apple-wallet` values unchanged.
- [ ] **Step 2: Run** `pnpm vitest run src/features/imports/providers.test.ts src/features/imports/useBridges.test.tsx src/lib/metrics.test.ts src/features/imports/queries.test.tsx`.
  Expected: FAIL.
- [ ] **Step 3: Implement.** `SimpleFINConnect.tsx` (still the old file in this task) passes
  `{ setupToken, provider: 'simplefin' }` to the claim mutation so the tree compiles.
  `claimSetupToken` sends `provider` only for a bridge: SimpleFIN's request body stays
  `{ setupToken }`, as an older server expects and the existing tests assert.
- [ ] **Step 4: Run** the same vitest command plus
  `pnpm vitest run src/features/imports/SimpleFINPage.test.tsx`, `pnpm exec tsc -b`,
  `pnpm lint`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): pull provider descriptors and the bridge list`.

### Task 9: SPA: provider-neutral screens, bridge routes, one set of texts

**Files:**
- Rename (git mv) and generalize: the five files listed under File Structure
- Create: `web/src/features/imports/PullProviderRoute.tsx`,
  `web/src/features/imports/PullProviderRoute.test.tsx`
- Modify: `web/src/features/imports/ImportRunPage.tsx`, `ImportRunPage.test.tsx`,
  `ImportCards.tsx:36-38`, `MapAccountDialog.tsx:16-19`,
  `web/src/app/routes.tsx:36-37,100-106`,
  `web/src/features/settings/SettingsPage.tsx:197`, `SettingsPage.test.tsx`,
  `locales/*.json` (12 strings + 1 new key, 11 files)

**Interfaces:**
- Consumes: Task 8's `PullProviderDescriptor`, `simplefinDescriptor`, `bridgeDescriptor`,
  `descriptorFor`, `useBridges`, `RouterPage.SETTINGS_BRIDGE*`.
- Produces:
  ```tsx
  export function PullSourcePage({ descriptor }: { descriptor: PullProviderDescriptor })
  export function PullSourceConnect(props: { descriptor: PullProviderDescriptor; keyState: …; onConnected: (accessUrl: string) => void; onCancel?: () => void; reconnect?: boolean })
  export function PullSourceUnlock(props: { descriptor: PullProviderDescriptor; wrapped: ImportCredentialKeyDto; stale: boolean; onUnlocked: () => void; onReconnect: () => void })
  export function PullSourceHistoryPage({ descriptor }: { descriptor: PullProviderDescriptor })
  export function ImportRunPage({ descriptor }: { descriptor: PullProviderDescriptor })
  // PullProviderRoute.tsx
  export function SimpleFINRoute({ screen }: { screen: 'page' | 'history' | 'run' })
  export function BridgeRoute({ screen }: { screen: 'page' | 'history' | 'run' })
  // ImportCards gains: providerName?: string (fills {name} in imports.simplefin.accounts.empty)
  ```

Decisions:
- Every `source` lookup becomes `sources.find((s) => s.provider === descriptor.provider)`;
  every `RouterPage.SETTINGS_SIMPLEFIN*` use becomes `descriptor.page` / `.history` /
  `.run(id)`; the connect form saves with `provider: descriptor.provider`,
  `name: descriptor.name` and claims with `descriptor.provider`.
- Texts: every `t('imports.simplefin.…')` call whose string carries `{name}` passes
  `{ name: descriptor.name }`. The token help is
  `descriptor.site ? <TokenHelp …/> (unchanged, links to descriptor.site) :
  t('imports.simplefin.connect.token_help_bridge', { name })`.
- The connected card's heading (old `SimpleFINPage.tsx:162`, `source.name`) shows
  `descriptor.name`: a bridge's display name comes from the list, never from the stored
  source name.
- Element ids in the forms lose the `simplefin-` prefix in favour of `pull-…`.
- `BridgeRoute` reads `:bridge`, calls `useBridges()`: pending → a `<SettingsShell
  backTo={RouterPage.SETTINGS}>` with the loading line (and `<OfflineUnavailable />` when
  `useUnavailableOffline(query)`); error → the shell with the error line and a retry
  button; success without that id → `<Navigate to={RouterPage.SETTINGS} replace />`;
  otherwise the screen with `key={descriptor.provider}`, so nothing carries over when
  moving between two providers. `SimpleFINRoute` renders the same screens with
  `simplefinDescriptor` and the same `key`.
- `routes.tsx`: the three SimpleFIN paths stay inside the `isSimpleFINImportEnabled()`
  spread with `<SimpleFINRoute screen=… />`; the three bridge paths are added
  unconditionally with `<BridgeRoute screen=… />`. Both components live in
  `PullProviderRoute.tsx`, which contains `<SettingsShell`, so
  `offline-notice-coverage.test.ts` passes without a new exemption. Import them on two
  lines (`import { SimpleFINRoute } from …` and `import { BridgeRoute } from …`): the
  guard's regex resolves only single-name imports and would skip a combined one silently.
- Run page: once the run has loaded, if `run.provider !== descriptor.provider` render
  `<Navigate replace to=…>`: the run's own descriptor's `run(id)` when
  `descriptorFor(run.provider, bridges)` is non-null; `RouterPage.SETTINGS_APPLE_WALLET`
  for `apple-wallet`; otherwise `RouterPage.SETTINGS`. Wait for the bridge list before
  deciding for a bridge run.
- Settings: under SimpleFIN's row, one `MenuRow` per bridge from `useBridges().bridges`,
  label `t('imports.simplefin.menu_item', { name: bridge.name })`, to the bridge's page.
- `ImportCards` and `MapAccountDialog`: `ns` is chosen with `isPullProvider`/`variant` as
  today; `accounts.empty` gets `{ name: providerName }`.
- Until Task 11 lands, `ImportsDataPage.tsx` and `SyncProblemsSection.tsx` keep their
  current behaviour; only the call sites of the 12 changed strings are touched here.

Catalogue change (all 11 files): in exactly these 12 keys the literal `SimpleFIN` becomes
`{name}`, nothing else changes: `imports.simplefin.` `menu_item`, `title`, `intro`,
`disclaimer`, `insecure`, `disconnect_full`, `disconnect_modal.title`,
`disconnect_modal.question`, `connect.reconnect_intro`, `unlock.intro`,
`unlock.stale_intro`, `accounts.empty`. New key `imports.simplefin.connect.token_help_bridge`:
`en` = `Paste the token set in {name} Bridge's configuration.`, translated in the other ten
with each catalogue's register and its existing word for "token".

- [ ] **Step 1: Rename the test file and write failing tests.**
  `PullSourcePage.test.tsx` (the moved suite, rendering
  `<PullSourcePage descriptor={simplefinDescriptor} />`): every existing test stays, with
  its assertions on rendered `SimpleFIN` texts unchanged (that is the "rendered texts stay
  identical" check). Add:
  - `a bridge page shows the bridge's name in every text and the bridge token help`
    (descriptor Monobank: title `Monobank`, intro contains `Monobank Bridge`, help reads
    `Paste the token set in Monobank Bridge's configuration.`, no link to
    `bridge.simplefin.org`);
  - `a bridge connect claims and saves under its own provider` (claim body
    `provider: 'bridge:monobank'`, while SimpleFIN's claim body has no `provider`; create-source body `provider: 'bridge:monobank'`,
    `name: 'Monobank'`);
  - `one unlock serves SimpleFIN and two bridges` (unlock on the SimpleFIN page, then
    render Monobank's and Citybank's pages: neither asks for the passphrase);
  - `a bridge named SimpleFIN keeps its own page and source` (Review Focus 3: sources for
    `simplefin` and `bridge:simplefin`; each descriptor's page shows its own source's last
    sync and syncs its own source id).
  `PullProviderRoute.test.tsx` (MemoryRouter with the real route table):
  - `both bridges' pages render and switching between them carries nothing over` (type a
    token on Monobank's connect form, navigate to Citybank: the field is empty; with both
    connected, the account list of one is not shown on the other);
  - `shows the loading state while the bridge list loads`;
  - `offline with nothing cached shows the offline notice`;
  - `an unknown bridge id goes back to Settings`;
  - `a cached bridge that the server no longer lists returns to Settings after the
    refetch` (Review Focus 4);
  - `a failed bridge list offers retry`.
  `ImportRunPage.test.tsx`: `a run opened under the wrong provider redirects to its own
  page` (a `bridge:monobank` run under `/settings/simplefin/history/:id` →
  `/settings/bridges/monobank/history/:id`; a `simplefin` run under a bridge URL → the
  SimpleFIN URL; an `apple-wallet` run → `/settings/apple-wallet`; a run of a bridge that
  is not listed → `/settings`); breadcrumbs show the descriptor's name.
  `SettingsPage.test.tsx`: `lists one row per bridge under SimpleFIN, titled with its
  name`; `no bridge rows with an empty list`.
- [ ] **Step 2: Run** `pnpm vitest run src/features/imports/PullSourcePage.test.tsx src/features/imports/PullProviderRoute.test.tsx src/features/imports/ImportRunPage.test.tsx src/features/settings/SettingsPage.test.tsx`.
  Expected: FAIL.
- [ ] **Step 3: Rename and generalize the components, add the routes, edit the 11
  catalogues.** No second copy of any component or hook may remain
  (`git grep -n "SimpleFINPage\|SimpleFINConnect\|SimpleFINUnlock\|SimpleFINHistoryPage" web/src`
  returns nothing).
- [ ] **Step 4: Run** the same vitest command plus
  `pnpm vitest run src/lib/offline-coverage.test.ts src/lib/offline-notice-coverage.test.ts src/features/imports src/features/inbox src/features/settings`,
  `pnpm exec tsc -b`, `pnpm lint`, and from the repo root
  `go test ./internal/test/i18ntest/ -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): SimpleFIN screens serve every pull provider`.

### Task 10: SPA: key and credential safety in the forms

**Files:**
- Modify: `web/src/features/imports/useImportKey.ts`, `useImportKey.test.tsx`,
  `PullSourcePage.tsx`, `PullSourceConnect.tsx`, `ImportsDataPage.tsx:36-51` (the new key
  state must compile there), `PullSourcePage.test.tsx`, `locales/*.json` (1 new key)
- Create: `web/src/features/imports/usePullCredential.ts`, `usePullCredential.test.tsx`

**Interfaces:**
- Consumes: Task 9's components.
- Produces:
  ```ts
  // useImportKey.ts — ImportKeyState gains:
  | { status: 'error' }   // the key request failed and nothing is cached
  // and the hook's result gains: retry: () => void   (refetches the remote key)
  // usePullCredential.ts
  export function usePullCredential(source: ImportSourceDto | null, keyTag: string | null): {
    accessUrl: string | null
    undecryptable: boolean            // this key cannot decrypt the stored ciphertext
    adopt: (accessUrl: string, credentialCiphertext: string) => void  // after a connect: the plaintext for that ciphertext
  }
  ```

Decisions:
- `useImportKey`: `remote.isError` with no data is `'error'`, except a 404 (the pull routes
  are not mounted: SimpleFIN off and no bridges), which stays `'none'`. Pages render an
  alert with a retry button for `'error'`; they never show the "create a passphrase"
  fields in that state. `PullSourceConnect`'s `keyState` prop excludes `'loading'` and
  `'error'`.
- `usePullCredential` keeps the decrypted URL per (source id, ciphertext, key tag
  = `wrapped.wrappedDataKey` while unlocked, else null). When any of the three changes it
  drops the URL, removes the `queryKeys.importExternalAccounts(sourceId)` query data and
  decrypts again; a failed decrypt sets `undecryptable` and the page shows the reconnect
  form. It replaces the `accessUrl`/`setAccessUrl` state and the decrypt effect in
  `PullSourcePage.tsx` (old lines 55, 70-81).
- Connect order in `PullSourceConnect.submit`: (1) field checks; (2) when the key is
  locked and the user is not replacing it, `unlockKey` (local; a wrong passphrase must not
  spend the token); (3) claim, unless this exact token text was already claimed in this
  form, in which case the kept access URL is reused; (4) only now, when a new key is
  needed, `createKey` + `setKey`; (5) `encryptCredential`; (6) create-source; (7)
  `onConnected`. The claimed `{ token, accessUrl }` lives in a ref and is dropped when the
  token text changes or the form unmounts.
- New key `imports.simplefin.connect.forgot_passphrase_note`: `en` =
  `Every bank connection will need to be connected again.` Shown directly under the
  "I forgot my passphrase" checkbox while it is offered, and in its place once it is
  checked. Translate in the other ten catalogues (registers as in Global Constraints).

- [ ] **Step 1: Write failing tests.**
  - `useImportKey.test.tsx`: `a failed key read with nothing cached is an error, not "no
    key"` (500 → `status: 'error'`; `retry()` refetches and reaches `locked`);
    `a 404 key route still reads as no key`.
  - `usePullCredential.test.tsx`: `decrypts once per (source, ciphertext, key)`;
    `a reconnect elsewhere (new ciphertext) drops the URL and the account list and decrypts
    again`; `a key change elsewhere drops the URL`; `a ciphertext under an old key reports
    undecryptable`; `adopt skips the decrypt for the ciphertext it was given`.
  - `PullSourcePage.test.tsx`: `a failed key read offers retry and no passphrase fields`;
    `a source under an old key shows the reconnect form`;
    `connect claims before replacing the key` (with "forgot passphrase" checked and the
    claim answering 403: `set-credential-key` was never called);
    `a wrong passphrase does not spend the setup token` (no claim request);
    `a claimed access URL survives a failed save` (create-source fails once; pressing
    Connect again sends no second `claim-setup-token` and the second create-source
    succeeds); `changing the token after a failed save claims again`;
    `the forgot-passphrase choice says every bank connection must be connected again`.
- [ ] **Step 2: Run** `pnpm vitest run src/features/imports/useImportKey.test.tsx src/features/imports/usePullCredential.test.tsx src/features/imports/PullSourcePage.test.tsx`.
  Expected: FAIL.
- [ ] **Step 3: Implement**, add the key to the 11 catalogues.
- [ ] **Step 4: Run** the same command, `pnpm exec tsc -b`, `pnpm lint`,
  `go test ./internal/test/i18ntest/ -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `fix(web): connect form claims first and never mistakes a failed key read for no key`.

### Task 11: SPA: every other pull-provider surface

**Files:**
- Modify: `web/src/features/imports/sidebarSync.ts`, `sidebarSync.test.ts`,
  `ImportsDataPage.tsx:28-84`, `ImportsDataPage.test.tsx`,
  `MapAccountDialog.tsx:19`, `QueueSections.tsx:126-131`, `QueueSections.test.tsx`,
  `web/src/features/inbox/useInbox.ts:49-57`, `useInbox.test.tsx`,
  `SyncProblemsSection.tsx:14-31`, `InboxPage.test.tsx`,
  `web/src/app/layouts/ApplicationLayout.test.tsx` (only if its sync expectations name the
  old storage key), `locales/*.json` (`imports.data_page.sync_all`, 11 files)

**Interfaces:**
- Consumes: `isPullProvider`, `descriptorFor`, `bridgesQueryOptions`, `useBridges`,
  `usePullCredential`'s rule (Tasks 8-10).
- Produces:
  ```ts
  // sidebarSync.ts
  export function notePullSync(sourceId: Id, now?: number): void
  export function afterPullSync(queryClient, sourceId, result, from): void   // signature unchanged; notes that source
  export function syncPullSourcesIfDue(queryClient: QueryClient, now?: number): Promise<SidebarSyncTotals | null>
  // features/imports/providers.ts gains
  export function providerDisplayName(source: Pick<ImportSourceDto, 'provider' | 'name'>, bridges: ImportBridgeDto[]): string
  // 'SimpleFIN' for simplefin, the listed bridge's name for a bridge, else source.name
  ```
  Storage key per source: `econumo.pullSyncAt.<sourceId>`. The old `econumo.simplefinSyncAt`
  is neither read nor written.

Decisions:
- `syncPullSourcesIfDue`: returns null unless secure context, online, and (SimpleFIN on or
  the bridge list, fetched with `queryClient.fetchQuery(bridgesQueryOptions())`, is
  non-empty). Candidates: sources with `isPullProvider` and a ciphertext. With the key
  locked or missing on this device: null, nothing noted. For each candidate whose last
  attempt is at least `SIDEBAR_SYNC_INTERVAL_MS` old, ordered by last attempt ascending
  (never-attempted first, ties by list order): decrypt (failure → skip, not failed, not
  noted); sync; note the attempt after the server answered (success or a failure other
  than 429); on HTTP 429 stop the pass quietly — that source is not noted, not counted as
  failed, and the rest wait for the next pass. Returns null when no source was attempted.
- Data page: one `ActionRow` per connected pull source (secure context only), label
  `t('imports.data_page.sync_all', { name: providerDisplayName(source, bridges) })`,
  showing `imports.simplefin.sync.running` while that source syncs; one sync at a time.
  A key that is not unlocked, or a credential that does not decrypt, opens that source's
  own page (`descriptorFor(...).page`) instead of syncing. The result toast is the
  existing `sync_all_done` with that source's counts.
- `imports.data_page.sync_all`: the literal `SimpleFIN` becomes `{name}` in all 11
  catalogues (`en`: `Sync {name}`).
- Inbox: `isSyncProblem` is `isPullProvider(source.provider) && (failed || partial)`; the
  link goes to the source's own page (`descriptorFor(provider, bridges)?.page`, Settings
  when null, the Apple Wallet page for a wallet source) and the title's `source` is
  `providerDisplayName`.
- `MapAccountDialog`: `ns` by `isPullProvider(provider)`. `QueueSections` passes the
  provider through unchanged, so a bridge's queued row maps with the account wording.

- [ ] **Step 1: Write failing tests.**
  - `sidebarSync.test.ts` (existing tests adapted to the per-source key): add
    `syncs SimpleFIN and bridge sources when any pull provider is enabled`;
    `with SimpleFIN off and one bridge listed it still syncs`;
    `with SimpleFIN off and no bridges it does nothing`;
    `takes sources by oldest attempt first` (three sources whose last attempts were 30
    minutes ago, 20 minutes ago and never: the request order is the never-attempted one,
    then the 30-minute-old, then the 20-minute-old);
    `stops quietly on 429 and starts with the left-out sources next time` (second source
    answers 429: third is not requested, totals count no failure, neither is noted; a
    second pass ten minutes later requests the second and third before the first);
    `a source this device cannot decrypt is skipped, not failed, and does not delay the
    others` (Review Focus 5);
    `the old global timer key is ignored` (Review Focus 5: `econumo.simplefinSyncAt` set to
    now → the pass still runs, and the key is not written);
    `without localStorage it still syncs` (Review Focus 5: `setItem`/`getItem` throwing);
    `a sync from a source's page counts for that source only`.
  - `ImportsDataPage.test.tsx`: `one Sync button per connected pull source, named from the
    bridge list` (`Sync SimpleFIN`, `Sync Monobank`; a stored source name `Old name` is not
    shown); `a button syncs only its source`; `with the key locked a button opens its own
    source's page`; `a source under an old key opens its page instead of syncing`;
    `no buttons on a plain-http page`.
  - `useInbox.test.tsx` / `InboxPage.test.tsx`: `a failed bridge sync is a sync problem`;
    `its link opens the bridge's page and its title uses the listed name`;
    `an Apple Wallet partial run is still not a sync problem`.
  - `QueueSections.test.tsx`: `a bridge's queued row opens the map dialog with the account
    wording` (header from `imports.simplefin.accounts.map_modal.header`).
- [ ] **Step 2: Run** `pnpm vitest run src/features/imports/sidebarSync.test.ts src/features/imports/ImportsDataPage.test.tsx src/features/imports/QueueSections.test.tsx src/features/inbox`.
  Expected: FAIL.
- [ ] **Step 3: Implement**, edit the 11 catalogues.
- [ ] **Step 4: Run** `pnpm vitest run src/features/imports src/features/inbox src/features/settings src/app src/lib/offline-coverage.test.ts src/lib/metrics-coverage.test.ts`,
  `pnpm exec tsc -b`, `pnpm lint`, `go test ./internal/test/i18ntest/ -count=1`, and
  `git grep -n "=== 'simplefin'\|!== 'simplefin'" web/src` (expected: no match outside
  `providers.ts` and the onboarding Connect step, a non-goal). Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): inbox, sync and data page treat every pull provider alike`.

### Task 12: Docs

**Files:**
- Create: `docs/import-bridges.md`
- Modify: `docs/regression-test-plan.md` (new section after "5b. Imports — SimpleFIN";
  fixes inside 5b and the lines 1462-1468, 1690-1691 that name "Sync SimpleFIN" and the
  Inbox link), `CLAUDE.md` (Configuration; Transaction import: 35 routes, the registry,
  `claim-setup-token`'s provider, bridges; the CLI command list; API conventions if the
  route count is named), `docs/full.env.example` (pointer already added in Task 1: check
  the wording against the guide)

**Interfaces:**
- Consumes: everything shipped in Tasks 1-11 (names, messages, command output).

`docs/import-bridges.md`, three parts, covering exactly the spec's Docs section:
- Operators: the setting and its rules; a Compose sidecar example
  (`ECONUMO_IMPORT_BRIDGES=Example=http://bridge:8192`); `http://` sends the bridge's token
  in clear text over that network; the origin must be dedicated to the bridge (the claim
  path comes from what is pasted); a name stands for one feed (keep names stable; when an
  entry is pointed at a different bank pick a name with a different id, `City Bank` and
  `City-Bank` share one); disconnecting deletes mappings and import history in Econumo and
  revokes nothing at the bridge or the bank; two feeds mapped to one account are matched
  against each other like any two sources; not available in the desktop app.
- Bridge authors: the two endpoints and the JSON read (copy the wire contract from Task
  13's Interfaces block); the claim needs the operator-owned token, accounts need the
  access password the claim returned; one instance serves one person's feed; account ids
  stable, no leading, trailing or repeated spaces, unique ignoring case; transaction ids
  stable, no surrounding spaces, unique within an account; rows inside the requested
  dates; responses under 16 MiB; no secrets in any response or error text other than the
  claim's access URL; differences from full SimpleFIN (two endpoints, a repeatable claim,
  `http` allowed); the bare-token and standard-setup-token forms.
- Maintenance: `bridge:list`, `bridge:rename`, `bridge:delete` with the two orders the
  commands print, and "rename only the same bridge".

Regression plan, new section `## 5c. Imports — Bridges` (📱 on every item that has a phone
layout): Settings rows; connect with a bare token (first key, existing key, forgot
passphrase with its new sentence); wrong token message naming the bridge; mapping; sync
from the page, the Data page's per-source buttons and the sidebar; history and a run
opened under another provider's URL; disconnect; two bridges plus SimpleFIN with one
unlock; a removed bridge (row gone, page returns to Settings, data back when the name
returns); the empty setting (no rows, SimpleFIN unchanged apart from the forgot-passphrase
sentence and the key-read retry); a failed key read offering retry; plain-http page;
offline; the three CLI commands.

- [ ] **Step 1: Write `docs/import-bridges.md`.**
- [ ] **Step 2: Update the regression plan and `CLAUDE.md`** (keep `CLAUDE.md` compact:
  one `ECONUMO_IMPORT_BRIDGES` bullet under Configuration, three sentences under
  Transaction import, one line `bridge:list|rename|delete` in the command list).
- [ ] **Step 3: Verify** `make go-lint` (build, vet, gofmt, OpenAPI docs fresh). Expected:
  PASS. `git grep -n "34 routes" CLAUDE.md` returns nothing.
- [ ] **Step 4: Commit** `docs: import bridges guide, regression plan, CLAUDE.md`.

### Task 13: Example bridge repository

**Files (all new, in `/home/dmitry/dev/econumo/bridge-example`, outside this repository):**
- `go.mod` (`module github.com/econumo/bridge-example`, `go 1.22`, no requirements),
  `connector.go`, `main.go`, `main_test.go`, `connector_test.go`, `Dockerfile`,
  `compose.example.yml`, `.github/workflows/ci.yml`, `README.md`, `LICENSE` (MIT,
  `Copyright (c) 2026 Econumo`), `.gitignore`

**Interfaces:**
- Consumes — the wire contract Econumo's client speaks (the executor of this task does not
  need to read `internal/imports/simplefin/client.go`; this is all of it):
  - Claim: `POST <origin>/claim/<token>` with an empty body and `Content-Length: 0`; the
    token is path-escaped (`url.PathEscape`), so it may contain `%2F`, `%3F`, `%23`, `%20`.
    Econumo reads up to 16 MiB of the answer, trims it, and requires an absolute URL with
    user and password on the bridge's configured origin, without query or fragment. 403 =
    "token rejected"; any other non-2xx = "temporarily unavailable".
  - Accounts: `GET <access URL path>/accounts` with `Authorization: Basic` built from the
    access URL's user and password and `Accept: application/json`. Query:
    `balances-only=1` (account list), or `start-date` and `end-date` in Unix seconds, end
    exclusive. 401 or 403 = "reconnect"; any other non-2xx = "temporarily unavailable".
    Redirects are never followed.
  - JSON read:
    `{"errors": [string], "accounts": [{"org": {"name"}, "id", "name", "currency", "balance", "transactions": [{"id", "posted" (Unix seconds), "amount" (signed decimal string, negative = expense), "description", "payee", "pending" (true rows are skipped)}]}]}`.
- Produces:
  ```go
  // connector.go — the only file an author replaces
  type Account struct{ ID, Name, Currency, Balance, Org string }
  type Transaction struct {
      ID                  string
      Posted              time.Time
      Amount              string // signed decimal, negative = money out
      Payee, Description  string
  }
  func ListAccounts(ctx context.Context) ([]Account, error)
  // from inclusive, to exclusive
  func ListTransactions(ctx context.Context, accountID string, from, to time.Time) ([]Transaction, error)
  // main.go
  type settings struct{ token, port string }
  func loadSettings(getenv func(string) string) (settings, error) // BRIDGE_TOKEN (>= 32 characters), PORT (default "8192")
  func newHandler(token string) http.Handler
  func accessPassword(token string) string // hex(HMAC-SHA256(key = token, message = "bridge-access-v1"))
  ```

Decisions:
- About 300 lines without tests, one package `main`, standard library only, no flags, no
  subcommands, no files written.
- Routes on an `http.ServeMux`: `POST /claim/{token}` and `GET /accounts`; anything else
  404, wrong method 405.
- Claim: constant-time compare of `r.PathValue("token")` with `BRIDGE_TOKEN`; 403 on a
  mismatch; else 200 `text/plain` with
  `<scheme>://bridge:<accessPassword>@<r.Host>` — scheme `https` when `r.TLS != nil` or
  `X-Forwarded-Proto: https`, else `http`; no path. Repeatable.
- Accounts: Basic auth user `bridge`, password compared in constant time with
  `accessPassword(token)`; 403 otherwise. `balances-only=1` returns accounts with empty
  `transactions`. Without it both dates are required (400 when missing or not integers).
  `"errors": []` always present.
- The fictional bank ("Example Bank"): two accounts, `checking` (`Checking`, `USD`) and
  `savings` (`Savings`, `USD`), balances fixed strings. `ListTransactions` is a pure
  function of the dates: for each UTC day in range, `checking` has one row at 12:00 UTC,
  id `checking-YYYYMMDD`, amount and payee picked by `day-of-year % 5` from a five-entry
  table (four expenses, one income); `savings` has one row on the 1st of each month, id
  `savings-YYYYMM01`, amount `100.00`, payee `Transfer`.
- Error bodies are fixed strings (`forbidden`, `bad request`); nothing derived from the
  token or the request.
- `Dockerfile`: `golang:1.22-alpine` build stage, `CGO_ENABLED=0`, final
  `gcr.io/distroless/static`, `EXPOSE 8192`. `compose.example.yml`: services `econumo`
  (`ghcr.io/econumo/econumo:latest`, `ECONUMO_IMPORT_BRIDGES=Example=http://bridge:8192`,
  sqlite volume, port 8181) and `bridge` (build `.`, `BRIDGE_TOKEN` from the environment).
  `ci.yml`: on push and pull request, `actions/setup-go` with `go-version-file: go.mod`,
  `go vet ./...`, `go test ./...`.
- README sections, in order: what a bridge is; quick start (generate a token with
  `openssl rand -hex 32`, run, set `ECONUMO_IMPORT_BRIDGES`, paste the token in Econumo);
  writing a connector (replace `connector.go`, keep `main.go`); the protocol rules (the
  bridge-author list from `docs/import-bridges.md`); making a standard setup token for
  other SimpleFIN clients (`printf '%s' "https://host/claim/$BRIDGE_TOKEN" | base64`);
  security notes (one bridge = one feed = one operator-owned token; changing
  `BRIDGE_TOKEN` cuts every connection off; `http://` exposes the token on that network; a
  TLS-terminating proxy must send `X-Forwarded-Proto`; a second person's bank is a second
  instance with its own entry); Community bridges (empty list, "open a pull request").

- [ ] **Step 1: `git init`** the directory (branch `main`) and write `go.mod`.
- [ ] **Step 2: Write failing tests.** `main_test.go` (`httptest`, token
  `0123456789abcdef0123456789abcdef`):
  `TestLoadSettings` (missing or 31-character token → error; 32 characters ok; `PORT`
  default `8192`); `TestClaim_ReturnsAccessURLForTheRequestHost` (`Host: bridge:8192` →
  body `http://bridge:<accessPassword>@bridge:8192`); `TestClaim_HTTPSBehindProxy`
  (`X-Forwarded-Proto: https` → `https://…`); `TestClaim_WrongToken` (403, body
  `forbidden`); `TestClaim_IsRepeatable`; `TestClaim_TokenWithReservedCharacters` (Review
  Focus 1: a server whose token is `abc/def+ghi=jkl?mno#pqr stu-0123456789abc` accepts
  `POST /claim/` + `url.PathEscape(token)`); `TestClaim_GetIs405`;
  `TestAccessPassword_IsNotTheToken` (differs from the token, 64 hex characters, stable);
  `TestAccounts_WrongCredential` (no header, wrong user, wrong password → 403);
  `TestAccounts_BalancesOnly` (two accounts, each `transactions` empty, `errors` is `[]`);
  `TestAccounts_DateRangeEndExclusive` (`start-date` = 2026-03-01T00:00Z, `end-date` =
  2026-03-03T00:00Z → `checking-20260301`, `checking-20260302`, `savings-20260301`, and no
  `20260303`); `TestAccounts_MissingDates` (400); `TestAccounts_ResponseShape` (decodes
  into the JSON shape above; every `posted` inside the range; every `amount` matches
  `^-?[0-9]+\.[0-9]{2}$`; `pending` false); `TestUnknownPath` (404).
  `connector_test.go`: `TestListTransactions_Deterministic` (two calls equal);
  `TestListTransactions_IDsUniqueAndStable` (a 400-day range: unique ids per account; a
  sub-range returns the same rows for its days); `TestListAccounts_IDsAreClean` (no
  leading, trailing or repeated spaces, unique ignoring case).
- [ ] **Step 3: Run** `go test ./...` in the directory. Expected: FAIL (undefined).
- [ ] **Step 4: Implement** `connector.go` and `main.go`.
- [ ] **Step 5: Run** `go vet ./... && go test ./... -count=1`. Expected: PASS. Run
  `wc -l connector.go main.go`: about 300 lines together.
- [ ] **Step 6: Write** `Dockerfile`, `compose.example.yml`, `ci.yml`, `README.md`,
  `LICENSE`, `.gitignore`. Verify `docker build -t bridge-example .` succeeds.
- [ ] **Step 7: Commit** `Example import bridge for Econumo`, then create the private
  repository and push: `gh repo create econumo/bridge-example --private --source . --push`.
  If `gh` refuses (no permission to create in the organization), stop and report: Dmitry
  creates it. Wait for the CI run to pass.

### Task 14: End-to-end acceptance with two example bridges

**Files:** none in either repository (screenshots and logs go to the session scratchpad).

**Interfaces:**
- Consumes: this branch's binary with the embedded SPA; the example bridge binary (Task 13).

- [ ] **Step 1: Build.** In the worktree: `make web-install web-bundle`, then
  `CGO_ENABLED=0 go build -o <scratch>/demo/econumo ./cmd/econumo`. In
  `/home/dmitry/dev/econumo/bridge-example`: `go build -o <scratch>/demo/bridge .`
- [ ] **Step 2: Start two bridges** (detached with `setsid nohup`, distinct tokens of 64 hex
  characters kept in shell variables, never printed): `PORT=8292` and `PORT=8293`. Port
  8192 is taken by another demo on this machine. Check both with a `curl` claim.
- [ ] **Step 3: Start Econumo** from `<scratch>/demo` with an `env.sh` holding
  `DATABASE_URL=sqlite://<scratch>/demo/db.sqlite`, `PORT=8281`,
  `ECONUMO_IMPORT_BRIDGES="Example One=http://localhost:8292,Example Two=http://127.0.0.1:8293"`,
  SimpleFIN left on. After `curl localhost:8281/health` answers, create the user:
  `./econumo user:create "Demo" demo@example.test secret123`. Stop servers later by pid
  and cwd, never by `pgrep -f`.
- [ ] **Step 4: Drive a real browser** (the `debugging-in-browser` skill; Playwright is
  installed) at `http://localhost:8281` (a secure context), desktop 1280×800 and phone
  390×844. Sign in, create two accounts (USD), then verify and screenshot each state:
  1. Settings lists `SimpleFIN`, `Example One`, `Example Two` in that order.
  2. `Example One`: the connect form shows the bridge token help and both passphrase
     fields; a wrong token shows `Example One rejected this setup token…`; the right token
     with a new passphrase connects and lists `Checking` and `Savings`.
  3. Map `Checking` to an account; Sync now imports rows; the run summary, the history
     list and a run's page show them.
  4. `Example Two`: no passphrase is asked for (one unlock serves all); connect with its
     own token; map and sync.
  5. Settings → Import & export shows `Sync Example One` and `Sync Example Two`; each
     syncs its own source. The sidebar sync button runs without error.
  6. Open `Example One`'s run id under `/settings/bridges/example-two/history/<id>`: it
     redirects to `Example One`'s URL. `/settings/bridges/nope` returns to Settings.
  7. Disconnect `Example Two`: its page returns to the connect form, its mappings and
     history are gone, the imported transactions remain on the account, `Example One` is
     untouched.
  8. SimpleFIN's page still reads as before (title, intro, the link to SimpleFIN Bridge).
  Also check the network log: no request from the Econumo process to any host other than
  `localhost:8292` and `127.0.0.1:8293` (each bridge's own log shows only its own claim
  and accounts calls).
- [ ] **Step 5: CLI.** Stop Econumo; `bridge:list` shows both configured with their
  counts; run `bridge:rename "Example One" "Example 1"`, change the setting, start: the
  connection, mappings and history are under `Example 1`. Stop; remove `Example 1` from
  the setting; `bridge:delete "Example 1"` prints the count; with `--force` it deletes;
  start: the row is gone and the imported transactions remain.
- [ ] **Step 6: UI review.** Collect the screenshots (both sizes) with a one-line caption
  each, including a 32-character bridge name (`Example Bank With A Very Long Nm`) in the
  Settings row, the page title, and the `Sync …` row at 390 px: the name must truncate or
  wrap inside its row, never overflow. Report any defect as a fix task before the PR is
  marked ready.
- [ ] **Step 7: Stop** the three processes and report: each of connect, mapping, sync,
  history, disconnect for two bridges at once as passed or failed, with the screenshot
  paths (complete absolute paths).

After the last task: push `feature/import-bridges`, open a draft PR (body mentions
`@dmtrkzntsv`), wait for CI (`make test`, the engine-compare and upgrade suites, the full
vitest run) to be green, run the `agent-review` skill and address its findings, then mark
the PR ready.

---

## Open points

1. **Failed sync and `updated_at`.** The spec says closing a sync "writes `updated_at` and,
   unless the run failed, `last_synced_at`, as today". Today a failed run writes nothing to
   the source row (`internal/imports/sync.go:95-109`: the whole write sits inside
   `if run.Status != model.ImportRunStatusFailed`). The plan keeps today's behaviour (Task
   5); writing `updated_at` on a failed run would be a small behaviour change nobody asked
   for.
2. **403 errors cannot carry parameters today.** `import.setup_token_rejected` is an
   `errs.AccessDeniedError`, which has no params field
   (`internal/shared/errs/errs.go:70-80`), and the renderer passes `nil`
   (`internal/web/httpx/errors.go:50`). Task 4 adds `AccessDeniedError.Params` and passes
   it; the spec's "the error renderers pass message parameters for these statuses" is read
   as exactly this change.
3. **Page-view pathname.** The spec says page views pass "the same templated path as the
   SDK's pathname argument". The SDK argument is deliberately the raw location so that
   `/account/1` → `/account/2` counts as two views (`web/src/lib/analytics.ts:111-116`,
   `web/src/lib/metrics.ts:401-409`). Task 8 therefore templates only the bridge segment
   in that argument (`maskBridgeSegment`) and leaves UUIDs raw there; `$path` is fully
   scrubbed as today.
4. **CLI "both engines".** The CLI test harness opens SQLite only
   (`internal/cli/commands_test.go:41-70`). Task 7 puts all SQL in `internal/imports/repo`
   methods tested through `dbtest.New` (both engines in CI) and tests the commands
   themselves on SQLite.
5. **Data page when locked.** The spec says the locked Data page's target is "the first
   eligible source's page", written for today's single button
   (`web/src/features/imports/ImportsDataPage.tsx:48-51`). With one button per source
   (also the spec), Task 11 sends each button to its own source's page.
6. **`Seams.ImportProviders` semantics.** Today a non-nil map without `simplefin` leaves
   SimpleFIN with no client (`internal/server/services.go:542-547`). After Task 3 a seam
   entry only replaces the client of an enabled provider and every other enabled pull
   provider gets its real client. No current test relies on the old reading
   (`internal/test/apiparity/harness.go:173` supplies `simplefin`).
7. **Underscores in bridge hosts.** The spec says "a DNS name"; Compose service names often
   contain `_`. Task 1 accepts `_` in host labels. Say so if strict hostnames are wanted.
8. **Connect order.** The spec says "claim the setup token first". Task 10 checks the
   passphrase of an existing key locally (`unlockKey`, no request) before the claim, so a
   mistyped passphrase does not spend a one-time SimpleFIN token; everything the spec
   orders (claim, then key replacement, then save) is unchanged. Say so if the unlock must
   also wait for the claim.
9. **Creating `econumo/bridge-example` on GitHub** needs organization rights; Task 13 stops
   and reports if `gh repo create` is refused.

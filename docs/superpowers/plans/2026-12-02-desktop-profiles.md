# Desktop Profiles, Auto-connect and Per-user App Lock Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Desktop opens on passwordless-capable profiles behind a per-launch key, new users
auto-connect when `ECONUMO_AUTO_CONNECT` is on, and the app lock becomes per user everywhere.

**Architecture:** Credential use cases live in `internal/user` (it owns authentication). A new
`internal/desktop` feature holds the `/api/v1/desktop/*` routes and the key check; it reaches
`user` through a port satisfied by the user service, and is composed into the router only in
desktop mode. Auto-connect is a `user` port wired in `internal/server` to the connection repo.
The SPA gets a profile screen, a desktop-key helper and per-user lock storage.

**Tech Stack:** Go (stdlib, sqlc for one new query), React 19 + vitest, Codex CLI
(`gpt-6.2-astra`) for the UI design consult.

**Spec:** `docs/superpowers/specs/2026-12-02-desktop-profiles-design.md`

## Global Constraints

- Server mode wire contract unchanged: apiparity and mcpparity goldens must not change; with
  `ECONUMO_AUTO_CONNECT` off and server mode, behaviour is today's.
- New desktop routes only under `/api/v1/desktop/`, mounted only when `cfg.Desktop()`; every one
  requires header `X-Econumo-Desktop-Key` equal to `cfg.DesktopKey` (constant-time); otherwise
  the frozen 401 `"Invalid access token"`.
- `ECONUMO_AUTO_CONNECT`: strict bool, default `false`; desktop mode forces `true`. Desktop
  mode now forces `AllowRegistration = false` (was `true`).
- Desktop key: 32 random bytes, base64url, per launch, never logged, never in env/argv/files.
- No new third-party dependencies. CGO off on Linux as before.
- Repo rules: comments only for the why; strings in all 11 `locales/*.json`; every new user
  action fires a `METRICS` event; write controls read `useOnline`; regression plan updated;
  `.sql` files ASCII-only; new query in both `sqlite` and `pgsql` with `sqlc generate`.

## Review Focus

- The SPA has no desktop key (app address opened in a normal browser tab): profile routes
  answer 401, the SPA shows the email + password sign-in instead of the profile screen. Pinned in
  Tasks 4 and 7.
- Creating a profile with an email another profile already uses: refused with the existing
  "User already exists" error, nothing created, no connections. Pinned in Task 3.
- Switching profile A -> B: B never sees A's cached data, A's lock is kept, B's own lock (if
  any) applies. Pinned in Tasks 6 and 8.
- Repeated wrong passwords on a protected profile: rate limited for that profile only; another
  profile still opens. Pinned in Task 3.
- Auto-connect with a deactivated user in the database: the new user is not connected to it.
  Pinned in Task 1.

---

### Task 1: Auto-connect (config, user port, server glue, CLI)

**Files:**
- Modify: `internal/config/config.go` (`AutoConnect bool`, `ECONUMO_AUTO_CONNECT`), `internal/config/desktop.go` (force `true`), `docs/full.env.example`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/user.sql` (+ `sqlc generate`)
- Modify: `internal/user/repository.go`, `internal/user/repo/*` (`ListActiveUserIDs`), `internal/user/ports.go`, `internal/user/register.go` (`persistNewUser`), user service constructor/options
- Create: `internal/server/glue_user_autoconnect.go`
- Modify: `internal/cli` (new command `connection:connect-all`)
- Test: `internal/user/register_autoconnect_test.go`, `internal/config/desktop_test.go`, `internal/cli/connection_commands_test.go`

**Interfaces:**
- Produces: `Config.AutoConnect bool`; `user.UserConnector interface { ConnectUsers(ctx context.Context, a, b vo.Id) error }`; user repo `ListActiveUserIDs(ctx context.Context) ([]vo.Id, error)`; user service option enabling auto-connect with a `UserConnector` (wired in `server.Build` when `cfg.AutoConnect`).
- `persistNewUser`: inside the SAME `s.tx.WithTx` that saves the user, when enabled, call `ConnectUsers(newID, other)` for every active id except the new one.

- [ ] **Step 1: Failing tests**

```go
func TestPersistNewUser_AutoConnectsActiveUsers(t *testing.T)   // 2 active users + 1 deactivated exist; enable auto-connect; Register a 4th -> connected to the 2 active, not the deactivated
func TestPersistNewUser_AutoConnectOffConnectsNobody(t *testing.T)
func TestPersistNewUser_AutoConnectEveryPath(t *testing.T)      // AdminCreateUser and ProvisionExternalUser also connect
func TestPersistNewUser_DuplicateEmailConnectsNobody(t *testing.T) // "User already exists", connection count unchanged
func TestLoad_AutoConnectDefaultsOffAndParsesStrictly(t *testing.T) // unset -> false; "true" -> true; "maybe" -> error naming ECONUMO_AUTO_CONNECT
func TestApplyDesktopMode_ForcesAutoConnectAndNoRegistration(t *testing.T) // AutoConnect true, AllowRegistration false
func TestConnectAll_ConnectsMissingPairsIdempotently(t *testing.T) // 3 active users, 1 pair connected -> first run reports 2 created, second run 0
```

- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./internal/user/ ./internal/config/ ./internal/cli/ -count=1` — expect FAIL (undefined).
- [ ] **Step 3: Implement.** Update the `persistNewUser` comment (it says users are never auto-connected). `connection:connect-all` counts a pair as created only when it was not connected before (read the existing link first). Update `TestApplyDesktopMode_ForcesProfile`'s registration assertion to `false`.
- [ ] **Step 4: Run** the same packages plus `./internal/test/apiparity/ ./internal/test/mcpparity/ ./internal/test/archtest/ ./internal/test/i18ntest/` — expect PASS, goldens unchanged.
- [ ] **Step 5: Commit** `feat(user): Auto-connect new users behind ECONUMO_AUTO_CONNECT`

---

### Task 2: Desktop key in config and `cmd/desktop`

**Files:**
- Modify: `internal/config/config.go` (`DesktopKey string`, no env var), `cmd/desktop/main.go`, `cmd/desktop/datadir.go`
- Test: `cmd/desktop/datadir_test.go` (or `key_test.go`)

**Interfaces:**
- Produces: `Config.DesktopKey string`; `func newDesktopKey() (string, error)` (32 bytes `crypto/rand`, `base64.RawURLEncoding`); the window URL is `"http://127.0.0.1:" + port + "/#desktop-key=" + key`. The key is set on the config after `desktopConfig` (both the first start and the port-retry restart use the SAME key), never logged.

- [ ] **Step 1: Failing tests** — `TestNewDesktopKey_RandomAndURLSafe` (two calls differ, length 43, only `[A-Za-z0-9_-]`); `TestWindowURL_CarriesKeyInFragment` (helper `windowURL(port, key string) string` returns exactly `http://127.0.0.1:47000/#desktop-key=abc` for `"47000","abc"`).
- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./cmd/desktop/ -count=1` — FAIL.
- [ ] **Step 3: Implement**; check no slog line includes the key.
- [ ] **Step 4: Run** the package, `go vet ./...`, `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./cmd/desktop/` — PASS.
- [ ] **Step 5: Commit** `feat(desktop): Per-launch desktop key passed to the window`

---

### Task 3: Profile use cases in `internal/user`

**Files:**
- Create: `internal/user/profile_desktop.go`, `internal/user/profile_desktop_test.go`
- Modify: `internal/model/user_dto.go` (DTOs + `Validate()`), `internal/user/ports.go` (`RateScopeOpenProfile = "open_profile"`), limiter config in `internal/server`

**Interfaces:**
- Produces (on `*user.Service`):
  - `ListProfiles(ctx context.Context) (*model.GetProfileListResult, error)`; `GetProfileListResult{Items []ProfileResult}` (json `items`), `ProfileResult{ID, Name, Avatar string; HasPassword int}` (json `id`, `name`, `avatar`, `hasPassword` as 0/1 like other flags); active users only; no email.
  - `OpenProfile(ctx context.Context, req model.OpenProfileRequest, userAgent string) (*model.LoginResult, error)`; `OpenProfileRequest{ID string; Password string}`.
  - `CreateProfile(ctx context.Context, req model.CreateProfileRequest, userAgent string) (*model.LoginResult, error)`; `CreateProfileRequest{Name, Email, Password string}`; `Validate()` = `RegisterRequest` rules with the password optional (empty -> passwordless; non-empty -> same password rules).
  - `SetPassword(ctx context.Context, userID, currentTokenID vo.Id, req model.SetPasswordRequest) (*model.SetPasswordResult, error)`; only when the user's algorithm is `none`, otherwise the existing "Password is not correct" validation error.
  - `RemovePassword(ctx context.Context, userID, currentTokenID vo.Id, req model.RemovePasswordRequest) (*model.RemovePasswordResult, error)`; verifies `req.Password` like `UpdatePassword` (wrong -> `CodeUserPasswordIncorrect`), then under the row lock `UpdatePasswordIfGeneration(..., "", u.Salt, model.AlgorithmNone, ...)`, bump generation, delete pending reset/email-change requests, revoke other sessions (keep current token and PATs) — same shape as `UpdatePassword`.
- Creation reuses `persistNewUser` (auto-connect applies), `selfService=false` (no trial, no verification). Passwordless build mirrors `ProvisionExternalUser`'s `AlgorithmNone` user. Session via `createSession` like `CreateExternalSession` (purge dead tokens, provider `""`).
- Open: inactive or unknown id -> `UnauthorizedError{Msg: "Invalid credentials.", Code: errs.CodeInvalidCredentials}`. Password profile: wrong/missing password -> the same error as `Login`; attempts counted under `RateScopeOpenProfile` keyed by profile id; passwordless opens not counted.

- [ ] **Step 1: Failing tests**

```go
func TestListProfiles_ActiveOnlyNoEmail(t *testing.T)
func TestOpenProfile_PasswordlessOpensWithoutPassword(t *testing.T)   // returns token + user
func TestOpenProfile_PasswordProfileNeedsCorrectPassword(t *testing.T) // missing/wrong -> login's error; right -> token
func TestOpenProfile_RateLimitedPerProfile(t *testing.T)              // limiter at limit for profile A -> A refused (429 path), profile B still opens
func TestCreateProfile_WithAndWithoutPassword(t *testing.T)           // algorithm argon2id vs none; returns token
func TestCreateProfile_DuplicateEmail(t *testing.T)                   // CodeUserAlreadyExists
func TestSetPassword_OnlyForPasswordless(t *testing.T)
func TestRemovePassword_RequiresCurrentAndRevokesOthers(t *testing.T) // wrong -> CodeUserPasswordIncorrect; right -> algorithm none, other session revoked, current kept, PAT kept; then OpenProfile without password works
```

- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./internal/user/ ./internal/model/ -count=1` — FAIL.
- [ ] **Step 3: Implement.** New error messages, if any, get catalogue codes in `internal/shared/errs/codes.go` and every locale (`i18ntest` two-way coverage).
- [ ] **Step 4: Run** those packages plus `./internal/test/i18ntest/ ./internal/test/apiparity/` — PASS.
- [ ] **Step 5: Commit** `feat(user): Desktop profile use cases (list, open, create, set and remove password)`

---

### Task 4: `internal/desktop` routes, mounted only in desktop mode

**Files:**
- Create: `internal/desktop/ports.go`, `internal/desktop/api/handlers.go`, `internal/desktop/api/routes.go`, `internal/desktop/api/key.go`
- Modify: `internal/server/server.go` (compose only when `cfg.Desktop()`), `internal/test/apiparity/guard_test.go` (exclude `internal/desktop/api/routes.go` with the reason, like `internal/admin`), `internal/test/archtest` if needed
- Test: `internal/desktop/api/key_test.go`, `internal/server/desktop_profiles_test.go`
- Regenerate: `make swagger` (handlers carry swag blocks; OpenAPI docs must stay fresh)

**Interfaces:**
- Consumes: Task 3 methods (the `desktop.Profiles` port lists exactly them with `model` types; `*user.Service` satisfies it, wired in `server.Build`), `Config.DesktopKey`.
- Produces routes (all behind `requireDesktopKey(key)`):
  - `GET /api/v1/desktop/get-profile-list` (public + key) -> `GetProfileListResult`
  - `POST /api/v1/desktop/open-profile` (public + key) -> `{token, user}` exactly like login's raw shape
  - `POST /api/v1/desktop/create-profile` (public + key) -> `{token, user}`
  - `POST /api/v1/desktop/set-password` (bearer auth + key) -> envelope
  - `POST /api/v1/desktop/remove-password` (bearer auth + key) -> envelope
- `func requireDesktopKey(key string) func(http.Handler) http.Handler`: header `X-Econumo-Desktop-Key`, `subtle.ConstantTimeCompare`; mismatch/missing/empty configured key -> frozen 401 `"Invalid access token"`.

- [ ] **Step 1: Failing tests**

```go
func TestRequireDesktopKey(t *testing.T)                     // right -> next called; missing/wrong/empty-config -> 401 body message "Invalid access token"
func TestDesktopRoutes_NotMountedInServerMode(t *testing.T)  // BuildAPI server mode: GET /api/v1/desktop/get-profile-list -> 404
func TestDesktopRoutes_DesktopModeFlow(t *testing.T)         // BuildAPI desktop mode + key: create-profile (no password) -> token; get-profile-list shows it with hasPassword 0 and no "email" key; open-profile -> token; set-password then remove-password with bearer + key
func TestDesktopRoutes_RefuseWithoutKey(t *testing.T)        // each of the 5 routes without the header -> 401
```

- [ ] **Step 2: Run** `CGO_ENABLED=0 go test ./internal/desktop/... ./internal/server/ -run 'Desktop' -count=1` — FAIL.
- [ ] **Step 3: Implement**; `make swagger`.
- [ ] **Step 4: Run** `make go-lint` equivalent pieces: `CGO_ENABLED=0 go build ./... && go vet ./...`, the swagger freshness check, `./internal/test/apiparity/ ./internal/test/mcpparity/ ./internal/test/archtest/` — PASS, goldens unchanged.
- [ ] **Step 5: Commit** `feat(desktop): /api/v1/desktop profile routes behind the per-launch key`

---

### Task 5: Desktop key and API client in the SPA

**Files:**
- Create: `web/src/lib/desktopKey.ts`, `web/src/api/desktop.ts`, tests beside them
- Modify: `web/src/main.tsx` (call `captureDesktopKey()` before the router renders)

**Interfaces:**
- `captureDesktopKey(): void` — reads `desktop-key` from `location.hash`, stores it in `sessionStorage` under `econumo.desktopKey`, strips it with `history.replaceState` keeping path and search; no-op when absent (an existing stored key stays).
- `desktopKey(): string | null`; `hasDesktopProfiles(): boolean` = `isDesktop() && desktopKey() !== null`.
- `api/desktop.ts`: `getProfileList()`, `openProfile({id, password?})`, `createProfile({name, email, password?})`, `setPassword({password})`, `removePassword({password})`; each sends `X-Econumo-Desktop-Key`; open/create return `{token, user}`.

- [ ] **Step 1: Failing tests** — key captured and stripped (`location.hash` empty after, path kept); survives a second call with no hash; `hasDesktopProfiles` false without key or outside desktop; each API function sends the header (mock axios like `web/src/api/*.test.ts`).
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib/desktopKey src/api/desktop` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same + `pnpm oxlint` — PASS.
- [ ] **Step 5: Commit** `feat(desktop): SPA desktop key and profile API client`

---

### Task 6: Per-user app lock (both modes)

**Files:**
- Modify: `web/src/features/appLock/{keys.ts,config.ts,lockStore.ts}`, `web/src/lib/storage.ts` (`startAppLockSession`), `web/src/features/auth/LogoutPage.tsx`, `web/src/app/RequireAuth.tsx` if needed
- Test: existing appLock tests + `web/src/features/appLock/perUser.test.ts`

**Interfaces:**
- Keys: `appLockConfigKey(userId)` = `econumo.appLock.<userId>`, `appLockAttemptsKey(userId)` = `econumo.appLock.attempts.<userId>`; the current user is `getSessionUserId()`. Config/attempt functions read and write the current user's keys. `fresh`/`seen` sessionStorage markers store `{userId, ...}` and only count for that user.
- `migrateLegacyLock(userId: string): void` — moves `econumo.appLock` (+ attempts) to the user's keys when the legacy config's owner is that user or has no owner; runs at sign-in and at boot when a session user id is known. With a session but no stored user id and a legacy lock present, the gate stays locked against the legacy lock until the id is known (`rememberSessionUser`), then migrates.
- Sign-out and profile switch keep the user's lock; only the "Forgot PIN" path (`resetAppLock` state) removes that user's lock. `startAppLockSession` no longer deletes another user's lock.

- [ ] **Step 1: Failing tests** — `user A lock does not apply to user B`; `switching back to A shows A's lock`; `sign-out keeps the lock`; `forgot PIN removes only that user's lock`; `legacy lock migrates to the signed-in user`; `legacy lock with no session user stays locked until the id is known`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/appLock src/features/auth src/lib/storage` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** those + the full `src/app` folder + `pnpm oxlint` + `pnpm exec tsc -b` — PASS.
- [ ] **Step 5: Commit** `feat(appLock): Per-user app lock, kept across sign-out`

---

### Task 7: Profile screen (UI consult first)

**Files:**
- Create: `web/src/features/profiles/{ProfileScreen.tsx,CreateProfileForm.tsx,ProfileTile.tsx,ProfilePasswordForm.tsx,queries.ts}` + tests
- Modify: `web/src/app/routes.tsx` (route `/profiles`; in desktop with a key, `/login` and `/register` redirect to `/profiles`), `web/src/app/RequireAuth.tsx` (no token -> `/profiles` when `hasDesktopProfiles()`), `web/src/lib/metrics.ts`, `locales/*.json`, `docs/regression-test-plan.md` (section 14a)

**Interfaces:**
- Consumes: Task 5 (`hasDesktopProfiles`, `api/desktop.ts`), the existing login success path (`setToken(token, user.id)` and post-login navigation — reuse, don't duplicate).
- Metrics: `PROFILE_CREATE: 'appProfileCreate'`, `PROFILE_OPEN: 'appProfileOpen'`.

- [ ] **Step 1: UI consult.** Run Codex on the most capable model, read-only, from the repo root, and save its answer:
  `codex exec -m gpt-6.2-astra -c model_reasoning_effort=high --sandbox read-only "<prompt>" > docs/superpowers/specs/2026-12-02-desktop-profiles-ui.md`
  Prompt: read the spec (`docs/superpowers/specs/2026-12-02-desktop-profiles-design.md` sections 3 and 4) and the existing auth screens (`web/src/features/auth/LoginPage.tsx`, `RegistrationPage.tsx`, `web/src/app/layouts/AuthFrame.tsx`) and the app lock screen (`web/src/features/appLock/LockScreen.tsx`); propose the profile screen and its settings controls within the app's existing design language (Tailwind 4 + shadcn components in `web/src/components`, no bold for hierarchy, light and dark): layout, components to reuse, states (first run, tiles, password prompt, errors, loading), copy in English, keyboard and focus behaviour, phone/narrow width. No code. Commit the file.
- [ ] **Step 2: Failing tests** — first run shows the create form (Name, Email, Password optional) and creating signs in; tiles render with a lock marker for `hasPassword: 1`; clicking a passwordless tile opens it; a password tile shows the password form and a wrong password shows the error; no key -> `/profiles` redirects to `/login`; with key, `/login` redirects to `/profiles`; metrics fired.
- [ ] **Step 3: Run** `cd web && pnpm vitest run src/features/profiles src/app` — FAIL.
- [ ] **Step 4: Implement** following the consult (deviate only with a reason in the report); strings in all 11 locales (match each catalogue's register).
- [ ] **Step 5: Run** those + `pnpm oxlint` + `pnpm exec tsc -b` + `CGO_ENABLED=0 go test ./internal/test/i18ntest/` — PASS.
- [ ] **Step 6: Commit** `feat(desktop): Profile screen`

---

### Task 8: Settings for profiles (switch, set/change/remove password, no Connections)

**Files:**
- Modify: `web/src/features/settings/{ProfilePage.tsx,SettingsPage.tsx}`, `web/src/app/routes.tsx` (Connections route redirects home in desktop), `web/src/features/auth/LogoutPage.tsx` (switch target `/profiles`), `web/src/lib/metrics.ts`, `locales/*.json`, `docs/regression-test-plan.md`, `docs/desktop.md`
- Create: `web/src/features/settings/{SetPasswordDialog.tsx,RemovePasswordDialog.tsx}` + tests

**Interfaces:**
- Consumes: Task 5 API, Task 6 (sign-out keeps locks), Task 7 route `/profiles`, the UI consult file from Task 7.
- Desktop mode: "Sign out" row reads "Switch profile" and runs today's sign-out then lands on `/profiles`; passwordless profile shows "Set a password" (dialog -> `setPassword`); password profile shows "Change password" (existing) and "Remove password" (dialog asks current password -> `removePassword`); Connections menu row hidden. Server mode unchanged.
- Metrics: `PROFILE_SWITCH: 'appProfileSwitch'`, `PASSWORD_SET: 'appPasswordSet'`, `PASSWORD_REMOVE: 'appPasswordRemove'`.

- [ ] **Step 1: Failing tests** — desktop: Switch profile label and navigation to `/profiles` with the lock kept; Set a password visible only for `hasPassword false`; Remove password wrong-password error and success flips the user to passwordless (query invalidated); Connections row absent and `/settings/connections` redirects; server mode: all of these unchanged (existing tests stay green).
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/settings src/features/auth src/app` — FAIL.
- [ ] **Step 3: Implement**; dialogs disable submit while `!online`.
- [ ] **Step 4: Run** those + `pnpm vitest run src/lib` (metrics/offline coverage) + `pnpm oxlint` + `pnpm exec tsc -b` + Go `i18ntest` — PASS.
- [ ] **Step 5: Commit** `feat(desktop): Switch profile and password controls in Settings`

---

### Task 9: Whole-branch verification

- [ ] **Step 1:** push; CI green on the stacked PR (opened as draft against `feature/desktop-app`).
- [ ] **Step 2 (Mac, maintainer):** `make desktop-mac`; two profiles (one with password + PIN, one without); switch both ways; share a budget between them with no invite code; quit and relaunch -> last profile behind its lock; remove the password -> tile opens with one click; open `http://127.0.0.1:<port>` in Safari -> email + password sign-in, no profiles.

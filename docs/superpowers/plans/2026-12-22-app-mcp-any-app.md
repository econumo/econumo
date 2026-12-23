# MCP servers for any app: implementation plan

**Goal:** every embedded app can have an MCP address, not only official ones with a secret; the settings section is called "MCP connector".

**Spec:** `docs/superpowers/specs/2026-12-22-app-mcp-servers-design.md`, "Addendum 2026-12-22: review round 1". It wins over the text above it.

## Global constraints

- An app with a secret is served exactly as before: the same requests give the same answers. The Checklists server is not changed.
- SQLite and PostgreSQL answer identically. `.sql` files are ASCII only; `sqlc generate` after editing.
- Another user's app is never found, named or hinted at.
- No migration. No new catalogue key: "From {host}" is the existing `apps.approval.from`.

## Task 1: resolution and introspection (backend)

Files: `internal/authserver/{appresource,introspect,authorize,token,repository}.go`, `repo/`, `sqlc/query/{sqlite,pgsql}`, `oauthhttp/handler.go`, `internal/model` (DTO), tests, goldens, swagger.

- [ ] `appAddress(c)`: drops the `IsGlobal` and `SecretHash` conditions, keeps `NormalizeAppOrigin`.
- [ ] `FindAppsByOrigin(ctx, userID, origin)` replaces `FindOfficialAppsByOrigin`: embeddable clients at origin that are global or owned by userID; still fails closed on an unreadable row.
- [ ] `resolveTarget`, `appAt` take `userID`. Matches by exact address: one official wins, two official are ambiguous, otherwise the user's own.
- [ ] `Introspect(ctx, clientID, clientSecret, token, resource)`:
  - credentials sent: authenticate as now; a client that is no app is 401 `invalid_client`;
  - `token` empty: 400 `invalid_request`; `resource` empty and the caller did not authenticate with a secret: 400 `invalid_request`;
  - `resource` sent and not the grant's: inactive;
  - no secret presented and the grant's app has one: 401 `invalid_client`, checked after the resource;
  - client id sent: the grant must be for that app.
- [ ] Handler passes `PostForm.Get("resource")`, refuses more than one `resource` like `/oauth/token`; metadata adds `none`.
- [ ] `AuthorizationRequestResult.AppHost` (`appHost`): host of the origin of an app that is not global, else "".
- [ ] Tests, on both engines where they touch the database: a by-address app end to end (approve, open, connect, introspect without credentials, refresh); two users with the same address each reach their own copy; user B gets `invalid_target` for an address only user A installed; official beats own; two official ambiguous; official public app; missing or foreign `resource`; an app with a secret refused without it and unchanged with it; an assistant's client id refused; uninstall ends the grant and the token; user installs switched off blocks and switching on restores; `make-global` keeps the owner's connection; a changed `mcp` in a by-address app ends only its assistants; an http LAN origin has no address.

## Task 2: page, texts and docs

Files: `web/src/features/authserver/ConsentPage.tsx`, `web/src/api/dto/authserver.ts`, `locales/*.json`, tests, `docs/apps.md`, `docs/mcp-setup.md`, `docs/internals/{embedded-apps,mcp-oauth-server}.md`, `docs/regression-test-plan.md`.

- [ ] Consent page: "From {host}" under the title when `appHost` is set, also on the not-ready page; `appHost` is part of `consentIdentity`; an older server's answer without the field shows nothing.
- [ ] `apps.mcp.title`: en "MCP connector", de "MCP-Konnektor", es "Conector MCP", fr "Connecteur MCP", it "Connettore MCP", nl "MCP-connector", pl "Konektor MCP", pt "Conector MCP", ru "MCP-коннектор", uk "MCP-конектор", zh "MCP 连接器". The onboarding title and the consent wording stay.
- [ ] Docs say what each kind of app sends, that `resource` must be the server's own configured address, that an app without a secret needs no re-registration, and that `aud`, `iss` and `scope` are still checked. No statement that only official apps or apps with a secret can have an address remains.

## Task 3: `build-econumo-app` skill

The same rules in `econumo/skills`. After Task 1, so that the contract is final.

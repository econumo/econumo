# Embedded apps, PR 3: Activity log — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Record every request made with an OAuth token (embedded apps and MCP clients alike), bound the record by a per-grant request ceiling and a 90-day purge, and show the user, per app and combined, every change an app made and a daily summary of what it read.

**Architecture:** A dependency-free accumulator (`internal/shared/activity`) rides the request context. A new global middleware (`middleware.Activity`, between AccessLog and Recover) installs it and finalizes it once after Recover returns; the auth middleware attributes it as soon as an OAuth token resolves; the MCP edge records tool calls through SDK receiving middleware straight to the sink (SDK handlers run on their own goroutines and can outlive `ServeHTTP` when the client disconnects). Finished events go to a bounded in-memory queue drained by one batching writer (`authserver.ActivityRecorder`) into a new table `app_activity`, owned by the `authserver` feature, which also serves the session-only list route and runs the purge. Actions come from the route classification table (REST) and from per-tool metadata (MCP).

**Tech Stack:** Go 1.27 (stdlib `net/http`, `log/slog`), modelcontextprotocol/go-sdk v1.8.0 receiving middleware, sqlc (sqlite + pgsql), hand-built SQL for the list (like `internal/budget/repo/read.go`), swaggo, apiparity/mcpparity/enginecompare suites; React 19 + TypeScript, TanStack Query 5 `useInfiniteQuery`, vitest, oxlint.

**Spec:** `docs/superpowers/specs/2026-11-29-embedded-apps-design.md`. Read ALL of it. Precedence, highest first: "Activity log rules (Codex review ... for pull request 3)", then "Hardening rules" (its "Activity log scope" part), then the "Activity log" section, then the rest. This plan is "Build order" item 3 only. NOT in this PR: notifications (PRs 4 and 5), the `notification` subject's "sent" verb.

## Global Constraints

Every task's requirements implicitly include this section and the "Decisions" and "Shared contracts" sections below. Spec text is quoted verbatim.

**Privacy and security rules (spec, verbatim):**

- Whose activity: "The owner of a row is the user of the token that made the request, never an account's or budget's owner or members. Every query, aggregation, filter option and cursor lookup starts with that user. The list route is session only (`IsLiveSession`; a personal token and every OAuth scope get the frozen 401 before filters are looked at). An unknown, foreign or deleted app id in the filter gives the same empty result, with no lookup that could reveal whether the client exists. A cursor is bound to the user, the filter and the timezone it was made for."
- What a row may hold: "Fixed codes and ids only: time, user, client id, grant id, app name, subject, verb, read-or-write, outcome, count, and the type and id of the thing touched. Nothing is copied from the operation log, errors, URLs, query strings, MCP arguments or results, or tool names. A denied or unclassified request is recorded under one fixed generic action with no route and no resource id."
- App name: "The app name is the one app-controlled text: the manifest's name for an embeddable app, otherwise the OAuth client's name; control characters removed, cut to 60 characters, rendered as text. It is captured when the token is resolved (the grant-to-app resolution returns it), so recording needs no second lookup."
- Foreign keys: "No foreign key to clients or grants (a user-installed app's client is deleted on uninstall; dead grants are purged), so history outlives both. A foreign key to the user with cascade, so a delayed insert cannot bring back a deleted user's history. Deactivating a user keeps the history."
- Where recorded: "A typed accumulator is installed outside the recover middleware. Authentication fills in the attribution as soon as an OAuth token resolves, before the scope gate, the Origin check and the 402 rule; the outcome is finalized once after recover returns, so a panic (even after headers were written) is one `failed` row. Outcomes: 2xx is `ok`; a handled refusal (4xx, 402, 429) is `refused`; anything else is `failed`. OAuth requests never enter the idempotency replay (it is for full-scope tokens only); that stays so. Not recorded, by decision: requests whose token never resolves (the OAuth server disabled, an inert app, an invalid token), requests to public or unmatched routes, `set-app-launcher`, and `/oauth/token`."
- MCP: "Tool calls are recorded by SDK receiving middleware around `tools/call` only; `initialize`, lists, prompts, ping and notifications are not activity. The action comes from private per-tool metadata (subject, verb; the existing read-only annotation decides read or write; an archive toggle picks its verb at run time); an unknown tool gets the generic action. A result with `isError` is `refused`; an internal failure the helper already knows about is `failed`; a tool panic is recovered there and is `failed`. A tool call refused before dispatch (scope, 402, the ceiling) is one `refused` row under the generic action. Tool schemas, annotations and goldens do not change."
- Ceiling: "One limit per grant (surviving token refresh), counted with reserve, successes and refusals alike, for REST app tokens and OAuth tokens on `/mcp`; personal tokens are unaffected. New variable `ECONUMO_RATE_LIMIT_APP` (requests per minute per grant, default 300, `0` turns it off), documented in `docs/full.env.example`; not subject to the shared per-IP backstop. MCP protocol traffic counts against it. Over the ceiling the answer is the frozen 429 with `Retry-After`."
- Storage bound: "Rows have a `count`. Requests refused by the ceiling are folded into one row per grant per minute with a count, so a flooding app cannot write more rows per minute than its ceiling plus one. Everything else is one row per request."
  - Planning correction (designer, 2026-12-07): the bound is per GRANT, not per app. Each code exchange creates a new grant and one app may hold up to `MaxGlobalGrantsPerUser` (10) live grants per user (older ones revoked, their history kept), so the bound is "ceiling plus one rows per minute per grant". Ceiling refusals are folded in memory before any database work (Decisions).
- Best effort (stated to users in Task 12's docs): a crash, a full queue or a full fold map can lose entries; the log never delays a request.
- Never in the way: "Finished accumulators go to a bounded in-memory queue drained by one writer that inserts in batches, outside any business transaction, with its own time limit. When the queue is full the entry is dropped and counted, and a WARN with the number dropped is logged at most once a minute. On shutdown the writer drains for a bounded time before the database closes. A crash can lose what was queued; that is accepted and stated."
- No content: "Rows hold ids and codes only: no request bodies, amounts, names or text from the user's data, the same rule as the logs. The app's name is the one exception."
- Shared data: "Activity belongs to the user whose token made the request, including changes it made on accounts and budgets shared with them. Other members do not see it."
- Purge: "On boot and on a timer, 90 days, in bounded batches, cancellable; started and stopped like the notification worker."
- List: "Viewer-day boundaries are computed in Go from the IANA timezone (`X-Timezone`; missing or invalid means UTC) and passed to both engines as plain intervals. One query: individual write rows UNION ALL reads grouped by client, subject, verb and day, with counts per outcome so refused reads do not vanish; the app name of a summary is that of its latest row; paging is keyset after the aggregation. The first page fixes a watermark (the newest row id at that moment); later pages see only rows up to it, so arrivals do not reshuffle earlier pages. The cursor carries the watermark, the timezone, the filter and the position, and is refused when any of them does not match. Links are resolved with the viewer's current access; a deleted or inaccessible thing is plain text."
- UI: "The Activity section on an app's settings page sits outside the approval, missing and frame states (it shows whenever the page does). The combined page `/settings/apps/activity` is linked from Settings → Apps even when there are no apps, and from Connected apps by client id. ... States: loading, empty, offline (not available offline), first-load error with Try again, paging error. The activity queries are never persisted. `appAppActivityView` carries no identifiers."
- Entry text: "An entry reads "Subject: verb" ("Transaction: added"), which composes in every language without grammatical agreement ... A read summary reads "Transactions: read 14 times". Subjects and verbs are catalogue keys in all 11 locales."

**Repo rules (CLAUDE.md and the user's standing rules):**

- Features never import features; `internal/shared` imports only the kernel; `internal/model` imports only `shared`. `internal/test/archtest` enforces it.
- Engine-adapter pattern for every sqlc query; the list query is hand-built SQL with per-engine branches (second accepted exception after `internal/budget/repo/read.go`). `.sql` files ASCII only; a `;` never on its own line.
- Migrations: same version on both engines, above every released one (main is at `20261207000000`, PR 1 added `20261208000000`).
- Frozen wire contract: envelopes, 401 texts, 429 message `"Too many attempts. Try again later."`, route shapes. No existing JSON, MCP schema, annotation or golden changes except the new route's goldens.
- Logging: static messages, ids only, never PII, never the app name; `client_id`/`grant_id` already on the operation line.
- i18n: every key in all 11 catalogues `locales/{de,en,es,fr,it,nl,pl,pt,ru,uk,zh}.json` (`en` is the reference), `{var}` placeholders, plurals pipe-joined (`' | '`) for `pluralPick`. Registers: de Sie, nl u, fr vous, pt European ("aplicação", not "aplicativo"). A task that adds keys adds them to all 11, translated, in the same task.
- Analytics key in `METRICS`, fired in the shared hook; `metrics-coverage.test.ts` green. Offline guards green without new exemptions.
- Comments: only exceptional scenarios and non-obvious why; Swagger `// @…` blocks on every handler method.
- Goldens: `UPDATE_GOLDEN=1 go test ./internal/test/{apiparity,mcpparity}/`, inspect, never hand-edit. Only `apiparity` goldens for the new route may appear in the diff.
- Regression plan: `docs/regression-test-plan.md` gets this step's outcomes (Task 12).
- Every task leaves every repository guard green. Implementers commit only; the controller pushes after every task.
- Commands. Go: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1` first. PostgreSQL runs: `CGO_ENABLED=0 DBTEST_ENGINE=pgsql DATABASE_TEST_PGSQL_URL='postgres://econumo:econumo@127.0.0.1:55432/econumo_test?sslmode=disable' go test -tags enginecompare <packages>` (container `econumo-apps-pg`). Web from `web/`: `pnpm exec vitest run <files>`, `pnpm exec tsc -b`, `pnpm lint`. Local runs stay light (the task's packages); the full Go suite and the full vitest suite run once, in Task 12, never at the same time.

## Decisions taken where the spec leaves a choice

- **Owner package: `authserver`.** The table, its repository (`authserver/repo/activity.go`), the recorder, the purger and the list use case live in `internal/authserver`: the route is `/api/v1/authserver/get-app-activity-list`, the rows are about OAuth clients and grants, and the session check (`requireLiveSession`) is already there. Web middleware and the MCP edge never import it: they talk to the `activity.Sink` interface declared in `internal/shared/activity`, and `internal/server` passes the recorder in (`router.Deps.Activity`). Account visibility for links comes through a port (`AccountVisibility`) that `*account.Service` satisfies.
- **Accumulator package:** `internal/shared/activity` (imports only `shared/vo`): codes, `Action`, `Event`, `Sink`, the request `Entry`, the tool `Call`, and context helpers. `model` may import it; it never imports `model`.
- **Table `app_activity`**, columns `id, user_id, client_id, grant_id, app_name, subject, verb, kind, outcome, count, resource_type, resource_id, fold_key, occurred_at`. Migration `20261209000000` on both engines.
- **Ids are minted by the writer at flush**, in queue order (UUIDv7, one goroutine, so strictly increasing). The watermark is therefore "rows present when page one was served"; an event queued before page one but written after it is outside the watermark.
- **Folding, in memory first:** a ceiling refusal never enters the shared queue. The recorder keeps a bounded map (1024 keys) from `fold_key = "<grant id>@<UTC minute YYYY-MM-DD HH:MM>"` to a count; the writer swaps the map out on every flush and writes one upsert per key with its accumulated count. A new key arriving at a full map is dropped and counted with the queue's drops (same once-a-minute WARN). A flooding grant therefore costs at most one upsert per flush and never fills the queue. The stored row has `occurred_at` = that minute's start, generic action, kind `read`, outcome `refused`. The upsert on the unique `fold_key` adds to `count` and changes nothing else (id and time stay), so its position never moves; its count may grow between pages. Kind `read` puts folded rows in the day's summary ("Requests: denied 12,000 times") instead of one entry per minute.
- **Generic action:** subject `request`, verb `denied`; kind from the HTTP method for REST (GET → `read`, POST → `write`), `write` for pre-dispatch MCP refusals and unknown tools; never a resource and never a run-time verb.
- **Generic versus named:** a request refused BEFORE dispatch by authorization (the scope gate, the Origin check, the readonly 402 rule, the ceiling) is recorded under the generic action, even on an app-allowed route, and so is any request to an app-denied route. A request that was dispatched and then refused by the operation itself (validation, a domain refusal, 404) keeps the route's action with outcome `refused`. "Dispatched" = `Entry.Admitted()`.
- **Queue and writer:** queue 4096 events, batch up to 200, one transaction per batch. One overall deadline per flush (5 s) covers the batch transaction AND the per-row fallback; the deadline's context reaches every statement, so cancellation stops a running statement; when the budget is spent, the rows not yet written are counted as dropped. Drain on shutdown: one overall 5 s deadline. Drop WARN at most once a minute with field `dropped` (queue drops, fold-map drops and rows lost to a spent budget together). Each insert carries `WHERE EXISTS (SELECT 1 FROM users WHERE id = ?)`, so a user deleted before the statement is skipped. That does not make the batch unbreakable: on PostgreSQL a user deleted concurrently after the statement's snapshot makes the batch fail on the foreign key; the per-row fallback then writes every other user's rows and drops only the deleted user's.
- **Ceiling:** its own `ratelimit.Limiter` (scope `app-grant`, `Window: time.Minute`, scope pinned, never IP-counted), keyed by grant id, reserved in the auth middleware right after attribution. It bounds a GRANT, not an app: each code exchange creates a new grant, and one app may hold up to `MaxGlobalGrantsPerUser` (10) live grants per user (older ones are revoked, their history kept), so the storage bound is "ceiling plus one rows per minute per grant". Exposed to the middleware as the optional authenticator capability `middleware.GrantCeiling`, implemented by the server's `oauthScopeGate` (the same pattern as `IdempotencyProvider`). JSON-RPC batches (allowed by the SDK below protocol 2025-06-18) reserve one more unit per tool call after the first; over it that call answers an `isError` result with the frozen 429 message and is folded.
- **OAuth server disabled:** `oauthScopeGate` also refuses `mcp`-scoped tokens when disabled (today they are refused one step later by the scope gate with the same 401 text and challenge), so "the token never resolves" holds for every OAuth scope.
- **Resource ids** are reported by use cases through `activity.ReportResource(ctx, …)` (a context holder like `reqctx.SetIdempotencyResource`), and only once the access check passed AND the write happened, after the write's transaction committed (never at a method's successful return when that return can also mean "nothing done"). The exact places are listed in Task 6. A second, different report in the same request or tool call clears the resource for good (bulk writes record none).
- **Run-time verbs:** `activity.SetVerb(ctx, v)` is honoured by the nearest holder (the tool Call, else the request Entry) and applied unless the action is generic. Users: `DeleteAccount` (`removed` for a non-owner relinquishing access), `reconcileDebt` (`changed` when a statement of that date is replaced), the four MCP archive toggles (`unarchived`). Middleware never reads bodies or MCP arguments. Only `account` resources become links (`/account/:id`, the only per-thing page); other resource ids are stored but not returned.
- **Cursor:** `base64.RawURLEncoding` of JSON `{"v":1,"u":<user id>,"a":<appId param as sent, "" for none>,"z":<tz name>,"w":<watermark id>,"t":"<sort_at UTC YYYY-MM-DD HH:MM:SS>","i":<sort id>}`. Validated strictly: at most 1024 bytes raw, valid base64url and JSON, `v == 1`, every field a string, `u`, `w` and `i` canonical UUIDs, `t` in the layout above; then `u`, `a` and `z` must equal the request's user, `appId` parameter (exact string) and timezone. Anything else is the coded 400 `authserver.activity_cursor_invalid`. Not signed, on purpose: every query stays scoped to the caller, so editing a cursor can only change the editor's own paging. It is a correctness matter, not an authorization one.
- **Page size 50** (fetch 51 to know whether a next page exists). Day range: today plus the 91 previous viewer days (92 intervals); rows older than the first interval's start are not listed (the purge removes them within the hour).
- **App filter:** `appId` query param. It accepts any client id that appears in the caller's OWN history (`ActivityClients`), so a removed or deleted app stays filterable; any other value, malformed ones included, gives an empty `items` list (no 400, no lookup outside the caller's rows). Filter options are returned on every page, sorted by name in Go (not in SQL: PostgreSQL's locale collation differs from SQLite's binary one).
- **Times in the response** are wall-clock strings in the viewer's timezone (`YYYY-MM-DD HH:MM:SS`), with `day` (`YYYY-MM-DD`) and the `timezone` used.
- **Purge:** every hour and on boot, `DELETE … WHERE id IN (SELECT id … WHERE occurred_at < ? LIMIT 1000)` until a batch deletes fewer than 1000 or the context ends.
- **i18n namespaces:** `apps.activity.subject.<code>` (singular, entries), `apps.activity.subjects.<code>` (collective plural, summaries), `apps.activity.verb.<code>`; UI strings under `apps.activity.*`; error `errors.authserver.activity_cursor_invalid`.
- **MCP panic:** tool handlers run on SDK goroutines with no `recover` today (a panic kills the process). The receiving middleware recovers for every caller, sessions included, logs ERROR `mcp tool panic` with `err_type` (the recovered value's Go type) and the stack only (never the recovered value, which can carry financial text or arguments), and answers `isError` with `{"message":"Internal error"}` (the text `MapErr` already uses).
- **Query key** `['authserver', 'app-activity', appId | null]`: the `authserver` root is already excluded from persistence.
- **Analytics:** `METRICS.APP_ACTIVITY_VIEW = 'appAppActivityView'`, props `{ surface: 'page' | 'settings', filtered: boolean }`, fired once per mount on the first successful page.

## Shared contracts

Names used by more than one task. A task's Interfaces block refers back here.

### `internal/shared/activity` (Task 1)

```go
package activity

type Subject string
type Verb string
type Kind string    // KindRead "read", KindWrite "write"
type Outcome string // OutcomeOK "ok", OutcomeRefused "refused", OutcomeFailed "failed"

// Subject constants (30): SubjectAccount "account", SubjectBudget "budget",
// SubjectBudgetAccount "budget_account", SubjectBudgetElement "budget_element",
// SubjectBudgetFolder "budget_folder", SubjectCategory "category", SubjectComment "comment",
// SubjectConnection "connection", SubjectCurrency "currency", SubjectCurrencyRate "currency_rate",
// SubjectDebt "debt", SubjectDebtRateChange "debt_rate_change", SubjectDebtStatement "debt_statement",
// SubjectEnvelope "envelope", SubjectFolder "folder", SubjectImportEvent "import_event",
// SubjectImportRule "import_rule", SubjectImportRun "import_run", SubjectImportSuggestion "import_suggestion",
// SubjectLabel "label", SubjectNotification "notification", SubjectPayee "payee", SubjectPlan "plan",
// SubjectProfile "profile", SubjectRecurring "recurring", SubjectReport "report", SubjectRequest "request",
// SubjectSettings "settings", SubjectTag "tag", SubjectTransaction "transaction".
// Verb constants (29): VerbRead "read", VerbAdded "added", VerbChanged "changed", VerbDeleted "deleted",
// VerbMoved "moved", VerbMerged "merged", VerbArchived "archived", VerbUnarchived "unarchived",
// VerbHidden "hidden", VerbShown "shown", VerbReordered "reordered", VerbImported "imported",
// VerbExported "exported", VerbPreviewed "previewed", VerbSkipped "skipped", VerbRestored "restored",
// VerbRetried "retried", VerbDiscarded "discarded", VerbApplied "applied", VerbAccepted "accepted",
// VerbDismissed "dismissed", VerbPosted "posted", VerbCompleted "completed", VerbReopened "reopened",
// VerbReset "reset", VerbPaidOff "paid_off", VerbCopied "copied", VerbRemoved "removed", VerbDenied "denied".

func Subjects() []Subject // the closed set, sorted
func Verbs() []Verb       // the closed set, sorted
func (s Subject) Valid() bool
func (v Verb) Valid() bool

type Action struct {
	Subject Subject
	Verb    Verb
	Kind    Kind
}

func Generic(kind Kind) Action // {SubjectRequest, VerbDenied, kind}
func (a Action) IsGeneric() bool

func OutcomeForStatus(status int) Outcome // 200-299 ok, 400-499 refused, anything else failed

type Attribution struct {
	UserID, ClientID, GrantID vo.Id
	AppName                   string
}

type Event struct {
	Attribution
	Action
	Outcome      Outcome
	Folded       bool    // refused by the ceiling; the recorder folds it per grant and minute
	ResourceType Subject // "" = none; always "" on a generic action
	ResourceID   string
}

type Sink interface{ Record(Event) } // never blocks

// Entry is the per-request accumulator; every method is nil-safe and mutex-guarded.
type Entry struct{ /* unexported */ }

func With(ctx context.Context) (context.Context, *Entry)
func FromContext(ctx context.Context) *Entry // nil when none installed
func (e *Entry) Attribute(a Attribution, reserve func() error) // reserve may be nil (no ceiling)
func (e *Entry) Attribution() (Attribution, bool)
func (e *Entry) Admit()            // the auth middleware is calling the handler
func (e *Entry) Admitted() bool
func (e *Entry) MarkOverCeiling()
func (e *Entry) OverCeiling() bool
func (e *Entry) MarkPanic()
func (e *Entry) Panicked() bool
func (e *Entry) Resource() (Subject, string)
func (e *Entry) ReserveCall() error // nil for the first tool call of the request; later calls spend the ceiling

// Call is the per-tool-call accumulator installed by the MCP edge.
type Call struct{ /* unexported */ }

func WithCall(ctx context.Context, a Action) (context.Context, *Call)
func (c *Call) Action() Action // with the run-time verb, if set
func (c *Call) Failed() bool
func (c *Call) Resource() (Subject, string)

func ReportResource(ctx context.Context, typ Subject, id vo.Id) // nearest holder: the Call, else the Entry
func SetVerb(ctx context.Context, v Verb)                        // nearest holder: the Call, else the Entry; ignored on a generic action
func MarkFailed(ctx context.Context)                             // honoured by a Call only
```

### Middleware (Tasks 1, 5a, 7)

```go
// internal/web/middleware/appaccess.go
type AppRoute struct {
	Access  AppAccess
	Subject activity.Subject
	Verb    activity.Verb
	Kind    activity.Kind
}
var AppAccessRoutes map[string]AppRoute // zero value = AppDenied
func RouteAction(method, path string) activity.Action // allowed route's action, else activity.Generic(kind by method)

// internal/web/middleware/activity.go (Task 5a)
func Activity(sink activity.Sink) Middleware // nil sink = passthrough

// internal/web/middleware/auth.go (Task 7)
type GrantCeiling interface{ ReserveGrant(grantID vo.Id) error } // *errs.TooManyRequestsError with Retry-After
```

### MCP edge (Task 2)

```go
// internal/web/mcp/actions.go
type ToolAction struct {
	Subject activity.Subject
	Verb    activity.Verb
}
func AddTool[In, Out any](s *sdk.Server, t *sdk.Tool, a ToolAction, h sdk.ToolHandlerFor[In, Out])
func ToolActionFor(name string) (activity.Action, bool) // Kind from t.Annotations.ReadOnlyHint

// internal/web/mcp/activity.go (Task 6): the receiving handler gets an sdk.Request; the tool name is read with
// params, ok := req.GetParams().(*sdk.CallToolParamsRaw) (CallToolRequest = ServerRequest[*CallToolParamsRaw] in v1.8.0);
// !ok -> the generic action.
// internal/web/mcp/mcp.go (Task 6)
func NewHandler(register Register, sink activity.Sink) http.Handler // nil sink = record nothing (panic recovery stays)
```

### Model and authserver (Tasks 4, 5a, 5b, 8, 9)

```go
// internal/model/app_activity.go
const AppActivityRetention = 90 * 24 * time.Hour
type AppActivityRow struct {
	ID, UserID, ClientID, GrantID vo.Id
	AppName                       string
	Subject                       activity.Subject
	Verb                          activity.Verb
	Kind                          activity.Kind
	Outcome                       activity.Outcome
	Count                         int
	ResourceType                  activity.Subject // "" = NULL
	ResourceID                    string           // "" = NULL
	FoldKey                       string           // "" = NULL
	OccurredAt                    time.Time        // UTC, whole seconds
}
func AppActivityName(clientName string, manifest []byte) string // manifest name if it parses, else client name; invisible/control chars removed, trimmed, cut to AppNameMax (60) runes
type ActivityDay struct {
	Key        string    // YYYY-MM-DD in the viewer's zone
	Start, End time.Time // UTC, [Start, End)
}
func ActivityDays(now time.Time, loc *time.Location, n int) []ActivityDay // newest first; n = 92
type AppActivityApp struct{ ID vo.Id `json:"id"`; Name string `json:"name"` } // app_activity_dto.go
type AppActivityQuery struct {
	UserID    vo.Id
	ClientID  *vo.Id // nil = every client
	NoMatch   bool   // the appId param named no client of the viewer's: return nothing
	Watermark vo.Id
	After     *AppActivityPosition
	Days      []ActivityDay
	Limit     int
}
type AppActivityPosition struct {
	At time.Time
	ID string
}
type AppActivityEntry struct { // one row of the merged list query
	Kind                activity.Kind // write = an individual row, read = a day summary
	SortAt              time.Time
	SortID              string
	Day                 string // summaries only
	ClientID            vo.Id
	AppName             string
	Subject             activity.Subject
	Verb                activity.Verb
	Outcome             activity.Outcome // writes only
	Count               int              // writes: the row's count; summaries: SUM(count)
	OK, Refused, Failed int              // summaries only, SUM(count) per outcome
	ResourceType        activity.Subject
	ResourceID          string
}

// model.Principal gains AppName string; model.GrantApp gains Name string.

// internal/authserver/repository.go
type ActivityRepository interface {
	WriteActivity(ctx context.Context, rows []model.AppActivityRow) error // one transaction; normal rows insert, rows with FoldKey upsert
	WriteActivityRow(ctx context.Context, row model.AppActivityRow) error // the per-row fallback
	PurgeActivity(ctx context.Context, before time.Time, limit int) (int64, error)
	ActivityWatermark(ctx context.Context, userID vo.Id) (vo.Id, bool, error)
	ActivityClients(ctx context.Context, userID vo.Id) ([]model.AppActivityApp, error)
	ListActivity(ctx context.Context, q model.AppActivityQuery) ([]model.AppActivityEntry, error)
}

// internal/authserver/activity_recorder.go
type ActivityRecorderOptions struct {
	QueueSize, BatchSize, FoldKeys int           // zero = 4096, 200, 1024
	FlushTimeout, DrainTimeout     time.Duration // zero = 5 s, 5 s; each one overall budget, fallback included
}
func NewActivityRecorder(repo ActivityRepository, clk port.Clock, opts ActivityRecorderOptions) *ActivityRecorder
func (r *ActivityRecorder) Record(ev activity.Event)              // implements activity.Sink
func (r *ActivityRecorder) Start(ctx context.Context) <-chan struct{} // drains for opts.DrainTimeout after ctx ends
func (r *ActivityRecorder) Flush(ctx context.Context) error        // writes everything queued and folded now (tests); row failures are counted as drops, only ctx errors are returned

// internal/authserver/activity_purge.go
func NewActivityPurger(repo ActivityRepository, clk port.Clock) *ActivityPurger
func (p *ActivityPurger) Start(ctx context.Context) <-chan struct{}

// internal/authserver/activity_list.go
func (s *Service) SetActivity(repo ActivityRepository, accounts AccountVisibility)
func (s *Service) ListAppActivity(ctx context.Context, userID, tokenID vo.Id, req model.GetAppActivityListRequest) (*model.GetAppActivityListResult, error)
type AccountVisibility interface{ AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error) }

// internal/server/server.go
type Workers struct { /* existing */ Activity *appauthserver.ActivityRecorder; ActivityPurge *appauthserver.ActivityPurger }
// router.Deps gains Activity activity.Sink; config.Config gains RateLimitApp int.
// errs.CodeAuthServerActivityCursorInvalid = "authserver.activity_cursor_invalid"
```

### Test harness (Tasks 6, 7, 9)

```go
// internal/test/apiparity/harness.go
func WithActivity() HarnessOption       // Task 6: build through server.Build and keep Workers.Activity (not started)
func (h *Harness) FlushActivity(t *testing.T) // Task 6: Workers.Activity.Flush(ctx); fails the test on error
func WithAppCeiling(n int) HarnessOption // Task 7: cfg.RateLimitApp = n (the harness default stays 0 = off)
// internal/test/apiparity/fixture_apps.go (Task 6)
const MCPToken = "eco_oat_owner-mcp-token-000000000000000000000000000" // 43 chars after eco_oat_, like the other fixtures
const MCPTokenID = "dddddddd-dddd-dddd-dddd-dddddddddddd"
func SeedMCPToken(t *testing.T, h *Harness) // an mcp-scope OAuth access token of the owner on the base seed's OAuthGrantID (client OAuthClientID "Claude")
// internal/test/apiparity/fixture_activity.go (Task 9)
func SeedAppActivity(t *testing.T, h *Harness)
```

### Frontend (Tasks 10, 11)

- `RouterPage.SETTINGS_APPS_ACTIVITY = '/settings/apps/activity'`, with `?app=<clientId>` as the filter.
- `queryKeys.appActivity(appId: Id | null)` = `['authserver', 'app-activity', appId]`.
- `getAppActivityList(params: { appId?: Id; cursor?: string }): Promise<AppActivityListDto>` in `web/src/api/apps.ts`.
- `useAppActivity({ appId, surface }: { appId?: Id; surface: 'page' | 'settings' })` in `web/src/features/apps/activity/queries.ts` (a `useInfiniteQuery` result over `AppActivityListDto` pages).
- In `web/src/api/dto/apps.ts`:
```ts
export type AppActivityItemDto =
  | { type: 'write'; clientId: Id; appName: string; subject: string; verb: string; day: string; at: string; outcome: 'ok' | 'refused' | 'failed'; count: number; counts: null; link: { type: 'account'; id: Id } | null }
  | { type: 'reads'; clientId: Id; appName: string; subject: string; verb: string; day: string; at: string; outcome: null; count: number; counts: { ok: number; refused: number; failed: number }; link: null }
export interface AppActivityListDto { items: AppActivityItemDto[]; apps: { id: Id; name: string }[]; timezone: string; nextCursor: string | null }
```
- `isActivityCursorInvalid(err: unknown): boolean` in `web/src/features/apps/errors.ts`.
- In `web/src/features/apps/activity/activityText.ts`:
```ts
export function activityEntryText(t: TFunction, item: Extract<AppActivityItemDto, { type: 'write' }>): string
export function activitySummaryText(t: TFunction, item: Extract<AppActivityItemDto, { type: 'reads' }>, lang: string): string
```

## Review Focus

1. **A panic after the handler wrote 200 headers** must still be exactly one `failed` row, not an `ok` row and not two. Test `TestActivity_PanicAfterHeadersIsOneFailedEvent` in Task 5a.
2. **An event queued before page one and written after it** (async writer) must neither appear on page two nor push older rows off it; a fresh first page shows it. Test `TestListAppActivity_ArrivalsDuringPagingStayOut` in Task 9.
3. **A deleted user's queued event in the same batch as other users' events** must not lose the others and must not resurrect the deleted user's history. Tests `TestActivityRepo_DeletedUserRowSkippedOthersKept` (Task 4) and `TestRecorder_PGDeletionRacingInsertKeepsOthers` (Task 5b).
4. **Reads around a DST change and near midnight** land in the viewer's day; a missing or invalid `X-Timezone` means UTC. Tests `TestActivityDays_DST` (Task 4) and `TestListAppActivity_DSTDayBoundaries` (Task 9).
5. **Another user's activity never leaks**: a write the owner's app made on the guest's shared account is not in the guest's list; a foreign app id filters to nothing; a cursor from another user, filter or timezone is refused. Tests `TestActivityRecording_SharedAccountIsolation` (Task 6) and `TestListAppActivity_CursorBinding` (Task 9).

---

### Task 1: The action model and the REST action table

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `internal/shared/activity/activity.go`, `internal/shared/activity/context.go`, `internal/shared/activity/activity_test.go`
- Modify: `internal/web/middleware/appaccess.go`, `internal/web/middleware/appaccess_test.go`, `internal/web/middleware/auth.go:222` (the one comparison), `internal/test/apiparity/app_access_guard_test.go`

**Interfaces:**
- Consumes: nothing new.
- Produces: everything under "`internal/shared/activity`" and `AppRoute`, `AppAccessRoutes`, `RouteAction` in Shared contracts.

`AppAccessRoutes` keeps every key it has today. Write it with two helpers so the table stays one line per route: `reads(s activity.Subject) AppRoute` (= `{AppAllowed, s, activity.VerbRead, activity.KindRead}`), `writes(s activity.Subject, v activity.Verb) AppRoute` (= `{AppAllowed, s, v, activity.KindWrite}`), plus `readsAs(s, v)` for the two non-`read` read actions; denied routes use the package variable `denied = AppRoute{}`. Keep the existing judgement comments. `auth.go`'s case becomes `AppAccessRoutes[...].Access == AppAllowed`.

**The REST action table (all 141 app-allowed routes; paths after `/api/v1/`; J = judgement call):**

| Route | Subject | Verb | Kind |
|---|---|---|---|
| POST account/create-account | account | added | write |
| POST account/update-account | account | changed | write |
| POST account/delete-account | account | deleted | write (run time: `removed` when a non-owner relinquishes access, `delete.go:29-59`) |
| GET account/get-account-list | account | read | read |
| POST account/move-account | account | moved | write |
| POST account/create-folder | folder | added | write |
| POST account/update-folder | folder | changed | write |
| POST account/hide-folder | folder | hidden | write |
| POST account/show-folder | folder | shown | write |
| POST account/replace-folder | folder | deleted | write (J: moves the accounts, then deletes the folder) |
| GET account/get-folder-list | folder | read | read |
| POST account/move-folder | folder | moved | write |
| POST budget/create-budget | budget | added | write |
| POST budget/delete-budget | budget | deleted | write |
| POST budget/archive-budget | budget | archived | write |
| POST budget/unarchive-budget | budget | unarchived | write |
| POST budget/reset-budget | budget | reset | write |
| GET budget/get-budget | budget | read | read |
| GET budget/get-budget-list | budget | read | read |
| GET budget/get-budget-plan | plan | read | read |
| GET budget/get-transaction-list | transaction | read | read (J: the subject is what is read) |
| POST budget/create-folder | budget_folder | added | write |
| POST budget/update-folder | budget_folder | changed | write |
| POST budget/delete-folder | budget_folder | deleted | write |
| POST budget/move-folder | budget_folder | moved | write |
| POST budget/create-envelope | envelope | added | write |
| POST budget/update-envelope | envelope | changed | write |
| POST budget/delete-envelope | envelope | deleted | write |
| POST budget/remove-account | budget_account | removed | write |
| POST budget/change-element-currency | budget_element | changed | write (J) |
| POST budget/set-limit | plan | changed | write |
| POST budget/move-element | budget_element | moved | write |
| GET budget/get-comment-list | comment | read | read |
| POST budget/create-comment | comment | added | write |
| POST budget/update-comment | comment | changed | write |
| POST budget/delete-comment | comment | deleted | write |
| GET report/get-flow-report | report | read | read |
| GET report/get-net-worth-report | report | read | read |
| POST category/create-category | category | added | write |
| POST category/update-category | category | changed | write |
| POST category/archive-category | category | archived | write |
| POST category/unarchive-category | category | unarchived | write |
| POST category/delete-category | category | deleted | write |
| POST category/merge-category | category | merged | write |
| POST category/move-category | category | moved | write |
| POST category/sort-category-list | category | reordered | write |
| GET category/get-category-list | category | read | read |
| GET currency/get-currency-list | currency | read | read |
| GET currency/get-currency-rate-list | currency_rate | read | read |
| POST currency/create-currency | currency | added | write |
| POST currency/update-currency | currency | changed | write |
| POST currency/delete-currency | currency | deleted | write |
| POST currency/hide-currency | currency | hidden | write |
| POST currency/show-currency | currency | shown | write |
| POST currency/hide-all-currencies | currency | hidden | write (J: one entry for all) |
| POST currency/show-all-currencies | currency | shown | write (J) |
| GET debt/get-debt-list | debt | read | read |
| GET debt/get-debt | debt | read | read |
| GET debt/get-debt-forecast | debt | read | read |
| POST debt/create-debt | debt | added | write |
| POST debt/update-debt | debt | changed | write |
| POST debt/delete-debt | debt | deleted | write |
| POST debt/mark-debt-paid-off | debt | paid_off | write |
| POST debt/reopen-debt | debt | reopened | write |
| POST debt/move-debt | debt | moved | write |
| POST debt/reconcile-debt | debt_statement | added | write (run time: `changed` when a statement of that date is replaced, `reconcile.go:14-18`) |
| POST debt/delete-debt-reconciliation | debt_statement | deleted | write |
| POST debt/add-debt-rate-change | debt_rate_change | added | write |
| POST debt/delete-debt-rate-change | debt_rate_change | deleted | write |
| GET import/get-queued-event-list | import_event | read | read |
| POST import/import-queued-event | import_event | imported | write |
| POST import/skip-queued-event | import_event | skipped | write |
| POST import/unskip-queued-event | import_event | restored | write (J) |
| POST import/retry-event | import_event | retried | write |
| POST import/discard-event | import_event | discarded | write |
| POST import/reimport-link | import_event | imported | write (J: imports a deleted row again) |
| GET import/get-transaction-import-list | import_event | read | read (J) |
| GET import/get-run-list | import_run | read | read |
| GET import/get-run | import_run | read | read |
| GET import/get-source-history | import_event | read | read (the source's imported rows) |
| GET import/get-rule-list | import_rule | read | read |
| POST import/create-rule | import_rule | added | write |
| POST import/update-rule | import_rule | changed | write |
| POST import/delete-rule | import_rule | deleted | write |
| POST import/preview-rule | import_rule | previewed | read (J: a POST that reads) |
| POST import/apply-rule | import_rule | applied | write |
| GET import/get-suggestion-list | import_suggestion | read | read |
| POST import/accept-suggestion | import_suggestion | accepted | write |
| POST import/dismiss-suggestion | import_suggestion | dismissed | write |
| POST label/create-label | label | added | write |
| POST label/update-label | label | changed | write |
| POST label/archive-label | label | archived | write |
| POST label/unarchive-label | label | unarchived | write |
| POST label/delete-label | label | deleted | write |
| POST label/merge-label | label | merged | write |
| POST label/move-label | label | moved | write |
| POST label/sort-label-list | label | reordered | write |
| GET label/get-label-list | label | read | read |
| GET notification/get-notification-list | notification | read | read |
| POST payee/create-payee | payee | added | write |
| POST payee/update-payee | payee | changed | write |
| POST payee/archive-payee | payee | archived | write |
| POST payee/unarchive-payee | payee | unarchived | write |
| POST payee/delete-payee | payee | deleted | write |
| POST payee/merge-payee | payee | merged | write |
| POST payee/move-payee | payee | moved | write |
| POST payee/sort-payee-list | payee | reordered | write |
| GET payee/get-payee-list | payee | read | read |
| GET recurring/get-recurring-transaction-list | recurring | read | read |
| POST recurring/create-recurring-transaction | recurring | added | write |
| POST recurring/update-recurring-transaction | recurring | changed | write |
| POST recurring/delete-recurring-transaction | recurring | deleted | write |
| POST recurring/post-recurring-transaction | recurring | posted | write |
| POST recurring/skip-recurring-transaction | recurring | skipped | write |
| POST recurring/complete-recurring-transaction | recurring | completed | write |
| POST recurring/uncomplete-recurring-transaction | recurring | reopened | write (J) |
| POST tag/create-tag | tag | added | write |
| POST tag/update-tag | tag | changed | write |
| POST tag/archive-tag | tag | archived | write |
| POST tag/unarchive-tag | tag | unarchived | write |
| POST tag/delete-tag | tag | deleted | write |
| POST tag/merge-tag | tag | merged | write |
| POST tag/move-tag | tag | moved | write |
| POST tag/sort-tag-list | tag | reordered | write |
| GET tag/get-tag-list | tag | read | read |
| POST transaction/create-transaction | transaction | added | write |
| POST transaction/update-transaction | transaction | changed | write |
| POST transaction/move-transaction | transaction | moved | write |
| POST transaction/delete-transaction | transaction | deleted | write |
| GET transaction/get-transaction-list | transaction | read | read |
| GET transaction/get-account-transaction-list | transaction | read | read |
| GET transaction/export-transaction-list | transaction | exported | read (J: a read, summarised) |
| POST transaction/import-transaction-list | transaction | imported | write |
| GET user/get-user-data | profile | read | read |
| GET user/get-option-list | settings | read | read |
| POST user/update-budget | settings | changed | write (J: the default budget) |
| POST user/update-currency | settings | changed | write |
| POST user/update-name | profile | changed | write |
| POST user/update-avatar | profile | changed | write |
| POST user/update-report-period | settings | changed | write |
| POST user/update-language | settings | changed | write |

All 99 app-denied routes keep the zero value (generic action at run time). The run-time verbs are set by the use cases in Task 6; the table holds the default verb. The closed sets do not change with them (`removed`, `changed` and `import_event` are already in use), so the counts stay 30 subjects and 29 verbs.

- [ ] **Step 1: Write the failing tests**

`internal/shared/activity/activity_test.go`:
```go
func TestSets_ClosedAndValid(t *testing.T)      // len(Subjects())==30, len(Verbs())==29, sorted, no duplicates; Subject("nope").Valid()==false
func TestGeneric(t *testing.T)                  // Generic(KindRead) == Action{SubjectRequest, VerbDenied, KindRead}; IsGeneric true; Action{SubjectTransaction, VerbAdded, KindWrite}.IsGeneric()==false
func TestOutcomeForStatus(t *testing.T)         // 200,204->ok; 400,401,402,404,429->refused; 500,503,302,0->failed
func TestEntry_NilSafe(t *testing.T)            // var e *Entry: every method callable, Attribution() ok==false, Resource()==("","")
func TestReportResource_SecondDifferentClears(t *testing.T) // report(account,a) then (account,a) -> a; then (account,b) -> ""; then (account,c) -> "" (stays cleared)
func TestReportResource_CallShadowsEntry(t *testing.T)      // With then WithCall: report lands on the Call, Entry.Resource()==""
func TestSetVerbAndMarkFailed(t *testing.T)                 // on a Call: Action().Verb==VerbUnarchived, Failed()==true; on a bare Entry ctx: SetVerb is kept on the Entry (read back by the middleware), MarkFailed has no effect, no panic
func TestReserveCall_FirstFree(t *testing.T)    // reserve counts calls: first ReserveCall nil without calling reserve; second calls reserve and returns its error
```
`internal/web/middleware/appaccess_test.go` (add):
```go
func TestAppAccessRoutes_ZeroValueDenies(t *testing.T) // AppAccessRoutes["POST /api/v1/x/y"] == AppRoute{}; AppDenied == 0
func TestRouteAction(t *testing.T) // POST create-transaction -> {transaction, added, write}; POST import/preview-rule -> {import_rule, previewed, read};
                                   // GET user/get-session-list (denied) -> Generic(KindRead); POST user/update-password -> Generic(KindWrite)
```
`internal/test/apiparity/app_access_guard_test.go` (adapt the four comparisons to `.Access`, add):
```go
func TestGuard_EveryAppAllowedRouteHasAnAction(t *testing.T) // Access==AppAllowed => Subject.Valid() && Verb.Valid() && Kind in {read,write} && Subject != SubjectRequest && Verb != VerbDenied
func TestGuard_AppDeniedRoutesCarryNoAction(t *testing.T)    // Access==AppDenied => Subject=="" && Verb=="" && Kind==""
func TestGuard_ReadKindUsesReadVerbs(t *testing.T)           // Kind==read => Verb in {read, previewed, exported}; Kind==write => Verb != read
func TestGuard_AppAllowedCount(t *testing.T)                 // exactly 141 AppAllowed entries (a deliberate edit of this number accompanies any table change)
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/shared/activity/ ./internal/web/middleware/ ./internal/test/apiparity/ -run 'TestSets|TestGeneric|TestOutcome|TestEntry|TestReport|TestSetVerbAndMarkFailed|TestReserveCall|TestAppAccess|TestRouteAction|TestGuard_'`
Expected: FAIL (package `activity` missing, `AppRoute` undefined).

- [ ] **Step 3: Implement** the package per Shared contracts and the table above; `RouteAction` returns the allowed route's action, else `activity.Generic(KindRead)` for GET and `Generic(KindWrite)` otherwise.

- [ ] **Step 4: Run them to see them pass**, plus `go test ./internal/test/archtest/ ./internal/web/... ./internal/test/apiparity/ -run 'Guard|Arch|Auth'` and `go vet ./internal/shared/... ./internal/web/...`.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/shared/activity internal/web/middleware/appaccess.go internal/web/middleware/appaccess_test.go internal/web/middleware/auth.go internal/test/apiparity/app_access_guard_test.go
git commit -m "feat: activity action model; every app-allowed route names its subject, verb and kind"
```

### Task 2: MCP tool actions

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `internal/web/mcp/actions.go`, `internal/web/mcp/actions_test.go`, `internal/test/mcpparity/actions_test.go`
- Modify: `internal/{account,budget,category,connection,currency,label,payee,tag,transaction,user}/mcp/mcp.go` (every `sdk.AddTool(s, …)` becomes `webmcp.AddTool(s, …, webmcp.ToolAction{…}, …)`), `internal/test/mcpparity/annotations_test.go` (doc comment only: the helper is `webmcp.AddTool`)

**Interfaces:**
- Consumes: Task 1 `activity` codes.
- Produces: `webmcp.ToolAction`, `webmcp.AddTool`, `webmcp.ToolActionFor` (Shared contracts).

`AddTool` records the action in a package-level registry keyed by tool name (mutex-guarded; re-registering a name with the same action is a no-op, with a different action panics) and calls `sdk.AddTool`. It panics at registration when the subject or verb is not in the closed sets, when a read-only tool's verb is not `read`, or when a write tool's verb is `read`. Kind comes from `t.Annotations.ReadOnlyHint`. Nothing is added to the tool definition: `tools/list` output is byte-identical.

**The MCP action table (all 50 tools):**

| Tool | Annotation | Subject | Verb |
|---|---|---|---|
| list_accounts | read-only | account | read |
| create_account | write | account | added |
| list_budgets | read-only | budget | read |
| get_budget | read-only | budget | read |
| get_budget_plan | read-only | plan | read |
| create_budget | write | budget | added |
| update_budget | write | budget | changed |
| create_folder | write | budget_folder | added |
| update_folder | write | budget_folder | changed |
| create_envelope | write | envelope | added |
| update_envelope | destructive | envelope | changed |
| set_limit | write | plan | changed |
| list_budget_comments | read-only | comment | read |
| create_budget_comment | write | comment | added |
| update_budget_comment | write | comment | changed |
| delete_budget_comment | destructive | comment | deleted |
| move_element | write | budget_element | moved |
| clone_budget | write | budget | copied |
| archive_budget | write | budget | archived |
| unarchive_budget | write | budget | unarchived |
| add_budget_account | destructive | budget_account | added |
| remove_budget_account | destructive | budget_account | removed |
| list_categories | read-only | category | read |
| create_category | write | category | added |
| merge_category | destructive | category | merged |
| update_category | write | category | changed |
| set_category_archived | write | category | archived (run time: unarchived when `archived` is false) |
| list_connections | read-only | connection | read |
| list_currencies | read-only | currency | read |
| list_labels | read-only | label | read |
| create_label | write | label | added |
| merge_label | destructive | label | merged |
| update_label | write | label | changed |
| set_label_archived | write | label | archived (run time) |
| list_payees | read-only | payee | read |
| create_payee | write | payee | added |
| merge_payee | destructive | payee | merged |
| update_payee | write | payee | changed |
| set_payee_archived | write | payee | archived (run time) |
| list_tags | read-only | tag | read |
| create_tag | write | tag | added |
| merge_tag | destructive | tag | merged |
| update_tag | write | tag | changed |
| set_tag_archived | write | tag | archived (run time) |
| list_transactions | read-only | transaction | read |
| create_transaction | write | transaction | added |
| update_transaction | destructive | transaction | changed |
| delete_transaction | destructive | transaction | deleted |
| bulk_update_transactions | destructive | transaction | changed |
| get_user | read-only | profile | read |

The four `set_*_archived` handlers call `activity.SetVerb(ctx, activity.VerbUnarchived)` in their `!in.Archived` branch (a no-op until Task 6 installs Calls).

- [ ] **Step 1: Write the failing tests**

`internal/web/mcp/actions_test.go`:
```go
func TestAddTool_RecordsActionWithKindFromAnnotation(t *testing.T) // ReadOnlyTool "t_list" {category, read} -> ToolActionFor = {category, read, read}; WriteTool "t_add" {category, added} -> kind write
func TestAddTool_PanicsOnMismatch(t *testing.T) // read-only + VerbAdded panics; write + VerbRead panics; Subject("x") panics; same name re-added with another action panics
func TestAddTool_ToolsListUnchanged(t *testing.T) // tools/list JSON of a server built with AddTool equals one built with sdk.AddTool for the same tool
```
`internal/test/mcpparity/actions_test.go`:
```go
func TestEveryToolHasAnActivityAction(t *testing.T) // tools/list through the harness (session token, as TestEveryToolIsAnnotated): 50 tools, each ToolActionFor(name) ok; read-only <=> Kind==read
func TestActivityCodesAreAllUsed(t *testing.T)      // every activity.Subjects()/Verbs() value appears in middleware.AppAccessRoutes or a registered tool action, or is the generic SubjectRequest/VerbDenied
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/web/mcp/ ./internal/test/mcpparity/ -run 'TestAddTool|TestEveryToolHasAnActivityAction|TestActivityCodesAreAllUsed'`
Expected: FAIL (`AddTool` undefined).

- [ ] **Step 3: Implement** `actions.go` and convert the 50 registrations per the table.

- [ ] **Step 4: Run** the tests above plus `go test ./internal/test/mcpparity/` (goldens must not move: no `UPDATE_GOLDEN`) and `go vet ./internal/...`.
Expected: PASS, `git status` shows no golden change.

- [ ] **Step 5: Commit**

```bash
git add internal/web/mcp internal/*/mcp/mcp.go internal/test/mcpparity
git commit -m "feat: every MCP tool declares its activity subject and verb"
```

### Task 3: Subject and verb catalogue keys

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `internal/test/i18ntest/activity_keys_test.go`
- Modify: `locales/{de,en,es,fr,it,nl,pl,pt,ru,uk,zh}.json` (under `apps.activity`)

**Interfaces:**
- Consumes: `activity.Subjects()`, `activity.Verbs()` (Task 1).
- Produces: keys `apps.activity.subject.<code>`, `apps.activity.subjects.<code>`, `apps.activity.verb.<code>` for Task 11.

English values (`subject` / `subjects`): account Account / Accounts; budget Budget / Budgets; budget_account Budget account / Budget accounts; budget_element Budget row / Budget rows; budget_folder Budget folder / Budget folders; category Category / Categories; comment Budget comment / Budget comments; connection Connection / Connections; currency Currency / Currencies; currency_rate Exchange rate / Exchange rates; debt Debt / Debts; debt_rate_change Debt rate change / Debt rate changes; debt_statement Debt statement / Debt statements; envelope Envelope / Envelopes; folder Account folder / Account folders; import_event Bank transaction / Bank transactions; import_rule Import rule / Import rules; import_run Import history / Import history; import_suggestion Rule suggestion / Rule suggestions; label Label / Labels; notification Notification / Notifications; payee Payee / Payees; plan Plan / Plans; profile Profile / Profile; recurring Recurring payment / Recurring payments; report Report / Reports; request Request / Requests; settings Settings / Settings; tag Tag / Tags; transaction Transaction / Transactions.

Verbs (lowercase, they follow "Subject: "): read "read", added "added", changed "changed", deleted "deleted", moved "moved", merged "merged", archived "archived", unarchived "unarchived", hidden "hidden", shown "shown", reordered "reordered", imported "imported", exported "exported", previewed "previewed", skipped "skipped", restored "restored", retried "retried", discarded "discarded", applied "applied", accepted "accepted", dismissed "dismissed", posted "posted", completed "completed", reopened "reopened", reset "reset", paid_off "paid off", copied "copied", removed "removed", denied "denied".

Translations use the participle form that reads after a colon with no agreement (ru "добавлено"-style neuter impersonal forms, de "hinzugefügt", fr "ajouté", pl/uk neuter impersonal). Match the terms the catalogue already uses for the same things (Settings pages, `budgets.*`, `debts.*`, `imports.*`).

- [ ] **Step 1: Write the failing test** `TestActivityKeysCovered`:
```go
// for every language: each activity.Subjects() s has non-empty apps.activity.subject.<s> and apps.activity.subjects.<s>;
// each activity.Verbs() v has non-empty apps.activity.verb.<v>;
// no key under apps.activity.subject., apps.activity.subjects. or apps.activity.verb. names a code outside the sets.
```

- [ ] **Step 2: Run** `go test ./internal/test/i18ntest/ -run TestActivityKeysCovered` — Expected: FAIL (keys missing).

- [ ] **Step 3: Add the 89 keys to all 11 catalogues.**

- [ ] **Step 4: Run** `go test ./internal/test/i18ntest/` — Expected: PASS (parity, placeholders and the new test).

- [ ] **Step 5: Commit**

```bash
git add locales internal/test/i18ntest/activity_keys_test.go
git commit -m "feat: activity subject and verb names in all 11 languages"
```

### Task 4: Schema, repository writes, purge statement, data import

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261209000000.sql`, `internal/infra/storage/migrations/pgsql/20261209000000.sql`, `internal/infra/storage/migrations/migration_20261209_test.go`, `internal/infra/storage/sqlc/query/sqlite/app_activity.sql`, `internal/infra/storage/sqlc/query/pgsql/app_activity.sql`, generated `internal/infra/storage/sqlc/gen/{sqlite,pgsql}/app_activity.sql.go`, `internal/authserver/repo/activity.go`, `internal/authserver/repo/activity_test.go`, `internal/model/app_activity.go`, `internal/model/app_activity_test.go`
- Modify: `internal/authserver/repository.go` (add `ActivityRepository`), `internal/authserver/repo/{repo.go,sqlite.go,pgsql.go}` (querier entries), `internal/infra/storage/sqliteimport/import_test.go`

**Interfaces:**
- Consumes: `activity` codes (Task 1).
- Produces: `model.AppActivityRow`, `model.AppActivityName`, `model.ActivityDay`, `model.ActivityDays`, `model.AppActivityRetention`, and the list types `model.AppActivityQuery`, `model.AppActivityPosition`, `model.AppActivityEntry` exactly as in Shared contracts (declared here so the interface compiles); `authserver.ActivityRepository` with `WriteActivity`, `WriteActivityRow`, `PurgeActivity`, `ActivityWatermark`, `ActivityClients` implemented now (`ListActivity` is declared here and implemented in Task 9, returning `errors.New("not implemented")` until then); `authserverrepo.NewActivityRepo(driver string, tx *backend.TxManager) *ActivityRepo`.

SQLite DDL (PostgreSQL: `UUID` for `id`, `user_id`, `client_id`, `grant_id`; `TIMESTAMP(0) WITHOUT TIME ZONE` for `occurred_at`; `INTEGER` count; same names):
```sql
-- Activity of OAuth clients (embedded apps, MCP clients): ids and codes only.
-- No foreign key to clients or grants, so history outlives an uninstalled app.
CREATE TABLE app_activity
(
    id              TEXT NOT NULL
    , user_id       TEXT NOT NULL
    , client_id     TEXT NOT NULL
    , grant_id      TEXT NOT NULL
    , app_name      TEXT NOT NULL
    , subject       TEXT NOT NULL
    , verb          TEXT NOT NULL
    , kind          TEXT NOT NULL
    , outcome       TEXT NOT NULL
    , count         INTEGER DEFAULT 1 NOT NULL
    , resource_type TEXT DEFAULT NULL
    , resource_id   TEXT DEFAULT NULL
    , fold_key      TEXT DEFAULT NULL
    , occurred_at   DATETIME NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , CHECK (kind IN ('read', 'write'))
    , CHECK (outcome IN ('ok', 'refused', 'failed'))
    , CHECK (count >= 1)
);
CREATE INDEX IDX_app_activity_user_occurred ON app_activity (user_id, occurred_at);
CREATE INDEX IDX_app_activity_user_client ON app_activity (user_id, client_id, id);
CREATE INDEX IDX_app_activity_occurred ON app_activity (occurred_at);
CREATE UNIQUE INDEX UNIQ_app_activity_fold_key ON app_activity (fold_key);
```

sqlc queries (both engines; `?` vs `$n`):
- `InsertAppActivity :exec` — `INSERT INTO app_activity (…14 columns…) SELECT ?, …, ? WHERE EXISTS (SELECT 1 FROM users WHERE id = ?)`.
- `UpsertFoldedAppActivity :exec` — the same `INSERT … SELECT … WHERE EXISTS …` plus `ON CONFLICT (fold_key) DO UPDATE SET count = app_activity.count + excluded.count`. If sqlc rejects the statement on an engine, keep that one statement hand-written in `repo/activity.go` with the same text.
- `PurgeAppActivity :execrows` — `DELETE FROM app_activity WHERE id IN (SELECT id FROM app_activity WHERE occurred_at < ? LIMIT ?)`.
- `GetAppActivityWatermark :one` — `SELECT id FROM app_activity WHERE user_id = ? ORDER BY id DESC LIMIT 1` (PostgreSQL has no `max(uuid)`).
- `ListAppActivityClients :many` — client id and the app name of each client's newest row for the user: `SELECT a.client_id, a.app_name FROM app_activity a WHERE a.user_id = ? AND a.id = (SELECT b.id FROM app_activity b WHERE b.user_id = a.user_id AND b.client_id = a.client_id ORDER BY b.id DESC LIMIT 1)` with NO `ORDER BY` on the name (PostgreSQL's locale collation differs from SQLite's binary one; the use case sorts in Go).

`model.AppActivityApp{ID vo.Id; Name string}` (json `id`, `name`) is declared in `internal/model/app_activity_dto.go` here (Task 9 adds the rest of that file).

`WriteActivity` runs all rows in one `TxManager` transaction (rows with `FoldKey != ""` upsert, others insert); `WriteActivityRow` writes one row outside a transaction.

- [ ] **Step 1: Write the failing tests**

`internal/model/app_activity_test.go`:
```go
func TestAppActivityName(t *testing.T) // manifest {"name":"Notes\u0000​"} + client "x" -> "Notes"; invalid manifest -> client name; nil manifest -> client name; 70-rune name -> 60 runes; "\tCal\n" -> "Cal"
func TestActivityDays_DST(t *testing.T) // loc Europe/Berlin, now 2026-03-30 12:00 UTC, n 3: keys 2026-03-30, 2026-03-29, 2026-03-28;
                                       // 2026-03-29 = [2026-03-28 23:00 UTC, 2026-03-29 22:00 UTC) (23 h); 2026-03-28 = [2026-03-27 23:00, 2026-03-28 23:00); End of each == Start of the newer one
func TestActivityDays_UTC(t *testing.T) // loc UTC, now 2026-12-07 00:00:00: first key 2026-12-07 [00:00, next 00:00), len == n
```
`internal/authserver/repo/activity_test.go` (engine-agnostic through `dbtest.New`):
```go
func TestActivityRepo_WriteAndClients(t *testing.T)              // two clients; the clients list names each client's newest app_name (compared as a set, no order asserted)
func TestActivityRepo_FoldAddsCountKeepsIDAndTime(t *testing.T)  // two batches with fold_key K count 1 then count 3: one row, count 4, id and occurred_at of the first
func TestActivityRepo_DeletedUserRowSkippedOthersKept(t *testing.T) // batch of rows for users A, B(deleted from users), A: no error; A's 2 rows stored, none for B
func TestActivityRepo_UserDeletionCascades(t *testing.T)         // DELETE FROM users WHERE id = A removes A's rows
func TestActivityRepo_NoClientForeignKey(t *testing.T)           // a row whose client_id and grant_id exist nowhere is stored
func TestActivityRepo_PurgeInBatches(t *testing.T)               // 5 old + 2 new rows, limit 2: returns 2,2,1,0 over four calls; the 2 new rows remain
func TestActivityRepo_Watermark(t *testing.T)                    // empty -> ok false; after writes -> the largest id; another user's rows ignored
```
`migration_20261209_test.go`: the table and its four indexes exist on SQLite (and on PostgreSQL in the `_pgsql` variant if the package splits them like `migration_20261208_*`); inserting `kind='x'` fails the CHECK.
`sqliteimport/import_test.go`: `TestImport_CopiesAppActivity` — a source row with count 7, a fold key and a NULL resource copies to PostgreSQL with the same values.

- [ ] **Step 2: Run** `go test ./internal/model/ ./internal/authserver/repo/ ./internal/infra/storage/... -run 'AppActivity|ActivityDays|ActivityRepo|20261209|CopiesAppActivity'` — Expected: FAIL.

- [ ] **Step 3: Implement**: migrations, queries, `sqlc generate` (config `internal/infra/storage/sqlc/sqlc.yaml`), adapters, `ActivityRepo`, model helpers.

- [ ] **Step 4: Run** the same command on SQLite, then on PostgreSQL with the pgsql command from Global Constraints for `./internal/authserver/repo/ ./internal/infra/storage/...`. Also `go test ./internal/test/archtest/`.
Expected: PASS on both engines.

- [ ] **Step 4b: Upgrade coverage.** The upgrade suite compares an upgraded database's schema with a fresh install's on both engines, so the new table is covered without registering anything (no entry in `intended`: no released read changes; the new route has no released baseline). Run `make test-upgrade` with `DATABASE_TEST_PGSQL_URL` set to the pgsql URL above (it downloads release binaries; if the network is unavailable, note it for the controller, CI runs it). Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/infra/storage internal/authserver/repo internal/authserver/repository.go internal/model/app_activity.go internal/model/app_activity_test.go internal/model/app_activity_dto.go
git commit -m "feat: app_activity table on both engines with batch insert, folding and purge"
```

### Task 5a: Attribution, the app name and the request accumulator

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `internal/web/middleware/activity.go`, `internal/web/middleware/activity_test.go`
- Modify:
  - `internal/web/middleware/middleware.go` (`Recover` calls `activity.FromContext(r.Context()).MarkPanic()` first thing in its recover branch; package doc chain order), `internal/web/middleware/accesslog.go` (`func (w *logResponseWriter) Status() int`), `internal/web/middleware/auth.go` (attribution, `Admit`), `internal/web/router/router.go` (`Deps.Activity`, chain)
  - `internal/model/token.go` (`Principal.AppName`), `internal/model/app.go` (`GrantApp.Name`)
  - sqlc `GetOAuthGrantApp` on both engines (select `c.name, c.app_manifest` too), regenerated code, the row type and both adapters in `internal/authserver/repo/{repo.go,sqlite.go,pgsql.go}`, and the mapping in `Repo.GetGrantApp` (`internal/authserver/repo/repo.go:642`, which fills `Name` through `model.AppActivityName`)
  - `internal/authserver/repo/repo_integration_test.go:813-819` (the three struct-equality assertions on `model.GrantApp` gain the expected `Name`)
  - `internal/authserver/appgrant.go` (`GrantApp` returns `(model.GrantApp, error)`), `internal/authserver/appgrant_test.go`, `internal/authserver/userinstall_test.go` (four call sites)
  - `internal/server/glue_readscope.go` (`GrantAppResolver.GrantApp(ctx, grantID) (model.GrantApp, error)`; the gate copies `ClientID`, `AppOrigin` and `Name` into the principal), `internal/server/glue_readscope_test.go` (`fakeGrantApps`), `internal/server/glue_timezone_test.go:111` (`stubGrantApp` to the new signature)

**Interfaces:**
- Consumes: Task 1 (`activity`, `RouteAction`), Task 4 (`model.AppActivityName`).
- Produces: `middleware.Activity`, `Service.GrantApp(ctx, grantID) (model.GrantApp, error)`, `Principal.AppName`, `router.Deps.Activity` (nil until Task 5b wires the recorder).

Rules:
- Global chain becomes `RequestID → AccessLog → Activity → Recover → CORS → Timezone → Language`. `Activity` must not wrap the response writer (`Recover` and `httpx.WriteError` type-assert `*logResponseWriter`); it reads the status through an unexported `interface{ Status() int }`. Missing (test writers): treat as `http.StatusOK` unless `Panicked`.
- `AuthWith`: right after the existing log attributes, when `p.GrantID != nil && p.ClientID != nil`, call `entry.Attribute(activity.Attribution{UserID, ClientID, GrantID, AppName: p.AppName}, reserve)` (reserve is wired in Task 7; pass nil now). Call `entry.Admit()` immediately before `serveIdempotent` / `next.ServeHTTP`.
- `Activity` finalizes after `next` returns, once:
  - nothing if not attributed or `r.URL.Path == AppLauncherPath`;
  - `OverCeiling()`: one `Event{Action: Generic(KindRead), Outcome: refused, Folded: true}`;
  - `r.URL.Path == MCPPath`: not admitted → one event `Generic(KindWrite)` with the status outcome; admitted → nothing (the MCP edge records its tool calls itself);
  - otherwise not admitted (refused by authorization before dispatch) → one event with `Generic(kind by method)`, outcome by status, no resource; admitted → one event with `RouteAction(r.Method, r.URL.Path)` (generic for an app-denied route), the run-time verb from `SetVerb` when the action is not generic, outcome `failed` if `Panicked()` else `OutcomeForStatus(status)`, and `entry.Resource()` unless the action is generic.

- [ ] **Step 1: Write the failing tests**

`internal/web/middleware/activity_test.go` (stub authenticator like `scopedAuthn` in `auth_scope_test.go`, a fake sink collecting events; chain `AccessLog → Activity(sink) → Recover → AuthWith(authn) → handler`):
```go
func TestActivity_SessionTokenRecordsNothing(t *testing.T)           // GrantID nil -> 0 events
func TestActivity_WriteTokenAllowedRoute(t *testing.T)               // write scope, app origin, POST /api/v1/transaction/create-transaction, handler 200 -> 1 event {transaction, added, write}, ok, attribution ids and AppName "Notes"
func TestActivity_DispatchedRefusalKeepsRouteAction(t *testing.T)    // handler 400 -> {transaction, added, write} refused; handler 404 -> same, refused; handler 500 -> failed
func TestActivity_PanicAfterHeadersIsOneFailedEvent(t *testing.T)    // handler writes 200 + body, then panics -> exactly 1 event, outcome failed
func TestActivity_DeniedRouteIsGeneric(t *testing.T)                 // write token, POST /api/v1/user/update-password -> 401; 1 event Generic(KindWrite), refused, ResourceType ""
func TestActivity_ScopeRefusalOnAllowedRouteIsGeneric(t *testing.T)  // read token, POST create-transaction -> 401; event Generic(KindWrite), refused (not transaction/added)
func TestActivity_ReadTokenRead(t *testing.T)                        // read token, GET /api/v1/transaction/get-transaction-list -> {transaction, read, read}, ok
func TestActivity_ReadonlyAndOriginRefusalsAreGeneric(t *testing.T)  // level readonly POST allowed route -> 402 + Generic(KindWrite) refused; Origin mismatch on GET allowed route -> 401 + Generic(KindRead) refused
func TestActivity_InvalidTokenAndLauncherNotRecorded(t *testing.T)   // authenticator error -> 0 events; POST set-app-launcher with write token -> 0 events
func TestActivity_ResourceAndVerbFromEntry(t *testing.T)             // handler calls ReportResource(ctx, SubjectAccount, id) and SetVerb(ctx, VerbRemoved) on POST account/delete-account -> {account, removed, write}, ResourceID id
func TestActivity_GenericIgnoresResourceAndVerb(t *testing.T)        // handler on an app-denied route reports a resource and a verb -> event generic, no resource, verb denied
func TestActivity_MCPRefusedBeforeDispatch(t *testing.T)             // POST /mcp with write token (scope refuses) -> 1 event Generic(KindWrite) refused
func TestActivity_MCPAdmittedRecordsNothing(t *testing.T)            // mcp token, AllowMCPScope, handler 200 -> 0 events at the HTTP level
```
`internal/authserver/appgrant_test.go`: `TestGrantApp` asserts `Name` = manifest name for the embeddable Notes app and = client name for a plain MCP client. `repo_integration_test.go`: the updated equalities. `glue_readscope_test.go`: the gate copies `Name` into `Principal.AppName`.

- [ ] **Step 2: Run** `go test ./internal/web/middleware/ ./internal/authserver/... ./internal/server/ -run 'TestActivity|TestGrantApp|GrantApp|Scope|Timezone'` — Expected: FAIL.

- [ ] **Step 3: Implement** per the rules above; `sqlc generate`.

- [ ] **Step 4: Run** the same on SQLite and the pgsql command for `./internal/authserver/repo/`, plus `go test ./internal/web/... ./internal/test/apiparity/ ./internal/test/mcpparity/` (goldens unchanged) and `go vet ./...`.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/web internal/authserver internal/model internal/server internal/infra/storage/sqlc
git commit -m "feat: attribute OAuth requests to their grant and app name in a request accumulator"
```

### Task 5b: The recorder

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `internal/authserver/activity_recorder.go`, `internal/authserver/activity_recorder_test.go`, `internal/authserver/activity_recorder_pgsql_test.go` (runs only when the engine is PostgreSQL)
- Modify: `internal/server/server.go` (repo and recorder construction, `Workers.Activity`, `router.Deps.Activity`), `internal/serve/serve.go`

**Interfaces:**
- Consumes: Task 4 (`ActivityRepository`, `NewActivityRepo`), Task 5a (`router.Deps.Activity`).
- Produces: `NewActivityRecorder`/`Record`/`Start`/`Flush`, `ActivityRecorderOptions{QueueSize, BatchSize, FoldKeys int; FlushTimeout, DrainTimeout time.Duration}` (zero = 4096, 200, 1024, 5 s, 5 s), `Workers.Activity`.

Rules:
- `Record` stamps `clock.Now().UTC()` truncated to the second. A folded event goes to the fold map (key and minute computed here; existing key → count+1; new key at a full map → dropped) and signals the writer through a 1-buffered channel with a non-blocking send; any other event is a non-blocking send to the queue (full → dropped). `Record` never blocks: SQLite runs one connection, and a request holding a transaction must never wait for the writer.
- Drop accounting: one counter for queue drops, fold-map drops and rows lost to a spent flush budget; if no drop WARN was logged in the last minute, log `slog.Warn("app activity dropped", "dropped", n)` and reset the counter.
- The writer wakes on a queued event or the fold signal, takes up to `BatchSize` queued events without waiting, swaps out the fold map, mints ids (`vo.NewId()`) in order, and writes everything in one `WriteActivity` call (fold rows carry their accumulated count) under ONE `FlushTimeout` context detached from any request. On error it logs `slog.Warn("app activity write failed", "err_type", …, "rows", n)` and retries each row with `WriteActivityRow` under the same context; when the context is done the remaining rows are counted as dropped.
- `Start` returns a done channel; after ctx ends it flushes under ONE `DrainTimeout` context (fresh background), then closes done. The queue channel is never closed. `Flush(ctx)` writes everything queued and folded now (tests).
- `serve.go`: `recorderCtx, stopRecorder := context.WithCancel(context.Background())`; `defer stopRecorder()`; `recorderDone := workers.Activity.Start(recorderCtx)` before the listeners start. After the `s.Shutdown` loop: `stopRecorder()`, then wait for `recorderDone` or `shutdownCtx.Done()` (WARN `app activity writer did not stop before the shutdown deadline`). All of this precedes the deferred `db.Close()`.

- [ ] **Step 1: Write the failing tests**

`internal/authserver/activity_recorder_test.go` (fake `ActivityRepository`, fake clock, captured slog handler, unless stated):
```go
func TestRecorder_FlushWritesInQueueOrderWithIncreasingIDs(t *testing.T) // 3 events -> one WriteActivity call, ids strictly increasing, OccurredAt == clock time truncated to seconds
func TestRecorder_FoldedEventsFoldInMemory(t *testing.T)  // 5 folded events of grant G at 10:04:01..10:04:59 -> queue length 0; one flush writes ONE row: FoldKey "<G>@2026-12-07 10:04", OccurredAt 10:04:00, Count 5, generic read refused
func TestRecorder_FloodingGrantBesideOthers(t *testing.T) // 100000 folded events of G plus 10 normal events each of H and I, then Flush -> one WriteActivity call holding 21 rows (1 fold row Count 100000 + 20 normal), H and I rows intact, no drop counted
func TestRecorder_FoldMapFullDropsNewKeys(t *testing.T)   // FoldKeys 2: folded events for 3 grants -> 2 fold rows with exact counts; the third grant's events counted as dropped, one WARN "app activity dropped"
func TestRecorder_FullQueueDropsAndWarnsOncePerMinute(t *testing.T) // QueueSize 1, no writer: 5 Record calls return at once; one WARN with dropped=1 first, no second WARN within the minute; after clock +61 s the next drop WARNs with the accumulated count
func TestRecorder_BatchErrorFallsBackPerRow(t *testing.T) // WriteActivity errors, WriteActivityRow fails for row 2 only -> rows 1 and 3 written, one WARN "app activity write failed"
func TestRecorder_FlushBudgetCoversFallback(t *testing.T) // WriteActivity errors, each WriteActivityRow blocks until ctx is done; FlushTimeout 50ms, 10 rows -> Flush returns within 1 s, the context seen by the repo is done, 10 rows counted as dropped
func TestRecorder_DrainOnStop(t *testing.T)               // Start, Record 10, cancel ctx -> done closes; repo holds all 10
func TestRecorder_DrainIsBounded(t *testing.T)            // repo blocks until ctx is done, DrainTimeout 50ms -> done closes within 1 s of cancel
```
`internal/authserver/activity_recorder_pgsql_test.go` (real repo on PostgreSQL; skipped on SQLite):
```go
func TestRecorder_PGDeletionRacingInsertKeepsOthers(t *testing.T) // 30 rounds: create user B; queue 20 events alternating users A and B; delete B concurrently with Flush ->
                                                                 // every round A gains exactly 10 rows; after each round no row has user_id B; Flush never returns an error to the caller
```

- [ ] **Step 2: Run** `go test ./internal/authserver/ -run TestRecorder` — Expected: FAIL.

- [ ] **Step 3: Implement** per the rules above, and wire it: `server.go` builds `authserverrepo.NewActivityRepo(cfg.DatabaseDriver, txm)` and the recorder, sets `router.Deps.Activity` and `Workers.Activity`.

- [ ] **Step 4: Run** the same on SQLite and with the pgsql command for `./internal/authserver/`, plus `go test ./internal/serve/... ./internal/server/ ./internal/test/apiparity/` (goldens unchanged) and `go vet ./...`.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/authserver internal/server/server.go internal/serve/serve.go
git commit -m "feat: bounded activity queue, in-memory folding and one batching writer"
```

### Task 6: MCP instrumentation, resource reports and recording with real tokens

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `internal/web/mcp/activity.go`, `internal/web/mcp/activity_test.go`, `internal/test/activitytest/recording_test.go`, `internal/test/activitytest/doc.go`
- Modify: `internal/web/mcp/mcp.go` (`NewHandler(register, sink)`; `srv.AddReceivingMiddleware(toolActivity(sink))` after `register(srv)`), `internal/web/mcp/mcp_test.go` and `internal/server/server.go` (call sites: tests pass nil, the server passes the recorder), `internal/web/mcp/helpers.go` (`activity.MarkFailed(ctx)` in `MapErr`'s internal branch and in `UserID`'s missing-user branch), `internal/account/{create,update,delete,move}.go`, `internal/transaction/{create,update,delete,move}.go` and `internal/debt/reconcile.go` (resource reports and run-time verbs at the places listed below), `internal/test/apiparity/harness.go` (option `WithActivity()`, method `FlushActivity(t)`), `internal/test/apiparity/fixture_apps.go` (`SeedMCPToken(t, h)`: an `mcp`-scope OAuth token `MCPToken`/`MCPTokenID` on the existing `OAuthGrantID`)

**Interfaces:**
- Consumes: Task 2 (`ToolActionFor`), Task 5a (`Activity`, `SetVerb` honoured by the Entry), Task 5b (recorder, `Workers.Activity`).
- Produces: `webmcp.NewHandler(register, sink)`, `apiparity.WithActivity`, `(*Harness).FlushActivity(t *testing.T)`, `apiparity.SeedMCPToken`, `apiparity.MCPToken` (Shared contracts).

Resource reports and run-time verbs (only after the access check passed AND the write happened; after the commit where the method rebuilds its response after committing):

| Use case | Where | Report |
|---|---|---|
| `account.CreateAccount` (`create.go`) | after `s.tx.WithTx(...)` returns nil (line ~143), before the result is built | `ReportResource(ctx, SubjectAccount, id)` |
| `account.UpdateAccount` (`update.go`) | after its `WithTx` returns nil (line ~132) | account, the request's id |
| `account.DeleteAccount` (`delete.go:29-59`) | owner branch: after its `WithTx` returns nil; non-owner branch: after `RevokeOwnAccess` returns nil, plus `SetVerb(ctx, VerbRemoved)` | account, `id` |
| `account.MoveAccount` (`move.go:46-70`) | set a local `moved := true` inside `if visible` after `reorderAccount` succeeds; report after `WithTx` returns nil only when `moved` (an inaccessible or guessed id is a silent no-op and reports nothing) | account, `accountID` |
| `transaction.createTransaction` (`create.go`, both public entries) | after `WithTx` returns nil (line ~111), before `toResult`, so a failing presenting read cannot lose it | `ReportResource(ctx, SubjectTransaction, created.ID)` |
| `transaction.updateTransaction` (`update.go`, both public entries) | after its `WithTx` returns nil (line ~190) | transaction, the request's id |
| `transaction.DeleteTransaction` (`delete.go`) | after its `WithTx` returns nil (line ~54) | transaction, the request's id |
| `transaction.MoveTransaction` (`move.go`) | after its `WithTx` returns nil (line ~125); access is checked inside it | transaction, the request's id |
| `debt.storeStatement` (`reconcile.go`, reached from `reconcileDebt`) | when the loop over `snaps[1:]` finds a statement of the same date and `UpdateSnapshot` succeeds: `SetVerb(ctx, VerbChanged)`; no resource | — |

`toolActivity` (receiving middleware) for `method == "tools/call"` only: action = `ToolActionFor(name)` (name from the checked `GetParams` assertion in Shared contracts) or `activity.Generic(KindWrite)`; `ctx, call := activity.WithCall(ctx, action)`; a deferred `recover` logs `slog.Error("mcp tool panic", "tool", name, "err_type", fmt.Sprintf("%T", rec), "stack", string(debug.Stack()))` (a static message, never the recovered value, which can carry financial text or arguments), returns `&sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: `{"message":"Internal error"}`}}}, nil` and records `failed`. Outcome: a returned error → `refused` (unknown tool, protocol errors); `IsError` → `failed` if `call.Failed()` else `refused`; otherwise `ok`. When the request entry is attributed: before dispatch, `entry.ReserveCall()`; on error answer `isError` with `{"message":"Too many attempts. Try again later."}` and `sink.Record` a folded event instead of dispatching; after dispatch (and after a recovered panic) `sink.Record(activity.Event{Attribution, Action: call.Action(), Outcome, ResourceType/ID from call.Resource() unless generic})`, from the tool's own goroutine, so a client that disconnects mid-call cannot lose the row. Unattributed requests (sessions, PATs) and a nil sink get the panic recovery only.

`WithActivity()` makes the harness build through `server.Build` (keeping `Workers`) instead of `BuildAPI`; `FlushActivity` calls `Workers.Activity.Flush(ctx)`. Without the option nothing changes.

- [ ] **Step 1: Write the failing tests**

`internal/web/mcp/activity_test.go` (a `NewHandler` with test tools via `AddTool` and a fake sink, wrapped in a tiny handler that installs an attributed `activity.Entry`):
```go
func TestToolActivity_OkRefusedFailed(t *testing.T)  // ok tool -> ok; tool returning MapErr(errs.NewValidation(...)) -> refused; MapErr(errors.New("db")) -> failed
func TestToolActivity_PanicRecovered(t *testing.T)   // tool panicking with "SECRET-MARKER 12.34" -> response isError {"message":"Internal error"}, event failed, server answers the next request; the captured log holds "mcp tool panic" and err_type, never "SECRET-MARKER"
func TestToolActivity_UnknownToolIsGeneric(t *testing.T) // tools/call "nope" -> 1 event Generic(KindWrite), refused
func TestToolActivity_ProtocolTrafficNotRecorded(t *testing.T) // initialize, tools/list, prompts/list, ping -> 0 events
func TestToolActivity_RunTimeVerb(t *testing.T)      // tool calling activity.SetVerb(ctx, VerbUnarchived) -> event verb unarchived
func TestToolActivity_SchemaInvalidArgsRefused(t *testing.T) // wrong argument type -> isError result, refused, tool's own action
func TestToolActivity_ClientGoneMidCallStillRecorded(t *testing.T) // tool blocks on a channel; cancel the HTTP request; release the tool -> the sink receives one ok event
func TestToolActivity_SessionNotRecorded(t *testing.T)   // entry not attributed -> sink receives nothing
```
`internal/test/activitytest/recording_test.go` (`apiparity.NewHarness(t, dbtest.New(t), apiparity.WithActivity())`, rows read back with `db.Rebind` SQL after `FlushActivity`):
```go
func TestActivityRecording_RESTWriteToken(t *testing.T)  // SeedAppWriteTokens; AppWriteToken POST create-transaction on OwnerAccount -> 1 row: user OwnerID, client AppGlobalClientID, grant AppWriteGrantID, app_name "Notes", transaction/added/write/ok, resource_type transaction, resource_id = the new id, count 1, fold_key NULL
func TestActivityRecording_RESTCreateAccountResource(t *testing.T) // create-account -> resource_type account, resource_id = new account id
func TestActivityRecording_SessionAndPATNotRecorded(t *testing.T) // owner session and IngestToken requests -> 0 rows
func TestActivityRecording_MCPToolCalls(t *testing.T)    // SeedMCPToken; initialize + tools/list + list_accounts + create_category + set_category_archived{archived:false} via /mcp -> exactly 3 rows: account/read/read ok, category/added/write ok, category/unarchived/write (ok or refused, matching the response)
func TestActivityRecording_MCPWriteTokenRefused(t *testing.T) // AppWriteToken on /mcp -> 401, 1 row request/denied/write refused, no resource
func TestActivityRecording_SharedAccountIsolation(t *testing.T) // AppWriteToken creates a transaction on SharedAccount (guest-owned, shared with owner) -> the row's user_id is OwnerID; no row has user_id GuestID
func TestActivityRecording_BulkWriteHasNoResource(t *testing.T) // MCP bulk_update_transactions on two rows -> resource_type NULL
func TestActivityRecording_NoOpMoveReportsNothing(t *testing.T) // AppWriteToken move-account with a random uuid and with a guest-private account id -> 200 each; rows account/moved ok with resource_type NULL
func TestActivityRecording_DeleteAccountVerbs(t *testing.T)     // owner's app deletes SharedAccount (the owner is a non-owner member there) -> account/removed; deletes its own account -> account/deleted; both with the account as resource
func TestActivityRecording_NoContentReachesRows(t *testing.T)   // bodies and query strings carrying "SECRET-MARKER" (a description, a category name, a denied route, an invalid body, an MCP tool argument) -> no text column of any app_activity row contains "SECRET-MARKER"; denied and refused rows have resource NULL
func TestActivityRecording_ReconcileReplaceIsChanged(t *testing.T) // reconcile-debt twice for the same date on a set-up debt -> debt_statement/added, then debt_statement/changed
```

- [ ] **Step 2: Run** `go test ./internal/web/mcp/ ./internal/test/activitytest/ -run 'TestToolActivity|TestActivityRecording'` — Expected: FAIL.

- [ ] **Step 3: Implement** per the rules above.

- [ ] **Step 4: Run** the same on SQLite and with the pgsql command for `./internal/test/activitytest/`, plus `go test ./internal/test/mcpparity/ ./internal/test/apiparity/ ./internal/account/... ./internal/transaction/...` (goldens unchanged).
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/web/mcp internal/account internal/transaction internal/debt internal/server/server.go internal/test/activitytest internal/test/apiparity/harness.go internal/test/apiparity/fixture_apps.go
git commit -m "feat: record MCP tool calls and the thing a write touched"
```

### Task 7: The request ceiling per grant

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Modify: `internal/config/config.go`, `internal/config/config_test.go`, `docs/full.env.example`, `internal/test/apiparity/harness.go` (option `WithAppCeiling(n int)` setting `cfg.RateLimitApp`), `internal/web/middleware/auth.go`, `internal/web/middleware/activity_test.go`, `internal/server/glue_readscope.go`, `internal/server/glue_readscope_test.go`, `internal/server/glue_timezone_test.go`, `internal/server/server.go`
- Create: `internal/test/activitytest/ceiling_test.go`

Every caller of `NewOAuthScopeGate` gains the fourth argument (`nil` unless the test is about the ceiling): `internal/server/server.go:695` (the real limiter); `internal/server/glue_readscope_test.go` lines 39, 43, 61, 66, 71, 76, 80, 122, 124, 126, 128, 138, 149, 162, 174, 178, 181, 192; `internal/server/glue_timezone_test.go` lines 130, 133, 141. The loop at `glue_readscope_test.go:58-65` expects a DISABLED gate to pass `full`, `mcp` and `ingest`; it contradicts the new behaviour and is replaced: a disabled gate passes `full` and `ingest`, and refuses `mcp` with `*errs.UnauthorizedError` "Invalid access token" (the new `TestOAuthScopeGate_DisabledRefusesMCPScope` below).

**Interfaces:**
- Consumes: Task 5a (`Entry.Attribute` reserve parameter, `MarkOverCeiling`), Task 5b (in-memory folding), Task 6 (harness `WithActivity`, `SeedMCPToken`, `ReserveCall` in the tool middleware).
- Produces: `config.Config.RateLimitApp` (`ECONUMO_RATE_LIMIT_APP`, default 300), `apiparity.WithAppCeiling`, `middleware.GrantCeiling`, `NewOAuthScopeGate(inner, enabled, apps, ceiling GrantLimiter)` with `type GrantLimiter interface{ Reserve(scope, key string) error }` (nil = no ceiling).

- `auth.go`: when attributing, `reserve` = `func() error { return c.ReserveGrant(grantID) }` if `authn` implements `GrantCeiling`, else nil. Call it once right after `Attribute`, before the scope switch; on error: `entry.MarkOverCeiling()`, `httpx.WriteError(r.Context(), w, err)` (the frozen 429 envelope with `Retry-After`, no `WWW-Authenticate`), return.
- `oauthScopeGate.ReserveGrant(id)` = `g.ceiling.Reserve("app-grant", id.String())` or nil without a ceiling; `oauthScopeGate.Authenticate` refuses `mcp` as well as `read`/`write` scopes when the OAuth server is disabled.
- `server.go`: `if cfg.RateLimitApp > 0 { ceiling = ratelimit.New(ratelimit.Config{Limits: {"app-grant": cfg.RateLimitApp}, Window: time.Minute, Pinned: {"app-grant": true}}, clk) }`.
- `docs/full.env.example`, beside the other limits: `#ECONUMO_RATE_LIMIT_APP=300            # requests per minute per OAuth grant (one app connection; an app can hold several); 0 = off`.

- [ ] **Step 1: Write the failing tests**

`config_test.go`: default `RateLimitApp == 300`; `ECONUMO_RATE_LIMIT_APP=0` → 0; `=abc` fails `Load`.
`middleware/activity_test.go`:
```go
func TestAuth_CeilingRefusesWith429AndFolds(t *testing.T) // authn implementing GrantCeiling returning errs.NewTooManyRequestsRetryAfter(ratelimit.Message, 7) -> 429, header Retry-After "7", body message "Too many attempts. Try again later.", handler not called, 1 event Folded generic read refused
func TestAuth_CeilingCountsRefusalsToo(t *testing.T)      // limit 2: write token on a denied route twice (401 each, both reserved), third request 429
func TestAuth_CeilingIgnoresSessions(t *testing.T)        // session principal never calls ReserveGrant
```
`glue_readscope_test.go`: `TestOAuthScopeGate_DisabledRefusesMCPScope` (mcp principal, enabled=false → `*errs.UnauthorizedError` "Invalid access token"); `TestOAuthScopeGate_ReserveGrant` (nil ceiling → nil; ceiling called with scope "app-grant" and the grant id).
`activitytest/ceiling_test.go` (harness `WithActivity(), WithAppCeiling(3)`; the fixed clock never frees the window):
```go
func TestCeiling_RESTFoldsOverflowIntoOneRow(t *testing.T) // 3 GET get-account-list with AppWriteToken -> 200; next 5 -> 429 with Retry-After; rows: 3 account/read rows + 1 folded row count 5, fold_key "<AppWriteGrantID>@<minute>"
func TestCeiling_SurvivesTokenRefresh(t *testing.T)       // a second access token on the same grant shares the counter
func TestCeiling_MCPProtocolCounts(t *testing.T)          // SeedMCPToken: initialize, tools/list, list_accounts -> 200; 4th POST -> 429; one folded row, one account/read row
func TestCeiling_OffWhenZero(t *testing.T)                // without WithAppCeiling: 20 requests -> all 200
func TestCeiling_LegacyBatchCrossesCeiling(t *testing.T)  // SeedMCPToken, header Mcp-Protocol-Version 2025-03-26, ONE POST carrying a JSON-RPC batch of 5 tools/call list_accounts (dispatched concurrently by the SDK)
                                                          // -> HTTP 200 with 5 responses: 3 normal, 2 isError {"message":"Too many attempts. Try again later."}; rows: 3 account/read ok + 1 folded row count 2
func TestCeiling_FloodingGrantBesideOthers(t *testing.T)  // AppWriteToken sends 200 GET get-account-list while a second grant (SeedMCPToken) sends 3 list_accounts calls -> after FlushActivity:
                                                          // the flooding grant has 3 account/read rows + one folded row count 197; the MCP grant has its 3 rows; total rows == 7; no drop WARN
```

- [ ] **Step 2: Run** `go test ./internal/config/ ./internal/web/middleware/ ./internal/server/ ./internal/test/activitytest/ -run 'Ceiling|RateLimitApp|OAuthScopeGate|Load'` — Expected: FAIL.

- [ ] **Step 3: Implement** per the bullets.

- [ ] **Step 4: Run** the same, plus `go test ./internal/test/apiparity/ ./internal/test/mcpparity/` (unchanged; the harness default is 0).
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/config internal/web/middleware internal/server internal/test/activitytest internal/test/apiparity/harness.go docs/full.env.example
git commit -m "feat: per-grant request ceiling (ECONUMO_RATE_LIMIT_APP) with folded activity rows"
```

### Task 8: The purge worker

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `internal/authserver/activity_purge.go`, `internal/authserver/activity_purge_test.go`
- Modify: `internal/server/server.go` (`Workers.ActivityPurge`), `internal/serve/serve.go` (`purgeDone := workers.ActivityPurge.Start(workerCtx)`, awaited with the notification worker)

**Interfaces:**
- Consumes: Task 4 `PurgeActivity`, `model.AppActivityRetention`.
- Produces: `NewActivityPurger`, `(*ActivityPurger).Start`.

`Start` runs a pass at once, then every hour (`ActivityPurgeEvery = time.Hour`); a pass loops `PurgeActivity(ctx, now-90d, 1000)` while the result equals 1000 and `ctx.Err() == nil`; an error logs `slog.Warn("app activity purge failed", "err_type", …)` and ends the pass. Runs whether or not the OAuth server is enabled (rows written while it was enabled still age out).

- [ ] **Step 1: Write the failing tests**
```go
func TestPurger_DeletesOlderThan90DaysInBatches(t *testing.T) // real repo (dbtest.New): 2500 rows at now-91d, 3 at now-89d; one pass -> 3 rows left; repo saw calls 1000,1000,500
func TestPurger_StopsOnCancel(t *testing.T)                   // fake repo always returns 1000: cancel ctx -> done closes; calls stop
func TestPurger_RunsOnBootThenHourly(t *testing.T)            // fake clock/ticker seam: a pass at Start, the next after the interval
```

- [ ] **Step 2: Run** `go test ./internal/authserver/ -run TestPurger` — Expected: FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** the same on both engines; `go test ./internal/serve/... ./internal/server/`.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/authserver/activity_purge.go internal/authserver/activity_purge_test.go internal/server/server.go internal/serve/serve.go
git commit -m "feat: purge app activity older than 90 days on boot and hourly"
```

### Task 9: The list: use case, query and route

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `internal/authserver/activity_list.go`, `internal/authserver/activity_cursor.go`, `internal/authserver/activity_list_test.go`, `internal/authserver/repo/activity_list.go`, `internal/authserver/api/activity.go`, `internal/test/apiparity/catalogue_apps_activity.go`, `internal/test/apiparity/fixture_activity.go`, goldens under `internal/test/apiparity/testdata/golden/`
- Modify: `internal/model/app_activity_dto.go`, `internal/authserver/api/routes.go`, `internal/web/middleware/appaccess.go` (`"GET /api/v1/authserver/get-app-activity-list": denied`), `internal/test/apiparity/app_access_guard_test.go` (nothing if the count test only counts allowed routes), `internal/shared/errs/codes.go` (+ `AllCodes`), `locales/*.json` (`errors.authserver.activity_cursor_invalid`), `internal/server/server.go` (`authSrv.SetActivity(activityRepo, accountSvc)`), committed OpenAPI docs in `internal/web/apidoc/docs` (`make swagger`)

**Interfaces:**
- Consumes: Task 4 repo and `model.ActivityDays`; `reqctx.Location(ctx)`; `requireLiveSession`.
- Produces: the route and DTOs below; `Service.ListAppActivity`, `Service.SetActivity`, `AccountVisibility`.

The query types (`AppActivityQuery`, `AppActivityPosition`, `AppActivityEntry`) are in Shared contracts (declared in Task 4). DTOs (`internal/model/app_activity_dto.go`):
```go
type GetAppActivityListRequest struct{ AppID, Cursor string } // from query params appId, cursor
type GetAppActivityListResult struct {
	Items      []AppActivityItem `json:"items"`
	Apps       []AppActivityApp  `json:"apps"`
	Timezone   string            `json:"timezone"`
	NextCursor *string           `json:"nextCursor"`
}
type AppActivityItem struct {
	Type     string             `json:"type"`    // "write" | "reads"
	ClientID string             `json:"clientId"`
	AppName  string             `json:"appName"`
	Subject  string             `json:"subject"`
	Verb     string             `json:"verb"`
	Day      string             `json:"day"`     // viewer's day, YYYY-MM-DD
	At       string             `json:"at"`      // viewer's wall time of the write, or of the last read
	Outcome  *string            `json:"outcome"` // writes only
	Count    int                `json:"count"`
	Counts   *AppActivityCounts `json:"counts"`  // reads only
	Link     *AppActivityLink   `json:"link"`
}
type AppActivityCounts struct{ OK int `json:"ok"`; Refused int `json:"refused"`; Failed int `json:"failed"` }
type AppActivityLink struct{ Type string `json:"type"`; ID string `json:"id"` } // only {"account", id} today
```

The merged query (SQLite form; PostgreSQL uses `$n`, `MAX(a.id::text)`, `a.id::text AS sort_id` in the write branch, `x.id::text = e.sort_id`, and casts every `days` VALUES column explicitly, `($1::text, $2::timestamp, $3::timestamp)`, because under the simple protocol (`internal/infra/storage/pgsql/pgsql.go:53-64`) untyped literals in VALUES resolve as text; the cursor's `sort_at` parameter is cast `::timestamp` the same way. No timestamp-format change anywhere):
```sql
WITH days(day, starts_at, ends_at) AS (VALUES (?, ?, ?), (?, ?, ?) /* one triple per ActivityDay */),
entries AS (
  SELECT 'write' AS kind, a.id AS sort_id, a.occurred_at AS sort_at, '' AS day,
         a.client_id, a.subject, a.verb, a.outcome, a.count,
         0 AS ok_count, 0 AS refused_count, 0 AS failed_count, a.resource_type, a.resource_id
  FROM app_activity a
  WHERE a.user_id = ? AND a.id <= ? AND a.kind = 'write' AND a.occurred_at >= ? /* AND a.client_id = ? */
  UNION ALL
  SELECT 'read', MAX(a.id), MAX(a.occurred_at), d.day, a.client_id, a.subject, a.verb, '', SUM(a.count),
         SUM(CASE WHEN a.outcome = 'ok' THEN a.count ELSE 0 END),
         SUM(CASE WHEN a.outcome = 'refused' THEN a.count ELSE 0 END),
         SUM(CASE WHEN a.outcome = 'failed' THEN a.count ELSE 0 END), NULL, NULL
  FROM app_activity a JOIN days d ON a.occurred_at >= d.starts_at AND a.occurred_at < d.ends_at
  WHERE a.user_id = ? AND a.id <= ? AND a.kind = 'read' /* AND a.client_id = ? */
  GROUP BY a.client_id, a.subject, a.verb, d.day
)
SELECT e.*, x.app_name FROM entries e JOIN app_activity x ON x.id = e.sort_id
/* WHERE e.sort_at < ? OR (e.sort_at = ? AND e.sort_id < ?) */
ORDER BY e.sort_at DESC, e.sort_id DESC
LIMIT ?
```
`MAX(occurred_at)` loses the column type on SQLite: scan `sort_at` into `any` and accept both `time.Time` and the `2006-01-02 15:04:05` string. The `x` join makes a summary's app name that of its newest row.

Use case rules: `requireLiveSession` first (401 before anything else is read). Location = `reqctx.Location(ctx)`, tz = `loc.String()`. Cursor decoded and checked against user, `AppID` param and tz before any query. The filter accepts any client id that appears in the caller's OWN history (`ActivityClients`, so a removed or deleted app stays filterable); any other `AppID`, malformed included, → `NoMatch` (items empty; `Apps` still listed; no cursor), with no lookup outside the caller's rows. `Apps` is sorted in Go by name (byte order), then id. First page: watermark from `ActivityWatermark` (none → empty items, nil cursor). Days = `model.ActivityDays(clock.Now(), loc, 92)`. Fetch `Limit = pageSize+1` (`pageSize` field, default 50); a 51st row produces `NextCursor` from the 50th row's position. Write items: `Day`/`At` from `SortAt.In(loc)`; summaries: `Day` from the row, `At` from `SortAt.In(loc)`. Links: collect `account` resource ids of the page, one `AvailableAccountIDs` call, link only those present. Cursor validation is strict (Decisions: size, base64url, JSON, version, field types, UUIDs, timestamp layout, then the user/filter/timezone match); every failure is `&errs.ValidationError{Msg: "This list changed. Load it again.", MsgCode: errs.CodeAuthServerActivityCursorInvalid}`. The cursor is unsigned on purpose: editing it can only change the editor's own paging.

Handler `GetAppActivityList` (hand-written like `imports/api/run.go` `GetSourceHistory`; swag block: `@Summary List app activity`, `@Description` "What OAuth apps did with the caller's data: each write, and reads summed per app, subject, verb and day in the caller's timezone (X-Timezone), newest first, 50 entries per page. A session token only.", `@Param appId query string false`, `@Param cursor query string false`), registered `mux.Handle("GET /api/v1/authserver/get-app-activity-list", auth(coded(h.GetAppActivityList)))`.

English error text (all 11 locales): `errors.authserver.activity_cursor_invalid` = "This list changed. Load it again."

- [ ] **Step 1: Write the failing tests**

`internal/authserver/activity_list_test.go` (package `authserver`, real repo via `dbtest.New`, fixed clock, `pageSize` lowered where stated; rows written through `ActivityRepo.WriteActivity` with explicit ids/times):
```go
func TestListAppActivity_SessionOnly(t *testing.T)            // a PAT token id and an OAuth token id -> *errs.UnauthorizedError "Invalid access token", even with a malformed cursor
func TestListAppActivity_WritesAndSummaries(t *testing.T)     // 2 writes + 4 reads (3 ok, 1 refused) same day same client/subject/verb -> 3 items: 2 "write" (Outcome set, Counts nil), 1 "reads" Count 4 Counts{3,1,0}, At = newest read
func TestListAppActivity_SummaryNameIsLatest(t *testing.T)    // reads named "Old" then "New" -> summary AppName "New"; Apps option name "New"
func TestListAppActivity_DSTDayBoundaries(t *testing.T)       // clock 2026-03-30 12:00 UTC, tz Europe/Berlin (clocks go forward 2026-03-29 01:00 UTC): reads at 2026-03-28 22:30 UTC -> day 28, 2026-03-28 23:30 UTC -> day 29,
                                                              // 2026-03-29 21:30 UTC (23:30 CEST) -> day 29, 2026-03-29 22:30 UTC (00:30 CEST) -> day 30: three summaries with counts 1, 2, 1;
                                                              // the same rows with a ctx without explicit location -> UTC days 28 (2 rows) and 29 (2 rows)
func TestListAppActivity_Ties(t *testing.T)                   // 5 writes with the same occurred_at, pageSize 2 -> pages [5,4],[3,2],[1] by id, no duplicate, no gap
func TestListAppActivity_ArrivalsDuringPagingStayOut(t *testing.T) // 5 writes, page 1 (size 2); then write F (newer time) and G (time older than row 3, higher id) -> pages 2 and 3 hold exactly rows 3,2,1; a new first page starts with F and contains G
func TestListAppActivity_CursorBinding(t *testing.T)          // cursor of page 1 reused with another user -> coded 400; with another appId -> 400; with another X-Timezone -> 400; garbage -> 400
func TestListAppActivity_CursorStrict(t *testing.T)           // each a coded 400: 1025-byte cursor; non-base64url; JSON array; v 2; "w" a number; "i" not a UUID; "t" "2026-12-07T10:00:00Z"; an extra-valid cursor whose "a" differs only in letter case
func TestListAppActivity_FilterUnknownForeignMalformed(t *testing.T) // appId of another user's client, a random uuid, "abc" -> Items empty, NextCursor nil, Apps = the viewer's own options
func TestListAppActivity_FilterKeepsRemovedApps(t *testing.T)  // rows of a client id that no longer exists in oauth_clients -> listed in Apps and filterable
func TestListAppActivity_AppsSortedInGo(t *testing.T)          // names "beta", "Alpha", "Ärger", "zeta" -> Apps in byte order "Alpha", "beta", "zeta", "Ärger" on both engines
func TestListAppActivity_GenericAndNamedRefusals(t *testing.T) // a generic request/denied write row (pre-dispatch refusal) lists as subject request verb denied, outcome refused, no link; a dispatched transaction/added refused row keeps its action
func TestListAppActivity_MixedPagesUnicodeDSTLate(t *testing.T) // clock 2026-03-30 12:00 UTC, tz Europe/Berlin, pageSize 3, apps named "Заметки" and "日历 ✓": 7 writes and reads on 2026-03-28..30 crossing the DST change;
                                                               // walk every page: writes and summaries interleave by time, no duplicate or gap, summary days as in the DST test, Unicode names byte-identical;
                                                               // after page 1 add a late write and a late read for day 29 -> later pages unchanged, a fresh walk includes them (counts +1)
func TestListAppActivity_IsolationOnSharedAccount(t *testing.T) // rows of owner (resource SharedAccount) -> guest's list is empty; owner's list links SharedAccount
func TestListAppActivity_LinksOnlyVisibleAccounts(t *testing.T) // account resource visible -> Link{account,id}; deleted/unknown account -> nil; transaction resource -> nil
func TestListAppActivity_FoldedRowsJoinTheDaySummary(t *testing.T) // folded row count 40 + a normal generic GET refusal -> one "reads" item request/denied Count 41 Counts{0,41,0}
func TestListAppActivity_DeletedUser(t *testing.T)            // delete the user row -> no rows remain (cascade), list for another user unaffected
```
Run the file on both engines (Step 4).

apiparity scenario `apps_activity` (`catalogue_apps_activity.go`), Setup `SeedAppActivity` (`fixture_activity.go`, `SeedAppWriteTokens` first, then rows inserted with `db.Rebind` SQL at `ClockTime.Truncate(24*time.Hour).Add(n*time.Second)` with fixed non-v7 ids `ac000000-0000-0000-0000-0000000000NN` increasing with time: owner writes transaction/added (resource transaction), account/changed (resource `OwnerAccount`), account/deleted (resource of an account that does not exist); owner reads transaction/read ×3 ok + ×1 refused on `AppGlobalClientID`, one read of `OAuthClientID` named "Claude"; one folded row count 5; one guest row). Calls:
```go
{Label: "get-app-activity-list", Method: "GET", Path: base + "get-app-activity-list", Auth: "owner", Setup: SeedAppActivity},
{Label: "get-app-activity-list-app", Method: "GET", Path: base + "get-app-activity-list?appId=" + AppGlobalClientID, Auth: "owner"},
{Label: "get-app-activity-list-unknown-app", Method: "GET", Path: base + "get-app-activity-list?appId=e1000000-0000-0000-0000-0000000000ff", Auth: "owner"},
{Label: "get-app-activity-list-guest", Method: "GET", Path: base + "get-app-activity-list", Auth: "guest"},
{Label: "err:get-app-activity-list-cursor", Method: "GET", Path: base + "get-app-activity-list?cursor=garbage", Auth: "owner"},
{Label: "err:get-app-activity-list-read-token", Method: "GET", Path: base + "get-app-activity-list", Auth: "read"},
{Label: "err:get-app-activity-list-app-token", Method: "GET", Path: base + "get-app-activity-list", Auth: "appwrite"},
{Label: "err:get-app-activity-list-pat", Method: "GET", Path: base + "get-app-activity-list", Auth: "ingest"},
```

- [ ] **Step 2: Run** `go test ./internal/authserver/ -run TestListAppActivity` and `go test ./internal/test/apiparity/ -run 'apps_activity|Guard'` — Expected: FAIL.

- [ ] **Step 3: Implement**; `make swagger`; `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ -run 'TestCatalogue/apps_activity'` (or the suite's documented filter) and inspect: owner sees 3 writes + 3 summaries (Notes transaction/read Count 4 Counts{3,1,0}, Claude, request/denied Count 5), `link` only on the `OwnerAccount` entry, no guest row; guest sees only its row; `timezone` "UTC"; `nextCursor` null.

- [ ] **Step 4: Run** `go test ./internal/authserver/... ./internal/test/apiparity/ ./internal/test/i18ntest/` on SQLite, then the pgsql command (which must run every `TestListAppActivity_*` test, the multi-page one included) for `./internal/authserver/... ./internal/test/enginecompare/` (the catalogue replays on both engines byte-identically). Also `make go-lint` (OpenAPI docs fresh).
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/authserver internal/model internal/web/middleware/appaccess.go internal/shared/errs internal/server/server.go internal/test/apiparity locales internal/web/apidoc/docs
git commit -m "feat: get-app-activity-list: writes in full, reads per day, keyset paging under a watermark"
```

### Task 10: Frontend API, query and entry text

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `web/src/features/apps/activity/queries.ts`, `web/src/features/apps/activity/queries.test.tsx`, `web/src/features/apps/activity/activityText.ts`, `web/src/features/apps/activity/activityText.test.ts`
- Modify: `web/src/api/dto/apps.ts`, `web/src/api/apps.ts`, `web/src/app/queryKeys.ts`, `web/src/lib/metrics.ts`, `web/src/features/apps/errors.ts` (+ test), `web/src/lib/queryPersist.test.ts` (or the existing persistence test file), `locales/*.json` (the two keys below, all 11 catalogues: the i18n scanner and this task's tests need them)

**Interfaces:**
- Consumes: the route of Task 9; i18n keys of Task 3.
- Produces: the Frontend items in Shared contracts. `isActivityCursorInvalid` = a 400 whose `messageCode` is `authserver.activity_cursor_invalid`. `activityEntryText` = `t('apps.activity.entry', { subject: t(`apps.activity.subject.${s}`), verb: t(`apps.activity.verb.${v}`) })`; `activitySummaryText` = `pluralPick(t('apps.activity.summary', { subject: t(`apps.activity.subjects.${s}`), verb, count }), count, lang)`.
An unknown subject or verb code (a newer server) falls back to the generic texts (`apps.activity.subject.request` / `apps.activity.verb.denied`) instead of showing a key.

`useAppActivity` is a `useInfiniteQuery` on `queryKeys.appActivity(appId ?? null)`, `initialPageParam: undefined as string | undefined`, `getNextPageParam: (last) => last.nextCursor ?? undefined`, `enabled: appsAvailable() && hasToken()`, `retry: (n, err) => !isActivityCursorInvalid(err) && n < 2` (the app-wide policy retries network errors forever, which would hide the error states); when a page request fails with `isActivityCursorInvalid`, it calls `queryClient.resetQueries({ queryKey })` (start over). It fires `trackEvent(METRICS.APP_ACTIVITY_VIEW, { surface, filtered: appId !== undefined })` once per mount after the first successful page.

`METRICS.APP_ACTIVITY_VIEW: 'appAppActivityView'`.

Keys added in this task (all 11 locales): `apps.activity.entry` "{subject}: {verb}"; `apps.activity.summary` "{subject}: {verb} {count} time | {subject}: {verb} {count} times" (three pipe-joined forms where the language needs them).

- [ ] **Step 1: Write the failing tests**
```ts
// activityText.test.ts
it('composes an entry as "Subject: verb"')            // {subject:'transaction', verb:'added'} -> 'Transaction: added'
it('composes a summary with the collective subject and a plural count') // transaction/read 14 -> 'Transactions: read 14 times'; count 1 -> 'Transactions: read 1 time'
it('falls back to the generic texts for unknown codes') // subject 'future_thing' -> 'Request: …'
// queries.test.tsx (vi.mock('@/api/apps'))
it('pages with the server cursor and stops when nextCursor is null')
it('starts over when the cursor is refused')            // 2nd page rejects with messageCode authserver.activity_cursor_invalid -> getAppActivityList called again without cursor
it('fires appAppActivityView once with surface and filtered only')  // trackEvent called once with { surface: 'page', filtered: true }, no id
// queryPersist test
it('never persists activity queries')                   // a successful ['authserver','app-activity',null] query is not dehydrated
// errors.test.ts
it('recognises the activity cursor refusal')
```

- [ ] **Step 2: Run** `pnpm exec vitest run src/features/apps/activity src/features/apps/errors.test.ts src/lib/queryPersist.test.ts` — Expected: FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** the same, `pnpm exec tsc -b`, `pnpm lint`, `pnpm exec vitest run src/lib/metrics-coverage.test.ts` (passes because the hook fires the key) and `go test ./internal/test/i18ntest/`.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/api web/src/app/queryKeys.ts web/src/lib/metrics.ts web/src/lib/queryPersist.test.ts web/src/features/apps/activity web/src/features/apps/errors.ts web/src/features/apps/errors.test.ts locales
git commit -m "feat(web): app activity API, paged query and entry text"
```

### Task 11: Frontend pages: the Activity section and the combined page

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Create: `web/src/features/apps/activity/ActivityList.tsx`, `web/src/features/apps/activity/ActivityList.test.tsx`, `web/src/features/apps/activity/AppActivitySection.tsx`, `web/src/features/apps/activity/AppActivitySection.test.tsx`, `web/src/features/apps/activity/AppActivityPage.tsx`, `web/src/features/apps/activity/AppActivityPage.test.tsx`
- Modify: `web/src/app/routes.tsx` (`{ path: '/settings/apps/activity', element: <AppActivityPage /> }` before `/settings/apps/:appId`), `web/src/app/router-pages.ts`, `web/src/features/apps/AppSettingsPage.tsx` (render `<AppActivitySection appId={appId} />` after `<AppViewBody … />`, outside every view state), `web/src/features/apps/AppsSettingsPage.tsx` (an "Activity" link row, rendered also when the list is empty or failed), `web/src/features/authserver/ConnectedAppsPage.tsx` (an "Activity" link on every row to `SETTINGS_APPS_ACTIVITY?app=<clientId>`), their tests, `locales/*.json`

**Interfaces:**
- Consumes: Task 10 (`useAppActivity`, `activityEntryText`, `activitySummaryText`, DTOs).
- Produces: `AppActivityPage`, `AppActivitySection`, `ActivityList({ query, limit? }: { query: ReturnType<typeof useAppActivity>; limit?: number })`.

`ActivityList` groups items by `day` under `formatDayHeading(day, i18n.language)` headings. A write row: the entry text, the app name (rendered as text), the time (`HH:MM` from `parseDateTime(at)`), and "Refused"/"Failed" when the outcome is not `ok`; with a `link` the row is a `Link` to `RouterPage.ACCOUNT(id)`. A summary row: the summary text, app name, "last at {time}", and "Refused: {count}" / "Failed: {count}" when non-zero. No bold (cards, colour, size). States: loading (`common.app.modal.loading.data_loading`), empty, offline (`<OfflineUnavailable />` whenever `useOnline()` is false, checked before anything else and never showing cached entries: `useUnavailableOffline` returns false once data is cached, `web/src/lib/offlineQuery.ts:17-21`, so it is not used here), first-load error with Try again (`query.refetch()`), paging error under the list with Try again (`fetchNextPage()`), Show more while `hasNextPage`. With `limit` it renders at most that many items and no Show more.

`AppActivitySection`: a card titled "Activity" with the description, `ActivityList` with `limit={5}` over `useAppActivity({ appId, surface: 'settings' })`, and a "See all activity" link to `SETTINGS_APPS_ACTIVITY?app=<appId>`.

`AppActivityPage`: `SettingsShell` (title "App activity", back to Settings → Apps, crumbs Settings › Apps), a select bound to `?app=` with "All apps" plus `data.apps` (by stored name), and `ActivityList` over `useAppActivity({ appId, surface: 'page' })`. Changing the select replaces the search param.

New English keys under `apps.activity` (all 11 locales): `title` "Activity", `pageTitle` "App activity", `description` "What apps did with your data in the last 90 days: every change, and how often they read each kind of data per day.", `seeAll` "See all activity", `link` "Activity", `allApps` "All apps", `filter` "App", `empty` "No activity yet.", `loadFailed` "Activity couldn't be loaded.", `pageFailed` "More activity couldn't be loaded.", `retry` "Try again", `loadMore` "Show more", `refused` "Refused", `failed` "Failed", `refusedCount` "Refused: {count}", `failedCount` "Failed: {count}", `lastAt` "last at {time}".

- [ ] **Step 1: Write the failing tests**
```ts
// ActivityList.test.tsx
it('lists a write as "Transaction: added" with the app name and time')
it('shows the outcome only when it is not ok')
it('links an account entry and leaves an unlinked one as plain text')   // link -> anchor href /account/<id>; link null -> no anchor
it('shows a read summary with counts per outcome')                       // 'Transactions: read 14 times', 'Refused: 1'
it('groups entries under day headings')
it('shows empty, loading, offline, first-load error with Try again, and paging error with Try again') // one case each
it('shows the offline state, not cached entries, after going offline')   // render online with data, switch useOnline to false -> OfflineUnavailable shown, no entry text
it('renders at most limit items and no Show more when limited')
// AppActivitySection.test.tsx
it('renders on the settings page in the approval, missing and frame states') // AppSettingsPage with each view state -> the Activity card is present
it('links to the combined page filtered by the app')
// AppActivityPage.test.tsx
it('filters by the app in the URL and offers All apps plus the apps with history')
it('changing the filter replaces ?app=')
// AppsSettingsPage.test.tsx / ConnectedAppsPage.test.tsx
it('links to activity even with no apps')
it('links each connected app row to activity by client id')               // href /settings/apps/activity?app=<clientId>
```

- [ ] **Step 2: Run** `pnpm exec vitest run src/features/apps src/features/authserver/ConnectedAppsPage.test.tsx` — Expected: FAIL.

- [ ] **Step 3: Implement**, adding the keys to all 11 catalogues.

- [ ] **Step 4: Run** the same plus `pnpm exec vitest run src/lib/offline-notice-coverage.test.ts src/lib/offline-coverage.test.ts src/lib/metrics-coverage.test.ts`, `pnpm exec tsc -b`, `pnpm lint`, and `go test ./internal/test/i18ntest/` (t() coverage and parity).
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src locales
git commit -m "feat(web): Activity section on app settings and the combined app activity page"
```

### Task 12: Docs, regression plan and full suites

Also read: the Global Constraints, Decisions and Shared contracts sections at the top of this plan.

**Files:**
- Modify: `CLAUDE.md`, `docs/apps.md`, `docs/regression-test-plan.md`

**Interfaces:**
- Consumes: everything above.
- Produces: documentation only.

- `CLAUDE.md`, MCP endpoint and OAuth server section: one paragraph "Activity log" (table `app_activity` owned by `authserver`; accumulator `internal/shared/activity` installed by `middleware.Activity` outside Recover; attribution in the auth middleware once a grant resolves; MCP tool calls via receiving middleware; actions from `AppAccessRoutes` and `webmcp.AddTool`, guards in apiparity/mcpparity; bounded queue and one writer, ids minted at flush; per-grant ceiling `ECONUMO_RATE_LIMIT_APP`; purge 90 days hourly; list route session only; best effort: a crash, a full queue or a full fold map loses entries, drops are counted in a once-a-minute WARN, a request is never delayed). Configuration: the `ECONUMO_RATE_LIMIT_APP` line (per GRANT per minute, default 300, 0 off, not IP-counted, 429 on `/mcp` too; an app can hold up to `MaxGlobalGrantsPerUser` (10) live grants per user, so the bound is per grant, not per app; refusals fold in memory into one row per grant and minute). Rules for every change: "A new app-allowed route or MCP tool names its activity subject and verb; a new subject or verb gets its three catalogue keys."
- `docs/apps.md`: in Limits, the row "Requests per grant | `ECONUMO_RATE_LIMIT_APP` per minute (300 by default), counted per grant (one sign-in of the app; it survives token refreshes, and each code exchange starts a new grant), MCP protocol traffic included; over it the API answers 429 with `Retry-After`"; a short section "What Econumo records" (every request with the app's token: time, the action as a subject and verb, the outcome, the id of the thing touched where known; never bodies or amounts; kept 90 days; the user sees it under Settings → Apps → Activity), ending with the accepted loss stated plainly: "The log is best effort. It never delays a request, so a server crash, or a burst that fills its in-memory queue, can lose entries."
- `docs/regression-test-plan.md`: new section `## 12e. App activity` with checkbox items, each a verifiable outcome: an app's write appears as "Transaction: added" with time and app name; its reads appear as one "Transactions: read N times" per day; a refused write shows "Refused"; an account entry links to the account and a deleted one is plain text; the per-app section shows on the settings page also before approval; the combined page filters by app and pages with Show more; Settings → Apps links to it with no apps installed; Connected apps rows (Claude) link to it filtered; another user sharing the account sees none of it; offline shows "not available offline"; a Claude client over the ceiling gets 429 and the day's summary shows "Requests: denied N times" (per grant: a second sign-in of the same app has its own allowance); a request refused before it ran (for example from another website, or a read-only app trying to write) shows as "Request: denied", one the app was allowed to make but that failed validation keeps its own name with "Refused"; the list after the timezone changes groups by the new days; 📱 on the phone the page and section are usable.

- [ ] **Step 1:** Write the three documents.
- [ ] **Step 2:** Run `make go-test` (smoke: build, vet, gofmt, OpenAPI fresh, sqlite suite, coverage gate). Expected: PASS.
- [ ] **Step 3:** Run, one after the other (never in parallel with the Go suite): from `web/`, `pnpm exec vitest run`, `pnpm exec tsc -b`, `pnpm lint`, then `make web-bundle`. Expected: PASS.
- [ ] **Step 4:** Run the pgsql command for `./internal/authserver/... ./internal/test/activitytest/ ./internal/test/enginecompare/ ./internal/infra/storage/...`. `make test-upgrade` runs in CI (it downloads release binaries); run it locally only if the network allows. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add CLAUDE.md docs/apps.md docs/regression-test-plan.md
git commit -m "docs: activity log, the per-grant ceiling and regression items"
```

## Decisions made in planning

Confirmed by the designer on 2026-12-07 and recorded in the spec.

1. **Refused `/mcp` requests are recorded whatever their JSON-RPC method.** Refusals before dispatch happen before the body is read, so every refused `POST /mcp` with a resolved OAuth token is one `refused` generic row, `initialize` and `tools/list` included; admitted protocol traffic is never recorded.
2. **JSON-RPC batches** (accepted by the SDK below protocol 2025-06-18): each tool call after the first in one request reserves another unit of the grant's ceiling; over it that call answers `isError` with the frozen 429 message and is folded, which keeps "ceiling plus one rows per minute per grant".
3. **Ceiling refusals fold in memory** into one row per grant and minute before any database work, and appear in the day's read summary ("Requests: denied N times"). The ceiling bounds a grant, not an app (up to `MaxGlobalGrantsPerUser` live grants per app per user).
4. **Generic versus named:** a refusal before dispatch (scope gate, Origin check, readonly 402, ceiling) and any request to an app-denied route use the generic action; a dispatched request refused by the operation keeps its route's action. A generic row's kind follows the method.
5. **Links exist only for accounts** (`/account/:id` is the only per-thing page). Transaction ids are stored, not returned.
6. **OAuth tokens with no grant** (only the apiparity `ReadToken` fixture) are not recorded, since a row needs a grant id.
7. **A tool panic is recovered for every caller**, sessions included (it used to kill the process), answered `isError` "Internal error" and logged with a static message, `err_type` and the stack only.
8. **The cursor is unsigned and strictly validated**; the app filter accepts any client id from the caller's own history, so a removed app stays filterable.

package middleware_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

type fakeSink struct {
	mu     sync.Mutex
	events []activity.Event
}

func (s *fakeSink) Record(ev activity.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, ev)
}

func (s *fakeSink) all() []activity.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]activity.Event(nil), s.events...)
}

type failingAuthn struct{}

func (failingAuthn) Authenticate(context.Context, string) (model.Principal, error) {
	return model.Principal{}, errors.New("db down")
}

type activityCall struct {
	method, path, origin string
	opts                 middleware.AuthOptions
}

func appTokenNamed(scope model.TokenScope, origin string) scopedAuthn {
	a := appToken(scope, origin)
	a.userID = vo.NewId()
	a.appName = "Notes"
	return a
}

func serveActivity(t *testing.T, authn middleware.TokenAuthenticator, c activityCall, handler http.HandlerFunc) (*httptest.ResponseRecorder, []activity.Event) {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(prev) })
	sink := &fakeSink{}
	if handler == nil {
		handler = func(http.ResponseWriter, *http.Request) {}
	}
	h := middleware.Chain(
		middleware.AccessLog,
		middleware.Activity(sink),
		middleware.Recover,
		middleware.AuthWith(authn, c.opts),
	)(handler)
	req := httptest.NewRequest(c.method, c.path, nil)
	req.Header.Set("Authorization", "Bearer x")
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, sink.all()
}

func oneEvent(t *testing.T, events []activity.Event) activity.Event {
	t.Helper()
	if len(events) != 1 {
		t.Fatalf("events = %+v, want exactly one", events)
	}
	return events[0]
}

func requireEvent(t *testing.T, ev activity.Event, action activity.Action, outcome activity.Outcome) {
	t.Helper()
	if ev.Action != action || ev.Outcome != outcome {
		t.Fatalf("event = %+v %q, want %+v %q", ev.Action, ev.Outcome, action, outcome)
	}
	if ev.Folded {
		t.Fatal("only a ceiling refusal is folded")
	}
}

const createTransaction = "/api/v1/transaction/create-transaction"

var transactionAdded = activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func TestActivity_SessionTokenRecordsNothing(t *testing.T) {
	for _, c := range []struct {
		authn scopedAuthn
		path  string
	}{
		{scopedAuthn{scope: model.TokenScopeFull}, createTransaction},
		{scopedAuthn{scope: model.TokenScopeIngest}, "/api/v1/import/ingest-apple-wallet"},
	} {
		rec, events := serveActivity(t, c.authn, activityCall{method: http.MethodPost, path: c.path}, nil)
		if rec.Code != http.StatusOK || len(events) != 0 {
			t.Fatalf("%s: status %d, events %+v", c.authn.scope, rec.Code, events)
		}
	}
	client := vo.NewId()
	noGrant := scopedAuthn{scope: model.TokenScopeMCP, clientID: &client}
	_, events := serveActivity(t, noGrant, activityCall{method: http.MethodPost, path: middleware.MCPPath,
		opts: middleware.AuthOptions{AllowMCPScope: true}}, status(http.StatusBadRequest))
	if len(events) != 0 {
		t.Fatalf("an OAuth token with no grant is not recorded, got %+v", events)
	}
}

func TestActivity_WriteTokenAllowedRoute(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction, origin: notesOrigin}, status(http.StatusOK))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	ev := oneEvent(t, events)
	requireEvent(t, ev, transactionAdded, activity.OutcomeOK)
	want := activity.Attribution{UserID: authn.userID, ClientID: *authn.clientID, GrantID: *authn.grantID, AppName: "Notes", Source: activity.SourceApp}
	if ev.Attribution != want {
		t.Fatalf("attribution = %+v, want %+v", ev.Attribution, want)
	}
	if ev.ResourceType != "" || ev.ResourceID != "" {
		t.Fatalf("no resource was reported, got %q %q", ev.ResourceType, ev.ResourceID)
	}
}

func TestActivity_DispatchedRefusalKeepsRouteAction(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	cases := []struct {
		name    string
		handler http.HandlerFunc
		outcome activity.Outcome
	}{
		{"400", status(http.StatusBadRequest), activity.OutcomeRefused},
		{"404", func(w http.ResponseWriter, r *http.Request) {
			httpx.WriteError(r.Context(), w, errs.NewNotFound("Transaction not found"))
		}, activity.OutcomeRefused},
		{"500", status(http.StatusInternalServerError), activity.OutcomeFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction}, tc.handler)
			requireEvent(t, oneEvent(t, events), transactionAdded, tc.outcome)
		})
	}
}

func TestActivity_PanicAfterHeadersIsOneFailedEvent(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction},
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"success":true}`))
			panic("after headers")
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("the headers were already sent: status %d", rec.Code)
	}
	requireEvent(t, oneEvent(t, events), transactionAdded, activity.OutcomeFailed)

	_, events = serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction},
		func(http.ResponseWriter, *http.Request) { panic("before headers") })
	requireEvent(t, oneEvent(t, events), transactionAdded, activity.OutcomeFailed)
}

func TestActivity_DeniedRouteIsGeneric(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: "/api/v1/user/update-password"}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
	ev := oneEvent(t, events)
	requireEvent(t, ev, activity.Generic(activity.KindWrite), activity.OutcomeRefused)
	if ev.ResourceType != "" || ev.ResourceID != "" {
		t.Fatalf("a generic event has no resource, got %q %q", ev.ResourceType, ev.ResourceID)
	}
	if ev.AppName != "Notes" {
		t.Fatalf("app name = %q", ev.AppName)
	}
}

func TestActivity_ScopeRefusalOnAllowedRouteIsGeneric(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeRead, notesOrigin)
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
	requireEvent(t, oneEvent(t, events), activity.Generic(activity.KindWrite), activity.OutcomeRefused)
}

func TestActivity_ReadTokenRead(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeRead, notesOrigin)
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodGet, path: "/api/v1/transaction/get-transaction-list"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	requireEvent(t, oneEvent(t, events),
		activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbRead, Kind: activity.KindRead}, activity.OutcomeOK)
}

func TestActivity_HeadIsARead(t *testing.T) {
	for _, scope := range []model.TokenScope{model.TokenScopeRead, model.TokenScopeWrite} {
		authn := appTokenNamed(scope, notesOrigin)
		_, events := serveActivity(t, authn, activityCall{method: http.MethodHead, path: "/api/v1/transaction/get-transaction-list"}, nil)
		ev := oneEvent(t, events)
		if ev.Action.Kind != activity.KindRead {
			t.Fatalf("%s: HEAD recorded as %+v, want a read", scope, ev.Action)
		}
	}
}

func TestActivity_ReadonlyAndOriginRefusalsAreGeneric(t *testing.T) {
	readonly := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	readonly.level = model.AccessLevelReadonly
	rec, events := serveActivity(t, readonly, activityCall{method: http.MethodPost, path: createTransaction}, nil)
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status %d", rec.Code)
	}
	requireEvent(t, oneEvent(t, events), activity.Generic(activity.KindWrite), activity.OutcomeRefused)

	write := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	rec, events = serveActivity(t, write, activityCall{method: http.MethodGet, path: "/api/v1/account/get-account-list",
		origin: "https://evil.example.test"}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
	requireEvent(t, oneEvent(t, events), activity.Generic(activity.KindRead), activity.OutcomeRefused)
}

func TestActivity_InvalidTokenAndLauncherNotRecorded(t *testing.T) {
	rec, events := serveActivity(t, failingAuthn{}, activityCall{method: http.MethodPost, path: createTransaction}, nil)
	if rec.Code != http.StatusUnauthorized || len(events) != 0 {
		t.Fatalf("status %d, events %+v", rec.Code, events)
	}
	authn := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	rec, events = serveActivity(t, authn, activityCall{method: http.MethodPost, path: middleware.AppLauncherPath}, nil)
	if rec.Code != http.StatusOK || len(events) != 0 {
		t.Fatalf("launcher: status %d, events %+v", rec.Code, events)
	}
}

func TestActivity_AppNotificationRoutes(t *testing.T) {
	for path, verb := range map[string]activity.Verb{middleware.AppNotifySendPath: activity.VerbSent, middleware.AppNotifyClearPath: activity.VerbRemoved} {
		for _, scope := range []model.TokenScope{model.TokenScopeRead, model.TokenScopeWrite} {
			authn := appTokenNamed(scope, notesOrigin)
			rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: path, origin: notesOrigin}, status(http.StatusOK))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s: status %d", path, scope, rec.Code)
			}
			ev := oneEvent(t, events)
			requireEvent(t, ev, activity.Action{Subject: activity.SubjectNotification, Verb: verb, Kind: activity.KindWrite}, activity.OutcomeOK)
			if ev.ResourceType != "" || ev.ResourceID != "" {
				t.Fatalf("%s: the event holds a resource %q %q", path, ev.ResourceType, ev.ResourceID)
			}
		}
	}
}

func TestActivity_ResourceAndVerbFromEntry(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	id := vo.NewId()
	_, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: "/api/v1/transaction/delete-transaction"},
		func(_ http.ResponseWriter, r *http.Request) {
			activity.ReportResource(r.Context(), activity.SubjectTransaction, id)
			activity.SetVerb(r.Context(), activity.VerbRemoved)
		})
	ev := oneEvent(t, events)
	requireEvent(t, ev, activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbRemoved, Kind: activity.KindWrite}, activity.OutcomeOK)
	if ev.ResourceType != activity.SubjectTransaction || ev.ResourceID != id.String() {
		t.Fatalf("resource = %q %q", ev.ResourceType, ev.ResourceID)
	}
}

func TestActivity_InvalidVerbAndResourceDropped(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	_, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: "/api/v1/transaction/delete-transaction"},
		func(_ http.ResponseWriter, r *http.Request) {
			activity.ReportResource(r.Context(), "", vo.NewId())
			activity.ReportResource(r.Context(), activity.Subject("secret text"), vo.NewId())
			activity.SetVerb(r.Context(), activity.Verb("exploded"))
		})
	ev := oneEvent(t, events)
	requireEvent(t, ev, activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbDeleted, Kind: activity.KindWrite}, activity.OutcomeOK)
	if ev.ResourceType != "" || ev.ResourceID != "" {
		t.Fatalf("an invalid report is dropped, got %q %q", ev.ResourceType, ev.ResourceID)
	}
}

func TestActivity_GenericIgnoresResourceAndVerb(t *testing.T) {
	// No real OAuth token reaches a route closed to apps; a full-scope principal
	// with a grant is admitted there and stands in for one.
	authn := appTokenNamed(model.TokenScopeFull, "")
	_, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: "/api/v1/user/update-password"},
		func(_ http.ResponseWriter, r *http.Request) {
			activity.ReportResource(r.Context(), activity.SubjectAccount, vo.NewId())
			activity.SetVerb(r.Context(), activity.VerbRemoved)
		})
	ev := oneEvent(t, events)
	requireEvent(t, ev, activity.Generic(activity.KindWrite), activity.OutcomeOK)
	if ev.ResourceType != "" || ev.ResourceID != "" {
		t.Fatalf("a generic event has no resource, got %q %q", ev.ResourceType, ev.ResourceID)
	}
}

func TestActivity_OverCeilingIsOneFoldedRefusal(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	_, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction},
		func(w http.ResponseWriter, r *http.Request) {
			activity.FromContext(r.Context()).MarkOverCeiling()
			w.WriteHeader(http.StatusTooManyRequests)
		})
	ev := oneEvent(t, events)
	if ev.Action != activity.Generic(activity.KindRead) || ev.Outcome != activity.OutcomeRefused || !ev.Folded {
		t.Fatalf("event = %+v", ev)
	}
}

func TestActivity_MCPRefusedBeforeDispatch(t *testing.T) {
	authn := appTokenNamed(model.TokenScopeWrite, notesOrigin)
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: middleware.MCPPath,
		opts: middleware.AuthOptions{AllowMCPScope: true}}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
	requireEvent(t, oneEvent(t, events), activity.Generic(activity.KindWrite), activity.OutcomeRefused)
}

func TestActivity_MCPAdmittedRecordsNothing(t *testing.T) {
	client, grant := vo.NewId(), vo.NewId()
	authn := scopedAuthn{scope: model.TokenScopeMCP, clientID: &client, grantID: &grant, appName: "Claude"}
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: middleware.MCPPath,
		opts: middleware.AuthOptions{AllowMCPScope: true}}, status(http.StatusOK))
	if rec.Code != http.StatusOK || len(events) != 0 {
		t.Fatalf("status %d, events %+v", rec.Code, events)
	}
}

func TestActivity_NilSinkIsPassthrough(t *testing.T) {
	var reached *activity.Entry
	h := middleware.Activity(nil)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached = activity.FromContext(r.Context())
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/user/get-user-data", nil))
	if reached != nil {
		t.Fatal("a nil sink installs no entry")
	}
}

const tooManyAttempts = "Too many attempts. Try again later."

// ceilingAuthn is an authenticator with the GrantCeiling capability: it lets
// limit reservations through per grant, then refuses with the frozen 429.
type ceilingAuthn struct {
	middleware.TokenAuthenticator
	limit, retryAfter int
	mu                sync.Mutex
	reserved          map[vo.Id]int
	calls             int
}

func newCeilingAuthn(inner middleware.TokenAuthenticator, limit int) *ceilingAuthn {
	return &ceilingAuthn{TokenAuthenticator: inner, limit: limit, retryAfter: 7, reserved: map[vo.Id]int{}}
}

func (c *ceilingAuthn) ReserveGrant(grantID vo.Id) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.reserved[grantID] >= c.limit {
		return errs.NewTooManyRequestsRetryAfter(tooManyAttempts, c.retryAfter)
	}
	c.reserved[grantID]++
	return nil
}

func TestAuth_CeilingRefusesWith429AndFolds(t *testing.T) {
	authn := newCeilingAuthn(appTokenNamed(model.TokenScopeWrite, notesOrigin), 0)
	called := false
	for _, c := range []activityCall{
		{method: http.MethodPost, path: createTransaction, origin: notesOrigin},
		{method: http.MethodPost, path: middleware.MCPPath, opts: middleware.AuthOptions{Challenge: `Bearer realm="x"`, AllowMCPScope: true}},
	} {
		rec, events := serveActivity(t, authn, c, func(http.ResponseWriter, *http.Request) { called = true })
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "7" {
			t.Fatalf("%s: status %d, Retry-After %q", c.path, rec.Code, rec.Header().Get("Retry-After"))
		}
		if rec.Header().Get("WWW-Authenticate") != "" {
			t.Fatalf("%s: a 429 carries no challenge", c.path)
		}
		var body struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Message != tooManyAttempts || body.Success {
			t.Fatalf("%s: body %s (%v)", c.path, rec.Body.String(), err)
		}
		ev := oneEvent(t, events)
		if ev.Action != activity.Generic(activity.KindRead) || ev.Outcome != activity.OutcomeRefused || !ev.Folded ||
			ev.GrantID != *authn.TokenAuthenticator.(scopedAuthn).grantID {
			t.Fatalf("%s: event = %+v", c.path, ev)
		}
	}
	if called {
		t.Fatal("the handler must not run over the ceiling")
	}
}

func TestAuth_CeilingCountsRefusalsToo(t *testing.T) {
	authn := newCeilingAuthn(appTokenNamed(model.TokenScopeWrite, notesOrigin), 2)
	denied := activityCall{method: http.MethodPost, path: "/api/v1/user/update-password"}
	for i := range 2 {
		if rec, _ := serveActivity(t, authn, denied, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("request %d: status %d, want the scope gate's 401", i+1, rec.Code)
		}
	}
	rec, events := serveActivity(t, authn, denied, nil)
	if rec.Code != http.StatusTooManyRequests || !oneEvent(t, events).Folded {
		t.Fatalf("third request: status %d, events %+v", rec.Code, events)
	}
	if authn.calls != 3 {
		t.Fatalf("reserved %d times, want 3", authn.calls)
	}
}

func TestAuth_CeilingIgnoresSessions(t *testing.T) {
	for _, inner := range []middleware.TokenAuthenticator{
		scopedAuthn{scope: model.TokenScopeFull},
		scopedAuthn{scope: model.TokenScopeIngest},
		failingAuthn{},
	} {
		authn := newCeilingAuthn(inner, 0)
		serveActivity(t, authn, activityCall{method: http.MethodPost, path: "/api/v1/import/ingest-apple-wallet"}, nil)
		serveActivity(t, authn, activityCall{method: http.MethodGet, path: "/api/v1/account/get-account-list"}, nil)
		if authn.calls != 0 {
			t.Fatalf("%T: ReserveGrant called %d times", inner, authn.calls)
		}
	}
}

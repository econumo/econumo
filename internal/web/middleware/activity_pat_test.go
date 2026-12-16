package middleware_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/middleware"
)

func personalToken(scope model.TokenScope, name string) scopedAuthn {
	return scopedAuthn{scope: scope, userID: vo.NewId(), tokenKind: model.TokenKindPersonal, tokenName: name}
}

func requireTokenAttribution(t *testing.T, ev activity.Event, authn scopedAuthn, name string) {
	t.Helper()
	// scopedAuthn uses the user id as the token id.
	want := activity.Attribution{UserID: authn.userID, ClientID: authn.userID, GrantID: authn.userID, AppName: name, Source: activity.SourceToken}
	if ev.Attribution != want {
		t.Fatalf("attribution = %+v, want %+v", ev.Attribution, want)
	}
}

func TestActivity_PersonalTokenOutcomes(t *testing.T) {
	for _, c := range []struct {
		code    int
		outcome activity.Outcome
	}{
		{http.StatusOK, activity.OutcomeOK},
		{http.StatusBadRequest, activity.OutcomeRefused},
		{http.StatusInternalServerError, activity.OutcomeFailed},
	} {
		authn := personalToken(model.TokenScopeFull, "Script")
		rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction}, status(c.code))
		if rec.Code != c.code {
			t.Fatalf("status %d, want %d", rec.Code, c.code)
		}
		ev := oneEvent(t, events)
		requireEvent(t, ev, transactionAdded, c.outcome)
		requireTokenAttribution(t, ev, authn, "Script")
	}
}

func TestActivity_PersonalTokenPanicIsFailed(t *testing.T) {
	authn := personalToken(model.TokenScopeFull, "Script")
	_, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction},
		func(http.ResponseWriter, *http.Request) { panic("boom") })
	requireEvent(t, oneEvent(t, events), transactionAdded, activity.OutcomeFailed)
}

func TestActivity_PersonalTokenOnRoutesNoAppMayCall(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         activity.Action
	}{
		{http.MethodGet, "/api/v1/user/get-session-list", activity.Unclassified(activity.KindRead)},
		{http.MethodHead, "/api/v1/user/get-session-list", activity.Unclassified(activity.KindRead)},
		{http.MethodPost, "/api/v1/user/update-password", activity.Unclassified(activity.KindWrite)},
		{http.MethodPost, "/api/v1/connection/delete-connection", activity.Unclassified(activity.KindWrite)},
		{http.MethodPost, "/api/v1/authserver/approve-authorization", activity.Unclassified(activity.KindWrite)},
		{http.MethodPost, "/api/v1/apps/install-app", activity.Unclassified(activity.KindWrite)},
		{http.MethodGet, "/api/v1/audit/get-audit-event-list", activity.Unclassified(activity.KindRead)},
		{http.MethodPost, "/api/v1/import/ingest-apple-wallet-event", activity.Action{Subject: activity.SubjectImportEvent, Verb: activity.VerbReceived, Kind: activity.KindWrite}},
	} {
		authn := personalToken(model.TokenScopeFull, "Script")
		_, events := serveActivity(t, authn, activityCall{method: c.method, path: c.path}, nil)
		ev := oneEvent(t, events)
		requireEvent(t, ev, c.want, activity.OutcomeOK)
		requireTokenAttribution(t, ev, authn, "Script")
		if ev.ResourceType != "" || ev.ResourceID != "" {
			t.Fatalf("%s %s: no resource, got %q %q", c.method, c.path, ev.ResourceType, ev.ResourceID)
		}
	}
}

// The app-only routes answer every credential but an app token with the 401.
func TestActivity_PersonalTokenOnAppOnlyRoutesIsRefused(t *testing.T) {
	for _, path := range []string{middleware.AppLauncherPath, middleware.AppNotifySendPath, middleware.AppNotifyClearPath} {
		authn := personalToken(model.TokenScopeFull, "Script")
		rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: path}, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		requireEvent(t, oneEvent(t, events), activity.Generic(activity.KindWrite), activity.OutcomeRefused)
	}
}

func TestActivity_PersonalTokenRequestActionIgnoresResourceAndVerb(t *testing.T) {
	authn := personalToken(model.TokenScopeFull, "Script")
	_, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: "/api/v1/user/update-password"},
		func(_ http.ResponseWriter, r *http.Request) {
			activity.ReportResource(r.Context(), activity.SubjectTransaction, vo.NewId())
			activity.SetVerb(r.Context(), activity.VerbDeleted)
		})
	ev := oneEvent(t, events)
	requireEvent(t, ev, activity.Unclassified(activity.KindWrite), activity.OutcomeOK)
	if ev.ResourceType != "" || ev.ResourceID != "" {
		t.Fatalf("a request action names nothing, got %q %q", ev.ResourceType, ev.ResourceID)
	}
}

func TestActivity_IngestPersonalToken(t *testing.T) {
	authn := personalToken(model.TokenScopeIngest, "Phone shortcut")
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: "/api/v1/import/ingest-apple-wallet-event"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	ev := oneEvent(t, events)
	requireEvent(t, ev, activity.Action{Subject: activity.SubjectImportEvent, Verb: activity.VerbReceived, Kind: activity.KindWrite}, activity.OutcomeOK)
	requireTokenAttribution(t, ev, authn, "Phone shortcut")

	rec, events = serveActivity(t, authn, activityCall{method: http.MethodGet, path: "/api/v1/account/get-account-list"}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("outside ingest: status %d", rec.Code)
	}
	ev = oneEvent(t, events)
	requireEvent(t, ev, activity.Generic(activity.KindRead), activity.OutcomeRefused)
	requireTokenAttribution(t, ev, authn, "Phone shortcut")
}

func TestActivity_PersonalTokenReadonlyRefusal(t *testing.T) {
	authn := personalToken(model.TokenScopeFull, "Script")
	authn.level = model.AccessLevelReadonly
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction}, nil)
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status %d", rec.Code)
	}
	requireEvent(t, oneEvent(t, events), activity.Generic(activity.KindWrite), activity.OutcomeRefused)
}

func TestActivity_PersonalTokenOnMCPLeavesItToTheEdge(t *testing.T) {
	authn := personalToken(model.TokenScopeFull, "Script")
	rec, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: middleware.MCPPath,
		opts: middleware.AuthOptions{AllowMCPScope: true}}, status(http.StatusOK))
	if rec.Code != http.StatusOK || len(events) != 0 {
		t.Fatalf("status %d, events %+v", rec.Code, events)
	}
}

func TestActivity_PersonalTokenName(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"  Script\n", "Script"},
		{"", ""},
		{strings.Repeat("x", model.AppNameMax+10), strings.Repeat("x", model.AppNameMax)},
	} {
		authn := personalToken(model.TokenScopeFull, c.name)
		_, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction}, nil)
		if got := oneEvent(t, events).AppName; got != c.want {
			t.Fatalf("name %q recorded as %q, want %q", c.name, got, c.want)
		}
	}
}

func TestActivity_OtherTokenKindsAreNotTokens(t *testing.T) {
	for _, kind := range []string{model.TokenKindSession, model.TokenKindOAuth, ""} {
		authn := scopedAuthn{scope: model.TokenScopeFull, tokenKind: kind, tokenName: "x"}
		_, events := serveActivity(t, authn, activityCall{method: http.MethodPost, path: createTransaction}, nil)
		if len(events) != 0 {
			t.Fatalf("kind %q recorded %+v", kind, events)
		}
	}
}

package middleware

import (
	"net/http"

	"github.com/econumo/econumo/internal/shared/activity"
)

type statusReporter interface{ Status() int }

// Activity installs the request's activity accumulator and, once the request
// is over, hands the sink at most one event for an OAuth or personal-token
// request. It sits outside Recover so a panic, even after the headers went
// out, still ends as one failed event. It never wraps the writer: Recover and httpx.WriteError
// type-assert the access log's writer. A nil sink records nothing.
func Activity(sink activity.Sink) Middleware {
	if sink == nil {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, entry := activity.With(r.Context())
			next.ServeHTTP(w, r.WithContext(ctx))
			if ev, ok := activityEvent(entry, r, responseStatus(w)); ok {
				sink.Record(ev)
			}
		})
	}
}

func responseStatus(w http.ResponseWriter) int {
	if s, ok := w.(statusReporter); ok {
		return s.Status()
	}
	return http.StatusOK
}

func activityEvent(entry *activity.Entry, r *http.Request, status int) (activity.Event, bool) {
	a, ok := entry.Attribution()
	if !ok || (r.URL.Path == AppLauncherPath && a.Source == activity.SourceApp) {
		return activity.Event{}, false
	}
	ev := activity.Event{Attribution: a, Outcome: activity.OutcomeForStatus(status)}
	if entry.Panicked() {
		ev.Outcome = activity.OutcomeFailed
	}
	switch {
	case entry.OverCeiling():
		ev.Action, ev.Outcome, ev.Folded = activity.Generic(activity.KindRead), activity.OutcomeRefused, true
	case r.URL.Path == MCPPath:
		// An admitted MCP request's tool calls are recorded by the MCP edge.
		if entry.Admitted() {
			return activity.Event{}, false
		}
		ev.Action = activity.Generic(activity.KindWrite)
	case !entry.Admitted():
		ev.Action = genericAction(r.Method)
	default:
		ev.Action = RouteAction(r.Method, r.URL.Path)
		if a.Source == activity.SourceToken && ev.Action.IsGeneric() {
			ev.Action = TokenRouteAction(r.Method, r.URL.Path)
		}
		if !ev.Action.IsGeneric() {
			if v := entry.Verb(); v.Valid() {
				ev.Verb = v
			}
			ev.ResourceType, ev.ResourceID = entry.ResourceFor(ev.Action)
		}
	}
	return ev, true
}

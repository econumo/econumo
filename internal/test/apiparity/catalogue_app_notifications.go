package apiparity

import "strings"

// An app's own notifications: the Alerts app sends and clears with its read
// token; a session, a token of another kind and an app approved without
// notifications are refused. Fifteen calls stay under the send budget of 20 a
// minute. No call sends a valid expiresAt: the harness clock is the wall clock
// at start, so a fixed time would age out of the 30-day rule.
func init() {
	const base = "/api/v1/notification/"
	const apps = "/api/v1/apps/"
	send := func(id, text string) map[string]any { return map[string]any{"id": id, "text": text} }
	register(Scenario{Name: "app_notifications_send", Calls: func() []Call {
		return []Call{
			{Label: "send", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify", Setup: SeedApprovedNotifyingApp,
				Body: send("rent-2026-12", "Rent is due tomorrow")},
			{Label: "send-again", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify",
				Body: send("rent-2026-12", "Rent is due today")},
			{Label: "send-with-path", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify",
				Body: map[string]any{"id": "water", "text": "Water bill arrived", "path": "/bills/7?tab=due#top"}},
			{Label: "clear", Method: "POST", Path: apps + "clear-app-notification", Auth: "appnotify", Body: map[string]any{"id": "water"}},
			{Label: "clear-missing", Method: "POST", Path: apps + "clear-app-notification", Auth: "appnotify", Body: map[string]any{"id": "never-sent"}},
			{Label: "err:send-session", Method: "POST", Path: apps + "send-app-notification", Auth: "owner", Body: send("k", "From a session")},
			{Label: "err:send-read-token", Method: "POST", Path: apps + "send-app-notification", Auth: "read", Body: send("k", "From a read token")},
			{Label: "err:send-app-without-notifications", Method: "POST", Path: apps + "send-app-notification", Auth: "app",
				Setup: SeedAppTokens, Body: send("k", "From Notes")},
			{Label: "err:send-blank-text", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify", Body: send("k", "   ")},
			{Label: "err:send-long-text", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify",
				Body: send("k", strings.Repeat("a", 201))},
			{Label: "err:send-control-character", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify",
				Body: send("k", "Invoice\nLow balance")},
			{Label: "err:send-bad-path", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify",
				Body: map[string]any{"id": "k", "text": "Elsewhere", "path": "//evil.example.test"}},
			{Label: "err:send-bad-id", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify", Body: send("", "No id")},
			{Label: "err:send-bad-expiry", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify",
				Body: map[string]any{"id": "k", "text": "Soon", "expiresAt": "tomorrow"}},
			{Label: "err:clear-session", Method: "POST", Path: apps + "clear-app-notification", Auth: "owner", Body: map[string]any{"id": "rent-2026-12"}},
		}
	}})

	// The user's list and dismissal: only a live session reads and dismisses
	// an app's row; a dismissed id stays dismissed until both switches go off,
	// which withdraws the permission.
	register(Scenario{Name: "app_notifications_list", Calls: func() []Call {
		var rowID string
		apps := "/api/v1/apps/"
		// Status text goes off only with both others.
		set := func(send, dot bool) map[string]any {
			return map[string]any{"id": AppAlertsClientID, "send": send, "dot": dot, "status": send || dot}
		}
		dismiss := map[string]any{"id": &rowID}
		return []Call{
			{Label: "send", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify", Setup: SeedApprovedNotifyingApp,
				Body: send("rent-2026-12", "Rent is due tomorrow")},
			{Label: "get-app-notification-list", Method: "GET", Path: apps + "get-app-notification-list", Auth: "owner",
				CaptureIDInto: &rowID, CapturePath: "data.items.0.id"},
			{Label: "err:get-app-notification-list-app-token", Method: "GET", Path: apps + "get-app-notification-list", Auth: "appnotify"},
			{Label: "err:get-app-notification-list-pat", Method: "GET", Path: apps + "get-app-notification-list", Auth: "fullpat", Setup: SeedFullPAT},
			{Label: "get-notification-list-has-no-app-rows", Method: "GET", Path: base + "get-notification-list", Auth: "owner"},
			{Label: "err:dismiss-app-row-pat", Method: "POST", Path: base + "dismiss-notification", Auth: "fullpat", Body: dismiss},
			{Label: "err:dismiss-app-row-app-token", Method: "POST", Path: base + "dismiss-notification", Auth: "appnotify", Body: dismiss},
			{Label: "dismiss-app-row", Method: "POST", Path: base + "dismiss-notification", Auth: "owner", Body: dismiss},
			{Label: "get-app-notification-list-after-dismiss", Method: "GET", Path: apps + "get-app-notification-list", Auth: "owner"},
			{Label: "send-dismissed-id", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify",
				Body: send("rent-2026-12", "Rent is due today")},
			{Label: "get-app-notification-list-still-empty", Method: "GET", Path: apps + "get-app-notification-list", Auth: "owner"},
			{Label: "get-app-list-no-dot", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "set-app-notifications-both-off", Method: "POST", Path: apps + "set-app-notifications", Auth: "owner", Body: set(false, false)},
			{Label: "set-app-permissions-grant-again", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner",
				Body: map[string]any{"id": AppAlertsClientID, "permissions": []string{"read", "notifications"}, "permission": "notifications", "on": true}},
			{Label: "send-dismissed-id-after-both-off", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify",
				Body: send("rent-2026-12", "Rent is due today")},
			{Label: "get-app-notification-list-lists-it-again", Method: "GET", Path: apps + "get-app-notification-list", Auth: "owner"},
			{Label: "get-app-list-dot", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
		}
	}})
}

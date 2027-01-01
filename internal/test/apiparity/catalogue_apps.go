package apiparity

import (
	"net/url"
	"strings"
	"testing"
)

// Embedded apps: the install lifecycle against the seeded global Notes app and
// the stub fetcher's Calendar app, which the owner installs by address.
func init() {
	const base = "/api/v1/authserver/"
	const apps = "/api/v1/apps/"
	notes := func(permissions ...string) map[string]any {
		return map[string]any{"id": AppGlobalClientID, "origin": AppNotesOrigin, "permissions": permissions, "grant": []string{}}
	}
	register(Scenario{Name: "apps_lifecycle", Calls: func() []Call {
		var calendarID string
		calendar := map[string]any{"id": &calendarID}
		return []Call{
			{Label: "get-app-list", Method: "GET", Path: apps + "get-app-list", Auth: "owner", Setup: SeedEmbeddedApp},
			{Label: "err:get-app-list-read-token", Method: "GET", Path: apps + "get-app-list", Auth: "read"},
			{Label: "err:approve-app-not-installed", Method: "POST", Path: apps + "approve-app", Auth: "owner", Body: notes("read", "write", "import")},
			{Label: "install-app-official", Method: "POST", Path: apps + "install-app", Auth: "owner", Body: map[string]any{"id": AppGlobalClientID}},
			{Label: "get-app-list-installed", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "approve-app", Method: "POST", Path: apps + "approve-app", Auth: "owner", Body: notes("read", "write", "import")},
			{Label: "err:approve-app-snapshot-mismatch", Method: "POST", Path: apps + "approve-app", Auth: "owner", Body: notes("read")},
			{Label: "install-app-official-readonly", Method: "POST", Path: apps + "install-app", Auth: "readonly", Body: map[string]any{"id": AppGlobalClientID}},
			{Label: "approve-app-readonly", Method: "POST", Path: apps + "approve-app", Auth: "readonly", Body: notes("read", "write", "import")},
			{Label: "err:install-app-by-address-readonly", Method: "POST", Path: apps + "install-app", Auth: "readonly",
				Body: map[string]any{"url": AppCalendarOrigin, "permissions": []string{"read"}, "grant": []string{}}},
			{Label: "preview-app", Method: "POST", Path: apps + "preview-app", Auth: "owner", Body: map[string]any{"url": AppCalendarOrigin}},
			{Label: "err:preview-app-readonly", Method: "POST", Path: apps + "preview-app", Auth: "readonly", Body: map[string]any{"url": AppCalendarOrigin}},
			{Label: "err:preview-app-unavailable", Method: "POST", Path: apps + "preview-app", Auth: "owner", Body: map[string]any{"url": AppDownOrigin}},
			{Label: "err:preview-app-invalid", Method: "POST", Path: apps + "preview-app", Auth: "owner", Body: map[string]any{"url": AppBrokenOrigin}},
			{Label: "err:preview-app-blank-url", Method: "POST", Path: apps + "preview-app", Auth: "owner", Body: map[string]any{"url": ""}},
			{Label: "install-app", Method: "POST", Path: apps + "install-app", Auth: "owner",
				Body: map[string]any{"url": AppCalendarOrigin, "permissions": []string{"read"}, "grant": []string{}}, CaptureIDInto: &calendarID, CapturePath: "data.id"},
			{Label: "install-app-again-returns-existing", Method: "POST", Path: apps + "install-app", Auth: "owner",
				Body: map[string]any{"url": AppCalendarOrigin, "permissions": []string{"read"}, "grant": []string{}}},
			{Label: "err:install-app-changed", Method: "POST", Path: apps + "install-app", Auth: "owner",
				Body: map[string]any{"url": AppCalendarOrigin, "permissions": []string{"read", "write", "import"}, "grant": []string{}}},
			{Label: "update-app", Method: "POST", Path: apps + "update-app", Auth: "owner", Body: calendar},
			{Label: "err:update-app-global", Method: "POST", Path: apps + "update-app", Auth: "owner", Body: map[string]any{"id": AppGlobalClientID}},
			{Label: "set-app-order", Method: "POST", Path: apps + "set-app-order", Auth: "owner",
				Body: map[string]any{"ids": []any{&calendarID, AppGlobalClientID}}},
			{Label: "get-app-list-ordered", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "uninstall-app-global", Method: "POST", Path: apps + "uninstall-app", Auth: "owner", Body: map[string]any{"id": AppGlobalClientID}},
			{Label: "get-app-list-after-uninstall", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "install-app-by-id", Method: "POST", Path: apps + "install-app", Auth: "owner", Body: map[string]any{"id": AppGlobalClientID}},
			{Label: "err:uninstall-app-foreign", Method: "POST", Path: apps + "uninstall-app", Auth: "guest", Body: calendar},
			{Label: "uninstall-app-user-app", Method: "POST", Path: apps + "uninstall-app", Auth: "owner", Body: calendar},
			{Label: "get-app-list-guest", Method: "GET", Path: apps + "get-app-list", Auth: "guest"},
		}
	}})

	// An installed app stands in no folder. A move puts it into one, among the
	// accounts, or takes it out again; get-app-list answers the placed apps first,
	// in the folders' order, and set-app-order sorts the others.
	register(Scenario{Name: "apps_move", Calls: func() []Call {
		var calendarID string
		move := func(id, after, folder any) map[string]any {
			return map[string]any{"id": id, "afterId": after, "folderId": folder}
		}
		return []Call{
			{Label: "err:move-app-not-installed", Method: "POST", Path: apps + "move-app", Auth: "owner", Setup: SeedEmbeddedApp,
				Body: move(AppGlobalClientID, nil, OwnerFolder)},
			{Label: "install-app-official", Method: "POST", Path: apps + "install-app", Auth: "owner", Body: map[string]any{"id": AppGlobalClientID}},
			{Label: "install-app", Method: "POST", Path: apps + "install-app", Auth: "owner",
				Body: map[string]any{"url": AppCalendarOrigin, "permissions": []string{"read"}, "grant": []string{}}, CaptureIDInto: &calendarID, CapturePath: "data.id"},
			{Label: "get-folder-list", Method: "GET", Path: "/api/v1/account/get-folder-list", Auth: "owner"},
			{Label: "set-app-order", Method: "POST", Path: apps + "set-app-order", Auth: "owner", Body: map[string]any{"ids": []any{&calendarID, AppGlobalClientID}}},
			{Label: "get-app-list", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "move-app-front-of-accounts", Method: "POST", Path: apps + "move-app", Auth: "owner", Body: move(AppGlobalClientID, nil, OwnerFolder)},
			{Label: "get-app-list-moved", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "move-app-after-app", Method: "POST", Path: apps + "move-app", Auth: "owner", Body: move(&calendarID, AppGlobalClientID, OwnerFolder)},
			{Label: "move-app-out-of-its-folder", Method: "POST", Path: apps + "move-app", Auth: "owner", Body: move(AppGlobalClientID, nil, nil)},
			{Label: "get-app-list-moved-out", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "err:move-app-blank-folder", Method: "POST", Path: apps + "move-app", Auth: "owner", Body: move(AppGlobalClientID, nil, "")},
			{Label: "err:move-app-foreign-folder", Method: "POST", Path: apps + "move-app", Auth: "owner", Body: move(AppGlobalClientID, nil, GuestFolder)},
			{Label: "err:move-app-read-token", Method: "POST", Path: apps + "move-app", Auth: "read", Body: move(AppGlobalClientID, nil, OwnerFolder)},
			{Label: "err:move-app-readonly-not-installed", Method: "POST", Path: apps + "move-app", Auth: "readonly", Body: move(AppGlobalClientID, nil, nil)},
			{Label: "get-account-list", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "owner"},
		}
	}})

	register(Scenario{Name: "apps_code", Calls: func() []Call {
		code := func(origin, challenge string) map[string]any {
			return map[string]any{"id": AppGlobalClientID, "codeChallenge": challenge, "origin": origin}
		}
		const challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
		return []Call{
			{Label: "issue-app-code", Method: "POST", Path: apps + "issue-app-code", Auth: "owner", Setup: SeedApprovedEmbeddedApp,
				Body: code(AppNotesOrigin, challenge)},
			{Label: "issue-app-code-replay", Method: "POST", Path: apps + "issue-app-code", Auth: "owner", Body: code(AppNotesOrigin, challenge)},
			{Label: "issue-app-code-readonly", Method: "POST", Path: apps + "issue-app-code", Auth: "readonly", Body: code(AppNotesOrigin, challenge)},
			{Label: "err:issue-app-code-not-approved", Method: "POST", Path: apps + "issue-app-code", Auth: "guest", Body: code(AppNotesOrigin, challenge)},
			{Label: "err:issue-app-code-origin-mismatch", Method: "POST", Path: apps + "issue-app-code", Auth: "owner",
				Body: code("https://evil.example.test", challenge)},
			{Label: "err:issue-app-code-read-token", Method: "POST", Path: apps + "issue-app-code", Auth: "read", Body: code(AppNotesOrigin, challenge)},
			{Label: "err:issue-app-code-bad-challenge", Method: "POST", Path: apps + "issue-app-code", Auth: "owner", Body: code(AppNotesOrigin, "short")},
		}
	}})

	register(Scenario{Name: "apps_user_install_disabled", AppsUserInstallOff: true, Calls: func() []Call {
		return []Call{
			{Label: "err:preview-app-disabled", Method: "POST", Path: apps + "preview-app", Auth: "owner", Body: map[string]any{"url": AppCalendarOrigin}},
			{Label: "err:install-app-disabled", Method: "POST", Path: apps + "install-app", Auth: "owner",
				Body: map[string]any{"url": AppCalendarOrigin, "permissions": []string{"read"}, "grant": []string{}}},
		}
	}})

	// ECONUMO_APPS off: every app, the global ones included, is kept but
	// unlisted, not approvable or launchable, its tokens get the frozen 401 and
	// its notifications are not listed; uninstall and MCP clients still work.
	register(Scenario{Name: "apps_disabled", AppsOff: true, Calls: func() []Call {
		notesID := map[string]any{"id": AppGlobalClientID}
		return []Call{
			{Label: "get-app-list", Method: "GET", Path: apps + "get-app-list", Auth: "owner", Setup: SeedAppTokens},
			{Label: "err:approve-app", Method: "POST", Path: apps + "approve-app", Auth: "guest", Body: notes("read", "write", "import")},
			{Label: "err:issue-app-code", Method: "POST", Path: apps + "issue-app-code", Auth: "owner",
				Body: map[string]any{"id": AppGlobalClientID, "codeChallenge": "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", "origin": AppNotesOrigin}},
			{Label: "err:install-app-by-id", Method: "POST", Path: apps + "install-app", Auth: "owner", Body: notesID},
			{Label: "err:preview-app", Method: "POST", Path: apps + "preview-app", Auth: "owner", Body: map[string]any{"url": AppCalendarOrigin}},
			{Label: "err:install-app-by-address", Method: "POST", Path: apps + "install-app", Auth: "owner",
				Body: map[string]any{"url": AppCalendarOrigin, "permissions": []string{"read"}, "grant": []string{}}},
			{Label: "set-app-order", Method: "POST", Path: apps + "set-app-order", Auth: "owner", Body: map[string]any{"ids": []any{AppGlobalClientID}}},
			{Label: "err:app-token-data-route", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "app"},
			{Label: "err:set-app-launcher", Method: "POST", Path: apps + "set-app-launcher", Auth: "app", Body: map[string]any{"text": "Dinner"}},
			{Label: "get-app-notification-list", Method: "GET", Path: "/api/v1/apps/get-app-notification-list", Auth: "owner",
				Setup: seedAlertsNotice},
			{Label: "err:set-app-notifications", Method: "POST", Path: apps + "set-app-notifications", Auth: "owner",
				Body: map[string]any{"id": AppAlertsClientID, "send": true, "dot": true}},
			{Label: "err:send-app-notification", Method: "POST", Path: "/api/v1/apps/send-app-notification", Auth: "appnotify",
				Body: map[string]any{"id": "k", "text": "While off"}},
			{Label: "get-connected-app-list", Method: "GET", Path: base + "get-connected-app-list", Auth: "owner"},
			{Label: "read-token-still-admitted", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "read"},
			{Label: "uninstall-app-global", Method: "POST", Path: apps + "uninstall-app", Auth: "owner", Body: notesID},
		}
	}})

	// A manifest whose issuers leave this server out: listed, but neither
	// previewed, installed, approved nor opened, and its tokens refused.
	register(Scenario{Name: "apps_not_for_server", Calls: func() []Call {
		return []Call{
			{Label: "err:preview-app", Method: "POST", Path: apps + "preview-app", Auth: "owner", Body: map[string]any{"url": AppForeignOrigin}},
			{Label: "err:install-app-by-address", Method: "POST", Path: apps + "install-app", Auth: "owner",
				Body: map[string]any{"url": AppForeignOrigin, "permissions": []string{"read"}, "grant": []string{}}},
			{Label: "get-app-list", Method: "GET", Path: apps + "get-app-list", Auth: "owner", Setup: SeedExcludedAppTokens},
			{Label: "err:issue-app-code", Method: "POST", Path: apps + "issue-app-code", Auth: "owner",
				Body: map[string]any{"id": AppGlobalClientID, "codeChallenge": "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", "origin": AppNotesOrigin}},
			{Label: "err:approve-app", Method: "POST", Path: apps + "approve-app", Auth: "guest", Body: notes("read", "write", "import")},
			{Label: "err:app-token-data-route", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "app"},
		}
	}})

	register(Scenario{Name: "apps_launcher", Calls: func() []Call {
		return []Call{
			{Label: "set-app-launcher", Method: "POST", Path: apps + "set-app-launcher", Auth: "app", Setup: SeedAppTokens,
				Body: map[string]any{"text": "Dinner tonight"}},
			{Label: "get-app-list", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "err:set-app-launcher-session", Method: "POST", Path: apps + "set-app-launcher", Auth: "owner",
				Body: map[string]any{"text": "Dinner tonight"}},
			{Label: "err:set-app-launcher-too-long", Method: "POST", Path: apps + "set-app-launcher", Auth: "app",
				Body: map[string]any{"text": strings.Repeat("a", 41)}},
			{Label: "get-connected-app-list", Method: "GET", Path: base + "get-connected-app-list", Auth: "owner"},
		}
	}})

	// Notifications are optional: an approval without them in grant still
	// approves, one with them stores the chosen switches, and a grant of a name
	// the manifest does not ask for is refused.
	register(Scenario{Name: "apps_notifications_consent", Calls: func() []Call {
		alerts := func(permissions []string, grant ...string) map[string]any {
			return map[string]any{"id": AppAlertsClientID, "origin": AppAlertsOrigin, "permissions": permissions, "grant": append([]string{}, grant...)}
		}
		asked := []string{"read", "notifications"}
		return []Call{
			{Label: "approve-app-withheld", Method: "POST", Path: apps + "approve-app", Auth: "owner",
				Setup: func(t *testing.T, h *Harness) {
					SeedNotifyingApp(t, h)
					installedBy(AppAlertsClientID, OwnerID, GuestID)(t, h)
				},
				Body: alerts(asked)},
			{Label: "get-app-list-withheld", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "approve-app-granted", Method: "POST", Path: apps + "approve-app", Auth: "owner",
				Body: withNotify(alerts(asked, "notifications"), true, false)},
			{Label: "get-app-list-granted", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "err:approve-app-mismatch", Method: "POST", Path: apps + "approve-app", Auth: "guest", Body: alerts([]string{"read"})},
			{Label: "err:approve-app-grant-not-optional", Method: "POST", Path: apps + "approve-app", Auth: "guest", Body: alerts(asked, "read")},
			{Label: "err:approve-app-notify-both-off", Method: "POST", Path: apps + "approve-app", Auth: "guest",
				Body: withNotify(alerts(asked, "notifications"), false, false)},
		}
	}})

	// The switches: Status text off hides the launcher text, dot off hides the
	// dot, every switch off withdraws the permission and deletes the stored
	// notice, and a grant with a choice of switches stores them with it.
	register(Scenario{Name: "apps_notification_switches", Calls: func() []Call {
		// Status text goes off only with both others.
		set := func(send, dot bool) map[string]any {
			return map[string]any{"id": AppAlertsClientID, "send": send, "dot": dot, "status": send || dot}
		}
		return []Call{
			{Label: "get-app-list", Method: "GET", Path: apps + "get-app-list", Auth: "owner", Setup: seedAlertsNotice},
			{Label: "set-app-launcher", Method: "POST", Path: apps + "set-app-launcher", Auth: "appnotify", Body: map[string]any{"text": "2 waiting"}},
			{Label: "get-app-list-launcher", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "set-app-notifications-status-off", Method: "POST", Path: apps + "set-app-notifications", Auth: "owner",
				Body: map[string]any{"id": AppAlertsClientID, "send": true, "dot": true, "status": false}},
			{Label: "get-app-list-status-off", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "set-app-notifications-dot-off", Method: "POST", Path: apps + "set-app-notifications", Auth: "owner", Body: set(true, false)},
			{Label: "get-app-list-dot-off", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "set-app-notifications-both-off", Method: "POST", Path: apps + "set-app-notifications", Auth: "owner", Body: set(false, false)},
			{Label: "err:set-app-notifications-after-both-off", Method: "POST", Path: apps + "set-app-notifications", Auth: "owner", Body: set(true, true)},
			{Label: "get-app-list-after-both-off", Method: "GET", Path: apps + "get-app-list", Auth: "owner"},
			{Label: "set-app-permissions-grant-dot-only", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner",
				Body: map[string]any{"id": AppAlertsClientID, "permissions": []string{"read", "notifications"}, "permission": "notifications", "on": true,
					"notify": map[string]any{"send": false, "dot": true}}},
			{Label: "err:set-app-permissions-notify-both-off", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner",
				Body: map[string]any{"id": AppAlertsClientID, "permissions": []string{"read", "notifications"}, "permission": "notifications", "on": true,
					"notify": map[string]any{"send": false, "dot": false}}},
			{Label: "set-app-notifications-readonly", Method: "POST", Path: apps + "set-app-notifications", Auth: "readonly", Body: set(true, true),
				ExpectStatus: 400},
			{Label: "err:set-app-notifications-app-token", Method: "POST", Path: apps + "set-app-notifications", Auth: "appnotify", Body: set(true, true)},
			{Label: "err:set-app-notifications-pat", Method: "POST", Path: apps + "set-app-notifications", Auth: "fullpat", Body: set(true, true),
				Setup: SeedFullPAT},
			{Label: "err:set-app-notifications-missing-dot", Method: "POST", Path: apps + "set-app-notifications", Auth: "owner",
				Body: map[string]any{"id": AppAlertsClientID, "send": true}},
		}
	}})

	// Optional permissions change under the same approval: the app's token
	// keeps reading, loses and regains sending, and withdrawing notifications
	// deletes the stored notice.
	register(Scenario{Name: "apps_permissions", Calls: func() []Call {
		set := func(permissions []string, permission string, on bool) map[string]any {
			return map[string]any{"id": AppAlertsClientID, "permissions": permissions, "permission": permission, "on": on}
		}
		asked := []string{"read", "notifications"}
		send := map[string]any{"id": "rent-2026-12", "text": "Rent is due tomorrow"}
		return []Call{
			{Label: "set-app-permissions-withdraw", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner", Setup: seedAlertsNotice,
				Body: set(asked, "notifications", false)},
			{Label: "get-app-notification-list-after-withdraw", Method: "GET", Path: apps + "get-app-notification-list", Auth: "owner"},
			{Label: "app-token-still-reads", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "appnotify"},
			{Label: "err:send-app-notification-withdrawn", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify", Body: send},
			{Label: "set-app-permissions-grant", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner", Body: set(asked, "notifications", true)},
			{Label: "set-app-permissions-same", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner", Body: set(asked, "notifications", true)},
			{Label: "send-app-notification-granted", Method: "POST", Path: apps + "send-app-notification", Auth: "appnotify", Body: send},
			{Label: "err:set-app-permissions-stale", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner", Body: set([]string{"read"}, "notifications", false)},
			{Label: "err:set-app-permissions-grant-read", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner", Body: set(asked, "read", false)},
			{Label: "err:set-app-permissions-on-missing", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner",
				Body: map[string]any{"id": AppAlertsClientID, "permissions": asked, "permission": "notifications"}},
			{Label: "err:set-app-permissions-blank-id", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner",
				Body: map[string]any{"permissions": asked, "permission": "notifications", "on": false}},
			{Label: "err:set-app-permissions-app-token", Method: "POST", Path: apps + "set-app-permissions", Auth: "appnotify", Body: set(asked, "notifications", false)},
			{Label: "err:set-app-permissions-pat", Method: "POST", Path: apps + "set-app-permissions", Auth: "fullpat", Body: set(asked, "notifications", false),
				Setup: SeedFullPAT},
			{Label: "err:set-app-permissions-not-approved", Method: "POST", Path: apps + "set-app-permissions", Auth: "readonly", Body: set(asked, "notifications", false)},
			{Label: "approve-app-readonly", Method: "POST", Path: apps + "approve-app", Auth: "readonly", Setup: installedBy(AppAlertsClientID, ReadonlyID),
				Body: map[string]any{"id": AppAlertsClientID, "origin": AppAlertsOrigin, "permissions": asked, "grant": []string{}}},
			{Label: "set-app-permissions-readonly", Method: "POST", Path: apps + "set-app-permissions", Auth: "readonly", Body: set(asked, "notifications", true)},
		}
	}})

	// An app token granted read write import reads data, writes transactions
	// and budget comments, and nothing else: no structure (tags here), no
	// account security, no sharing, no app management, and no budget change.
	register(Scenario{Name: "app_write_scope", Calls: func() []Call {
		return []Call{
			{Label: "get-account-list", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "app", Setup: SeedAppTokens},
			{Label: "get-user-data", Method: "GET", Path: "/api/v1/user/get-user-data", Auth: "app"},
			{Label: "get-connection-list", Method: "GET", Path: "/api/v1/connection/get-connection-list", Auth: "app"},
			{Label: "create-comment", Method: "POST", Path: "/api/v1/budget/create-comment", Auth: "app",
				Body: map[string]any{"budgetId": Budget, "elementId": CatFood, "period": "2024-05-01", "comment": "From app"}},
			{Label: "err:create-tag", Method: "POST", Path: "/api/v1/tag/create-tag", Auth: "app",
				Body: map[string]any{"id": "10000000-0000-0000-0000-0000000000fd", "name": "From app"}},
			{Label: "err:get-session-list", Method: "GET", Path: "/api/v1/user/get-session-list", Auth: "app"},
			{Label: "err:update-password", Method: "POST", Path: "/api/v1/user/update-password", Auth: "app",
				Body: map[string]any{"oldPassword": SeedPassword, "newPassword": "another-secret-pw"}},
			{Label: "err:generate-invite", Method: "POST", Path: "/api/v1/connection/generate-invite", Auth: "app", Body: map[string]any{}},
			{Label: "err:get-app-list", Method: "GET", Path: apps + "get-app-list", Auth: "app"},
			{Label: "err:issue-app-code", Method: "POST", Path: apps + "issue-app-code", Auth: "app",
				Body: map[string]any{"id": AppGlobalClientID, "codeChallenge": "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", "origin": AppNotesOrigin}},
			{Label: "err:update-budget-with-account-ids", Method: "POST", Path: "/api/v1/budget/update-budget", Auth: "app",
				Body: map[string]any{"id": Budget, "name": "Budget", "currencyId": USD, "accountIds": []any{OwnerAccount, AppOwnerPrivateAccount}}},
			{Label: "err:suggest-match-text", Method: "POST", Path: "/api/v1/import/suggest-match-text", Auth: "app",
				Body: map[string]any{"linkId": ImportLinkTxn2}},
			{Label: "err:suggest-import-columns", Method: "GET", Auth: "app",
				Path: "/api/v1/transaction/suggest-import-columns?columns=" + url.QueryEscape(`[{"name":"Betrag","type":"number","negatives":true}]`)},
			{Label: "err:clone-budget", Method: "POST", Path: "/api/v1/budget/clone-budget", Auth: "app",
				Body: map[string]any{"id": Budget, "newId": "b0000000-0000-0000-0000-0000000000fd", "name": "Copy", "startDate": "2024-04-01"}},
			{Label: "get-budget-after", Method: "GET", Path: "/api/v1/budget/get-budget?id=" + Budget, Auth: "owner"},
		}
	}})

	// An app approved for read alone reads its user's data and reaches its own
	// app routes, but a write is refused.
	register(Scenario{Name: "app_read_scope", Calls: func() []Call {
		return []Call{
			{Label: "get-budget", Method: "GET", Path: "/api/v1/budget/get-budget?id=" + Budget, Auth: "appread", Setup: SeedAppReadToken},
			{Label: "get-connection-list", Method: "GET", Path: "/api/v1/connection/get-connection-list", Auth: "appread"},
			{Label: "err:create-transaction", Method: "POST", Path: "/api/v1/transaction/create-transaction", Auth: "appread",
				Body: map[string]any{"id": "10000000-0000-0000-0000-0000000000fc", "type": "expense", "amount": 5, "accountId": OwnerAccount,
					"categoryId": CatFood, "description": "From a read app", "date": "2024-05-10 12:00:00"}},
			{Label: "set-app-launcher", Method: "POST", Path: apps + "set-app-launcher", Auth: "appread", Body: map[string]any{"text": "3 new"}},
		}
	}})

	// An app approved for users alone knows who the user is and whom they are
	// connected with, not which accounts they share.
	register(Scenario{Name: "app_users_permission", Calls: func() []Call {
		return []Call{
			{Label: "get-user-data", Method: "GET", Path: "/api/v1/user/get-user-data", Auth: "appusers", Setup: SeedAppUsersToken},
			{Label: "get-connection-list", Method: "GET", Path: "/api/v1/connection/get-connection-list", Auth: "appusers"},
			{Label: "get-connection-list-session", Method: "GET", Path: "/api/v1/connection/get-connection-list", Auth: "owner"},
			{Label: "err:get-account-list", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "appusers"},
			{Label: "err:get-option-list", Method: "GET", Path: "/api/v1/user/get-option-list", Auth: "appusers"},
			{Label: "set-app-launcher", Method: "POST", Path: apps + "set-app-launcher", Auth: "appusers", Body: map[string]any{"text": "2 left"}},
		}
	}})
}

func withNotify(body map[string]any, send, dot bool) map[string]any {
	body["notify"] = map[string]any{"send": send, "dot": dot}
	return body
}

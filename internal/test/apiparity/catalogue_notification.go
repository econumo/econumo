package apiparity

// notification_settings: defaults, an update read back, an out-of-range
// refusal, and a readonly caller allowed to change the settings (the route is
// on the read-only allowlist). The harness has no bot token, so telegram reads
// as unavailable.
func init() {
	register(Scenario{Name: "notification_settings", Calls: func() []Call {
		return []Call{
			{Label: "get-settings-defaults", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "update-settings", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "owner",
				Body: map[string]any{"enabled": false, "days": 7, "hour": 20}},
			{Label: "get-settings-after-update", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "err:update-settings-out-of-range", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "owner",
				Body: map[string]any{"enabled": true, "days": 15, "hour": 4}},
			{Label: "update-settings-readonly", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "readonly",
				Body: map[string]any{"enabled": true, "days": 1, "hour": 5}},
		}
	}})
}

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

// notification_telegram: without a bot token connecting is unavailable, but
// confirm, cancel and disconnect still answer (a stored link can always be
// revoked); a readonly caller is allowed through on every route.
func init() {
	register(Scenario{Name: "notification_telegram", Calls: func() []Call {
		const pairingID = "01900000-0000-7000-8000-00000000a001"
		return []Call{
			{Label: "err:create-telegram-link-unavailable", Method: "POST", Path: "/api/v1/notification/create-telegram-link", Auth: "owner", Body: map[string]any{}},
			{Label: "err:confirm-telegram-link-blank", Method: "POST", Path: "/api/v1/notification/confirm-telegram-link", Auth: "owner", Body: map[string]any{}},
			{Label: "err:confirm-telegram-link-unknown-pairing", Method: "POST", Path: "/api/v1/notification/confirm-telegram-link", Auth: "owner",
				Body: map[string]any{"pairingId": pairingID, "code": "123456"}},
			{Label: "err:cancel-telegram-link-blank", Method: "POST", Path: "/api/v1/notification/cancel-telegram-link", Auth: "owner", Body: map[string]any{}},
			{Label: "cancel-telegram-link-none", Method: "POST", Path: "/api/v1/notification/cancel-telegram-link", Auth: "owner",
				Body: map[string]any{"pairingId": pairingID}},
			{Label: "disconnect-telegram-none", Method: "POST", Path: "/api/v1/notification/disconnect-telegram", Auth: "owner", Body: map[string]any{}},
			{Label: "err:create-telegram-link-readonly", Method: "POST", Path: "/api/v1/notification/create-telegram-link", Auth: "readonly", Body: map[string]any{}},
			{Label: "err:confirm-telegram-link-readonly", Method: "POST", Path: "/api/v1/notification/confirm-telegram-link", Auth: "readonly",
				Body: map[string]any{"pairingId": pairingID, "code": "123456"}},
			{Label: "cancel-telegram-link-readonly", Method: "POST", Path: "/api/v1/notification/cancel-telegram-link", Auth: "readonly",
				Body: map[string]any{"pairingId": pairingID}},
			{Label: "disconnect-telegram-readonly", Method: "POST", Path: "/api/v1/notification/disconnect-telegram", Auth: "readonly", Body: map[string]any{}},
		}
	}})
}

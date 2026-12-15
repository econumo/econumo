package apiparity

import "strings"

// The app AI routes: the Assistant app asks and decides with its own token.
// Both scenarios stay far under the 20 calls a minute.
func init() {
	const apps = "/api/v1/apps/"
	ask := map[string]any{"system": "Answer in one word.", "prompt": "Is rent a fixed cost?"}
	closed := map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}},
		"required": []string{"ok"}, "additionalProperties": false}
	decide := map[string]any{
		"state": map[string]any{"payee": "City Water", "amount": "42.10"},
		"questions": map[string]any{
			"bill": map[string]any{"type": "yesno", "instructions": "Is this a utility bill?",
				"criteria": map[string]string{"true": "A utility bill", "false": "Anything else"}},
			"kind": map[string]any{"type": "choice", "instructions": "Which kind of cost is it?",
				"criteria": map[string]string{"variable": "Changes month to month", "fixed": "The same every month"}},
		},
	}
	switchAI := func(on bool) map[string]any {
		return map[string]any{"id": AppAIClientID, "permissions": []string{"read", "ai"}, "permission": "ai", "on": on}
	}

	// A server without AI: an approved app is admitted and told AI is
	// unavailable; every other credential is refused first.
	register(Scenario{Name: "apps_ai_off_server", Calls: func() []Call {
		return []Call{
			{Label: "err:ask-ai-unavailable", Method: "POST", Path: apps + "ask-ai", Auth: "appai", Setup: SeedApprovedAIApp, Body: ask},
			{Label: "err:make-ai-decision-unavailable", Method: "POST", Path: apps + "make-ai-decision", Auth: "appai", Body: decide},
			{Label: "err:ask-ai-session", Method: "POST", Path: apps + "ask-ai", Auth: "owner", Body: ask, ExpectStatus: 401},
			{Label: "err:ask-ai-full-pat", Method: "POST", Path: apps + "ask-ai", Auth: "fullpat", Setup: SeedFullPAT, Body: ask, ExpectStatus: 401},
			{Label: "err:ask-ai-app-without-ai", Method: "POST", Path: apps + "ask-ai", Auth: "appnotify", Setup: SeedApprovedNotifyingApp, Body: ask, ExpectStatus: 400},
			{Label: "err:make-ai-decision-app-without-ai", Method: "POST", Path: apps + "make-ai-decision", Auth: "appnotify", Body: decide, ExpectStatus: 400},
			{Label: "err:ask-ai-readonly", Method: "POST", Path: apps + "ask-ai", Auth: "appreadonly", Setup: SeedAppTokens, Body: ask, ExpectStatus: 402},
		}
	}})

	register(Scenario{Name: "apps_ai", AppAI: true, Calls: func() []Call {
		return []Call{
			{Label: "ask-ai", Method: "POST", Path: apps + "ask-ai", Auth: "appai", Setup: SeedApprovedAIApp, Body: ask},
			{Label: "ask-ai-with-schema", Method: "POST", Path: apps + "ask-ai", Auth: "appai",
				Body: map[string]any{"prompt": "Is rent a fixed cost?", "schema": map[string]any{"name": "verdict", "json": closed}}},
			{Label: "err:ask-ai-schema-off-the-subset", Method: "POST", Path: apps + "ask-ai", Auth: "appai",
				Body: map[string]any{"prompt": "Name it.", "schema": map[string]any{"name": "verdict", "json": map[string]any{
					"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string", "maxLength": 20}},
					"required": []string{"name"}, "additionalProperties": false}}}},
			{Label: "make-ai-decision", Method: "POST", Path: apps + "make-ai-decision", Auth: "appai", Body: decide},
			{Label: "err:ask-ai-prompt-too-long", Method: "POST", Path: apps + "ask-ai", Auth: "appai",
				Body: map[string]any{"prompt": strings.Repeat("a", 65537)}},
			{Label: "set-app-permissions-ai-off", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner", Body: switchAI(false)},
			{Label: "err:ask-ai-withdrawn", Method: "POST", Path: apps + "ask-ai", Auth: "appai", Body: ask},
			{Label: "set-app-permissions-ai-on", Method: "POST", Path: apps + "set-app-permissions", Auth: "owner", Body: switchAI(true)},
			{Label: "ask-ai-granted-again", Method: "POST", Path: apps + "ask-ai", Auth: "appai", Body: ask},
			{Label: "update-ai-off", Method: "POST", Path: "/api/v1/user/update-ai", Auth: "owner", Body: map[string]any{"enabled": false}},
			{Label: "err:ask-ai-user-ai-off", Method: "POST", Path: apps + "ask-ai", Auth: "appai", Body: ask},
			{Label: "err:make-ai-decision-user-ai-off", Method: "POST", Path: apps + "make-ai-decision", Auth: "appai", Body: decide},
		}
	}})
}

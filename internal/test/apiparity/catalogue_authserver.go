package apiparity

import "net/url"

// MCP authorization-server consent + connected-apps scenarios. The seeded
// client (OAuthClientID, redirecting to claude.ai) and the owner's seeded grant
// (OAuthGrantID) are the fixed targets; the one-time code in an approve
// redirect is redacted by the normalizer.
func init() {
	const callback = "https://claude.ai/api/mcp/auth_callback"
	const globalCallback = "https://share.example.test/auth/callback"
	const challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	authBody := func(clientID, redirect string) map[string]any {
		return map[string]any{"clientId": clientID, "redirectUri": redirect, "responseType": "code",
			"codeChallenge": challenge, "codeChallengeMethod": "S256", "state": "s1"}
	}
	query := func(clientID, redirect, challenge string) string {
		return "/api/v1/authserver/get-authorization-request?clientId=" + clientID + "&redirectUri=" + url.QueryEscape(redirect) +
			"&responseType=code&codeChallenge=" + challenge + "&codeChallengeMethod=S256&state=s1"
	}

	readBody := authBody(OAuthGlobalClientID, globalCallback)
	readBody["scope"] = "read"
	writeBody := authBody(OAuthClientID, callback)
	writeBody["scope"] = "read write"
	register(Scenario{Name: "authserver_consent", Calls: func() []Call {
		return []Call{
			{Label: "get-authorization-request-read-scope", Method: "GET", Path: query(OAuthClientID, callback, challenge) + "&scope=read", Auth: "owner"},
			{Label: "approve-authorization-read-scope-readonly", Method: "POST", Path: "/api/v1/authserver/approve-authorization", Auth: "readonly", Body: readBody},
			{Label: "get-authorization-request", Method: "GET", Path: query(OAuthClientID, callback, challenge), Auth: "owner"},
			{Label: "get-authorization-request-bad-challenge-redirects-the-error", Method: "GET", Path: query(OAuthClientID, callback, "short"), Auth: "owner"},
			{Label: "err:get-authorization-request-unknown-client", Method: "GET", Path: query("00000000-0000-0000-0000-00000000dead", callback, challenge), Auth: "owner"},
			{Label: "err:get-authorization-request-redirect-mismatch", Method: "GET", Path: query(OAuthClientID, "https://evil.example.test/cb", challenge), Auth: "owner"},
			{Label: "err:get-authorization-request-unauthenticated", Method: "GET", Path: query(OAuthClientID, callback, challenge)},
			{Label: "decline-authorization-readonly", Method: "POST", Path: "/api/v1/authserver/decline-authorization", Auth: "readonly", Body: authBody(OAuthGlobalClientID, globalCallback)},
			{Label: "approve-authorization", Method: "POST", Path: "/api/v1/authserver/approve-authorization", Auth: "owner", Body: authBody(OAuthClientID, callback)},
			{Label: "err:approve-authorization-unknown-client", Method: "POST", Path: "/api/v1/authserver/approve-authorization", Auth: "owner", Body: authBody("00000000-0000-0000-0000-00000000dead", callback)},
			{Label: "err:approve-authorization-readonly", Method: "POST", Path: "/api/v1/authserver/approve-authorization", Auth: "readonly", Body: authBody(OAuthGlobalClientID, globalCallback)},
			{Label: "decline-authorization", Method: "POST", Path: "/api/v1/authserver/decline-authorization", Auth: "owner", Body: authBody(OAuthClientID, callback)},
			{Label: "err:get-authorization-request-not-yours", Method: "GET", Path: query(OAuthClientID, callback, challenge), Auth: "guest"},
			{Label: "err:approve-authorization-not-yours", Method: "POST", Path: "/api/v1/authserver/approve-authorization", Auth: "guest", Body: authBody(OAuthClientID, callback)},
			{Label: "err:decline-authorization-not-yours", Method: "POST", Path: "/api/v1/authserver/decline-authorization", Auth: "readonly", Body: authBody(OAuthClientID, callback)},
			{Label: "get-authorization-request-global-app", Method: "GET", Path: query(OAuthGlobalClientID, globalCallback, challenge), Auth: "guest"},
			{Label: "approve-authorization-global-app", Method: "POST", Path: "/api/v1/authserver/approve-authorization", Auth: "guest", Body: authBody(OAuthGlobalClientID, globalCallback)},
			{Label: "get-authorization-request-app-scope-redirects-invalid-scope", Method: "GET", Path: query(OAuthClientID, callback, challenge) + "&scope=app", Auth: "owner"},
			{Label: "get-authorization-request-ai-scope-redirects-invalid-scope", Method: "GET", Path: query(OAuthClientID, callback, challenge) + "&scope=ai", Auth: "owner"},
			{Label: "get-authorization-request-mcp-ai-scope-redirects-invalid-scope", Method: "GET", Path: query(OAuthClientID, callback, challenge) + "&scope=mcp%20ai", Auth: "owner"},
			{Label: "approve-authorization-write-scope-redirects-invalid-scope", Method: "POST", Path: "/api/v1/authserver/approve-authorization", Auth: "owner", Body: writeBody},
			{Label: "err:decline-authorization-redirect-mismatch", Method: "POST", Path: "/api/v1/authserver/decline-authorization", Auth: "owner", Body: authBody(OAuthClientID, "https://evil.example.test/cb")},
		}
	}})

	// An assistant asking for the MCP server of the operator's Checklists app:
	// the owner approved and opened it, the read-only user did not open it.
	appQuery := func(resource, scope string) string {
		return query(OAuthGlobalClientID, globalCallback, challenge) + "&resource=" + url.QueryEscape(resource) + "&scope=" + url.QueryEscape(scope)
	}
	appBody := func(approval string) map[string]any {
		b := authBody(OAuthGlobalClientID, globalCallback)
		b["resource"], b["scope"], b["appApproval"] = AppChecklistsOrigin+"/mcp", "app_mcp", approval
		return b
	}
	register(Scenario{Name: "authserver_consent_app", Calls: func() []Call {
		approve := "/api/v1/authserver/approve-authorization"
		return []Call{
			{Label: "get-authorization-request", Method: "GET", Path: appQuery(AppChecklistsOrigin+"/mcp", "app_mcp"), Auth: "owner", Setup: SeedChecklistsApp},
			{Label: "get-authorization-request-not-opened", Method: "GET", Path: appQuery(AppChecklistsOrigin+"/mcp", ""), Auth: "readonly"},
			{Label: "get-authorization-request-other-scope-redirects-invalid-scope", Method: "GET", Path: appQuery(AppChecklistsOrigin+"/mcp", "read"), Auth: "owner"},
			{Label: "get-authorization-request-unknown-resource-redirects-invalid-target", Method: "GET", Path: appQuery(AppChecklistsOrigin+"/mcp/", "app_mcp"), Auth: "owner"},
			{Label: "get-authorization-request-app-scope-without-resource-redirects-invalid-target", Method: "GET", Path: appQuery("", "app_mcp"), Auth: "owner"},
			{Label: "err:approve-authorization-another-approval", Method: "POST", Path: approve, Auth: "owner", Body: appBody(AppReaderApprovalID)},
			{Label: "err:approve-authorization-not-opened", Method: "POST", Path: approve, Auth: "readonly", Body: appBody(AppChecklistsReadonlyApprovalID)},
			{Label: "approve-authorization", Method: "POST", Path: approve, Auth: "owner", Body: appBody(AppChecklistsApprovalID)},
			{Label: "get-authorization-request-app-installed-by-address", Method: "GET", Path: appQuery(AppOwnChecklistsOrigin+"/mcp", "app_mcp"), Auth: "owner", Setup: SeedOwnChecklistsApp},
			{Label: "get-authorization-request-app-another-user-installed-redirects-invalid-target", Method: "GET", Path: appQuery(AppOwnChecklistsOrigin+"/mcp", "app_mcp"), Auth: "readonly"},
		}
	}})

	register(Scenario{Name: "authserver_connected_apps", Calls: func() []Call {
		revoke := "/api/v1/authserver/revoke-connected-app"
		return []Call{
			{Label: "get-connected-app-list", Method: "GET", Path: "/api/v1/authserver/get-connected-app-list", Auth: "owner"},
			{Label: "get-connected-app-list-guest-empty", Method: "GET", Path: "/api/v1/authserver/get-connected-app-list", Auth: "guest"},
			{Label: "err:revoke-connected-app-blank", Method: "POST", Path: revoke, Auth: "owner", Body: map[string]any{"id": ""}},
			{Label: "err:revoke-connected-app-invalid-id", Method: "POST", Path: revoke, Auth: "owner", Body: map[string]any{"id": "nope"}},
			{Label: "err:revoke-connected-app-foreign", Method: "POST", Path: revoke, Auth: "guest", Body: map[string]any{"id": OAuthGrantID}},
			{Label: "err:revoke-connected-app-readonly-reaches-the-handler", Method: "POST", Path: revoke, Auth: "readonly", Body: map[string]any{"id": OAuthGrantID}},
			{Label: "revoke-connected-app", Method: "POST", Path: revoke, Auth: "owner", Body: map[string]any{"id": OAuthGrantID}},
			{Label: "err:revoke-connected-app-again", Method: "POST", Path: revoke, Auth: "owner", Body: map[string]any{"id": OAuthGrantID}},
			{Label: "get-connected-app-list-after", Method: "GET", Path: "/api/v1/authserver/get-connected-app-list", Auth: "owner"},
		}
	}})

	// A read-scoped token through the real handler: every
	// allowlisted GET answers; anything else (a write, a non-allowlisted read)
	// gets the frozen 401, never a 402 or 200.
	register(Scenario{Name: "read_scope", Calls: func() []Call {
		return []Call{
			{Label: "get-user-data", Method: "GET", Path: "/api/v1/user/get-user-data", Auth: "read"},
			{Label: "get-account-list", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "read"},
			{Label: "get-category-list", Method: "GET", Path: "/api/v1/category/get-category-list", Auth: "read"},
			{Label: "get-tag-list", Method: "GET", Path: "/api/v1/tag/get-tag-list", Auth: "read"},
			{Label: "get-label-list", Method: "GET", Path: "/api/v1/label/get-label-list", Auth: "read"},
			{Label: "get-currency-list", Method: "GET", Path: "/api/v1/currency/get-currency-list", Auth: "read"},
			{Label: "get-currency-rate-list", Method: "GET", Path: "/api/v1/currency/get-currency-rate-list", Auth: "read"},
			{Label: "get-currency-rate-list-ranged", Method: "GET", Path: "/api/v1/currency/get-currency-rate-list?from=2026-03-01&to=2026-03-31", Auth: "read"},
			{Label: "get-account-transaction-list", Method: "GET", Path: "/api/v1/transaction/get-account-transaction-list", Auth: "read"},
			{Label: "get-transaction-list", Method: "GET", Path: "/api/v1/transaction/get-transaction-list", Auth: "read"},
			{Label: "err:get-session-list", Method: "GET", Path: "/api/v1/user/get-session-list", Auth: "read"},
			{Label: "err:create-tag", Method: "POST", Path: "/api/v1/tag/create-tag", Auth: "read", Body: map[string]any{"id": "10000000-0000-0000-0000-0000000000fe", "name": "Urgent"}},
			{Label: "err:update-name", Method: "POST", Path: "/api/v1/user/update-name", Auth: "read", Body: map[string]any{"name": "Renamed"}},
			{Label: "err:get-budget-list", Method: "GET", Path: "/api/v1/budget/get-budget-list", Auth: "read"},
		}
	}})
}

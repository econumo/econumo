package apiparity

// The audit log: the owner's writes in full and reads per day, only the
// visible account linked; the guest sees only its own row; a session only.
func init() {
	const base = "/api/v1/audit/"
	register(Scenario{Name: "audit", Calls: func() []Call {
		return []Call{
			{Label: "get-audit-event-list", Method: "GET", Path: base + "get-audit-event-list", Auth: "owner", Setup: SeedAuditEvents},
			{Label: "get-audit-event-list-app", Method: "GET", Path: base + "get-audit-event-list?appId=" + AppGlobalClientID, Auth: "owner"},
			{Label: "get-audit-event-list-token", Method: "GET", Path: base + "get-audit-event-list?appId=" + FullPATTokenID, Auth: "owner"},
			{Label: "get-audit-event-list-unknown-app", Method: "GET", Path: base + "get-audit-event-list?appId=e1000000-0000-0000-0000-0000000000ff", Auth: "owner"},
			{Label: "get-audit-event-list-guest", Method: "GET", Path: base + "get-audit-event-list", Auth: "guest"},
			{Label: "err:get-audit-event-list-cursor", Method: "GET", Path: base + "get-audit-event-list?cursor=garbage", Auth: "owner"},
			{Label: "err:get-audit-event-list-read-token", Method: "GET", Path: base + "get-audit-event-list", Auth: "read"},
			{Label: "err:get-audit-event-list-app-token", Method: "GET", Path: base + "get-audit-event-list", Auth: "appwrite"},
			{Label: "err:get-audit-event-list-full-pat", Method: "GET", Path: base + "get-audit-event-list", Auth: "fullpat", Setup: SeedFullPAT},
			{Label: "err:get-audit-event-list-pat", Method: "GET", Path: base + "get-audit-event-list", Auth: "ingest"},
		}
	}})
}

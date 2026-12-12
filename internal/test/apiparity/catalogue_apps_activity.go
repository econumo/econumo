package apiparity

// The activity log: the owner's writes in full and reads per day, only the
// visible account linked; the guest sees only its own row; a session only.
func init() {
	const base = "/api/v1/apps/"
	register(Scenario{Name: "apps_activity", Calls: func() []Call {
		return []Call{
			{Label: "get-app-activity-list", Method: "GET", Path: base + "get-app-activity-list", Auth: "owner", Setup: SeedAppActivity},
			{Label: "get-app-activity-list-app", Method: "GET", Path: base + "get-app-activity-list?appId=" + AppGlobalClientID, Auth: "owner"},
			{Label: "get-app-activity-list-token", Method: "GET", Path: base + "get-app-activity-list?appId=" + FullPATTokenID, Auth: "owner"},
			{Label: "get-app-activity-list-unknown-app", Method: "GET", Path: base + "get-app-activity-list?appId=e1000000-0000-0000-0000-0000000000ff", Auth: "owner"},
			{Label: "get-app-activity-list-guest", Method: "GET", Path: base + "get-app-activity-list", Auth: "guest"},
			{Label: "err:get-app-activity-list-cursor", Method: "GET", Path: base + "get-app-activity-list?cursor=garbage", Auth: "owner"},
			{Label: "err:get-app-activity-list-read-token", Method: "GET", Path: base + "get-app-activity-list", Auth: "read"},
			{Label: "err:get-app-activity-list-app-token", Method: "GET", Path: base + "get-app-activity-list", Auth: "appwrite"},
			{Label: "err:get-app-activity-list-full-pat", Method: "GET", Path: base + "get-app-activity-list", Auth: "fullpat", Setup: SeedFullPAT},
			{Label: "err:get-app-activity-list-pat", Method: "GET", Path: base + "get-app-activity-list", Auth: "ingest"},
		}
	}})
}

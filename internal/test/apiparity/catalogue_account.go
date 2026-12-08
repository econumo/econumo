package apiparity

func init() {
	register(Scenario{Name: "account_folder_writes", Calls: func() []Call {
		return []Call{
			{Label: "move-account", Method: "POST", Path: "/api/v1/account/move-account", Auth: "owner",
				Body: map[string]any{"id": OwnerAccount, "afterId": nil, "folderId": OwnerFolder}},
			{Label: "move-folder", Method: "POST", Path: "/api/v1/account/move-folder", Auth: "owner",
				Body: map[string]any{"id": OwnerFolder2, "afterId": nil}},
			{Label: "show-folder", Method: "POST", Path: "/api/v1/account/show-folder", Auth: "owner",
				Body: map[string]any{"id": OwnerFolder2}},
			// Moves OwnerFolder2's accounts into OwnerFolder and DELETES OwnerFolder2.
			{Label: "replace-folder", Method: "POST", Path: "/api/v1/account/replace-folder", Auth: "owner",
				Body: map[string]any{"id": OwnerFolder2, "replaceId": OwnerFolder}},
			{Label: "get-account-list-after", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "owner"},
			// Pins the deletion: OwnerFolder2 ("Spare") must be gone from the list.
			{Label: "get-folder-list-after", Method: "GET", Path: "/api/v1/account/get-folder-list", Auth: "owner"},
			// A body id, even an existing account's, is ignored: the account gets a
			// fresh id and OwnerAccount is left as it was.
			{Label: "create-account-ignores-body-id", Method: "POST", Path: "/api/v1/account/create-account", Auth: "owner",
				Body: map[string]any{"id": OwnerAccount, "name": "Fresh", "icon": "wallet", "currencyId": USD, "folderId": OwnerFolder}},
			{Label: "get-account-list-after-create", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "owner"},
		}
	}})

	register(Scenario{Name: "account_kind_writes", Calls: func() []Call {
		const opCard = "a0000000-0000-0000-0000-0000000000c1"
		const opBad = "a0000000-0000-0000-0000-0000000000c2"
		var cardID string
		return []Call{
			{Label: "create-credit-card", Method: "POST", Path: "/api/v1/account/create-account", Auth: "owner",
				Body: map[string]any{"id": opCard, "name": "Card", "icon": "card", "currencyId": USD, "folderId": OwnerFolder,
					"kind": "credit_card", "negativeLimit": "2000"}, CaptureIDInto: &cardID},
			{Label: "update-limit", Method: "POST", Path: "/api/v1/account/update-account", Auth: "owner",
				Body: map[string]any{"id": &cardID, "name": "Card", "icon": "card", "updatedAt": "2024-01-01 00:00:00",
					"negativeLimit": "1500.5"}},
			{Label: "update-without-kind-keeps-limit", Method: "POST", Path: "/api/v1/account/update-account", Auth: "owner",
				Body: map[string]any{"id": &cardID, "name": "Card renamed", "icon": "card", "updatedAt": "2024-01-01 00:00:00"}},
			{Label: "update-to-savings-drops-limit", Method: "POST", Path: "/api/v1/account/update-account", Auth: "owner",
				Body: map[string]any{"id": &cardID, "name": "Card renamed", "icon": "card", "updatedAt": "2024-01-01 00:00:00",
					"kind": "savings"}},
			{Label: "read-after-updates", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "owner"},
			{Label: "err:create-unknown-kind", Method: "POST", Path: "/api/v1/account/create-account", Auth: "owner",
				Body: map[string]any{"id": opBad, "name": "Bad", "icon": "card", "currencyId": USD, "folderId": OwnerFolder,
					"kind": "tfsa"}},
			{Label: "err:update-savings-with-limit", Method: "POST", Path: "/api/v1/account/update-account", Auth: "owner",
				Body: map[string]any{"id": &cardID, "name": "Card renamed", "icon": "card", "updatedAt": "2024-01-01 00:00:00",
					"negativeLimit": "10"}},
			{Label: "err:update-limit-invalid", Method: "POST", Path: "/api/v1/account/update-account", Auth: "owner",
				Body: map[string]any{"id": &cardID, "name": "Card renamed", "icon": "card", "updatedAt": "2024-01-01 00:00:00",
					"kind": "checking", "negativeLimit": "-1"}},
		}
	}})

	// Grants access on the owner's account to the guest, walks the guest
	// through the pending -> accept -> (owner revoke) -> re-grant -> decline
	// handshake, and pins the 403 when accepting with nothing pending. Runs on
	// a fresh fixture DB, so it doesn't disturb the already-shared
	// SharedAccount or the other scenarios' assumptions.
	register(Scenario{Name: "account_access_writes", Calls: func() []Call {
		return []Call{
			{Label: "grant-access", Method: "POST", Path: "/api/v1/account/grant-access", Auth: "owner",
				Body: map[string]any{"accountId": OwnerAccount, "userId": GuestID, "role": "user"}},
			{Label: "get-account-list-pending", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "guest"},
			{Label: "accept-access", Method: "POST", Path: "/api/v1/account/accept-access", Auth: "guest",
				Body: map[string]any{"accountId": OwnerAccount, "folderId": GuestFolder}},
			{Label: "get-account-list-accepted", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "guest"},
			{Label: "revoke-access", Method: "POST", Path: "/api/v1/account/revoke-access", Auth: "owner",
				Body: map[string]any{"accountId": OwnerAccount, "userId": GuestID}},
			{Label: "grant-access-again", Method: "POST", Path: "/api/v1/account/grant-access", Auth: "owner",
				Body: map[string]any{"accountId": OwnerAccount, "userId": GuestID, "role": "guest"}},
			{Label: "decline-access", Method: "POST", Path: "/api/v1/account/decline-access", Auth: "guest",
				Body: map[string]any{"accountId": OwnerAccount}},
			{Label: "err:accept-access-no-pending", Method: "POST", Path: "/api/v1/account/accept-access", Auth: "guest",
				Body: map[string]any{"accountId": OwnerAccount}},
		}
	}})
}

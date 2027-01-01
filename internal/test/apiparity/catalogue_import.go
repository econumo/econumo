package apiparity

// Apple Wallet import: source lifecycle, card mapping with its conversion
// run, the ingest route under both token scopes, queue triage, and the
// provenance read. Every scenario starts from the fresh seed (ImportSourcePhone
// owned by Owner with one linked tap on Txn2, one queued tap on the "wallet"
// card, one queued EUR tap on "eurocard", one failed event).
func init() {
	register(Scenario{Name: "import_sources", Calls: func() []Call {
		return []Call{
			{Label: "get-source-list", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "owner"},
			// Owner already has an apple-wallet source: create is idempotent per (user, provider) and returns it.
			{Label: "create-source-idempotent", Method: "POST", Path: "/api/v1/import/create-source", Auth: "owner",
				Body: map[string]any{"provider": "apple-wallet", "name": "Second phone"}},
			{Label: "err:create-source-unknown-provider", Method: "POST", Path: "/api/v1/import/create-source", Auth: "guest",
				Body: map[string]any{"provider": "csv", "name": "Bank"}},
			{Label: "create-source", Method: "POST", Path: "/api/v1/import/create-source", Auth: "guest",
				Body: map[string]any{"provider": "apple-wallet", "name": "Guest phone"}},
			{Label: "get-source-list-guest", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "guest"},
			// Guest may not delete the owner's source (looked up by owner -> coded 400, no existence leak).
			{Label: "err:delete-source-foreign", Method: "POST", Path: "/api/v1/import/delete-source", Auth: "guest",
				Body: map[string]any{"id": ImportSourcePhone}},
			{Label: "delete-source", Method: "POST", Path: "/api/v1/import/delete-source", Auth: "owner",
				Body: map[string]any{"id": ImportSourcePhone}},
			// The cascade dropped the ledger row behind Txn2, so it reads as hand-entered now.
			{Label: "get-transaction-list-after-delete", Method: "GET", Path: "/api/v1/transaction/get-transaction-list?accountId=" + OwnerAccount, Auth: "owner"},
		}
	}})

	register(Scenario{Name: "import_account_links", Calls: func() []Call {
		return []Call{
			// An Apple Wallet tap carries the merchant's currency, so an all-EUR card
			// still maps onto the USD account; with no EUR rate seeded its tap stays
			// queued (reason no_rate).
			{Label: "link-account-foreign-currency-card", Method: "POST", Path: "/api/v1/import/link-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "eurocard", "accountId": OwnerAccount}},
			// Guest-owned SharedAccount carries a user grant for Owner, so Owner may
			// add transactions to it and may map a card onto it.
			{Label: "link-account-shared-with-write-grant", Method: "POST", Path: "/api/v1/import/link-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "family card", "accountId": SharedAccount}},
			// An account Owner has no access to reads as missing.
			{Label: "err:link-account-no-access", Method: "POST", Path: "/api/v1/import/link-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "wallet", "accountId": "a0000000-0000-0000-0000-0000000000ff"}},
			// Mapping "wallet" converts its queued tap: Txn1's fixed 2024-04-01
			// seed date is outside the matcher's window around ClockTime, so
			// the run CREATES a transaction (run.importedCount 1) rather than
			// adopting Txn1.
			{Label: "link-account", Method: "POST", Path: "/api/v1/import/link-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "wallet", "accountId": OwnerAccount}},
			{Label: "err:link-account-again", Method: "POST", Path: "/api/v1/import/link-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "wallet", "accountId": OwnerAccount}},
			// A mapped card linked to another writable account is remapped.
			{Label: "link-account-remap", Method: "POST", Path: "/api/v1/import/link-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "wallet", "accountId": SharedAccount}},
			{Label: "get-queued-event-list-after-link", Method: "GET", Path: "/api/v1/import/get-queued-event-list", Auth: "owner"},
			// Txn1 itself was never touched by the conversion (it created a new
			// row instead), so its provenance list is empty.
			{Label: "get-transaction-import-list-no-provenance", Method: "GET", Path: "/api/v1/import/get-transaction-import-list?transactionId=" + Txn1, Auth: "owner"},
			// every row of the phone source, newest first, whatever its status
			{Label: "get-source-history", Method: "GET", Path: "/api/v1/import/get-source-history?sourceId=" + ImportSourcePhone, Auth: "owner"},
			{Label: "get-source-history-past-the-end", Method: "GET", Path: "/api/v1/import/get-source-history?sourceId=" + ImportSourcePhone + "&offset=50", Auth: "owner"},
			{Label: "err:get-source-history-bad-offset", Method: "GET", Path: "/api/v1/import/get-source-history?sourceId=" + ImportSourcePhone + "&offset=-1", Auth: "owner"},
			{Label: "err:get-source-history-foreign-source", Method: "GET", Path: "/api/v1/import/get-source-history?sourceId=" + ImportSourcePhone, Auth: "guest"},
			{Label: "ignore-account", Method: "POST", Path: "/api/v1/import/ignore-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "eurocard"}},
			// "map instead" over an ignored card is allowed.
			{Label: "link-ignored-card-map-instead", Method: "POST", Path: "/api/v1/import/link-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "eurocard", "accountId": OwnerAccount}},
			{Label: "unlink-account", Method: "POST", Path: "/api/v1/import/unlink-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "wallet"}},
			{Label: "unlink-account-unknown-card-noop", Method: "POST", Path: "/api/v1/import/unlink-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "nope"}},
			{Label: "get-source-list-after-unlink", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "owner"},
		}
	}})

	register(Scenario{Name: "import_ingest", Calls: func() []Call {
		return []Call{
			// Unmapped card -> queued, under the ingest-scoped PAT.
			{Label: "ingest-queued", Method: "POST", Path: "/api/v1/import/ingest-apple-wallet-event", Auth: "ingest",
				RawBody: []byte(`{"account":"wallet","payee":"Coffee Corner","amount":"3.25","currency":"USD","eventId":"tap-3"}`), ContentType: "application/json"},
			{Label: "ingest-duplicate", Method: "POST", Path: "/api/v1/import/ingest-apple-wallet-event", Auth: "ingest",
				RawBody: []byte(`{"account":"wallet","payee":"Coffee Corner","amount":"3.25","currency":"USD","eventId":"tap-3"}`), ContentType: "application/json"},
			{Label: "link-account", Method: "POST", Path: "/api/v1/import/link-account", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "externalAccountId": "wallet", "accountId": OwnerAccount}},
			// Mapped card, no candidate -> created; a full-scope token may push too.
			{Label: "ingest-created", Method: "POST", Path: "/api/v1/import/ingest-apple-wallet-event", Auth: "owner",
				RawBody: []byte(`{"account":"Wallet","payee":"Grocer","amount":"$41.10","currency":"usd","occurredAt":"2026-08-20T10:42:03-07:00","eventId":"tap-4"}`), ContentType: "application/json"},
			{Label: "ingest-failed-payload", Method: "POST", Path: "/api/v1/import/ingest-apple-wallet-event", Auth: "ingest",
				RawBody: []byte(`{"account":"wallet","amount":"free","currency":"USD"}`), ContentType: "application/json"},
			{Label: "ingest-not-json", Method: "POST", Path: "/api/v1/import/ingest-apple-wallet-event", Auth: "ingest",
				RawBody: []byte(`not json at all`), ContentType: "text/plain"},
			{Label: "get-queued-event-list", Method: "GET", Path: "/api/v1/import/get-queued-event-list", Auth: "owner"},
			{Label: "get-transaction-list", Method: "GET", Path: "/api/v1/transaction/get-transaction-list?accountId=" + OwnerAccount, Auth: "owner"},
			// Guest has no source: coded 400 (import.source_not_found).
			{Label: "err:ingest-no-source", Method: "POST", Path: "/api/v1/import/ingest-apple-wallet-event", Auth: "guest",
				RawBody: []byte(`{"account":"x","amount":"1","currency":"USD"}`), ContentType: "application/json"},
			// Scope + access enforcement live in the middleware; both envelopes are frozen.
			{Label: "err:ingest-token-on-management-route", Method: "POST", Path: "/api/v1/import/create-source", Auth: "ingest",
				Body: map[string]any{"provider": "apple-wallet", "name": "x"}},
			{Label: "err:ingest-token-on-read-route", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "ingest"},
			{Label: "err:readonly-ingest", Method: "POST", Path: "/api/v1/import/ingest-apple-wallet-event", Auth: "readonly",
				RawBody: []byte(`{"account":"x","amount":"1","currency":"USD"}`), ContentType: "application/json"},
		}
	}})

	register(Scenario{Name: "import_queue", Calls: func() []Call {
		return []Call{
			{Label: "get-queued-event-list", Method: "GET", Path: "/api/v1/import/get-queued-event-list", Auth: "owner"},
			{Label: "skip-queued-event", Method: "POST", Path: "/api/v1/import/skip-queued-event", Auth: "owner",
				Body: map[string]any{"linkId": ImportLinkQueued}},
			{Label: "err:skip-queued-event-again", Method: "POST", Path: "/api/v1/import/skip-queued-event", Auth: "owner",
				Body: map[string]any{"linkId": ImportLinkQueued}},
			{Label: "unskip-queued-event", Method: "POST", Path: "/api/v1/import/unskip-queued-event", Auth: "owner",
				Body: map[string]any{"linkId": ImportLinkQueued}},
			{Label: "err:unskip-queued-event-again", Method: "POST", Path: "/api/v1/import/unskip-queued-event", Auth: "owner",
				Body: map[string]any{"linkId": ImportLinkQueued}},
			{Label: "err:skip-foreign-link", Method: "POST", Path: "/api/v1/import/skip-queued-event", Auth: "guest",
				Body: map[string]any{"linkId": ImportLinkQueued}},
			// Manual import of the queued tap: the SPA prefills create-transaction from the row.
			// "id" in the transaction body is the idempotency operation key only
			// (create-transaction always mints a fresh entity id), so the
			// resulting transaction's real id is not knowable here to reference
			// in a later GET's query string — the provenance read below uses
			// Txn2 (already linked by the base seed) instead.
			{Label: "import-queued-event", Method: "POST", Path: "/api/v1/import/import-queued-event", Auth: "owner",
				Body: map[string]any{"linkId": ImportLinkQueued, "transaction": map[string]any{
					"id": "b0000000-0000-0000-0000-0000000000f1", "type": "expense", "accountId": OwnerAccount,
					"amount": "12.50", "categoryId": CatFood, "payeeId": PayeeShop, "date": "2026-08-20 17:42:03", "description": "Shop (wallet)", "labelIds": []string{}}}},
			{Label: "err:import-queued-event-again", Method: "POST", Path: "/api/v1/import/import-queued-event", Auth: "owner",
				Body: map[string]any{"linkId": ImportLinkQueued, "transaction": map[string]any{
					"id": "b0000000-0000-0000-0000-0000000000f2", "type": "expense", "accountId": OwnerAccount,
					"amount": "12.50", "date": "2026-08-20 17:42:03", "labelIds": []string{}}}},
			{Label: "get-transaction-import-list", Method: "GET", Path: "/api/v1/import/get-transaction-import-list?transactionId=" + Txn2, Auth: "owner"},
			{Label: "err:get-transaction-import-list-blank", Method: "GET", Path: "/api/v1/import/get-transaction-import-list", Auth: "owner"},
			{Label: "get-transaction-import-list-foreign-empty", Method: "GET", Path: "/api/v1/import/get-transaction-import-list?transactionId=" + Txn2, Auth: "guest"},
			// Failed event: retry re-parses the stored payload (still broken -> failed again), then discard.
			{Label: "retry-event", Method: "POST", Path: "/api/v1/import/retry-event", Auth: "owner",
				Body: map[string]any{"eventId": ImportEventFailed}},
			{Label: "err:retry-event-not-failed", Method: "POST", Path: "/api/v1/import/retry-event", Auth: "owner",
				Body: map[string]any{"eventId": ImportEventQueued}},
			{Label: "discard-event", Method: "POST", Path: "/api/v1/import/discard-event", Auth: "owner",
				Body: map[string]any{"eventId": ImportEventFailed}},
			{Label: "err:discard-event-gone", Method: "POST", Path: "/api/v1/import/discard-event", Auth: "owner",
				Body: map[string]any{"eventId": ImportEventFailed}},
			{Label: "get-queued-event-list-final", Method: "GET", Path: "/api/v1/import/get-queued-event-list", Auth: "owner"},
			// A bank row whose transaction was deleted: it is never re-imported
			// on its own; reimport-link runs its stored event again on request.
			{Label: "err:reimport-link-live", Method: "POST", Path: "/api/v1/import/reimport-link", Auth: "owner",
				Body: map[string]any{"linkId": ImportLinkTxn2}},
			{Label: "err:reimport-link-foreign", Method: "POST", Path: "/api/v1/import/reimport-link", Auth: "guest",
				Body: map[string]any{"linkId": ImportLinkGone}},
			{Label: "err:reimport-link-blank", Method: "POST", Path: "/api/v1/import/reimport-link", Auth: "owner",
				Body: map[string]any{"linkId": ""}},
			{Label: "reimport-link", Method: "POST", Path: "/api/v1/import/reimport-link", Auth: "owner",
				Body: map[string]any{"linkId": ImportLinkGone}},
			{Label: "get-run-after-reimport", Method: "GET", Path: "/api/v1/import/get-run?id=" + ImportRunSeeded, Auth: "owner"},
		}
	}})

	register(Scenario{Name: "import_simplefin_credentials", Calls: func() []Call {
		return []Call{
			{Label: "get-credential-key-none", Method: "GET", Path: "/api/v1/import/get-credential-key", Auth: "owner"},
			{Label: "set-credential-key", Method: "POST", Path: "/api/v1/import/set-credential-key", Auth: "owner",
				Body: map[string]any{"wrappedDataKey": "v1:aXY=:Y3Q=", "kdf": `{"alg":"PBKDF2-SHA256","salt":"c2FsdA==","iterations":600000}`}},
			{Label: "get-credential-key", Method: "GET", Path: "/api/v1/import/get-credential-key", Auth: "owner"},
			{Label: "err:set-credential-key-blank", Method: "POST", Path: "/api/v1/import/set-credential-key", Auth: "owner",
				Body: map[string]any{"wrappedDataKey": "", "kdf": ""}},
			{Label: "claim-setup-token", Method: "POST", Path: "/api/v1/import/claim-setup-token", Auth: "guest",
				Body: map[string]any{"setupToken": "aHR0cHM6Ly9icmlkZ2UuZXhhbXBsZS9zaW1wbGVmaW4vY2xhaW0vYWJj"}},
			{Label: "err:claim-setup-token-used", Method: "POST", Path: "/api/v1/import/claim-setup-token", Auth: "guest",
				Body: map[string]any{"setupToken": "used"}},
			{Label: "err:claim-setup-token-blank", Method: "POST", Path: "/api/v1/import/claim-setup-token", Auth: "guest",
				Body: map[string]any{"setupToken": ""}},
			// Guest connects a bank: the ciphertext is opaque to the server.
			{Label: "create-source-simplefin", Method: "POST", Path: "/api/v1/import/create-source", Auth: "guest",
				Body: map[string]any{"provider": "simplefin", "name": "My Bank", "credentialCiphertext": "v1:aXY=:Y3Q="}},
			{Label: "err:create-source-simplefin-no-ciphertext", Method: "POST", Path: "/api/v1/import/create-source", Auth: "guest",
				Body: map[string]any{"provider": "simplefin", "name": "My Bank"}},
			// Reconnect: same (user, provider) -> same source, new ciphertext + name.
			{Label: "create-source-simplefin-reconnect", Method: "POST", Path: "/api/v1/import/create-source", Auth: "guest",
				Body: map[string]any{"provider": "simplefin", "name": "My Bank (new)", "credentialCiphertext": "v1:aXYy:Y3Qy"}},
			{Label: "get-source-list-guest-bank", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "guest"},
		}
	}})

	register(Scenario{Name: "import_simplefin_sync", Calls: func() []Call {
		// ClockTime is "now"; the window is the last 30 days, which is where the
		// stub provider dates its rows. Request bodies are not part of the golden.
		day := func(offset int) string { return ClockTime.AddDate(0, 0, offset).Format("2006-01-02") }
		start, end := day(-30), day(0)
		return []Call{
			{Label: "list-external-accounts", Method: "POST", Path: "/api/v1/import/list-external-accounts", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourceBank, "accessUrl": stubAccessURL}},
			{Label: "err:list-external-accounts-bad-url", Method: "POST", Path: "/api/v1/import/list-external-accounts", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourceBank, "accessUrl": "https://nope.example/"}},
			{Label: "err:list-external-accounts-push-source", Method: "POST", Path: "/api/v1/import/list-external-accounts", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourcePhone, "accessUrl": stubAccessURL}},
			// ACT-CHK is mapped -> 2 created; ACT-SAV unmapped -> 1 queued; one bridge warning -> partial.
			{Label: "sync-source", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourceBank, "accessUrl": stubAccessURL, "startDate": start, "endDate": end}},
			// Same range again: every row is a duplicate, nothing is counted.
			{Label: "sync-source-again", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourceBank, "accessUrl": stubAccessURL, "startDate": start, "endDate": end}},
			{Label: "err:sync-source-range", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourceBank, "accessUrl": stubAccessURL, "startDate": day(1), "endDate": start}},
			{Label: "err:sync-source-down", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "owner",
				Body: map[string]any{"sourceId": ImportSourceBank, "accessUrl": stubDownURL, "startDate": start, "endDate": end}},
			// The failed run surfaces on the source list (Inbox "Sync problems").
			{Label: "get-source-list-after-failed-sync", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "owner"},
			{Label: "err:sync-source-foreign", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "guest",
				Body: map[string]any{"sourceId": ImportSourceBank, "accessUrl": stubAccessURL, "startDate": start, "endDate": end}},
			{Label: "err:readonly-sync-source", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "readonly",
				Body: map[string]any{"sourceId": ImportSourceBank, "accessUrl": stubAccessURL, "startDate": start}},
			{Label: "get-run-list", Method: "GET", Path: "/api/v1/import/get-run-list", Auth: "owner"},
			{Label: "get-run-list-by-source", Method: "GET", Path: "/api/v1/import/get-run-list?sourceId=" + ImportSourceBank, Auth: "owner"},
			{Label: "get-run-list-guest-empty", Method: "GET", Path: "/api/v1/import/get-run-list", Auth: "guest"},
			// The sync's run id is server-minted and Call.CaptureIDInto only reads
			// data.item.id, so get-run reads the SEEDED run (fixture.go) instead.
			{Label: "get-run", Method: "GET", Path: "/api/v1/import/get-run?id=" + ImportRunSeeded, Auth: "owner"},
			{Label: "err:get-run-foreign", Method: "GET", Path: "/api/v1/import/get-run?id=" + ImportRunSeeded, Auth: "guest"},
			{Label: "err:get-run-unknown", Method: "GET", Path: "/api/v1/import/get-run?id=00000000-0000-0000-0000-000000000000", Auth: "owner"},
			{Label: "get-source-list-after-sync", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "owner"},
			{Label: "get-queued-event-list-after-sync", Method: "GET", Path: "/api/v1/import/get-queued-event-list", Auth: "owner"},
		}
	}})

	register(Scenario{Name: "import_bridge_list", Calls: func() []Call {
		return []Call{
			{Label: "get-bridge-list", Method: "GET", Path: "/api/v1/import/get-bridge-list", Auth: "owner"},
			{Label: "get-bridge-list-readonly", Method: "GET", Path: "/api/v1/import/get-bridge-list", Auth: "readonly"},
			{Label: "err:get-bridge-list-no-token", Method: "GET", Path: "/api/v1/import/get-bridge-list", Auth: "", ExpectStatus: 401},
			{Label: "err:get-bridge-list-ingest", Method: "GET", Path: "/api/v1/import/get-bridge-list", Auth: "ingest", ExpectStatus: 401},
			{Label: "err:get-bridge-list-read", Method: "GET", Path: "/api/v1/import/get-bridge-list", Auth: "read", ExpectStatus: 401},
		}
	}})

	register(Scenario{Name: "import_bridge_connect_sync", Calls: func() []Call {
		day := func(offset int) string { return ClockTime.AddDate(0, 0, offset).Format("2006-01-02") }
		start, end := day(-30), day(0)
		var bridgeSource string
		return []Call{
			{Label: "claim-setup-token", Method: "POST", Path: "/api/v1/import/claim-setup-token", Auth: "guest",
				Body: map[string]any{"setupToken": "bridge-setup-token", "provider": "bridge:example"}},
			{Label: "err:claim-setup-token-used", Method: "POST", Path: "/api/v1/import/claim-setup-token", Auth: "guest",
				Body: map[string]any{"setupToken": "used", "provider": "bridge:example"}, ExpectStatus: 403},
			{Label: "err:claim-setup-token-unknown-bridge", Method: "POST", Path: "/api/v1/import/claim-setup-token", Auth: "guest",
				Body: map[string]any{"setupToken": "bridge-setup-token", "provider": "bridge:nope"}, ExpectStatus: 400},
			{Label: "err:claim-setup-token-bad-provider", Method: "POST", Path: "/api/v1/import/claim-setup-token", Auth: "guest",
				Body: map[string]any{"setupToken": "bridge-setup-token", "provider": "bridge:"}, ExpectStatus: 400},
			{Label: "create-source", Method: "POST", Path: "/api/v1/import/create-source", Auth: "guest",
				Body: map[string]any{"provider": "bridge:example", "name": "Example", "credentialCiphertext": "v1:aXY=:Y3Q="}, CaptureIDInto: &bridgeSource},
			{Label: "get-source-list", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "guest"},
			{Label: "list-external-accounts", Method: "POST", Path: "/api/v1/import/list-external-accounts", Auth: "guest",
				Body: map[string]any{"sourceId": &bridgeSource, "accessUrl": stubAccessURL}},
			{Label: "sync-source", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "guest",
				Body: map[string]any{"sourceId": &bridgeSource, "accessUrl": stubAccessURL, "startDate": start, "endDate": end}},
			{Label: "err:sync-source-down", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "guest",
				Body: map[string]any{"sourceId": &bridgeSource, "accessUrl": stubDownURL, "startDate": start, "endDate": end}, ExpectStatus: 400},
		}
	}})

	// The guest owns SharedAccount and maps a bridge account onto it; who
	// may read its holds follows read access to the account, and a mapping
	// that stops being active hides them from everyone.
	register(Scenario{Name: "import_bridge_pending", PendingShares: true, Calls: func() []Call {
		start := ClockTime.AddDate(0, 0, -30).Format("2006-01-02")
		var bridgeSource string
		list := func(label, auth string) Call {
			return Call{Label: label, Method: "GET", Path: "/api/v1/import/get-pending-transaction-list", Auth: auth}
		}
		denied := func(label, auth string) Call {
			c := list(label, auth)
			c.ExpectStatus = 401
			return c
		}
		return []Call{
			{Label: "create-source", Method: "POST", Path: "/api/v1/import/create-source", Auth: "guest",
				Body: map[string]any{"provider": "bridge:example", "name": "Example", "credentialCiphertext": "v1:aXY=:Y3Q="}, CaptureIDInto: &bridgeSource},
			{Label: "link-account", Method: "POST", Path: "/api/v1/import/link-account", Auth: "guest",
				Body: map[string]any{"sourceId": &bridgeSource, "externalAccountId": "ACT-CHK", "accountId": SharedAccount}},
			{Label: "sync-source", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "guest",
				Body: map[string]any{"sourceId": &bridgeSource, "accessUrl": stubPendingURL, "startDate": start}},
			list("get-pending-transaction-list-source-owner", "guest"),
			list("get-pending-transaction-list-user-share", "owner"),
			list("get-pending-transaction-list-guest-share", "share_guest"),
			list("get-pending-transaction-list-unaccepted-share", "share_pending"),
			list("get-pending-transaction-list-no-access", "readonly"),
			denied("err:get-pending-transaction-list-no-token", ""),
			denied("err:get-pending-transaction-list-ingest", "ingest"),
			denied("err:get-pending-transaction-list-read", "read"),
			denied("err:get-pending-transaction-list-mcp", "mcp"),
			{Label: "revoke-access", Method: "POST", Path: "/api/v1/account/revoke-access", Auth: "guest",
				Body: map[string]any{"accountId": SharedAccount, "userId": OwnerID}},
			list("get-pending-transaction-list-revoked", "owner"),
			{Label: "ignore-account", Method: "POST", Path: "/api/v1/import/ignore-account", Auth: "guest",
				Body: map[string]any{"sourceId": &bridgeSource, "externalAccountId": "ACT-CHK"}},
			list("get-pending-transaction-list-ignored", "guest"),
		}
	}})

	// The source's owner hides its holds from everyone on the account; a sync
	// still stores them, so switching on shows them without another sync.
	register(Scenario{Name: "import_bridge_pending_switch", PendingShares: true, Calls: func() []Call {
		start := ClockTime.AddDate(0, 0, -30).Format("2006-01-02")
		var bridgeSource string
		list := func(label, auth string) Call {
			return Call{Label: label, Method: "GET", Path: "/api/v1/import/get-pending-transaction-list", Auth: auth}
		}
		toggle := func(label, auth string, body map[string]any, status int) Call {
			return Call{Label: label, Method: "POST", Path: "/api/v1/import/update-source-pending", Auth: auth, Body: body, ExpectStatus: status}
		}
		return []Call{
			{Label: "create-source", Method: "POST", Path: "/api/v1/import/create-source", Auth: "guest",
				Body: map[string]any{"provider": "bridge:example", "name": "Example", "credentialCiphertext": "v1:aXY=:Y3Q="}, CaptureIDInto: &bridgeSource},
			{Label: "link-account", Method: "POST", Path: "/api/v1/import/link-account", Auth: "guest",
				Body: map[string]any{"sourceId": &bridgeSource, "externalAccountId": "ACT-CHK", "accountId": SharedAccount}},
			{Label: "sync-source", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "guest",
				Body: map[string]any{"sourceId": &bridgeSource, "accessUrl": stubPendingURL, "startDate": start}},
			toggle("update-source-pending-off", "guest", map[string]any{"id": &bridgeSource, "enabled": false}, 0),
			{Label: "get-source-list-off", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "guest"},
			list("get-pending-transaction-list-off-source-owner", "guest"),
			list("get-pending-transaction-list-off-user-share", "owner"),
			list("get-pending-transaction-list-off-guest-share", "share_guest"),
			{Label: "sync-source-off", Method: "POST", Path: "/api/v1/import/sync-source", Auth: "guest",
				Body: map[string]any{"sourceId": &bridgeSource, "accessUrl": stubPendingURL, "startDate": start}},
			toggle("update-source-pending-on", "guest", map[string]any{"id": &bridgeSource, "enabled": true}, 0),
			list("get-pending-transaction-list-on-source-owner", "guest"),
			list("get-pending-transaction-list-on-user-share", "owner"),
			toggle("err:update-source-pending-foreign", "owner", map[string]any{"id": &bridgeSource, "enabled": false}, 400),
			toggle("err:update-source-pending-unknown", "guest", map[string]any{"id": "00000000-0000-0000-0000-000000000000", "enabled": false}, 400),
			toggle("err:update-source-pending-simplefin", "owner", map[string]any{"id": ImportSourceBank, "enabled": false}, 400),
			toggle("err:update-source-pending-no-enabled", "guest", map[string]any{"id": &bridgeSource}, 400),
			toggle("err:update-source-pending-readonly", "readonly", map[string]any{"id": &bridgeSource, "enabled": false}, 402),
			toggle("err:update-source-pending-no-token", "", map[string]any{"id": &bridgeSource, "enabled": false}, 401),
			{Label: "get-source-list-after", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "guest"},
		}
	}})

	register(Scenario{Name: "import_sync_interval", Calls: func() []Call {
		set := func(label, auth string, body map[string]any, status int) Call {
			return Call{Label: label, Method: "POST", Path: "/api/v1/import/update-source-sync-interval", Auth: auth, Body: body, ExpectStatus: status}
		}
		return []Call{
			set("update-source-sync-interval", "owner", map[string]any{"id": ImportSourceBank, "hours": 168}, 0),
			{Label: "get-source-list", Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "owner"},
			set("err:update-source-sync-interval-range", "owner", map[string]any{"id": ImportSourceBank, "hours": 721}, 400),
			set("err:update-source-sync-interval-no-hours", "owner", map[string]any{"id": ImportSourceBank}, 400),
			set("err:update-source-sync-interval-foreign", "guest", map[string]any{"id": ImportSourceBank, "hours": 1}, 400),
			set("err:update-source-sync-interval-no-token", "", map[string]any{"id": ImportSourceBank, "hours": 1}, 401),
		}
	}})

	// A bank sign-in over the Econumo bridge protocol: question, wrong code,
	// accounts, a sync, an error of the bridge, and signing out everywhere,
	// after which the old connection id is refused.
	register(Scenario{Name: "import_ebridge", Calls: func() []Call {
		start, end := ClockTime.AddDate(0, 0, -30).Format("2006-01-02"), ClockTime.Format("2006-01-02")
		var source, connection string
		begin := func(label, auth, provider string, status int) Call {
			return Call{Label: label, Method: "POST", Path: "/api/v1/import/start-bridge-connection", Auth: auth,
				Body: map[string]any{"provider": provider}, ExpectStatus: status}
		}
		begun := func(label, path string, into *string) Call {
			c := begin(label, "guest", stubEBridgeProvider, 0)
			c.CapturePath, c.CaptureIDInto = path, into
			return c
		}
		again := begun("start-bridge-connection-again", "data.connectionId", &connection)
		again.Body = map[string]any{"provider": stubEBridgeProvider, "sourceId": &source}
		call := func(label, auth string, status int, over map[string]any) Call {
			body := map[string]any{"sourceId": &source, "connectionId": &connection, "session": stubEBridgeSession,
				"connection": nil, "balancesOnly": true, "interactive": true}
			for k, v := range over {
				body[k] = v
			}
			return Call{Label: label, Method: "POST", Path: "/api/v1/import/call-bridge", Auth: auth, Body: body, ExpectStatus: status}
		}
		dated := func(connection string) map[string]any {
			return map[string]any{"connection": connection, "balancesOnly": false, "interactive": false, "startDate": start, "endDate": end}
		}
		cancel := func(label, auth string, status int) Call {
			return Call{Label: label, Method: "POST", Path: "/api/v1/import/cancel-bridge-session", Auth: auth, ExpectStatus: status,
				Body: map[string]any{"sourceId": &source, "connectionId": &connection, "session": stubEBridgeSession}}
		}
		stored := func(label, auth string, status int) Call {
			return Call{Label: label, Method: "GET", Path: "/api/v1/import/get-bridge-connection?sourceId=", PathID: &source, Auth: auth, ExpectStatus: status}
		}
		setKey := func(label string, replaces, status int) Call {
			return Call{Label: label, Method: "POST", Path: "/api/v1/import/set-credential-key", Auth: "guest", ExpectStatus: status,
				Body: map[string]any{"wrappedDataKey": "v1:aXY=:Y3Q=", "kdf": "{}", "replaces": replaces,
					"publicKey": "Q9EuzzYPwOYlxz-xLwI955mh01xjIvrdTnF-w9rLMDg", "privateKeyCiphertext": "v1:aXY=:cHJpdg=="}}
		}
		signOut := func(label, auth string, status int) Call {
			return Call{Label: label, Method: "POST", Path: "/api/v1/import/sign-out-bridge", Auth: auth, ExpectStatus: status,
				Body: map[string]any{"sourceId": &source}}
		}
		list := func(label string) Call {
			return Call{Label: label, Method: "GET", Path: "/api/v1/import/get-source-list", Auth: "guest"}
		}
		search := func(label, query string, status int) Call {
			return Call{Label: label, Method: "GET", Path: "/api/v1/import/search-bank-list?" + query, Auth: "guest", ExpectStatus: status}
		}
		return []Call{
			begin("err:start-bridge-connection-no-passphrase", "guest", stubEBridgeProvider, 400),
			setKey("set-credential-key-pair", 0, 0),
			setKey("err:set-credential-key-changed", 0, 400),
			begun("start-bridge-connection", "data.sourceId", &source),
			again,
			begin("err:start-bridge-connection-unknown", "guest", "ebridge:example:nope", 400),
			begin("err:start-bridge-connection-blank", "guest", "", 400),
			begin("err:start-bridge-connection-readonly", "readonly", stubEBridgeProvider, 402),
			begin("err:start-bridge-connection-no-token", "", stubEBridgeProvider, 401),
			list("get-source-list-not-connected"),
			call("call-bridge-question", "guest", 0, nil),
			call("call-bridge-wrong-code", "guest", 0, map[string]any{"ask": "code", "answers": map[string]any{"code": "1"}}),
			cancel("cancel-bridge-session", "guest", 0),
			call("call-bridge-accounts", "guest", 0, map[string]any{"ask": "code", "answers": map[string]any{"code": "004217"}}),
			stored("get-bridge-connection", "guest", 0),
			stored("err:get-bridge-connection-foreign", "owner", 400),
			stored("err:get-bridge-connection-no-token", "", 401),
			list("get-source-list-connected"),
			call("call-bridge-sync", "guest", 0, dated("stub-connection")),
			call("call-bridge-try-later", "guest", 0, dated("down")),
			{Label: "err:create-source-ebridge", Method: "POST", Path: "/api/v1/import/create-source", Auth: "guest",
				Body: map[string]any{"provider": stubEBridgeProvider, "name": "City Bank", "credentialCiphertext": "v1:aXY=:Y3Q="}, ExpectStatus: 400},
			call("err:call-bridge-invalid", "guest", 400, map[string]any{"session": "short", "answers": map[string]any{"code": "1"}, "balancesOnly": false}),
			call("err:call-bridge-foreign", "owner", 400, nil),
			call("err:call-bridge-readonly", "readonly", 402, nil),
			call("err:call-bridge-no-token", "", 401, nil),
			cancel("err:cancel-bridge-session-foreign", "owner", 400),
			search("search-bank-list", "query=city%20bank&country=US", 0),
			search("search-bank-list-remote", "query=city&remote=1", 0),
			search("search-bank-list-empty", "", 0),
			{Label: "err:search-bank-list-no-token", Method: "GET", Path: "/api/v1/import/search-bank-list", ExpectStatus: 401},
			signOut("err:sign-out-bridge-foreign", "owner", 400),
			call("call-bridge-outdated", "guest", 0, map[string]any{"session": "Tw0vYQ1m5sT8uW2zB4cD6e"}),
			signOut("sign-out-bridge", "guest", 0),
			stored("get-bridge-connection-signed-out", "guest", 0),
			call("err:call-bridge-ended", "guest", 400, map[string]any{"connection": "stub-connection"}),
			cancel("err:cancel-bridge-session-ended", "guest", 400),
		}
	}})

	register(Scenario{Name: "import_pending_no_providers", NoPullProviders: true, Calls: func() []Call {
		return []Call{
			{Label: "get-pending-transaction-list", Method: "GET", Path: "/api/v1/import/get-pending-transaction-list", Auth: "owner"},
		}
	}})

	// Rules: each of these scenarios runs on its own fresh seeded DB (see
	// smoke_test.go), so a scenario that acts on a rule creates it first as
	// its own Call — a rule created in one scenario is NOT visible to another.
	// matchValue "Blue Bottle" never appears in any seeded external payee, so
	// preview/apply are deterministic zero-match golden data.
	const ruleID = "0192b1e4-0000-7000-8000-00000000c001"
	ruleSpec := map[string]any{"action": "classify", "matchField": "external_payee", "matchType": "contains", "matchValue": "Blue Bottle", "categoryId": CatFood, "priority": 1}
	withID := func(id string, spec map[string]any) map[string]any {
		out := map[string]any{"id": id}
		for k, v := range spec {
			out[k] = v
		}
		return out
	}

	register(Scenario{Name: "import_rule_list_empty", Calls: func() []Call {
		return []Call{
			{Label: "get-rule-list-empty", Method: "GET", Path: "/api/v1/import/get-rule-list", Auth: "owner"},
		}
	}})

	register(Scenario{Name: "import_rule_create", Calls: func() []Call {
		return []Call{
			{Label: "create-rule", Method: "POST", Path: "/api/v1/import/create-rule", Auth: "owner", Body: withID(ruleID, ruleSpec)},
		}
	}})

	register(Scenario{Name: "import_rule_create_skip_with_target_err", Calls: func() []Call {
		return []Call{
			// A skip rule may not carry a target: categoryId is rejected as a per-field error.
			{Label: "err:create-rule-skip-with-category", Method: "POST", Path: "/api/v1/import/create-rule", Auth: "owner",
				Body: map[string]any{"id": "0192b1e4-0000-7000-8000-00000000c002", "action": "skip", "matchField": "external_payee", "matchType": "contains", "matchValue": "x", "categoryId": CatFood}},
		}
	}})

	register(Scenario{Name: "import_rule_update", Calls: func() []Call {
		return []Call{
			{Label: "create-rule", Method: "POST", Path: "/api/v1/import/create-rule", Auth: "owner", Body: withID(ruleID, ruleSpec)},
			{Label: "update-rule", Method: "POST", Path: "/api/v1/import/update-rule", Auth: "owner", Body: withID(ruleID, map[string]any{"action": "classify", "matchField": "external_payee", "matchType": "contains", "matchValue": "Third Wave", "categoryId": CatFood, "priority": 2})},
		}
	}})

	register(Scenario{Name: "import_rule_preview", Calls: func() []Call {
		return []Call{
			{Label: "preview-rule", Method: "POST", Path: "/api/v1/import/preview-rule", Auth: "owner",
				Body: map[string]any{"action": "classify", "matchField": "external_payee", "matchType": "contains", "matchValue": "Blue Bottle", "categoryId": CatFood, "scope": "all"}},
		}
	}})

	register(Scenario{Name: "import_rule_preview_bad_scope_err", Calls: func() []Call {
		return []Call{
			// An unrecognized scope literal must be rejected at the DTO level
			// (common.invalid_choice on "scope"), not silently defaulted to
			// "all" by scopedLinks's default branch.
			{Label: "err:preview-rule-bad-scope", Method: "POST", Path: "/api/v1/import/preview-rule", Auth: "owner",
				Body: map[string]any{"action": "classify", "matchField": "external_payee", "matchType": "contains", "matchValue": "Blue Bottle", "categoryId": CatFood, "scope": "nonsense"}},
		}
	}})

	register(Scenario{Name: "import_rule_apply", Calls: func() []Call {
		return []Call{
			{Label: "create-rule", Method: "POST", Path: "/api/v1/import/create-rule", Auth: "owner", Body: withID(ruleID, ruleSpec)},
			// No seeded import link's external payee contains "Blue Bottle", so this matches nothing.
			{Label: "apply-rule", Method: "POST", Path: "/api/v1/import/apply-rule", Auth: "owner", Body: map[string]any{"ruleId": ruleID, "scope": "all"}},
		}
	}})

	register(Scenario{Name: "import_rule_delete", Calls: func() []Call {
		return []Call{
			{Label: "create-rule", Method: "POST", Path: "/api/v1/import/create-rule", Auth: "owner", Body: withID(ruleID, ruleSpec)},
			{Label: "delete-rule", Method: "POST", Path: "/api/v1/import/delete-rule", Auth: "owner", Body: map[string]any{"id": ruleID}},
		}
	}})

	register(Scenario{Name: "import_rule_delete_unknown_err", Calls: func() []Call {
		return []Call{
			// Fresh DB, no rule with this id: NotFoundError renders as 400 here.
			{Label: "err:delete-rule-unknown", Method: "POST", Path: "/api/v1/import/delete-rule", Auth: "owner", Body: map[string]any{"id": ruleID}},
		}
	}})

	// The seed holds one open suggestion of the owner's (PayeeShop for the
	// Employer tap on Txn2); the harness has no AI, so none is ever created.
	const suggestionRuleID = "0192b1e4-0000-7000-8000-00000000c010"
	register(Scenario{Name: "import_suggestion_list", Calls: func() []Call {
		return []Call{
			{Label: "get-suggestion-list", Method: "GET", Path: "/api/v1/import/get-suggestion-list", Auth: "owner"},
			{Label: "get-suggestion-list-guest", Method: "GET", Path: "/api/v1/import/get-suggestion-list", Auth: "guest"},
		}
	}})

	register(Scenario{Name: "import_suggestion_accept", Calls: func() []Call {
		return []Call{
			{Label: "create-rule", Method: "POST", Path: "/api/v1/import/create-rule", Auth: "owner",
				Body: map[string]any{"id": suggestionRuleID, "action": "classify", "matchField": "external_payee", "matchType": "contains", "matchValue": "Employer", "payeeId": PayeeShop}},
			{Label: "accept-suggestion", Method: "POST", Path: "/api/v1/import/accept-suggestion", Auth: "owner",
				Body: map[string]any{"id": ImportSuggestionEmployer, "ruleId": suggestionRuleID}},
			{Label: "get-suggestion-list-after-accept", Method: "GET", Path: "/api/v1/import/get-suggestion-list", Auth: "owner"},
			{Label: "get-transaction-list-after-accept", Method: "GET", Path: "/api/v1/transaction/get-transaction-list?accountId=" + OwnerAccount, Auth: "owner"},
		}
	}})

	register(Scenario{Name: "import_suggestion_accept_err", Calls: func() []Call {
		return []Call{
			{Label: "err:accept-suggestion-blank", Method: "POST", Path: "/api/v1/import/accept-suggestion", Auth: "owner",
				Body: map[string]any{"id": "", "ruleId": "nope"}},
			// another user's suggestion reads as missing
			{Label: "err:accept-suggestion-foreign", Method: "POST", Path: "/api/v1/import/accept-suggestion", Auth: "guest",
				Body: map[string]any{"id": ImportSuggestionEmployer, "ruleId": suggestionRuleID}},
			{Label: "err:accept-suggestion-unknown-rule", Method: "POST", Path: "/api/v1/import/accept-suggestion", Auth: "owner",
				Body: map[string]any{"id": ImportSuggestionEmployer, "ruleId": suggestionRuleID}},
		}
	}})

	register(Scenario{Name: "import_suggestion_dismiss", Calls: func() []Call {
		return []Call{
			{Label: "err:dismiss-suggestion-foreign", Method: "POST", Path: "/api/v1/import/dismiss-suggestion", Auth: "guest",
				Body: map[string]any{"id": ImportSuggestionEmployer}},
			{Label: "dismiss-suggestion", Method: "POST", Path: "/api/v1/import/dismiss-suggestion", Auth: "owner",
				Body: map[string]any{"id": ImportSuggestionEmployer}},
			{Label: "err:dismiss-suggestion-again", Method: "POST", Path: "/api/v1/import/dismiss-suggestion", Auth: "owner",
				Body: map[string]any{"id": ImportSuggestionEmployer}},
		}
	}})

	register(Scenario{Name: "import_suggest_match_text", Calls: func() []Call {
		return []Call{
			{Label: "suggest-match-text-no-ai", Method: "POST", Path: "/api/v1/import/suggest-match-text", Auth: "owner",
				Body: map[string]any{"linkId": ImportLinkTxn2}},
			{Label: "err:suggest-match-text-blank", Method: "POST", Path: "/api/v1/import/suggest-match-text", Auth: "owner",
				Body: map[string]any{"linkId": ""}},
			{Label: "err:suggest-match-text-foreign", Method: "POST", Path: "/api/v1/import/suggest-match-text", Auth: "guest",
				Body: map[string]any{"linkId": ImportLinkTxn2}},
		}
	}})

	register(Scenario{Name: "import_classify_rows", Calls: func() []Call {
		const (
			path     = "/api/v1/import/classify-rows"
			runID    = "0192b1e4-0000-7000-8000-00000000c020"
			skipRule = "0192b1e4-0000-7000-8000-00000000c021"
			payeeRul = "0192b1e4-0000-7000-8000-00000000c022"
		)
		rows := []map[string]any{
			{"key": "r1", "type": "expense", "text": "Transfer to savings", "payee": nil},
			{"key": "r2", "type": "expense", "text": "Corner shop", "payee": nil},
			{"key": "r3", "type": "income", "text": "Unmatched", "payee": nil},
		}
		options := map[string]any{"aiCategories": false, "newCategories": false, "aiPayees": false, "newPayees": false}
		return []Call{
			{Label: "create-rule-skip", Method: "POST", Path: "/api/v1/import/create-rule", Auth: "owner",
				Body: map[string]any{"id": skipRule, "action": "skip", "matchField": "external_payee", "matchType": "contains", "matchValue": "Transfer to savings"}},
			{Label: "create-rule-payee", Method: "POST", Path: "/api/v1/import/create-rule", Auth: "owner",
				Body: map[string]any{"id": payeeRul, "action": "classify", "matchField": "external_payee", "matchType": "contains", "matchValue": "Corner shop", "payeeId": PayeeShop}},
			{Label: "classify-rows", Method: "POST", Path: path, Auth: "owner",
				Body: map[string]any{"runId": runID, "options": options, "rows": rows}},
			{Label: "err:classify-rows-invalid", Method: "POST", Path: path, Auth: "owner",
				Body: map[string]any{"runId": "nope", "options": options, "rows": rows}},
			{Label: "err:classify-rows-readonly", Method: "POST", Path: path, Auth: "readonly",
				Body: map[string]any{"runId": runID, "options": options, "rows": rows}},
			{Label: "err:classify-rows-foreign-account", Method: "POST", Path: path, Auth: "guest",
				Body: map[string]any{"runId": runID, "accountId": OwnerAccount, "options": options, "rows": rows}},
		}
	}})
}

package apiparity

import "strings"

func init() {
	// The harness has no AI provider, so every valid suggest-icon answers icon
	// "" (a read: a readonly user is answered too). apply-suggested-icon writes
	// only while the category still shows the expected icon.
	register(Scenario{Name: "onboarding_suggest_icon", Calls: func() []Call {
		const (
			path  = "/api/v1/onboarding/suggest-icon"
			apply = "/api/v1/onboarding/apply-suggested-icon"
		)
		return []Call{
			{Label: "suggest-icon-category", Method: "GET", Path: path + "?kind=category&name=Mortgage&type=expense", Auth: "owner"},
			{Label: "suggest-icon-account", Method: "GET", Path: path + "?kind=account&name=Revolut&currency=EUR", Auth: "owner"},
			{Label: "suggest-icon-envelope", Method: "GET", Path: path + "?kind=envelope&name=Housing&exclude=home,house", Auth: "owner"},
			{Label: "suggest-icon-exclude", Method: "GET", Path: path + "?kind=category&name=Rent&type=expense&exclude=house,,rocket_ship", Auth: "owner"},
			{Label: "suggest-icon-readonly", Method: "GET", Path: path + "?kind=account&name=Cash", Auth: "readonly"},
			{Label: "err:suggest-icon-no-kind", Method: "GET", Path: path + "?name=Mortgage", Auth: "owner"},
			{Label: "err:suggest-icon-bad-kind", Method: "GET", Path: path + "?kind=payee&name=Mortgage", Auth: "owner"},
			{Label: "err:suggest-icon-blank-name", Method: "GET", Path: path + "?kind=category&name=%20%20", Auth: "owner"},
			{Label: "err:suggest-icon-too-many-excluded", Method: "GET", Path: path + "?kind=category&name=Rent&exclude=" + strings.Repeat("x,", 256) + "x", Auth: "owner"},
			{Label: "err:suggest-icon-bad-type", Method: "GET", Path: path + "?kind=category&name=Mortgage&type=transfer", Auth: "owner"},
			// The fixture's Food category shows icon "i".
			{Label: "apply-suggested-icon-stale", Method: "POST", Path: apply, Auth: "owner", Body: map[string]any{"categoryId": CatFood, "icon": "restaurant", "expectedIcon": "home"}},
			{Label: "apply-suggested-icon", Method: "POST", Path: apply, Auth: "owner", Body: map[string]any{"categoryId": CatFood, "icon": "restaurant", "expectedIcon": "i"}},
			{Label: "get-category-list-after-apply", Method: "GET", Path: "/api/v1/category/get-category-list", Auth: "owner"},
			{Label: "err:apply-suggested-icon-unknown-icon", Method: "POST", Path: apply, Auth: "owner", Body: map[string]any{"categoryId": CatFood, "icon": "rocket_ship", "expectedIcon": "restaurant"}},
			{Label: "err:apply-suggested-icon-blank-id", Method: "POST", Path: apply, Auth: "owner", Body: map[string]any{"categoryId": "", "icon": "home", "expectedIcon": "restaurant"}},
			{Label: "err:apply-suggested-icon-foreign", Method: "POST", Path: apply, Auth: "guest", Body: map[string]any{"categoryId": CatFood, "icon": "home", "expectedIcon": "restaurant"}},
			{Label: "err:apply-suggested-icon-readonly", Method: "POST", Path: apply, Auth: "readonly", Body: map[string]any{"categoryId": CatFood, "icon": "home", "expectedIcon": "restaurant"}},
		}
	}})

	// The owner already has an account and a budget, so save-categories creates
	// no budget and save-accounts adds to the default one. Each step answers a
	// repeat of its Idempotency-Key with 409 and no resourceId, and a fresh key
	// once the step is done with the same state, writing nothing. A body without
	// an id is a normal call, so that case runs as the guest, whose steps no
	// later call needs.
	register(Scenario{Name: "onboarding_steps", Calls: func() []Call {
		const (
			catKey       = "0f000000-0000-7000-8000-000000000001"
			accKey       = "0f000000-0000-7000-8000-000000000002"
			planKey      = "0f000000-0000-7000-8000-000000000003"
			catFreshKey  = "0f000000-0000-7000-8000-000000000004"
			accFreshKey  = "0f000000-0000-7000-8000-000000000005"
			planFreshKey = "0f000000-0000-7000-8000-000000000006"
		)
		categories := map[string]any{"categories": []map[string]any{
			{"key": "row-coffee", "name": "Coffee", "type": "expense", "icon": "local_cafe"},
			{"key": "row-food", "name": "food", "type": "expense", "icon": "restaurant"},
			{"key": "row-bonus", "name": "Bonus", "type": "income", "icon": "payments"},
		}, "order": []string{"row-coffee", CatFood, "row-bonus", CatSalary}}
		accounts := map[string]any{"accounts": []map[string]any{
			{"key": "row-cash", "name": "Cash box", "balance": "12.5", "currencyId": USD, "icon": "wallet"},
			{"key": "row-card", "name": "Card", "balance": "", "currencyId": USD, "icon": "credit_card"},
		}, "currencyIds": []string{USD}, "mainCurrencyId": USD}
		plan := map[string]any{"budgetId": Budget, "amounts": []map[string]any{
			{"categoryId": CatFood, "amount": "300"},
			{"categoryId": CatSalary, "amount": "0"},
		}}
		return []Call{
			{Label: "save-categories-no-id", Method: "POST", Path: "/api/v1/onboarding/save-categories", Auth: "guest",
				Body: map[string]any{"categories": []any{}}},
			{Label: "err:save-categories-short-name", Method: "POST", Path: "/api/v1/onboarding/save-categories", Auth: "owner",
				Body: map[string]any{"categories": []map[string]any{{"key": "k", "name": "ab", "type": "expense", "icon": "home"}}}},
			{Label: "err:save-categories-readonly", Method: "POST", Path: "/api/v1/onboarding/save-categories", Auth: "readonly", Body: categories},
			{Label: "save-categories", Method: "POST", Path: "/api/v1/onboarding/save-categories", Auth: "owner", Body: categories, IdempotencyKey: catKey},
			{Label: "err:save-categories-replay", Method: "POST", Path: "/api/v1/onboarding/save-categories", Auth: "owner", Body: categories, IdempotencyKey: catKey,
				ExpectStatus: 409, ExpectNoResourceID: true},
			{Label: "save-categories-fresh-key", Method: "POST", Path: "/api/v1/onboarding/save-categories", Auth: "owner", Body: categories, IdempotencyKey: catFreshKey},
			{Label: "get-category-list-after", Method: "GET", Path: "/api/v1/category/get-category-list", Auth: "owner"},
			{Label: "err:save-accounts-bad-balance", Method: "POST", Path: "/api/v1/onboarding/save-accounts", Auth: "owner",
				Body: map[string]any{"accounts": []map[string]any{{"key": "k", "name": "Cash box", "balance": "1,5", "currencyId": USD, "icon": "wallet"}}, "mainCurrencyId": USD}},
			{Label: "err:save-accounts-readonly", Method: "POST", Path: "/api/v1/onboarding/save-accounts", Auth: "readonly", Body: accounts},
			{Label: "save-accounts", Method: "POST", Path: "/api/v1/onboarding/save-accounts", Auth: "owner", Body: accounts, IdempotencyKey: accKey},
			{Label: "err:save-accounts-replay", Method: "POST", Path: "/api/v1/onboarding/save-accounts", Auth: "owner", Body: accounts, IdempotencyKey: accKey,
				ExpectStatus: 409, ExpectNoResourceID: true},
			{Label: "save-accounts-fresh-key", Method: "POST", Path: "/api/v1/onboarding/save-accounts", Auth: "owner", Body: accounts, IdempotencyKey: accFreshKey},
			{Label: "err:save-plan-negative", Method: "POST", Path: "/api/v1/onboarding/save-plan", Auth: "owner",
				Body: map[string]any{"amounts": []map[string]any{{"categoryId": CatFood, "amount": "-1"}}}},
			{Label: "err:save-plan-readonly", Method: "POST", Path: "/api/v1/onboarding/save-plan", Auth: "readonly", Body: plan},
			{Label: "save-plan", Method: "POST", Path: "/api/v1/onboarding/save-plan", Auth: "owner", Body: plan, IdempotencyKey: planKey},
			{Label: "err:save-plan-replay", Method: "POST", Path: "/api/v1/onboarding/save-plan", Auth: "owner", Body: plan, IdempotencyKey: planKey,
				ExpectStatus: 409, ExpectNoResourceID: true},
			{Label: "save-plan-fresh-key", Method: "POST", Path: "/api/v1/onboarding/save-plan", Auth: "owner", Body: plan, IdempotencyKey: planFreshKey},
			{Label: "get-budget-after", Method: "GET", Path: "/api/v1/budget/get-budget?id=" + Budget, Auth: "owner"},
		}
	}})

	// The import path: finish-import reuses the owner's budget and marks only the
	// import step; the categories and accounts steps then review what exists
	// (archive/restore, hide/unhide); the plan step reads the suggestions.
	register(Scenario{Name: "onboarding_import_review", Calls: func() []Call {
		const (
			importKey      = "0f000000-0000-7000-8000-000000000011"
			importFreshKey = "0f000000-0000-7000-8000-000000000012"
			curOp          = "0f000000-0000-7000-8000-000000000015"
		)
		var eurID string
		finish := map[string]any{}
		categories := map[string]any{"categories": []any{}, "archive": []string{CatFood}}
		accounts := map[string]any{"accounts": []any{}, "currencyIds": []string{USD}, "mainCurrencyId": USD, "hide": []string{OwnerAccount},
			"currencies": []any{map[string]any{"accountId": OwnerAccount, "currencyId": &eurID}},
			"balances":   []any{map[string]any{"accountId": OwnerAccount, "balance": "1000"}}}
		return []Call{
			{Label: "finish-import-blank-id", Method: "POST", Path: "/api/v1/onboarding/finish-import", Auth: "guest", Body: map[string]any{"id": ""}},
			{Label: "err:finish-import-readonly", Method: "POST", Path: "/api/v1/onboarding/finish-import", Auth: "readonly", Body: finish},
			{Label: "finish-import", Method: "POST", Path: "/api/v1/onboarding/finish-import", Auth: "owner", Body: finish, IdempotencyKey: importKey},
			{Label: "err:finish-import-replay", Method: "POST", Path: "/api/v1/onboarding/finish-import", Auth: "owner", Body: finish, IdempotencyKey: importKey,
				ExpectStatus: 409, ExpectNoResourceID: true},
			{Label: "finish-import-fresh-key", Method: "POST", Path: "/api/v1/onboarding/finish-import", Auth: "owner", Body: finish, IdempotencyKey: importFreshKey},
			{Label: "get-plan-suggestions", Method: "GET", Path: "/api/v1/onboarding/get-plan-suggestions", Auth: "owner"},
			{Label: "get-plan-suggestions-named", Method: "GET", Path: "/api/v1/onboarding/get-plan-suggestions?budgetId=" + Budget, Auth: "owner"},
			{Label: "err:get-plan-suggestions-bad-id", Method: "GET", Path: "/api/v1/onboarding/get-plan-suggestions?budgetId=nope", Auth: "owner"},
			{Label: "err:get-plan-suggestions-guest", Method: "GET", Path: "/api/v1/onboarding/get-plan-suggestions?budgetId=" + Budget, Auth: "guest"},
			{Label: "err:save-categories-archive-foreign", Method: "POST", Path: "/api/v1/onboarding/save-categories", Auth: "guest",
				Body: map[string]any{"categories": []any{}, "archive": []string{CatFood}}},
			{Label: "err:save-categories-archive-and-restore", Method: "POST", Path: "/api/v1/onboarding/save-categories", Auth: "owner",
				Body: map[string]any{"archive": []string{CatFood}, "restore": []string{CatFood}}},
			{Label: "save-categories-archive", Method: "POST", Path: "/api/v1/onboarding/save-categories", Auth: "owner", Body: categories},
			{Label: "get-category-list-after", Method: "GET", Path: "/api/v1/category/get-category-list", Auth: "owner"},
			{Label: "err:save-accounts-hide-shared", Method: "POST", Path: "/api/v1/onboarding/save-accounts", Auth: "owner",
				Body: map[string]any{"mainCurrencyId": USD, "hide": []string{SharedAccount}}},
			{Label: "create-eur-currency", Method: "POST", Path: "/api/v1/currency/create-currency", Auth: "owner",
				Body:          map[string]any{"id": curOp, "code": "EUR", "name": "Euro", "symbol": "€", "fractionDigits": 2, "rate": "2"},
				CaptureIDInto: &eurID},
			{Label: "err:save-accounts-currency-shared", Method: "POST", Path: "/api/v1/onboarding/save-accounts", Auth: "owner",
				Body: map[string]any{"mainCurrencyId": USD, "currencies": []any{map[string]any{"accountId": SharedAccount, "currencyId": USD}}}},
			{Label: "err:save-accounts-balance-format", Method: "POST", Path: "/api/v1/onboarding/save-accounts", Auth: "owner",
				Body: map[string]any{"mainCurrencyId": USD, "balances": []any{map[string]any{"accountId": OwnerAccount, "balance": "1,5"}}}},
			{Label: "save-accounts-hide", Method: "POST", Path: "/api/v1/onboarding/save-accounts", Auth: "owner", Body: accounts},
			{Label: "get-folder-list-after", Method: "GET", Path: "/api/v1/account/get-folder-list", Auth: "owner"},
			{Label: "get-account-list-after", Method: "GET", Path: "/api/v1/account/get-account-list", Auth: "owner"},
			{Label: "get-budget-after", Method: "GET", Path: "/api/v1/budget/get-budget?id=" + Budget, Auth: "owner"},
		}
	}})

	// The notifications step's entry is written only by its own endpoints. The
	// owner's pending hand-off refuses complete-onboarding without skipHandoff;
	// turn-on-reminder on the open step switches the reminder on and marks the
	// step done; on the guest's skipped step it changes nothing.
	register(Scenario{Name: "onboarding_notifications", Calls: func() []Call {
		const (
			step     = "/api/v1/onboarding/set-notifications-step"
			turnOn   = "/api/v1/onboarding/turn-on-reminder"
			complete = "/api/v1/user/complete-onboarding"
			finish   = "/api/v1/onboarding/finish-import"
		)
		return []Call{
			{Label: "set-notifications-step", Method: "POST", Path: step, Auth: "owner", Body: map[string]any{"state": "handoff"}},
			{Label: "err:set-notifications-step-bad-state", Method: "POST", Path: step, Auth: "owner", Body: map[string]any{"state": "later"}},
			{Label: "err:complete-onboarding-handoff-pending", Method: "POST", Path: complete, Auth: "owner"},
			{Label: "turn-on-reminder", Method: "POST", Path: turnOn, Auth: "owner"},
			{Label: "get-notification-settings-after", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner"},
			{Label: "set-notifications-step-skipped", Method: "POST", Path: step, Auth: "guest", Body: map[string]any{"state": "skipped"}},
			{Label: "turn-on-reminder-skipped-step", Method: "POST", Path: turnOn, Auth: "guest"},
			{Label: "err:turn-on-reminder-readonly", Method: "POST", Path: turnOn, Auth: "readonly"},
			// The owner's own account joins the budget; the shared one and an
			// unknown id are ignored.
			{Label: "finish-import-account-ids", Method: "POST", Path: finish, Auth: "owner",
				Body: map[string]any{"accountIds": []string{OwnerAccount, SharedAccount, "0f000000-0000-7000-8000-0000000000ff"}}},
			{Label: "err:finish-import-bad-account-id", Method: "POST", Path: finish, Auth: "owner", Body: map[string]any{"accountIds": []string{"nope"}}},
		}
	}})

	register(Scenario{Name: "onboarding_skip_handoff", Calls: func() []Call {
		return []Call{
			{Label: "set-notifications-step-handoff", Method: "POST", Path: "/api/v1/onboarding/set-notifications-step", Auth: "owner", Body: map[string]any{"state": "handoff"}},
			{Label: "complete-onboarding-skip-handoff", Method: "POST", Path: "/api/v1/user/complete-onboarding", Auth: "owner", Body: map[string]any{"skipHandoff": true}},
		}
	}})
}

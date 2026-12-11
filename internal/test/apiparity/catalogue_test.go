package apiparity

import "testing"

// The catalogue is populated by init() registration; a refactor that drops a
// scenario file would otherwise fail only as a silently-smaller test run.
// The floor tracks the registered scenario count — raise it as scenarios are
// added, never lower it.
func TestCatalogueSize(t *testing.T) {
	const min = 108 // 56 -> 65 on 2026-09-09: the 9 import rule scenarios (rules stage) were added
	// 65 -> 66 on 2026-09-09: a bad-scope-literal scenario for preview-rule was added
	// 66 -> 67 on 2026-09-23: +budget_comments scenario
	// 67 -> 68 on 2026-09-24: +budget_savings scenario
	// 68 -> 69 on 2026-10-11: +account_transaction_list scenario
	// 69 -> 70 on 2026-10-22: +report scenario
	// 70 -> 74 on 2026-11-07: +debt_crud, debt_validation, debt_guest_access, debt_readonly scenarios
	// 74 -> 95 on 2026-11-08: caught up with the scenarios registered since, +debt_forecast
	// 95 -> 97 on 2026-11-11: merged main's onboarding_steps and onboarding_import_review
	// 97 -> 98 on 2026-11-11: +onboarding_suggest_icon
	// 98 -> 100 on 2026-11-12: +debt_rules, debt_rule_options (debt_guest_access and
	// debt_classification_guard renamed to debt_budget_access and debt_classification_cleanup)
	// 100 on 2026-11-13: debt_rules and debt_rule_options replaced by debt_elements and debt_paid_off
	// 101 -> 103 on 2026-12-09: +import_bridge_list, import_bridge_connect_sync
	// 103 -> 105 on 2026-12-09: +import_bridge_pending, import_pending_no_providers
	// 105 -> 106 on 2026-12-09: +import_bridge_pending_switch
	// 106 -> 108 on 2026-12-10: +onboarding_notifications, onboarding_skip_handoff
	if n := len(Catalogue()); n < min {
		t.Fatalf("catalogue has %d scenarios, want >= %d — a scenario file was dropped", n, min)
	}
	seen := map[string]bool{}
	for _, sc := range Catalogue() {
		if sc.Name == "" {
			t.Error("scenario with empty name")
		}
		if seen[sc.Name] {
			t.Errorf("duplicate scenario name %q", sc.Name)
		}
		seen[sc.Name] = true
	}
}

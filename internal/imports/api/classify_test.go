package api_test

import (
	"testing"

	"github.com/econumo/econumo/internal/test/fixture"
)

const classifyRun = "0e000000-0000-0000-0000-000000000001"

func TestClassifyRows_Handler(t *testing.T) {
	h := newHarness(t)
	ruleID := h.f.ImportRule(fixture.ImportRule{UserID: userA, Action: "skip", MatchValue: "Transfer to savings"})
	rows := []map[string]any{
		{"key": "r1", "type": "expense", "text": "Transfer to savings", "payee": nil},
		{"key": "r2", "type": "expense", "text": "Corner shop", "payee": nil},
	}

	status, env := call(t, h, "POST", "/api/v1/import/classify-rows", map[string]any{"runId": classifyRun, "options": map[string]any{}, "rows": rows})
	if status != 200 {
		t.Fatalf("%d %v", status, env)
	}
	data := env["data"].(map[string]any)
	if data["aiSkipped"] != "off" || data["aiCapped"] != float64(0) || data["canCreate"] != true {
		t.Fatalf("data = %v", data)
	}
	got := data["rows"].([]any)
	skipped := got[0].(map[string]any)
	if skipped["key"] != "r1" || skipped["skip"] != true || skipped["skipRuleId"] != ruleID {
		t.Fatalf("skipped row = %v", skipped)
	}
	plain := got[1].(map[string]any)
	if plain["skip"] != false || plain["skipRuleId"] != nil || plain["category"] != nil || plain["labels"] == nil {
		t.Fatalf("plain row = %v", plain)
	}

	status, env = call(t, h, "POST", "/api/v1/import/classify-rows", map[string]any{"runId": "nope", "options": map[string]any{}, "rows": rows})
	if status != 400 || env["errors"].(map[string]any)["runId"] == nil {
		t.Fatalf("invalid: %d %v", status, env)
	}

	status, env = call(t, h, "POST", "/api/v1/import/classify-rows", map[string]any{"runId": classifyRun, "accountId": "0a000000-0000-0000-0000-0000000000ff", "options": map[string]any{}, "rows": rows})
	// the public API answers not-found as a handled 400, never a real 404
	if status != 400 || env["message"] != "Account not found" || env["code"] != float64(0) {
		t.Fatalf("unknown account: %d %v", status, env)
	}
}

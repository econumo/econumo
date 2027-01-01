package model

import (
	"encoding/json"
	"testing"
)

// ToolAccountResult repeats AccountResult's fields by hand: one added there must
// reach the MCP answers too, or be left out here on purpose.
func TestToolAccountResult_OnlyLacksTheSortKey(t *testing.T) {
	keys := func(v any) map[string]json.RawMessage {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]json.RawMessage
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	folder, limit := "folder-1", "100"
	account := AccountResult{
		Id: "account-1", Owner: UserResult{Id: "user-1", Name: "Ann"}, FolderId: &folder, Name: "Cash",
		Position: 3, SortKey: "a1", Currency: CurrencyResult{Id: "currency-1", Code: "USD"}, Balance: "12.5",
		Type: 1, Kind: "checking", NegativeLimit: &limit, Icon: "wallet",
		SharedAccess:         []SharedAccess{{Role: "admin", IsAccepted: 1}},
		TransactionsRevision: 7, TransactionsCount: 9,
	}
	want, got := keys(account), keys(NewToolAccountResults([]AccountResult{account})[0])
	delete(want, "sortKey")
	for k, v := range want {
		if string(got[k]) != string(v) {
			t.Errorf("%s = %s, want %s", k, got[k], v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s is not a field of AccountResult without its sortKey", k)
		}
	}
}

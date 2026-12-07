package api_test

import (
	"encoding/json"
	"net/http"
	"regexp"
	"testing"
)

// apiDatetime matches the API datetime format "2006-01-02 15:04:05" (space
// separator, no timezone).
var apiDatetime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$`)

const (
	payeeID1 = "aaaaaaaa-0000-0000-0000-000000000001"
	payeeID2 = "aaaaaaaa-0000-0000-0000-000000000002"
	payeeID3 = "aaaaaaaa-0000-0000-0000-000000000003"
)

func createReq(id, name string) map[string]any {
	return map[string]any{"id": id, "name": name}
}

// createPayee calls the create-payee endpoint and returns the minted entity id
// from the response, which is NOT the ignored body id opID.
func createPayee(t *testing.T, h *harness, token, opID, name string) string {
	t.Helper()
	_, env := h.do(t, http.MethodPost, "/api/v1/payee/create-payee", token, createReq(opID, name))
	res := mustUnmarshal[itemWrapper](t, env.Data)
	if res.Item.ID == "" {
		t.Fatalf("create returned no id; body: %s", env.raw)
	}
	return res.Item.ID
}

type itemWrapper struct {
	Item payeeItem `json:"item"`
}
type itemsWrapper struct {
	Items []payeeItem `json:"items"`
}

func TestCreatePayee_Success(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/create-payee", token, createReq(payeeID1, "Amazon"))
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", status, env.raw)
	}
	if !env.Success {
		t.Fatalf("success=false; body: %s", env.raw)
	}

	var probe map[string]json.RawMessage
	if err := json.Unmarshal(env.Data, &probe); err != nil {
		t.Fatalf("decode data: %v; body: %s", err, env.raw)
	}
	if _, ok := probe["item"]; !ok {
		t.Fatalf("data must have an item key; body: %s", env.raw)
	}

	res := mustUnmarshal[itemWrapper](t, env.Data)
	it := res.Item
	if it.ID == "" {
		t.Fatalf("item.id is empty; body: %s", env.raw)
	}
	if it.ID == payeeID1 {
		t.Fatalf("item.id = %q, must be a freshly minted id (not the request id %q)", it.ID, payeeID1)
	}
	if it.OwnerUserID != seedUserID {
		t.Fatalf("item.ownerUserId = %q, want %q", it.OwnerUserID, seedUserID)
	}
	if it.Name != "Amazon" {
		t.Fatalf("item.name = %q, want Amazon", it.Name)
	}
	if it.Position != 0 {
		t.Fatalf("first payee position = %d, want 0", it.Position)
	}
	if it.IsArchived != 0 {
		t.Fatalf("item.isArchived = %d, want 0", it.IsArchived)
	}
	if !apiDatetime.MatchString(it.CreatedAt) {
		t.Fatalf("item.createdAt = %q, want 2006-01-02 15:04:05", it.CreatedAt)
	}
	if !apiDatetime.MatchString(it.UpdatedAt) {
		t.Fatalf("item.updatedAt = %q, want 2006-01-02 15:04:05", it.UpdatedAt)
	}

	// The payee result must NOT carry a type or icon field.
	itemObj := mustObject(t, probe["item"])
	if _, ok := itemObj["type"]; ok {
		t.Fatalf("payee item must not have a type field; body: %s", env.raw)
	}
	if _, ok := itemObj["icon"]; ok {
		t.Fatalf("payee item must not have an icon field; body: %s", env.raw)
	}
	// isArchived must serialize as a JSON number, not a bool.
	if string(itemObj["isArchived"]) != "0" {
		t.Fatalf("isArchived raw = %s, want numeric 0", itemObj["isArchived"])
	}
}

func mustObject(t *testing.T, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode object: %v", err)
	}
	return m
}

func TestCreatePayee_PositionIncrements(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	h.do(t, http.MethodPost, "/api/v1/payee/create-payee", token, createReq(payeeID1, "One"))
	_, env := h.do(t, http.MethodPost, "/api/v1/payee/create-payee", token, createReq(payeeID2, "Two"))

	res := mustUnmarshal[itemWrapper](t, env.Data)
	if res.Item.Position != 1 {
		t.Fatalf("second payee position = %d, want 1", res.Item.Position)
	}
}

func TestCreatePayee_ShortName_400(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/create-payee", token, createReq(payeeID1, "ab"))
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body: %s", status, env.raw)
	}
	msgs, ok := env.errorsMap()["name"]
	if !ok || len(msgs) == 0 {
		t.Fatalf("expected a name field error; body: %s", env.raw)
	}
	if msgs[0] != "Payee name must be 3-64 characters" {
		t.Fatalf("name error = %q, want exact 'Payee name must be 3-64 characters'", msgs[0])
	}
}

func TestCreatePayee_DuplicateName_400(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	if st, env := h.do(t, http.MethodPost, "/api/v1/payee/create-payee", token, createReq(payeeID1, "Dup")); st != http.StatusOK {
		t.Fatalf("first create status = %d; body: %s", st, env.raw)
	}
	status, env := h.do(t, http.MethodPost, "/api/v1/payee/create-payee", token, createReq(payeeID2, "Dup"))
	if status != http.StatusBadRequest {
		t.Fatalf("duplicate-name create status = %d, want 400; body: %s", status, env.raw)
	}
}

func TestCreatePayee_NoToken_401(t *testing.T) {
	h := newHarness(t)

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/create-payee", "", createReq(payeeID1, "Amazon"))
	if status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body: %s", status, env.raw)
	}
	if env.Success {
		t.Fatalf("expected success=false; body: %s", env.raw)
	}
}

func TestCreatePayee_BodyIdIgnored(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)
	created := func(env envelope) string {
		return mustUnmarshal[struct {
			Item struct {
				Id string `json:"id"`
			} `json:"item"`
		}](t, env.Data).Item.Id
	}
	st, first := h.do(t, http.MethodPost, "/api/v1/payee/create-payee", token, createReq(payeeID1, "First"))
	if st != http.StatusOK {
		t.Fatalf("first create = %d; body: %s", st, first.raw)
	}
	st, second := h.do(t, http.MethodPost, "/api/v1/payee/create-payee", token, createReq(payeeID1, "Other"))
	if st != http.StatusOK {
		t.Fatalf("second create with the same body id = %d, want 200; body: %s", st, second.raw)
	}
	a, b := created(first), created(second)
	if a == b || a == payeeID1 || b == payeeID1 {
		t.Fatalf("ids = %s, %s; want two fresh ids, neither the body id %s", a, b, payeeID1)
	}
}

func TestUpdatePayee_ChangesName(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	id := createPayee(t, h, token, payeeID1, "Old")

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/update-payee", token, map[string]any{
		"id": id, "name": "New",
	})
	if status != http.StatusOK {
		t.Fatalf("update status = %d, want 200; body: %s", status, env.raw)
	}
	if string(env.Data) != "{}" {
		t.Fatalf("update data = %s, want empty object {}", env.Data)
	}

	_, listEnv := h.do(t, http.MethodGet, "/api/v1/payee/get-payee-list", token, nil)
	list := mustUnmarshal[itemsWrapper](t, listEnv.Data)
	var found *payeeItem
	for i := range list.Items {
		if list.Items[i].ID == id {
			found = &list.Items[i]
		}
	}
	if found == nil || found.Name != "New" {
		t.Fatalf("persisted list = %+v, want item %s named New", list.Items, id)
	}
}

func TestUpdatePayee_DuplicateName_400(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	h.seedPayee(t, payeeID1, seedUserID, "A", 0, false)
	h.seedPayee(t, payeeID2, seedUserID, "B", 1, false)

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/update-payee", token, map[string]any{
		"id": payeeID2, "name": "A",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (duplicate name); body: %s", status, env.raw)
	}
}

func TestUpdatePayee_SameName_Allowed(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	h.seedPayee(t, payeeID1, seedUserID, "Keep", 0, false)

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/update-payee", token, map[string]any{
		"id": payeeID1, "name": "Keep",
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", status, env.raw)
	}
}

func TestArchivePayee_ThenListShowsArchived(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	id := createPayee(t, h, token, payeeID1, "Shop")

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/archive-payee", token, map[string]any{"id": id})
	if status != http.StatusOK {
		t.Fatalf("archive status = %d, want 200; body: %s", status, env.raw)
	}
	if string(env.Data) != "{}" {
		t.Fatalf("archive data = %s, want empty object {}", env.Data)
	}

	_, listEnv := h.do(t, http.MethodGet, "/api/v1/payee/get-payee-list", token, nil)
	list := mustUnmarshal[itemsWrapper](t, listEnv.Data)
	if len(list.Items) != 1 || list.Items[0].ID != id || list.Items[0].IsArchived != 1 {
		t.Fatalf("list = %+v, want one item %s with isArchived=1", list.Items, id)
	}

	_, unEnv := h.do(t, http.MethodPost, "/api/v1/payee/unarchive-payee", token, map[string]any{"id": id})
	if string(unEnv.Data) != "{}" {
		t.Fatalf("unarchive data = %s, want empty object {}", unEnv.Data)
	}

	_, listEnv2 := h.do(t, http.MethodGet, "/api/v1/payee/get-payee-list", token, nil)
	list2 := mustUnmarshal[itemsWrapper](t, listEnv2.Data)
	if len(list2.Items) != 1 || list2.Items[0].ID != id || list2.Items[0].IsArchived != 0 {
		t.Fatalf("list after unarchive = %+v, want one item %s with isArchived=0", list2.Items, id)
	}
}

func TestGetPayeeList_OrderedByPosition(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	h.seedPayee(t, payeeID1, seedUserID, "C", 2, false)
	h.seedPayee(t, payeeID2, seedUserID, "A", 0, false)
	h.seedPayee(t, payeeID3, seedUserID, "B", 1, true) // archived, still listed

	status, env := h.do(t, http.MethodGet, "/api/v1/payee/get-payee-list", token, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", status, env.raw)
	}
	res := mustUnmarshal[itemsWrapper](t, env.Data)
	if len(res.Items) != 3 {
		t.Fatalf("returned %d items, want 3", len(res.Items))
	}
	if res.Items[0].ID != payeeID2 || res.Items[1].ID != payeeID3 || res.Items[2].ID != payeeID1 {
		t.Fatalf("order = [%s,%s,%s], want [%s,%s,%s] (by position)",
			res.Items[0].ID, res.Items[1].ID, res.Items[2].ID, payeeID2, payeeID3, payeeID1)
	}
	if res.Items[1].IsArchived != 1 {
		t.Fatalf("archived payee isArchived = %d, want 1", res.Items[1].IsArchived)
	}
}

func TestDeletePayee_RemovesIt(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	id := createPayee(t, h, token, payeeID1, "Shop")

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/delete-payee", token, map[string]any{"id": id})
	if status != http.StatusOK {
		t.Fatalf("delete status = %d, want 200; body: %s", status, env.raw)
	}
	probe := mustObject(t, env.Data)
	if len(probe) != 0 {
		t.Fatalf("delete data = %s, want empty object", env.Data)
	}

	_, listEnv := h.do(t, http.MethodGet, "/api/v1/payee/get-payee-list", token, nil)
	list := mustUnmarshal[itemsWrapper](t, listEnv.Data)
	if len(list.Items) != 0 {
		t.Fatalf("list after delete = %+v, want empty", list.Items)
	}
}

// A payee owned by another user must be indistinguishable from a nonexistent
// one: both return 400 "Payee not found", so the response can't probe which ids
// exist.
func TestUpdatePayee_NotOwned_MaskedAsNotFound(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	h.seedPayee(t, payeeID1, otherUserID, "Theirs", 0, false)

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/update-payee", token, map[string]any{
		"id": payeeID1, "name": "Hijacked",
	})
	if status != http.StatusBadRequest || env.Message != "Payee not found" {
		t.Fatalf("status = %d, message = %q; want 400 / \"Payee not found\"; body: %s", status, env.Message, env.raw)
	}
}

func TestDeletePayee_NotOwned_MaskedAsNotFound(t *testing.T) {
	h := newHarness(t)
	token := h.issueToken(t)

	h.seedPayee(t, payeeID1, otherUserID, "Theirs", 0, false)

	status, env := h.do(t, http.MethodPost, "/api/v1/payee/delete-payee", token, map[string]any{"id": payeeID1})
	if status != http.StatusBadRequest || env.Message != "Payee not found" {
		t.Fatalf("status = %d, message = %q; want 400 / \"Payee not found\"; body: %s", status, env.Message, env.raw)
	}
}

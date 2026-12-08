package api_test

import (
	"context"
	"database/sql"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"

	appaccount "github.com/econumo/econumo/internal/account"
	"github.com/econumo/econumo/internal/infra/clock"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	msgKindInvalid     = "Choose an account type from the list."
	msgLimitNotAllowed = "This account type has no overdraft or credit limit."
	msgLimitInvalid    = "Enter a number of zero or more, like 2000."
)

func (h *harness) createKindAccount(t *testing.T, opID string, extra map[string]any) accountItem {
	t.Helper()
	body := createAccountReq(opID, "Card", "0")
	for k, v := range extra {
		body[k] = v
	}
	status, env := h.do(t, http.MethodPost, "/api/v1/account/create-account", h.token(t), body)
	if status != http.StatusOK {
		t.Fatalf("create-account = %d, want 200; body: %s", status, env.raw)
	}
	return mustUnmarshal[accountItemWrapper](t, env.Data).Item
}

func updateKindReq(id string, extra map[string]any) map[string]any {
	body := map[string]any{
		"id": id, "name": "Card", "balance": "0", "icon": "wallet",
		"updatedAt": "2024-01-01 12:00:00",
	}
	for k, v := range extra {
		body[k] = v
	}
	return body
}

func (h *harness) updateKind(t *testing.T, id string, extra map[string]any) accountItem {
	t.Helper()
	status, env := h.do(t, http.MethodPost, "/api/v1/account/update-account", h.token(t), updateKindReq(id, extra))
	if status != http.StatusOK {
		t.Fatalf("update-account = %d, want 200; body: %s", status, env.raw)
	}
	return mustUnmarshal[accountItemWrapper](t, env.Data).Item
}

func requireKind(t *testing.T, it accountItem, kind string, limit *string) {
	t.Helper()
	if it.Kind == nil || *it.Kind != kind {
		t.Fatalf("kind = %v, want %q", it.Kind, kind)
	}
	if !reflect.DeepEqual(it.NegativeLimit, limit) {
		got, want := "null", "null"
		if it.NegativeLimit != nil {
			got = *it.NegativeLimit
		}
		if limit != nil {
			want = *limit
		}
		t.Fatalf("negativeLimit = %s, want %s", got, want)
	}
	if it.Type != 0 {
		t.Fatalf("type = %d, want 0", it.Type)
	}
}

func (h *harness) dbKind(t *testing.T, id string) (string, *string) {
	t.Helper()
	var kind string
	var limit sql.NullString
	if err := h.db.QueryRow(`SELECT kind, negative_limit FROM accounts WHERE id = ?`, id).Scan(&kind, &limit); err != nil {
		t.Fatalf("read kind: %v", err)
	}
	if !limit.Valid {
		return kind, nil
	}
	v := vo.NewDecimal(limit.String).String()
	return kind, &v
}

func requireFieldMessage(t *testing.T, status int, env envelope, key, msg string) {
	t.Helper()
	if status != http.StatusBadRequest || env.Code != 400 || env.Success {
		t.Fatalf("status = %d code = %d, want 400/400; body: %s", status, env.Code, env.raw)
	}
	got := env.errorsMap()[key]
	if len(got) != 1 || got[0] != msg {
		t.Fatalf("errors.%s = %v, want [%q]; body: %s", key, got, msg, env.raw)
	}
}

func ptr(s string) *string { return &s }

func TestCreateAccount_WithoutKind_IsNone(t *testing.T) {
	h := newHarness(t)
	it := h.createKindAccount(t, acctID1, nil)
	requireKind(t, it, "none", nil)
}

func TestCreateAccount_CreditCardWithLimit(t *testing.T) {
	h := newHarness(t)
	it := h.createKindAccount(t, acctID1, map[string]any{"kind": "credit_card", "negativeLimit": "2000"})
	requireKind(t, it, "credit_card", ptr("2000"))
	kind, limit := h.dbKind(t, it.ID)
	if kind != "credit_card" || limit == nil || *limit != "2000" {
		t.Fatalf("stored = %s/%v, want credit_card/2000", kind, limit)
	}

	_, env := h.do(t, http.MethodGet, "/api/v1/account/get-account-list", h.token(t), nil)
	list := mustUnmarshal[accountItemsWrapper](t, env.Data)
	requireKind(t, list.Items[0], "credit_card", ptr("2000"))
}

func TestCreateAccount_NumericLimitAndZero(t *testing.T) {
	h := newHarness(t)
	it := h.createKindAccount(t, acctID1, map[string]any{"kind": "checking", "negativeLimit": 12.5})
	requireKind(t, it, "checking", ptr("12.5"))
	it2 := h.createKindAccount(t, acctID2, map[string]any{"kind": "checking", "negativeLimit": "0"})
	requireKind(t, it2, "checking", ptr("0"))
}

func TestCreateAccount_KindErrors(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]any
		key   string
		msg   string
	}{
		{"unknown kind", map[string]any{"kind": "tfsa"}, "kind", msgKindInvalid},
		{"null kind", map[string]any{"kind": nil}, "kind", msgKindInvalid},
		{"savings with limit", map[string]any{"kind": "savings", "negativeLimit": "10"}, "negativeLimit", msgLimitNotAllowed},
		{"limit wrong type", map[string]any{"kind": "checking", "negativeLimit": true}, "negativeLimit", msgLimitInvalid},
		{"negative limit", map[string]any{"kind": "checking", "negativeLimit": "-5"}, "negativeLimit", msgLimitInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			body := createAccountReq(acctID1, "Card", "0")
			for k, v := range c.extra {
				body[k] = v
			}
			status, env := h.do(t, http.MethodPost, "/api/v1/account/create-account", h.token(t), body)
			requireFieldMessage(t, status, env, c.key, c.msg)
		})
	}
}

func TestUpdateAccount_OldClientKeepsKindAndLimit(t *testing.T) {
	h := newHarness(t)
	it := h.createKindAccount(t, acctID1, map[string]any{"kind": "credit_card", "negativeLimit": "2000"})
	up := h.updateKind(t, it.ID, map[string]any{"name": "Renamed"})
	requireKind(t, up, "credit_card", ptr("2000"))
	if up.Name != "Renamed" {
		t.Fatalf("name = %q, want Renamed", up.Name)
	}
}

func TestUpdateAccount_NullClearsLimit(t *testing.T) {
	h := newHarness(t)
	it := h.createKindAccount(t, acctID1, map[string]any{"kind": "credit_card", "negativeLimit": "2000"})
	up := h.updateKind(t, it.ID, map[string]any{"negativeLimit": nil})
	requireKind(t, up, "credit_card", nil)
	if _, limit := h.dbKind(t, it.ID); limit != nil {
		t.Fatalf("stored limit = %s, want NULL", *limit)
	}
}

func TestUpdateAccount_SwitchToSavingsDropsLimit(t *testing.T) {
	h := newHarness(t)
	it := h.createKindAccount(t, acctID1, map[string]any{"kind": "checking", "negativeLimit": "300"})
	up := h.updateKind(t, it.ID, map[string]any{"kind": "savings"})
	requireKind(t, up, "savings", nil)
	if kind, limit := h.dbKind(t, it.ID); kind != "savings" || limit != nil {
		t.Fatalf("stored = %s/%v, want savings/NULL", kind, limit)
	}
}

func TestUpdateAccount_KindErrors(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]any
		key   string
		msg   string
	}{
		{"null kind", map[string]any{"kind": nil}, "kind", msgKindInvalid},
		{"savings with limit", map[string]any{"kind": "savings", "negativeLimit": "10"}, "negativeLimit", msgLimitNotAllowed},
		{"limit wrong type", map[string]any{"negativeLimit": true}, "negativeLimit", msgLimitInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			it := h.createKindAccount(t, acctID1, map[string]any{"kind": "checking", "negativeLimit": "300"})
			status, env := h.do(t, http.MethodPost, "/api/v1/account/update-account", h.token(t), updateKindReq(it.ID, c.extra))
			requireFieldMessage(t, status, env, c.key, c.msg)
			if kind, limit := h.dbKind(t, it.ID); kind != "checking" || limit == nil || *limit != "300" {
				t.Fatalf("stored = %s/%v, want checking/300 untouched", kind, limit)
			}
		})
	}
}

func TestUpdateAccount_UserRoleMemberCannotSetKind(t *testing.T) {
	h := newHarness(t)
	h.seedAccount(t, victimAccountID, otherUserID, "Theirs")
	h.seedGrant(t, victimAccountID, seedUserID, 1)
	status, env := h.do(t, http.MethodPost, "/api/v1/account/update-account", h.token(t),
		updateKindReq(victimAccountID, map[string]any{"name": "Theirs", "kind": "credit_card", "negativeLimit": "100"}))
	assertDenied(t, status, env)
	if kind, limit := h.dbKind(t, victimAccountID); kind != "none" || limit != nil {
		t.Fatalf("stored = %s/%v, want none/NULL", kind, limit)
	}
}

func TestGetAccountList_PendingInviteeSeesNoLimitUntilAccepted(t *testing.T) {
	h := newHarness(t)
	it := h.createKindAccount(t, acctID1, map[string]any{"kind": "credit_card", "negativeLimit": "2000"})
	h.f.AccountAccessPending(it.ID, otherUserID, 1)
	granteeTok := h.tokenFor(t, otherUserID, "other@example.test")

	_, env := h.do(t, http.MethodGet, "/api/v1/account/get-account-list", granteeTok, nil)
	list := mustUnmarshal[accountItemsWrapper](t, env.Data)
	if len(list.Items) != 1 {
		t.Fatalf("items = %d, want 1; body: %s", len(list.Items), env.raw)
	}
	requireKind(t, list.Items[0], "credit_card", nil)

	if _, err := h.db.Exec(`UPDATE accounts_access SET is_accepted = 1 WHERE account_id = ? AND user_id = ?`, it.ID, otherUserID); err != nil {
		t.Fatalf("accept grant: %v", err)
	}
	const granteeFolderID = "ffffffff-0000-0000-0000-00000000f02e"
	h.f.Folder(fixture.Folder{ID: granteeFolderID, UserID: otherUserID, Name: "Mine", Position: 0})
	h.f.AccountInFolder(granteeFolderID, it.ID)
	h.f.AccountOption(it.ID, otherUserID, 0)

	_, env2 := h.do(t, http.MethodGet, "/api/v1/account/get-account-list", granteeTok, nil)
	list2 := mustUnmarshal[accountItemsWrapper](t, env2.Data)
	requireKind(t, list2.Items[0], "credit_card", ptr("2000"))
}

func TestUpdateAccount_KindOnlyLeavesRevision(t *testing.T) {
	h := newHarness(t)
	id, _ := h.createAccount(t, acctID1, "Cash", "100")
	before := h.dbRevision(t, id)

	up := h.updateKind(t, id, map[string]any{"name": "Cash", "balance": "100", "kind": "checking", "negativeLimit": "50"})
	requireKind(t, up, "checking", ptr("50"))
	requireRevision(t, "kind-only update", up.TransactionsRevision, before)
	if got := h.dbRevision(t, id); got != before {
		t.Fatalf("revision = %d, want %d", got, before)
	}
}

func TestUpdateAccount_KindAndBalanceBumpsOnce(t *testing.T) {
	h := newHarness(t)
	id, _ := h.createAccount(t, acctID1, "Cash", "100")
	before := h.dbRevision(t, id)

	up := h.updateKind(t, id, map[string]any{"name": "Cash", "balance": "250", "kind": "credit_card", "negativeLimit": "1000"})
	requireKind(t, up, "credit_card", ptr("1000"))
	requireRevision(t, "kind + balance update", up.TransactionsRevision, before+1)
	if got := h.dbRevision(t, id); got != before+1 {
		t.Fatalf("revision = %d, want %d", got, before+1)
	}
}

// lateKindRepo simulates another save that commits limit 1000 after the update
// read the account with limit 500 but before it saved.
type lateKindRepo struct {
	appaccount.Repository
	armed atomic.Bool
}

func (r *lateKindRepo) Save(ctx context.Context, a *model.Account) error {
	if r.armed.CompareAndSwap(true, false) {
		other := *a
		limit := vo.NewDecimal("1000")
		other.NegativeLimit = &limit
		if err := r.Repository.SaveKind(ctx, &other); err != nil {
			return err
		}
	}
	return r.Repository.Save(ctx, a)
}

func TestUpdateAccount_ResponseReadsCommittedKind(t *testing.T) {
	var late *lateKindRepo
	h := newHarnessWithRepo(t, clock.New(), func(r appaccount.Repository) appaccount.Repository {
		late = &lateKindRepo{Repository: r}
		return late
	})
	it := h.createKindAccount(t, acctID1, map[string]any{"kind": "credit_card", "negativeLimit": "500"})

	late.armed.Store(true)
	up := h.updateKind(t, it.ID, map[string]any{"name": "Renamed"})
	requireKind(t, up, "credit_card", ptr("1000"))
	if _, limit := h.dbKind(t, it.ID); limit == nil || *limit != "1000" {
		t.Fatalf("stored limit = %v, want 1000", limit)
	}
}

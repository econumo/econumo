package imports_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

type snapshotMarker struct{}

// fakeReadable answers the readable accounts per user and records whether it
// was asked from inside the snapshot spy's callback.
type fakeReadable struct {
	ids        map[string][]string
	calls      int
	inSnapshot bool
}

func (f *fakeReadable) AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error) {
	f.calls++
	f.inSnapshot = ctx.Value(snapshotMarker{}) != nil
	var out []vo.Id
	for _, id := range f.ids[userID.String()] {
		out = append(out, vo.MustParseId(id))
	}
	return out, nil
}

type snapshotSpy struct {
	h     *harness
	calls int
}

func (s *snapshotSpy) WithReadSnapshot(ctx context.Context, fn func(ctx context.Context) error) error {
	s.calls++
	return s.h.db.TX.WithReadSnapshot(context.WithValue(ctx, snapshotMarker{}, true), fn)
}

func readHarness(t *testing.T, readable map[string][]string) (*harness, *fakeReadable, string) {
	t.Helper()
	h := setup(t)
	h.f.ImportSource(fixture.ImportSource{ID: bankSource, UserID: userA, Provider: bridgeProvider, Name: "Stored name", CredentialCiphertext: "v1:iv:ct"})
	h.svc.EnableProvider(bridgeProvider, "Example", simplefin.Parser{})
	link := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	r := &fakeReadable{ids: readable}
	h.svc.SetReadableAccounts(r)
	return h, r, link
}

func pendingList(t *testing.T, h *harness, user string) *model.GetImportPendingTransactionListResult {
	t.Helper()
	res, err := h.svc.GetPendingTransactionList(context.Background(), vo.MustParseId(user))
	if err != nil {
		t.Fatalf("GetPendingTransactionList: %v", err)
	}
	return res
}

func externalIDs(t *testing.T, h *harness, items []model.ImportPendingTransactionResult) []string {
	t.Helper()
	var out []string
	for _, it := range items {
		var ext string
		if err := h.db.Raw.QueryRow(h.db.Rebind(`SELECT external_id FROM import_pending_transactions WHERE id = ?`), it.Id).Scan(&ext); err != nil {
			t.Fatal(err)
		}
		out = append(out, ext)
	}
	return out
}

func seedHold(h *harness, link, externalID, amount string, at *time.Time) string {
	return h.f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: link, ExternalID: externalID, Amount: amount, Payee: "Payee " + externalID, Description: "memo " + externalID, TransactedAt: at})
}

func TestPendingRead_ListsActiveBridgeRows(t *testing.T) {
	h, _, link := readHarness(t, map[string][]string{userA: {acct1}})
	checked := now
	h.f.ImportAccountLinkPendingState(link, 1, &checked)
	at10 := time.Date(2026, 8, 20, 10, 0, 0, 0, time.UTC)
	at11 := time.Date(2026, 8, 20, 11, 0, 0, 0, time.UTC)
	seedHold(h, link, "b", "-1.00", &at10)
	seedHold(h, link, "a", "-4.50", &at11)
	seedHold(h, link, "u", "-2.00", nil)

	items := pendingList(t, h, userA).Items
	got := externalIDs(t, h, items)
	if len(got) != 3 || got[0] != "u" || got[1] != "a" || got[2] != "b" {
		t.Fatalf("order = %v, want [u a b]", got)
	}
	u, a := items[0], items[1]
	for _, it := range items {
		if it.SourceName != "Example" || it.SourceId != bankSource || it.AccountId != acct1 || it.Currency != "USD" {
			t.Fatalf("item = %+v", it)
		}
		if it.CheckedAt != "2026-08-20 12:00:00" {
			t.Fatalf("checkedAt = %q", it.CheckedAt)
		}
	}
	if a.Amount != "-4.50" || a.Date != "2026-08-20 11:00:00" || a.Payee != "Payee a" || a.Description != "memo a" {
		t.Fatalf("a = %+v", a)
	}
	if u.Date != "" {
		t.Fatalf("undated date = %q", u.Date)
	}
}

func TestPendingRead_HidesDisabledBridgeAndSimpleFIN(t *testing.T) {
	h, _, _ := readHarness(t, map[string][]string{userA: {acct1}})
	gone := h.f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:gone", Name: "Gone", CredentialCiphertext: "v1:iv:ct"})
	sf := h.f.ImportSource(fixture.ImportSource{UserID: userA, Provider: model.ImportProviderSimpleFIN, Name: "Bank", CredentialCiphertext: "v1:iv:ct"})
	for _, src := range []string{gone, sf} {
		l := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: src, ExternalAccountID: "ACT-1", AccountID: acct1})
		seedHold(h, l, "H-"+src, "-1.00", nil)
	}
	if items := pendingList(t, h, userA).Items; len(items) != 0 {
		t.Fatalf("items = %+v, want none", items)
	}
}

func TestPendingRead_HidesInactiveMappings(t *testing.T) {
	t.Run("ignored", func(t *testing.T) {
		h, _, _ := readHarness(t, map[string][]string{userA: {acct1}})
		l := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-2", AccountID: acct1, Mode: model.ImportAccountLinkModeIgnore})
		seedHold(h, l, "H-1", "-1.00", nil)
		if items := pendingList(t, h, userA).Items; len(items) != 0 {
			t.Fatalf("items = %+v, want none", items)
		}
	})
	t.Run("deleted account", func(t *testing.T) {
		h, _, link := readHarness(t, map[string][]string{userA: {acct1}})
		seedHold(h, link, "H-1", "-1.00", nil)
		h.accounts.deleted = true
		if items := pendingList(t, h, userA).Items; len(items) != 0 {
			t.Fatalf("items = %+v, want none", items)
		}
	})
	t.Run("source owner without write access", func(t *testing.T) {
		h, _, _ := readHarness(t, map[string][]string{userA: {acct1}})
		srcB := h.f.ImportSource(fixture.ImportSource{UserID: userB, Provider: bridgeProvider, Name: "Example", CredentialCiphertext: "v1:iv:ct"})
		l := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: srcB, ExternalAccountID: "ACT-1", AccountID: acct1})
		seedHold(h, l, "H-1", "-1.00", nil)
		if items := pendingList(t, h, userA).Items; len(items) != 0 {
			t.Fatalf("items = %+v, want none", items)
		}
	})
}

func TestPendingRead_OnlyReadableAccounts(t *testing.T) {
	h, _, link := readHarness(t, map[string][]string{userA: {acct1}})
	seedHold(h, link, "A-1", "-1.00", nil)
	srcB := h.f.ImportSource(fixture.ImportSource{UserID: userB, Provider: bridgeProvider, Name: "Example", CredentialCiphertext: "v1:iv:ct"})
	lB := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: srcB, ExternalAccountID: "ACT-1", AccountID: acctB})
	seedHold(h, lB, "B-1", "-1.00", nil)

	items := pendingList(t, h, userA).Items
	if got := externalIDs(t, h, items); len(got) != 1 || got[0] != "A-1" {
		t.Fatalf("listed = %v, want [A-1]", got)
	}
}

func TestPendingRead_RunsInOneSnapshot(t *testing.T) {
	h, r, link := readHarness(t, map[string][]string{userA: {acct1}})
	seedHold(h, link, "H-1", "-1.00", nil)
	spy := &snapshotSpy{h: h}
	h.svc.SetReadSnapshot(spy)
	if items := pendingList(t, h, userA).Items; len(items) != 1 {
		t.Fatalf("items = %+v, want one", items)
	}
	if spy.calls != 1 || r.calls != 1 || !r.inSnapshot {
		t.Fatalf("snapshot calls %d, readable calls %d, inside snapshot %v", spy.calls, r.calls, r.inSnapshot)
	}
}

func TestPendingRead_EmptyIsNotNull(t *testing.T) {
	h, _, _ := readHarness(t, map[string][]string{userA: {acct1}})
	res := pendingList(t, h, userA)
	if res.Items == nil || len(res.Items) != 0 {
		t.Fatalf("items = %#v", res.Items)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"items":[]}` {
		t.Fatalf("json = %s", b)
	}
}

func TestPendingRead_AccountChecksOncePerAccount(t *testing.T) {
	h, _, link := readHarness(t, map[string][]string{userA: {acct1}})
	l2 := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-2", AccountID: acct1})
	seedHold(h, link, "H-1", "-1.00", nil)
	seedHold(h, link, "H-2", "-2.00", nil)
	seedHold(h, l2, "H-3", "-3.00", nil)
	if items := pendingList(t, h, userA).Items; len(items) != 3 {
		t.Fatalf("items = %+v, want three", items)
	}
	if h.accounts.deletedCalls != 1 || h.accounts.ownerCalls != 1 {
		t.Fatalf("deleted checks %d, owner checks %d, want one each", h.accounts.deletedCalls, h.accounts.ownerCalls)
	}
}

// A failing check must fail the read: answering "inactive" would hide the
// holds as if the mapping were gone.
func TestPendingRead_CheckErrorsFailTheRead(t *testing.T) {
	boom := errors.New("boom")
	for name, set := range map[string]func(a *fakeAccounts){
		"account deleted check": func(a *fakeAccounts) { a.deletedErr = boom },
		"write access check":    func(a *fakeAccounts) { a.ownerErr = boom },
	} {
		t.Run(name, func(t *testing.T) {
			h, _, link := readHarness(t, map[string][]string{userA: {acct1}})
			seedHold(h, link, "H-1", "-1.00", nil)
			set(h.accounts)
			res, err := h.svc.GetPendingTransactionList(context.Background(), vo.MustParseId(userA))
			if !errors.Is(err, boom) {
				t.Fatalf("res = %+v, err = %v; want the check's error", res, err)
			}
		})
	}
}

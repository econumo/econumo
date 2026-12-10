package imports_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func setPending(t *testing.T, h *harness, user, source string, enabled bool) *model.UpdateImportSourcePendingResult {
	t.Helper()
	res, err := h.svc.UpdateSourcePending(context.Background(), vo.MustParseId(user), model.UpdateImportSourcePendingRequest{Id: source, Enabled: &enabled})
	if err != nil {
		t.Fatalf("UpdateSourcePending(%v): %v", enabled, err)
	}
	return res
}

func sourceItem(t *testing.T, h *harness, user, source string) model.ImportSourceResult {
	t.Helper()
	list, err := h.svc.GetSourceList(context.Background(), vo.MustParseId(user))
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range list.Items {
		if it.Id == source {
			return it
		}
	}
	t.Fatalf("source %s not listed: %+v", source, list.Items)
	return model.ImportSourceResult{}
}

func TestPendingSwitch_DefaultOn(t *testing.T) {
	h := setup(t)
	enableBridge(h, &fakeProvider{pendingAsked: true})
	created, err := h.svc.CreateSource(context.Background(), vo.MustParseId(userA), model.CreateImportSourceRequest{Provider: bridgeProvider, Name: "Example", CredentialCiphertext: "v1:iv:ct"})
	if err != nil {
		t.Fatal(err)
	}
	if !created.Item.PendingEnabled {
		t.Fatalf("created source pendingEnabled = false, want true")
	}
	if !sourceItem(t, h, userA, created.Item.Id).PendingEnabled {
		t.Fatal("listed source pendingEnabled = false, want true")
	}
	wallet, err := h.svc.CreateSource(context.Background(), vo.MustParseId(userA), model.CreateImportSourceRequest{Provider: model.ImportProviderAppleWallet, Name: "iPhone"})
	if err != nil {
		t.Fatal(err)
	}
	if !wallet.Item.PendingEnabled {
		t.Fatal("a provider with no switch must read pendingEnabled true")
	}
}

func TestPendingSwitch_OffHidesOnShowsWithoutSync(t *testing.T) {
	h, p, link := bridgeHarness(t)
	h.svc.SetReadableAccounts(&fakeReadable{ids: map[string][]string{userA: {acct1}, userB: {acct1}}})
	p.pending = []model.ExternalPendingTransaction{pend("H-1", "-4.50", nil), pend("H-2", "-1.00", nil)}
	if res := runSync(t, h); res.PendingCount != 2 {
		t.Fatalf("pendingCount = %d, want 2", res.PendingCount)
	}

	off := setPending(t, h, userA, bankSource, false)
	if off.Item.PendingEnabled || off.Item.Id != bankSource {
		t.Fatalf("off result = %+v", off.Item)
	}
	if sourceItem(t, h, userA, bankSource).PendingEnabled {
		t.Fatal("listed source still on")
	}
	for _, u := range []string{userA, userB} {
		if items := pendingList(t, h, u).Items; len(items) != 0 {
			t.Fatalf("%s sees %+v while the switch is off", u, items)
		}
	}
	p.pending = append(p.pending, pend("H-3", "-2.00", nil))
	if res := runSync(t, h); res.PendingCount != 0 {
		t.Fatalf("pendingCount = %d while off, want 0", res.PendingCount)
	}
	wantPendingIDs(t, h, link, "H-1", "H-2", "H-3")

	if !setPending(t, h, userA, bankSource, true).Item.PendingEnabled {
		t.Fatal("on result still off")
	}
	for _, u := range []string{userA, userB} {
		if items := pendingList(t, h, u).Items; len(items) != 3 {
			t.Fatalf("%s sees %d holds after switching on, want 3", u, len(items))
		}
	}
}

func TestPendingSwitch_HidesOnlyItsSource(t *testing.T) {
	h, _, link := bridgeHarness(t)
	h.accounts.shared = true
	h.svc.SetReadableAccounts(&fakeReadable{ids: map[string][]string{userA: {acctB}, userB: {acctB}}})
	// Two users' connections to the same bridge mapped onto one account.
	h.f.ImportSource(fixture.ImportSource{ID: "0a000000-0000-0000-0000-0000000000f2", UserID: userB, Provider: bridgeProvider, Name: "Example", CredentialCiphertext: "v1:iv:ct"})
	lB := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: "0a000000-0000-0000-0000-0000000000f2", ExternalAccountID: "ACT-1", AccountID: acctB})
	if _, err := h.db.Raw.Exec(h.db.Rebind(`UPDATE import_account_links SET account_id = ? WHERE id = ?`), acctB, link); err != nil {
		t.Fatal(err)
	}
	seedHold(h, link, "A-1", "-1.00", nil)
	seedHold(h, lB, "B-1", "-2.00", nil)
	setPending(t, h, userA, bankSource, false)
	if got := externalIDs(t, h, pendingList(t, h, userB).Items); len(got) != 1 || got[0] != "B-1" {
		t.Fatalf("listed = %v, want [B-1]", got)
	}
}

func TestPendingSwitch_Refusals(t *testing.T) {
	t.Run("not the owner", func(t *testing.T) {
		h, _, _ := bridgeHarness(t)
		enabled := false
		_, err := h.svc.UpdateSourcePending(context.Background(), vo.MustParseId(userB), model.UpdateImportSourcePendingRequest{Id: bankSource, Enabled: &enabled})
		if _, ok := errs.AsNotFound(err); !ok {
			t.Fatalf("err = %v, want not found", err)
		}
		if !sourceItem(t, h, userA, bankSource).PendingEnabled {
			t.Fatal("a foreign caller switched the source off")
		}
	})
	t.Run("unknown id", func(t *testing.T) {
		h, _, _ := bridgeHarness(t)
		enabled := false
		_, err := h.svc.UpdateSourcePending(context.Background(), vo.MustParseId(userA), model.UpdateImportSourcePendingRequest{Id: "not-an-id", Enabled: &enabled})
		if _, ok := errs.AsNotFound(err); !ok {
			t.Fatalf("err = %v, want not found", err)
		}
	})
	t.Run("SimpleFIN", func(t *testing.T) {
		h, _ := bankHarness(t)
		spy := &lockSpyRepo{Repository: h.repo}
		h.withRepo(spy)
		enabled := false
		_, err := h.svc.UpdateSourcePending(context.Background(), vo.MustParseId(userA), model.UpdateImportSourcePendingRequest{Id: bankSource, Enabled: &enabled})
		if v, ok := errs.AsValidation(err); !ok || v.MsgCode != errs.CodeImportProviderUnsupported {
			t.Fatalf("err = %v, want provider unsupported", err)
		}
		if spy.calls != 0 {
			t.Fatalf("a SimpleFIN source took %d pending lock calls", spy.calls)
		}
	})
	t.Run("bridge no longer configured", func(t *testing.T) {
		h := setup(t)
		h.f.ImportSource(fixture.ImportSource{ID: bankSource, UserID: userA, Provider: bridgeProvider, Name: "Example", CredentialCiphertext: "v1:iv:ct"})
		enabled := false
		_, err := h.svc.UpdateSourcePending(context.Background(), vo.MustParseId(userA), model.UpdateImportSourcePendingRequest{Id: bankSource, Enabled: &enabled})
		if v, ok := errs.AsValidation(err); !ok || v.MsgCode != errs.CodeImportProviderUnsupported {
			t.Fatalf("err = %v, want provider unsupported", err)
		}
	})
}

func TestPendingSwitch_RequestValidation(t *testing.T) {
	enabled := true
	if err := (model.UpdateImportSourcePendingRequest{Id: bankSource}).Validate(); err == nil {
		t.Fatal("a missing enabled passed validation")
	}
	if err := (model.UpdateImportSourcePendingRequest{Id: " ", Enabled: &enabled}).Validate(); err == nil {
		t.Fatal("a blank id passed validation")
	}
	if err := (model.UpdateImportSourcePendingRequest{Id: bankSource, Enabled: &enabled}).Validate(); err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
}

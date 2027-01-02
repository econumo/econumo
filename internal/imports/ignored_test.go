package imports_test

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func bankSync(t *testing.T, h *harness) *model.SyncImportSourceResult {
	t.Helper()
	res, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq())
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	return res
}

func ledgerSize(t *testing.T, h *harness, source string) (links, events int) {
	t.Helper()
	ls, err := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if err != nil {
		t.Fatal(err)
	}
	evs, err := h.repo.ListEventsBySourceStatus(context.Background(), vo.MustParseId(source), model.ImportEventStatusProcessed)
	if err != nil {
		t.Fatal(err)
	}
	return len(ls), len(evs)
}

func TestBankAccount_IgnoredUntilMapped(t *testing.T) {
	h, p := bankHarness(t)
	ctx, uA := context.Background(), vo.MustParseId(userA)
	p.txs = []model.ExternalTransaction{extTx("ACT-1", "T1", "-5", 1755900000, "Cafe")}

	res := bankSync(t, h)
	if res.Run.Status != model.ImportRunStatusCompleted || res.Run.QueuedCount+res.Run.SkippedCount+res.Run.ImportedCount != 0 || res.Accounts[0].State != model.ImportCardStateIgnored {
		t.Fatalf("first sync = %+v, accounts %+v", res.Run, res.Accounts)
	}
	if links, events := ledgerSize(t, h, bankSource); links+events != 0 {
		t.Fatalf("an ignored account stored %d rows and %d events", links, events)
	}
	// Known on every device, without asking the bank.
	cards := sourceItem(t, h, userA, bankSource).Cards
	if len(cards) != 1 || cards[0].State != model.ImportCardStateIgnored || cards[0].ExternalName != "Checking" || cards[0].ExternalCurrency != "USD" {
		t.Fatalf("cards = %+v", cards)
	}

	linked, err := h.svc.LinkAccount(ctx, uA, model.LinkImportAccountRequest{SourceId: bankSource, ExternalAccountId: "ACT-1", AccountId: acct1})
	if err != nil || cardByID(linked, "ACT-1").State != model.ImportCardStateMapped || cardByID(linked, "ACT-1").ExternalCurrency != "USD" {
		t.Fatalf("link = %+v, %v", linked, err)
	}
	if linked.Run != nil {
		t.Errorf("mapping with nothing waiting is not an import: %+v", linked.Run)
	}
	if res = bankSync(t, h); res.Run.ImportedCount != 1 {
		t.Fatalf("the sync after mapping = %+v", res.Run)
	}
}

func TestBankAccount_IgnoredAgainAfterUnmapOrIgnore(t *testing.T) {
	type action func(*harness) (*model.UpdateImportAccountResult, error)
	req := model.ImportAccountActionRequest{SourceId: bankSource, ExternalAccountId: "ACT-1"}
	for name, act := range map[string]action{
		"unmap": func(h *harness) (*model.UpdateImportAccountResult, error) {
			return h.svc.UnlinkAccount(context.Background(), vo.MustParseId(userA), req)
		},
		"ignore": func(h *harness) (*model.UpdateImportAccountResult, error) {
			return h.svc.IgnoreAccount(context.Background(), vo.MustParseId(userA), req)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, p := bankHarness(t)
			h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", ExternalName: "Checking", AccountID: acct1})
			p.txs = []model.ExternalTransaction{extTx("ACT-1", "T1", "-5", 1755900000, "Cafe")}
			bankSync(t, h)
			res, err := act(h)
			if c := cardByID(res, "ACT-1"); err != nil || c.State != model.ImportCardStateIgnored || c.ExternalName != "Checking" || c.TapCount != 1 {
				t.Fatalf("card = %+v, %v", c, err)
			}
			p.txs = append(p.txs, extTx("ACT-1", "T2", "-6", 1755910000, "Shop"))
			if r := bankSync(t, h); r.Run.ImportedCount+r.Run.QueuedCount+r.Run.SkippedCount != 0 {
				t.Fatalf("sync while ignored = %+v", r.Run)
			}
			if _, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: bankSource, ExternalAccountId: "ACT-1", AccountId: acct1}); err != nil {
				t.Fatal(err)
			}
			if r := bankSync(t, h); r.Run.ImportedCount != 1 {
				t.Fatalf("sync after mapping again = %+v", r.Run)
			}
		})
	}
}

// Rows that waited for a mapping before accounts were ignored by default stay
// until the user decides.
func TestBankAccount_RowsAlreadyWaitingStay(t *testing.T) {
	h, p := bankHarness(t)
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{extTx("ACT-1", "T1", "-5", 1755900000, "Cafe")}
	h.accounts.deleted = true // a mapping to a deleted account queues
	bankSync(t, h)
	h.accounts.deleted = false
	links, err := h.repo.ListAccountLinksBySource(context.Background(), vo.MustParseId(bankSource))
	if err != nil || len(links) != 1 {
		t.Fatalf("links = %+v, %v", links, err)
	}
	if err := h.repo.DeleteAccountLink(context.Background(), links[0].ID); err != nil {
		t.Fatal(err)
	}

	p.txs = append(p.txs, extTx("ACT-1", "T2", "-6", 1755910000, "Shop"))
	res := bankSync(t, h)
	if res.Run.QueuedCount != 0 || res.Accounts[0].State != model.ImportCardStateUnmapped {
		t.Fatalf("sync = %+v, accounts %+v", res.Run, res.Accounts)
	}
	if c := sourceItem(t, h, userA, bankSource).Cards; len(c) != 1 || c[0].State != model.ImportCardStateUnmapped || c[0].QueuedCount != 1 {
		t.Fatalf("cards = %+v", c)
	}
	linked, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: bankSource, ExternalAccountId: "ACT-1", AccountId: acct1})
	if err != nil || linked.Run == nil || linked.Run.ImportedCount != 1 {
		t.Fatalf("link = %+v, %v", linked, err)
	}
	if res = bankSync(t, h); res.Run.ImportedCount != 1 {
		t.Fatalf("sync after mapping = %+v", res.Run)
	}
}

func TestCallBridge_ASignInSavesTheAccountsAsIgnored(t *testing.T) {
	h, f := ebridgeHarness(t, "")
	a := bankAnswer(time.Time{})
	a.Connection = "v1.new"
	f.answers(a)
	res := relay(t, h, balances)
	if len(res.Accounts) != 1 || res.Accounts[0].State != model.ImportCardStateIgnored {
		t.Fatalf("accounts = %+v", res.Accounts)
	}
	cards := sourceItem(t, h, userA, ebSource).Cards
	if len(cards) != 1 || cards[0].State != model.ImportCardStateIgnored || cards[0].ExternalName != res.Accounts[0].ExternalName {
		t.Fatalf("cards = %+v", cards)
	}
}

func TestUpdateSourceSyncInterval(t *testing.T) {
	h, _ := bankHarness(t)
	ctx := context.Background()
	if got := sourceItem(t, h, userA, bankSource).SyncIntervalHours; got != 24 {
		t.Fatalf("default = %d", got)
	}
	if got := sourceItem(t, h, userA, source).SyncIntervalHours; got != 0 {
		t.Fatalf("Apple Wallet = %d, it has nothing to sync", got)
	}
	res, err := h.svc.UpdateSourceSyncInterval(ctx, vo.MustParseId(userA), model.UpdateImportSourceSyncIntervalRequest{Id: bankSource, Hours: 168})
	if err != nil || res.Item.SyncIntervalHours != 168 || sourceItem(t, h, userA, bankSource).SyncIntervalHours != 168 {
		t.Fatalf("update = %+v, %v", res, err)
	}
	if _, err := h.svc.UpdateSourceSyncInterval(ctx, vo.MustParseId(userB), model.UpdateImportSourceSyncIntervalRequest{Id: bankSource, Hours: 1}); err == nil {
		t.Error("another user's source was changed")
	}
	_, err = h.svc.UpdateSourceSyncInterval(ctx, vo.MustParseId(userA), model.UpdateImportSourceSyncIntervalRequest{Id: source, Hours: 1})
	if v, ok := errs.AsValidation(err); !ok || v.MsgCode != errs.CodeImportProviderUnsupported {
		t.Errorf("Apple Wallet: %v", err)
	}
	for hours, ok := range map[int]bool{-1: false, 0: false, 1: true, 720: true, 721: false} {
		if err := (model.UpdateImportSourceSyncIntervalRequest{Id: bankSource, Hours: hours}).Validate(); (err == nil) != ok {
			t.Errorf("%d hours: %v", hours, err)
		}
	}
}

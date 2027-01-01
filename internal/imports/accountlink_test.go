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

func cardByID(res *model.UpdateImportAccountResult, ext string) model.ImportCardResult {
	for _, c := range res.Item.Cards {
		if c.ExternalAccountId == ext {
			return c
		}
	}
	return model.ImportCardResult{}
}

func TestLinkAccount_RunsConversionOverQueuedTaps(t *testing.T) {
	h := setup(t)
	ingest(t, h, tap) // queued: unmapped
	ingest(t, h, `{"account":"apple card","payee":"Shop","amount":"2","currency":"USD","occurredAt":"2026-08-19T09:00:00Z","eventId":"evt-2"}`)
	res, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acct1})
	if err != nil {
		t.Fatalf("LinkAccount: %v", err)
	}
	if res.Run == nil || res.Run.Status != model.ImportRunStatusCompleted || res.Run.ImportedCount != 2 || res.Run.MatchedCount != 0 || res.Run.SkippedCount != 0 {
		t.Fatalf("run = %+v", res.Run)
	}
	if len(h.txns.created) != 2 {
		t.Fatalf("conversion must create both queued taps: %d", len(h.txns.created))
	}
	if c := cardByID(res, "Apple Card"); c.State != "mapped" || c.AccountId != acct1 || c.QueuedCount != 0 || c.TapCount != 2 {
		t.Errorf("card after link = %+v", c)
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	for _, l := range links {
		if l.Status != model.ImportLinkStatusLinked || l.TransactionID == nil || l.RunID == nil {
			t.Errorf("link must be linked + stamped with the run: %+v", l)
		}
	}
	// the next tap goes straight through
	if r := ingest(t, h, `{"account":"Apple Card","amount":"3","currency":"USD","eventId":"evt-3"}`); r.Status != model.ImportIngestStatusCreated {
		t.Errorf("post-link ingest = %+v", r)
	}
}

func TestLinkAccount_RemapMovesFutureTapsOnly(t *testing.T) {
	h := setup(t)
	h.accounts.shared = true // acctB is writable for userA
	ctx := context.Background()
	ingest(t, h, tap)
	if _, err := h.svc.LinkAccount(ctx, vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acct1}); err != nil {
		t.Fatalf("first link: %v", err)
	}
	res, err := h.svc.LinkAccount(ctx, vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "apple card", AccountId: acctB})
	if err != nil {
		t.Fatalf("remap: %v", err)
	}
	if c := cardByID(res, "Apple Card"); c.State != "mapped" || c.AccountId != acctB || c.TapCount != 1 {
		t.Errorf("card after remap = %+v", c)
	}
	if len(h.txns.created) != 1 || h.txns.created[0].AccountId != acct1 {
		t.Fatalf("the already imported tap must stay where it was written: %+v", h.txns.created)
	}
	if r := ingest(t, h, `{"account":"Apple Card","amount":"3","currency":"USD","eventId":"evt-3"}`); r.Status != model.ImportIngestStatusCreated {
		t.Fatalf("post-remap ingest = %+v", r)
	}
	if got := h.txns.created[len(h.txns.created)-1].AccountId; got != acctB {
		t.Errorf("post-remap tap went to %s, want %s", got, acctB)
	}
}

func TestLinkAccount_Rejections(t *testing.T) {
	h := setup(t)
	uA := vo.MustParseId(userA)
	ctx := context.Background()
	// foreign account
	_, err := h.svc.LinkAccount(ctx, uA, model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acctB})
	if _, ok := errs.AsNotFound(err); !ok {
		t.Errorf("foreign account = %v, want NotFound", err)
	}
	// deleted account
	h.accounts.deleted = true
	_, err = h.svc.LinkAccount(ctx, uA, model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acct1})
	if v, ok := errs.AsValidation(err); !ok || v.MsgCode != errs.CodeTransactionAccountDeleted {
		t.Errorf("deleted account = %v", err)
	}
	h.accounts.deleted = false
	// the same account again (case-insensitive card name) is refused; another account would remap
	if _, err := h.svc.LinkAccount(ctx, uA, model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acct1}); err != nil {
		t.Fatalf("first link: %v", err)
	}
	_, err = h.svc.LinkAccount(ctx, uA, model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "APPLE CARD", AccountId: acct1})
	if v, ok := errs.AsValidation(err); !ok || v.MsgCode != errs.CodeImportAccountLinkExists {
		t.Errorf("duplicate = %v", err)
	}
	// blank / foreign source
	if _, err := h.svc.LinkAccount(ctx, vo.MustParseId(userB), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "X", AccountId: acctB}); err == nil {
		t.Error("foreign source must fail")
	}
}

func TestLinkAccount_NoRateStaysQueued(t *testing.T) {
	h := setup(t)
	ingest(t, h, `{"account":"GBP Card","amount":"5","currency":"GBP","eventId":"g1"}`)
	// mapping an all-GBP card onto a USD account is refused (mismatch) — so map a mixed card instead
	ingest(t, h, `{"account":"Mixed","amount":"5","currency":"GBP","eventId":"m1"}`)
	ingest(t, h, `{"account":"Mixed","amount":"6","currency":"USD","eventId":"m2"}`)
	res, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Mixed", AccountId: acct1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Run.ImportedCount != 1 || res.Run.SkippedCount != 1 || res.Run.Status != model.ImportRunStatusPartial {
		t.Errorf("run = %+v", res.Run)
	}
	if c := cardByID(res, "Mixed"); c.QueuedCount != 1 {
		t.Errorf("no-rate tap must stay queued: %+v", c)
	}
}

func TestIgnoreAndUnlinkAccount(t *testing.T) {
	h := setup(t)
	uA := vo.MustParseId(userA)
	ctx := context.Background()
	ingest(t, h, tap)
	res, err := h.svc.IgnoreAccount(ctx, uA, model.ImportAccountActionRequest{SourceId: source, ExternalAccountId: "Apple Card"})
	if err != nil || res.Run != nil || cardByID(res, "Apple Card").State != "ignored" || cardByID(res, "Apple Card").QueuedCount != 0 {
		t.Fatalf("ignore = %+v, %v", res, err)
	}
	links, _ := h.repo.ListLinksBySource(ctx, vo.MustParseId(source))
	if links[0].Status != model.ImportLinkStatusSkipped {
		t.Errorf("queued tap must become skipped on ignore: %+v", links[0])
	}
	if r := ingest(t, h, `{"account":"Apple Card","amount":"9","currency":"USD","eventId":"evt-9"}`); r.Status != model.ImportIngestStatusSkipped {
		t.Errorf("ignored card ingest = %+v", r)
	}
	// map-instead: link over an ignored card flips it to import and converts nothing (all rows are skipped now)
	linked, err := h.svc.LinkAccount(ctx, uA, model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acct1})
	if err != nil || cardByID(linked, "Apple Card").State != "mapped" || linked.Run.ImportedCount != 0 {
		t.Fatalf("map-instead = %+v, %v", linked, err)
	}
	// unlink forgets the mapping; queued rows and their events go, seen rows stay
	ingest(t, h, `{"account":"Fresh","amount":"1","currency":"USD","eventId":"f1"}`) // queued on another card
	un, err := h.svc.UnlinkAccount(ctx, uA, model.ImportAccountActionRequest{SourceId: source, ExternalAccountId: "Fresh"})
	if err != nil || cardByID(un, "Fresh").ExternalAccountId != "" {
		t.Fatalf("unlink must drop an unmapped card entirely: %+v, %v", un, err)
	}
	if evs, _ := h.repo.ListEventsBySourceStatus(ctx, vo.MustParseId(source), model.ImportEventStatusProcessed); len(evs) != 2 {
		t.Errorf("only the unlinked card's event may disappear (2 Apple Card events remain): %d", len(evs))
	}
	if r := ingest(t, h, `{"account":"Fresh","amount":"1","currency":"USD","eventId":"f1"}`); r.Status != model.ImportIngestStatusQueued {
		t.Errorf("a re-fired tap on a forgotten card is new again: %+v", r)
	}
	un, _ = h.svc.UnlinkAccount(ctx, uA, model.ImportAccountActionRequest{SourceId: source, ExternalAccountId: "Apple Card"})
	if c := cardByID(un, "Apple Card"); c.State != "unmapped" || c.TapCount != 2 {
		t.Errorf("unlink keeps seen rows: %+v", c)
	}
}

// Apple Wallet reports the merchant's currency, not the card's: a card whose
// first taps were all abroad maps onto the home-currency account and its taps
// convert at the day's rate, keeping the original amount on the ledger.
func TestLinkAccount_AppleWalletForeignTapsConvert(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	ingest(t, h, `{"account":"Travel Card","payee":"Diner","amount":"5","currency":"EUR","occurredAt":"2026-08-19T09:00:00Z","eventId":"e1"}`)
	ingest(t, h, `{"account":"Travel Card","payee":"Pub","amount":"3","currency":"EUR","occurredAt":"2026-08-19T10:00:00Z","eventId":"e2"}`)
	res, err := h.svc.LinkAccount(ctx, vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Travel Card", AccountId: acct1})
	if err != nil {
		t.Fatalf("LinkAccount: %v", err)
	}
	if res.Run == nil || res.Run.Status != model.ImportRunStatusCompleted || res.Run.ImportedCount != 2 {
		t.Fatalf("run = %+v", res.Run)
	}
	amounts := map[string]bool{}
	for _, c := range h.txns.created {
		amounts[c.Amount.String()] = true
	}
	if len(h.txns.created) != 2 || !amounts["5.5"] || !amounts["3.3"] {
		t.Fatalf("taps must convert at the day's rate: %+v", h.txns.created)
	}
	if c := cardByID(res, "Travel Card"); c.State != "mapped" || c.ExternalCurrency != "" || c.QueuedCount != 0 {
		t.Errorf("card after link = %+v", c)
	}
	links, _ := h.repo.ListLinksBySource(ctx, vo.MustParseId(source))
	for _, l := range links {
		if l.ExternalTransactionID == "e1" && (l.Status != model.ImportLinkStatusLinked || l.ExternalAmount != "5" || l.ExternalCurrency == nil || *l.ExternalCurrency != "EUR") {
			t.Errorf("converted tap must keep its original amount: %+v", l)
		}
	}
}

// SimpleFIN reports the bank account's own currency, so a mismatch there is a
// wrong mapping, not a conversion job.
func TestLinkAccount_SimpleFINCurrencyMismatchRefused(t *testing.T) {
	h, p := bankHarness(t)
	h.accounts.shared = true // acctB is writable for userA
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-EUR", AccountID: acct1})
	p.accounts = []model.ExternalAccount{{ID: "ACT-EUR", Name: "Euro Checking", Currency: "EUR"}}
	p.txs = []model.ExternalTransaction{extTx("ACT-EUR", "T1", "-5", 1755900000, "Cafe")}
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	_, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: bankSource, ExternalAccountId: "ACT-EUR", AccountId: acctB})
	if v, ok := errs.AsValidation(err); !ok || v.MsgCode != errs.CodeImportCurrencyMismatch {
		t.Errorf("currency mismatch = %v", err)
	}
}

// Mapping a card places its queued taps newest first, whatever their ids: the
// matcher takes the nearest free transaction, so the day-10 tap must claim the
// day-10 transaction before the day-8 tap looks, leaving it day 5 (three days
// away, inside the window). Placed in id order, the day-8 tap would take day
// 10 and the day-10 tap, five days from day 5, would create a duplicate.
func TestLinkAccount_PlacesTheNewestTapFirst(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	ingest(t, h, `{"account":"Apple Card","payee":"Shop","amount":"10","currency":"USD","occurredAt":"2026-08-08T12:00:00Z","eventId":"evt-8"}`)
	ingest(t, h, `{"account":"Apple Card","payee":"Shop","amount":"10","currency":"USD","occurredAt":"2026-08-10T12:00:00Z","eventId":"evt-10"}`)
	existing := func(day int) vo.Id {
		at := time.Date(2026, 8, day, 12, 0, 0, 0, time.UTC)
		id := vo.MustParseId(h.f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Amount: "10", SpentAt: at}))
		h.txns.candidates = append(h.txns.candidates, &model.Transaction{ID: id, AccountID: vo.MustParseId(acct1), Type: model.TransactionTypeExpense, Amount: "10", SpentAt: at})
		return id
	}
	day5, day10 := existing(5), existing(10)
	links, _ := h.repo.ListLinksBySource(ctx, vo.MustParseId(source))
	byDay := map[int]model.ImportTransactionLink{}
	for _, l := range links {
		byDay[l.ExternalPostedAt.Day()] = l
	}
	if byDay[8].ID.String() >= byDay[10].ID.String() {
		t.Fatalf("the day-8 tap must have the lower id: %s vs %s", byDay[8].ID, byDay[10].ID)
	}

	res, err := h.svc.LinkAccount(ctx, vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acct1})
	if err != nil {
		t.Fatalf("LinkAccount: %v", err)
	}
	if len(h.txns.created) != 0 || res.Run == nil || res.Run.MatchedCount != 2 {
		t.Fatalf("created = %d, run = %+v; want both taps adopted", len(h.txns.created), res.Run)
	}
	for day, want := range map[int]vo.Id{8: day5, 10: day10} {
		l, err := h.repo.GetLink(ctx, byDay[day].ID)
		if err != nil {
			t.Fatal(err)
		}
		if l.TransactionID == nil || !l.TransactionID.Equal(want) {
			t.Errorf("day-%d tap adopted %v, want %s", day, l.TransactionID, want)
		}
	}
}

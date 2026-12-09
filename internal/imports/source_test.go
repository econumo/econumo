package imports_test

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/applewallet"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestCreateSource_IdempotentPerProvider(t *testing.T) {
	h := setup(t) // userA already has `source`
	uB := vo.MustParseId(userB)
	first, err := h.svc.CreateSource(context.Background(), uB, model.CreateImportSourceRequest{Provider: "apple-wallet", Name: "My iPhone"})
	if err != nil || first.Item.Provider != "apple-wallet" || first.Item.Name != "My iPhone" || first.Item.Status != "active" || first.Item.Cards == nil {
		t.Fatalf("create = %+v, %v", first, err)
	}
	second, err := h.svc.CreateSource(context.Background(), uB, model.CreateImportSourceRequest{Provider: "apple-wallet", Name: "Other name"})
	if err != nil || second.Item.Id != first.Item.Id || second.Item.Name != "My iPhone" {
		t.Fatalf("second create must return the existing source: %+v, %v", second, err)
	}
	if err := (model.CreateImportSourceRequest{Provider: "plaid", Name: "x"}).Validate(); err == nil {
		t.Fatal("unknown provider must fail validation")
	}
}

func TestGetSourceList_CardsUnionLedgerAndLinks(t *testing.T) {
	h := setup(t)
	ingest(t, h, tap)                                                                        // "Apple Card" queued (unmapped)
	ingest(t, h, `{"account":"Apple Card","amount":"2","currency":"USD","eventId":"evt-2"}`) // second tap on the same card
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: source, ExternalAccountID: "Old Card", Mode: "ignore"})
	res, err := h.svc.GetSourceList(context.Background(), vo.MustParseId(userA))
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("list = %+v, %v", res, err)
	}
	cards := map[string]model.ImportCardResult{}
	for _, c := range res.Items[0].Cards {
		cards[c.ExternalAccountId] = c
	}
	if c := cards["Apple Card"]; c.State != "unmapped" || c.QueuedCount != 2 || c.TapCount != 2 || c.LastSeenAt == "" || c.AccountId != "" {
		t.Errorf("unmapped card = %+v", c)
	}
	if c := cards["Old Card"]; c.State != "ignored" || c.TapCount != 0 {
		t.Errorf("ignored card = %+v", c)
	}
	// another user sees nothing
	other, _ := h.svc.GetSourceList(context.Background(), vo.MustParseId(userB))
	if len(other.Items) != 0 {
		t.Errorf("foreign list = %+v", other)
	}
}

func TestDeleteSource(t *testing.T) {
	h := setup(t)
	ingest(t, h, tap)
	if _, err := h.svc.DeleteSource(context.Background(), vo.MustParseId(userB), model.DeleteImportSourceRequest{Id: source}); err == nil {
		t.Fatal("foreign delete must fail")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("foreign delete = %T, want NotFound", err)
	}
	res, err := h.svc.DeleteSource(context.Background(), vo.MustParseId(userA), model.DeleteImportSourceRequest{Id: source})
	if err != nil || len(res.Items) != 0 {
		t.Fatalf("delete = %+v, %v", res, err)
	}
	if _, err := h.repo.GetSource(context.Background(), vo.MustParseId(source)); err == nil {
		t.Error("source row must be gone (cascade removes events/links)")
	}
}

func TestGetSourceList_CarriesLatestRun(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	res, err := h.svc.GetSourceList(ctx, vo.MustParseId(userA))
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("list = %+v, %v", res, err)
	}
	if it := res.Items[0]; it.LastRunStatus != "" || it.LastRunAt != "" || it.LastRunError != "" || it.LastRunErrorAccountId != "" {
		t.Fatalf("a source that never ran must carry empty lastRun*: %+v", it)
	}

	started := now.Add(-2 * time.Hour)
	finished := started.Add(time.Minute)
	h.f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: source, Provider: model.ImportProviderAppleWallet,
		Status: model.ImportRunStatusFailed, Errors: `[{"externalAccountId":"","message":"bridge down"},{"externalAccountId":"x","message":"second"}]`,
		StartedAt: started, FinishedAt: &finished})
	res, _ = h.svc.GetSourceList(ctx, vo.MustParseId(userA))
	if it := res.Items[0]; it.LastRunStatus != "failed" || it.LastRunAt != finished.UTC().Format(datetime.Layout) || it.LastRunError != "bridge down" || it.LastRunErrorAccountId != "" {
		t.Fatalf("failed run not surfaced: %+v", it)
	}

	// A newer, still-older-than-"running" per-account failure names the account.
	partialStarted := started.Add(30 * time.Minute)
	partialFinished := partialStarted.Add(time.Minute)
	h.f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: source, Provider: model.ImportProviderAppleWallet,
		Status: model.ImportRunStatusPartial, Errors: `[{"externalAccountId":"acct-9","message":"Import failed for this account"}]`,
		StartedAt: partialStarted, FinishedAt: &partialFinished})
	res, _ = h.svc.GetSourceList(ctx, vo.MustParseId(userA))
	if it := res.Items[0]; it.LastRunStatus != "partial" || it.LastRunError != "Import failed for this account" || it.LastRunErrorAccountId != "acct-9" {
		t.Fatalf("per-account failure not surfaced: %+v", it)
	}

	// A newer run still in flight wins over the older failures; no finish time yet -> started_at.
	running := now.Add(-time.Minute)
	h.f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: source, Provider: model.ImportProviderAppleWallet,
		Status: model.ImportRunStatusRunning, StartedAt: running})
	res, _ = h.svc.GetSourceList(ctx, vo.MustParseId(userA))
	if it := res.Items[0]; it.LastRunStatus != "running" || it.LastRunAt != running.UTC().Format(datetime.Layout) || it.LastRunError != "" || it.LastRunErrorAccountId != "" {
		t.Fatalf("latest run must win: %+v", it)
	}

	// Another user's runs never leak into this user's list.
	other, _ := h.svc.GetSourceList(ctx, vo.MustParseId(userB))
	for _, it := range other.Items {
		if it.LastRunStatus != "" {
			t.Fatalf("userB sees a run: %+v", it)
		}
	}
}

type countingProvider struct{ calls int }

func (p *countingProvider) ListAccounts(context.Context, imports.Credential) ([]model.ExternalAccount, error) {
	p.calls++
	return nil, nil
}

func (p *countingProvider) FetchTransactions(context.Context, imports.Credential, imports.FetchRequest) (*imports.FetchResult, error) {
	p.calls++
	return &imports.FetchResult{}, nil
}

func wantProviderUnsupported(t *testing.T, op string, err error) {
	t.Helper()
	v, ok := errs.AsValidation(err)
	if !ok || v.MsgCode != errs.CodeImportProviderUnsupported {
		t.Errorf("%s: err = %#v, want %s", op, err, errs.CodeImportProviderUnsupported)
	}
}

func TestProviderRegistry_UnknownProviderIsNotEnabled(t *testing.T) {
	h := setup(t)
	h.svc = imports.NewService(h.repo, h.accounts, h.conv, h.txns, h.txns, h.entities, nil, h.db.TX, clock{now}, imports.DefaultMatcherConfig())
	h.svc.EnableProvider(model.ImportProviderAppleWallet, "Apple Wallet", applewallet.Parser{})
	client := &countingProvider{}
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, client)
	ctx := context.Background()
	uA := vo.MustParseId(userA)

	sf := h.f.ImportSource(fixture.ImportSource{UserID: userA, Provider: model.ImportProviderSimpleFIN, Name: "Old Bank"})
	queued := h.f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: sf, ExternalAccountID: "Checking", ExternalTransactionID: "txn-1",
		Status: model.ImportLinkStatusQueued, ExternalPayee: "Old Coffee", ExternalAmount: "4.50000000", ExternalCurrency: "USD"})
	event := h.f.ImportEvent(fixture.ImportEvent{SourceID: sf, Payload: `{}`, Status: model.ImportEventStatusFailed, ParseError: "boom"})
	tomb := h.f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: sf, EventID: event, ExternalAccountID: "Checking", ExternalTransactionID: "txn-2",
		Status: model.ImportLinkStatusLinked, ExternalAmount: "1.00000000"})

	_, err := h.svc.CreateSource(ctx, uA, model.CreateImportSourceRequest{Provider: model.ImportProviderSimpleFIN, Name: "My Bank"})
	v, ok := errs.AsValidation(err)
	if !ok || len(v.Fields) != 1 || v.Fields[0].Key != "provider" || v.Fields[0].Code != errs.CodeImportProviderUnsupported {
		t.Errorf("CreateSource: err = %#v", err)
	}

	list, err := h.svc.GetSourceList(ctx, uA)
	if err != nil || len(list.Items) != 1 || list.Items[0].Id != source {
		t.Errorf("GetSourceList = %+v, %v; want only the apple-wallet source", list, err)
	}
	queue, err := h.svc.GetQueue(ctx, uA)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	for _, q := range append(queue.Queued, queue.Skipped...) {
		if q.SourceId == sf {
			t.Errorf("queue lists a row of the disabled source: %+v", q)
		}
	}
	for _, f := range queue.Failed {
		if f.SourceId == sf {
			t.Errorf("queue lists a failed event of the disabled source: %+v", f)
		}
	}

	_, err = h.svc.RetryEvent(ctx, uA, model.RetryImportEventRequest{EventId: event})
	wantProviderUnsupported(t, "RetryEvent", err)
	_, err = h.svc.ReimportLink(ctx, uA, model.ImportLinkActionRequest{LinkId: tomb})
	wantProviderUnsupported(t, "ReimportLink", err)
	_, err = h.svc.ImportQueuedEvent(ctx, uA, model.ImportQueuedEventRequest{LinkId: queued, Transaction: model.CreateTransactionRequest{
		Type: "expense", Amount: vo.NewFlexString("4.5"), AccountId: acct1, Date: "2026-08-10 10:00:00"}})
	wantProviderUnsupported(t, "ImportQueuedEvent", err)
	_, err = h.svc.LinkAccount(ctx, uA, model.LinkImportAccountRequest{SourceId: sf, ExternalAccountId: "Checking", AccountId: acct1})
	wantProviderUnsupported(t, "LinkAccount", err)
	_, err = h.svc.ListExternalAccounts(ctx, uA, model.ListExternalAccountsRequest{SourceId: sf, AccessUrl: "https://user:pass@bridge.example.test/simplefin"})
	wantProviderUnsupported(t, "ListExternalAccounts", err)
	_, err = h.svc.Sync(ctx, uA, model.SyncImportSourceRequest{SourceId: sf, AccessUrl: "https://user:pass@bridge.example.test/simplefin"})
	wantProviderUnsupported(t, "Sync", err)
	if client.calls != 0 {
		t.Errorf("the client of a provider that is not enabled was called %d times", client.calls)
	}

	if _, err := h.repo.GetSource(ctx, vo.MustParseId(sf)); err != nil {
		t.Errorf("source row must stay: %v", err)
	}
	for _, id := range []string{queued, tomb} {
		if _, err := h.repo.GetLink(ctx, vo.MustParseId(id)); err != nil {
			t.Errorf("link %s must stay: %v", id, err)
		}
	}
	if links, err := h.repo.ListAccountLinksBySource(ctx, vo.MustParseId(sf)); err != nil || len(links) != 0 {
		t.Errorf("LinkAccount must write nothing: %+v, %v", links, err)
	}
}

func TestProviderRegistry_EnabledWithoutClientIsRefusedOnPull(t *testing.T) {
	h := setup(t)
	sf := h.f.ImportSource(fixture.ImportSource{UserID: userA, Provider: model.ImportProviderSimpleFIN, Name: "Bank"})
	_, err := h.svc.ListExternalAccounts(context.Background(), vo.MustParseId(userA), model.ListExternalAccountsRequest{SourceId: sf, AccessUrl: "https://user:pass@bridge.example.test/simplefin"})
	wantProviderUnsupported(t, "ListExternalAccounts", err)
}

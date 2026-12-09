package imports_test

import (
	"context"
	"errors"
	"maps"
	"slices"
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

type createSourceCall struct {
	op   string
	inTx bool
	q    any
}

// createSourceRecorder logs the user row lock and the source reads and
// inserts in the order CreateSource makes them, with the transaction each
// ran in.
type createSourceRecorder struct {
	imports.Repository
	h       *harness
	calls   []createSourceCall
	lockErr error
}

func (r *createSourceRecorder) record(ctx context.Context, op string) {
	r.calls = append(r.calls, createSourceCall{op: op, inTx: r.h.db.TX.InTx(ctx), q: r.h.db.TX.Querier(ctx)})
}

func (r *createSourceRecorder) LockRow(ctx context.Context, userID vo.Id) error {
	r.record(ctx, "lock:"+userID.String())
	return r.lockErr
}

func (r *createSourceRecorder) GetSourceByUserProvider(ctx context.Context, userID vo.Id, provider string) (*model.ImportSource, error) {
	r.record(ctx, "get")
	return r.Repository.GetSourceByUserProvider(ctx, userID, provider)
}

func (r *createSourceRecorder) InsertSource(ctx context.Context, s *model.ImportSource) error {
	r.record(ctx, "insert")
	return r.Repository.InsertSource(ctx, s)
}

func TestCreateSource_LocksTheUserRowBeforeReading(t *testing.T) {
	h := setup(t)
	rec := &createSourceRecorder{Repository: h.repo, h: h}
	h.withRepo(rec)
	h.svc.SetUserRowLocker(rec)
	ctx := context.Background()
	req := model.CreateImportSourceRequest{Provider: model.ImportProviderSimpleFIN, Name: "Bank", CredentialCiphertext: "v1:x"}

	if _, err := h.svc.CreateSource(ctx, vo.MustParseId(userB), req); err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, c := range rec.calls {
		ops = append(ops, c.op)
		if !c.inTx {
			t.Errorf("%s ran outside a transaction", c.op)
		}
		if c.q != rec.calls[0].q {
			t.Errorf("%s ran in another transaction than the lock", c.op)
		}
	}
	if want := []string{"lock:" + userB, "get", "insert"}; !slices.Equal(ops, want) {
		t.Fatalf("calls = %v, want %v", ops, want)
	}

	rec.calls, rec.lockErr = nil, errors.New("lock refused")
	if _, err := h.svc.CreateSource(ctx, vo.MustParseId(userA), req); !errors.Is(err, rec.lockErr) {
		t.Fatalf("err = %v, want the lock error", err)
	}
	if len(rec.calls) != 1 || rec.calls[0].op != "lock:"+userA {
		t.Errorf("calls after a refused lock = %+v, want the lock alone", rec.calls)
	}
	if _, err := h.repo.GetSourceByUserProvider(ctx, vo.MustParseId(userA), model.ImportProviderSimpleFIN); err == nil {
		t.Error("a refused lock must insert nothing")
	}
}

func TestCreateSource_ReconnectKeepsLastSyncedAt(t *testing.T) {
	h := setup(t)
	id := h.f.ImportSource(fixture.ImportSource{UserID: userA, Provider: model.ImportProviderSimpleFIN, Name: "Old", CredentialCiphertext: "v1:old"})
	seeded := now.Add(-time.Hour)
	seedSourceTimes(t, h, id, &seeded, seeded)

	res, err := h.svc.CreateSource(context.Background(), vo.MustParseId(userA), model.CreateImportSourceRequest{
		Provider: model.ImportProviderSimpleFIN, Name: "New", CredentialCiphertext: "v1:new"})
	if err != nil || res.Item.Id != id || res.Item.Name != "New" {
		t.Fatalf("reconnect = %+v, err %v; want source %s named New", res, err, id)
	}
	src := storedSource(t, h, id)
	if src.Name != "New" || src.CredentialCiphertext == nil || *src.CredentialCiphertext != "v1:new" || !src.UpdatedAt.Equal(now) {
		t.Errorf("stored = %+v, want New/v1:new updated at %v", src, now)
	}
	if src.LastSyncedAt == nil || !src.LastSyncedAt.Equal(seeded) {
		t.Errorf("last_synced_at = %v, want the seeded %v", src.LastSyncedAt, seeded)
	}
}

func TestSourceDisplayName(t *testing.T) {
	h := setup(t)
	h.svc.EnableProvider("bridge:mono-bank", "Mono Bank", nil)
	ctx := context.Background()
	uA := vo.MustParseId(userA)

	bridge := h.f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:mono-bank", Name: "Old", CredentialCiphertext: "v1:x"})
	sf := h.f.ImportSource(fixture.ImportSource{UserID: userA, Provider: model.ImportProviderSimpleFIN, Name: "Bank 2", CredentialCiphertext: "v1:y"})
	gone := h.f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:gone", Name: "Gone Bank", CredentialCiphertext: "v1:z"})
	txID := h.f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Amount: "4.5"})
	for i, src := range []string{bridge, sf, gone} {
		h.f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: src, ExternalAccountID: "ACT-1",
			ExternalTransactionID: "txn-" + string(rune('a'+i)), TransactionID: txID, ExternalAmount: "4.50000000"})
	}

	list, err := h.svc.GetSourceList(ctx, uA)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, it := range list.Items {
		names[it.Id] = it.Name
	}
	if names[bridge] != "Mono Bank" || names[sf] != "Bank 2" {
		t.Errorf("source list names = %v, want the bridge as Mono Bank and SimpleFIN as Bank 2", names)
	}
	if _, listed := names[gone]; listed {
		t.Errorf("a source of a bridge that is not enabled is listed: %v", names)
	}

	prov, err := h.svc.GetTransactionImportList(ctx, uA, model.TransactionImportListRequest{TransactionId: txID})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range prov.Items {
		got[it.SourceId] = it.SourceName
	}
	if want := map[string]string{bridge: "Mono Bank", sf: "Bank 2", gone: "Gone Bank"}; !maps.Equal(got, want) {
		t.Errorf("provenance source names = %v, want %v", got, want)
	}

	if src := storedSource(t, h, bridge); src.Name != "Old" {
		t.Errorf("stored bridge source name = %q, want Old (a read never rewrites it)", src.Name)
	}
}

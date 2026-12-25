package imports_test

import (
	"context"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	cityBank = "ebridge:example:citybank"
	ebSource = "0c000000-0000-0000-0000-0000000000e1"

	ebCallback = "https://econumo.example.test/import/bridge-callback"
)

// fakeEBridges is the operator's bridges as one test needs them.
type fakeEBridges struct {
	mu         sync.Mutex
	targets    map[string]imports.EBridgeTarget
	calls      []imports.EBridgeRequest
	called     []imports.EBridgeTarget
	answer     func(ctx context.Context, r imports.EBridgeRequest) (imports.EBridgeAnswer, error)
	refreshed  []string
	cancelled  [][2]string
	ended      []sentTicket
	disconnect error
	banks      func(ctx context.Context, t imports.EBridgeTarget, query string) []model.EBridgeBank
}

func newFakeEBridges() *fakeEBridges {
	return &fakeEBridges{targets: map[string]imports.EBridgeTarget{cityBank: {
		Bridge:  model.EBridge{ID: "example", Name: "Example"},
		Service: model.EBridgeService{ID: "citybank", Name: "City Bank"}, Ready: true,
	}}}
}

func (f *fakeEBridges) set(provider string, change func(*imports.EBridgeTarget)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.targets[provider]
	change(&t)
	f.targets[provider] = t
}

func (f *fakeEBridges) Find(_ context.Context, provider string) (imports.EBridgeTarget, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.targets[provider]
	return t, ok
}

func (f *fakeEBridges) Get(ctx context.Context, provider string) (imports.EBridgeTarget, bool) {
	return f.Find(ctx, provider)
}

func (f *fakeEBridges) All(context.Context) []imports.EBridgeTarget {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []imports.EBridgeTarget
	for _, p := range slices.Sorted(maps.Keys(f.targets)) {
		out = append(out, f.targets[p])
	}
	return out
}

func (f *fakeEBridges) Refresh(_ context.Context, id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshed = append(f.refreshed, id)
}

func (f *fakeEBridges) Call(ctx context.Context, t imports.EBridgeTarget, r imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
	f.mu.Lock()
	f.calls, f.called = append(f.calls, r), append(f.called, t)
	answer := f.answer
	f.mu.Unlock()
	return answer(ctx, r)
}

func (f *fakeEBridges) Disconnect(_ context.Context, provider, connectionID, ticket string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended = append(f.ended, sentTicket{provider, connectionID, ticket})
	return f.disconnect
}

func (f *fakeEBridges) Cancel(_ context.Context, _ imports.EBridgeTarget, connectionID, session string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled = append(f.cancelled, [2]string{connectionID, session})
}

func (f *fakeEBridges) SearchBanks(ctx context.Context, t imports.EBridgeTarget, query string) []model.EBridgeBank {
	return f.banks(ctx, t, query)
}

func ebridgeHarness(t *testing.T, loginID string) (*harness, *fakeEBridges) {
	t.Helper()
	h, f := setup(t), newFakeEBridges()
	h.f.ImportSource(fixture.ImportSource{ID: ebSource, UserID: userA, Provider: cityBank, Name: "Old Name", LoginID: loginID})
	h.svc.SetEBridges(f, simplefin.Parser{}, ebCallback)
	h.withKeyPair(t)
	return h, f
}

// withKeyPair gives the user the key the server encrypts connections to.
func (h *harness) withKeyPair(t *testing.T) {
	t.Helper()
	pub, priv := userKey(t)
	k := &model.ImportCredentialKey{UserID: vo.MustParseId(userA), WrappedDataKey: "v1:iv:ct", KDF: "{}", Revision: 1,
		PublicKey: pub, PrivateKeyCiphertext: priv, CreatedAt: now, UpdatedAt: now}
	if err := h.repo.UpsertCredentialKey(context.Background(), k); err != nil {
		t.Fatal(err)
	}
}

func ebSourceItem(t *testing.T, h *harness) *model.ImportSourceResult {
	t.Helper()
	list, err := h.svc.GetSourceList(context.Background(), vo.MustParseId(userA))
	if err != nil {
		t.Fatal(err)
	}
	for i := range list.Items {
		if list.Items[i].Id == ebSource {
			return &list.Items[i]
		}
	}
	return nil
}

func TestEBridgeSource_FollowsItsServiceAtRuntime(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	if got := ebSourceItem(t, h); got == nil || got.Name != "Old Name" || got.ConnectionId != ebSource+".0" || got.Background {
		t.Fatalf("item = %+v", got)
	}
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.Service.Name, e.Service.Background = "City", true })
	if got := ebSourceItem(t, h); got.Name != "Old Name" || got.Via != "City" || !got.Background {
		t.Fatalf("after a rename = %+v", got)
	}
	// The bridge is down since the start: only the id is known.
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.Service, e.Ready = model.EBridgeService{ID: "citybank"}, false })
	if got := ebSourceItem(t, h); got == nil || got.Name != "Old Name" {
		t.Fatalf("with an unread list = %+v", got)
	}
	target := f.targets[cityBank]
	delete(f.targets, cityBank)
	if got := ebSourceItem(t, h); got != nil {
		t.Fatalf("listed after the bridge was removed: %+v", got)
	}
	f.targets[cityBank] = target
	if ebSourceItem(t, h) == nil {
		t.Fatal("not back after the bridge was added again")
	}
	// Every other source answers as before.
	for _, it := range must(h.svc.GetSourceList(context.Background(), vo.MustParseId(userA))).Items {
		if it.Id != ebSource && (it.ConnectionId != "" || it.Background) {
			t.Fatalf("another provider got the new fields: %+v", it)
		}
	}
}

func codeOf(err error) string {
	if v, ok := errs.AsValidation(err); ok {
		return v.MsgCode
	}
	return ""
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestEBridgeSource_AnUnfinishedSignInIsNotListed(t *testing.T) {
	h, _ := ebridgeHarness(t, "")
	if got := ebSourceItem(t, h); got != nil {
		t.Fatalf("listed: %+v", got)
	}
}

func TestEBridgeSource_WithoutBridgesNothingShows(t *testing.T) {
	h, _ := ebridgeHarness(t, "l1")
	h.svc.SetEBridges(nil, nil, "")
	if got := ebSourceItem(t, h); got != nil {
		t.Fatalf("listed: %+v", got)
	}
}

func TestEBridgeSource_AFailedEventCanBeTriedAgain(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: ebSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	ev := h.f.ImportEvent(fixture.ImportEvent{SourceID: ebSource, Status: model.ImportEventStatusFailed,
		Payload: `{"externalAccountId":"ACT-1","transaction":{"id":"T1","posted":1786968000,"amount":"-5.00","description":"Coffee"}}`})
	req := model.RetryImportEventRequest{EventId: ev}
	user := vo.MustParseId(userA)
	res, err := h.svc.RetryEvent(context.Background(), user, req)
	if err != nil || res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("reprocess = %+v, %v", res, err)
	}
	delete(f.targets, cityBank)
	if _, err := h.svc.RetryEvent(context.Background(), user, req); codeOf(err) != errs.CodeImportProviderUnsupported {
		t.Fatalf("with the bridge removed: %v", err)
	}
}

func TestEBridgeSource_TheOldRoutesRefuseIt(t *testing.T) {
	h, _ := ebridgeHarness(t, "l1")
	ctx, user := context.Background(), vo.MustParseId(userA)
	if _, err := h.svc.CreateSource(ctx, user, model.CreateImportSourceRequest{Provider: cityBank, Name: "X", CredentialCiphertext: "v1:a:b"}); err == nil {
		t.Error("create-source took it")
	}
	if _, err := h.svc.Sync(ctx, user, syncReq(func(r *model.SyncImportSourceRequest) { r.SourceId = ebSource })); codeOf(err) != errs.CodeImportProviderUnsupported {
		t.Errorf("sync-source: %v", err)
	}
	if _, err := h.svc.ListExternalAccounts(ctx, user, model.ListExternalAccountsRequest{SourceId: ebSource, AccessUrl: "https://a:b@c.example/"}); codeOf(err) != errs.CodeImportProviderUnsupported {
		t.Errorf("list-external-accounts: %v", err)
	}
	if _, err := h.svc.ClaimSetupToken(ctx, user, model.ClaimSetupTokenRequest{Provider: cityBank, SetupToken: "x"}); codeOf(err) != errs.CodeImportProviderUnsupported {
		t.Errorf("claim-setup-token: %v", err)
	}
}

func TestEBridgeSource_HoldsShowUnderItsName(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	link := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: ebSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	h.f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: link, ExternalID: "P1", Amount: "-3.00", Currency: "USD"})
	h.svc.SetReadableAccounts(&fakeReadable{ids: map[string][]string{userA: {acct1}}})
	names := func() (out []string) {
		for _, it := range must(h.svc.GetPendingTransactionList(context.Background(), vo.MustParseId(userA))).Items {
			out = append(out, it.SourceName)
		}
		return out
	}
	if got := names(); len(got) != 1 || got[0] != "Old Name" {
		t.Fatalf("names = %v", got)
	}
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.Service, e.Ready = model.EBridgeService{ID: "citybank"}, false })
	if got := names(); len(got) != 1 || got[0] != "Old Name" {
		t.Fatalf("names with an unread list = %v", got)
	}
	delete(f.targets, cityBank)
	if got := names(); len(got) != 0 {
		t.Fatalf("shown after the bridge was removed: %v", got)
	}
}

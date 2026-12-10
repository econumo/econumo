package imports_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const bridgeProvider = "bridge:example"

func bridgeHarness(t *testing.T) (*harness, *fakeProvider, string) {
	t.Helper()
	h := setup(t)
	h.f.ImportSource(fixture.ImportSource{ID: bankSource, UserID: userA, Provider: bridgeProvider, Name: "Example", CredentialCiphertext: "v1:iv:ct"})
	p := &fakeProvider{accounts: []model.ExternalAccount{{ID: "ACT-1", Name: "Checking", Currency: "USD", Balance: "10", OrgName: "Big Bank"}}, pendingAsked: true}
	enableBridge(h, p)
	link := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	return h, p, link
}

func enableBridge(h *harness, p *fakeProvider) {
	h.svc.EnableProvider(bridgeProvider, "Example", simplefin.Parser{})
	h.svc.RegisterProvider(bridgeProvider, p)
}

func pend(id, amount string, at *time.Time) model.ExternalPendingTransaction {
	return model.ExternalPendingTransaction{ExternalAccountID: "ACT-1", ID: id, Amount: amount, Payee: "Payee " + id, Description: "memo " + id, At: at}
}

func tp(t time.Time) *time.Time { return &t }

func runSync(t *testing.T, h *harness, over ...func(*model.SyncImportSourceRequest)) *model.SyncImportSourceResult {
	t.Helper()
	res, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq(over...))
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	return res
}

func storedPending(t *testing.T, h *harness, link string) map[string]model.ImportPendingTransaction {
	t.Helper()
	rows, err := h.repo.ListPendingByAccountLink(context.Background(), vo.MustParseId(link))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]model.ImportPendingTransaction{}
	for _, r := range rows {
		out[r.ExternalID] = r
	}
	return out
}

func wantPendingIDs(t *testing.T, h *harness, link string, want ...string) map[string]model.ImportPendingTransaction {
	t.Helper()
	got := storedPending(t, h, link)
	var ids []string
	for id := range got {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	sort.Strings(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("stored pending ids = %v, want %v", ids, want)
	}
	return got
}

func accountLink(t *testing.T, h *harness, link string) *model.ImportAccountLink {
	t.Helper()
	l, err := h.repo.GetAccountLink(context.Background(), vo.MustParseId(link))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func seedPending(h *harness, link, externalID string, at *time.Time, lastSeen time.Time) string {
	return h.f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: link, ExternalID: externalID, TransactedAt: at, FirstSeenAt: lastSeen, LastSeenAt: lastSeen})
}

func TestPendingSync_StoresRowsForActiveMapping(t *testing.T) {
	h, p, link := bridgeHarness(t)
	p.pending = []model.ExternalPendingTransaction{pend("H-1", "-4.50", tp(now.Add(-time.Hour))), pend("H-2", "-62.18", nil)}
	p.txs = []model.ExternalTransaction{extTx("ACT-1", "T1", "-12.50", 1755900000, "Coffee")}
	res := runSync(t, h)
	if res.PendingCount != 2 {
		t.Fatalf("pendingCount = %d, want 2", res.PendingCount)
	}
	r := res.Run
	if r.ImportedCount != 1 || r.MatchedCount != 0 || r.QueuedCount != 0 || r.SkippedCount != 0 || r.FailedCount != 0 || r.AmountsUpdatedCount != 0 {
		t.Fatalf("run = %+v, want only the booked row counted", r)
	}
	if len(h.txns.created) != 1 {
		t.Fatalf("created = %d transactions, want 1", len(h.txns.created))
	}
	rows := wantPendingIDs(t, h, link, "H-1", "H-2")
	for id, want := range map[string]string{"H-1": "-4.50", "H-2": "-62.18"} {
		got := rows[id]
		if got.Amount != want || got.Currency != "USD" || !got.FirstSeenAt.Equal(now) || !got.LastSeenAt.Equal(now) {
			t.Fatalf("%s = %+v", id, got)
		}
	}
	if rows["H-2"].TransactedAt != nil || rows["H-1"].TransactedAt == nil || !rows["H-1"].TransactedAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("times = %v / %v", rows["H-1"].TransactedAt, rows["H-2"].TransactedAt)
	}
	l := accountLink(t, h, link)
	if l.PendingCheckedAt == nil || !l.PendingCheckedAt.Equal(now) || l.PendingAppliedSeq != 1 {
		t.Fatalf("link checked %v seq %d", l.PendingCheckedAt, l.PendingAppliedSeq)
	}
}

type lockSpyRepo struct {
	imports.Repository
	calls int
}

func (r *lockSpyRepo) NextPendingFetchSeq(ctx context.Context, id vo.Id) (int64, error) {
	r.calls++
	return r.Repository.NextPendingFetchSeq(ctx, id)
}

func (r *lockSpyRepo) LockSourceForPending(ctx context.Context, id vo.Id) (*string, int64, error) {
	r.calls++
	return r.Repository.LockSourceForPending(ctx, id)
}

func (r *lockSpyRepo) KeyShareUser(ctx context.Context, id vo.Id) error {
	r.calls++
	return r.Repository.KeyShareUser(ctx, id)
}

func (r *lockSpyRepo) KeyShareAccount(ctx context.Context, id vo.Id) error {
	r.calls++
	return r.Repository.KeyShareAccount(ctx, id)
}

func (r *lockSpyRepo) LockAccountLink(ctx context.Context, id vo.Id) (*model.ImportAccountLink, error) {
	r.calls++
	return r.Repository.LockAccountLink(ctx, id)
}

func TestPendingSync_NotAskedWritesNothing(t *testing.T) {
	h, p := bankHarness(t)
	spy := &lockSpyRepo{Repository: h.repo}
	h.withRepo(spy)
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	link := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.pending = []model.ExternalPendingTransaction{pend("H-1", "-4.50", nil)}
	p.txs = []model.ExternalTransaction{extTx("ACT-1", "T1", "-12.50", 1755900000, "Coffee")}
	res := runSync(t, h)
	if res.PendingCount != 0 || res.Run.ImportedCount != 1 {
		t.Fatalf("res = %+v", res)
	}
	wantPendingIDs(t, h, link)
	if l := accountLink(t, h, link); l.PendingCheckedAt != nil || l.PendingAppliedSeq != 0 {
		t.Fatalf("link = %+v", l)
	}
	if _, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: bankSource, ExternalAccountId: "ACT-2", AccountId: acct1}); err != nil {
		t.Fatal(err)
	}
	if spy.calls != 0 {
		t.Fatalf("a SimpleFIN source took %d pending lock or fence calls", spy.calls)
	}
}

// The bridge guard, not the client, keeps SimpleFIN out: even an answer that
// says it was asked for holds stores nothing.
func TestPendingSync_SimpleFINAskedStillWritesNothing(t *testing.T) {
	h, p := bankHarness(t)
	spy := &lockSpyRepo{Repository: h.repo}
	h.withRepo(spy)
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	link := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.pendingAsked = true
	p.pending = []model.ExternalPendingTransaction{pend("H-1", "-4.50", nil)}
	if res := runSync(t, h); res.PendingCount != 0 {
		t.Fatalf("pendingCount = %d, want 0", res.PendingCount)
	}
	wantPendingIDs(t, h, link)
	if l := accountLink(t, h, link); l.PendingCheckedAt != nil || l.PendingAppliedSeq != 0 {
		t.Fatalf("link = %+v", l)
	}
	if spy.calls != 0 {
		t.Fatalf("a SimpleFIN source took %d pending lock or fence calls", spy.calls)
	}
}

func TestPendingSync_RemovalRule(t *testing.T) {
	h, p, link := bridgeHarness(t)
	jul1 := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	seedPending(h, link, "U", nil, now.Add(-24*time.Hour))
	seedPending(h, link, "START", tp(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)), now.Add(-24*time.Hour))
	seedPending(h, link, "END", tp(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)), now.Add(-24*time.Hour))
	seedPending(h, link, "OLD", tp(jul1), time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC))
	seedPending(h, link, "EDGE", tp(jul1), now.Add(-14*24*time.Hour))
	seedPending(h, link, "KEEP", tp(jul1), time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC))
	// Ten days before the request's start, seen yesterday: a complete view
	// is the bank's whole list, so the date does not keep it.
	seedPending(h, link, "BEFORE", tp(time.Date(2026, 7, 22, 0, 0, 0, 0, time.UTC)), now.Add(-24*time.Hour))
	ancientSeen := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	seedPending(h, link, "ANCIENT", tp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), ancientSeen)
	before := storedPending(t, h, link)["ANCIENT"]
	p.pending = []model.ExternalPendingTransaction{pend("ANCIENT", "-1.00", tp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))), pend("NEW", "-2.00", nil)}
	res := runSync(t, h)
	rows := wantPendingIDs(t, h, link, "ANCIENT", "NEW")
	if a := rows["ANCIENT"]; a.ID != before.ID || !a.FirstSeenAt.Equal(ancientSeen) || !a.LastSeenAt.Equal(now) {
		t.Fatalf("ANCIENT = %+v, want id %s first seen %v last seen %v", a, before.ID, ancientSeen, now)
	}
	if l := accountLink(t, h, link); l.PendingCheckedAt == nil || !l.PendingCheckedAt.Equal(now) {
		t.Fatalf("checked at = %v", l.PendingCheckedAt)
	}
	if res.PendingCount != 2 {
		t.Fatalf("pendingCount = %d, want 2", res.PendingCount)
	}
}

func TestPendingSync_IncompleteViewsUpsertAndExpire(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(p *fakeProvider)
		over []func(*model.SyncImportSourceRequest)
	}{
		{name: "errors reported", prep: func(p *fakeProvider) { p.errorsReported = true }},
		{name: "historical range", prep: func(*fakeProvider) {}, over: []func(*model.SyncImportSourceRequest){func(r *model.SyncImportSourceRequest) { r.EndDate = "2026-08-10" }}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, p, link := bridgeHarness(t)
			seen := now.Add(-20 * 24 * time.Hour)
			seedPending(h, link, "U", nil, seen)
			seedPending(h, link, "IN", tp(time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)), seen)
			seedPending(h, link, "OLD", tp(time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)), time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC))
			seedPending(h, link, "SEEN15", nil, now.Add(-15*24*time.Hour))
			seedPending(h, link, "SEEN14", nil, now.Add(-14*24*time.Hour))
			seedPending(h, link, "SEEN13", tp(time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)), now.Add(-13*24*time.Hour))
			seedPending(h, link, "FRESH", nil, now.Add(-time.Hour))
			before := storedPending(t, h, link)["IN"]
			tc.prep(p)
			p.pending = []model.ExternalPendingTransaction{pend("NEW", "-1.00", nil), pend("IN", "-5.00", tp(time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)))}
			res := runSync(t, h, tc.over...)
			// Unreported and last seen more than 14 days ago goes; exactly 14
			// days and anything fresher stays.
			rows := wantPendingIDs(t, h, link, "IN", "NEW", "SEEN14", "SEEN13", "FRESH")
			if in := rows["IN"]; in.Amount != "-5.00" || !in.LastSeenAt.Equal(now) || in.ID != before.ID || !in.FirstSeenAt.Equal(seen) {
				t.Fatalf("IN = %+v", in)
			}
			l := accountLink(t, h, link)
			if l.PendingCheckedAt != nil || l.PendingAppliedSeq != 1 {
				t.Fatalf("link checked %v seq %d", l.PendingCheckedAt, l.PendingAppliedSeq)
			}
			if res.PendingCount != 5 {
				t.Fatalf("pendingCount = %d, want 5", res.PendingCount)
			}
		})
	}
}

func TestPendingSync_ReconnectDuringFetchWritesNothing(t *testing.T) {
	h, p, link := bridgeHarness(t)
	seedPending(h, link, "OLD1", nil, now.Add(-time.Hour))
	checked := now.Add(-time.Hour)
	h.f.ImportAccountLinkPendingState(link, 0, &checked)
	p.onFetch = func() {
		if err := h.repo.ReconnectSource(context.Background(), vo.MustParseId(bankSource), "Example", "v1:new", now); err != nil {
			t.Errorf("reconnect: %v", err)
		}
	}
	p.pending = []model.ExternalPendingTransaction{pend("NEW", "-1.00", nil)}
	p.txs = []model.ExternalTransaction{extTx("ACT-1", "T1", "-12.50", 1755900000, "Coffee")}
	res := runSync(t, h)
	wantPendingIDs(t, h, link, "OLD1")
	if l := accountLink(t, h, link); l.PendingCheckedAt == nil || !l.PendingCheckedAt.Equal(checked) || l.PendingAppliedSeq != 0 {
		t.Fatalf("link checked %v seq %d", l.PendingCheckedAt, l.PendingAppliedSeq)
	}
	if res.Run.ImportedCount != 1 || res.PendingCount != 0 {
		t.Fatalf("res = %+v", res)
	}
}

// reversedSyncs runs sync A whose fetch, on its first call only, runs sync B
// to completion before A's answer comes back.
func reversedSyncs(t *testing.T, h *harness, p *fakeProvider, a, b []model.ExternalPendingTransaction, aErrors, bErrors bool) (resA, resB *model.SyncImportSourceResult) {
	t.Helper()
	calls := 0
	p.onFetch = func() {
		calls++
		if calls != 1 {
			return
		}
		p.pending, p.errorsReported = b, bErrors
		p.txs = []model.ExternalTransaction{extTx("ACT-1", "TB", "-2.50", 1755900000, "Bakery")}
		resB = runSync(t, h)
		p.pending, p.errorsReported = a, aErrors
		p.txs = []model.ExternalTransaction{extTx("ACT-1", "TA", "-12.50", 1755900000, "Coffee")}
	}
	resA = runSync(t, h)
	return resA, resB
}

func TestPendingSync_ReversedCompletion(t *testing.T) {
	h, p, link := bridgeHarness(t)
	seedPending(h, link, "OLD1", nil, now.Add(-time.Hour))
	resA, resB := reversedSyncs(t, h, p, []model.ExternalPendingTransaction{pend("A1", "-1.00", nil)}, []model.ExternalPendingTransaction{pend("B1", "-2.00", nil)}, false, false)
	wantPendingIDs(t, h, link, "B1")
	if l := accountLink(t, h, link); l.PendingAppliedSeq != 2 {
		t.Fatalf("applied seq = %d, want 2", l.PendingAppliedSeq)
	}
	if resA.PendingCount != 0 || resB.PendingCount != 1 {
		t.Fatalf("pendingCount A %d B %d, want 0 and 1", resA.PendingCount, resB.PendingCount)
	}
	if resA.Run.ImportedCount != 1 || resB.Run.ImportedCount != 1 {
		t.Fatalf("runs A %+v B %+v, want each booked row imported", resA.Run, resB.Run)
	}
}

func TestPendingSync_ReversedCompletionWarningOnly(t *testing.T) {
	h, p, link := bridgeHarness(t)
	seedPending(h, link, "OLD1", nil, now.Add(-time.Hour))
	resA, resB := reversedSyncs(t, h, p, []model.ExternalPendingTransaction{pend("A1", "-1.00", nil)}, []model.ExternalPendingTransaction{pend("B1", "-2.00", nil)}, false, true)
	wantPendingIDs(t, h, link, "OLD1", "B1")
	if l := accountLink(t, h, link); l.PendingAppliedSeq != 2 || l.PendingCheckedAt != nil {
		t.Fatalf("link checked %v seq %d", l.PendingCheckedAt, l.PendingAppliedSeq)
	}
	if resA.PendingCount != 0 || resB.PendingCount != 2 {
		t.Fatalf("pendingCount A %d B %d, want 0 and 2", resA.PendingCount, resB.PendingCount)
	}
}

func TestPendingSync_RemapDuringFetch(t *testing.T) {
	h, p, link := bridgeHarness(t)
	h.accounts.shared = true
	seedPending(h, link, "OLD1", nil, now.Add(-time.Hour))
	p.onFetch = func() {
		if _, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: bankSource, ExternalAccountId: "ACT-1", AccountId: acctB}); err != nil {
			t.Errorf("remap: %v", err)
		}
	}
	p.pending = []model.ExternalPendingTransaction{pend("NEW", "-1.00", nil)}
	res := runSync(t, h)
	l := accountLink(t, h, link)
	if l.AccountID == nil || l.AccountID.String() != acctB || l.PendingAppliedSeq != 1 {
		t.Fatalf("link = %+v", l)
	}
	wantPendingIDs(t, h, link)
	if res.PendingCount != 0 {
		t.Fatalf("pendingCount = %d", res.PendingCount)
	}
}

func TestPendingSync_UnlinkRelinkDuringFetch(t *testing.T) {
	h, p, link := bridgeHarness(t)
	seedPending(h, link, "OLD1", nil, now.Add(-time.Hour))
	ctx := context.Background()
	p.onFetch = func() {
		p.onFetch = nil
		if _, err := h.svc.UnlinkAccount(ctx, vo.MustParseId(userA), model.ImportAccountActionRequest{SourceId: bankSource, ExternalAccountId: "ACT-1"}); err != nil {
			t.Errorf("unlink: %v", err)
		}
		if _, err := h.svc.LinkAccount(ctx, vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: bankSource, ExternalAccountId: "ACT-1", AccountId: acct1}); err != nil {
			t.Errorf("relink: %v", err)
		}
	}
	p.pending = []model.ExternalPendingTransaction{pend("NEW", "-1.00", nil)}
	res := runSync(t, h)
	links, err := h.repo.ListAccountLinksBySource(ctx, vo.MustParseId(bankSource))
	if err != nil || len(links) != 1 || links[0].ID.String() == link {
		t.Fatalf("links = %+v, %v", links, err)
	}
	relinked := links[0].ID.String()
	wantPendingIDs(t, h, relinked)
	if links[0].PendingAppliedSeq != 1 || res.PendingCount != 0 {
		t.Fatalf("applied seq %d pendingCount %d, want 1 and 0", links[0].PendingAppliedSeq, res.PendingCount)
	}
	res = runSync(t, h)
	wantPendingIDs(t, h, relinked, "NEW")
	if res.PendingCount != 1 || accountLink(t, h, relinked).PendingAppliedSeq != 2 {
		t.Fatalf("second sync pendingCount %d", res.PendingCount)
	}
}

func TestPendingSync_BridgeErrorsWithoutWarnings(t *testing.T) {
	h, p, link := bridgeHarness(t)
	p.errorsReported = true
	p.pending = []model.ExternalPendingTransaction{pend("H-1", "-4.50", nil)}
	res := runSync(t, h)
	if res.Run.Status != model.ImportRunStatusPartial || len(res.Run.Errors) != 1 || res.Run.Errors[0].Message != "The bridge reported a problem with this sync" || res.Run.Errors[0].ExternalAccountId != "" {
		t.Fatalf("run = %+v", res.Run)
	}
	wantPendingIDs(t, h, link, "H-1")
	if res.PendingCount != 1 {
		t.Fatalf("pendingCount = %d", res.PendingCount)
	}
	// readable warnings already say so
	p.warnings = []string{"Connection may need attention"}
	res = runSync(t, h)
	if len(res.Run.Errors) != 1 || res.Run.Errors[0].Message != p.warnings[0] {
		t.Fatalf("run = %+v", res.Run)
	}
}

func TestPendingSync_AppliedSeqSkips(t *testing.T) {
	h, p, link := bridgeHarness(t)
	h.f.ImportSourcePendingFetchSeq(bankSource, 4)
	h.f.ImportAccountLinkPendingState(link, 9, nil)
	seedPending(h, link, "OLD1", nil, now.Add(-time.Hour))
	p.pending = []model.ExternalPendingTransaction{pend("NEW", "-1.00", nil)}
	if res := runSync(t, h); res.PendingCount != 0 {
		t.Fatalf("pendingCount = %d", res.PendingCount)
	}
	wantPendingIDs(t, h, link, "OLD1")
	if l := accountLink(t, h, link); l.PendingAppliedSeq != 9 || l.PendingCheckedAt != nil {
		t.Fatalf("link = %+v", l)
	}
	h.f.ImportAccountLinkPendingState(link, 5, nil)
	if res := runSync(t, h); res.PendingCount != 1 {
		t.Fatalf("pendingCount = %d", res.PendingCount)
	}
	wantPendingIDs(t, h, link, "NEW")
	if l := accountLink(t, h, link); l.PendingAppliedSeq != 6 {
		t.Fatalf("applied seq = %d, want 6", l.PendingAppliedSeq)
	}
}

func TestPendingSync_FailedFetchOrMissingAccountChangesNothing(t *testing.T) {
	h, p, link := bridgeHarness(t)
	seedPending(h, link, "OLD1", nil, now.Add(-time.Hour))
	checked := now.Add(-time.Hour)
	h.f.ImportAccountLinkPendingState(link, 0, &checked)
	wantUnchanged := func() {
		t.Helper()
		wantPendingIDs(t, h, link, "OLD1")
		if l := accountLink(t, h, link); l.PendingCheckedAt == nil || !l.PendingCheckedAt.Equal(checked) || l.PendingAppliedSeq != 0 {
			t.Fatalf("link checked %v seq %d", l.PendingCheckedAt, l.PendingAppliedSeq)
		}
	}
	p.err = imports.ErrProviderUnavailable
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err == nil {
		t.Fatal("sync succeeded, want the provider error")
	}
	wantUnchanged()
	p.err = nil
	p.accounts = []model.ExternalAccount{{ID: "ACT-2", Name: "Savings", Currency: "USD"}}
	p.pending = []model.ExternalPendingTransaction{{ExternalAccountID: "ACT-2", ID: "X", Amount: "-1"}}
	if res := runSync(t, h); res.PendingCount != 0 {
		t.Fatalf("pendingCount = %d", res.PendingCount)
	}
	wantUnchanged()
}

func TestPendingSync_InactiveMappingClears(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(t *testing.T, h *harness, link string)
	}{
		{name: "account deleted", prep: func(_ *testing.T, h *harness, _ string) { h.accounts.deleted = true }},
		{name: "no write access", prep: func(t *testing.T, h *harness, link string) {
			h.db.Exec(t, h.db.Rebind(`UPDATE import_account_links SET account_id = ? WHERE id = ?`), acctB, link)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, p, link := bridgeHarness(t)
			seedPending(h, link, "OLD1", nil, now.Add(-time.Hour))
			checked := now.Add(-time.Hour)
			h.f.ImportAccountLinkPendingState(link, 0, &checked)
			tc.prep(t, h, link)
			p.pending = []model.ExternalPendingTransaction{pend("NEW", "-1.00", nil)}
			res := runSync(t, h)
			wantPendingIDs(t, h, link)
			if l := accountLink(t, h, link); l.PendingCheckedAt != nil || l.PendingAppliedSeq != 1 {
				t.Fatalf("link checked %v seq %d", l.PendingCheckedAt, l.PendingAppliedSeq)
			}
			if res.PendingCount != 0 {
				t.Fatalf("pendingCount = %d", res.PendingCount)
			}
		})
	}
}

func TestPendingSync_ActivityErrorKeepsRows(t *testing.T) {
	h, p, link := bridgeHarness(t)
	seedPending(h, link, "OLD1", nil, now.Add(-time.Hour))
	h.accounts.deletedErr = errors.New("database is gone")
	p.pending = []model.ExternalPendingTransaction{pend("NEW", "-1.00", nil)}
	res := runSync(t, h)
	if res.Run.Status != model.ImportRunStatusPartial || len(res.Run.Errors) != 1 || res.Run.Errors[0].ExternalAccountId != "ACT-1" {
		t.Fatalf("run = %+v", res.Run)
	}
	wantPendingIDs(t, h, link, "OLD1")
	if res.PendingCount != 0 {
		t.Fatalf("pendingCount = %d", res.PendingCount)
	}
}

func TestPendingSync_CapAt200(t *testing.T) {
	h, p, link := bridgeHarness(t)
	base := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	for i := range 205 {
		p.pending = append(p.pending, pend(fmt.Sprintf("P-%03d", i), "-1.00", tp(base.Add(time.Duration(i)*time.Minute))))
	}
	p.pending = append(p.pending, pend("U-1", "-1.00", nil), pend("U-2", "-1.00", nil))
	// Sorted: U-1, U-2, P-204 .. P-010 (195 rows), then at P-009's minute
	// P-009, T-a, T-b, T-c: the 200th row is T-b.
	tied := base.Add(9 * time.Minute)
	p.pending = append(p.pending, pend("T-c", "-1.00", tp(tied)), pend("T-a", "-1.00", tp(tied)), pend("T-b", "-1.00", tp(tied)))
	res := runSync(t, h)
	rows := storedPending(t, h, link)
	if len(rows) != 200 || res.PendingCount != 200 {
		t.Fatalf("stored %d, pendingCount %d; want 200", len(rows), res.PendingCount)
	}
	for _, id := range []string{"U-1", "U-2", "P-204", "P-010", "P-009", "T-a", "T-b"} {
		if _, ok := rows[id]; !ok {
			t.Errorf("%s dropped, want kept", id)
		}
	}
	for _, id := range []string{"T-c", "P-008", "P-000"} {
		if _, ok := rows[id]; ok {
			t.Errorf("%s kept, want dropped", id)
		}
	}
}

type failUpsertRepo struct {
	imports.Repository
	link vo.Id
}

func (r *failUpsertRepo) UpsertPendingTransaction(ctx context.Context, p *model.ImportPendingTransaction) error {
	if p.AccountLinkID == r.link {
		return errors.New("upsert failed")
	}
	return r.Repository.UpsertPendingTransaction(ctx, p)
}

func TestPendingSync_RollbackDropsCountOnlyForThatAccount(t *testing.T) {
	h, p, link1 := bridgeHarness(t)
	link2 := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-2", AccountID: acct1})
	h.withRepo(&failUpsertRepo{Repository: h.repo, link: vo.MustParseId(link2)})
	enableBridge(h, p)
	p.accounts = append(p.accounts, model.ExternalAccount{ID: "ACT-2", Name: "Savings", Currency: "USD"})
	p.pending = []model.ExternalPendingTransaction{pend("H-1", "-1.00", nil), {ExternalAccountID: "ACT-2", ID: "H-2", Amount: "-2.00"}}
	p.txs = []model.ExternalTransaction{extTx("ACT-1", "T1", "-1", 1755900000, "one"), extTx("ACT-2", "T2", "-2", 1755900100, "two")}
	res := runSync(t, h)
	if res.Run.Status != model.ImportRunStatusPartial || res.Run.ImportedCount != 1 || len(res.Run.Errors) != 1 || res.Run.Errors[0].ExternalAccountId != "ACT-2" {
		t.Fatalf("run = %+v", res.Run)
	}
	wantPendingIDs(t, h, link1, "H-1")
	wantPendingIDs(t, h, link2)
	if res.PendingCount != 1 {
		t.Fatalf("pendingCount = %d, want 1", res.PendingCount)
	}
	if n := rowCount(t, h, `SELECT COUNT(*) FROM transactions WHERE account_id = ?`, acct1); n != 1 {
		t.Fatalf("transactions = %d, want ACT-2's booked row rolled back", n)
	}
	if l := accountLink(t, h, link2); l.PendingAppliedSeq != 0 {
		t.Fatalf("ACT-2 applied seq = %d, want the rolled back 0", l.PendingAppliedSeq)
	}
}

func TestPendingSync_HoldThenSettlement(t *testing.T) {
	for _, bookedID := range []string{"H-1", "B-1"} {
		t.Run(bookedID, func(t *testing.T) {
			h, p, link := bridgeHarness(t)
			p.pending = []model.ExternalPendingTransaction{pend("H-1", "-4.50", tp(now))}
			res := runSync(t, h)
			r := res.Run
			if res.PendingCount != 1 || r.ImportedCount != 0 || r.MatchedCount != 0 || r.QueuedCount != 0 || r.SkippedCount != 0 || r.FailedCount != 0 || r.AmountsUpdatedCount != 0 || len(h.txns.created) != 0 {
				t.Fatalf("hold sync = %+v, created %d", res, len(h.txns.created))
			}
			wantPendingIDs(t, h, link, "H-1")
			p.pending = nil
			p.txs = []model.ExternalTransaction{extTx("ACT-1", bookedID, "-4.50", now.Unix(), "Coffee")}
			for range 2 {
				res = runSync(t, h)
				wantPendingIDs(t, h, link)
				if res.PendingCount != 0 {
					t.Fatalf("pendingCount = %d", res.PendingCount)
				}
				if n := rowCount(t, h, `SELECT COUNT(*) FROM transactions WHERE account_id = ?`, acct1); n != 1 {
					t.Fatalf("transactions = %d, want exactly one booked", n)
				}
			}
		})
	}
}

func TestPendingCleanup_MappingChanges(t *testing.T) {
	ctx := context.Background()
	uid := vo.MustParseId(userA)
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, h *harness) error
	}{
		{name: "remap", change: func(t *testing.T, h *harness) error {
			h.accounts.shared = true
			_, err := h.svc.LinkAccount(ctx, uid, model.LinkImportAccountRequest{SourceId: bankSource, ExternalAccountId: "ACT-1", AccountId: acctB})
			return err
		}},
		{name: "ignore", change: func(t *testing.T, h *harness) error {
			_, err := h.svc.IgnoreAccount(ctx, uid, model.ImportAccountActionRequest{SourceId: bankSource, ExternalAccountId: "ACT-1"})
			return err
		}},
		{name: "unlink", change: func(t *testing.T, h *harness) error {
			_, err := h.svc.UnlinkAccount(ctx, uid, model.ImportAccountActionRequest{SourceId: bankSource, ExternalAccountId: "ACT-1"})
			return err
		}},
		{name: "reconnect", change: func(t *testing.T, h *harness) error {
			_, err := h.svc.CreateSource(ctx, uid, model.CreateImportSourceRequest{Provider: bridgeProvider, Name: "Example", CredentialCiphertext: "v1:new"})
			return err
		}},
		{name: "disconnect", change: func(t *testing.T, h *harness) error {
			_, err := h.svc.DeleteSource(ctx, uid, model.DeleteImportSourceRequest{Id: bankSource})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, link := bridgeHarness(t)
			link2 := h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-2", AccountID: acct1})
			checked := now.Add(-time.Hour)
			for _, l := range []string{link, link2} {
				seedPending(h, l, "OLD1", nil, checked)
				h.f.ImportAccountLinkPendingState(l, 0, &checked)
			}
			if err := tc.change(t, h); err != nil {
				t.Fatal(err)
			}
			if n := rowCount(t, h, `SELECT COUNT(*) FROM import_pending_transactions WHERE account_link_id = ?`, link); n != 0 {
				t.Fatalf("ACT-1 holds = %d, want 0", n)
			}
			if n := rowCount(t, h, `SELECT COUNT(*) FROM import_account_links WHERE id = ? AND pending_checked_at IS NOT NULL`, link); n != 0 {
				t.Fatal("ACT-1 keeps its checked-at")
			}
			want := 0
			if tc.name != "reconnect" && tc.name != "disconnect" {
				want = 1
			}
			if n := rowCount(t, h, `SELECT COUNT(*) FROM import_pending_transactions WHERE account_link_id = ?`, link2); n != want {
				t.Fatalf("ACT-2 holds = %d, want %d", n, want)
			}
			if n := rowCount(t, h, `SELECT COUNT(*) FROM import_account_links WHERE id = ? AND pending_checked_at IS NOT NULL`, link2); n != want {
				t.Fatalf("ACT-2 checked-at rows = %d, want %d", n, want)
			}
		})
	}
}

// Ignoring takes the source's current fetch number, so no fetch sent before
// it can write holds onto the link afterwards.
func TestPendingCleanup_IgnoreTakesFetchNumber(t *testing.T) {
	ctx := context.Background()
	h, _, link := bridgeHarness(t)
	h.f.ImportSourcePendingFetchSeq(bankSource, 7)
	for _, ext := range []string{"ACT-1", "ACT-3"} {
		if _, err := h.svc.IgnoreAccount(ctx, vo.MustParseId(userA), model.ImportAccountActionRequest{SourceId: bankSource, ExternalAccountId: ext}); err != nil {
			t.Fatal(err)
		}
	}
	if l := accountLink(t, h, link); l.PendingAppliedSeq != 7 {
		t.Fatalf("existing link applied seq = %d, want 7", l.PendingAppliedSeq)
	}
	if n := rowCount(t, h, `SELECT COUNT(*) FROM import_account_links WHERE source_id = ? AND external_account_id = 'ACT-3' AND pending_applied_seq = 7`, bankSource); n != 1 {
		t.Fatal("the new ignored link did not take the fetch number")
	}
}

func rowCount(t *testing.T, h *harness, query string, args ...any) int {
	t.Helper()
	var n int
	if err := h.db.Raw.QueryRowContext(context.Background(), h.db.Rebind(query), args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPendingSync_SwitchTurnedOffDuringFetchHidesCount(t *testing.T) {
	h, p, link := bridgeHarness(t)
	p.pending = []model.ExternalPendingTransaction{pend("H-1", "-4.50", nil)}
	p.onFetch = func() {
		if _, err := h.db.Raw.ExecContext(context.Background(), h.db.Rebind(`UPDATE import_sources SET pending_enabled = ? WHERE id = ?`), false, bankSource); err != nil {
			t.Fatal(err)
		}
	}
	if res := runSync(t, h); res.PendingCount != 0 {
		t.Fatalf("pendingCount = %d, want 0", res.PendingCount)
	}
	wantPendingIDs(t, h, link, "H-1")
}

func TestPendingSync_NULCurrencyStoresNoHolds(t *testing.T) {
	h, p, link := bridgeHarness(t)
	p.accounts[0].Currency = "US\x00D"
	p.pending = []model.ExternalPendingTransaction{pend("H-1", "-4.50", nil)}
	if res := runSync(t, h); res.PendingCount != 0 || len(res.Run.Errors) != 0 {
		t.Fatalf("pendingCount = %d, errors = %v; want none", res.PendingCount, res.Run.Errors)
	}
	wantPendingIDs(t, h, link)
}

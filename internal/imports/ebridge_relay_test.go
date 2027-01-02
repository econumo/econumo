package imports_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const ebSession = "Jx0vYQ1m5sT8uW2zB4cD6e"

func callReq(over ...func(*model.CallBridgeRequest)) model.CallBridgeRequest {
	r := model.CallBridgeRequest{SourceId: ebSource, ConnectionId: ebSource + ".0", Session: ebSession,
		StartDate: "2026-08-01", EndDate: "2026-08-20", Interactive: true}
	for _, f := range over {
		f(&r)
	}
	return r
}

func balances(r *model.CallBridgeRequest) { r.BalancesOnly, r.StartDate, r.EndDate = true, "", "" }

// bankAnswer is one account with one booked row and one hold.
func bankAnswer(fetchedAt time.Time, holds ...string) imports.EBridgeAnswer {
	row := json.RawMessage(`{"id":"T1","posted":1786968000,"amount":"-5.00","description":"Coffee"}`)
	res := &imports.FetchResult{PendingAsked: true,
		Accounts:     []model.ExternalAccount{{ID: "ACT-1", Name: "Checking", Currency: "USD", Balance: "10"}},
		Transactions: []model.ExternalTransaction{{ExternalAccountID: "ACT-1", ID: "T1", Posted: 1786968000, Amount: "-5.00", Raw: row}},
	}
	for _, id := range holds {
		res.Pending = append(res.Pending, pend(id, "-1.00", nil))
	}
	return imports.EBridgeAnswer{Accounts: res, FetchedAt: fetchedAt}
}

func (f *fakeEBridges) answers(a ...imports.EBridgeAnswer) {
	n := 0
	f.answer = func(context.Context, imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
		out := a[min(n, len(a)-1)]
		n++
		return out, nil
	}
}

func relay(t *testing.T, h *harness, over ...func(*model.CallBridgeRequest)) *model.CallBridgeResult {
	t.Helper()
	res, err := h.svc.CallBridge(context.Background(), vo.MustParseId(userA), callReq(over...))
	if err != nil {
		t.Fatalf("call-bridge: %v", err)
	}
	return res
}

func ebRow(t *testing.T, h *harness) *model.ImportSource {
	t.Helper()
	return must(h.repo.GetSource(context.Background(), vo.MustParseId(ebSource)))
}

func ebRuns(t *testing.T, h *harness) []model.ImportRun {
	t.Helper()
	id := vo.MustParseId(ebSource)
	return must(h.repo.ListRunsByUser(context.Background(), vo.MustParseId(userA), &id, 50))
}

func mapped(h *harness) string {
	return h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: ebSource, ExternalAccountID: "ACT-1", AccountID: acct1})
}

func TestStartBridgeConnection(t *testing.T) {
	h := setup(t)
	f := newFakeEBridges()
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.AnswerKey = "key" })
	h.svc.SetEBridges(f, simplefin.Parser{}, ebCallback)
	ctx, user := context.Background(), vo.MustParseId(userA)
	if _, err := h.svc.StartBridgeConnection(ctx, user, model.StartBridgeConnectionRequest{Provider: cityBank}); codeOf(err) != errs.CodeImportCredentialKeyRequired {
		t.Fatalf("without a passphrase: %v", err)
	}
	h.withKeyPair(t)
	start := func(p string) (*model.StartBridgeConnectionResult, error) {
		return h.svc.StartBridgeConnection(ctx, user, model.StartBridgeConnectionRequest{Provider: p})
	}
	first := must(start(cityBank))
	if first.AnswerKey != "key" || first.ConnectionId != first.SourceId+".0" || len(f.refreshed) != 1 {
		t.Fatalf("start = %+v, refreshed %v", first, f.refreshed)
	}
	on := func(user, provider, source string) (*model.StartBridgeConnectionResult, error) {
		return h.svc.StartBridgeConnection(ctx, vo.MustParseId(user), model.StartBridgeConnectionRequest{Provider: provider, SourceId: source})
	}
	if again := must(on(userA, cityBank, first.SourceId)); *again != *first {
		t.Fatalf("again = %+v, want the same source %+v", again, first)
	}
	if other := must(start(cityBank)); other.SourceId == first.SourceId {
		t.Fatal("a second login at the same bank needs a source of its own")
	}
	if _, err := on(userB, cityBank, first.SourceId); err == nil {
		t.Fatal("went on with somebody else's source")
	}
	f.targets["ebridge:example:second"] = f.targets[cityBank]
	if _, err := on(userA, "ebridge:example:second", first.SourceId); err == nil {
		t.Fatal("went on with a source of another service")
	}
	delete(f.targets, "ebridge:example:second")
	src := must(h.repo.GetSource(ctx, vo.MustParseId(first.SourceId)))
	if src.Connected || src.Name != "City Bank" || src.Provider != cityBank || !src.PendingEnabled {
		t.Fatalf("source = %+v", src)
	}
	if n := len(must(h.svc.GetSourceList(ctx, user)).Items); n != 1 {
		t.Fatalf("an unfinished sign-in is listed: %d items", n)
	}
	for _, p := range []string{"simplefin", "bridge:example", "ebridge:example:other", "ebridge:x"} {
		if _, err := start(p); codeOf(err) != errs.CodeImportProviderUnsupported {
			t.Errorf("%s: %v", p, err)
		}
	}
	for name, change := range map[string]func(*imports.EBridgeTarget){
		"down":     func(e *imports.EBridgeTarget) { e.Ready = false },
		"lost key": func(e *imports.EBridgeTarget) { e.Ready, e.KeyMissing = true, true },
	} {
		f.set(cityBank, change)
		if _, err := start(cityBank); codeOf(err) != errs.CodeImportProviderUnavailable {
			t.Errorf("%s: %v", name, err)
		}
	}
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.KeyMissing, e.Service.NeedsNewer = false, true })
	if _, err := start(cityBank); codeOf(err) != errs.CodeImportProviderUnsupported {
		t.Errorf("needs a newer Econumo: %v", err)
	}
}

func TestCallBridge_RefusedBeforeTheBridgeIsAsked(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	f.answers(bankAnswer(time.Time{}))
	ctx := context.Background()
	h.f.ImportSource(fixture.ImportSource{ID: bankSource, UserID: userA, Provider: model.ImportProviderSimpleFIN, Name: "Bank"})
	for name, tc := range map[string]struct {
		user string
		over func(*model.CallBridgeRequest)
		code string
	}{
		"another provider's source": {userA, func(r *model.CallBridgeRequest) { r.SourceId, r.ConnectionId = bankSource, bankSource+".0" }, errs.CodeImportProviderUnsupported},
		"an ended connection":       {userA, func(r *model.CallBridgeRequest) { r.ConnectionId = ebSource + ".1" }, errs.CodeImportBridgeConnectionEnded},
		"another connection":        {userA, func(r *model.CallBridgeRequest) { r.ConnectionId = bankSource + ".0" }, errs.CodeImportBridgeConnectionEnded},
		"over 400 days":             {userA, func(r *model.CallBridgeRequest) { r.StartDate = "2025-07-01" }, errs.CodeImportSyncRangeInvalid},
		"a period backwards":        {userA, func(r *model.CallBridgeRequest) { r.StartDate = "2026-08-21" }, errs.CodeImportSyncRangeInvalid},
	} {
		if _, err := h.svc.CallBridge(ctx, vo.MustParseId(tc.user), callReq(tc.over)); codeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := h.svc.CallBridge(ctx, vo.MustParseId(userB), callReq()); err == nil {
		t.Error("a foreign source was relayed")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Errorf("a foreign source: %v", err)
	}
	delete(f.targets, cityBank)
	if _, err := h.svc.CallBridge(ctx, vo.MustParseId(userA), callReq()); codeOf(err) != errs.CodeImportProviderUnsupported {
		t.Errorf("a removed service: %v", err)
	}
	if len(f.calls) != 0 || len(ebRuns(t, h)) != 0 {
		t.Fatalf("%d calls reached the bridge, %d runs", len(f.calls), len(ebRuns(t, h)))
	}
}

func TestCallBridge_WhatTheBridgeIsSent(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	f.answers(imports.EBridgeAnswer{Ask: &model.EBridgeQuestion{ID: "q1", Text: "Wait"}})
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	ctx := reqctx.WithLanguage(reqctx.WithLocation(context.Background(), kyiv), "uk")
	connection := "v1.secret"
	store(t, h, connection)
	send := func(over ...func(*model.CallBridgeRequest)) imports.EBridgeRequest {
		t.Helper()
		if _, err := h.svc.CallBridge(ctx, vo.MustParseId(userA), callReq(over...)); err != nil {
			t.Fatal(err)
		}
		return f.calls[len(f.calls)-1]
	}
	got := send(func(r *model.CallBridgeRequest) {
		r.Connection, r.Revision, r.Ask, r.Answers = &connection, 1, "q0", map[string]string{"code": "004217"}
	})
	want := imports.EBridgeRequest{
		ConnectionID: ebSource + ".0", Connection: &connection, Session: ebSession, Interactive: true,
		Start: time.Date(2026, 8, 1, 0, 0, 0, 0, kyiv), End: time.Date(2026, 8, 21, 0, 0, 0, 0, kyiv),
		Language: "uk", Timezone: "Europe/Kyiv", CallbackURL: ebCallback, Ask: "q0", Answers: map[string]string{"code": "004217"},
	}
	if !got.Start.Equal(want.Start) || !got.End.Equal(want.End) {
		t.Fatalf("period = %v to %v", got.Start, got.End)
	}
	got.Start, got.End = want.Start, want.End
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sent %+v\nwant %+v", got, want)
	}
	if got := send(balances); !got.BalancesOnly || !got.Start.IsZero() || !got.End.IsZero() || got.Answers != nil {
		t.Fatalf("balances only = %+v", got)
	}
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.Service.MaxDays = 7 })
	if got := send(); !got.Start.Equal(time.Date(2026, 8, 14, 0, 0, 0, 0, kyiv)) {
		t.Fatalf("with max_days 7 the period starts %v", got.Start)
	}
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.Service.MaxDays = 0 })
	if got := send(func(r *model.CallBridgeRequest) { r.StartDate = "2025-07-16" }); got.End.Sub(got.Start) > 400*24*time.Hour+time.Hour {
		t.Fatalf("a bridge was asked for %v", got.End.Sub(got.Start))
	}
}

func TestCallBridge_AccountsArriveFromASignIn(t *testing.T) {
	h, f := ebridgeHarness(t, "")
	link := mapped(h)
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.AnswerKey = "key" })
	a := bankAnswer(time.Time{})
	a.Connection = "v1.new"
	f.answers(a)
	res := relay(t, h, balances)
	if res.Kind != "accounts" || res.Connection != "v1.new" || res.AnswerKey != "key" || res.Run != nil || len(res.Accounts) != 1 ||
		res.Accounts[0].AccountId != acct1 || res.Ask != nil || res.Error != "" {
		t.Fatalf("answer = %+v", res)
	}
	if s := ebRow(t, h); s.LoginID != ebSource+".0" || s.Name != "City Bank" {
		t.Fatalf("source = %+v", s)
	}
	if len(h.txns.created) != 0 || len(ebRuns(t, h)) != 0 {
		t.Fatal("a request without dates imported something")
	}
	h.f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: link, ExternalID: "P1"})
	relay(t, h, balances)
	wantPendingIDs(t, h, link, "P1")
}

func TestCallBridge_ASyncImportsAndMakesOneRun(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	link := mapped(h)
	f.answers(bankAnswer(now.Add(-time.Minute), "P1"))
	res := relay(t, h)
	if res.Kind != "accounts" || res.Run == nil || res.Run.Status != model.ImportRunStatusCompleted || res.Run.ImportedCount != 1 || res.PendingCount != 1 {
		t.Fatalf("answer = %+v, run %+v", res, res.Run)
	}
	runs := ebRuns(t, h)
	if len(runs) != 1 || runs[0].FinishedAt == nil || runs[0].Params != `{"endDate":"2026-08-20","startDate":"2026-08-01"}` {
		t.Fatalf("runs = %+v", runs)
	}
	got := wantPendingIDs(t, h, link, "P1")
	if !got["P1"].FirstSeenAt.Equal(now.Add(-time.Minute)) {
		t.Fatalf("the hold was seen at %v, want the time the bank was read", got["P1"].FirstSeenAt)
	}
	if s := ebRow(t, h); s.LastSyncedAt == nil {
		t.Fatal("the source is not marked as synced")
	}
}

func TestCallBridge_QuestionsAndErrors(t *testing.T) {
	question := func(q model.EBridgeQuestion) imports.EBridgeAnswer {
		q.ID, q.Text = "q1", "Text"
		return imports.EBridgeAnswer{Ask: &q, Connection: "v1.kept"}
	}
	background := func(r *model.CallBridgeRequest) { r.Interactive = false }
	code := question(model.EBridgeQuestion{Fields: []model.EBridgeField{{ID: "code", Type: "code"}}})
	for name, tc := range map[string]struct {
		answer imports.EBridgeAnswer
		over   func(*model.CallBridgeRequest)
		kind   string
		error  string
		run    string // the failed run's code; "" = no run
	}{
		"a question":                      {code, nil, "ask", "", ""},
		"a question to a background sync": {code, background, "error", "needs_user", errs.CodeImportBridgeNeedsUser},
		"an ok to a background sync":      {question(model.EBridgeQuestion{OK: true}), background, "error", "needs_user", errs.CodeImportBridgeNeedsUser},
		"a link to a background sync":     {question(model.EBridgeQuestion{Link: &model.EBridgeLink{URL: "https://b.example/"}}), background, "error", "needs_user", errs.CodeImportBridgeNeedsUser},
		"still working in the background": {question(model.EBridgeQuestion{}), background, "ask", "", ""},
		"try later":                       {imports.EBridgeAnswer{Error: "try_later", RetryAfter: 60, Connection: "v1.kept"}, nil, "error", "try_later", errs.CodeImportProviderUnavailable},
		"needs the user":                  {imports.EBridgeAnswer{Error: "needs_user", Connection: "v1.kept"}, background, "error", "needs_user", errs.CodeImportBridgeNeedsUser},
		"unsupported":                     {imports.EBridgeAnswer{Error: "unsupported", Connection: "v1.kept"}, nil, "error", "unsupported", errs.CodeImportBridgeUnsupported},
		"try later while connecting":      {imports.EBridgeAnswer{Error: "try_later", Connection: "v1.kept"}, balances, "error", "try_later", ""},
	} {
		t.Run(name, func(t *testing.T) {
			h, f := ebridgeHarness(t, "l1")
			f.answers(tc.answer)
			if tc.over == nil {
				tc.over = func(*model.CallBridgeRequest) {}
			}
			res := relay(t, h, tc.over)
			if res.Kind != tc.kind || res.Error != tc.error || res.Connection != "v1.kept" || res.RetryAfter != tc.answer.RetryAfter || res.Accounts == nil {
				t.Fatalf("answer = %+v", res)
			}
			if (res.Ask != nil) != (tc.kind == "ask") {
				t.Fatalf("ask = %+v", res.Ask)
			}
			runs := ebRuns(t, h)
			if tc.run == "" {
				if len(runs) != 0 {
					t.Fatalf("runs = %+v", runs)
				}
				return
			}
			if len(runs) != 1 || runs[0].Status != model.ImportRunStatusFailed || runs[0].FinishedAt == nil || len(runs[0].Errors) != 1 || runs[0].Errors[0].Code != tc.run {
				t.Fatalf("runs = %+v", runs)
			}
			if item := ebSourceItem(t, h); item.LastRunErrorCode != tc.run {
				t.Fatalf("source = %+v", item)
			}
			f.answers(bankAnswer(time.Time{}))
			relay(t, h)
			if got := ebRuns(t, h); len(got) != 2 {
				t.Fatalf("runs = %+v", got)
			}
		})
	}
}

func TestCallBridge_ABridgeThatIsNotReadyIsTryLater(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.Ready = false })
	if res := relay(t, h); res.Kind != "error" || res.Error != "try_later" || !res.NoAnswer || len(f.calls) != 0 {
		t.Fatalf("answer = %+v, calls %d", res, len(f.calls))
	}
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.Ready = true })
	f.answer = func(context.Context, imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
		return imports.EBridgeAnswer{}, errors.New("the bridge refused the secret")
	}
	if res := relay(t, h); res.Kind != "error" || res.Error != "try_later" || !res.NoAnswer {
		t.Fatalf("with a refused secret = %+v", res)
	}
}

func TestCallBridge_SealedAnswersThatDidNotOpen(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	f.set(cityBank, func(e *imports.EBridgeTarget) { e.AnswerKey = "old" })
	f.answer = func(context.Context, imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
		f.set(cityBank, func(e *imports.EBridgeTarget) { e.AnswerKey = "new" })
		return imports.EBridgeAnswer{Ask: &model.EBridgeQuestion{ID: "q2", Text: "Code"}}, nil
	}
	res := relay(t, h, func(r *model.CallBridgeRequest) { r.Ask, r.AnswersSealed = "q1", "c2VhbGVk" })
	if res.AnswerKey != "new" || len(f.refreshed) != 1 {
		t.Fatalf("answer key %q after %d refreshes", res.AnswerKey, len(f.refreshed))
	}
}

func TestCallBridge_AnEndedConnectionImportsNothing(t *testing.T) {
	ctx, id := context.Background(), vo.MustParseId(ebSource)
	end := func(h *harness) {
		if err := h.repo.EndSourceConnection(ctx, id, now); err != nil {
			panic(err)
		}
	}
	remove := func(h *harness) {
		if err := h.repo.DeleteSource(ctx, id); err != nil {
			panic(err)
		}
	}
	a := bankAnswer(time.Time{}, "P1")
	a.Connection = "v1.late"
	for name, stop := range map[string]func(*harness){"signed out": end, "disconnected": remove} {
		for step, over := range map[string]func(*model.CallBridgeRequest){"sync": func(*model.CallBridgeRequest) {}, "sign-in": balances} {
			t.Run(name+" during a "+step, func(t *testing.T) {
				h, f := ebridgeHarness(t, "l1")
				mapped(h)
				f.answer = func(context.Context, imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
					stop(h)
					return a, nil
				}
				res, err := h.svc.CallBridge(ctx, vo.MustParseId(userA), callReq(over))
				if res != nil || codeOf(err) != errs.CodeImportBridgeConnectionEnded || len(h.txns.created) != 0 {
					t.Errorf("%+v, %v, %d rows", res, err, len(h.txns.created))
				}
			})
		}
		t.Run(name+" before the commit", func(t *testing.T) {
			h, f := ebridgeHarness(t, "l1")
			mapped(h)
			f.answers(a)
			h.withRepo(endingRepo{Repository: h.repo, end: func() { stop(h) }})
			h.svc.SetEBridges(f, simplefin.Parser{}, ebCallback)
			res, err := h.svc.CallBridge(ctx, vo.MustParseId(userA), callReq())
			if res != nil || codeOf(err) != errs.CodeImportBridgeConnectionEnded || len(h.txns.created) != 0 {
				t.Errorf("%+v, %v, %d rows", res, err, len(h.txns.created))
			}
			if name == "signed out" {
				if runs := ebRuns(t, h); len(runs) != 1 || runs[0].Status != model.ImportRunStatusFailed || runs[0].FinishedAt == nil {
					t.Errorf("runs = %+v", runs)
				}
			}
		})
	}
}

func TestCallBridge_ALateQuestionBringsNoConnectionBack(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	f.answer = func(context.Context, imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
		must(h.svc.SignOutBridge(context.Background(), vo.MustParseId(userA), model.SignOutBridgeRequest{SourceId: ebSource}))
		return imports.EBridgeAnswer{Ask: &model.EBridgeQuestion{ID: "q1", Text: "Wait"}, Connection: "v1.late"}, nil
	}
	res, err := h.svc.CallBridge(context.Background(), vo.MustParseId(userA), callReq())
	if res != nil || codeOf(err) != errs.CodeImportBridgeConnectionEnded {
		t.Fatalf("answer = %+v, %v", res, err)
	}
}

// endingRepo ends the connection right after the run row is written, the last
// moment before the first account's transaction.
type endingRepo struct {
	imports.Repository
	end func()
}

func (r endingRepo) InsertRun(ctx context.Context, run *model.ImportRun) error {
	err := r.Repository.InsertRun(ctx, run)
	r.end()
	return err
}

func TestCallBridge_OlderHoldsAreNotWritten(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	link := mapped(h)
	at := now.Add(-time.Hour)
	f.answers(bankAnswer(at, "NEW"))
	relay(t, h)
	f.answers(bankAnswer(at.Add(-time.Minute), "OLD"))
	relay(t, h)
	wantPendingIDs(t, h, link, "NEW")
	f.answers(bankAnswer(at, "SAME"))
	relay(t, h)
	wantPendingIDs(t, h, link, "SAME")
}

func TestSignOutBridge(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	link := mapped(h)
	f.answers(bankAnswer(time.Time{}, "P1"))
	relay(t, h)
	ctx, user := context.Background(), vo.MustParseId(userA)
	req := model.SignOutBridgeRequest{SourceId: ebSource}
	if _, err := h.svc.SignOutBridge(ctx, vo.MustParseId(userB), req); err == nil {
		t.Fatal("another user signed it out")
	}
	res := must(h.svc.SignOutBridge(ctx, user, req))
	if res.Item.ConnectionId != ebSource+".1" || len(res.Item.Cards) != 1 {
		t.Fatalf("item = %+v", res.Item)
	}
	wantPendingIDs(t, h, link)
	if s := ebRow(t, h); s.LoginID != "" || !s.Connected {
		t.Fatalf("source = %+v", s)
	}
	if ebSourceItem(t, h) == nil || len(ebRuns(t, h)) != 1 {
		t.Fatal("the connection or its history is gone")
	}
	if _, err := h.svc.CallBridge(ctx, user, callReq()); codeOf(err) != errs.CodeImportBridgeConnectionEnded {
		t.Fatalf("an old copy: %v", err)
	}
	relay(t, h, balances, func(r *model.CallBridgeRequest) { r.ConnectionId = ebSource + ".1" })
	if s := ebRow(t, h); s.LoginID != ebSource+".1" {
		t.Fatalf("signed in again = %+v", s)
	}
	h.f.ImportSource(fixture.ImportSource{ID: bankSource, UserID: userA, Provider: model.ImportProviderSimpleFIN, Name: "Bank"})
	if _, err := h.svc.SignOutBridge(ctx, user, model.SignOutBridgeRequest{SourceId: bankSource}); codeOf(err) != errs.CodeImportProviderUnsupported {
		t.Fatalf("SimpleFIN: %v", err)
	}
}

func TestCancelBridgeSession(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	ctx, user := context.Background(), vo.MustParseId(userA)
	req := model.CancelBridgeSessionRequest{SourceId: ebSource, ConnectionId: ebSource + ".0", Session: ebSession}
	must(h.svc.CancelBridgeSession(ctx, user, req))
	if want := [][2]string{{ebSource + ".0", ebSession}}; !reflect.DeepEqual(f.cancelled, want) {
		t.Fatalf("cancelled %v", f.cancelled)
	}
	if _, err := h.svc.CancelBridgeSession(ctx, vo.MustParseId(userB), req); err == nil {
		t.Fatal("another user's session")
	}
	req.ConnectionId = ebSource + ".7"
	if _, err := h.svc.CancelBridgeSession(ctx, user, req); codeOf(err) != errs.CodeImportBridgeConnectionEnded || len(f.cancelled) != 1 {
		t.Fatalf("an ended connection: %v, %v", err, f.cancelled)
	}
}

func TestAnAbandonedSessionFreesItsSource(t *testing.T) {
	ctx, user := context.Background(), vo.MustParseId(userA)
	waiting := imports.EBridgeAnswer{Ask: &model.EBridgeQuestion{ID: "w", Text: "Approve it in the app"}}
	for name, leave := range map[string]func(*harness) string{
		"cancelled": func(h *harness) string {
			must(h.svc.CancelBridgeSession(ctx, user, model.CancelBridgeSessionRequest{SourceId: ebSource, ConnectionId: ebSource + ".0", Session: ebSession}))
			return ebSource + ".0"
		},
		"signed out": func(h *harness) string {
			must(h.svc.SignOutBridge(ctx, user, model.SignOutBridgeRequest{SourceId: ebSource}))
			return ebSource + ".1"
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, f := ebridgeHarness(t, "l1")
			f.answers(waiting, waiting)
			relay(t, h)
			if got := relay(t, h, in("another")); got.Error != model.CallBridgeErrorBusy {
				t.Fatalf("while it waits: %+v", got)
			}
			connection := leave(h)
			got := relay(t, h, in("another"), func(r *model.CallBridgeRequest) { r.ConnectionId = connection })
			if got.Kind == model.CallBridgeKindError {
				t.Fatalf("afterwards: %+v", got)
			}
		})
	}
}

type bridgeLimiter struct {
	mu     sync.Mutex
	counts map[string]int
	deny   string
}

func (l *bridgeLimiter) Allow(_ context.Context, scope, _ string) error {
	if scope == l.deny {
		return errs.NewTooManyRequests("Too many attempts. Try again later.")
	}
	return nil
}

func (l *bridgeLimiter) Reserve(scope, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.counts[scope]++
	return nil
}

func (h *harness) withEBridgeLimiter(l imports.AttemptLimiter, f *fakeEBridges) {
	h.svc = imports.NewService(h.repo, h.accounts, h.conv, h.txns, h.txns, h.entities, l, h.db.TX, clock{now}, imports.DefaultMatcherConfig())
	h.svc.SetEBridges(f, simplefin.Parser{}, ebCallback)
}

func TestCallBridge_Limits(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	l := &bridgeLimiter{counts: map[string]int{}}
	h.withEBridgeLimiter(l, f)
	f.answers(imports.EBridgeAnswer{Ask: &model.EBridgeQuestion{ID: "q1", Text: "Wait"}})
	poll := func(r *model.CallBridgeRequest) { r.Ask = "q1" }
	answer := func(r *model.CallBridgeRequest) { r.Ask, r.Answers = "q1", map[string]string{} }
	sealed := func(r *model.CallBridgeRequest) { r.Ask, r.AnswersSealed = "q1", "eA" }
	for _, over := range []func(*model.CallBridgeRequest){balances, poll, answer, sealed} {
		relay(t, h, over)
	}
	if want := map[string]int{imports.RateScopeBridgeStart: 1, imports.RateScopeBridgeAnswer: 2}; !reflect.DeepEqual(l.counts, want) {
		t.Fatalf("counts = %v, want %v", l.counts, want)
	}
	for scope, over := range map[string]func(*model.CallBridgeRequest){imports.RateScopeBridgeStart: balances, imports.RateScopeBridgeAnswer: answer} {
		l.deny = scope
		before := len(f.calls)
		if _, err := h.svc.CallBridge(context.Background(), vo.MustParseId(userA), callReq(over)); !isTooMany(err) || len(f.calls) != before {
			t.Errorf("%s: %v", scope, err)
		}
	}
}

func isTooMany(err error) bool {
	var e *errs.TooManyRequestsError
	return errors.As(err, &e)
}

func TestCallBridge_ThreeRequestsAtOnce(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	started, release := make(chan struct{}), make(chan struct{})
	f.answer = func(context.Context, imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
		started <- struct{}{}
		<-release
		return imports.EBridgeAnswer{Error: "try_later"}, nil
	}
	done := make(chan error)
	call := func() {
		id := h.f.ImportSource(fixture.ImportSource{UserID: userA, Provider: cityBank})
		_, err := h.svc.CallBridge(context.Background(), vo.MustParseId(userA), callReq(balances, func(r *model.CallBridgeRequest) { r.SourceId, r.ConnectionId = id, id+".0" }))
		done <- err
	}
	for range 3 {
		go call()
		<-started
	}
	if _, err := h.svc.CallBridge(context.Background(), vo.MustParseId(userA), callReq(balances)); !isTooMany(err) {
		t.Fatalf("the fourth request: %v", err)
	}
	close(release)
	for range 3 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	go call()
	<-started
	if err := <-done; err != nil {
		t.Fatalf("after the others ended: %v", err)
	}
}

func TestCallBridge_WhatWasAskedIsKeptWhenTheBrowserGoesAway(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	mapped(h)
	ctx, cancel := context.WithCancel(context.Background())
	f.answer = func(ctx context.Context, _ imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
		cancel()
		if ctx.Err() != nil {
			return imports.EBridgeAnswer{}, ctx.Err()
		}
		a := bankAnswer(time.Time{})
		a.Connection = "v1.rotated"
		return a, nil
	}
	if _, err := h.svc.CallBridge(ctx, vo.MustParseId(userA), callReq()); err != nil {
		t.Fatal(err)
	}
	if got, _ := stored(t, h); got != "v1.rotated" {
		t.Fatalf("stored %q", got)
	}
	if len(h.txns.created) != 1 {
		t.Fatalf("%d rows", len(h.txns.created))
	}
}

func TestCallBridgeRequest_Validate(t *testing.T) {
	long := strings.Repeat("x", 1<<20+1)
	for name, over := range map[string]func(*model.CallBridgeRequest){
		"no source":                  func(r *model.CallBridgeRequest) { r.SourceId = "" },
		"no connection id":           func(r *model.CallBridgeRequest) { r.ConnectionId = "" },
		"a negative revision":        func(r *model.CallBridgeRequest) { r.Revision = -1 },
		"a short session":            func(r *model.CallBridgeRequest) { r.Session = "short" },
		"a line feed in a session":   func(r *model.CallBridgeRequest) { r.Session = ebSession + "\n" },
		"a line feed in an ask":      func(r *model.CallBridgeRequest) { r.Ask = "q\n1" },
		"no start":                   func(r *model.CallBridgeRequest) { r.StartDate = "" },
		"no end":                     func(r *model.CallBridgeRequest) { r.EndDate = "" },
		"a bad date":                 func(r *model.CallBridgeRequest) { r.EndDate = "tomorrow" },
		"answers without a question": func(r *model.CallBridgeRequest) { r.Answers = map[string]string{} },
		"answers twice":              func(r *model.CallBridgeRequest) { r.Ask, r.Answers, r.AnswersSealed = "q", map[string]string{}, "eA" },
		"a bad answer id":            func(r *model.CallBridgeRequest) { r.Ask, r.Answers = "q", map[string]string{"a b": "hunter2"} },
		"too many answers": func(r *model.CallBridgeRequest) {
			r.Ask, r.Answers = "q", map[string]string{}
			for _, c := range "abcdefghijk" {
				r.Answers[string(c)] = "hunter2"
			}
		},
		"sealed answers that are no base64url": func(r *model.CallBridgeRequest) { r.Ask, r.AnswersSealed = "q", "a+b=" },
		"a connection over 1 MiB":              func(r *model.CallBridgeRequest) { r.Connection = &long },
	} {
		err := callReq(over).Validate()
		if err == nil {
			t.Errorf("%s passed", name)
		} else if v, _ := errs.AsValidation(err); strings.Contains(string(must(json.Marshal(v))), "hunter2") {
			t.Errorf("%s: the error repeats an answer", name)
		}
	}
	for name, over := range map[string]func(*model.CallBridgeRequest){
		"a sync": func(*model.CallBridgeRequest) {}, "balances": balances,
		"an empty answer": func(r *model.CallBridgeRequest) { r.Ask, r.Answers = "q", map[string]string{} },
	} {
		if err := callReq(over).Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCallBridge_NamesTheConnectionAfterItsBank(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	at := func(banks ...string) imports.EBridgeAnswer {
		a := bankAnswer(time.Time{})
		a.Accounts.Accounts = nil
		for i, b := range banks {
			a.Accounts.Accounts = append(a.Accounts.Accounts, model.ExternalAccount{ID: "ACT-" + string(rune('1'+i)), Name: "Checking", Currency: "USD", Balance: "10", OrgName: b})
		}
		return a
	}
	for _, tc := range []struct {
		name  string
		banks []string
		want  string
		via   string
	}{
		{"one bank", []string{"Lakeside Bank", "Lakeside Bank"}, "Lakeside Bank", "City Bank"},
		{"no accounts now", nil, "Lakeside Bank", "City Bank"},
		{"two banks", []string{"Lakeside Bank", "River Bank"}, "City Bank", ""},
		{"one without a name", []string{"Lakeside Bank", ""}, "City Bank", ""},
		{"the service itself", []string{"City Bank"}, "City Bank", ""},
	} {
		f.answers(at(tc.banks...))
		relay(t, h)
		if got := ebSourceItem(t, h); got.Name != tc.want || got.Via != tc.via || got.Bridge != "Example" {
			t.Errorf("%s: %q via %q of %q, want %q via %q", tc.name, got.Name, got.Via, got.Bridge, tc.want, tc.via)
		}
	}
}

func TestCallBridge_TwoLoginsAtOneBankAreApart(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	ctx, user := context.Background(), vo.MustParseId(userA)
	mapped(h)
	second := must(h.svc.StartBridgeConnection(ctx, user, model.StartBridgeConnectionRequest{Provider: cityBank}))
	on := func(r *model.CallBridgeRequest) { r.SourceId, r.ConnectionId = second.SourceId, second.ConnectionId }
	a := bankAnswer(time.Time{}, "H1")
	a.Connection = "v1.first"
	f.answers(a)
	relay(t, h)
	a.Connection = "v1.second"
	f.answers(a)
	if res := relay(t, h, on); res.Revision != 1 || res.Accounts[0].State != model.ImportCardStateIgnored {
		t.Fatalf("the second login = %+v", res)
	}
	items := must(h.svc.GetSourceList(ctx, user)).Items
	names := map[string]*model.ImportSourceResult{}
	for i := range items {
		names[items[i].Id] = &items[i]
	}
	if one, two := names[ebSource], names[second.SourceId]; one == nil || two == nil || !one.Connected || !two.Connected || one.Cards[0].State != model.ImportCardStateMapped {
		t.Fatalf("sources = %+v", items)
	}
	must(h.svc.SignOutBridge(ctx, user, model.SignOutBridgeRequest{SourceId: second.SourceId}))
	if c, _ := stored(t, h); c != "v1.first" {
		t.Fatalf("signing out of one login left %q of the other", c)
	}
	if runs := ebRuns(t, h); len(runs) != 1 {
		t.Fatalf("%d runs at the first login", len(runs))
	}
}

func TestCallBridge_ABankThatNeedsNothingSavedIsConnected(t *testing.T) {
	h, f := ebridgeHarness(t, "")
	a := bankAnswer(time.Time{}, "H1")
	a.Connection = ""
	f.answers(a)
	relay(t, h)
	if c, _ := stored(t, h); c != "" || !ebSourceItem(t, h).Connected {
		t.Fatalf("stored %q, item = %+v", c, ebSourceItem(t, h))
	}
}

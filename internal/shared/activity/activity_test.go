package activity_test

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
)

func TestSets_ClosedAndValid(t *testing.T) {
	subjects := activity.Subjects()
	if len(subjects) != 30 {
		t.Fatalf("subjects: got %d, want 30", len(subjects))
	}
	if !sort.SliceIsSorted(subjects, func(i, j int) bool { return subjects[i] < subjects[j] }) {
		t.Fatal("subjects are not sorted")
	}
	for i, s := range subjects {
		if i > 0 && subjects[i-1] == s {
			t.Fatalf("subject %q is listed twice", s)
		}
		if !s.Valid() {
			t.Fatalf("subject %q is not valid", s)
		}
	}
	verbs := activity.Verbs()
	if len(verbs) != 29 {
		t.Fatalf("verbs: got %d, want 29", len(verbs))
	}
	if !sort.SliceIsSorted(verbs, func(i, j int) bool { return verbs[i] < verbs[j] }) {
		t.Fatal("verbs are not sorted")
	}
	for i, v := range verbs {
		if i > 0 && verbs[i-1] == v {
			t.Fatalf("verb %q is listed twice", v)
		}
		if !v.Valid() {
			t.Fatalf("verb %q is not valid", v)
		}
	}
	if activity.Subject("nope").Valid() || activity.Subject("").Valid() {
		t.Fatal("an unknown or empty subject must be invalid")
	}
	if activity.Verb("nope").Valid() || activity.Verb("").Valid() {
		t.Fatal("an unknown or empty verb must be invalid")
	}
	subjects[0] = "mutated"
	if activity.Subjects()[0] == "mutated" {
		t.Fatal("Subjects must return a fresh slice")
	}
}

func TestGeneric(t *testing.T) {
	g := activity.Generic(activity.KindRead)
	if g != (activity.Action{Subject: activity.SubjectRequest, Verb: activity.VerbDenied, Kind: activity.KindRead}) {
		t.Fatalf("Generic(read) = %+v", g)
	}
	if !g.IsGeneric() || !activity.Generic(activity.KindWrite).IsGeneric() {
		t.Fatal("the generic action must report IsGeneric")
	}
	named := activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite}
	if named.IsGeneric() {
		t.Fatal("a named action must not report IsGeneric")
	}
}

func TestOutcomeForStatus(t *testing.T) {
	cases := map[int]activity.Outcome{
		200: activity.OutcomeOK, 204: activity.OutcomeOK,
		400: activity.OutcomeRefused, 401: activity.OutcomeRefused, 402: activity.OutcomeRefused,
		404: activity.OutcomeRefused, 429: activity.OutcomeRefused,
		500: activity.OutcomeFailed, 503: activity.OutcomeFailed, 302: activity.OutcomeFailed, 0: activity.OutcomeFailed,
	}
	for status, want := range cases {
		if got := activity.OutcomeForStatus(status); got != want {
			t.Errorf("OutcomeForStatus(%d) = %q, want %q", status, got, want)
		}
	}
}

func TestEntry_NilSafe(t *testing.T) {
	var e *activity.Entry
	e.Attribute(activity.Attribution{UserID: vo.NewId()}, func() error { return errors.New("x") })
	if _, ok := e.Attribution(); ok {
		t.Fatal("a nil entry has no attribution")
	}
	e.Admit()
	e.MarkOverCeiling()
	e.MarkPanic()
	if e.Admitted() || e.OverCeiling() || e.Panicked() {
		t.Fatal("a nil entry reports nothing")
	}
	if typ, id := e.Resource(); typ != "" || id != "" {
		t.Fatalf("a nil entry has no resource, got %q %q", typ, id)
	}
	if e.Verb() != "" {
		t.Fatal("a nil entry has no verb")
	}
	if err := e.ReserveCall(); err != nil {
		t.Fatal(err)
	}
	if err := e.ReserveCall(); err != nil {
		t.Fatal(err)
	}
	if activity.FromContext(context.Background()) != nil {
		t.Fatal("no entry is installed on a bare context")
	}
}

func TestEntry_Flags(t *testing.T) {
	ctx, e := activity.With(context.Background())
	if activity.FromContext(ctx) != e {
		t.Fatal("FromContext must return the installed entry")
	}
	if _, ok := e.Attribution(); ok {
		t.Fatal("an unattributed entry has no attribution")
	}
	a := activity.Attribution{UserID: vo.NewId(), ClientID: vo.NewId(), GrantID: vo.NewId(), AppName: "App"}
	e.Attribute(a, nil)
	if got, ok := e.Attribution(); !ok || got != a {
		t.Fatalf("Attribution = %+v %v", got, ok)
	}
	e.Admit()
	e.MarkOverCeiling()
	e.MarkPanic()
	if !e.Admitted() || !e.OverCeiling() || !e.Panicked() {
		t.Fatal("the marks must be read back")
	}
}

func TestReportResource_SecondDifferentClears(t *testing.T) {
	ctx, e := activity.With(context.Background())
	a, b, c := vo.NewId(), vo.NewId(), vo.NewId()
	activity.ReportResource(ctx, activity.SubjectAccount, a)
	activity.ReportResource(ctx, activity.SubjectAccount, a)
	if typ, id := e.Resource(); typ != activity.SubjectAccount || id != a.String() {
		t.Fatalf("the same report twice keeps it, got %q %q", typ, id)
	}
	activity.ReportResource(ctx, activity.SubjectAccount, b)
	if typ, id := e.Resource(); typ != "" || id != "" {
		t.Fatalf("a different report clears it, got %q %q", typ, id)
	}
	activity.ReportResource(ctx, activity.SubjectAccount, c)
	if typ, id := e.Resource(); typ != "" || id != "" {
		t.Fatalf("a cleared resource stays cleared, got %q %q", typ, id)
	}
}

func TestReportResource_DifferentTypeClears(t *testing.T) {
	ctx, e := activity.With(context.Background())
	id := vo.NewId()
	activity.ReportResource(ctx, activity.SubjectAccount, id)
	activity.ReportResource(ctx, activity.SubjectBudget, id)
	if typ, got := e.Resource(); typ != "" || got != "" {
		t.Fatalf("a report of another type clears it, got %q %q", typ, got)
	}
}

func TestReportResource_CallShadowsEntry(t *testing.T) {
	ctx, e := activity.With(context.Background())
	ctx, call := activity.WithCall(ctx, activity.Action{Subject: activity.SubjectAccount, Verb: activity.VerbAdded, Kind: activity.KindWrite})
	id := vo.NewId()
	activity.ReportResource(ctx, activity.SubjectAccount, id)
	if typ, got := call.Resource(); typ != activity.SubjectAccount || got != id.String() {
		t.Fatalf("the call holds the report, got %q %q", typ, got)
	}
	if typ, got := e.Resource(); typ != "" || got != "" {
		t.Fatalf("the entry must not see the call's report, got %q %q", typ, got)
	}
	activity.ReportResource(context.Background(), activity.SubjectAccount, id)
}

func TestSetVerbAndMarkFailed(t *testing.T) {
	ctx, e := activity.With(context.Background())
	callCtx, call := activity.WithCall(ctx, activity.Action{Subject: activity.SubjectCategory, Verb: activity.VerbArchived, Kind: activity.KindWrite})
	activity.SetVerb(callCtx, activity.VerbUnarchived)
	activity.MarkFailed(callCtx)
	if call.Action().Verb != activity.VerbUnarchived || call.Action().Subject != activity.SubjectCategory {
		t.Fatalf("the call's action carries the run-time verb, got %+v", call.Action())
	}
	if !call.Failed() {
		t.Fatal("MarkFailed must mark the call")
	}
	if e.Verb() != "" {
		t.Fatal("the entry must not see the call's verb")
	}

	activity.SetVerb(ctx, activity.VerbRemoved)
	activity.MarkFailed(ctx)
	if e.Verb() != activity.VerbRemoved {
		t.Fatalf("the entry keeps the run-time verb, got %q", e.Verb())
	}

	activity.SetVerb(context.Background(), activity.VerbRemoved)
	activity.MarkFailed(context.Background())
}

func TestSetVerb_IgnoredOnGenericCall(t *testing.T) {
	ctx, call := activity.WithCall(context.Background(), activity.Generic(activity.KindWrite))
	activity.SetVerb(ctx, activity.VerbUnarchived)
	if call.Action() != activity.Generic(activity.KindWrite) {
		t.Fatalf("a generic call keeps the generic action, got %+v", call.Action())
	}
}

func TestReserveCall_FirstFree(t *testing.T) {
	_, e := activity.With(context.Background())
	calls := 0
	refused := errors.New("over")
	e.Attribute(activity.Attribution{UserID: vo.NewId()}, func() error {
		calls++
		return refused
	})
	if err := e.ReserveCall(); err != nil || calls != 0 {
		t.Fatalf("the first call is free: err %v, reserve called %d times", err, calls)
	}
	if err := e.ReserveCall(); !errors.Is(err, refused) || calls != 1 {
		t.Fatalf("the second call spends the ceiling: err %v, reserve called %d times", err, calls)
	}

	_, plain := activity.With(context.Background())
	plain.Attribute(activity.Attribution{UserID: vo.NewId()}, nil)
	for range 3 {
		if err := plain.ReserveCall(); err != nil {
			t.Fatalf("no ceiling, no refusal: %v", err)
		}
	}
}

func TestSetVerb_InvalidDropped(t *testing.T) {
	ctx, e := activity.With(context.Background())
	activity.SetVerb(ctx, activity.VerbRemoved)
	activity.SetVerb(ctx, activity.Verb("exploded"))
	activity.SetVerb(ctx, "")
	if e.Verb() != activity.VerbRemoved {
		t.Fatalf("an invalid verb is dropped and keeps the earlier one, got %q", e.Verb())
	}
	callCtx, call := activity.WithCall(ctx, activity.Action{Subject: activity.SubjectCategory, Verb: activity.VerbArchived, Kind: activity.KindWrite})
	activity.SetVerb(callCtx, activity.Verb("exploded"))
	if call.Action().Verb != activity.VerbArchived {
		t.Fatalf("an invalid verb never reaches a call, got %q", call.Action().Verb)
	}
}

func TestReportResource_InvalidDropped(t *testing.T) {
	ctx, e := activity.With(context.Background())
	id := vo.NewId()
	activity.ReportResource(ctx, activity.SubjectAccount, id)
	activity.ReportResource(ctx, "", vo.NewId())
	activity.ReportResource(ctx, activity.Subject("secret text"), vo.NewId())
	activity.ReportResource(ctx, activity.SubjectAccount, vo.Id{})
	if typ, got := e.Resource(); typ != activity.SubjectAccount || got != id.String() {
		t.Fatalf("an invalid report is dropped without clearing, got %q %q", typ, got)
	}
	callCtx, call := activity.WithCall(ctx, activity.Generic(activity.KindWrite))
	activity.ReportResource(callCtx, "", vo.NewId())
	if typ, got := call.Resource(); typ != "" || got != "" {
		t.Fatalf("an invalid report never reaches a call, got %q %q", typ, got)
	}
}

// fakeTx stands in for the transaction manager: active says whether the
// caller is inside an enclosing transaction, hooks holds what AfterCommit
// registered (keyed like the real one) until the test commits or rolls back.
type fakeTx struct {
	active bool
	keys   []any
	hooks  []func(context.Context)
}

func (f *fakeTx) AfterCommit(_ context.Context, key any, fn func(context.Context)) bool {
	if !f.active {
		return false
	}
	for _, k := range f.keys {
		if k == key {
			return true
		}
	}
	f.keys = append(f.keys, key)
	f.hooks = append(f.hooks, fn)
	return true
}

func (f *fakeTx) commit(ctx context.Context) {
	for _, fn := range f.hooks {
		fn(ctx)
	}
}

func TestReportCommitted_OutermostReportsAtOnce(t *testing.T) {
	ctx, e := activity.With(context.Background())
	id := vo.NewId()
	activity.ReportCommitted(ctx, &fakeTx{}, activity.SubjectAccount, id)
	if typ, got := e.Resource(); typ != activity.SubjectAccount || got != id.String() {
		t.Fatalf("with no enclosing transaction the write is committed, got %q %q", typ, got)
	}
}

func TestReportCommitted_NestedWaitsForTheOuterCommit(t *testing.T) {
	ctx, e := activity.With(context.Background())
	id := vo.NewId()
	tx := &fakeTx{active: true}
	activity.ReportCommitted(ctx, tx, activity.SubjectTransaction, id)
	if typ, got := e.Resource(); typ != "" || got != "" {
		t.Fatalf("an enclosing transaction may still roll back, got %q %q", typ, got)
	}
	tx.commit(ctx)
	if typ, got := e.Resource(); typ != activity.SubjectTransaction || got != id.String() {
		t.Fatalf("the outer commit reports it, got %q %q", typ, got)
	}
}

func TestReportCommitted_NestedTwoDifferentClear(t *testing.T) {
	ctx, e := activity.With(context.Background())
	tx := &fakeTx{active: true}
	activity.ReportCommitted(ctx, tx, activity.SubjectTransaction, vo.NewId())
	activity.ReportCommitted(ctx, tx, activity.SubjectTransaction, vo.NewId())
	tx.commit(ctx)
	if typ, got := e.Resource(); typ != "" || got != "" {
		t.Fatalf("two different writes in one transaction name no resource, got %q %q", typ, got)
	}
}

func TestReportCommitted_UnknownRunnerReportsNothing(t *testing.T) {
	ctx, e := activity.With(context.Background())
	activity.ReportCommitted(ctx, struct{}{}, activity.SubjectAccount, vo.NewId())
	if typ, got := e.Resource(); typ != "" || got != "" {
		t.Fatalf("a runner that cannot tell a commit reports nothing, got %q %q", typ, got)
	}
}

func TestEntryResourceFor_Rules(t *testing.T) {
	txAdded := activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite}
	txImported := activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbImported, Kind: activity.KindWrite}
	posted := activity.Action{Subject: activity.SubjectRecurring, Verb: activity.VerbPosted, Kind: activity.KindWrite}
	acct, txn := vo.NewId(), vo.NewId()

	for _, c := range []struct {
		name    string
		action  activity.Action
		reports [][2]any
		wantTyp activity.Subject
		wantID  string
	}{
		{"one report of the action's subject", txAdded, [][2]any{{activity.SubjectTransaction, txn}}, activity.SubjectTransaction, txn.String()},
		{"the same resource twice counts once", txAdded, [][2]any{{activity.SubjectTransaction, txn}, {activity.SubjectTransaction, txn}}, activity.SubjectTransaction, txn.String()},
		{"two distinct reports name nothing", txAdded, [][2]any{{activity.SubjectTransaction, txn}, {activity.SubjectTransaction, vo.NewId()}}, "", ""},
		{"an account under a transaction action is dropped", txImported, [][2]any{{activity.SubjectAccount, acct}}, "", ""},
		{"a transaction under another subject is kept", posted, [][2]any{{activity.SubjectTransaction, txn}}, activity.SubjectTransaction, txn.String()},
		{"another type under another subject is dropped", posted, [][2]any{{activity.SubjectAccount, acct}}, "", ""},
		{"a generic action names nothing", activity.Generic(activity.KindWrite), [][2]any{{activity.SubjectTransaction, txn}}, "", ""},
		{"no report names nothing", txAdded, nil, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, e := activity.With(context.Background())
			callCtx, call := activity.WithCall(context.Background(), c.action)
			for _, r := range c.reports {
				activity.ReportResource(ctx, r[0].(activity.Subject), r[1].(vo.Id))
				activity.ReportResource(callCtx, r[0].(activity.Subject), r[1].(vo.Id))
			}
			if typ, id := e.ResourceFor(c.action); typ != c.wantTyp || id != c.wantID {
				t.Fatalf("entry: got %q %q, want %q %q", typ, id, c.wantTyp, c.wantID)
			}
			if typ, id := call.Resource(); typ != c.wantTyp || id != c.wantID {
				t.Fatalf("call: got %q %q, want %q %q", typ, id, c.wantTyp, c.wantID)
			}
		})
	}
}

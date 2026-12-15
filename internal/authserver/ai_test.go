package authserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

type askCall struct {
	user, system, prompt string
	schema               *ai.Schema
	maxTokens            int
	deadline             time.Duration
	hasDeadline          bool
	inTx                 bool
}

// fakeAsker counts its calls and records whether each ran in a transaction.
type fakeAsker struct {
	tx    *backend.TxManager
	mu    sync.Mutex
	calls []askCall
	reply string
	err   error
	// wait makes a call block until its context ends.
	wait bool
}

func (f *fakeAsker) AskStrict(ctx context.Context, userID, system, user string, schema *ai.Schema, maxTokens int) (string, error) {
	c := askCall{user: userID, system: system, prompt: user, schema: schema, maxTokens: maxTokens, inTx: f.tx.InTx(ctx)}
	if d, ok := ctx.Deadline(); ok {
		c.deadline, c.hasDeadline = time.Until(d), true
	}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	reply, err, wait := f.reply, f.err, f.wait
	f.mu.Unlock()
	if wait {
		<-ctx.Done()
		return "", &ai.TransportError{Op: "request", Err: ctx.Err()}
	}
	return reply, err
}

func (f *fakeAsker) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeAsker) last(t *testing.T) askCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("the asker was not called")
	}
	return f.calls[len(f.calls)-1]
}

type fakeDecider struct {
	tx      *backend.TxManager
	mu      sync.Mutex
	calls   []ai.DecisionRequest
	inTx    []bool
	answers map[string]ai.Answer
	err     error
	wait    bool
}

func (f *fakeDecider) Decide(ctx context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.inTx = append(f.inTx, f.tx.InTx(ctx))
	answers, err, wait := f.answers, f.err, f.wait
	f.mu.Unlock()
	if wait {
		<-ctx.Done()
		return nil, &ai.TransportError{Op: "request", Err: ctx.Err()}
	}
	return answers, err
}

func (f *fakeDecider) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeUserAI struct {
	tx     *backend.TxManager
	mu     sync.Mutex
	active bool
	calls  int
	inTx   []bool
}

func (f *fakeUserAI) AIActive(ctx context.Context, _ vo.Id) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.inTx = append(f.inTx, f.tx.InTx(ctx))
	return f.active, nil
}

func (f *fakeUserAI) set(active bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active = active
}

// countingCharger counts reservations and may refuse them.
type countingCharger struct {
	mu       sync.Mutex
	reserved int
	err      error
}

func (c *countingCharger) Reserve(string, string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reserved++
	return c.err
}

func (c *countingCharger) Release(string, string) {}

type aiFixture struct {
	appsFixture
	notes   vo.Id
	token   vo.Id
	asker   *fakeAsker
	decider *fakeDecider
	users   *fakeUserAI
}

func (a appsFixture) globalAIAt(t *testing.T, origin, name string) vo.Id {
	t.Helper()
	a.f.serve(origin, aiManifest(name), nil)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, name, origin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func (a appsFixture) approveAI(t *testing.T, user, id vo.Id, origin string, grant bool) {
	t.Helper()
	r := model.ApproveAppRequest{ID: id.String(), Origin: origin, Permissions: []string{"read", "ai"}, Grant: []string{}}
	if grant {
		r.Grant = []string{"ai"}
	}
	if _, err := a.s.ApproveApp(ctx, user, session, r); err != nil {
		t.Fatal(err)
	}
}

// newAIFixture approves the global Notes app with ai for the user, gives the
// user an app token of it and wires fakes that answer.
func newAIFixture(t *testing.T) aiFixture {
	t.Helper()
	a := newAppsFixture(t)
	notes := a.globalAI(t)
	a.approveAI(t, a.user, notes, notesOrigin, true)
	f := aiFixture{appsFixture: a, notes: notes, token: a.appToken(t, a.user, notes),
		asker:   &fakeAsker{tx: a.db.TX, reply: "hello"},
		decider: &fakeDecider{tx: a.db.TX, answers: map[string]ai.Answer{}},
		users:   &fakeUserAI{tx: a.db.TX, active: true}}
	a.s.SetAppAI(AppAI{Asker: f.asker, Decider: f.decider, Schemas: true, Users: f.users})
	return f
}

func (f aiFixture) ask(req model.AskAIRequest) (model.AskAIResult, error) {
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, false); err != nil {
		return model.AskAIResult{}, err
	}
	return f.s.AskAI(ctx, f.user, f.notes, f.token, req)
}

func (f aiFixture) decide(req model.MakeAIDecisionRequest) (model.MakeAIDecisionResult, error) {
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, true); err != nil {
		return model.MakeAIDecisionResult{}, err
	}
	return f.s.MakeAIDecision(ctx, f.user, f.notes, f.token, req)
}

func TestAskAI_NotApprovedIsNotCharged(t *testing.T) {
	t.Run("grant without ai", func(t *testing.T) {
		a := newAppsFixture(t)
		notes := a.globalAI(t)
		a.approveAI(t, a.user, notes, notesOrigin, false)
		c := &countingCharger{}
		a.s.SetAppAI(AppAI{Asker: &fakeAsker{tx: a.db.TX}, Decider: &fakeDecider{tx: a.db.TX}, Users: &fakeUserAI{tx: a.db.TX}, Minute: c, Day: c})
		for _, decisions := range []bool{false, true} {
			if err := a.s.AdmitAppAI(ctx, a.user, notes, a.appToken(t, a.user, notes), decisions); !hasCode(err, errs.CodeAuthServerAppAINotApproved) {
				t.Fatalf("decisions %v: %v", decisions, err)
			}
		}
		if c.reserved != 0 {
			t.Fatalf("charged %d times", c.reserved)
		}
	})
	t.Run("not a global client", func(t *testing.T) {
		a := newAppsFixture(t)
		calendar := a.seedAIUserApp(t, "ai read")
		c := &countingCharger{}
		a.s.SetAppAI(AppAI{Asker: &fakeAsker{tx: a.db.TX}, Decider: &fakeDecider{tx: a.db.TX}, Users: &fakeUserAI{tx: a.db.TX}, Minute: c, Day: c})
		if err := a.s.AdmitAppAI(ctx, a.user, calendar, a.appToken(t, a.user, calendar), false); !hasCode(err, errs.CodeAuthServerAppAINotApproved) {
			t.Fatalf("%v", err)
		}
		if c.reserved != 0 {
			t.Fatalf("charged %d times", c.reserved)
		}
	})
}

func TestAdmitAppAI_StaleApprovalIs401(t *testing.T) {
	f := newAIFixture(t)
	before := *mustInstall(t, f.s, f.user, f.notes).ApprovalID
	f.reapprove(t)
	stale := vo.NewId()
	f.creds.addOAuthToken(f.user, stale, insertAppGrantUnder(t, f.s, f.user, f.notes, before))
	c := &countingCharger{}
	f.s.appAI.Minute = c
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, stale, false); !isInvalidToken(err) {
		t.Fatalf("%v", err)
	}
	if c.reserved != 0 {
		t.Fatalf("charged %d times", c.reserved)
	}
}

// reapprove uninstalls Notes and approves it again with ai: the approval id
// changes and the earlier tokens are stale.
func (f aiFixture) reapprove(t *testing.T) {
	t.Helper()
	before := *mustInstall(t, f.s, f.user, f.notes).ApprovalID
	if _, err := f.s.UninstallApp(ctx, f.user, session, model.AppIDRequest{ID: f.notes.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.InstallApp(ctx, f.user, session, model.InstallAppRequest{ID: f.notes.String()}); err != nil {
		t.Fatal(err)
	}
	f.approveAI(t, f.user, f.notes, notesOrigin, true)
	if after := *mustInstall(t, f.s, f.user, f.notes).ApprovalID; after.Equal(before) {
		t.Fatal("the approval id did not change")
	}
}

type limitClock struct{ t time.Time }

func (c *limitClock) Now() time.Time { return c.t }

func appAILimiters(clk *limitClock) (minute, day *ratelimit.Limiter) {
	pinned := map[string]bool{RateScopeAppAI: true}
	minute = ratelimit.New(ratelimit.Config{Limits: map[string]int{RateScopeAppAI: 20}, Window: time.Minute, Pinned: pinned}, clk)
	day = ratelimit.New(ratelimit.Config{Limits: map[string]int{RateScopeAppAI: 300}, Window: 24 * time.Hour, Pinned: pinned}, clk)
	return minute, day
}

func isTooMany(err error) bool {
	v, ok := errs.AsTooManyRequests(err)
	return ok && v.RetryAfter > 0
}

func TestAdmitAppAI_Limits(t *testing.T) {
	f := newAIFixture(t)
	clk := &limitClock{t: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)}
	minute, day := appAILimiters(clk)
	f.s.appAI.Minute, f.s.appAI.Day = minute, day

	second := f.appToken(t, f.user, f.notes)
	tokens := []vo.Id{f.token, second}
	for i := range 20 {
		if err := f.s.AdmitAppAI(ctx, f.user, f.notes, tokens[i%2], i%3 == 0); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	for _, tok := range tokens {
		for _, decisions := range []bool{false, true} {
			if err := f.s.AdmitAppAI(ctx, f.user, f.notes, tok, decisions); !isTooMany(err) {
				t.Fatalf("the 21st call in a minute: %v", err)
			}
		}
	}

	other := newUser(t, f.db, fixture.User{})
	f.approveAI(t, other, f.notes, notesOrigin, true)
	if err := f.s.AdmitAppAI(ctx, other, f.notes, f.appToken(t, other, f.notes), false); err != nil {
		t.Fatalf("another user: %v", err)
	}
	const otherOrigin = "https://other.example.test"
	app := f.globalAIAt(t, otherOrigin, "Other")
	f.approveAI(t, f.user, app, otherOrigin, true)
	if err := f.s.AdmitAppAI(ctx, f.user, app, f.appToken(t, f.user, app), false); err != nil {
		t.Fatalf("another app: %v", err)
	}

	for range 14 {
		clk.t = clk.t.Add(time.Minute)
		for i := range 20 {
			if err := f.s.AdmitAppAI(ctx, f.user, f.notes, tokens[i%2], i%2 == 0); err != nil {
				t.Fatalf("call %d: %v", i+1, err)
			}
		}
	}
	clk.t = clk.t.Add(time.Minute)
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, false); !isTooMany(err) {
		t.Fatalf("the 301st call in a day: %v", err)
	}
	// The day's refusal gave back the minute's reservation.
	key := f.user.String() + ":" + f.notes.String()
	for i := range 20 {
		if err := minute.Reserve(RateScopeAppAI, key); err != nil {
			t.Fatalf("minute reservation %d: %v", i+1, err)
		}
	}
}

func TestAdmitAppAI_ConcurrentDayRefusalsRollBack(t *testing.T) {
	f := newAIFixture(t)
	clk := &limitClock{t: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)}
	minute, day := appAILimiters(clk)
	f.s.appAI.Minute, f.s.appAI.Day = minute, day
	key := f.user.String() + ":" + f.notes.String()
	for range 299 {
		if err := day.Reserve(RateScopeAppAI, key); err != nil {
			t.Fatal(err)
		}
	}
	const n = 8
	var wg sync.WaitGroup
	results := make([]error, n)
	for i := range n {
		wg.Go(func() { results[i] = f.s.AdmitAppAI(context.Background(), f.user, f.notes, f.token, i%2 == 0) })
	}
	wg.Wait()
	admitted := 0
	for _, err := range results {
		switch {
		case err == nil:
			admitted++
		case !isTooMany(err):
			t.Fatalf("%v", err)
		}
	}
	if admitted != 1 {
		t.Fatalf("%d admitted, want 1", admitted)
	}
	for i := range 19 {
		if err := minute.Reserve(RateScopeAppAI, key); err != nil {
			t.Fatalf("minute reservation %d: %v", i+1, err)
		}
	}
	if err := minute.Reserve(RateScopeAppAI, key); !isTooMany(err) {
		t.Fatalf("the 20th minute reservation: %v", err)
	}
}

// orderCharger records each call and whether the service's charge mutex was
// held during it.
type orderCharger struct {
	name   string
	s      *Service
	seq    *[]string
	refuse bool
}

func (c orderCharger) held() string {
	if c.s.aiMu.TryLock() {
		c.s.aiMu.Unlock()
		return "unlocked"
	}
	return "locked"
}

func (c orderCharger) Reserve(scope, key string) error {
	*c.seq = append(*c.seq, "reserve "+c.name+" "+scope+" "+c.held())
	if c.refuse {
		return errs.NewTooManyRequestsRetryAfter(ratelimit.Message, 60)
	}
	return nil
}

func (c orderCharger) Release(scope, _ string) {
	*c.seq = append(*c.seq, "release "+c.name+" "+scope+" "+c.held())
}

func TestAdmitAppAI_ChargeOrder(t *testing.T) {
	f := newAIFixture(t)
	var seq []string
	f.s.appAI.Minute = orderCharger{name: "minute", s: f.s, seq: &seq}
	f.s.appAI.Day = orderCharger{name: "day", s: f.s, seq: &seq, refuse: true}
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, false); !isTooMany(err) {
		t.Fatalf("%v", err)
	}
	want := []string{"reserve minute app-ai locked", "reserve day app-ai locked", "release minute app-ai locked"}
	if !slices.Equal(seq, want) {
		t.Fatalf("%v, want %v", seq, want)
	}
	seq = nil
	f.s.appAI.Day = orderCharger{name: "day", s: f.s, seq: &seq}
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"reserve minute app-ai locked", "reserve day app-ai locked"}; !slices.Equal(seq, want) {
		t.Fatalf("%v, want %v", seq, want)
	}
}

func TestAdmitAppAI_Unavailable(t *testing.T) {
	f := newAIFixture(t)
	f.s.SetAppAI(AppAI{Decider: f.decider, Users: f.users})
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, false); !hasCode(err, errs.CodeAuthServerAppAIUnavailable) {
		t.Fatalf("ask without an asker: %v", err)
	}
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, true); err != nil {
		t.Fatalf("decide with a decider: %v", err)
	}
	f.s.SetAppAI(AppAI{Asker: f.asker, Users: f.users})
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, true); !hasCode(err, errs.CodeAuthServerAppAIUnavailable) {
		t.Fatalf("decide without a decider: %v", err)
	}
	if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, false); err != nil {
		t.Fatalf("ask with an asker: %v", err)
	}
	f.s.SetAppAI(AppAI{Asker: f.asker, Decider: f.decider})
	for _, decisions := range []bool{false, true} {
		if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, decisions); !hasCode(err, errs.CodeAuthServerAppAIUnavailable) {
			t.Fatalf("without users, decisions %v: %v", decisions, err)
		}
	}
}

// recheckCases change something between admission and the call; each must
// keep the provider from being called.
func recheckCases() []struct {
	name   string
	change func(t *testing.T, f aiFixture)
	check  func(err error) bool
} {
	return []struct {
		name   string
		change func(t *testing.T, f aiFixture)
		check  func(err error) bool
	}{
		{"user AI off", func(_ *testing.T, f aiFixture) { f.users.set(false) },
			func(err error) bool { return hasCode(err, errs.CodeAuthServerAppAIOff) }},
		{"ai withdrawn", func(t *testing.T, f aiFixture) {
			if _, err := f.s.SetAppPermissions(ctx, f.user, session, switchReq(f.notes, []string{"read", "ai"}, "ai", false)); err != nil {
				t.Fatal(err)
			}
		}, func(err error) bool { return hasCode(err, errs.CodeAuthServerAppAINotApproved) }},
		{"approval replaced", func(t *testing.T, f aiFixture) { f.reapprove(t) }, isInvalidToken},
	}
}

func TestAskAI_RecheckedBeforeTheProvider(t *testing.T) {
	for _, c := range recheckCases() {
		t.Run(c.name, func(t *testing.T) {
			f := newAIFixture(t)
			if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, false); err != nil {
				t.Fatal(err)
			}
			c.change(t, f)
			if _, err := f.s.AskAI(ctx, f.user, f.notes, f.token, model.AskAIRequest{Prompt: "p"}); !c.check(err) {
				t.Fatalf("%v", err)
			}
			if n := f.asker.n(); n != 0 {
				t.Fatalf("the asker was called %d times", n)
			}
		})
	}
	t.Run("contexts", func(t *testing.T) {
		f := newAIFixture(t)
		if _, err := f.ask(model.AskAIRequest{Prompt: "p"}); err != nil {
			t.Fatal(err)
		}
		if f.users.calls != 1 || !f.users.inTx[0] {
			t.Fatalf("AIActive calls %d, in a transaction %v", f.users.calls, f.users.inTx)
		}
		if f.asker.last(t).inTx {
			t.Fatal("the asker ran in a transaction")
		}
	})
}

func TestMakeAIDecision_RecheckedBeforeTheProvider(t *testing.T) {
	req := model.MakeAIDecisionRequest{Questions: map[string]model.AIDecisionQuestion{"q1": {Type: "yesno", Instructions: "i", Criteria: map[string]string{"true": "t", "false": "f"}}}}
	for _, c := range recheckCases() {
		t.Run(c.name, func(t *testing.T) {
			f := newAIFixture(t)
			if err := f.s.AdmitAppAI(ctx, f.user, f.notes, f.token, true); err != nil {
				t.Fatal(err)
			}
			c.change(t, f)
			if _, err := f.s.MakeAIDecision(ctx, f.user, f.notes, f.token, req); !c.check(err) {
				t.Fatalf("%v", err)
			}
			if n := f.decider.n(); n != 0 {
				t.Fatalf("the decider was called %d times", n)
			}
		})
	}
	t.Run("contexts", func(t *testing.T) {
		f := newAIFixture(t)
		if _, err := f.decide(req); err != nil {
			t.Fatal(err)
		}
		if f.users.calls != 1 || !f.users.inTx[0] || f.decider.inTx[0] {
			t.Fatalf("AIActive in a transaction %v, the decider %v", f.users.inTx, f.decider.inTx)
		}
	})
}

func schemaField(t *testing.T, err error) string {
	t.Helper()
	v, ok := errs.AsValidation(err)
	if !ok || v.Error() != "Validation failed" || len(v.Fields) != 1 || v.Fields[0].Key != "schema" {
		t.Fatalf("%v, want a validation error on schema", err)
	}
	return v.Fields[0].Message
}

func TestAskAI_Schema(t *testing.T) {
	closed := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)
	withSchema := model.AskAIRequest{Prompt: "p", Schema: &model.AskAISchema{Name: "verdict", JSON: closed}}

	t.Run("off the subset", func(t *testing.T) {
		f := newAIFixture(t)
		open := model.AskAIRequest{Prompt: "p", Schema: &model.AskAISchema{Name: "verdict", JSON: json.RawMessage(`{"type":"object","properties":{"note":{"type":"string","maxLength":3}},"required":["note"],"additionalProperties":false}`)}}
		msg := schemaField(t, func() error { _, err := f.ask(open); return err }())
		if !strings.Contains(msg, "verdict.note") || !strings.Contains(msg, "maxLength") {
			t.Fatalf("field message %q does not name the path", msg)
		}
		if f.asker.n() != 0 {
			t.Fatal("the asker was called")
		}
	})
	t.Run("schemas off", func(t *testing.T) {
		f := newAIFixture(t)
		f.s.appAI.Schemas = false
		if _, err := f.ask(withSchema); !hasCode(err, errs.CodeAuthServerAppAIUnavailable) {
			t.Fatalf("%v", err)
		}
		// Unavailable comes before the subset check: whatever the schema looks
		// like, this server cannot enforce it.
		open := model.AskAIRequest{Prompt: "p", Schema: &model.AskAISchema{Name: "verdict", JSON: json.RawMessage(`{"type":"object"}`)}}
		if _, err := f.ask(open); !hasCode(err, errs.CodeAuthServerAppAIUnavailable) {
			t.Fatalf("off the subset: %v", err)
		}
		if f.asker.n() != 0 {
			t.Fatal("the asker was called")
		}
		if _, err := f.ask(model.AskAIRequest{Prompt: "p"}); err != nil {
			t.Fatalf("without a schema: %v", err)
		}
	})
	for name, err := range map[string]error{
		"unsupported": ai.ErrSchemaUnsupported,
		"rejected":    fmt.Errorf("%w: %w", ai.ErrSchemaRejected, &ai.HTTPError{StatusCode: 400, Dialect: "openai"}),
	} {
		t.Run(name, func(t *testing.T) {
			f := newAIFixture(t)
			f.asker.err = err
			if _, err := f.ask(withSchema); !hasCode(err, errs.CodeAuthServerAppAIUnavailable) {
				t.Fatalf("%v", err)
			}
		})
	}
	t.Run("reply not JSON", func(t *testing.T) {
		f := newAIFixture(t)
		f.asker.reply = `{"ok":`
		if _, err := f.ask(withSchema); !hasCode(err, errs.CodeAuthServerAppAIFailed) {
			t.Fatalf("%v", err)
		}
	})
	t.Run("reply verbatim", func(t *testing.T) {
		f := newAIFixture(t)
		f.asker.reply = `{ "ok" : true }`
		res, err := f.ask(withSchema)
		if err != nil || res.Text != `{ "ok" : true }` {
			t.Fatalf("%+v %v", res, err)
		}
		if got := f.asker.last(t).schema; got == nil || got.Name != "verdict" || string(got.JSON) != string(closed) {
			t.Fatalf("schema sent %+v", got)
		}
	})
}

func TestAskAI_ProviderFailure(t *testing.T) {
	req := model.AskAIRequest{System: "SYSTEM-MARKER", Prompt: "PROMPT-MARKER", Schema: &model.AskAISchema{Name: "NAMEMARKER",
		JSON: json.RawMessage(`{"type":"object","properties":{"PROPMARKER":{"type":"boolean"}},"required":["PROPMARKER"],"additionalProperties":false}`)}}
	for name, set := range map[string]func(f aiFixture){
		"error":    func(f aiFixture) { f.asker.err = &ai.HTTPError{StatusCode: 500, Dialect: "openai"} },
		"deadline": func(f aiFixture) { f.asker.wait = true; f.s.SetAppAIDeadlines(20*time.Millisecond, time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAIFixture(t)
			set(f)
			logs := captureWarnings(t)
			if _, err := f.ask(req); !hasCode(err, errs.CodeAuthServerAppAIFailed) {
				t.Fatalf("%v", err)
			}
			got := logs.String()
			if !strings.Contains(got, "app AI call failed") || !strings.Contains(got, f.user.String()) || !strings.Contains(got, f.notes.String()) {
				t.Fatalf("log %q", got)
			}
			for _, marker := range []string{"SYSTEM-MARKER", "PROMPT-MARKER", "NAMEMARKER", "PROPMARKER"} {
				if strings.Contains(got, marker) {
					t.Fatalf("the log holds %s: %q", marker, got)
				}
			}
		})
	}
}

func TestAskAI_PassesTheCapAndTheUser(t *testing.T) {
	f := newAIFixture(t)
	res, err := f.ask(model.AskAIRequest{System: "be brief", Prompt: "  hi\n"})
	if err != nil || res.Text != "hello" {
		t.Fatalf("%+v %v", res, err)
	}
	c := f.asker.last(t)
	if c.user != f.user.String() || c.system != "be brief" || c.prompt != "  hi\n" || c.maxTokens != 4096 || c.schema != nil {
		t.Fatalf("%+v", c)
	}
	if !c.hasDeadline || c.deadline > 60*time.Second || c.deadline < 50*time.Second {
		t.Fatalf("deadline %v %v", c.hasDeadline, c.deadline)
	}
}

func decisionReq(state string) model.MakeAIDecisionRequest {
	r := model.MakeAIDecisionRequest{Questions: map[string]model.AIDecisionQuestion{
		"pay":  {Type: "yesno", Instructions: "Is it paid?", Criteria: map[string]string{"true": "paid", "false": "not paid"}},
		"kind": {Type: "choice", Instructions: "Which kind?", Criteria: map[string]string{"food": "Food", "rent": "Rent"}},
	}}
	if state != "" {
		r.State = json.RawMessage(state)
	}
	return r
}

func TestMakeAIDecision_MapsQuestionsAndAnswers(t *testing.T) {
	f := newAIFixture(t)
	f.decider.answers = map[string]ai.Answer{
		"pay":  {Type: ai.QuestionNoul, Noul: 0, HasNoul: true, Confidence: 0.8},
		"kind": {Type: ai.QuestionChoice, Choice: "rent", Confidence: 0.7, Probabilities: map[string]float64{"rent": 0.7, "food": 0.2, "other": 0.1}},
	}
	res, err := f.decide(decisionReq(`{"amount": 12}`))
	if err != nil {
		t.Fatal(err)
	}
	sent := f.decider.calls[0]
	if raw, ok := sent.State.(json.RawMessage); !ok || string(raw) != `{"amount": 12}` {
		t.Fatalf("state %#v", sent.State)
	}
	if q := sent.Questions["pay"]; q.Type != ai.QuestionNoul || q.Instructions != "Is it paid?" || q.Criteria["true"] != "paid" {
		t.Fatalf("pay sent as %+v", q)
	}
	if q := sent.Questions["kind"]; q.Type != ai.QuestionChoice || len(q.Criteria) != 2 {
		t.Fatalf("kind sent as %+v", q)
	}
	raw, _ := json.Marshal(res)
	want := `{"answers":{"kind":{"type":"choice","choice":"rent","confidence":0.7,"probabilities":{"food":0.2,"rent":0.7}},"pay":{"type":"yesno","value":0,"confidence":0.8}}}`
	if string(raw) != want {
		t.Fatalf("%s\nwant %s", raw, want)
	}

	for _, state := range []string{"", "null"} {
		if _, err := f.decide(decisionReq(state)); err != nil {
			t.Fatal(err)
		}
		if s := f.decider.calls[len(f.decider.calls)-1].State; s != nil {
			t.Fatalf("state %q sent as %#v, want a nil interface", state, s)
		}
	}
}

func TestMakeAIDecision_UnusableAnswersAreNone(t *testing.T) {
	cases := map[string]map[string]ai.Answer{
		"refused":           {"pay": {Type: "refusal"}, "kind": {Type: "refusal"}},
		"missing":           {},
		"other type":        {"pay": {Type: ai.QuestionChoice, Choice: "true"}, "kind": {Type: ai.QuestionNoul, Noul: 1, HasNoul: true}},
		"noul without one":  {"pay": {Type: ai.QuestionNoul, Confidence: 0.9}, "kind": {Type: ai.QuestionChoice, Choice: ""}},
		"choice not listed": {"pay": {Type: ai.QuestionNoul}, "kind": {Type: ai.QuestionChoice, Choice: "other", Confidence: 0.9}},
		"value out of range": {"pay": {Type: ai.QuestionNoul, Noul: 1.5, HasNoul: true, Confidence: 0.9},
			"kind": {Type: ai.QuestionChoice, Choice: "rent", Confidence: 0.9, Probabilities: map[string]float64{"rent": 1.2}}},
		"confidence out of range": {"pay": {Type: ai.QuestionNoul, Noul: 1, HasNoul: true, Confidence: -0.1},
			"kind": {Type: ai.QuestionChoice, Choice: "rent", Confidence: 2}},
		"NaN": {"pay": {Type: ai.QuestionNoul, Noul: math.NaN(), HasNoul: true, Confidence: 0.9},
			"kind": {Type: ai.QuestionChoice, Choice: "rent", Confidence: 0.9, Probabilities: map[string]float64{"rent": 0.9, "other": math.NaN()}}},
	}
	for name, answers := range cases {
		t.Run(name, func(t *testing.T) {
			f := newAIFixture(t)
			f.decider.answers = answers
			res, err := f.decide(decisionReq(""))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(res)
			if want := `{"answers":{"kind":{"type":"none"},"pay":{"type":"none"}}}`; string(raw) != want {
				t.Fatalf("%s, want %s", raw, want)
			}
		})
	}
}

func TestMakeAIDecision_ProviderFailure(t *testing.T) {
	req := decisionReq(`{"STATEMARKER": "x"}`)
	req.Questions["kind"] = model.AIDecisionQuestion{Type: "choice", Instructions: "INSTRMARKER", Criteria: map[string]string{"a": "CRITMARKER", "b": "b"}}
	for name, set := range map[string]func(f aiFixture){
		"error":    func(f aiFixture) { f.decider.err = errors.New("ai: decisions endpoint returned HTTP 502") },
		"deadline": func(f aiFixture) { f.decider.wait = true; f.s.SetAppAIDeadlines(time.Second, 20*time.Millisecond) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAIFixture(t)
			set(f)
			logs := captureWarnings(t)
			if _, err := f.decide(req); !hasCode(err, errs.CodeAuthServerAppAIFailed) {
				t.Fatalf("%v", err)
			}
			got := logs.String()
			if !strings.Contains(got, "app AI call failed") {
				t.Fatalf("log %q", got)
			}
			for _, marker := range []string{"STATEMARKER", "INSTRMARKER", "CRITMARKER"} {
				if strings.Contains(got, marker) {
					t.Fatalf("the log holds %s: %q", marker, got)
				}
			}
		})
	}
}

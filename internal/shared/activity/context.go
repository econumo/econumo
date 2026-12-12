package activity

import (
	"context"
	"sync"

	"github.com/econumo/econumo/internal/shared/vo"
)

type ctxKey int

const (
	entryKey ctxKey = iota
	callKey
)

// resource keeps the one thing an operation touched. A second, different
// report clears it for good: a bulk write names no single resource.
type resource struct {
	typ     Subject
	id      string
	cleared bool
}

func (r *resource) report(typ Subject, id string) {
	switch {
	case r.cleared:
	case r.typ == "":
		r.typ, r.id = typ, id
	case r.typ != typ || r.id != id:
		r.typ, r.id, r.cleared = "", "", true
	}
}

// resourceFor is the one rule for what a recorded row may name: the single
// resource reported, only when its type is the action's subject or a
// transaction (a recurring post or an import names the transaction it
// created). Anything else, an account a CSV import created among others
// included, could link the wrong thing, so it names nothing.
func resourceFor(a Action, r resource) (Subject, string) {
	if a.IsGeneric() || r.typ == "" || (r.typ != a.Subject && r.typ != SubjectTransaction) {
		return "", ""
	}
	return r.typ, r.id
}

// Entry is the per-request accumulator. Every method is nil-safe, so code
// below the middleware never checks whether one is installed.
type Entry struct {
	mu          sync.Mutex
	attribution Attribution
	attributed  bool
	reserve     func() error
	calls       int
	admitted    bool
	overCeiling bool
	panicked    bool
	verb        Verb
	resource    resource
}

func With(ctx context.Context) (context.Context, *Entry) {
	e := &Entry{}
	return context.WithValue(ctx, entryKey, e), e
}

// FromContext returns nil when no entry is installed.
func FromContext(ctx context.Context) *Entry {
	e, _ := ctx.Value(entryKey).(*Entry)
	return e
}

// Attribute records whose request this is. reserve spends one unit of the
// grant's ceiling; nil means no ceiling.
func (e *Entry) Attribute(a Attribution, reserve func() error) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.attribution, e.attributed, e.reserve = a, true, reserve
}

func (e *Entry) Attribution() (Attribution, bool) {
	if e == nil {
		return Attribution{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.attribution, e.attributed
}

// Admit says the auth middleware is calling the handler: from here a refusal
// is the operation's own and keeps the route's action.
func (e *Entry) Admit() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.admitted = true
}

func (e *Entry) Admitted() bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.admitted
}

func (e *Entry) MarkOverCeiling() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.overCeiling = true
}

func (e *Entry) OverCeiling() bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.overCeiling
}

func (e *Entry) MarkPanic() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.panicked = true
}

func (e *Entry) Panicked() bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.panicked
}

// Verb returns the run-time verb a use case set, "" when none. The middleware
// applies it unless the request's action is generic.
func (e *Entry) Verb() Verb {
	if e == nil {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.verb
}

func (e *Entry) Resource() (Subject, string) {
	if e == nil {
		return "", ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.resource.typ, e.resource.id
}

// ResourceFor returns what a row recorded under action a may name.
func (e *Entry) ResourceFor(a Action) (Subject, string) {
	if e == nil {
		return "", ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return resourceFor(a, e.resource)
}

// ReserveCall spends the ceiling for the second and later tool calls of one
// request: the request itself already paid for the first.
func (e *Entry) ReserveCall() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	e.calls++
	first, reserve := e.calls == 1, e.reserve
	e.mu.Unlock()
	if first || reserve == nil {
		return nil
	}
	return reserve()
}

// Call is the per-tool-call accumulator installed by the MCP edge.
type Call struct {
	mu       sync.Mutex
	action   Action
	verb     Verb
	failed   bool
	resource resource
}

func WithCall(ctx context.Context, a Action) (context.Context, *Call) {
	c := &Call{action: a}
	return context.WithValue(ctx, callKey, c), c
}

func callFrom(ctx context.Context) *Call {
	c, _ := ctx.Value(callKey).(*Call)
	return c
}

// Action returns the call's action with the run-time verb, if one was set.
func (c *Call) Action() Action {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.action
	if c.verb != "" && !a.IsGeneric() {
		a.Verb = c.verb
	}
	return a
}

func (c *Call) Failed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failed
}

// Resource returns what the call's row may name under its own action.
func (c *Call) Resource() (Subject, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return resourceFor(c.action, c.resource)
}

// ReportResource names the thing the operation touched. Call it only after
// the access check passed and the write committed. A report with an unknown
// type or no id is dropped: only codes from the closed set are ever stored.
func ReportResource(ctx context.Context, typ Subject, id vo.Id) {
	if !typ.Valid() || id.IsZero() {
		return
	}
	if c := callFrom(ctx); c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.resource.report(typ, id.String())
		return
	}
	if e := FromContext(ctx); e != nil {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.resource.report(typ, id.String())
	}
}

type afterCommitter interface {
	AfterCommit(ctx context.Context, key any, fn func(ctx context.Context)) bool
}

type committedKey struct {
	typ Subject
	id  string
}

// ReportCommitted reports the resource once the write is durable. Call it
// right after the use case's WithTx returned nil: with no enclosing
// transaction that write is committed and the report is immediate; inside a
// caller's transaction (an import or a recurring post wrapping the use case)
// it waits for that transaction's commit and is lost on its rollback. A
// runner that cannot tell reports nothing.
func ReportCommitted(ctx context.Context, tx any, typ Subject, id vo.Id) {
	ac, ok := tx.(afterCommitter)
	if !ok {
		return
	}
	if ac.AfterCommit(ctx, committedKey{typ, id.String()}, func(ctx context.Context) { ReportResource(ctx, typ, id) }) {
		return
	}
	ReportResource(ctx, typ, id)
}

// SetVerb overrides the action's verb at run time; a verb outside the closed
// set is dropped.
func SetVerb(ctx context.Context, v Verb) {
	if !v.Valid() {
		return
	}
	if c := callFrom(ctx); c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.verb = v
		return
	}
	if e := FromContext(ctx); e != nil {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.verb = v
	}
}

// MarkFailed reports an internal failure the tool helper already handled; a
// request's outcome comes from its status, so only a Call honours it.
func MarkFailed(ctx context.Context) {
	if c := callFrom(ctx); c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.failed = true
	}
}

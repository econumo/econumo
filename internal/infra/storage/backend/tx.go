package backend

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
)

// TxManager owns a *sql.DB and provides a reentrant, savepoint-aware unit of
// work. It is the single place the app layer goes through to run work inside a
// transaction, so the rest of the code never imports database/sql directly.
//
// The same TxManager type backs both production and tests: in production the
// outermost WithTx does BEGIN/COMMIT/ROLLBACK; in tests the harness opens an
// outer transaction, stuffs it into the context (see ContextWithTx), and the
// service's own WithTx then nests as a SAVEPOINT/RELEASE so the outer rollback
// cleanly undoes everything between tests with no reseed.
type TxManager struct {
	db       *sql.DB
	postgres bool
}

func NewTxManager(db *sql.DB) *TxManager {
	return &TxManager{db: db, postgres: isPostgresDriver(db)}
}

// isPostgresDriver tells the engines apart by the driver's package, because
// TxManager is built from a bare *sql.DB at every call site.
func isPostgresDriver(db *sql.DB) bool {
	if db == nil {
		return false
	}
	t := reflect.TypeOf(db.Driver())
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t != nil && strings.HasPrefix(t.PkgPath(), "github.com/jackc/pgx")
}

// DB returns the underlying *sql.DB. Intended for wiring (migrations, health
// checks); the repo/app layers should use Querier/WithTx instead.
func (m *TxManager) DB() *sql.DB {
	return m.db
}

// txState holds the active *sql.Tx and a per-transaction monotonic counter used
// to generate unique savepoint names while nested.
type txState struct {
	tx      *sql.Tx
	savepct atomic.Int64

	mu     sync.Mutex
	values map[any]any
	hooks  []txHook
	after  []afterHook
}

type txHook struct {
	key any
	fn  func(ctx context.Context) error
}

type afterHook struct {
	key any
	fn  func(ctx context.Context)
}

// TxValue returns the value attached to the active transaction under key,
// creating it with init on first use. Nested WithTx savepoints share it.
// With no active transaction it returns (nil, false).
func (m *TxManager) TxValue(ctx context.Context, key any, init func() any) (any, bool) {
	st, ok := dbtxFromCtx(ctx)
	if !ok {
		return nil, false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.values == nil {
		st.values = map[any]any{}
	}
	v, found := st.values[key]
	if !found {
		v = init()
		st.values[key] = v
	}
	return v, true
}

// BeforeCommit registers fn once per transaction per key; it runs inside the
// transaction right before the outermost COMMIT, so its writes commit
// atomically with it and an error turns the commit into a rollback. It
// reports false when no transaction is active and the caller must act now.
// Rolling back a savepoint does not unregister hooks, so a hook may still fire
// for work that was undone; for revision bumps that only over-counts, safely.
func (m *TxManager) BeforeCommit(ctx context.Context, key any, fn func(ctx context.Context) error) bool {
	st, ok := dbtxFromCtx(ctx)
	if !ok {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, h := range st.hooks {
		if h.key == key {
			return true
		}
	}
	st.hooks = append(st.hooks, txHook{key: key, fn: fn})
	return true
}

// AfterCommit registers fn once per transaction per key; it runs right after
// the outermost COMMIT succeeds, with the context the outermost WithTx was
// given (no transaction in it), and never when the transaction rolls back.
// Work started there sees the committed rows. It reports false when no
// transaction is active. Rolling back a savepoint does not unregister it, so
// fn must tolerate rows that were undone.
func (m *TxManager) AfterCommit(ctx context.Context, key any, fn func(ctx context.Context)) bool {
	st, ok := dbtxFromCtx(ctx)
	if !ok {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, h := range st.after {
		if h.key == key {
			return true
		}
	}
	st.after = append(st.after, afterHook{key: key, fn: fn})
	return true
}

type ctxKey struct{}

type commitHookKey struct{}

// commitHook belongs to a whole request, not to one transaction, so a handler
// that opens several top-level transactions must not fire it for each.
type commitHook struct {
	fn func(ctx context.Context) error

	mu   sync.Mutex
	done bool
}

func (h *commitHook) claim() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done {
		return false
	}
	h.done = true
	return true
}

func (h *commitHook) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.done = false
}

// WithCommitHook arranges for the first top-level transaction opened under the
// returned context to run fn inside itself, after its unit of work and before
// its BeforeCommit hooks; an error rolls that transaction back. Should that
// transaction not commit, what fn wrote is gone and the next one runs it again.
// A SAVEPOINT nested in a caller-managed transaction never runs it.
func WithCommitHook(ctx context.Context, fn func(ctx context.Context) error) context.Context {
	return context.WithValue(ctx, commitHookKey{}, &commitHook{fn: fn})
}

// CommitHookDone reports whether the hook installed by WithCommitHook has run
// in a transaction that committed.
func CommitHookDone(ctx context.Context) bool {
	h, ok := ctx.Value(commitHookKey{}).(*commitHook)
	if !ok {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.done
}

// ctxWithDBTX returns a child context carrying the given txState as the active
// transaction for this unit of work.
func ctxWithDBTX(ctx context.Context, st *txState) context.Context {
	return context.WithValue(ctx, ctxKey{}, st)
}

// dbtxFromCtx pulls the active txState from ctx, reporting whether one is set.
func dbtxFromCtx(ctx context.Context) (*txState, bool) {
	st, ok := ctx.Value(ctxKey{}).(*txState)
	return st, ok
}

// InTx reports whether ctx already carries a transaction, so a WithTx under it
// would nest as a SAVEPOINT and its work commits only with the caller's.
func (m *TxManager) InTx(ctx context.Context) bool {
	_, ok := dbtxFromCtx(ctx)
	return ok
}

// ContextWithTx injects an externally-managed *sql.Tx as the active transaction
// for ctx. This is the seam the test harness uses: it opens an outer tx, calls
// ContextWithTx, runs the request through the router, and rolls the outer tx
// back at the end. Such a state never commits, so its BeforeCommit hooks never
// run. Any WithTx encountered downstream will see the active tx and
// nest via SAVEPOINT instead of opening its own BEGIN.
func ContextWithTx(ctx context.Context, tx *sql.Tx) context.Context {
	return ctxWithDBTX(ctx, &txState{tx: tx})
}

// Querier returns the DBTX bound to the current context: the active *sql.Tx if
// the call is inside a unit of work, otherwise the pooled *sql.DB. The repo
// layer calls this and hands the result to the engine's sqlc constructor
// (e.g. sqlitegen.New(qx) / pgsqlgen.New(qx)) so every query runs on the right
// executor without the repo knowing whether a transaction is in flight.
func (m *TxManager) Querier(ctx context.Context) DBTX {
	if st, ok := dbtxFromCtx(ctx); ok {
		return st.tx
	}
	return m.db
}

// WithTx runs fn inside a transaction, reentrantly.
//
//   - No active tx in ctx: open a new transaction with BeginTx, store it in a
//     child context, run fn, then COMMIT on a nil error or ROLLBACK otherwise.
//   - Active tx already in ctx: issue a uniquely-named SAVEPOINT, run fn, then
//     RELEASE the savepoint on success or ROLLBACK TO it on error. The enclosing
//     transaction stays open and its eventual outcome is decided by the
//     outermost WithTx (or, in tests, by the harness rolling back the outer tx).
//
// SAVEPOINT / RELEASE SAVEPOINT / ROLLBACK TO SAVEPOINT is identical syntax on
// both SQLite and PostgreSQL, so this is fully driver-agnostic.
func (m *TxManager) WithTx(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if st, ok := dbtxFromCtx(ctx); ok {
		return m.nested(ctx, st, fn)
	}
	return m.top(ctx, fn)
}

func (m *TxManager) top(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	st := &txState{tx: tx}
	txCtx := ctxWithDBTX(ctx, st)

	hook, _ := ctx.Value(commitHookKey{}).(*commitHook)
	hookClaimed, committed := false, false
	defer func() {
		if hookClaimed && !committed {
			hook.release()
		}
	}()

	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				err = fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
			}
			return
		}
		if cErr := tx.Commit(); cErr != nil {
			err = fmt.Errorf("commit transaction: %w", cErr)
			return
		}
		committed = true
		st.mu.Lock()
		after := append([]afterHook(nil), st.after...)
		st.mu.Unlock()
		for _, h := range after {
			h.fn(ctx)
		}
	}()

	if err = fn(txCtx); err != nil {
		return err
	}
	if hook != nil && hook.claim() {
		hookClaimed = true
		if err = hook.fn(txCtx); err != nil {
			return err
		}
	}
	st.mu.Lock()
	hooks := append([]txHook(nil), st.hooks...)
	st.mu.Unlock()
	for _, h := range hooks {
		if err = h.fn(txCtx); err != nil {
			return err
		}
	}
	return nil
}

func (m *TxManager) nested(ctx context.Context, st *txState, fn func(ctx context.Context) error) (err error) {
	name := fmt.Sprintf("sp_%d", st.savepct.Add(1))
	tx := st.tx

	if _, err = tx.ExecContext(ctx, "SAVEPOINT "+name); err != nil {
		return fmt.Errorf("create savepoint %s: %w", name, err)
	}

	defer func() {
		if p := recover(); p != nil {
			_, _ = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+name)
			panic(p)
		}
		if err != nil {
			if _, rbErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+name); rbErr != nil {
				err = fmt.Errorf("%w (rollback to savepoint %s failed: %v)", err, name, rbErr)
			}
			return
		}
		if _, rErr := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+name); rErr != nil {
			err = fmt.Errorf("release savepoint %s: %w", name, rErr)
		}
	}()

	// The savepoint shares the same active txState, so further nesting bumps the
	// same counter and produces fresh savepoint names.
	err = fn(ctx)
	return err
}

// WithReadSnapshot runs fn in a read-only transaction whose reads all see one
// snapshot: REPEATABLE READ on PostgreSQL; on SQLite a plain transaction,
// where WAL pins the snapshot at the first read. fn must not write, and no
// commit hooks run. Inside an existing transaction fn simply joins it.
func (m *TxManager) WithReadSnapshot(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, ok := dbtxFromCtx(ctx); ok {
		return fn(ctx)
	}
	var opts *sql.TxOptions
	if m.postgres {
		opts = &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	}
	tx, err := m.db.BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("begin read snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	return fn(ctxWithDBTX(ctx, &txState{tx: tx}))
}

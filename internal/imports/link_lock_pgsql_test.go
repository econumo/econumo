//go:build enginecompare

package imports_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// parkAfterLinkWrite holds its writer inside the transaction right after the
// first link write, with the row written and not yet committed.
type parkAfterLinkWrite struct {
	imports.Repository
	once    sync.Once
	parked  chan struct{}
	release chan struct{}
}

func (r *parkAfterLinkWrite) UpdateLink(ctx context.Context, l *model.ImportTransactionLink) error {
	if err := r.Repository.UpdateLink(ctx, l); err != nil {
		return err
	}
	r.once.Do(func() {
		close(r.parked)
		<-r.release
	})
	return nil
}

// onePool opens a one-connection pool over the test's schema: every other
// suite pins its database to one connection, so a second transaction could not
// even begin there.
func onePool(t *testing.T, h *harness) *sql.DB {
	t.Helper()
	ctx := context.Background()
	var schema string
	if err := h.db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatalf("read current_schema: %v", err)
	}
	raw, err := pgsql.OpenDB(os.Getenv(dbtest.PgsqlURLEnv))
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	raw.SetMaxOpenConns(1)
	if _, err := raw.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
		t.Fatalf("set search_path: %v", err)
	}
	return raw
}

// secondWriter is a service on its own pool, with that pool's backend pid.
func secondWriter(t *testing.T, h *harness) (*imports.Service, int) {
	t.Helper()
	raw2 := onePool(t, h)
	var pid int
	if err := raw2.QueryRowContext(context.Background(), "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatalf("backend pid: %v", err)
	}
	db2 := &dbtest.DB{Raw: raw2, TX: backend.NewTxManager(raw2), Engine: h.db.Engine}
	txns := &fakeTxns{db: db2, builder: h.f}
	svc := imports.NewService(importsrepo.NewRepo(db2.Engine, db2.TX), &fakeAccounts{db: db2}, &fakeConverter{}, txns, txns, newFakeEntities(), nil, db2.TX, clock{now}, imports.DefaultMatcherConfig())
	registerParsers(svc)
	return svc, pid
}

// waitOnLock reports whether the backend pid is blocked on a lock before
// done delivers or the deadline passes; a delivery from done is returned as
// returned=true.
func waitOnLock(monitor *sql.DB, pid int, done <-chan error) (blocked, returned bool, err error) {
	ctx := context.Background()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		select {
		case err = <-done:
			return false, true, err
		case <-time.After(20 * time.Millisecond):
		}
		var wait sql.NullString
		if qerr := monitor.QueryRowContext(ctx, `SELECT wait_event_type FROM pg_stat_activity WHERE pid = $1`, pid).Scan(&wait); qerr == nil && wait.String == "Lock" {
			return true, false, nil
		}
	}
	return false, false, nil
}

type linkAction func(ctx context.Context, svc *imports.Service) error

// raceOnLink runs first on the harness's pool until it has written the link,
// then second on another pool while first holds its transaction open, then
// lets first commit. It returns both outcomes and whether second returned
// while first was still open.
func raceOnLink(t *testing.T, h *harness, first, second linkAction) (firstErr, secondErr error, secondEarly bool) {
	t.Helper()
	ctx := context.Background()
	svc2, pid2 := secondWriter(t, h)
	monitor := onePool(t, h)
	park := &parkAfterLinkWrite{Repository: h.repo, parked: make(chan struct{}), release: make(chan struct{})}
	h.withRepo(park)

	firstDone := make(chan error, 1)
	go func() { firstDone <- first(ctx, h.svc) }()
	select {
	case <-park.parked:
	case err := <-firstDone:
		t.Fatalf("the first writer ended before writing the link: %v", err)
	case <-time.After(5 * time.Second):
		close(park.release)
		t.Fatal("the first writer never wrote the link")
	}

	secondDone := make(chan error, 1)
	go func() { secondDone <- second(ctx, svc2) }()
	// Never t.Fatal while the first writer is parked: the cleanup DROP SCHEMA
	// would wait on its locks. Release first, assert after.
	blocked, secondEarly, earlyErr := waitOnLock(monitor, pid2, secondDone)
	if secondEarly {
		secondErr = earlyErr
	}
	close(park.release)
	select {
	case firstErr = <-firstDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the first writer never committed")
	}
	if !secondEarly && !blocked {
		t.Fatal("the second writer never waited on a lock")
	}
	if !secondEarly {
		select {
		case secondErr = <-secondDone:
		case <-time.After(5 * time.Second):
			t.Fatal("the second writer never completed")
		}
	}
	return firstErr, secondErr, secondEarly
}

func importAction(linkID string, labelIDs ...string) linkAction {
	return func(ctx context.Context, svc *imports.Service) error {
		_, err := svc.ImportQueuedEvent(ctx, vo.MustParseId(userA), model.ImportQueuedEventRequest{LinkId: linkID, Transaction: model.CreateTransactionRequest{
			Type: "expense", Amount: vo.NewFlexString("4.75"), AccountId: acct1, Date: "2026-08-20 10:42:03", LabelIds: labelIDs,
		}})
		return err
	}
}

func skipAction(linkID string) linkAction {
	return func(ctx context.Context, svc *imports.Service) error {
		_, err := svc.SkipQueuedEvent(ctx, vo.MustParseId(userA), model.ImportLinkActionRequest{LinkId: linkID})
		return err
	}
}

func wantLinkNotQueued(t *testing.T, err error) {
	t.Helper()
	if v, ok := errs.AsValidation(err); !ok || v.MsgCode != errs.CodeImportLinkNotQueued {
		t.Fatalf("err = %v, want %s", err, errs.CodeImportLinkNotQueued)
	}
}

// wantOneImport: one transaction, the link linked to it, one association per label.
func wantOneImport(t *testing.T, h *harness, linkID string, labelIDs ...string) {
	t.Helper()
	ctx := context.Background()
	var txID string
	if n := countRows(t, h, `SELECT COUNT(*) FROM transactions WHERE account_id = ?`, acct1); n != 1 {
		t.Fatalf("transactions = %d, want 1", n)
	}
	if err := h.db.Raw.QueryRowContext(ctx, h.db.Rebind(`SELECT id FROM transactions WHERE account_id = ?`), acct1).Scan(&txID); err != nil {
		t.Fatal(err)
	}
	link, err := h.repo.GetLink(ctx, vo.MustParseId(linkID))
	if err != nil {
		t.Fatal(err)
	}
	if link.Status != model.ImportLinkStatusLinked || link.TransactionID == nil || link.TransactionID.String() != txID {
		t.Fatalf("link = %+v, want linked to %s", link, txID)
	}
	for _, label := range labelIDs {
		if n := countRows(t, h, `SELECT COUNT(*) FROM transactions_labels WHERE transaction_id = ? AND label_id = ?`, txID, label); n != 1 {
			t.Fatalf("transaction labels %s = %d, want 1", label, n)
		}
		if n := countRows(t, h, `SELECT COUNT(*) FROM import_link_applied_labels WHERE link_id = ? AND label_id = ?`, linkID, label); n != 1 {
			t.Fatalf("applied labels %s = %d, want 1", label, n)
		}
	}
}

func countRows(t *testing.T, h *harness, query string, args ...any) int {
	t.Helper()
	var n int
	if err := h.db.Raw.QueryRowContext(context.Background(), h.db.Rebind(query), args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// queuedTap is one unmapped tap and a label the user files it under.
func queuedTap(t *testing.T) (*harness, string, string) {
	t.Helper()
	h := setup(t)
	if h.db.Engine != "postgresql" {
		t.Skipf("the race needs two real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", h.db.Engine)
	}
	ingest(t, h, tap)
	q, err := h.svc.GetQueue(context.Background(), vo.MustParseId(userA))
	if err != nil || len(q.Queued) != 1 {
		t.Fatalf("queue = %+v, %v", q, err)
	}
	label := h.f.Label(fixture.Label{UserID: userA, Name: "Work"})
	return h, q.Queued[0].LinkId, label
}

func TestImportLinkSkipWaitsForAnImport(t *testing.T) {
	h, linkID, label := queuedTap(t)
	importErr, skipErr, early := raceOnLink(t, h, importAction(linkID, label), skipAction(linkID))
	if importErr != nil {
		t.Fatalf("import: %v", importErr)
	}
	if early {
		t.Fatalf("the skip returned (err=%v) while the import was still open", skipErr)
	}
	wantLinkNotQueued(t, skipErr)
	wantOneImport(t, h, linkID, label)
}

// A skipped tap can still be imported by hand, so an import that waited for a
// skip goes ahead.
func TestImportLinkImportWaitsForASkip(t *testing.T) {
	h, linkID, label := queuedTap(t)
	skipErr, importErr, early := raceOnLink(t, h, skipAction(linkID), importAction(linkID, label))
	if skipErr != nil {
		t.Fatalf("skip: %v", skipErr)
	}
	if early {
		t.Fatalf("the import returned (err=%v) while the skip was still open", importErr)
	}
	if importErr != nil {
		t.Fatalf("import after the skip: %v", importErr)
	}
	wantOneImport(t, h, linkID, label)
}

func TestImportLinkImportWaitsForAnotherImport(t *testing.T) {
	for _, sameLabel := range []bool{false, true} {
		t.Run(fmt.Sprintf("sameLabel=%v", sameLabel), func(t *testing.T) {
			h, linkID, label := queuedTap(t)
			var labels []string
			if sameLabel {
				labels = []string{label}
			}
			firstErr, secondErr, early := raceOnLink(t, h, importAction(linkID, labels...), importAction(linkID, labels...))
			if firstErr != nil {
				t.Fatalf("first import: %v", firstErr)
			}
			if early {
				t.Fatalf("the second import returned (err=%v) while the first was still open", secondErr)
			}
			wantLinkNotQueued(t, secondErr)
			wantOneImport(t, h, linkID, labels...)
		})
	}
}

// Ignoring the card skips its queued taps; a tap imported while the ignore
// waited for its lock is no longer queued and keeps its transaction.
func TestImportLinkIgnoreCardLeavesAnImportedTap(t *testing.T) {
	h, linkID, label := queuedTap(t)
	ignore := func(ctx context.Context, svc *imports.Service) error {
		_, err := svc.IgnoreAccount(ctx, vo.MustParseId(userA), model.ImportAccountActionRequest{SourceId: source, ExternalAccountId: "Apple Card"})
		return err
	}
	importErr, ignoreErr, early := raceOnLink(t, h, importAction(linkID, label), ignore)
	if importErr != nil {
		t.Fatalf("import: %v", importErr)
	}
	if early {
		t.Fatalf("the ignore returned (err=%v) while the import was still open", ignoreErr)
	}
	if ignoreErr != nil {
		t.Fatalf("ignore: %v", ignoreErr)
	}
	wantOneImport(t, h, linkID, label)
}

//go:build enginecompare

package imports_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
)

// parkAfterLinkLock holds a sync inside its account transaction right after
// it locked the mapping's link.
type parkAfterLinkLock struct {
	imports.Repository
	once    sync.Once
	parked  chan struct{}
	release chan struct{}
}

func (r *parkAfterLinkLock) LockAccountLink(ctx context.Context, id vo.Id) (*model.ImportAccountLink, error) {
	l, err := r.Repository.LockAccountLink(ctx, id)
	r.once.Do(func() {
		close(r.parked)
		<-r.release
	})
	return l, err
}

// secondBridgeWriter is secondWriter with the bridge enabled and userA
// allowed to write acctB.
func secondBridgeWriter(t *testing.T, h *harness, p *fakeProvider) (*imports.Service, int) {
	t.Helper()
	raw2 := onePool(t, h)
	var pid int
	if err := raw2.QueryRowContext(context.Background(), "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatalf("backend pid: %v", err)
	}
	db2 := &dbtest.DB{Raw: raw2, TX: backend.NewTxManager(raw2), Engine: h.db.Engine}
	txns := &fakeTxns{db: db2, builder: h.f}
	svc := imports.NewService(importsrepo.NewRepo(db2.Engine, db2.TX), &fakeAccounts{db: db2, shared: true}, &fakeConverter{}, txns, txns, newFakeEntities(), nil, db2.TX, clock{now}, imports.DefaultMatcherConfig())
	registerParsers(svc)
	svc.EnableProvider(bridgeProvider, "Example", simplefin.Parser{})
	svc.RegisterProvider(bridgeProvider, p)
	return svc, pid
}

// A remap waits for a sync that holds the mapping's link (on the source row,
// taken before any link) instead of deadlocking with it, and the in-flight
// fetch's holds never land on the new mapping.
func TestPendingLock_RemapVersusSync(t *testing.T) {
	h, p, link := bridgeHarness(t)
	if h.db.Engine != "postgresql" {
		t.Skipf("the race needs two real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", h.db.Engine)
	}
	ctx := context.Background()
	p.txs = []model.ExternalTransaction{extTx("ACT-1", "T1", "-12.50", 1755900000, "Coffee")}
	p.pending = []model.ExternalPendingTransaction{pend("H-1", "-4.50", nil)}
	svc2, pid2 := secondBridgeWriter(t, h, p)
	monitor := onePool(t, h)
	park := &parkAfterLinkLock{Repository: h.repo, parked: make(chan struct{}), release: make(chan struct{})}
	h.withRepo(park)
	enableBridge(h, p)

	syncDone := make(chan error, 1)
	go func() {
		_, err := h.svc.Sync(ctx, vo.MustParseId(userA), syncReq())
		syncDone <- err
	}()
	select {
	case <-park.parked:
	case err := <-syncDone:
		t.Fatalf("the sync ended before locking the link: %v", err)
	case <-time.After(5 * time.Second):
		close(park.release)
		t.Fatal("the sync never locked the link")
	}

	remapDone := make(chan error, 1)
	go func() {
		_, err := svc2.LinkAccount(ctx, vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: bankSource, ExternalAccountId: "ACT-1", AccountId: acctB})
		remapDone <- err
	}()
	blocked, early, earlyErr := waitOnLock(monitor, pid2, remapDone)
	var waitingOn string
	if blocked {
		_ = monitor.QueryRowContext(ctx, `SELECT query FROM pg_stat_activity WHERE pid = $1`, pid2).Scan(&waitingOn)
	}
	close(park.release)
	var syncErr, remapErr error
	select {
	case syncErr = <-syncDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the sync never committed")
	}
	if early {
		remapErr = earlyErr
	} else {
		select {
		case remapErr = <-remapDone:
		case <-time.After(10 * time.Second):
			t.Fatal("the remap never completed")
		}
	}
	for name, err := range map[string]error{"sync": syncErr, "remap": remapErr} {
		if err != nil {
			if strings.Contains(err.Error(), "deadlock") || strings.Contains(err.Error(), "40P01") {
				t.Fatalf("%s deadlocked: %v", name, err)
			}
			t.Fatalf("%s: %v", name, err)
		}
	}
	if early || !blocked {
		t.Fatalf("the remap did not wait on a lock while the sync held the link (returned early: %v)", early)
	}
	if !strings.Contains(waitingOn, "import_sources") {
		t.Fatalf("the remap waited during %q, want the source lock taken before any link", waitingOn)
	}
	l := accountLink(t, h, link)
	if l.AccountID == nil || l.AccountID.String() != acctB || l.PendingAppliedSeq != 1 {
		t.Fatalf("link = %+v, want it on acctB with the in-flight fetch's number applied", l)
	}
	wantPendingIDs(t, h, link)
	if n := rowCount(t, h, `SELECT COUNT(*) FROM transactions WHERE account_id = ?`, acct1); n != 1 {
		t.Fatalf("booked transactions = %d, want 1", n)
	}
}

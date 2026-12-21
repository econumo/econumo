//go:build enginecompare

package wipetest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

const pendingBridge = "bridge:example"

// parkPending parks a sync inside its account transaction right after the
// chosen pending lock.
type parkPending struct {
	imports.Repository
	afterSource bool
	once        sync.Once
	onPark      func()
}

func (p *parkPending) LockSourceForPending(ctx context.Context, id vo.Id) (*string, int64, error) {
	cred, seq, err := p.Repository.LockSourceForPending(ctx, id)
	if p.afterSource && err == nil {
		p.once.Do(p.onPark)
	}
	return cred, seq, err
}

func (p *parkPending) LockAccountLink(ctx context.Context, id vo.Id) (*model.ImportAccountLink, error) {
	l, err := p.Repository.LockAccountLink(ctx, id)
	if !p.afterSource && err == nil {
		p.once.Do(p.onPark)
	}
	return l, err
}

// sqlAccounts answers the imports account questions from the database on the
// sync's own connection.
type sqlAccounts struct{ tx *backend.TxManager }

func (a sqlAccounts) one(ctx context.Context, query string, out any, args ...any) error {
	err := a.tx.Querier(ctx).QueryRowContext(ctx, query, args...).Scan(out)
	if errors.Is(err, sql.ErrNoRows) {
		return errs.NewNotFound("Account not found")
	}
	return err
}

func (a sqlAccounts) AccountOwner(ctx context.Context, id vo.Id) (vo.Id, error) {
	var owner string
	if err := a.one(ctx, `SELECT user_id FROM accounts WHERE id = $1`, &owner, id.String()); err != nil {
		return vo.Id{}, err
	}
	return vo.ParseId(owner)
}

func (a sqlAccounts) HasWriteGrant(ctx context.Context, accountID, userID vo.Id) (bool, error) {
	var n int
	err := a.one(ctx, `SELECT COUNT(*) FROM accounts_access WHERE account_id = $1 AND user_id = $2 AND is_accepted AND role IN (0, 1)`, &n, accountID.String(), userID.String())
	return n > 0, err
}

func (a sqlAccounts) HasAdminGrant(context.Context, vo.Id, vo.Id) (bool, error) { return false, nil }

func (a sqlAccounts) AccountDeleted(ctx context.Context, id vo.Id) (bool, error) {
	var deleted bool
	err := a.one(ctx, `SELECT is_deleted FROM accounts WHERE id = $1`, &deleted, id.String())
	return deleted, err
}

func (a sqlAccounts) AccountCurrencyCode(ctx context.Context, id vo.Id) (string, error) {
	var code string
	err := a.one(ctx, `SELECT c.code FROM accounts a JOIN currencies c ON c.id = a.currency_id WHERE a.id = $1`, &code, id.String())
	return code, err
}

func (a sqlAccounts) AccountCurrencyID(ctx context.Context, id vo.Id) (vo.Id, error) {
	var currencyID string
	if err := a.one(ctx, `SELECT currency_id FROM accounts WHERE id = $1`, &currencyID, id.String()); err != nil {
		return vo.Id{}, err
	}
	return vo.ParseId(currencyID)
}

func (a sqlAccounts) AccountListForUser(context.Context, vo.Id) ([]model.AccountResult, error) {
	return nil, nil
}

type noTransactions struct{}

func (noTransactions) ListByAccount(context.Context, vo.Id, time.Time, time.Time) ([]*model.Transaction, error) {
	return nil, nil
}

func (noTransactions) GetByID(context.Context, vo.Id) (*model.Transaction, error) {
	return nil, errs.NewNotFound("Transaction not found")
}

// oneHoldBridge answers one booked row and one hold on ACT-1.
type oneHoldBridge struct{ currency string }

func (b oneHoldBridge) ListAccounts(context.Context, imports.Credential) ([]model.ExternalAccount, error) {
	return nil, nil
}

func (b oneHoldBridge) FetchTransactions(context.Context, imports.Credential, imports.FetchRequest) (*imports.FetchResult, error) {
	posted := day(8, 10).Unix()
	raw, _ := json.Marshal(map[string]any{"id": "T1", "posted": posted, "amount": "-12.50", "payee": "Coffee", "description": "memo"})
	at := day(8, 16)
	return &imports.FetchResult{
		Accounts:     []model.ExternalAccount{{ID: "ACT-1", Name: "Checking", Currency: b.currency, Balance: "10"}},
		Transactions: []model.ExternalTransaction{{ExternalAccountID: "ACT-1", ID: "T1", Amount: "-12.50", Posted: posted, Payee: "Coffee", Description: "memo", Raw: raw}},
		Pending:      []model.ExternalPendingTransaction{{ExternalAccountID: "ACT-1", ID: "H-1", Amount: "-4.50", Payee: "Bakery", At: &at}},
		PendingAsked: true,
	}, nil
}

func (oneHoldBridge) ClaimSetupToken(context.Context, string) (string, error) { return "", nil }

// pendingRace parks P's bridge sync into U's shared account at the chosen
// lock, starts the wipe of wipeWho's user once the sync is parked, and
// requires both to finish without a deadlock.
func pendingRace(t *testing.T, afterSource bool, wipeWho func(s pair) (id, email string)) (r *lockRig, s pair, src, link string) {
	t.Helper()
	r = newLockRig(t)
	s = seedPair(t, r.db)
	ctx := context.Background()
	f := fixture.New(t, r.db)
	src = f.ImportSource(fixture.ImportSource{UserID: s.p, Provider: pendingBridge, Name: "Example", CredentialCiphertext: "v1:iv:ct"})
	link = f.ImportAccountLink(fixture.ImportAccountLink{SourceID: src, ExternalAccountID: "ACT-1", AccountID: s.uCash})
	var currency string
	if err := r.monitor.QueryRow(`SELECT c.code FROM accounts a JOIN currencies c ON c.id = a.currency_id WHERE a.id = $1`, s.uCash).Scan(&currency); err != nil {
		t.Fatal(err)
	}
	wipeID, wipeEmail := wipeWho(s)
	if err := r.one.Users.AdminMarkDeleted(ctx, wipeEmail); err != nil {
		t.Fatalf("AdminMarkDeleted: %v", err)
	}

	parked := make(chan struct{})
	proceed, release := gate(t)
	repo := &parkPending{Repository: importsrepo.NewRepo(r.db.Engine, r.tx2), afterSource: afterSource, onPark: func() {
		close(parked)
		proceed()
	}}
	svc := imports.NewService(repo, sqlAccounts{tx: r.tx2}, nil, server.NewImportsTransactionWriter(r.two.Transactions), noTransactions{}, nil, nil,
		r.tx2, fixedClock{}, imports.DefaultMatcherConfig())
	svc.EnableProvider(pendingBridge, "Example", simplefin.Parser{})
	svc.RegisterProvider(pendingBridge, oneHoldBridge{currency: currency})

	type syncOut struct {
		res *model.SyncImportSourceResult
		err error
	}
	syncDone := make(chan syncOut, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := svc.Sync(ctx, vo.MustParseId(s.p), model.SyncImportSourceRequest{SourceId: src, AccessUrl: "https://u:p@bridge.example/simplefin", StartDate: "2026-08-01", EndDate: "2026-08-17"})
		syncDone <- syncOut{res, err}
	}()
	select {
	case <-parked:
	case out := <-syncDone:
		t.Fatalf("the sync ended before its pause: %+v, %v", out.res, out.err)
	case <-time.After(10 * time.Second):
		t.Fatal("the sync never reached its pause")
	}

	wipe := make(chan wipeResult, 1)
	go func() {
		o, err := r.one.Users.Wipe(context.Background(), vo.MustParseId(wipeID), nil)
		wipe <- wipeResult{o, err}
	}()
	r.blockedBy(t, "the wipe", r.pid1, r.pid2, make(chan error))
	release()

	var out syncOut
	select {
	case out = <-syncDone:
	case <-time.After(20 * time.Second):
		t.Fatal("the sync hung")
	}
	var res wipeResult
	select {
	case res = <-wipe:
	case <-time.After(20 * time.Second):
		t.Fatal("the wipe hung")
	}
	if sqlState(out.err) == "40P01" || sqlState(res.err) == "40P01" || isDeadlockErr(out.err) || isDeadlockErr(res.err) {
		t.Fatalf("deadlock: sync %v, wipe %v", out.err, res.err)
	}
	if out.err != nil {
		t.Fatalf("sync: %v", out.err)
	}
	if out.res.Run.ImportedCount != 1 || out.res.PendingCount != 1 {
		t.Fatalf("sync run = %+v, pendingCount %d; want the booked row and the hold written", out.res.Run, out.res.PendingCount)
	}
	if res.err != nil || res.outcome != appuser.WipeDone {
		t.Fatalf("wipe = %q, %v", res.outcome, res.err)
	}
	return r, s, src, link
}

// The account owner's wipe waits on the account key-share the sync took
// before its link, so the sync never waits on the wipe: no deadlock, and the
// account's cascade then takes the link and its hold.
func TestWipe_PendingSyncVersusAccountOwnerWipe(t *testing.T) {
	r, s, _, link := pendingRace(t, false, func(s pair) (string, string) { return s.u, s.uEmail })
	if count(t, r.db, `SELECT COUNT(*) FROM accounts WHERE id = ?`, s.uCash) != 0 {
		t.Fatal("U's account survived the wipe")
	}
	if count(t, r.db, `SELECT COUNT(*) FROM import_account_links WHERE id = ?`, link) != 0 {
		t.Fatal("the link to U's account survived the wipe")
	}
	if count(t, r.db, `SELECT COUNT(*) FROM import_pending_transactions WHERE account_link_id = ?`, link) != 0 {
		t.Fatal("the hold survived the wipe")
	}
}

// The source owner's wipe waits on the user key-share the sync took first.
func TestWipe_PendingSyncVersusSourceOwnerWipe(t *testing.T) {
	r, _, src, link := pendingRace(t, true, func(s pair) (string, string) { return s.p, "p@lock.test" })
	if count(t, r.db, `SELECT COUNT(*) FROM import_sources WHERE id = ?`, src) != 0 {
		t.Fatal("the source survived the wipe")
	}
	if count(t, r.db, `SELECT COUNT(*) FROM import_account_links WHERE source_id = ?`, src) != 0 {
		t.Fatal("the source's links survived the wipe")
	}
	if count(t, r.db, `SELECT COUNT(*) FROM import_pending_transactions WHERE account_link_id = ?`, link) != 0 {
		t.Fatal("the hold survived the wipe")
	}
}

// parkLinkWrite parks a link-account right before it writes the link.
type parkLinkWrite struct {
	imports.Repository
	once   sync.Once
	onPark func()
}

func (p *parkLinkWrite) InsertAccountLink(ctx context.Context, l *model.ImportAccountLink) error {
	p.once.Do(p.onPark)
	return p.Repository.InsertAccountLink(ctx, l)
}

// Mapping P's bridge account onto U's shared account takes the account's
// key-share before the link is written, so U's wipe waits for the mapping to
// commit instead of deleting the account under it; its cascade then takes the
// new link.
func TestWipe_LinkAccountVersusAccountOwnerWipe(t *testing.T) {
	r := newLockRig(t)
	s := seedPair(t, r.db)
	ctx := context.Background()
	f := fixture.New(t, r.db)
	src := f.ImportSource(fixture.ImportSource{UserID: s.p, Provider: pendingBridge, Name: "Example", CredentialCiphertext: "v1:iv:ct"})
	if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
		t.Fatalf("AdminMarkDeleted: %v", err)
	}

	parked := make(chan struct{})
	proceed, release := gate(t)
	repo := &parkLinkWrite{Repository: importsrepo.NewRepo(r.db.Engine, r.tx2), onPark: func() {
		close(parked)
		proceed()
	}}
	svc := imports.NewService(repo, sqlAccounts{tx: r.tx2}, nil, server.NewImportsTransactionWriter(r.two.Transactions), noTransactions{}, nil, nil,
		r.tx2, fixedClock{}, imports.DefaultMatcherConfig())
	svc.EnableProvider(pendingBridge, "Example", simplefin.Parser{})

	linkDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := svc.LinkAccount(ctx, vo.MustParseId(s.p), model.LinkImportAccountRequest{SourceId: src, ExternalAccountId: "ACT-1", AccountId: s.uCash})
		linkDone <- err
	}()
	select {
	case <-parked:
	case err := <-linkDone:
		t.Fatalf("link-account ended before its pause: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("link-account never reached its pause")
	}

	wipe := make(chan wipeResult, 1)
	wipeFinished := make(chan error, 1)
	go func() {
		o, err := r.one.Users.Wipe(context.Background(), vo.MustParseId(s.u), nil)
		wipe <- wipeResult{o, err}
		wipeFinished <- err
	}()
	r.blockedBy(t, "the wipe", r.pid1, r.pid2, wipeFinished)
	release()

	select {
	case err := <-linkDone:
		if err != nil {
			t.Fatalf("link-account: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("link-account hung")
	}
	var res wipeResult
	select {
	case res = <-wipe:
	case <-time.After(20 * time.Second):
		t.Fatal("the wipe hung")
	}
	if res.err != nil || res.outcome != appuser.WipeDone {
		t.Fatalf("wipe = %q, %v", res.outcome, res.err)
	}
	if count(t, r.db, `SELECT COUNT(*) FROM import_account_links WHERE source_id = ?`, src) != 0 {
		t.Fatal("the link to U's account survived the wipe")
	}
}

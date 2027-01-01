//go:build enginecompare

package wipetest

import (
	"context"
	"sync"
	"testing"

	appaccount "github.com/econumo/econumo/internal/account"
	accountrepo "github.com/econumo/econumo/internal/account/repo"
	connectionrepo "github.com/econumo/econumo/internal/connection/repo"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

// wipingLookup runs a whole wipe before the first owner it resolves, which is
// after the list has read its accounts.
type wipingLookup struct {
	appaccount.UserLookup
	once sync.Once
	wipe func()
}

func (l *wipingLookup) GetOwner(ctx context.Context, userID string) (model.OwnerView, error) {
	l.once.Do(l.wipe)
	return l.UserLookup.GetOwner(ctx, userID)
}

func (r *yieldRig) wipeNow(t *testing.T, userID string) {
	t.Helper()
	if out, err := r.one.Users.Wipe(context.Background(), vo.MustParseId(userID), nil); err != nil || out != appuser.WipeDone {
		t.Errorf("Wipe = %q, %v", out, err)
	}
}

// P's account list shows U's shared account; U is wiped after the list read
// its accounts and before it resolves their owners.
func TestWipe_AccountListReadsOneSnapshot(t *testing.T) {
	r := newYieldRig(t)
	s := seedPair(t, r.db)
	ctx := context.Background()
	if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
		t.Fatal(err)
	}
	engine := r.db.Engine
	svc := appaccount.NewService(
		accountrepo.NewRepo(engine, r.tx2), accountrepo.NewFolderRepo(engine, r.tx2), accountrepo.NewAccessRepo(engine, r.tx2),
		server.NewAccountCurrencyLookup(currencyrepo.New(engine, r.tx2)),
		&wipingLookup{UserLookup: server.NewUserOwnerLookup(userrepo.NewRepo(engine, r.tx2)), wipe: func() { r.wipeNow(t, s.u) }},
		connectionrepo.NewAccountAccessResolver(connectionrepo.NewRepo(engine, r.tx2)), r.tx2, fixedClock{},
	)
	owners := func() map[string]string {
		t.Helper()
		list, err := svc.AccountListForUser(ctx, vo.MustParseId(s.p))
		if err != nil {
			t.Fatalf("P's account list failed: %v", err)
		}
		out := map[string]string{}
		for _, a := range list {
			out[a.Id] = a.Owner.Name
		}
		return out
	}
	if got := owners(); len(got) != 2 || got[s.uCash] != "U" || got[s.pCash] != "P" {
		t.Fatalf("the list during the wipe = %v, want both accounts with their owners", got)
	}
	if got := owners(); len(got) != 1 || got[s.pCash] != "P" {
		t.Fatalf("the list after the wipe = %v, want P's account only", got)
	}
}

// P changes a transaction U wrote on P's account, and U is wiped right after
// the commit: the change is saved, so the answer must not be an error.
func TestWipe_AuthorGoneRightAfterTheCommit(t *testing.T) {
	for _, tc := range []string{"update", "delete", "move"} {
		t.Run(tc, func(t *testing.T) {
			r := newYieldRig(t)
			s := seedPair(t, r.db)
			ctx := context.Background()
			txID := fixture.New(t, r.db).Transaction(fixture.Transaction{UserID: s.u, AccountID: s.pCash, Type: 0, Amount: "12", SpentAt: day(8, 10)})
			if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
				t.Fatal(err)
			}
			hooked := backend.WithCommitHook(ctx, func(txCtx context.Context) error {
				if !r.tx2.AfterCommit(txCtx, t, func(context.Context) { r.wipeNow(t, s.u) }) {
					t.Error("the commit hook ran outside a transaction")
				}
				return nil
			})
			p := vo.MustParseId(s.p)
			var item model.TransactionResult
			var err error
			switch tc {
			case "update":
				var res *model.UpdateTransactionResult
				if res, err = r.two.Transactions.UpdateTransaction(hooked, p, model.UpdateTransactionRequest{Id: txID,
					Type: "expense", Amount: vo.NewFlexString("13"), AccountId: s.pCash, Date: "2026-08-10 12:00:00"}); err == nil {
					item = res.Item
				}
			case "delete":
				var res *model.DeleteTransactionResult
				if res, err = r.two.Transactions.DeleteTransaction(hooked, p, model.DeleteTransactionRequest{Id: txID}); err == nil {
					item = res.Item
				}
			case "move":
				var res *model.MoveTransactionResult
				if res, err = r.two.Transactions.MoveTransaction(hooked, p, model.MoveTransactionRequest{Id: txID,
					AccountId: s.pCash, FromDate: "2026-08-10", Date: "2026-08-11"}); err == nil {
					item = res.Items[0]
				}
			}
			if err != nil {
				t.Fatalf("the %s was saved but answered %v", tc, err)
			}
			if item.Id != txID || item.Author.Name != "U" {
				t.Fatalf("answered transaction %s by %q, want %s by U", item.Id, item.Author.Name, txID)
			}
			if count(t, r.db, `SELECT COUNT(*) FROM users WHERE id = ?`, s.u) != 0 {
				t.Fatal("U was not wiped before the answer")
			}
		})
	}
}

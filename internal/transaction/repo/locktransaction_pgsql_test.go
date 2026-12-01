//go:build enginecompare

package repo_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	transactionrepo "github.com/econumo/econumo/internal/transaction/repo"
)

// The hand-edit lock serializes writers but lets the FOR KEY SHARE of a
// foreign key check (an import link inserted for the transaction) through.
func TestLockTransactionRow_PassesKeyShareWaitsForWriter(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA, Name: "u"})
	f.Account(fixture.Account{ID: acct1, CurrencyID: usdID, UserID: userA, Name: "A", Icon: "x"})
	id := f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Amount: "4.75"})
	lock := func(ctx context.Context, tx *backend.TxManager) error {
		return transactionrepo.NewRepo(db.Engine, tx).LockRow(ctx, vo.MustParseId(id))
	}
	dbtest.AssertLockPassesKeyShare(t, db, "transactions", id, lock)
	dbtest.AssertLockWaitsForWriter(t, db, "transactions", id, lock)
}

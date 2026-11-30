//go:build enginecompare

package repo_test

import (
	"context"
	"testing"

	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// A foreign key check (inserting a link to the transaction) takes FOR KEY
// SHARE: the row lock lets it through, or a sync adopting the transaction
// would deadlock with the AI job or a bulk edit holding the lock.
func TestLockTransactionRow_PassesAKeyShareHolder(t *testing.T) {
	db, id := lockSeed(t)
	dbtest.AssertLockPassesKeyShare(t, db, "transactions", id, func(ctx context.Context, tx *backend.TxManager) error {
		return importsrepo.NewRepo(db.Engine, tx).LockTransactionRow(ctx, vo.MustParseId(id))
	})
}

func TestLockTransactionRow_WaitsForAnotherWriter(t *testing.T) {
	db, id := lockSeed(t)
	dbtest.AssertLockWaitsForWriter(t, db, "transactions", id, func(ctx context.Context, tx *backend.TxManager) error {
		return importsrepo.NewRepo(db.Engine, tx).LockTransactionRow(ctx, vo.MustParseId(id))
	})
}

func lockSeed(t *testing.T) (*dbtest.DB, string) {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA, Email: "a@example.test", Name: "A"})
	f.Account(fixture.Account{ID: acct1, UserID: userA, CurrencyID: usdID, Name: "Card"})
	return db, f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Amount: "4.75"})
}

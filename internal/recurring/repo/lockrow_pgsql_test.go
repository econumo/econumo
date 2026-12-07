//go:build enginecompare

package repo_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	recurringrepo "github.com/econumo/econumo/internal/recurring/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// A post's transaction insert holds FOR KEY SHARE on the template through
// recurring_id; the delete's lock must wait for it rather than pass and then
// deadlock in the DELETE.
func TestRecurringLockRowForDelete_WaitsForAKeyShareHolder(t *testing.T) {
	db := dbtest.New(t)
	seed(t, fixture.New(t, db))
	if err := recurringrepo.NewRepo(db.Engine, db.TX).Save(context.Background(), template(rtA)); err != nil {
		t.Fatalf("Save: %v", err)
	}
	dbtest.AssertLockWaitsForKeyShare(t, db, "recurring_transactions", rtA, func(ctx context.Context, tx *backend.TxManager) error {
		return recurringrepo.NewRepo(db.Engine, tx).LockRowForDelete(ctx, vo.MustParseId(rtA))
	})
}

//go:build enginecompare

package repo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// The wipe reads the Apple token under a row lock, so a returning sign-in's
// token update waits for the wipe and the token revoked is the one deleted.
func TestIdentityRepo_WipeReadLocksTheRowAgainstATokenUpdate(t *testing.T) {
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("locks are only observable on PostgreSQL; engine is %q", db.Engine)
	}
	ctx := context.Background()
	uid := vo.MustParseId(fixture.New(t, db).User(fixture.User{}))
	r := NewIdentityRepo(db.Engine, db.TX)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	id := model.NewIdentity(r.NextIdentity(), uid, model.OAuthProviderApple, "https://appleid.apple.com", "sub", "a@example.test", now)
	old := "v1:old"
	id.RefreshTokenEnc = &old
	if n, err := r.InsertIfCurrent(ctx, id, 0); err != nil || n != 1 {
		t.Fatalf("insert %d %v", n, err)
	}

	raw2 := db.OpenPool(t)
	tx2 := backend.NewTxManager(raw2)
	r2 := NewIdentityRepo(db.Engine, tx2)

	var updateErr error
	err := db.TX.WithTx(ctx, func(ctx context.Context) error {
		if _, err := r.GetRefreshToken(ctx, uid, model.OAuthProviderApple); err != nil {
			return err
		}
		updateErr = tx2.WithTx(context.Background(), func(ctx context.Context) error {
			if _, err := tx2.Querier(ctx).ExecContext(ctx, `SET LOCAL lock_timeout = '300ms'`); err != nil {
				return err
			}
			fresh := "v1:new"
			id.RefreshTokenEnc = &fresh
			_, err := r2.UpdateIfCurrent(ctx, id, 0)
			return err
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	if !errors.As(updateErr, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("the token update did not wait for the wipe's read: %v", updateErr)
	}
}

package idempotency_test

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/idempotency"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

func newStore(t *testing.T) (*idempotency.Store, *dbtest.DB, *fakeClock) {
	t.Helper()
	db := dbtest.New(t)
	clock := &fakeClock{t: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)}
	return idempotency.NewStore(db.Engine, db.TX, clock), db, clock
}

func TestInsertThenFind(t *testing.T) {
	s, _, _ := newStore(t)
	ctx := context.Background()
	user := vo.NewId()
	resource := vo.NewId().String()

	if err := s.Insert(ctx, user, "key-1", resource); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	got, found, err := s.Find(ctx, user, "key-1")
	if err != nil || !found || got != resource {
		t.Fatalf("Find = %q, %v, %v; want %q, true, nil", got, found, err, resource)
	}

	if err := s.Insert(ctx, user, "key-2", ""); err != nil {
		t.Fatalf("Insert empty: %v", err)
	}
	got, found, err = s.Find(ctx, user, "key-2")
	if err != nil || !found || got != "" {
		t.Fatalf("Find empty = %q, %v, %v; want \"\", true, nil", got, found, err)
	}

	if _, found, err = s.Find(ctx, user, "missing"); err != nil || found {
		t.Fatalf("Find missing = %v, %v; want false, nil", found, err)
	}
}

func TestFindIsPerUser(t *testing.T) {
	s, _, _ := newStore(t)
	ctx := context.Background()
	a, b := vo.NewId(), vo.NewId()
	if err := s.Insert(ctx, a, "shared", ""); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.Find(ctx, b, "shared"); err != nil || found {
		t.Fatalf("other user's Find = %v, %v; want false, nil", found, err)
	}
}

func TestInsertDuplicateErrors(t *testing.T) {
	s, _, _ := newStore(t)
	ctx := context.Background()
	user := vo.NewId()
	if err := s.Insert(ctx, user, "dup", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Insert(ctx, user, "dup", ""); err == nil {
		t.Fatal("second Insert of the same key succeeded; want an error")
	}
}

func TestDelete(t *testing.T) {
	s, _, _ := newStore(t)
	ctx := context.Background()
	user := vo.NewId()
	if err := s.Insert(ctx, user, "gone", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, user, "gone"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, found, _ := s.Find(ctx, user, "gone"); found {
		t.Fatal("key still found after Delete")
	}
	if err := s.Delete(ctx, user, "gone"); err != nil {
		t.Fatalf("Delete of a missing key: %v", err)
	}
}

func TestMaybePurgeRemovesOnlyOlderThanNinetyDays(t *testing.T) {
	s, _, clock := newStore(t)
	ctx := context.Background()
	user := vo.NewId()
	start := clock.t

	clock.t = start.Add(-91 * 24 * time.Hour)
	if err := s.Insert(ctx, user, "old", ""); err != nil {
		t.Fatal(err)
	}
	clock.t = start.Add(-89 * 24 * time.Hour)
	if err := s.Insert(ctx, user, "recent", ""); err != nil {
		t.Fatal(err)
	}

	clock.t = start
	s.MaybePurge(ctx)
	if _, found, _ := s.Find(ctx, user, "old"); found {
		t.Error("91-day-old key survived the purge")
	}
	if _, found, _ := s.Find(ctx, user, "recent"); !found {
		t.Error("89-day-old key was purged")
	}

	// A second call within 10 minutes deletes nothing, even for a row that is
	// already older than ninety days; after 10 minutes it does.
	clock.t = start.Add(-91 * 24 * time.Hour)
	if err := s.Insert(ctx, user, "old2", ""); err != nil {
		t.Fatal(err)
	}
	clock.t = start.Add(5 * time.Minute)
	s.MaybePurge(ctx)
	if _, found, _ := s.Find(ctx, user, "old2"); !found {
		t.Error("purge ran again within 10 minutes")
	}
	clock.t = start.Add(11 * time.Minute)
	s.MaybePurge(ctx)
	if _, found, _ := s.Find(ctx, user, "old2"); found {
		t.Error("purge did not run after 10 minutes")
	}
}

func TestDeleteByUser(t *testing.T) {
	s, _, _ := newStore(t)
	ctx := context.Background()
	gone, kept := vo.NewId(), vo.NewId()
	for _, k := range []string{"a", "b"} {
		if err := s.Insert(ctx, gone, k, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Insert(ctx, kept, "a", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteByUser(ctx, gone); err != nil {
		t.Fatalf("DeleteByUser: %v", err)
	}
	for _, k := range []string{"a", "b"} {
		if _, found, err := s.Find(ctx, gone, k); err != nil || found {
			t.Errorf("deleted user's key %q: found=%v err=%v", k, found, err)
		}
	}
	if _, found, err := s.Find(ctx, kept, "a"); err != nil || !found {
		t.Errorf("other user's key: found=%v err=%v", found, err)
	}
}

// A wipe that runs inside a keyed request: the request's commit hook inserts
// the key after the wipe's work, so DeleteByUser must remove it again right
// before COMMIT, or a row naming the deleted user would outlive it.
func TestDeleteByUserAlsoRemovesTheRequestsKeyAtCommit(t *testing.T) {
	s, db, _ := newStore(t)
	user, other := vo.NewId(), vo.NewId()
	ctx := backend.WithCommitHook(context.Background(), func(txCtx context.Context) error {
		if err := s.Insert(txCtx, user, "request-key", ""); err != nil {
			return err
		}
		return s.Insert(txCtx, other, "other-key", "")
	})
	if err := db.TX.WithTx(ctx, func(ctx context.Context) error { return s.DeleteByUser(ctx, user) }); err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if !backend.CommitHookDone(ctx) {
		t.Fatal("the commit hook did not run")
	}
	if _, found, err := s.Find(context.Background(), user, "request-key"); err != nil || found {
		t.Fatalf("the request's key for the deleted user: found=%v err=%v", found, err)
	}
	if _, found, err := s.Find(context.Background(), other, "other-key"); err != nil || !found {
		t.Fatalf("another user's key: found=%v err=%v", found, err)
	}
}

func TestDeleteByUserOutsideATransaction(t *testing.T) {
	s, _, _ := newStore(t)
	user := vo.NewId()
	if err := s.Insert(context.Background(), user, "k", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteByUser(context.Background(), user); err != nil {
		t.Fatalf("DeleteByUser: %v", err)
	}
	if _, found, err := s.Find(context.Background(), user, "k"); err != nil || found {
		t.Fatalf("found=%v err=%v", found, err)
	}
}

// Hooks outlive a rolled-back savepoint: were a wipe ever nested and undone
// while its outer transaction committed, the deferred delete must not remove
// the keys of a user who still exists.
func TestDeleteByUserKeepsTheKeysOfAUserWhoStillExists(t *testing.T) {
	s, db, _ := newStore(t)
	user := vo.MustParseId(fixture.New(t, db).User(fixture.User{Email: "kept@idempotency.test"}))
	ctx := backend.WithCommitHook(context.Background(), func(txCtx context.Context) error {
		return s.Insert(txCtx, user, "request-key", "")
	})
	if err := db.TX.WithTx(ctx, func(ctx context.Context) error { return s.DeleteByUser(ctx, user) }); err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if _, found, err := s.Find(context.Background(), user, "request-key"); err != nil || !found {
		t.Fatalf("the key of a user who still exists: found=%v err=%v; want it kept", found, err)
	}
}

func TestDeleteByUserRemovesTheKeysOnceTheUserRowIsGone(t *testing.T) {
	s, db, _ := newStore(t)
	user := vo.MustParseId(fixture.New(t, db).User(fixture.User{Email: "wiped@idempotency.test"}))
	ctx := backend.WithCommitHook(context.Background(), func(txCtx context.Context) error {
		return s.Insert(txCtx, user, "request-key", "")
	})
	if err := db.TX.WithTx(ctx, func(ctx context.Context) error {
		if err := s.DeleteByUser(ctx, user); err != nil {
			return err
		}
		_, err := db.TX.Querier(ctx).ExecContext(ctx, db.Rebind(`DELETE FROM users WHERE id = ?`), user.String())
		return err
	}); err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if _, found, err := s.Find(context.Background(), user, "request-key"); err != nil || found {
		t.Fatalf("the key of the deleted user: found=%v err=%v; want it gone", found, err)
	}
}

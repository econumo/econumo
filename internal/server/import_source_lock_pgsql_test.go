//go:build enginecompare

package server_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

type createSourceOutcome struct {
	id  string
	err error
}

// Two connects of one provider for one user, each on its own connection,
// both arriving while a third transaction holds the user row: without the
// row lock each reads "no source" and inserts its own.
func TestCreateSource_SecondConnectWaitsForTheFirst(t *testing.T) {
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("the race needs separate connections; engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	ctx := context.Background()
	var schema string
	if err := db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatalf("read current_schema: %v", err)
	}
	open := func() *sql.DB {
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
	owner := fixture.New(t, db).User(fixture.User{Name: "Owner", Email: "owner@sourcelock.test"})

	type caller struct {
		built *server.Built
		pid   int
	}
	callers := make([]caller, 2)
	for i := range callers {
		raw := open()
		cfg := config.Config{DatabaseDriver: db.Engine, CurrencyBase: "USD", RateLimitWindow: 15 * time.Minute}
		built, err := server.BuildWithServices(cfg, raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)})
		if err != nil {
			t.Fatalf("BuildWithServices: %v", err)
		}
		callers[i].built = built
		if err := raw.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&callers[i].pid); err != nil {
			t.Fatalf("backend pid: %v", err)
		}
	}
	monitor := open()

	blocker, err := open().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback() }()
	// LockRow's mode: FOR UPDATE would also block the source insert's foreign-key
	// check, so a connect without the row lock would wait too.
	if _, err := blocker.ExecContext(ctx, `SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE`, owner); err != nil {
		t.Fatalf("hold the user row: %v", err)
	}

	out := make(chan createSourceOutcome, len(callers))
	for _, c := range callers {
		go func() {
			res, err := c.built.Imports.CreateSource(ctx, vo.MustParseId(owner), model.CreateImportSourceRequest{
				Provider: model.ImportProviderSimpleFIN, Name: "Bank", CredentialCiphertext: "v1:x"})
			o := createSourceOutcome{err: err}
			if res != nil {
				o.id = res.Item.Id
			}
			out <- o
		}()
	}
	// Never t.Fatal while the blocker holds the row: record, release, assert.
	var waitErr error
	for i, c := range callers {
		if waitErr = waitForLock(monitor, c.pid, out); waitErr != nil {
			waitErr = fmt.Errorf("connect %d: %w", i+1, waitErr)
			break
		}
	}
	if err := blocker.Commit(); err != nil {
		t.Fatalf("release the user row: %v", err)
	}
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	var got []createSourceOutcome
	for range callers {
		select {
		case o := <-out:
			got = append(got, o)
		case <-time.After(10 * time.Second):
			t.Fatal("a connect never finished")
		}
	}
	for i, o := range got {
		if o.err != nil {
			t.Fatalf("connect %d: %v", i+1, o.err)
		}
	}
	if got[0].id == "" || got[0].id != got[1].id {
		t.Errorf("connects returned %q and %q, want one source", got[0].id, got[1].id)
	}
	var n int
	if err := monitor.QueryRowContext(ctx, `SELECT COUNT(*) FROM import_sources WHERE user_id = $1 AND provider = $2`, owner, model.ImportProviderSimpleFIN).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d import_sources rows, want 1", n)
	}
}

// waitForLock polls until the backend pid waits on a lock; a connect that
// finishes first never waited.
func waitForLock(monitor *sql.DB, pid int, done <-chan createSourceOutcome) error {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case o := <-done:
			return fmt.Errorf("a connect finished (err=%v) while the user row was held", o.err)
		default:
		}
		var wait sql.NullString
		if err := monitor.QueryRow(`SELECT wait_event_type FROM pg_stat_activity WHERE pid = $1`, pid).Scan(&wait); err != nil {
			return fmt.Errorf("pg_stat_activity: %w", err)
		}
		if wait.String == "Lock" {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("never waited on a lock within 5s")
}

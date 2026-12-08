//go:build enginecompare

package server

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
)

// A send holds the user's row while it stores an app notification; an
// uninstall that starts meanwhile waits for it and then leaves nothing behind.
func TestUninstallWaitsForTheUserRowThenLeavesNothing(t *testing.T) {
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("row locks need real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var schema string
	if err := db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	open := func() *sql.DB {
		raw, err := pgsql.OpenDB(os.Getenv(dbtest.PgsqlURLEnv))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = raw.Close() })
		raw.SetMaxOpenConns(1)
		if _, err := raw.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	sender, monitor := open(), open()
	db.Raw.SetMaxOpenConns(4)

	r := newAppRig(t, db)
	r.fetcher.setNotifications(true)
	if _, err := r.auth.RefreshApp(ctx, r.notes); err != nil {
		t.Fatal(err)
	}
	r.register(t, "waits@example.test", "waits-password-1")
	session := r.login(t, "waits@example.test", "waits-password-1")
	r.writeToken(t, session)
	p := r.principal(t, session)
	var approval string
	if err := db.Raw.QueryRowContext(ctx, "SELECT approval_id FROM oauth_app_installs WHERE user_id = $1 AND client_id = $2",
		p.UserID.String(), r.notes.String()).Scan(&approval); err != nil {
		t.Fatal(err)
	}

	held, err := sender.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	var holderPID int
	if err := held.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	row := vo.NewId().String()
	now := time.Now().UTC().Truncate(time.Second)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{p.UserID.String()}},
		{`INSERT INTO notifications (id, user_id, kind, state, client_id, approval_id, app_notification_id, app_text, expires_at,
			first_seen_at, activated_at, updated_at) VALUES ($1, $2, 'app', 'active', $3, $4, 'k1', 'Hello', $5, $6, $6, $6)`,
			[]any{row, p.UserID.String(), r.notes.String(), approval, now.AddDate(0, 0, 7), now}},
		{`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at)
			VALUES ($1, $2, $3, 'pending', $4)`, []any{row, vo.NewId().String(), model.ProviderTelegram, now}},
	} {
		if _, err := held.ExecContext(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	done := make(chan error, 1)
	go func() {
		_, err := r.auth.UninstallApp(ctx, p.UserID, p.TokenID, model.AppIDRequest{ID: r.notes.String()})
		done <- err
	}()
	for {
		var waiting bool
		if err := monitor.QueryRowContext(ctx,
			"SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY (pg_blocking_pids(pid)))", holderPID).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the uninstall finished while the user's row was locked: %v", err)
		case <-ctx.Done():
			t.Fatal("the uninstall never waited for the user's row")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := held.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("the uninstall did not finish after the user's row was released")
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND kind = 'app'", p.UserID); n != 0 {
		t.Fatalf("%d app notifications left", n)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?", row); n != 0 {
		t.Fatalf("%d deliveries left", n)
	}
}

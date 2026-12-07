//go:build enginecompare

package server_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

type tabAnswer struct {
	status int
	data   map[string]any
	err    error
}

func postTab(url, token, path, key string, body any) tabAnswer {
	raw, err := json.Marshal(body)
	if err != nil {
		return tabAnswer{err: err}
	}
	req, err := http.NewRequest(http.MethodPost, url+path, strings.NewReader(string(raw)))
	if err != nil {
		return tabAnswer{err: err}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return tabAnswer{err: err}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var env map[string]any
	if err := json.Unmarshal(b, &env); err != nil {
		return tabAnswer{status: resp.StatusCode, err: fmt.Errorf("%s", b)}
	}
	data, _ := env["data"].(map[string]any)
	if resp.StatusCode != http.StatusOK {
		data = env
	}
	return tabAnswer{status: resp.StatusCode, data: data}
}

// Two tabs send save-accounts under two keys at once, each through its own
// server and connection: the user row lock lets one create the accounts and
// the other find the step done, so both answer the same map over one row per
// account.
func TestOnboardingConcurrentTabs_SaveAccounts(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	if e.db.Engine != "postgresql" {
		t.Skipf("the race needs two real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", e.db.Engine)
	}
	ctx := context.Background()
	var schema string
	if err := e.db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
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
	raw2 := open()
	holder, monitor := open(), open()
	seams := server.Seams{
		Clock:   stepClock{t: stepNow},
		Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar),
		OnboardingRunner: func(job func()) {
			job()
		},
		OnboardingScheduler: e.schedule,
	}
	ts2 := httptest.NewServer(server.BuildAPI(baseTestConfig(e.db.Engine), raw2, seams))
	t.Cleanup(ts2.Close)

	pid := func(db *sql.DB) int {
		var p int
		if err := db.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&p); err != nil {
			t.Fatalf("backend pid: %v", err)
		}
		return p
	}
	pids := []int{pid(e.db.Raw), pid(raw2)}

	// The barrier: a third connection holds the user row, so both requests
	// reach the step's lock before either can take it.
	lock, err := holder.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.ExecContext(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, e.user); err != nil {
		_ = lock.Rollback()
		t.Fatal(err)
	}
	body := accountsBody(e.eur, nil, [4]string{"w", "Wallet", "10", e.eur}, [4]string{"c", "Card", "", e.eur})
	answers := make(chan tabAnswer, 2)
	for _, url := range []string{e.url, ts2.URL} {
		go func() { answers <- postTab(url, e.token, "/api/v1/onboarding/save-accounts", fixture.NewID(), body) }()
	}
	// Never t.Fatal while the row is held: the cleanup DROP SCHEMA would wait
	// on it. Release first, assert after.
	waiting := 0
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		waiting = 0
		for _, p := range pids {
			var wait sql.NullString
			if err := monitor.QueryRowContext(ctx, `SELECT wait_event_type FROM pg_stat_activity WHERE pid = $1`, p).Scan(&wait); err == nil && wait.String == "Lock" {
				waiting++
			}
		}
		if waiting == len(pids) {
			break
		}
	}
	if err := lock.Commit(); err != nil {
		t.Fatal(err)
	}
	if waiting != len(pids) {
		t.Fatalf("%d of %d requests waited on the user row", waiting, len(pids))
	}

	var maps []map[string]string
	for range pids {
		select {
		case a := <-answers:
			if a.err != nil || a.status != 200 {
				t.Fatalf("answer %d: %v %v", a.status, a.data, a.err)
			}
			maps = append(maps, stringMap(t, a.data["accounts"]))
		case <-time.After(10 * time.Second):
			t.Fatal("a request never answered")
		}
	}
	if len(maps[0]) != 2 || maps[0]["w"] != maps[1]["w"] || maps[0]["c"] != maps[1]["c"] || len(maps[1]) != 2 {
		t.Fatalf("maps = %v", maps)
	}
	for _, name := range []string{"Wallet", "Card"} {
		if n := e.count(`SELECT COUNT(*) FROM accounts WHERE user_id = ? AND name = ?`, e.user, name); n != 1 {
			t.Fatalf("%s rows = %d", name, n)
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM transactions`); n != 1 {
		t.Fatalf("transactions = %d, want one opening correction", n)
	}
	if e.budgetCount() != 1 || e.onboarding() != "accounts" || e.keyRows() != 2 {
		t.Fatalf("budgets %d, onboarding %q, idempotency keys %d", e.budgetCount(), e.onboarding(), e.keyRows())
	}
}

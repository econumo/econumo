//go:build enginecompare

package server

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// Two tabs saving opposite orders write the same places in opposite order:
// without the user row lock they deadlock.
func TestSetAppOrder_TwoTabs_PostgreSQL(t *testing.T) {
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("row locks need real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	r := newAppRig(t, db)
	r.register(t, "placed@example.test", "placed-password-1")
	session := r.login(t, "placed@example.test", "placed-password-1")
	ids := []string{r.notes.String()}
	f := fixture.New(t, db)
	for i := range 7 {
		ids = append(ids, f.OAuthClient(fixture.OAuthClient{Name: "App", RedirectURIs: []string{}, IsGlobal: true,
			AppOrigin: fmt.Sprintf("https://app%d.example.test", i)}))
	}
	for _, id := range ids {
		if status, out := r.json(t, "POST", "/api/v1/apps/install-app", session, map[string]any{"id": id}); status != 200 {
			t.Fatalf("install-app: %d %v", status, out)
		}
	}
	back := slices.Clone(ids)
	slices.Reverse(back)

	db.Raw.SetMaxOpenConns(4)

	for range 20 {
		var wg sync.WaitGroup
		for _, order := range [][]string{ids, back, ids, back} {
			wg.Go(func() {
				status, out := r.json(t, "POST", "/api/v1/apps/set-app-order", session, map[string]any{"ids": order})
				if status != 200 {
					t.Errorf("set-app-order: %d %v", status, out)
				}
			})
		}
		wg.Wait()
		if t.Failed() {
			t.FailNow()
		}
	}
}

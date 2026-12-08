package apiparity

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
)

// TestSmoke_Catalogue replays every catalogue scenario against the REAL
// production handler (server.BuildAPI) on a fresh sqlite DB and compares each
// normalized response against the committed golden file. Regenerate goldens
// with: UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ — then INSPECT the
// diff before committing: a golden change means observable behavior changed.
func TestSmoke_Catalogue(t *testing.T) {
	for _, sc := range Catalogue() {
		sc := sc
		t.Run(sc.Name, func(t *testing.T) {
			h := NewHarness(t, dbtest.NewSQLite(t), sc.HarnessOptions()...)
			calls := sc.Calls()
			statuses, bodies := h.Replay(t, calls)

			var got strings.Builder
			for i, c := range calls {
				if c.ExpectStatus == 0 && !strings.HasPrefix(c.Label, "err:") && (statuses[i] < 200 || statuses[i] > 299) {
					t.Errorf("[%s] expected 2xx, got %d: %s", c.Label, statuses[i], bodies[i])
				}
				path := c.Path
				if c.GoldenPath != "" {
					path = c.GoldenPath
				}
				fmt.Fprintf(&got, "== %s %s %s [%s] -> %d\n%s\n", c.Label, c.Method, path, c.Auth, statuses[i], NormalizeGolden(bodies[i]))
			}

			golden := filepath.Join("testdata", "golden", sc.Name+".golden")
			if os.Getenv("UPDATE_GOLDEN") != "" {
				if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, []byte(got.String()), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("missing golden %s (run with UPDATE_GOLDEN=1): %v", golden, err)
			}
			if string(want) != got.String() {
				t.Errorf("golden mismatch for %s.\n--- want\n%s\n--- got\n%s", sc.Name, want, got.String())
			}
		})
	}
}

func TestReplay_IdempotencyKeyReplayAssertions(t *testing.T) {
	const key = "0193a000-0000-7000-8000-00000000f001"
	var first string
	create := func(label string) Call {
		return Call{Label: label, Method: "POST", Path: "/api/v1/transaction/create-transaction", Auth: "owner",
			IdempotencyKey: key,
			Body: map[string]any{
				"id": "e0000000-0000-0000-0000-0000000000f1", "type": "expense", "amount": "5.00",
				"accountId": OwnerAccount, "categoryId": CatFood, "date": "2026-07-31 10:00:00",
			}}
	}
	h := NewHarness(t, dbtest.NewSQLite(t))
	firstCall := create("create")
	firstCall.CaptureIDInto = &first
	replay := create("err:replay")
	replay.ExpectStatus = 409
	replay.ExpectResourceID = &first
	statuses, _ := h.Replay(t, []Call{firstCall, replay})
	if statuses[0] != 200 || statuses[1] != 409 {
		t.Fatalf("statuses = %v, want [200 409]", statuses)
	}

	wrong := "not-the-id"
	bad := Call{ExpectStatus: 200, ExpectResourceID: &wrong}
	if msgs := bad.expectationFailures(409, []byte(`{"resourceId":"`+first+`"}`)); len(msgs) != 2 {
		t.Fatalf("wrong status and resource id: got %v, want 2 failures", msgs)
	}
	if msgs := (Call{ExpectNoResourceID: true}).expectationFailures(409, []byte(`{"resourceId":"x"}`)); len(msgs) != 1 {
		t.Fatalf("ExpectNoResourceID with a resourceId: got %v, want 1 failure", msgs)
	}
	if msgs := (Call{ExpectNoResourceID: true}).expectationFailures(409, []byte(`{"errors":{}}`)); len(msgs) != 0 {
		t.Fatalf("ExpectNoResourceID without one: got %v", msgs)
	}
}

package cli

import (
	"errors"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"reflect"
	"strings"
	"testing"
)

func TestParseReassignArgs(t *testing.T) {
	valid := []struct {
		args []string
		want reassignArgs
	}{
		{[]string{"--categories", "a@b.c"}, reassignArgs{categories: true, email: "a@b.c"}},
		{[]string{"--categories", "--all", "--dry-run"}, reassignArgs{categories: true, all: true, dryRun: true}},
		{[]string{"--dry-run", "a@b.c", "--categories"}, reassignArgs{categories: true, dryRun: true, email: "a@b.c"}},
		{[]string{"-vv", "--categories", "-q", "a@b.c", "-v", "-vvv"}, reassignArgs{categories: true, email: "a@b.c"}},
	}
	for _, c := range valid {
		got, err := parseReassignArgs(c.args)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: got %+v, %v; want %+v", c.args, got, err, c.want)
		}
	}
	invalid := [][]string{
		{},
		{"a@b.c"},
		{"--categories"},
		{"--categories", "--all", "a@b.c"},
		{"--categories", "--bogus", "x@y.z"},
		{"--categories", "a@b.c", "d@e.f"},
	}
	for _, args := range invalid {
		_, err := parseReassignArgs(args)
		if err == nil || !strings.HasPrefix(err.Error(), "usage: econumo icons:reassign") {
			t.Errorf("%v: want usage error, got %v", args, err)
		}
	}
}

func TestIconsReassignWithoutDecisionModel(t *testing.T) {
	cliEnvDB(t)
	code, stdout, _ := runApp(t, "icons:reassign", "--categories", "--all")
	if code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	if !strings.Contains(stdout, "AI decisions are not configured") {
		t.Fatalf("stdout = %q, want the not-configured hint", stdout)
	}
}

func TestIconsReassignUnknownEmail(t *testing.T) {
	cliEnvDB(t)
	t.Setenv("ECONUMO_AI_DSN", "openrouter://key@openrouter.ai?model=chat&decision_model=decide")
	code, _, _ := runApp(t, "icons:reassign", "--categories", "nobody@example.test")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
}

func TestIconsReassignUsageError(t *testing.T) {
	cliEnvDB(t)
	if code, _, _ := runApp(t, "icons:reassign", "--all"); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
}

func TestIconsReassignUnknownEmailWithoutDecisionModel(t *testing.T) {
	cliEnvDB(t)
	code, _, _ := runApp(t, "icons:reassign", "--categories", "nobody@example.test")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
}

func TestErrDetail(t *testing.T) {
	if got := errDetail(&ai.HTTPError{StatusCode: 402}); got != "*ai.HTTPError, status 402" {
		t.Errorf("http error: %q", got)
	}
	if got := errDetail(errors.New("secret text")); got != "*errors.errorString" {
		t.Errorf("plain error: %q", got)
	}
}

func TestDryRunWording(t *testing.T) {
	res := &model.IconReassignResult{Changes: []model.IconReassignChange{{ID: "x"}}, Kept: 2}
	if got := userLine("u1", res, false); got != "u1: 1 changed, 2 kept" {
		t.Errorf("%q", got)
	}
	if got := userLine("u1", res, true); got != "u1: 1 would change, 2 kept" {
		t.Errorf("%q", got)
	}
	if got := doneLine(3, 1, 0, false); got != "Done: 3 users changed, 1 skipped, 0 failed" {
		t.Errorf("%q", got)
	}
	if got := doneLine(3, 1, 0, true); got != "Done: 3 users would change, 1 skipped, 0 failed" {
		t.Errorf("%q", got)
	}
}

func TestPrintReassign(t *testing.T) {
	res := &model.IconReassignResult{Changes: []model.IconReassignChange{{ID: "x", From: "a", To: "b"}}, Kept: 1}
	cases := []struct {
		name   string
		res    *model.IconReassignResult
		err    error
		dryRun bool
		want   string
		out    reassignOutcome
	}{
		{"applied", res, nil, false, "u: 1 changed, 1 kept\n", outcomeChanged},
		{"dry run", res, nil, true, "u: 1 would change, 1 kept\n  x: a -> b\n", outcomeChanged},
		{"skipped", &model.IconReassignResult{Skipped: true}, nil, false, "u: skipped (AI off)\n", outcomeSkipped},
		{"failed", nil, &ai.HTTPError{StatusCode: 402}, false, "u: failed (*ai.HTTPError, status 402)\n", outcomeFailed},
		{"failed after writes", res, errors.New("boom"), false, "u: failed (*errors.errorString) after 1 changed, 1 kept\n", outcomeFailed},
	}
	for _, c := range cases {
		var b strings.Builder
		if got := printReassign(&b, "u", c.res, c.err, c.dryRun); got != c.out || b.String() != c.want {
			t.Errorf("%s: outcome %v, output %q; want %v, %q", c.name, got, b.String(), c.out, c.want)
		}
	}
}

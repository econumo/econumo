package cli

import (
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

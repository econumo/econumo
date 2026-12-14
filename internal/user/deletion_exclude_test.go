package user_test

import (
	"testing"

	appuser "github.com/econumo/econumo/internal/user"
)

func TestExcludeList_Matches(t *testing.T) {
	cases := []struct {
		name    string
		entries []string
		email   string
		want    bool
	}{
		{"exact", []string{"keep@x.test"}, "keep@x.test", true},
		{"exact other", []string{"keep@x.test"}, "other@x.test", false},
		{"case entry", []string{"Keep@X.test"}, "keep@x.test", true},
		{"case email", []string{"keep@x.test"}, "KEEP@x.TEST", true},
		{"spaces", []string{"  keep@x.test "}, " keep@x.test  ", true},
		{"prefix", []string{"qa-*"}, "qa-one@x.test", true},
		{"prefix miss", []string{"qa-*"}, "xqa-one@x.test", false},
		{"suffix", []string{"*@example.org"}, "anyone@example.org", true},
		{"suffix miss", []string{"*@example.org"}, "anyone@example.org.test", false},
		{"plus tag", []string{"tester+*@example.com"}, "tester+a@example.com", true},
		{"plus empty tag", []string{"tester+*@example.com"}, "tester+@example.com", true},
		{"plus long tag", []string{"tester+*@example.com"}, "Tester+Long.Tag@Example.com", true},
		{"plus no tag", []string{"tester+*@example.com"}, "tester@example.com", false},
		{"plus longer domain", []string{"tester+*@example.com"}, "tester+a@example.com.evil.test", false},
		{"plus prefixed", []string{"tester+*@example.com"}, "xtester+a@example.com", false},
		{"multi star", []string{"a*b*c@x.test"}, "a1b2c@x.test", true},
		{"multi star empty runs", []string{"a*b*c@x.test"}, "abc@x.test", true},
		{"multi star order", []string{"a*b*c@x.test"}, "acb@x.test", false},
		{"double star", []string{"a**@x.test"}, "abc@x.test", true},
		{"double star empty", []string{"a**@x.test"}, "a@x.test", true},
		{"lone star", []string{"*"}, "anyone@x.test", true},
		{"no overlap", []string{"ab*ba"}, "aba", false},
		{"no overlap abba", []string{"ab*ba"}, "abba", true},
		{"no overlap abxba", []string{"ab*ba"}, "abxba", true},
		{"dot literal", []string{"a.b@x.test"}, "aXb@x.test", false},
		{"question literal", []string{"a?b@x.test"}, "axb@x.test", false},
		{"question exact", []string{"a?b@x.test"}, "a?b@x.test", true},
		{"plus literal", []string{"a+b@x.test"}, "aab@x.test", false},
		{"star crosses at", []string{"a*test"}, "a@x.test", true},
		{"kelvin sign kept", []string{"K*@example.com"}, "kate@example.com", false},
		{"non-ascii exact", []string{"Ünïcode@example.com"}, "ünïcode@example.com", true},
		{"empty list", nil, "keep@x.test", false},
		{"empty entries", []string{"", "  "}, "keep@x.test", false},
		{"empty email", []string{"*"}, "", false},
		{"blank email", []string{"*"}, "   ", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := appuser.NewExcludeList(tc.entries).Matches(tc.email); got != tc.want {
				t.Fatalf("NewExcludeList(%q).Matches(%q) = %v, want %v", tc.entries, tc.email, got, tc.want)
			}
		})
	}
}

func TestExcludeList_ZeroValue(t *testing.T) {
	var l appuser.ExcludeList
	if l.Matches("keep@x.test") {
		t.Fatal("zero value matched")
	}
}

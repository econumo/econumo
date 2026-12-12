package i18ntest

import (
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/shared/activity"
)

func TestActivityKeysCovered(t *testing.T) {
	var wanted []string
	for _, s := range activity.Subjects() {
		wanted = append(wanted, "apps.activity.subject."+string(s), "apps.activity.subjects."+string(s))
	}
	for _, v := range activity.Verbs() {
		wanted = append(wanted, "apps.activity.verb."+string(v))
	}
	want := map[string]bool{}
	for _, key := range wanted {
		want[key] = true
	}
	prefixes := []string{"apps.activity.subject.", "apps.activity.subjects.", "apps.activity.verb."}

	for _, lang := range languages {
		cat := catalogue(t, lang)
		for _, key := range wanted {
			if strings.TrimSpace(cat[key]) == "" {
				t.Errorf("%s.json: missing or empty %s", lang, key)
			}
		}
		for _, key := range sortedKeys(cat) {
			for _, p := range prefixes {
				if strings.HasPrefix(key, p) && !want[key] {
					t.Errorf("%s.json: %s names no activity code", lang, key)
				}
			}
		}
	}
}

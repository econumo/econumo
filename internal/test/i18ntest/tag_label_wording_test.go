package i18ntest

import (
	"regexp"
	"strings"
	"testing"
)

// A tag and a label are different things in the app, and some languages have one
// everyday word that fits both. Each entry is the word reserved for a label.
var labelWords = map[string]string{
	"es": "etiqueta",
	"fr": "étiquette",
}

func TestTagTextsDoNotSayLabel(t *testing.T) {
	tagWord := regexp.MustCompile(`(?i)\btags?\b`)
	labelWord := regexp.MustCompile(`(?i)\blabels?\b`)
	en := catalogue(t, "en")
	for lang, word := range labelWords {
		cat := catalogue(t, lang)
		for _, key := range sortedKeys(en) {
			if !tagWord.MatchString(en[key]) || labelWord.MatchString(en[key]) {
				continue
			}
			if strings.Contains(strings.ToLower(cat[key]), word) {
				t.Errorf("%s.json: %s is about tags but says %q: %q", lang, key, word, cat[key])
			}
		}
	}
}

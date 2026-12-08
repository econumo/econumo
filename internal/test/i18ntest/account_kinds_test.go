package i18ntest

import (
	"testing"

	"github.com/econumo/econumo/internal/model"
)

// The SPA builds accounts.kind.<key> from the served ACCOUNT_KINDS, which no
// t('...') literal scan can see.
func TestAccountKindLabelsExist(t *testing.T) {
	for _, lang := range languages {
		cat := catalogue(t, lang)
		for _, k := range model.AccountKinds() {
			key := "accounts.kind." + string(k.Key)
			if cat[key] == "" {
				t.Errorf("%s.json: missing %s", lang, key)
			}
		}
	}
}

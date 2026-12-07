package server_test

import (
	"testing"

	"github.com/econumo/econumo/icons"
	"github.com/econumo/econumo/internal/model"
)

// model cannot import icons (archtest), so it keeps its own copy of the
// placeholder name.
func TestPlaceholderIconMatchesCatalogue(t *testing.T) {
	if model.PlaceholderIcon != icons.Placeholder {
		t.Fatalf("model.PlaceholderIcon = %q, icons.Placeholder = %q", model.PlaceholderIcon, icons.Placeholder)
	}
	for name, icon := range map[string]string{
		"DefaultIcon": model.DefaultIcon, "ImportCategoryIcon": model.ImportCategoryIcon, "ImportAccountIcon": model.ImportAccountIcon,
	} {
		if icon != model.PlaceholderIcon {
			t.Errorf("model.%s = %q, want the placeholder", name, icon)
		}
	}
}

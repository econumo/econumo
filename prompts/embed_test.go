package prompts

import (
	"io/fs"
	"strings"
	"testing"
)

func TestPromptFiles(t *testing.T) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 9 {
		t.Fatalf("want 9 prompt files, got %d", len(entries))
	}
	for _, e := range entries {
		if strings.TrimSpace(load(e.Name())) == "" {
			t.Errorf("%s is empty", e.Name())
		}
	}
}

func TestPlaceholdersSubstituted(t *testing.T) {
	for name, text := range map[string]string{
		"Suggest": Suggest, "Payee": Payee, "MatchText": MatchText, "ImportColumns": ImportColumns,
		"CategoryIcons": CategoryIcons, "AccountIcons": AccountIcons, "SuggestIcon": SuggestIcon,
	} {
		if strings.TrimSpace(text) == "" {
			t.Errorf("%s is empty", name)
		}
		if strings.Contains(text, "{{") || strings.Contains(text, "}}") {
			t.Errorf("%s keeps a placeholder", name)
		}
	}
	// Savings is a per-account decision instruction: its placeholders are
	// filled for each account it asks about.
	for _, p := range []string{"{{key}}", "{{name}}", "{{currency}}"} {
		if strings.Count(Savings, p) != 1 {
			t.Errorf("Savings must carry %s once", p)
		}
	}
	if rest := strings.NewReplacer("{{key}}", "", "{{name}}", "", "{{currency}}", "").Replace(Savings); strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		t.Error("Savings keeps an unknown placeholder")
	}
	if !strings.Contains(CategoryIcons, "Use only icons from this list: ") {
		t.Error("icon rules missing from CategoryIcons")
	}
}

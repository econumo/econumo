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
	if len(entries) != 10 {
		t.Fatalf("want 10 prompt files, got %d", len(entries))
	}
	for _, e := range entries {
		if strings.TrimSpace(load(e.Name())) == "" {
			t.Errorf("%s is empty", e.Name())
		}
	}
}

func TestPlaceholdersSubstituted(t *testing.T) {
	for name, text := range map[string]string{
		"Suggest": Suggest, "MatchText": MatchText, "ImportColumns": ImportColumns, "ReadStatement": ReadStatement,
	} {
		if strings.TrimSpace(text) == "" {
			t.Errorf("%s is empty", name)
		}
		if strings.Contains(text, "{{") || strings.Contains(text, "}}") {
			t.Errorf("%s keeps a placeholder", name)
		}
	}
	// The decision instructions are filled for each item they ask about, and
	// ClassifyFile once per request.
	for name, tc := range map[string]struct {
		text         string
		placeholders []string
	}{
		"Savings":       {Savings, []string{"{{key}}", "{{name}}", "{{currency}}"}},
		"Payee":         {Payee, []string{"{{payee}}", "{{merchants}}"}},
		"CategoryIcons": {CategoryIcons, []string{"{{key}}", "{{name}}"}},
		"AccountIcons":  {AccountIcons, []string{"{{key}}", "{{name}}"}},
		"EnvelopeIcons": {EnvelopeIcons, []string{"{{key}}", "{{name}}"}},
		"ClassifyFile":  {ClassifyFile, []string{"{{newCategories}}"}},
	} {
		rest := tc.text
		for _, p := range tc.placeholders {
			if strings.Count(tc.text, p) != 1 {
				t.Errorf("%s must carry %s once", name, p)
			}
			rest = strings.ReplaceAll(rest, p, "")
		}
		if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
			t.Errorf("%s keeps an unknown placeholder", name)
		}
	}
}

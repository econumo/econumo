// Package prompts embeds the AI system prompts and decision instructions as
// Markdown files; each file is exactly the text the model receives, apart from
// the {{...}} placeholders and the trailing newline. The decision instructions
// (Savings, CategoryIcons, AccountIcons, EnvelopeIcons, Payee) keep theirs ({{key}},
// {{name}}, Savings' {{currency}}, Payee's {{payee}} and {{merchants}}): their
// callers fill them for each item they ask about. ClassifyFile keeps
// {{newCategories}}, filled once per request.
package prompts

import (
	"embed"
	"strings"
)

//go:embed *.md
var files embed.FS

func load(name string) string {
	b, err := files.ReadFile(name)
	if err != nil {
		panic("prompts: " + err.Error())
	}
	return strings.TrimRight(string(b), "\n")
}

var (
	Suggest       = load("suggest.md")
	Payee         = load("payee.md")
	MatchText     = load("match_text.md")
	Savings       = load("savings.md")
	ImportColumns = load("import_columns.md")
	CategoryIcons = load("category_icons.md")
	AccountIcons  = load("account_icons.md")
	EnvelopeIcons = load("envelope_icons.md")
	ReadStatement = load("read_statement.md")
	ClassifyFile  = load("classify_file.md")
)

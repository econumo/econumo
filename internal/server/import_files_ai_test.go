package server_test

import (
	"net/url"
	"testing"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
)

// The CSV wizard's column detection asks the AI only while "Analyze import
// files" is on; off, it answers empty roles without a call.
func TestSuggestImportColumns_FollowsTheImportFilesSwitch(t *testing.T) {
	completer := &recordingCompleter{reply: func() (string, error) {
		return `{"date":{"header":"Datum","sure":true}}`, nil
	}}
	e := newOnbEnv(t, stepNow, func(_ *config.Config, s *server.Seams) { s.TransactionCompleter = completer })
	path := "/api/v1/transaction/suggest-import-columns?columns=" + url.QueryEscape(`[{"name":"Datum","type":"date","negatives":false}]`)

	if status, data := e.get(path); status != 200 || data["roles"].(map[string]any)["date"] != "Datum" {
		t.Fatalf("on: status %d: %v", status, data)
	}
	no := "0"
	e.f.Option(e.user, model.OptionAIImportFiles, &no)
	status, data := e.get(path)
	if status != 200 || len(data["roles"].(map[string]any)) != 0 {
		t.Fatalf("off: status %d: %v", status, data)
	}
	if n := len(completer.prompts); n != 1 {
		t.Fatalf("AI calls = %d, want 1 (none while off)", n)
	}
}

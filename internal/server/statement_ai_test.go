package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
)

type fakeStatementReader struct {
	mu    sync.Mutex
	calls int
}

func (f *fakeStatementReader) CompleteParts(context.Context, string, string, []ai.Part, *ai.Schema, ai.CallOptions) (ai.Reply, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return ai.Reply{Content: `{"rows":[{"date":"01.02.2026","description":"Coffee","amount":"-3.50","currency":"EUR"}]}`, FinishReason: "stop"}, nil
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func postStatement(t *testing.T, e *onbEnv, filename string, data []byte) (int, map[string]any) {
	t.Helper()
	return postStatementForm(t, e, func(w *multipart.Writer) {
		fw, err := w.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(data)
	})
}

func postStatementForm(t *testing.T, e *onbEnv, fill func(*multipart.Writer)) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	fill(w)
	w.Close()
	req, err := http.NewRequest(http.MethodPost, e.url+"/api/v1/transaction/read-statement", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	if resp.StatusCode == http.StatusOK {
		data, _ := env["data"].(map[string]any)
		return resp.StatusCode, data
	}
	return resp.StatusCode, env
}

func statementEnv(t *testing.T) (*onbEnv, *fakeStatementReader) {
	t.Helper()
	fake := &fakeStatementReader{}
	e := newOnbEnv(t, stepNow, func(_ *config.Config, s *server.Seams) { s.TransactionStatementReader = fake })
	return e, fake
}

const unsupportedText = "This file type is not supported. Use a PDF, an image (JPEG, PNG, WebP) or a text file."

func fieldMessage(data map[string]any) string {
	errsMap, _ := data["errors"].(map[string]any)
	list, _ := errsMap["file"].([]any)
	if len(list) == 0 {
		return ""
	}
	return list[0].(string)
}

func TestReadStatement_PDFGivesRows(t *testing.T) {
	e, fake := statementEnv(t)
	status, data := postStatement(t, e, "march.pdf", []byte("%PDF-1.4 fake"))
	rows, _ := data["rows"].([]any)
	if status != 200 || len(rows) != 1 || fake.calls != 1 {
		t.Fatalf("status %d rows %v calls %d: %v", status, rows, fake.calls, data)
	}
}

func TestReadStatement_SizeLimit(t *testing.T) {
	e, fake := statementEnv(t)
	const limit = 10 << 20
	pad := func(n int) []byte { return append([]byte("%PDF-1.4 "), bytes.Repeat([]byte("a"), n-9)...) }

	if status, data := postStatement(t, e, "exact.pdf", pad(limit)); status != 200 {
		t.Fatalf("exactly 10 MiB: status %d: %v", status, data)
	}
	if fake.calls != 1 {
		t.Fatalf("calls = %d, want 1", fake.calls)
	}
	status, data := postStatement(t, e, "big.pdf", pad(limit+1))
	if status != 400 || fieldMessage(data) != unsupportedText {
		t.Fatalf("10 MiB + 1: status %d: %v", status, data)
	}
	if fake.calls != 1 {
		t.Fatalf("oversized file reached the AI: calls = %d", fake.calls)
	}
}

func TestReadStatement_FormProblems(t *testing.T) {
	e, fake := statementEnv(t)
	status, data := postStatementForm(t, e, func(w *multipart.Writer) { w.WriteField("other", "x") })
	if status != 400 || fieldMessage(data) != unsupportedText {
		t.Fatalf("no file part: status %d: %v", status, data)
	}
	// a body over the request cap fails in transfer, whatever the file part holds
	status, data = postStatementForm(t, e, func(w *multipart.Writer) {
		w.WriteField("pad", strings.Repeat("a", 12<<20))
		fw, _ := w.CreateFormFile("file", "march.pdf")
		fw.Write([]byte("%PDF-1.4 fake"))
	})
	if msg, _ := data["message"].(string); status != 400 || msg != "The statement could not be read. Try another file or enter the transactions another way." {
		t.Fatalf("body over the cap: status %d: %v", status, data)
	}
	if fake.calls != 0 {
		t.Fatalf("calls = %d, want 0", fake.calls)
	}
}

func TestReadStatement_OptedOutIsUnavailable(t *testing.T) {
	e, fake := statementEnv(t)
	no := "0"
	e.f.Option(e.user, model.OptionAIImportFiles, &no)
	status, data := postStatement(t, e, "march.pdf", []byte("%PDF-1.4 fake"))
	if status != 400 || fake.calls != 0 {
		t.Fatalf("status %d calls %d: %v", status, fake.calls, data)
	}
	if msg, _ := data["message"].(string); msg != "Reading statements with AI is not available." {
		t.Fatalf("message = %q", msg)
	}
}

func TestReadStatement_ReadonlyUserIs402(t *testing.T) {
	e, fake := statementEnv(t)
	if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE users SET access_until = ? WHERE id = ?`), stepNow.Add(-24*time.Hour), e.user); err != nil {
		t.Fatal(err)
	}
	status, data := postStatement(t, e, "march.pdf", []byte("%PDF-1.4 fake"))
	if status != 402 || fake.calls != 0 {
		t.Fatalf("status %d calls %d: %v", status, fake.calls, data)
	}
}

func TestReadStatement_LogsNeverCarryTheFile(t *testing.T) {
	logs := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e, _ := statementEnv(t)
	const nameMarker, textMarker = "NAMEMARKER-9f3a", "TEXTMARKER-7c1d"
	postStatement(t, e, nameMarker+".txt", []byte("01.02.2026 "+textMarker+" -3.50"))
	postStatement(t, e, nameMarker+".bin", []byte{0x00, 0x01, 0x02, []byte(textMarker)[0]})
	out := logs.String()
	if !strings.Contains(out, "read-statement") {
		t.Fatalf("no request log captured:\n%s", out)
	}
	for _, m := range []string{nameMarker, textMarker} {
		if strings.Contains(out, m) {
			t.Fatalf("log carries %q:\n%s", m, out)
		}
	}
}

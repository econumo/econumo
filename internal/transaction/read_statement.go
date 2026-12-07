package transaction

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/prompts"
)

// RateScopeImportStatement caps the statement readings per user: each is a
// large paid AI call.
const RateScopeImportStatement = "import-statement"

const (
	readStatementTimeout   = 90 * time.Second
	readStatementMaxTokens = 8000
)

var (
	errStatementUnavailable = &errs.ValidationError{Msg: "Reading statements with AI is not available.", MsgCode: errs.CodeTransactionStatementUnavailable}
	errStatementUnreadable  = &errs.ValidationError{Msg: "The statement could not be read. Try another file or enter the transactions another way.", MsgCode: errs.CodeTransactionStatementUnreadable}
)

// StatementUnsupportedError is the fixed refusal for a file that cannot be read
// as a statement, shared with the upload handler.
func StatementUnsupportedError() error {
	return errs.NewValidation("Validation failed", errs.FieldError{
		Key:     "file",
		Message: "This file type is not supported. Use a PDF, an image (JPEG, PNG, WebP) or a text file.",
		Code:    errs.CodeTransactionStatementUnsupported,
	})
}

// StatementUnreadableError is the fixed refusal for an upload that failed in
// transfer, shared with the upload handler.
func StatementUnreadableError() error { return errStatementUnreadable }

var statementSchema = func() *ai.Schema {
	body, err := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"rows": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"date":        map[string]any{"type": "string"},
						"description": map[string]any{"type": "string"},
						"amount":      map[string]any{"type": "string"},
						"currency":    map[string]any{"type": []string{"string", "null"}},
					},
					"required":             []string{"date", "description", "amount", "currency"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"rows"},
		"additionalProperties": false,
	})
	if err != nil {
		panic(err)
	}
	return &ai.Schema{Name: "statement_rows", JSON: body}
}()

// DetectStatementKind sniffs the bytes, never the client's name or type:
// "pdf", "image" (JPEG, PNG or WebP, with its mime) or "text" (valid UTF-8
// without control characters other than tab, line breaks and form feed, which
// is what keeps archives and other binaries out).
func DetectStatementKind(data []byte) (kind, mime string, ok bool) {
	switch {
	case len(data) == 0:
		return "", "", false
	case bytes.HasPrefix(data, []byte("%PDF-")):
		return "pdf", "application/pdf", true
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image", "image/jpeg", true
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image", "image/png", true
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image", "image/webp", true
	}
	if !utf8.Valid(data) {
		return "", "", false
	}
	for _, b := range data {
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' && b != '\f' {
			return "", "", false
		}
	}
	return "text", "text/plain", true
}

// CheckStatementAccess is the gate the handler runs before it reads the
// upload, so a refused caller never costs a transfer. It takes the caller's
// rate-limit slot here, in one step with the check (Reserve), so neither an
// upload that turns out unreadable nor a burst of simultaneous requests gets
// past the limit; an opted-out caller is refused before and reserves nothing.
func (s *Service) CheckStatementAccess(ctx context.Context, userID vo.Id) error {
	if s.statementAI == nil || s.statementFacts == nil {
		reqctx.AddLogAttr(ctx, "outcome", "no_ai")
		return errStatementUnavailable
	}
	facts, err := s.statementFacts.AIFacts(ctx, userID)
	if err != nil {
		logStatementFailure(ctx, userID, err)
		return errStatementUnreadable
	}
	if facts.ImportFilesAIInactive() {
		reqctx.AddLogAttr(ctx, "outcome", "opted_out")
		return errStatementUnavailable
	}
	if s.statementLimiter != nil {
		err := s.statementLimiter.Allow(ctx, RateScopeImportStatement, userID.String())
		if err == nil {
			err = s.statementLimiter.Reserve(RateScopeImportStatement, userID.String())
		}
		if err != nil {
			reqctx.AddLogAttr(ctx, "outcome", "rate_limited")
			return err
		}
	}
	return nil
}

// ReadStatement turns a statement file into rows through the AI, after
// CheckStatementAccess took the caller's slot. Only the language and the file
// go out. Every error is fixed text: neither the file,
// the reply nor a provider message can reach an error or a log.
func (s *Service) ReadStatement(ctx context.Context, userID vo.Id, req model.ReadStatementRequest) (*model.ReadStatementResult, error) {
	if s.statementAI == nil || s.statementFacts == nil {
		reqctx.AddLogAttr(ctx, "outcome", "no_ai")
		return nil, errStatementUnavailable
	}
	facts, err := s.statementFacts.AIFacts(ctx, userID)
	if err != nil {
		logStatementFailure(ctx, userID, err)
		return nil, errStatementUnreadable
	}
	if facts.ImportFilesAIInactive() {
		reqctx.AddLogAttr(ctx, "outcome", "opted_out")
		return nil, errStatementUnavailable
	}
	kind, mime, ok := DetectStatementKind(req.Data)
	if !ok {
		reqctx.AddLogAttr(ctx, "outcome", "unsupported")
		reqctx.AddLogAttr(ctx, "bytes", len(req.Data))
		return nil, StatementUnsupportedError()
	}
	reqctx.AddLogAttr(ctx, "kind", kind)
	reqctx.AddLogAttr(ctx, "bytes", len(req.Data))

	language := facts.Language
	if language == "" {
		language = "en"
	}
	header, err := json.Marshal(struct {
		Language string `json:"language"`
	}{language})
	if err != nil {
		return nil, errStatementUnreadable
	}
	parts := []ai.Part{{Text: string(header)}}
	opts := ai.CallOptions{MaxTokens: readStatementMaxTokens}
	switch kind {
	case "pdf":
		parts = append(parts, ai.Part{FileName: "statement.pdf", FileData: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(req.Data)})
		opts.PDFEngine = "native"
	case "image":
		parts = append(parts, ai.Part{ImageURL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(req.Data)})
	default:
		parts = append(parts, ai.Part{Text: string(req.Data)})
	}

	callCtx, cancel := context.WithTimeout(ctx, readStatementTimeout)
	defer cancel()
	reply, err := s.statementAI.CompleteParts(callCtx, userID.String(), prompts.ReadStatement, parts, statementSchema, opts)
	if err != nil {
		logStatementFailure(ctx, userID, err)
		return nil, errStatementUnreadable
	}
	var truncated bool
	switch reply.FinishReason {
	case "stop":
	case "length":
		truncated = true
	default:
		reqctx.AddLogAttr(ctx, "outcome", "failed")
		reason := "other"
		if reply.FinishReason == "" {
			reason = "missing"
		}
		slog.WarnContext(ctx, "statement reading failed", "user_id", userID.String(), "err_type", "unexpected_finish_reason", "finish_reason", reason)
		return nil, errStatementUnreadable
	}
	rows, err := recoverRows(reply.Content, truncated)
	if err != nil {
		reqctx.AddLogAttr(ctx, "outcome", "failed")
		slog.WarnContext(ctx, "statement reading failed", "user_id", userID.String(), "err_type", "unusable_reply")
		return nil, errStatementUnreadable
	}
	if len(rows) == 0 {
		reqctx.AddLogAttr(ctx, "outcome", "empty")
		return nil, errStatementUnreadable
	}
	out := &model.ReadStatementResult{Rows: make([][3]string, len(rows)), Complete: 1}
	if truncated {
		out.Complete = 0
	}
	currencies := make([]string, len(rows))
	for i, r := range rows {
		out.Rows[i] = [3]string{r.Date, r.Description, r.Amount}
		if r.Currency != nil {
			currencies[i] = *r.Currency
		}
	}
	out.Currency = mostFrequentCurrency(currencies)
	reqctx.AddLogAttr(ctx, "outcome", "read")
	reqctx.AddLogAttr(ctx, "rows", len(out.Rows))
	reqctx.AddLogAttr(ctx, "complete", out.Complete)
	return out, nil
}

// logStatementFailure never logs the error text: a provider message can echo
// the file.
func logStatementFailure(ctx context.Context, userID vo.Id, err error) {
	reqctx.AddLogAttr(ctx, "outcome", "failed")
	if errors.Is(err, context.Canceled) {
		return
	}
	slog.WarnContext(ctx, "statement reading failed", append([]any{"user_id", userID.String()}, ai.LogAttrs(err)...)...)
}

type statementRow struct {
	Date, Description, Amount string
	Currency                  *string
}

func isCurrencyCode(c string) bool {
	if len(c) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if c[i] < 'A' || c[i] > 'Z' {
			return false
		}
	}
	return true
}

// mostFrequentCurrency picks the valid code the rows name most often; a tie
// goes to the one seen first.
func mostFrequentCurrency(codes []string) *string {
	counts := map[string]int{}
	var order []string
	for _, c := range codes {
		c = strings.ToUpper(strings.TrimSpace(c))
		if !isCurrencyCode(c) {
			continue
		}
		if counts[c] == 0 {
			order = append(order, c)
		}
		counts[c]++
	}
	best := ""
	for _, c := range order {
		if best == "" || counts[c] > counts[best] {
			best = c
		}
	}
	if best == "" {
		return nil
	}
	return &best
}

// recoverRows reads the reply's rows. A truncated reply (finish reason
// length) loses at most its unfinished last row; any complete row that is
// not the agreed shape fails the whole read, because a transaction must
// never vanish silently. A row with three blank strings is padding and is
// dropped.
func recoverRows(content string, truncated bool) ([]statementRow, error) {
	start := strings.Index(content, "{")
	if start < 0 {
		return nil, errStatementUnreadable
	}
	body := content[start:]
	if end := strings.LastIndex(body, "}"); end > 0 {
		body = body[:end+1]
	}
	var raws []json.RawMessage
	var parsed struct {
		Rows []json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err == nil {
		raws = parsed.Rows
	} else if truncated {
		var walkErr error
		if raws, walkErr = walkRows(content[start:]); walkErr != nil {
			return nil, walkErr
		}
	} else {
		return nil, errStatementUnreadable
	}
	rows := make([]statementRow, 0, len(raws))
	for _, raw := range raws {
		row, err := parseStatementRow(raw)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(row.Date) == "" && strings.TrimSpace(row.Description) == "" && strings.TrimSpace(row.Amount) == "" {
			continue
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// walkRows collects the complete elements of the "rows" array of a document
// cut off somewhere inside it. A cut (end of input) keeps the closed rows;
// a syntax error is not a cut and fails the read.
func walkRows(doc string) ([]json.RawMessage, error) {
	// Only the input ending is a cut: a row that closed but is invalid (a
	// trailing comma) also errors at the very end, with an "invalid character"
	// message.
	isCut := func(err error) bool {
		var syn *json.SyntaxError
		return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
			(errors.As(err, &syn) && syn.Error() == "unexpected end of JSON input")
	}
	dec := json.NewDecoder(strings.NewReader(doc))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errStatementUnreadable
	}
	for dec.More() {
		tok, err := dec.Token()
		key, isKey := tok.(string)
		if err != nil || !isKey {
			return nil, errStatementUnreadable
		}
		if key != "rows" {
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return nil, errStatementUnreadable
			}
			continue
		}
		if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
			return nil, errStatementUnreadable
		}
		var raws []json.RawMessage
		for dec.More() {
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				if !isCut(err) {
					return nil, errStatementUnreadable
				}
				return raws, nil
			}
			raws = append(raws, raw)
		}
		// More stops at a '}' as well as at ']': only the array's own end or
		// the cut may follow the last row.
		if tok, err := dec.Token(); err != nil {
			if !isCut(err) {
				return nil, errStatementUnreadable
			}
		} else if tok != json.Delim(']') {
			return nil, errStatementUnreadable
		}
		return raws, nil
	}
	return nil, errStatementUnreadable
}

func parseStatementRow(raw json.RawMessage) (statementRow, error) {
	var cells map[string]json.RawMessage
	if json.Unmarshal(raw, &cells) != nil {
		return statementRow{}, errStatementUnreadable
	}
	var row statementRow
	for key, dst := range map[string]*string{"date": &row.Date, "description": &row.Description, "amount": &row.Amount} {
		cell := cells[key]
		if len(cell) == 0 || cell[0] != '"' || json.Unmarshal(cell, dst) != nil {
			return statementRow{}, errStatementUnreadable
		}
	}
	if cell, present := cells["currency"]; present && string(cell) != "null" {
		var c string
		if len(cell) == 0 || cell[0] != '"' || json.Unmarshal(cell, &c) != nil {
			return statementRow{}, errStatementUnreadable
		}
		row.Currency = &c
	}
	return row, nil
}

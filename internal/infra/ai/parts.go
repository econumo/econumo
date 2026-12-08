package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// Statement replies can carry large provider annotations (parsed PDF text), so
// the limit is far above maxResponseBytes; overflow is an error, never a cut.
const maxPartsResponseBytes = 16 << 20

var ErrPartsUnsupported = errors.New("ai: multimodal content needs a chat-completions dialect")

// Part is one piece of the user message: text, a file (FileName + FileData) or
// an image (ImageURL).
type Part struct {
	Text     string
	FileName string
	FileData string // data URL, "data:application/pdf;base64,..."
	ImageURL string // data URL of an image
}

type CallOptions struct {
	MaxTokens int    // 0 = provider default
	PDFEngine string // "" = no file-parser plugin
}

type Reply struct {
	Content      string
	FinishReason string // as the provider reported it, "" when absent
}

type partsRequest struct {
	Model          string          `json:"model"`
	Messages       []partsMessage  `json:"messages"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	Plugins        []partsPlugin   `json:"plugins,omitempty"`
	Transforms     []string        `json:"transforms"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type partsMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type partsPlugin struct {
	ID  string    `json:"id"`
	PDF *partsPDF `json:"pdf,omitempty"`
}

type partsPDF struct {
	Engine string `json:"engine"`
}

type contentPart struct {
	Type     string     `json:"type"`
	Text     string     `json:"text,omitempty"`
	File     *filePart  `json:"file,omitempty"`
	ImageURL *imagePart `json:"image_url,omitempty"`
}

type filePart struct {
	Filename string `json:"filename"`
	FileData string `json:"file_data"`
}

type imagePart struct {
	URL string `json:"url"`
}

type partsResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

// CompleteParts sends one system message and a multimodal user message. Unlike
// Complete it never retries and never touches the shared no-schema flag: a 400
// on a large file says nothing about whether the endpoint accepts schemas.
func (c *Client) CompleteParts(ctx context.Context, userID, system string, parts []Part, schema *Schema, opts CallOptions) (Reply, error) {
	if c.cfg.Dialect == "anthropic" {
		return Reply{}, ErrPartsUnsupported
	}
	content := make([]contentPart, 0, len(parts))
	for _, p := range parts {
		switch {
		case p.FileData != "":
			content = append(content, contentPart{Type: "file", File: &filePart{Filename: p.FileName, FileData: p.FileData}})
		case p.ImageURL != "":
			content = append(content, contentPart{Type: "image_url", ImageURL: &imagePart{URL: p.ImageURL}})
		default:
			content = append(content, contentPart{Type: "text", Text: p.Text})
		}
	}
	r := partsRequest{
		Model:      c.cfg.Model,
		Messages:   []partsMessage{{Role: "system", Content: system}, {Role: "user", Content: content}},
		MaxTokens:  opts.MaxTokens,
		Transforms: []string{},
	}
	if opts.PDFEngine != "" {
		r.Plugins = []partsPlugin{{ID: "file-parser", PDF: &partsPDF{Engine: opts.PDFEngine}}}
	}
	if schema != nil && c.cfg.JSONSchema && !c.noSchema.Load() {
		r.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: jsonSchema{Name: schema.Name, Strict: true, Schema: schema.JSON}}
	}
	body, err := json.Marshal(r)
	if err != nil {
		return Reply{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.ChatURL, bytes.NewReader(body))
	if err != nil {
		return Reply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := c.setBearer(req, userID); err != nil {
		return Reply{}, err
	}
	resp, err := c.parts.Do(req)
	if err != nil {
		return Reply{}, &TransportError{Op: "request", Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return Reply{}, &HTTPError{StatusCode: resp.StatusCode, Dialect: c.dialect()}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPartsResponseBytes+1))
	if err != nil {
		return Reply{}, &TransportError{Op: "response", Err: err}
	}
	if len(raw) > maxPartsResponseBytes {
		return Reply{}, ErrMalformedResponse
	}
	var out partsResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Reply{}, ErrMalformedResponse
	}
	if len(out.Choices) == 0 {
		return Reply{}, ErrEmptyResponse
	}
	return Reply{Content: out.Choices[0].Message.Content, FinishReason: out.Choices[0].FinishReason}, nil
}

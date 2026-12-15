// Package ai supplies OpenAI-compatible chat completions, Anthropic Messages
// and OpenRouter decisions for AI features. With Config.JSONSchema a
// completion may carry a JSON schema the reply must follow; endpoints that
// reject schemas get the prompt alone, which still asks for the JSON.
package ai

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// maxResponseBytes bounds what a misbehaving endpoint can make us buffer.
const maxResponseBytes = 1 << 20

// Anthropic requires an explicit output budget.
const anthropicMaxTokens = 8192

type Config struct {
	Dialect string // "anthropic" for Messages; empty, "openai", "openrouter" or "econumo" for chat completions
	// ChatURL is the full completion URL, e.g.
	// https://openrouter.ai/api/v1/chat/completions; Complete posts to it as is.
	ChatURL string
	// DecisionsURL is the full decisions URL, e.g.
	// https://openrouter.ai/api/alpha/decisions; empty turns Decide off.
	DecisionsURL  string
	APIKey        string // empty for keyless local servers
	Model         string
	DecisionModel string
	// JSONSchema sends each call's reply schema (the DSN's json flag). Off,
	// schemas are never sent and the prompt alone asks for the JSON.
	JSONSchema bool
	// Sign, when set, supplies the bearer per call from the requesting
	// user's id, replacing APIKey. The econumo:// dialect signs a
	// econumo-ai:v1 token here so the AI gateway can attribute usage.
	Sign func(userID string) (string, error)
	// NoRedirect makes the chat and decisions clients answer a redirect with
	// the redirect itself (an *HTTPError), so a request never reaches a host
	// other than the configured one.
	NoRedirect bool
}

// Schema is the JSON schema a reply must follow. It must fit the providers'
// structured-output subset: every object closed (additionalProperties false)
// with all its properties required, optional values nullable.
type Schema struct {
	Name string
	JSON json.RawMessage
}

// Check reports where the schema leaves the structured-output subset, so a
// test can guard each one: a provider refuses such a schema with a 400 and the
// call loses its schema for the process lifetime.
func (s Schema) Check() error {
	var root any
	if err := json.Unmarshal(s.JSON, &root); err != nil {
		return fmt.Errorf("%s: %w", s.Name, err)
	}
	return checkNode(s.Name, root)
}

func checkNode(path string, node any) error {
	m, ok := node.(map[string]any)
	if !ok {
		return fmt.Errorf("%s: not an object", path)
	}
	for _, k := range []string{"minLength", "maxLength", "minimum", "maximum", "minItems", "maxItems", "pattern", "format"} {
		if _, has := m[k]; has {
			return fmt.Errorf("%s: %s is not supported", path, k)
		}
	}
	if props, has := m["properties"].(map[string]any); has || m["type"] == "object" {
		if m["additionalProperties"] != false {
			return fmt.Errorf("%s: additionalProperties must be false", path)
		}
		required, _ := m["required"].([]any)
		if len(required) != len(props) {
			return fmt.Errorf("%s: every property must be required", path)
		}
		for _, r := range required {
			name, _ := r.(string)
			if _, ok := props[name]; !ok {
				return fmt.Errorf("%s: required %q is not a property", path, name)
			}
		}
		for name, p := range props {
			if err := checkNode(path+"."+name, p); err != nil {
				return err
			}
		}
	}
	for _, k := range []string{"anyOf", "oneOf", "allOf"} {
		branches, _ := m[k].([]any)
		for i, b := range branches {
			if err := checkNode(fmt.Sprintf("%s.%s[%d]", path, k, i), b); err != nil {
				return err
			}
		}
	}
	for _, k := range []string{"$defs", "definitions"} {
		defs, _ := m[k].(map[string]any)
		for name, d := range defs {
			if err := checkNode(path+"."+k+"."+name, d); err != nil {
				return err
			}
		}
	}
	if items, has := m["items"]; has {
		return checkNode(path+"[]", items)
	}
	return nil
}

// HTTPError is a non-2xx answer from the provider. It names the status and
// dialect only: the body may echo the prompt or the key.
type HTTPError struct {
	StatusCode int
	Dialect    string
}

func (e *HTTPError) Error() string {
	if e.Dialect == decisionsDialect {
		return fmt.Sprintf("ai: decisions endpoint returned HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("ai: %s completion endpoint returned HTTP %d", e.Dialect, e.StatusCode)
}

// ResponseError is a 2xx answer that holds no usable completion.
type ResponseError struct{ Reason string }

func (e *ResponseError) Error() string { return "ai: " + e.Reason }

var (
	ErrMalformedResponse  = &ResponseError{"malformed completion response"}
	ErrEmptyResponse      = &ResponseError{"completion returned no text"}
	ErrIncompleteResponse = &ResponseError{"incomplete completion response"}
)

// TransportError is a call that got no complete answer from the endpoint.
// Its text names only the failure class: the wrapped *url.Error holds the
// URL, which carries the API key in some DSNs.
type TransportError struct {
	Op  string // "request" or "response"
	Err error
}

func (e *TransportError) Error() string { return "ai: " + e.Op + " failed: " + e.Cause() }

func (e *TransportError) Unwrap() error { return e.Err }

// Cause classifies the failure: timeout, canceled, dns, connection_refused,
// tls or network.
func (e *TransportError) Cause() string {
	var (
		dnsErr  *net.DNSError
		netErr  net.Error
		hostErr x509.HostnameError
		uaErr   x509.UnknownAuthorityError
		invErr  x509.CertificateInvalidError
		cvErr   *tls.CertificateVerificationError
		recErr  tls.RecordHeaderError
		alert   tls.AlertError
	)
	switch {
	case errors.Is(e.Err, context.DeadlineExceeded), errors.Is(e.Err, os.ErrDeadlineExceeded):
		return "timeout"
	case errors.Is(e.Err, context.Canceled):
		return "canceled"
	case errors.As(e.Err, &dnsErr):
		return "dns"
	case errors.Is(e.Err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.As(e.Err, &cvErr), errors.As(e.Err, &hostErr), errors.As(e.Err, &uaErr),
		errors.As(e.Err, &invErr), errors.As(e.Err, &recErr), errors.As(e.Err, &alert):
		return "tls"
	case errors.As(e.Err, &netErr) && netErr.Timeout():
		return "timeout"
	}
	return "network"
}

// LogAttrs gives the slog attributes that make a failed call diagnosable
// without its text: err_type (a timeout reads as its context error, not the
// wrapper around it), for a provider refusal status, and for a transport
// failure cause.
func LogAttrs(err error) []any {
	var he *HTTPError
	if errors.As(err, &he) {
		return []any{"err_type", fmt.Sprintf("%T", he), "status", he.StatusCode}
	}
	var te *TransportError
	if errors.As(err, &te) {
		errType := fmt.Sprintf("%T", te)
		for _, ctxErr := range []error{context.DeadlineExceeded, context.Canceled} {
			if errors.Is(err, ctxErr) {
				errType = fmt.Sprintf("%T", ctxErr)
			}
		}
		return []any{"err_type", errType, "cause", te.Cause()}
	}
	for _, ctxErr := range []error{context.DeadlineExceeded, context.Canceled} {
		if errors.Is(err, ctxErr) {
			return []any{"err_type", fmt.Sprintf("%T", ctxErr)}
		}
	}
	return []any{"err_type", fmt.Sprintf("%T", err)}
}

func (c *Client) dialect() string {
	if c.cfg.Dialect == "anthropic" {
		return "anthropic"
	}
	return "openai"
}

type Client struct {
	cfg       Config
	http      *http.Client
	decisions *http.Client
	parts     *http.Client
	// noSchema is set once the endpoint answered 400 to a request carrying a
	// schema (local servers, older models): later calls send none.
	noSchema atomic.Bool
}

func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func New(cfg Config) *Client {
	hc := &http.Client{Timeout: 90 * time.Second}
	// net/http does not strip x-api-key on cross-host redirects as it does
	// Authorization, so Anthropic keeps this credential at the configured
	// endpoint whatever NoRedirect says.
	if cfg.Dialect == "anthropic" || cfg.NoRedirect {
		hc.CheckRedirect = refuseRedirect
	}
	decisions := &http.Client{Timeout: 30 * time.Second}
	if cfg.NoRedirect {
		decisions.CheckRedirect = refuseRedirect
	}
	parts := &http.Client{Timeout: 100 * time.Second, CheckRedirect: refuseRedirect}
	return &Client{cfg: cfg, http: hc, parts: parts, decisions: decisions}
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Temperature is omitempty and nothing sets it: the reasoning models
// (gpt-5 family, o-series) reject any non-default temperature with a 400,
// and the body of that 400 is deliberately never logged — so sending the
// field at all would break the exact DSN .env.example documents, invisibly.
// Omitted, every server applies its own default.
type request struct {
	Model          string          `json:"model"`
	Messages       []message       `json:"messages"`
	Temperature    float64         `json:"temperature,omitempty"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type       string     `json:"type"`
	JSONSchema jsonSchema `json:"json_schema"`
}

type jsonSchema struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

type response struct {
	Choices []struct {
		Message      message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
}

type anthropicRequest struct {
	Model        string        `json:"model"`
	MaxTokens    int           `json:"max_tokens"`
	System       string        `json:"system,omitempty"`
	Messages     []message     `json:"messages"`
	OutputConfig *outputConfig `json:"output_config,omitempty"`
}

type outputConfig struct {
	Format outputFormat `json:"format"`
}

type outputFormat struct {
	Type   string          `json:"type"`
	Schema json.RawMessage `json:"schema"`
}

type anthropicResponse struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
}

// Complete sends one system+user exchange on behalf of userID and returns the
// assistant text; userID only matters when Config.Sign is set. With
// Config.JSONSchema, a non-nil schema asks the provider to force the reply
// into it; when the endpoint
// answers that with a 400 the call is retried once without it, and the
// client sends no schema from then on.
// Errors carry the HTTP status only: the response body may echo the prompt
// (the user's payee strings) or the key, and errors end up in logs.
func (c *Client) Complete(ctx context.Context, userID, system, user string, schema *Schema) (string, error) {
	out, err := c.CompleteOnce(ctx, userID, system, user, schema)
	if errors.Is(err, ErrSchemaRejected) {
		return c.CompleteOnce(ctx, userID, system, user, nil)
	}
	return out, err
}

// ErrSchemaRejected: the endpoint answered 400 to a request carrying a reply
// schema. The client sends none from then on; a retry without one is the
// caller's to make.
var ErrSchemaRejected = errors.New("ai: reply schema rejected")

// CompleteOnce is Complete without the retry: exactly one request reaches the
// provider, so a caller that must re-check consent before every request can
// make the schema-less retry itself. A rejected schema returns
// ErrSchemaRejected wrapping the *HTTPError.
func (c *Client) CompleteOnce(ctx context.Context, userID, system, user string, schema *Schema) (string, error) {
	if schema != nil && (!c.cfg.JSONSchema || c.noSchema.Load()) {
		schema = nil
	}
	raw, status, err := c.send(ctx, userID, system, user, schema, 0)
	if err != nil {
		return "", err
	}
	if status == http.StatusBadRequest && schema != nil {
		if c.noSchema.CompareAndSwap(false, true) {
			slog.Info("ai endpoint rejects reply schemas, sending prompts alone", "dialect", c.cfg.Dialect, "schema", schema.Name)
		}
		return "", fmt.Errorf("%w: %w", ErrSchemaRejected, &HTTPError{StatusCode: status, Dialect: c.dialect()})
	}
	if status/100 != 2 {
		return "", &HTTPError{StatusCode: status, Dialect: c.dialect()}
	}
	if c.cfg.Dialect == "anthropic" {
		return parseAnthropicResponse(raw)
	}
	var out response
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", ErrMalformedResponse
	}
	if len(out.Choices) == 0 {
		return "", ErrEmptyResponse
	}
	return out.Choices[0].Message.Content, nil
}

// ErrSchemaUnsupported: AskStrict was given a reply schema while the
// endpoint's schemas are off; nothing was sent.
var ErrSchemaUnsupported = errors.New("ai: reply schemas are off for this endpoint")

// AskStrict sends exactly one request and never degrades it: a schema is
// sent as given or the call is refused (ErrSchemaUnsupported when
// Config.JSONSchema is off, ErrSchemaRejected on a 400), and the sticky
// noSchema flag of Complete is neither read nor set, so an app's schema can
// never switch schemas off for the server's own features. maxTokens caps the
// reply (Anthropic at most anthropicMaxTokens). Only a finished reply with
// text is returned; a cut or refused one is ErrIncompleteResponse.
func (c *Client) AskStrict(ctx context.Context, userID, system, user string, schema *Schema, maxTokens int) (string, error) {
	if schema != nil && !c.cfg.JSONSchema {
		return "", ErrSchemaUnsupported
	}
	raw, status, err := c.send(ctx, userID, system, user, schema, maxTokens)
	if err != nil {
		return "", err
	}
	if status == http.StatusBadRequest && schema != nil {
		return "", fmt.Errorf("%w: %w", ErrSchemaRejected, &HTTPError{StatusCode: status, Dialect: c.dialect()})
	}
	if status/100 != 2 {
		return "", &HTTPError{StatusCode: status, Dialect: c.dialect()}
	}
	if c.cfg.Dialect == "anthropic" {
		var out anthropicResponse
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", ErrMalformedResponse
		}
		if out.StopReason != "end_turn" && out.StopReason != "stop_sequence" {
			return "", ErrIncompleteResponse
		}
		return parseAnthropicResponse(raw)
	}
	var out response
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", ErrMalformedResponse
	}
	if len(out.Choices) == 0 {
		return "", ErrEmptyResponse
	}
	// Local servers omit finish_reason on a finished reply.
	if r := out.Choices[0].FinishReason; r != "" && r != "stop" {
		return "", ErrIncompleteResponse
	}
	content := out.Choices[0].Message.Content
	if strings.TrimSpace(content) == "" {
		return "", ErrEmptyResponse
	}
	return content, nil
}

// send makes one completion request; maxTokens of 0 or less keeps the
// dialect's default budget. An empty system sends no system message.
func (c *Client) send(ctx context.Context, userID, system, user string, schema *Schema, maxTokens int) ([]byte, int, error) {
	maxTokens = max(maxTokens, 0)
	var payload any
	if c.cfg.Dialect == "anthropic" {
		budget := anthropicMaxTokens
		if maxTokens > 0 {
			budget = min(maxTokens, anthropicMaxTokens)
		}
		r := anthropicRequest{Model: c.cfg.Model, MaxTokens: budget, System: system, Messages: []message{{Role: "user", Content: user}}}
		if schema != nil {
			r.OutputConfig = &outputConfig{Format: outputFormat{Type: "json_schema", Schema: schema.JSON}}
		}
		payload = r
	} else {
		messages := []message{{Role: "user", Content: user}}
		if system != "" {
			messages = []message{{Role: "system", Content: system}, messages[0]}
		}
		r := request{Model: c.cfg.Model, MaxTokens: maxTokens, Messages: messages}
		if schema != nil {
			r.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: jsonSchema{Name: schema.Name, Strict: true, Schema: schema.JSON}}
		}
		payload = r
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.ChatURL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.Dialect == "anthropic" {
		req.Header.Set("anthropic-version", "2023-06-01")
		if c.cfg.APIKey != "" {
			req.Header.Set("x-api-key", c.cfg.APIKey)
		}
	} else if err := c.setBearer(req, userID); err != nil {
		return nil, 0, err
	}
	return do(c.http, req)
}

func (c *Client) setBearer(req *http.Request, userID string) error {
	bearer := c.cfg.APIKey
	if c.cfg.Sign != nil {
		var err error
		if bearer, err = c.cfg.Sign(userID); err != nil {
			return fmt.Errorf("ai: signing the request: %w", err)
		}
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	return nil
}

func do(hc *http.Client, req *http.Request) ([]byte, int, error) {
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, &TransportError{Op: "request", Err: err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, 0, &TransportError{Op: "response", Err: err}
	}
	return raw, resp.StatusCode, nil
}

func parseAnthropicResponse(raw []byte) (string, error) {
	var out anthropicResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", ErrMalformedResponse
	}
	switch out.StopReason {
	case "", "end_turn", "stop_sequence":
		// Some compatible gateways omit stop_reason.
	default:
		// A token limit, refusal, or tool request is not a finished suggestion.
		return "", ErrIncompleteResponse
	}
	var content strings.Builder
	for _, block := range out.Content {
		if block.Type == "text" {
			content.WriteString(block.Text)
		}
	}
	if strings.TrimSpace(content.String()) == "" {
		return "", ErrEmptyResponse
	}
	return content.String(), nil
}

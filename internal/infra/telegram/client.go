// Package telegram is a minimal Telegram Bot API client. It is the only code
// that sees the bot token and never logs.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultBaseURL = "https://api.telegram.org"
	// updatesLimit keeps a batch of long messages under maxResponseBytes; a
	// batch that still hits the cap is asked for again with a smaller limit.
	updatesLimit = 20
)

// maxResponseBytes is a variable only so tests can lower it.
var maxResponseBytes = 1 << 20

// errTooLarge never leaves the package: a body over maxResponseBytes.
var errTooLarge = errors.New("telegram: response over the size cap")

var updateIDRe = regexp.MustCompile(`"update_id"\s*:\s*(\d+)`)

type Client interface {
	GetMe(ctx context.Context) (Bot, error)
	GetUpdates(ctx context.Context, offset *int64, timeout time.Duration) ([]Update, error)
	SendMessage(ctx context.Context, chatID int64, text string) error
}

type Bot struct {
	ID       int64
	Username string
}

// Update is one polled update. An update without a message keeps only its ID
// so the caller can still advance the offset past it.
type Update struct {
	ID       int64
	ChatID   int64
	ChatType string
	FromName string
	Text     string
}

type client struct {
	token   string
	http    *http.Client
	baseURL string
}

func New(token string, httpClient *http.Client, baseURL string) Client {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	// A redirect would replay the token-bearing path to another host.
	noRedirect := *httpClient
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	httpClient = &noRedirect
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	return &client{token: token, http: httpClient, baseURL: strings.TrimRight(baseURL, "/")}
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

func (c *client) call(ctx context.Context, method string, payload any) (json.RawMessage, error) {
	res, _, err := c.callRaw(ctx, method, payload)
	if errors.Is(err, errTooLarge) {
		return nil, ErrUnknown
	}
	return res, err
}

// callRaw also returns the body read so far when it hit the size cap.
func (c *client) callRaw(ctx context.Context, method string, payload any) (json.RawMessage, []byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, ErrPermanent
	}
	var written atomic.Bool
	trace := &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { written.Store(true) }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost,
		c.baseURL+"/bot"+c.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return nil, nil, ErrPermanent
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		if !written.Load() {
			return nil, nil, ErrTemporary
		}
		return nil, nil, ErrUnknown
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, int64(maxResponseBytes)+1))
	if readErr == nil && len(raw) > maxResponseBytes && resp.StatusCode == http.StatusOK {
		return nil, raw[:maxResponseBytes], errTooLarge
	}
	var parsed apiResponse
	parseOK := readErr == nil && json.Unmarshal(raw, &parsed) == nil

	status := resp.StatusCode
	if status == http.StatusOK && parseOK && !parsed.OK && parsed.ErrorCode != 0 {
		status = parsed.ErrorCode
	}
	switch {
	case status == http.StatusOK:
		if !parseOK || !parsed.OK {
			return nil, nil, ErrUnknown
		}
		return parsed.Result, nil, nil
	case status == http.StatusForbidden:
		return nil, nil, ErrBlocked
	case status == http.StatusConflict:
		return nil, nil, ErrConflict
	case status == http.StatusTooManyRequests:
		after := 0
		if parseOK {
			after = parsed.Parameters.RetryAfter
		}
		return nil, nil, &RetryAfterError{After: time.Duration(after) * time.Second}
	case status == http.StatusRequestTimeout, status >= 500, status < 400:
		return nil, nil, ErrUnknown
	default:
		return nil, nil, ErrPermanent
	}
}

func (c *client) GetMe(ctx context.Context) (Bot, error) {
	res, err := c.call(ctx, "getMe", struct{}{})
	if err != nil {
		return Bot{}, err
	}
	var me struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if json.Unmarshal(res, &me) != nil || me.ID == 0 {
		return Bot{}, ErrUnknown
	}
	return Bot{ID: me.ID, Username: me.Username}, nil
}

func (c *client) GetUpdates(ctx context.Context, offset *int64, timeout time.Duration) ([]Update, error) {
	for limit := updatesLimit; ; limit /= 2 {
		payload := map[string]any{
			"timeout":         int(timeout / time.Second),
			"limit":           limit,
			"allowed_updates": []string{"message"},
		}
		if offset != nil {
			payload["offset"] = *offset
		}
		res, prefix, err := c.callRaw(ctx, "getUpdates", payload)
		if errors.Is(err, errTooLarge) {
			if limit > 1 {
				continue
			}
			// One update alone over the cap would come back on every poll:
			// hand back only its id so the caller moves the offset past it.
			if m := updateIDRe.FindSubmatch(prefix); m != nil {
				if id, perr := strconv.ParseInt(string(m[1]), 10, 64); perr == nil {
					return []Update{{ID: id}}, nil
				}
			}
			return nil, ErrUnknown
		}
		if err != nil {
			return nil, err
		}
		return parseUpdates(res)
	}
}

type rawMessage struct {
	Text string `json:"text"`
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	From *struct {
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
	} `json:"from"`
}

// parseUpdates decodes each update on its own: one an older client cannot
// read keeps its id, so it is confirmed instead of blocking the batch.
func parseUpdates(res json.RawMessage) ([]Update, error) {
	var items []json.RawMessage
	if json.Unmarshal(res, &items) != nil {
		return nil, ErrUnknown
	}
	out := make([]Update, 0, len(items))
	for _, item := range items {
		var head struct {
			UpdateID *int64 `json:"update_id"`
		}
		if json.Unmarshal(item, &head) != nil || head.UpdateID == nil {
			continue
		}
		u := Update{ID: *head.UpdateID}
		var body struct {
			Message *rawMessage `json:"message"`
		}
		if json.Unmarshal(item, &body) == nil && body.Message != nil {
			m := body.Message
			u.ChatID, u.ChatType, u.Text = m.Chat.ID, m.Chat.Type, m.Text
			if m.From != nil {
				u.FromName = strings.TrimSpace(m.From.FirstName + " " + m.From.LastName)
				if u.FromName == "" {
					u.FromName = m.From.Username
				}
			}
		}
		out = append(out, u)
	}
	return out, nil
}

func (c *client) SendMessage(ctx context.Context, chatID int64, text string) error {
	_, err := c.call(ctx, "sendMessage", map[string]any{
		"chat_id":                  strconv.FormatInt(chatID, 10),
		"text":                     text,
		"disable_web_page_preview": true,
	})
	return err
}

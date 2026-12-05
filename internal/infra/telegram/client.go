// Package telegram is a minimal Telegram Bot API client. It is the only code
// that sees the bot token and never logs.
package telegram

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultBaseURL   = "https://api.telegram.org"
	maxResponseBytes = 1 << 20
)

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
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrPermanent
	}
	written := false
	trace := &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { written = true }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost,
		c.baseURL+"/bot"+c.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return nil, ErrPermanent
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		if !written && failedBeforeTransmission(err) {
			return nil, ErrTemporary
		}
		return nil, ErrUnknown
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	var parsed apiResponse
	parseOK := readErr == nil && json.Unmarshal(raw, &parsed) == nil

	status := resp.StatusCode
	if status == http.StatusOK && parseOK && !parsed.OK && parsed.ErrorCode != 0 {
		status = parsed.ErrorCode
	}
	switch {
	case status == http.StatusOK:
		if !parseOK || !parsed.OK {
			return nil, ErrUnknown
		}
		return parsed.Result, nil
	case status == http.StatusForbidden:
		return nil, ErrBlocked
	case status == http.StatusConflict:
		return nil, ErrConflict
	case status == http.StatusTooManyRequests:
		after := 0
		if parseOK {
			after = parsed.Parameters.RetryAfter
		}
		return nil, &RetryAfterError{After: time.Duration(after) * time.Second}
	case status == http.StatusRequestTimeout, status >= 500, status < 400:
		return nil, ErrUnknown
	default:
		return nil, ErrPermanent
	}
}

// failedBeforeTransmission recognizes the errors that can only occur before
// any request bytes reach the peer.
func failedBeforeTransmission(err error) bool {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" && errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var rec tls.RecordHeaderError
	var unknownAuth x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var certInvalid x509.CertificateInvalidError
	var alert tls.AlertError
	var verify *tls.CertificateVerificationError
	return errors.As(err, &rec) || errors.As(err, &unknownAuth) || errors.As(err, &hostname) ||
		errors.As(err, &certInvalid) || errors.As(err, &alert) || errors.As(err, &verify)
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
	payload := map[string]any{
		"timeout":         int(timeout / time.Second),
		"allowed_updates": []string{"message"},
	}
	if offset != nil {
		payload["offset"] = *offset
	}
	res, err := c.call(ctx, "getUpdates", payload)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		UpdateID int64 `json:"update_id"`
		Message  *struct {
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
		} `json:"message"`
	}
	if json.Unmarshal(res, &raw) != nil {
		return nil, ErrUnknown
	}
	out := make([]Update, 0, len(raw))
	for _, r := range raw {
		u := Update{ID: r.UpdateID}
		if m := r.Message; m != nil {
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

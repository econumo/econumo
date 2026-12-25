// Package ebridge speaks the Econumo bridge protocol
// (docs/econumo-bridges.md). A bridge is a program the operator added, but
// what it says is checked like any other outside input.
package ebridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/infra/safefetch"
	"github.com/econumo/econumo/internal/model"
)

const (
	callTimeout   = 35 * time.Second
	listTimeout   = 10 * time.Second
	searchTimeout = 5 * time.Second
	// disconnectTimeout: the bridge asks the bank meanwhile, and no user waits.
	disconnectTimeout = 30 * time.Second

	maxAnswer       = 16 << 20
	maxServices     = 4 << 20
	maxBanks        = 4 << 20
	maxDisconnected = 64 << 10
)

// None of these carries the address, the secret or a word of the answer.
var (
	ErrBridgeSecret      = errors.New("the bridge refused the secret")
	ErrBridgeUnavailable = errors.New("the bridge cannot be reached")
	ErrBridgeAnswer      = errors.New("this address does not answer like a bridge")
)

type Client struct {
	http *http.Client
}

// New takes nil outside tests: the transport then follows no redirect and
// reads no proxy from the environment.
func New(c *http.Client) *Client {
	if c == nil {
		c = safefetch.NewTrustedClient(callTimeout, nil)
	}
	return &Client{http: c}
}

func (c *Client) do(ctx context.Context, b model.EBridge, method, path string, body []byte, limit int64) (status int, answer []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, method, b.Address+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, ErrBridgeUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+b.Secret)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, ErrBridgeUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return resp.StatusCode, nil, ErrBridgeSecret
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil, ErrBridgeAnswer
	}
	answer, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return resp.StatusCode, nil, ErrBridgeUnavailable
	}
	if int64(len(answer)) > limit {
		return resp.StatusCode, nil, ErrBridgeAnswer
	}
	return resp.StatusCode, answer, nil
}

func (c *Client) Services(ctx context.Context, b model.EBridge) (ServiceList, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	_, body, err := c.do(ctx, b, http.MethodGet, "/v1/services", nil, maxServices)
	if err != nil {
		return ServiceList{}, err
	}
	return readServices(body)
}

// SearchBanks gives an empty list on any failure: one bridge that cannot
// search must not hide what the others found.
func (c *Client) SearchBanks(ctx context.Context, b model.EBridge, serviceID, query string) []model.EBridgeBank {
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	q := url.Values{"service": {serviceID}, "query": {query}}
	_, body, err := c.do(ctx, b, http.MethodGet, "/v1/banks?"+q.Encode(), nil, maxBanks)
	if err != nil {
		return nil
	}
	return readBanks(body)
}

type accountsRequest struct {
	Service       string             `json:"service"`
	ConnectionID  string             `json:"connection_id"`
	Connection    *string            `json:"connection"`
	Session       string             `json:"session"`
	BalancesOnly  bool               `json:"balances_only"`
	StartDate     int64              `json:"start_date,omitempty"`
	EndDate       int64              `json:"end_date,omitempty"`
	Interactive   bool               `json:"interactive"`
	Language      string             `json:"language"`
	Timezone      string             `json:"timezone"`
	CallbackURL   string             `json:"callback_url"`
	Ask           string             `json:"ask,omitempty"`
	Answers       *map[string]string `json:"answers,omitempty"`
	AnswersSealed string             `json:"answers_sealed,omitempty"`
}

// Call returns an error only for a refused secret and for a request the
// browser gave up; everything else that goes wrong is a try_later answer.
func (c *Client) Call(ctx context.Context, b model.EBridge, r imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
	wire := accountsRequest{
		Service: r.Service, ConnectionID: r.ConnectionID, Connection: r.Connection, Session: r.Session,
		BalancesOnly: r.BalancesOnly, Interactive: r.Interactive, Language: r.Language, Timezone: r.Timezone,
		CallbackURL: r.CallbackURL, Ask: r.Ask, AnswersSealed: r.AnswersSealed,
	}
	if !r.BalancesOnly {
		wire.StartDate, wire.EndDate = r.Start.Unix(), r.End.Unix()
	}
	if r.Answers != nil {
		wire.Answers = &r.Answers
	}
	body, err := json.Marshal(wire)
	if err != nil {
		return tryLater("the request could not be written"), nil
	}
	_, answer, err := c.do(ctx, b, http.MethodPost, "/v1/accounts", body, maxAnswer)
	if ctx.Err() != nil {
		return imports.EBridgeAnswer{}, ctx.Err()
	}
	if errors.Is(err, ErrBridgeSecret) {
		return imports.EBridgeAnswer{}, err
	}
	if err != nil {
		return noAnswer(err.Error()), nil
	}
	return readAnswer(answer, !r.BalancesOnly), nil
}

func (c *Client) Cancel(ctx context.Context, b model.EBridge, service, connectionID, session string) {
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	body, err := json.Marshal(map[string]any{"service": service, "connection_id": connectionID, "session": session, "cancel": true})
	if err != nil {
		return
	}
	_, _, _ = c.do(ctx, b, http.MethodPost, "/v1/accounts", body, maxAnswer)
}

// Disconnect tells the bridge that a connection is over. Only an empty answer
// confirms it.
func (c *Client) Disconnect(ctx context.Context, b model.EBridge, service, connectionID, ticket string) error {
	ctx, cancel := context.WithTimeout(ctx, disconnectTimeout)
	defer cancel()
	body, err := json.Marshal(map[string]string{"service": service, "connection_id": connectionID, "ticket": ticket})
	if err != nil {
		return err
	}
	_, answer, err := c.do(ctx, b, http.MethodPost, "/v1/disconnect", body, maxDisconnected)
	if err != nil {
		return err
	}
	var doc *struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(answer, &doc) != nil || doc == nil {
		return ErrBridgeAnswer
	}
	switch {
	case isNull(doc.Error):
		return nil
	case string(doc.Error) == `"`+model.EBridgeErrorUnsupported+`"`:
		return imports.ErrTicketRefused
	}
	return ErrBridgeAnswer
}

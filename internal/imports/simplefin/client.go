// Package simplefin is the SimpleFIN bridge client (protocol v1): a setup
// token is exchanged once for an access URL, and every later call is a GET
// against that URL with its embedded HTTP Basic credentials.
package simplefin

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/sfdoc"
	"github.com/econumo/econumo/internal/infra/safefetch"
	"github.com/econumo/econumo/internal/model"
)

const maxBody = 16 << 20

type Options struct {
	AllowHTTP bool
	// AllowPrivateHosts lifts the SSRF guard. Off in production: a
	// self-hosted bridge on a LAN needs it on.
	AllowPrivateHosts bool
	Client            *http.Client
	// Origin pins the instance to one bridge. Set: the client builds its own
	// transport and Client, AllowHTTP and AllowPrivateHosts must be zero.
	Origin *model.BridgeOrigin
	// Dial replaces the bridge transport's dialer (tests record and redirect it).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Pending asks for holds (pending=1) on the transaction fetch and returns
	// them apart from the booked rows.
	Pending bool
}

type Client struct {
	http      *http.Client
	allowHTTP bool
	origin    *model.BridgeOrigin
	pending   bool
}

var (
	_ imports.Provider          = (*Client)(nil)
	_ imports.SetupTokenClaimer = (*Client)(nil)
)

// A redirect could send the Basic credentials, or a bridge token, to another host.
func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func New(opts Options) *Client {
	if opts.Origin != nil {
		if opts.Client != nil || opts.AllowHTTP || opts.AllowPrivateHosts {
			panic("simplefin: a bridge origin takes no Client, AllowHTTP or AllowPrivateHosts")
		}
		origin := *opts.Origin
		return &Client{http: safefetch.NewTrustedClient(60*time.Second, opts.Dial), origin: &origin, pending: opts.Pending}
	}
	var c *http.Client
	if opts.Client == nil {
		c = &http.Client{Timeout: 60 * time.Second, CheckRedirect: refuseRedirect}
	} else {
		copied := *opts.Client
		copied.CheckRedirect = refuseRedirect
		c = &copied
	}
	if !opts.AllowPrivateHosts {
		guarded := *c
		guarded.Transport = safefetch.GuardTransport(c.Transport)
		c = &guarded
	}
	return &Client{http: c, allowHTTP: opts.AllowHTTP, pending: opts.Pending}
}

func (c *Client) ClaimSetupToken(ctx context.Context, setupToken string) (string, error) {
	claimURL, err := c.claimURL(setupToken)
	if err != nil {
		return "", imports.ErrSetupTokenRejected
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claimURL, http.NoBody)
	if err != nil {
		return "", imports.ErrSetupTokenRejected
	}
	req.Header.Set("Content-Length", "0")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", imports.ErrProviderUnavailable
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return "", imports.ErrProviderUnavailable
	}
	switch {
	case resp.StatusCode == http.StatusForbidden:
		return "", imports.ErrSetupTokenRejected
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return "", imports.ErrProviderUnavailable
	}
	accessURL := strings.TrimSpace(string(body))
	if _, _, err := c.splitAccessURL(accessURL); err != nil {
		return "", imports.ErrProviderUnavailable
	}
	return accessURL, nil
}

func (c *Client) ListAccounts(ctx context.Context, cred imports.Credential) ([]model.ExternalAccount, error) {
	res, err := c.fetch(ctx, cred, url.Values{"balances-only": {"1"}})
	if err != nil {
		return nil, err
	}
	return res.Accounts, nil
}

func (c *Client) FetchTransactions(ctx context.Context, cred imports.Credential, req imports.FetchRequest) (*imports.FetchResult, error) {
	q := url.Values{}
	if !req.StartDate.IsZero() {
		q.Set("start-date", strconv.FormatInt(req.StartDate.Unix(), 10))
	}
	if !req.EndDate.IsZero() {
		q.Set("end-date", strconv.FormatInt(req.EndDate.Unix(), 10))
	}
	if c.pending {
		q.Set("pending", "1")
	}
	return c.fetch(ctx, cred, q)
}

func (c *Client) claimURL(tok string) (string, error) {
	tok = strings.TrimSpace(tok)
	text, u, isURL := decodeSetupToken(tok)
	if c.origin == nil {
		if !isURL || !c.schemeOK(u.Scheme) {
			return "", errors.New("claim url invalid")
		}
		return u.String(), nil
	}
	if !isURL || !utf8.ValidString(text) {
		return c.origin.BaseURL() + "/claim/" + url.PathEscape(tok), nil
	}
	// url.Parse drops an empty fragment, so only the text shows a bare "#".
	if !c.onOrigin(u) || u.User != nil || strings.Contains(text, "#") {
		return "", errors.New("claim url off origin")
	}
	return c.pinned(u).String(), nil
}

func decodeSetupToken(tok string) (string, *url.URL, bool) {
	raw, err := base64.StdEncoding.DecodeString(tok)
	if err != nil {
		// tokens are often pasted without padding
		raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(tok, "="))
		if err != nil {
			return "", nil, false
		}
	}
	text := strings.TrimSpace(string(raw))
	u, err := url.Parse(text)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", nil, false
	}
	return text, u, true
}

func (c *Client) schemeOK(scheme string) bool {
	return scheme == "https" || (c.allowHTTP && scheme == "http")
}

func (c *Client) onOrigin(u *url.URL) bool {
	o, ok := model.BridgeOriginOf(u)
	return ok && o == *c.origin
}

// pinned sends the request to the configured host and port whatever spelling
// of the same origin u used, so the dialled address, the Host header and the
// TLS server name are always the operator's.
func (c *Client) pinned(u *url.URL) *url.URL {
	out := *u
	out.Scheme = c.origin.Scheme
	out.Host = c.origin.Authority()
	out.User = nil
	out.Fragment, out.RawFragment = "", ""
	return &out
}

// splitAccessURL separates the Basic credentials from the base URL so they
// travel in the Authorization header rather than the request line.
func (c *Client) splitAccessURL(raw string) (base *url.URL, user *url.Userinfo, err error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User == nil {
		return nil, nil, imports.ErrCredentialInvalid
	}
	if c.origin == nil {
		if !c.schemeOK(u.Scheme) {
			return nil, nil, imports.ErrCredentialInvalid
		}
	} else if !c.onOrigin(u) || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return nil, nil, imports.ErrCredentialInvalid
	}
	if _, ok := u.User.Password(); !ok {
		return nil, nil, imports.ErrCredentialInvalid
	}
	user = u.User
	u.User = nil
	if c.origin != nil {
		u = c.pinned(u)
	}
	return u, user, nil
}

func (c *Client) fetch(ctx context.Context, cred imports.Credential, q url.Values) (*imports.FetchResult, error) {
	base, user, err := c.splitAccessURL(cred.AccessURL)
	if err != nil {
		return nil, err
	}
	endpoint := *base
	// Built on the escaped path so an escaped "/" in the access URL stays data;
	// JoinPath would also clean "//" and dot segments inside the path.
	escaped := strings.TrimRight(endpoint.EscapedPath(), "/") + "/accounts"
	unescaped, err := url.PathUnescape(escaped)
	if err != nil {
		return nil, imports.ErrCredentialInvalid
	}
	endpoint.Path, endpoint.RawPath = unescaped, escaped
	endpoint.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, imports.ErrCredentialInvalid
	}
	pass, _ := user.Password()
	req.SetBasicAuth(user.Username(), pass)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// never wrap err: url.Error carries the full URL, credentials included
		return nil, imports.ErrProviderUnavailable
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		// The bridge answers these once the access URL is revoked or its
		// credentials stop matching: retrying never recovers, the user has to
		// reconnect, so this must not read as a transient outage.
		drain(resp.Body)
		return nil, imports.ErrCredentialInvalid
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		drain(resp.Body)
		return nil, fmt.Errorf("%w: status %d", imports.ErrProviderUnavailable, resp.StatusCode)
	}
	out, err := sfdoc.Read(io.LimitReader(resp.Body, maxBody), q.Get("pending") == "1")
	if err != nil {
		return nil, imports.ErrProviderUnavailable
	}
	return out, nil
}

// drain keeps the connection reusable: an unread body forces a new one.
func drain(body io.Reader) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 4<<10))
}

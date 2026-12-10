// Package simplefin is the SimpleFIN bridge client (protocol v1): a setup
// token is exchanged once for an access URL, and every later call is a GET
// against that URL with its embedded HTTP Basic credentials.
package simplefin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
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
	"github.com/econumo/econumo/internal/model"
)

const maxBody = 16 << 20

type Options struct {
	AllowHTTP bool
	// AllowPrivateHosts lifts the SSRF guard below. Off in production: a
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
		return &Client{http: bridgeHTTPClient(opts.Dial), origin: &origin, pending: opts.Pending}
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
		guarded.Transport = guardTransport(c.Transport)
		c = &guarded
	}
	return &Client{http: c, allowHTTP: opts.AllowHTTP, pending: opts.Pending}
}

// bridgeHTTPClient has no SSRF guard (the operator chose the address) and no
// environment proxy, so the bridge's credentials reach its configured host
// and nothing else.
func bridgeHTTPClient(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Client {
	if dial == nil {
		dial = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	return &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dial,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
		CheckRedirect: refuseRedirect,
	}
}

// errBlockedAddress is deliberately static: it travels back out of
// http.Client.Do, and anything derived from the request would carry the
// access URL and its embedded credentials.
var errBlockedAddress = errors.New("bridge address is not publicly routable")

// guardTransport refuses every address that is not globally routable. Both
// the setup token and the access URL are supplied by the user, so without it
// the server fetches whatever its own network position can reach on request:
// loopback admin ports, LAN services, cloud metadata endpoints.
func guardTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	t, ok := base.(*http.Transport)
	if !ok {
		// No dialer to install on a caller's own round tripper, so the host
		// is resolved and checked before the request is handed over.
		return checkedRoundTripper{next: base}
	}
	clone := t.Clone()
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	clone.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, errBlockedAddress
		}
		ips, err := resolveAllowed(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error = errBlockedAddress
		for _, a := range ips {
			// Dial the address that was just checked rather than the name:
			// a second resolution reopens the window a rebinding answer needs.
			conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(a.IP.String(), port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		return nil, lastErr
	}
	return clone
}

type checkedRoundTripper struct{ next http.RoundTripper }

func (c checkedRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, err := resolveAllowed(req.Context(), req.URL.Hostname()); err != nil {
		return nil, err
	}
	return c.next.RoundTrip(req)
}

// reservedNets are the non-routable ranges net.IP's IsGlobalUnicast/IsPrivate
// pair still reports as public: shared address space (CGNAT — Tailscale and
// some cloud metadata endpoints), IETF protocol assignments, benchmarking,
// class E, and the NAT64 prefixes that map a private IPv4 target into IPv6.
var reservedNets = mustCIDRs(
	"100.64.0.0/10",
	"192.0.0.0/24",
	"198.18.0.0/15",
	"240.0.0.0/4",
	"64:ff9b::/96",
	"64:ff9b:1::/48",
)

func mustCIDRs(cidrs ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic("simplefin: bad reserved CIDR " + c)
		}
		out = append(out, n)
	}
	return out
}

func addressAllowed(ip net.IP) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, n := range reservedNets {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

func resolveAllowed(ctx context.Context, host string) ([]net.IPAddr, error) {
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, errBlockedAddress
	}
	for _, a := range ips {
		// One blocked answer condemns the whole host: otherwise a rebinding
		// record only has to win a retry.
		if !addressAllowed(a.IP) {
			return nil, errBlockedAddress
		}
	}
	return ips, nil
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

type document struct {
	Errors   []json.RawMessage `json:"errors"`
	Accounts []struct {
		Org struct {
			Name string `json:"name"`
		} `json:"org"`
		ID           string            `json:"id"`
		Name         string            `json:"name"`
		Currency     string            `json:"currency"`
		Balance      string            `json:"balance"`
		Transactions []json.RawMessage `json:"transactions"`
	} `json:"accounts"`
}

type transaction struct {
	ID          string `json:"id"`
	Posted      int64  `json:"posted"`
	Amount      string `json:"amount"`
	Description string `json:"description"`
	Payee       string `json:"payee"`
	Pending     bool   `json:"pending"`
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
	var doc document
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&doc); err != nil {
		return nil, imports.ErrProviderUnavailable
	}
	out := &imports.FetchResult{
		Accounts: []model.ExternalAccount{}, Transactions: []model.ExternalTransaction{}, Warnings: warnings(doc.Errors),
		PendingAsked: q.Get("pending") == "1", ErrorsReported: len(doc.Errors) > 0,
	}
	for _, a := range doc.Accounts {
		out.Accounts = append(out.Accounts, model.ExternalAccount{ID: a.ID, Name: a.Name, Currency: a.Currency, Balance: a.Balance, OrgName: a.Org.Name})
		for _, raw := range a.Transactions {
			if out.PendingAsked {
				// Read before the typed decode: a malformed hold must not
				// become a failed event, it is dropped instead.
				var flag struct {
					Pending bool `json:"pending"`
				}
				if json.Unmarshal(raw, &flag) == nil && flag.Pending {
					if p, ok := readPending(a.ID, raw); ok {
						out.Pending = append(out.Pending, p)
					}
					continue
				}
			}
			var t transaction
			if err := json.Unmarshal(raw, &t); err != nil {
				// A row the client cannot read is still forwarded so the
				// parser records it as a failed event: dropping it here would
				// lose it from the run with nothing to show the user.
				out.Transactions = append(out.Transactions, model.ExternalTransaction{ExternalAccountID: a.ID, Raw: raw})
				continue
			}
			if t.Pending {
				continue // pending rows change id and amount when they settle
			}
			out.Transactions = append(out.Transactions, model.ExternalTransaction{
				ExternalAccountID: a.ID, ID: t.ID, Amount: t.Amount, Posted: t.Posted, Payee: t.Payee, Description: t.Description, Raw: raw,
			})
		}
	}
	return out, nil
}

// maxPendingTime is 9999-12-31 23:59:59 UTC, the last second both engines'
// timestamp columns hold.
const maxPendingTime = 253402300799

const maxPendingText = 255

// maxPendingScale is the app's money scale: a longer amount could not be
// shown as the bank sent it.
const maxPendingScale = 8

func fractionDigits(amount string) int {
	if i := strings.IndexByte(amount, '.'); i >= 0 {
		return len(amount) - i - 1
	}
	return 0
}

func readPending(accountID string, raw json.RawMessage) (model.ExternalPendingTransaction, bool) {
	var r struct {
		ID           json.RawMessage `json:"id"`
		Amount       json.RawMessage `json:"amount"`
		Posted       json.RawMessage `json:"posted"`
		TransactedAt json.RawMessage `json:"transacted_at"`
		Payee        json.RawMessage `json:"payee"`
		Description  json.RawMessage `json:"description"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return model.ExternalPendingTransaction{}, false
	}
	id := strings.TrimSpace(jsonString(r.ID))
	// PostgreSQL text cannot hold a NUL byte, and its unique index refuses a
	// very long key: either would fail the account's booked rows too.
	if id == "" || len(id) > maxPendingText || strings.Contains(id, "\x00") {
		return model.ExternalPendingTransaction{}, false
	}
	amount := strings.TrimSpace(jsonString(r.Amount))
	if !signedDecimalRe.MatchString(amount) || fractionDigits(amount) > maxPendingScale {
		return model.ExternalPendingTransaction{}, false
	}
	p := model.ExternalPendingTransaction{
		ExternalAccountID: accountID,
		ID:                id,
		Amount:            amount,
		Payee:             pendingText(jsonString(r.Payee)),
		Description:       pendingText(jsonString(r.Description)),
	}
	if n, ok := pendingTime(r.TransactedAt); ok {
		p.At = &n
	} else if n, ok := pendingTime(r.Posted); ok {
		p.At = &n
	}
	return p, true
}

func jsonString(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func pendingText(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if utf8.RuneCountInString(s) <= maxPendingText {
		return s
	}
	return string([]rune(s)[:maxPendingText])
}

// pendingTime accepts only a JSON number: json.Number alone would also take a
// numeric string.
func pendingTime(raw json.RawMessage) (time.Time, bool) {
	if len(raw) == 0 {
		return time.Time{}, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return time.Time{}, false
	}
	num, ok := v.(json.Number)
	if !ok {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(num.String(), 10, 64)
	if err != nil || n < 1 || n > maxPendingTime {
		return time.Time{}, false
	}
	return time.Unix(n, 0).UTC(), true
}

// drain keeps the connection reusable: an unread body forces a new one.
func drain(body io.Reader) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 4<<10))
}

// warnings accepts the v1 list of strings and, defensively, objects with a
// "message" key.
func warnings(raw []json.RawMessage) []string {
	out := []string{}
	for _, r := range raw {
		var s string
		if json.Unmarshal(r, &s) == nil {
			out = append(out, s)
			continue
		}
		var o struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(r, &o) == nil && o.Message != "" {
			out = append(out, o.Message)
		}
	}
	return out
}

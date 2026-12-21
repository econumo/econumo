package repo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/currency"
)

const (
	loaderTimeout = 30 * time.Second
	maxRateBody   = 4 << 20
	maxHistoryZip = 4 << 20
	maxHistoryCSV = 16 << 20
	// maxRate is the rate column's integer range (NUMERIC(16, 8)).
	maxRate = 1e8
)

// NewRateLoader picks the loader for the configured provider. baseURL is the
// provider's scheme and host (config.CurrencyProviderURL); an empty provider is
// Open Exchange Rates, the only provider before the DSN existed.
func NewRateLoader(provider, baseURL, key string, now func() time.Time) (currency.RateLoader, error) {
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" && (provider == config.CurrencyProviderFrankfurter || provider == config.CurrencyProviderECB) {
		baseURL = config.DefaultCurrencyProviderURL(provider)
	}
	switch provider {
	case config.CurrencyProviderFrankfurter:
		return &FrankfurterLoader{client: newLoaderClient(), now: now, baseURL: baseURL}, nil
	case config.CurrencyProviderECB:
		return &ECBLoader{client: newLoaderClient(), now: now, baseURL: baseURL}, nil
	case "", config.CurrencyProviderOpenExchangeRates:
		l := NewLoader(key, now)
		if baseURL != "" {
			l.baseURL = baseURL + "/api"
		}
		return l, nil
	default:
		return nil, fmt.Errorf("unsupported currency rates provider %q", provider)
	}
}

func newLoaderClient() *http.Client {
	return &http.Client{Timeout: loaderTimeout, CheckRedirect: checkRedirect}
}

const maxRedirects = 3

var errRedirectRefused = errors.New("redirect refused")

// checkRedirect keeps a provider's redirect on the configured host, so a compromised provider or
// mirror cannot bounce the request to a loopback or cloud metadata address, and never downgrades
// https to http (plain http is reachable only when the configured URL was http, ?insecure=true).
// The error is static: it must not quote the target, which may carry the key.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return errRedirectRefused
	}
	first := via[0].URL
	switch {
	case req.URL.Host != first.Host:
		return errRedirectRefused
	case req.URL.Scheme != "https" && (req.URL.Scheme != "http" || first.Scheme != "http"):
		return errRedirectRefused
	}
	return nil
}

// statusError is a non-200 answer. Its text is static; body is kept for a loader that can pick a
// safe identifier out of it, and is never printed.
type statusError struct {
	provider string
	status   int
	body     []byte
}

func (e *statusError) Error() string {
	return fmt.Sprintf("%s request failed (%d)", e.provider, e.status)
}

// getCapped fetches url and returns its body, or an error when the status is
// not 200 or the body exceeds limit. Errors never carry the URL, the response
// body or the transport's text when secret is set, so a key in the URL cannot
// leak through them.
func getCapped(ctx context.Context, client *http.Client, rawURL string, limit int64, provider, secret string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot build the request", provider)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, transportError(ctx, provider, secret, "request failed", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
		return nil, &statusError{provider: provider, status: resp.StatusCode, body: body}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, transportError(ctx, provider, secret, "reading the response failed", err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s response is larger than %d bytes", provider, limit)
	}
	return body, nil
}

func transportError(ctx context.Context, provider, secret, what string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%s %s: %w", provider, what, ctxErr)
	}
	if secret != "" {
		return fmt.Errorf("%s %s", provider, what)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return fmt.Errorf("%s %s: %v", provider, what, err)
}

// formatRate parses a provider's rate and writes it with the column's 8
// places. The checks run on the formatted value: a tiny rate rounds to zero
// and a rate just under 10^8 can round up to it.
func formatRate(raw string) (string, bool) {
	r, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(r) || math.IsInf(r, 0) {
		return "", false
	}
	s := strconv.FormatFloat(r, 'f', 8, 64)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 || f >= maxRate {
		return "", false
	}
	return s, true
}

// symbolFilter returns nil (keep every code) for an empty symbol list.
func symbolFilter(symbols []string) map[string]bool {
	if len(symbols) == 0 {
		return nil
	}
	set := make(map[string]bool, len(symbols))
	for _, s := range symbols {
		set[s] = true
	}
	return set
}

func dayOf(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

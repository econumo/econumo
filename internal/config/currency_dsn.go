package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

const (
	CurrencyProviderFrankfurter       = "frankfurter"
	CurrencyProviderECB               = "ecb"
	CurrencyProviderOpenExchangeRates = "openexchangerates"
)

var currencyProviderHosts = map[string]string{
	CurrencyProviderFrankfurter:       "api.frankfurter.dev",
	CurrencyProviderECB:               "www.ecb.europa.eu",
	CurrencyProviderOpenExchangeRates: "openexchangerates.org",
}

const defaultCurrencyBase = "USD"

// DefaultCurrencyProviderURL is the provider's public scheme and host, or ""
// for an unknown provider.
func DefaultCurrencyProviderURL(provider string) string {
	host, ok := currencyProviderHosts[provider]
	if !ok {
		return ""
	}
	return "https://" + host
}

// resolveCurrencyProvider applies the design's resolution table to
// OPEN_EXCHANGE_RATES_TOKEN, ECONUMO_CURRENCY_DSN and ECONUMO_CURRENCY_BASE.
// The DSN may carry an App ID, so no error or warning ever quotes it.
func resolveCurrencyProvider(token, dsn, base string, baseSet bool) (provider, providerURL, key, resolvedBase, warn string, err error) {
	dsn = strings.TrimSpace(dsn)
	if baseSet && !validCurrencyBase(base) {
		return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_BASE must be 3 or 4 upper-case letters")
	}
	envBase := defaultCurrencyBase
	if baseSet {
		envBase = base
	}
	// The legacy token keeps an upgraded instance on Open Exchange Rates
	// exactly as before, so a DSN next to it is ignored, not even parsed.
	if token != "" {
		if dsn != "" {
			warn = "ECONUMO_CURRENCY_DSN is ignored while OPEN_EXCHANGE_RATES_TOKEN is set"
		}
		return CurrencyProviderOpenExchangeRates, DefaultCurrencyProviderURL(CurrencyProviderOpenExchangeRates), token, envBase, warn, nil
	}
	if dsn == "" {
		return CurrencyProviderFrankfurter, DefaultCurrencyProviderURL(CurrencyProviderFrankfurter), "", envBase, "", nil
	}

	u, err := url.Parse(dsn)
	if err != nil {
		// Even unwrapped, url.Parse errors quote pieces of the DSN (a key read
		// as a port, the characters around a bad escape).
		return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN is not a valid URL")
	}
	provider = strings.ToLower(u.Scheme)
	defaultHost, ok := currencyProviderHosts[provider]
	if !ok || u.Opaque != "" {
		return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: unsupported scheme (want frankfurter://, ecb:// or openexchangerates://)")
	}
	if (u.Path != "" && u.Path != "/") || u.Fragment != "" {
		return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: a path or fragment is not allowed")
	}
	if u.Host != "" && u.Hostname() == "" {
		return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: host is malformed")
	}

	switch provider {
	case CurrencyProviderOpenExchangeRates:
		if u.User == nil || u.User.Username() == "" {
			return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: openexchangerates:// needs an App ID (openexchangerates://<appid>@[host])")
		}
		if _, hasPassword := u.User.Password(); hasPassword {
			return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: openexchangerates:// takes the App ID alone, without a password")
		}
		key = u.User.Username()
	default:
		if u.User != nil {
			return "", "", "", "", "", fmt.Errorf("ECONUMO_CURRENCY_DSN: %s:// carries no key", provider)
		}
	}

	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: malformed query")
	}
	for name, values := range q {
		if name != "base" && name != "insecure" {
			return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: unknown query parameter (want base or insecure)")
		}
		if len(values) != 1 {
			return "", "", "", "", "", fmt.Errorf("ECONUMO_CURRENCY_DSN: %s is given more than once", name)
		}
	}
	scheme := "https"
	switch q.Get("insecure") {
	case "", "false":
	case "true":
		scheme = "http"
	default:
		return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: insecure must be true or false")
	}

	resolvedBase = envBase
	if values, given := q["base"]; given {
		dsnBase := values[0]
		if !validCurrencyBase(dsnBase) {
			return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: base must be 3 or 4 upper-case letters")
		}
		if baseSet && dsnBase != base {
			return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: base differs from ECONUMO_CURRENCY_BASE")
		}
		resolvedBase = dsnBase
	}
	if provider == CurrencyProviderECB {
		if resolvedBase != "EUR" && (baseSet || q.Has("base")) {
			return "", "", "", "", "", errors.New("ECONUMO_CURRENCY_DSN: ecb:// publishes euro rates only (base EUR)")
		}
		resolvedBase = "EUR"
	}

	host := u.Host
	if host == "" {
		host = defaultHost
	}
	return provider, scheme + "://" + host, key, resolvedBase, "", nil
}

func validCurrencyBase(code string) bool {
	if len(code) < 3 || len(code) > 4 {
		return false
	}
	for _, r := range code {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

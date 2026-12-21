package server

import (
	"time"

	"github.com/econumo/econumo/internal/config"
	appcurrency "github.com/econumo/econumo/internal/currency"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
)

// RateLoader builds the configured provider's loader for the server and the
// CLI. A Config built without config.Load (tests) has no provider and keeps
// Open Exchange Rates with OpenExchangeRatesToken, as before the DSN existed.
func RateLoader(cfg config.Config, now func() time.Time) (appcurrency.RateLoader, error) {
	key := cfg.CurrencyAPIKey
	if cfg.CurrencyProvider == "" {
		key = cfg.OpenExchangeRatesToken
	}
	return currencyrepo.NewRateLoader(cfg.CurrencyProvider, cfg.CurrencyProviderURL, key, now)
}

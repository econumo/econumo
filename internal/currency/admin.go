// Write side of the currency module. The HTTP API exposes no currency
// mutations; these use cases exist only for the CLI admin commands
// (currency:update-rates, currency:add, currency:show-rate-gaps,
// currency:backfill-rates). The read side (read.go) is unchanged.
package currency

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
)

// WriteModel is the write-side persistence port. The infra currency write repo
// implements it. All methods run on the context-bound querier, so the
// WriteService wraps multi-row work in a single transaction via its TxRunner.
type WriteModel interface {
	// CurrencyCodes returns a map of stored code -> currency id for every
	// currency.
	CurrencyCodes(ctx context.Context) (map[string]string, error)
	// CurrencyExists reports whether a currency with the (already-normalized)
	// code exists.
	CurrencyExists(ctx context.Context, code string) (bool, error)
	// InsertCurrency adds a new currency row.
	InsertCurrency(ctx context.Context, c model.CurrencyRow) error
	// UpsertRate inserts or updates a single (date, currency, base) rate.
	UpsertRate(ctx context.Context, r model.RateRow) error
	// LastFetchAt returns when rates were last fetched successfully; ok=false
	// when no fetch was ever recorded.
	LastFetchAt(ctx context.Context) (time.Time, bool, error)
	// MarkFetched records at as the last successful fetch.
	MarkFetched(ctx context.Context, at time.Time) error
	// HasRateOnBaseSince reports whether a rate against baseID is dated on or
	// after since's UTC day.
	HasRateOnBaseSince(ctx context.Context, baseID string, since time.Time) (bool, error)
	// UsedCurrencyCodes returns the sorted global currency codes something
	// converts from or to.
	UsedCurrencyCodes(ctx context.Context) ([]string, error)
	// RatedPeriods returns every (period, code) pair with a rate against
	// baseID in [from, to).
	RatedPeriods(ctx context.Context, baseID string, period model.RatePeriod, from, to time.Time) ([]model.RatedPeriod, error)
	// EarliestTransactionDate returns the oldest transaction's date; ok=false
	// when there are none.
	EarliestTransactionDate(ctx context.Context) (time.Time, bool, error)
}

// WriteService is the currency write-use-case orchestrator.
type WriteService struct {
	write  WriteModel
	tx     port.TxRunner
	clock  port.Clock
	nextID func() vo.Id
}

// NewWriteService wires the currency write service.
func NewWriteService(write WriteModel, tx port.TxRunner, clock port.Clock) *WriteService {
	return &WriteService{write: write, tx: tx, clock: clock, nextID: vo.NewId}
}

// AvailableCodes returns every stored currency code (for the rate loader's
// `symbols` request). Order is unspecified.
func (s *WriteService) AvailableCodes(ctx context.Context) ([]string, error) {
	codes, err := s.write.CurrencyCodes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(codes))
	for code := range codes {
		out = append(out, code)
	}
	// Sorted so the rate-loader's outbound `symbols` request and its debug log are
	// deterministic (the source map iteration order is not).
	sort.Strings(out)
	return out, nil
}

// LastFetchAt: ok=false when no fetch was ever recorded.
func (s *WriteService) LastFetchAt(ctx context.Context) (time.Time, bool, error) {
	return s.write.LastFetchAt(ctx)
}

// HasRateOnBaseSince: a rate against baseID dated on or after since's UTC day exists.
func (s *WriteService) HasRateOnBaseSince(ctx context.Context, baseID string, since time.Time) (bool, error) {
	return s.write.HasRateOnBaseSince(ctx, baseID, since)
}

// MarkFetched records a fetch that stored at least one rate for today.
func (s *WriteService) MarkFetched(ctx context.Context, at time.Time) error {
	return s.write.MarkFetched(ctx, at)
}

// UpdateRates upserts every loaded rate whose currency AND base code both resolve
// to a known currency, in one transaction. Unknown codes are skipped (not an
// error). Returns the number of rates actually written.
func (s *WriteService) UpdateRates(ctx context.Context, rates []model.RateInput) (int, error) {
	codes, err := s.write.CurrencyCodes(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		for _, r := range rates {
			currencyID, ok := codes[normalizeCode(r.Code)]
			if !ok {
				continue
			}
			baseID, ok := codes[normalizeCode(r.Base)]
			if !ok {
				continue
			}
			if err := s.write.UpsertRate(ctx, model.RateRow{
				ID:             s.nextID().String(),
				CurrencyID:     currencyID,
				BaseCurrencyID: baseID,
				Date:           r.Date,
				Rate:           r.Rate,
			}); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// maxFractionDigits bounds the admin-supplied fraction-digits override. ISO 4217
// itself tops out at 4, but the override exists to allow higher display
// precision, so the cap is only tight enough to keep the value well inside the
// int16 the currencies row stores it in.
const maxFractionDigits = 18

// AddCurrency creates a currency if its code is not already present. The symbol
// and (when not overridden) the fraction digits come from the ICU tables.
// Returns whether a row was created (false = the code already existed).
func (s *WriteService) AddCurrency(ctx context.Context, code string, name *string, fractionDigits *int) (bool, error) {
	c, err := validateCode(code)
	if err != nil {
		return false, err
	}
	exists, err := s.write.CurrencyExists(ctx, c)
	if err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}
	digits := FractionDigits(c)
	if fractionDigits != nil {
		if *fractionDigits < 0 || *fractionDigits > maxFractionDigits {
			msg := fmt.Sprintf("Fraction digits must be 0-%d", maxFractionDigits)
			return false, errs.NewValidation(msg,
				errs.FieldError{Key: "fractionDigits", Message: msg})
		}
		digits = *fractionDigits
	}
	row := model.CurrencyRow{
		ID:             s.nextID().String(),
		Code:           c,
		Symbol:         Symbol(c),
		Name:           name,
		FractionDigits: digits,
		CreatedAt:      s.clock.Now(),
	}
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		return s.write.InsertCurrency(ctx, row)
	}); err != nil {
		return false, err
	}
	return true, nil
}

// normalizeCode upppercases and trims a currency code for map lookup. The stored
// codes are uppercase ISO 4217.
func normalizeCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// validateCode normalizes and validates a global currency code, returning a
// *ValidationError on failure. Globals take 3 or 4 letters: ISO 4217 codes are
// 3, but Open Exchange Rates publishes some digital currencies under 4 (DASH,
// DOGE). The CLI path's field key ("currency") is frozen.
func validateCode(code string) (string, error) {
	c := normalizeCode(code)
	if len(c) < 3 || len(c) > 4 || !isAlpha(c) {
		return "", invalidCode("currency")
	}
	return c, nil
}

// validateCodeField enforces the ISO 4217 shape (3 ASCII letters) for a user's
// custom currency, with a caller-chosen field key for use cases (e.g.
// create-currency) whose wire contract keys the error differently.
func validateCodeField(code, key string) (string, error) {
	c := normalizeCode(code)
	if len(c) != 3 || !isAlpha(c) {
		return "", invalidCode(key)
	}
	return c, nil
}

func invalidCode(key string) error {
	return errs.NewValidation("CurrencyCode is incorrect",
		errs.FieldError{Key: key, Message: "CurrencyCode is incorrect", Code: errs.CodeInvalidCurrencyCode})
}

func isAlpha(s string) bool {
	for _, r := range s {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

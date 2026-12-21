// Loader is the adapter that loads exchange rates from the Open Exchange
// Rates API for the currency:update-rates CLI command: it picks the latest or
// historical endpoint by date, requests the configured base + symbols, and
// maps the response into model.RateInput values keyed by ISO code.
package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
)

// apiBaseURL is the Open Exchange Rates API root. The latest/historical endpoints
// hang off it; it is a Loader field (defaulted here) only so tests can point the
// loader at an httptest server.
const apiBaseURL = "https://openexchangerates.org/api"

// Loader fetches and parses Open Exchange Rates responses.
type Loader struct {
	token   string
	client  *http.Client
	now     func() time.Time
	baseURL string
}

// NewLoader wires the loader. token is OPEN_EXCHANGE_RATES_TOKEN; now supplies
// the current time (used only to decide latest-vs-historical for a given date).
func NewLoader(token string, now func() time.Time) *Loader {
	return &Loader{
		token:   token,
		client:  newLoaderClient(),
		now:     now,
		baseURL: apiBaseURL,
	}
}

// apiResponse is the subset of the Open Exchange Rates JSON we consume.
type apiResponse struct {
	Timestamp int64              `json:"timestamp"`
	Base      string             `json:"base"`
	Rates     map[string]float64 `json:"rates"`
}

// Load fetches rates for the given date and base currency, limited to symbols
// (when non-empty). It uses the latest endpoint when date is today, else the
// historical endpoint. The returned rates carry the published date derived from
// the response timestamp (at midnight UTC).
func (l *Loader) Load(ctx context.Context, date time.Time, base string, symbols []string) ([]model.RateInput, error) {
	if l.token == "" {
		return nil, fmt.Errorf("OPEN_EXCHANGE_RATES_TOKEN is not set")
	}

	endpoint := fmt.Sprintf("%s/historical/%s.json", l.baseURL, date.Format(datetime.DateLayout))
	if date.Format(datetime.DateLayout) == l.now().Format(datetime.DateLayout) {
		endpoint = l.baseURL + "/latest.json"
	}

	q := url.Values{}
	q.Set("app_id", l.token)
	if base != "" {
		q.Set("base", base)
	}
	if len(symbols) > 0 {
		q.Set("symbols", strings.Join(symbols, ","))
	}
	// Digital currencies other than BTC (ETH, LTC, XMR, ...) are only returned
	// with show_alternative. It adds rates and changes none, and `symbols` still
	// limits the response to the stored codes, so it is always on.
	q.Set("show_alternative", "1")

	// Log the endpoint + non-secret params (NOT the full URL — that carries the
	// app_id token in its query). Visible at -vv/-vvv; the full code list is shown
	// (the operator running -vvv wants the detail), with a count for convenience.
	slog.Debug("openexchangerates: requesting rates",
		"endpoint", endpoint, "base", base, "count", len(symbols), "symbols", strings.Join(symbols, ","))

	// The query carries the App ID, so the request's errors are static and never
	// quote the URL, the transport's text or the provider's body.
	body, err := getCapped(ctx, l.client, endpoint+"?"+q.Encode(), maxRateBody, "open exchange rates", l.token)
	if err != nil {
		return nil, oxrError(err)
	}

	var data apiResponse
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("decode open exchange rates response: malformed JSON")
	}

	published := time.Unix(data.Timestamp, 0).UTC()
	pubDate := time.Date(published.Year(), published.Month(), published.Day(), 0, 0, 0, 0, time.UTC)

	out := make([]model.RateInput, 0, len(data.Rates))
	for code, rate := range data.Rates {
		out = append(out, model.RateInput{
			Code: code,
			Base: data.Base,
			// NUMERIC(19,8): fixed 8 fractional digits, matching the rate column
			// scale and the read side's vo.NewDecimal normalization.
			Rate: strconv.FormatFloat(rate, 'f', 8, 64),
			Date: pubDate,
		})
	}
	return out, nil
}

// oxrErrorIDs are the error identifiers Open Exchange Rates documents. Only these are repeated: a
// mirror could answer with any word, the App ID included.
var oxrErrorIDs = map[string]bool{
	"not_found": true, "missing_app_id": true, "invalid_app_id": true,
	"not_allowed": true, "access_restricted": true, "invalid_base": true,
}

// oxrError adds the provider's error identifier to a non-200 answer. Only an identifier is taken:
// the body's description, or any other text, can quote the App ID.
func oxrError(err error) error {
	var se *statusError
	if !errors.As(err, &se) {
		return err
	}
	var body struct {
		Message string `json:"message"`
	}
	id := ""
	if json.Unmarshal(se.body, &body) == nil && oxrErrorIDs[body.Message] {
		id = body.Message
	}
	msg := fmt.Sprintf("open exchange rates request failed (%d)", se.status)
	if id != "" {
		msg = fmt.Sprintf("open exchange rates request failed (%d: %s)", se.status, id)
	}
	if id == "invalid_app_id" || id == "missing_app_id" || (id == "" && se.status == http.StatusUnauthorized) {
		msg += ": check the App ID"
	}
	return errors.New(msg)
}

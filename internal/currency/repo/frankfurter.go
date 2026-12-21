package repo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
)

// FrankfurterLoader loads rates from a Frankfurter v2 server.
type FrankfurterLoader struct {
	client  *http.Client
	now     func() time.Time
	baseURL string
}

type frankfurterRow struct {
	Date  string          `json:"date"`
	Base  string          `json:"base"`
	Quote string          `json:"quote"`
	Rate  json.RawMessage `json:"rate"`
}

// Load asks for every quote of base, without a symbol list, so one code the
// server does not know cannot fail the request; unasked codes are dropped here.
// Each row keeps its own publication date, capped at the requested date.
func (l *FrankfurterLoader) Load(ctx context.Context, date time.Time, base string, symbols []string) ([]model.RateInput, error) {
	if base == "" {
		return nil, fmt.Errorf("frankfurter: a base currency is required")
	}
	requested := dayOf(date)
	q := url.Values{}
	q.Set("base", base)
	if requested.Before(dayOf(l.now())) {
		q.Set("date", requested.Format(datetime.DateLayout))
	}
	endpoint := l.baseURL + "/v2/rates"
	slog.Debug("frankfurter: requesting rates", "endpoint", endpoint, "base", base, "date", q.Get("date"))

	body, err := getCapped(ctx, l.client, endpoint+"?"+q.Encode(), maxRateBody, "frankfurter", "")
	if err != nil {
		return nil, err
	}
	var rows []frankfurterRow
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("frankfurter: malformed response")
	}

	wanted := symbolFilter(symbols)
	type pick struct {
		published time.Time
		rate      string
	}
	picked := map[string]pick{}
	for _, row := range rows {
		if row.Base != base {
			return nil, fmt.Errorf("frankfurter: answer base %q, want %q", row.Base, base)
		}
		if wanted != nil && !wanted[row.Quote] {
			continue
		}
		published, err := time.Parse(datetime.DateLayout, row.Date)
		if err != nil {
			return nil, fmt.Errorf("frankfurter: malformed date in the response")
		}
		rate, ok := formatRate(string(bytes.Trim(row.Rate, `"`)))
		if !ok {
			continue
		}
		if prev, seen := picked[row.Quote]; seen && !published.After(prev.published) {
			continue
		}
		picked[row.Quote] = pick{published: published, rate: rate}
	}
	if len(picked) == 0 {
		return nil, fmt.Errorf("frankfurter: the response has no usable rate")
	}

	out := make([]model.RateInput, 0, len(picked))
	for code, p := range picked {
		// Across time zones a quote can be dated after the requested day.
		d := p.published
		if d.After(requested) {
			d = requested
		}
		out = append(out, model.RateInput{Code: code, Base: base, Rate: p.rate, Date: d})
	}
	return out, nil
}

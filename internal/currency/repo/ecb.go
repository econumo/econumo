package repo

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
)

const (
	ecbBase       = "EUR"
	ecbLookback   = 7 * 24 * time.Hour
	ecb90DayRange = 90 * 24 * time.Hour
)

var ecbHistoryStart = time.Date(1999, 1, 4, 0, 0, 0, 0, time.UTC)

// ECBLoader loads the ECB euro reference rates (units per EUR).
type ECBLoader struct {
	client  *http.Client
	now     func() time.Time
	baseURL string

	// history is the full CSV history, parsed once for the backfill command's
	// many dates; nil until a download has parsed successfully.
	mu      sync.Mutex
	history ecbFixes
}

// ecbFixes maps a fix date to its code -> raw rate cells.
type ecbFixes map[time.Time]map[string]string

type ecbEnvelope struct {
	Days []struct {
		Time  string `xml:"time,attr"`
		Rates []struct {
			Currency string `xml:"currency,attr"`
			Rate     string `xml:"rate,attr"`
		} `xml:"Cube"`
	} `xml:"Cube>Cube"`
}

// Load returns the fix of date, or for a day without one (weekend, TARGET
// holiday) the latest earlier fix within 7 days, under that fix's own date.
// Today reads the daily file, the last 90 days the 90-day file, older dates
// (and a date the shorter file cannot answer) the full history.
func (l *ECBLoader) Load(ctx context.Context, date time.Time, base string, symbols []string) ([]model.RateInput, error) {
	if base != ecbBase {
		return nil, fmt.Errorf("ecb: rates are published against EUR only, not %q", base)
	}
	requested := dayOf(date)
	if requested.Before(ecbHistoryStart) {
		return nil, fmt.Errorf("ecb: no rates before %s", ecbHistoryStart.Format(datetime.DateLayout))
	}

	today := dayOf(l.now())
	var short string
	switch {
	case !requested.Before(today):
		short = "eurofxref-daily.xml"
	case !requested.Before(today.Add(-ecb90DayRange)):
		short = "eurofxref-hist-90d.xml"
	}
	if short != "" {
		fixes, err := l.fetchXML(ctx, short)
		if err != nil {
			return nil, err
		}
		if fixDate, ok := fixes.latestUpTo(requested); ok {
			return ecbRates(fixDate, fixes[fixDate], symbols)
		}
	}

	history, err := l.loadHistory(ctx)
	if err != nil {
		return nil, err
	}
	fixDate, ok := history.latestUpTo(requested)
	if !ok {
		return nil, fmt.Errorf("ecb: no fix within 7 days before %s", requested.Format(datetime.DateLayout))
	}
	return ecbRates(fixDate, history[fixDate], symbols)
}

func (f ecbFixes) latestUpTo(date time.Time) (time.Time, bool) {
	for d := date; !d.Before(date.Add(-ecbLookback)); d = d.AddDate(0, 0, -1) {
		if _, ok := f[d]; ok {
			return d, true
		}
	}
	return time.Time{}, false
}

func ecbRates(fixDate time.Time, cells map[string]string, symbols []string) ([]model.RateInput, error) {
	wanted := symbolFilter(symbols)
	out := make([]model.RateInput, 0, len(cells))
	for code, raw := range cells {
		if wanted != nil && !wanted[code] {
			continue
		}
		rate, ok := formatRate(raw)
		if !ok {
			continue
		}
		out = append(out, model.RateInput{Code: code, Base: ecbBase, Rate: rate, Date: fixDate})
	}
	if len(out) == 0 {
		return nil, errors.New("ecb: the response has no usable rate")
	}
	return out, nil
}

func (l *ECBLoader) fetchXML(ctx context.Context, file string) (ecbFixes, error) {
	endpoint := l.baseURL + "/stats/eurofxref/" + file
	slog.Debug("ecb: requesting rates", "endpoint", endpoint)
	body, err := getCapped(ctx, l.client, endpoint, maxRateBody, "ecb", "")
	if err != nil {
		return nil, err
	}
	var env ecbEnvelope
	if err := xml.Unmarshal(body, &env); err != nil {
		return nil, errors.New("ecb: malformed XML response")
	}
	fixes := ecbFixes{}
	for _, d := range env.Days {
		t, err := time.Parse(datetime.DateLayout, d.Time)
		if err != nil {
			return nil, errors.New("ecb: malformed date in the response")
		}
		cells := make(map[string]string, len(d.Rates))
		for _, r := range d.Rates {
			cells[r.Currency] = r.Rate
		}
		fixes[t] = cells
	}
	// An empty file is a provider fault; falling back to the history would
	// hide it behind a multi-megabyte download.
	if len(fixes) == 0 {
		return nil, errors.New("ecb: the response has no dated fix")
	}
	return fixes, nil
}

func (l *ECBLoader) loadHistory(ctx context.Context) (ecbFixes, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.history != nil {
		return l.history, nil
	}
	endpoint := l.baseURL + "/stats/eurofxref/eurofxref-hist.zip"
	slog.Debug("ecb: requesting the rate history", "endpoint", endpoint)
	body, err := getCapped(ctx, l.client, endpoint, maxHistoryZip, "ecb", "")
	if err != nil {
		return nil, err
	}
	history, err := parseECBHistory(body)
	if err != nil {
		return nil, err
	}
	l.history = history
	return history, nil
}

func parseECBHistory(zipped []byte) (ecbFixes, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		return nil, errors.New("ecb: malformed history archive")
	}
	var entry *zip.File
	for _, f := range zr.File {
		if strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
			entry = f
			break
		}
	}
	if entry == nil {
		return nil, errors.New("ecb: the history archive holds no CSV")
	}
	rc, err := entry.Open()
	if err != nil {
		return nil, errors.New("ecb: malformed history archive")
	}
	defer func() { _ = rc.Close() }()
	// The header's declared size is not trusted; the read itself is capped.
	data, err := io.ReadAll(io.LimitReader(rc, maxHistoryCSV+1))
	if err != nil {
		return nil, errors.New("ecb: malformed history archive")
	}
	if len(data) > maxHistoryCSV {
		return nil, fmt.Errorf("ecb: the history CSV is larger than %d bytes", maxHistoryCSV)
	}

	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil || len(records) < 2 {
		return nil, errors.New("ecb: malformed history CSV")
	}
	header := records[0]
	fixes := make(ecbFixes, len(records)-1)
	for _, rec := range records[1:] {
		if len(rec) == 0 {
			continue
		}
		t, err := time.Parse(datetime.DateLayout, strings.TrimSpace(rec[0]))
		if err != nil {
			return nil, errors.New("ecb: malformed date in the history CSV")
		}
		cells := map[string]string{}
		for i := 1; i < len(rec) && i < len(header); i++ {
			code := strings.TrimSpace(header[i])
			cell := strings.TrimSpace(rec[i])
			if code == "" || cell == "" || cell == "N/A" {
				continue
			}
			cells[code] = cell
		}
		fixes[t] = cells
	}
	return fixes, nil
}

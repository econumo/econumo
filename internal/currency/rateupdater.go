package currency

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/port"
)

// RateLoader fetches exchange rates for a date/base/symbol set. The Open
// Exchange Rates adapter (currency/repo.Loader) satisfies it; declared here so
// this package does not import its own repo subpackage.
type RateLoader interface {
	Load(ctx context.Context, date time.Time, base string, symbols []string) ([]model.RateInput, error)
}

// rateStore is the write-side surface the updater needs. *WriteService satisfies it.
type rateStore interface {
	LastFetchAt(ctx context.Context) (time.Time, bool, error)
	MarkFetched(ctx context.Context, at time.Time) error
	HasRateOnBaseSince(ctx context.Context, baseID string, since time.Time) (bool, error)
	AvailableCodes(ctx context.Context) ([]string, error)
	UpdateRates(ctx context.Context, rates []model.RateInput) (int, error)
}

// RateUpdater periodically refreshes exchange rates in-process. Only serve
// starts it; when disabled (no interval) StartPolling is a no-op, so tests and
// the CLI stay hermetic.
type RateUpdater struct {
	enabled  bool
	interval time.Duration
	// tick is shorter than any interval so a failed attempt is retried within
	// the hour instead of a whole interval later.
	tick   time.Duration
	base   model.BaseCurrency
	loader RateLoader
	svc    rateStore
	clock  port.Clock
	// failing is set after a failed load so a provider that stays unreachable
	// logs one WARN, not one per tick.
	failing atomic.Bool
}

// NewRateUpdater wires the updater. intervalDays is the refresh cadence in days.
func NewRateUpdater(enabled bool, intervalDays int, base model.BaseCurrency, loader RateLoader, svc rateStore, clock port.Clock) *RateUpdater {
	return &RateUpdater{
		enabled:  enabled,
		interval: time.Duration(intervalDays) * 24 * time.Hour,
		tick:     time.Hour,
		base:     base,
		loader:   loader,
		svc:      svc,
		clock:    clock,
	}
}

func (u *RateUpdater) Enabled() bool { return u.enabled }

// StartPolling launches the background refresh (boot + every tick). No-op
// when disabled. Only serve calls this; it exits on ctx cancellation.
func (u *RateUpdater) StartPolling(ctx context.Context) {
	if !u.enabled {
		return
	}
	go u.run(ctx)
}

func (u *RateUpdater) run(ctx context.Context) {
	u.updateOnce(ctx)
	ticker := time.NewTicker(u.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			u.updateOnce(ctx)
		}
	}
}

// updateOnce fetches today's rates when the last successful fetch is at least
// the interval old, or was never recorded. Freshness is the fetch time, not the
// newest publication date: providers date rows per currency and can run a day
// ahead. All errors are logged and swallowed: a background job must never crash
// the server, and nothing is recorded, so the next tick tries again.
func (u *RateUpdater) updateOnce(ctx context.Context) {
	if !u.enabled {
		return
	}
	now := u.clock.Now()

	if last, ok, err := u.svc.LastFetchAt(ctx); err != nil {
		slog.Warn("rate updater: last-fetch check failed", "err", err)
		// A transient read error must not wedge the schedule.
	} else if ok && !last.After(now) && now.Sub(last) < u.interval && u.ratesOnBase(ctx, last) {
		// A record ahead of now (written under a wrong clock, common on a
		// desktop) counts as stale, or every tick would skip until the clock
		// passed it.
		slog.Debug("rate updater: rates fresh, skipping", "last_fetch_at", last.UTC().Format(time.DateTime))
		return
	}

	codes, err := u.svc.AvailableCodes(ctx)
	if err != nil {
		slog.Warn("rate updater: available-codes failed", "err", err)
		return
	}
	rates, err := u.loader.Load(ctx, now, u.base.Code, codes)
	if err != nil {
		if u.failing.Swap(true) {
			slog.Debug("rate updater: load failed again", "err", err)
		} else {
			slog.Warn("rate updater: load failed, retrying hourly; ECONUMO_CURRENCY_UPDATE_INTERVAL=0 turns downloads off", "err", err)
		}
		return
	}
	u.failing.Store(false)
	FileUnderToday(rates, now)
	n, err := u.svc.UpdateRates(ctx, rates)
	if err != nil {
		slog.Warn("rate updater: update failed", "err", err)
		return
	}
	if n == 0 {
		slog.Warn("rate updater: no rate stored", "loaded", len(rates))
		return
	}
	// The attempt's start, not its end: marking after a slow fetch would push
	// each next fetch one tick later.
	if err := u.svc.MarkFetched(ctx, now); err != nil {
		slog.Warn("rate updater: recording the fetch failed", "err", err)
		return
	}
	slog.Info("rate updater: rates refreshed", "loaded", len(rates), "updated", n)
}

// ratesOnBase reports whether a rate against the configured base is dated on or after the fresh
// mark's day. After the operator changes the base (ecb://, ECONUMO_CURRENCY_BASE), or with no rate
// stored, a fresh mark would leave every conversion 1:1 until it aged out, so the updater fetches
// anyway. The check is by the configured base, not the newest row's: after a same-day switch both
// bases' rows share today's date. A read error counts as on the base: the mark decides, as before.
func (u *RateUpdater) ratesOnBase(ctx context.Context, last time.Time) bool {
	ok, err := u.svc.HasRateOnBaseSince(ctx, u.base.ID, last)
	if err != nil {
		slog.Warn("rate updater: base rate check failed", "err", err)
		return true
	}
	return ok
}

// FileUnderToday dates every row of a fetch for today with today's UTC date. Providers date rows by
// their publication (the ECB's Friday fix on a Saturday, Frankfurter per currency), and a fetch
// kept under those dates leaves a month that starts on a weekend without a rate of its own, which
// conversion and the import guard need. The rates in force today are today's rates.
func FileUnderToday(rates []model.RateInput, now time.Time) {
	now = now.UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for i := range rates {
		rates[i].Date = day
	}
}

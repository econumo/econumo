// Write side of the currency repository: implements app/currency.WriteModel for
// the CLI admin commands (the HTTP API has no currency mutations). Every method
// runs on the context-bound DBTX, so the WriteService transaction
// (TxManager.WithTx) wraps them transparently.
package repo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	appcurrency "github.com/econumo/econumo/internal/currency"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
)

// Canonical write row/param types (the sqlite-generated ones).
type (
	codeRow         = sqlitegen.ListCurrencyCodesRow
	insertCurrencyP = sqlitegen.InsertCurrencyParams
	upsertSettingP  = sqlitegen.UpsertInstanceSettingParams
)

const lastFetchKey = "rates.last_fetch_at"

// upsertRateP carries the rate date as a time.Time so the pgsql adapter passes
// it to its native DATE column untouched; only the sqlite adapter renders the
// 'Y-m-d' text its query binds.
type upsertRateP struct {
	ID             string
	CurrencyID     string
	BaseCurrencyID string
	PublishedAt    time.Time
	Rate           string
}

// writeQuerier is the engine-agnostic write surface, in the canonical types.
type writeQuerier interface {
	ListCurrencyCodes(ctx context.Context, db backend.DBTX) ([]codeRow, error)
	GetCurrencyByCode(ctx context.Context, db backend.DBTX, code string) error
	InsertCurrency(ctx context.Context, db backend.DBTX, p insertCurrencyP) error
	UpsertCurrencyRate(ctx context.Context, db backend.DBTX, p upsertRateP) error
	GetInstanceSetting(ctx context.Context, db backend.DBTX, key string) (string, error)
	UpsertInstanceSetting(ctx context.Context, db backend.DBTX, p upsertSettingP) error
	GetLatestRateBase(ctx context.Context, db backend.DBTX) (string, error)
	HasRateOnBaseSince(ctx context.Context, db backend.DBTX, baseID string, since time.Time) (bool, error)
	ListUsedGlobalCurrencyCodes(ctx context.Context, db backend.DBTX) ([]string, error)
	ListRatedPeriods(ctx context.Context, db backend.DBTX, p ratedPeriodsP) ([]ratedPeriodRow, error)
	GetEarliestTransactionDate(ctx context.Context, db backend.DBTX) (time.Time, error)
}

type ratedPeriodRow = sqlitegen.ListRatedPeriodsRow

// ratedPeriodsP carries the bounds as time.Time and the period as the model
// value; each adapter renders its own engine's date text and format layout.
type ratedPeriodsP struct {
	Period         model.RatePeriod
	BaseCurrencyID string
	From           time.Time
	To             time.Time
}

// periodLayout is the Go layout of the period text ListRatedPeriods returns.
func periodLayout(p model.RatePeriod) string {
	if p == model.RatePeriodDay {
		return datetime.DateLayout
	}
	return "2006-01"
}

// WriteRepo implements app/currency.WriteModel over the sqlc write queries.
type WriteRepo struct {
	tx *backend.TxManager
	q  writeQuerier
}

var _ appcurrency.WriteModel = (*WriteRepo)(nil)

// NewWriteRepo selects the engine write querier by driver name.
func NewWriteRepo(driver string, tx *backend.TxManager) *WriteRepo {
	switch driver {
	case "sqlite":
		return &WriteRepo{tx: tx, q: sqliteWriteQuerier{}}
	case "postgresql":
		return &WriteRepo{tx: tx, q: pgsqlWriteQuerier{}}
	default:
		panic("currencyrepo: unknown database driver " + driver)
	}
}

func (r *WriteRepo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

// CurrencyCodes returns stored code -> currency id for every currency.
func (r *WriteRepo) CurrencyCodes(ctx context.Context) (map[string]string, error) {
	rows, err := r.q.ListCurrencyCodes(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, c := range rows {
		out[c.Code] = c.ID
	}
	return out, nil
}

// CurrencyExists reports whether a currency with the code exists.
func (r *WriteRepo) CurrencyExists(ctx context.Context, code string) (bool, error) {
	if err := r.q.GetCurrencyByCode(ctx, r.db(ctx), code); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// InsertCurrency adds a new currencies row.
func (r *WriteRepo) InsertCurrency(ctx context.Context, c model.CurrencyRow) error {
	return r.q.InsertCurrency(ctx, r.db(ctx), insertCurrencyP{
		ID:             c.ID,
		Code:           c.Code,
		Symbol:         c.Symbol,
		Name:           c.Name,
		FractionDigits: int16(c.FractionDigits),
		CreatedAt:      c.CreatedAt,
	})
}

// UpsertRate inserts or updates a single rate for the calendar day of rr.Date,
// so the per-day ON CONFLICT upsert dedupes correctly.
func (r *WriteRepo) UpsertRate(ctx context.Context, rr model.RateRow) error {
	return r.q.UpsertCurrencyRate(ctx, r.db(ctx), upsertRateP{
		ID:             rr.ID,
		CurrencyID:     rr.CurrencyID,
		BaseCurrencyID: rr.BaseCurrencyID,
		PublishedAt:    rr.Date,
		Rate:           rr.Rate,
	})
}

// LastFetchAt: ok=false when no fetch was ever recorded.
func (r *WriteRepo) LastFetchAt(ctx context.Context) (time.Time, bool, error) {
	v, err := r.q.GetInstanceSetting(ctx, r.db(ctx), lastFetchKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, err
	}
	at, err := time.ParseInLocation(datetime.Layout, v, time.UTC)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("%s holds an unreadable time", lastFetchKey)
	}
	return at, true, nil
}

// MarkFetched stores at to the second, in UTC: the text layout of every
// SQLite datetime.
func (r *WriteRepo) MarkFetched(ctx context.Context, at time.Time) error {
	at = at.UTC().Truncate(time.Second)
	return r.q.UpsertInstanceSetting(ctx, r.db(ctx), upsertSettingP{
		Key:       lastFetchKey,
		Value:     at.Format(datetime.Layout),
		UpdatedAt: at,
	})
}

// LatestRateBase returns the base currency id of the newest stored rate;
// ok=false when no rates exist.
func (r *WriteRepo) LatestRateBase(ctx context.Context) (string, bool, error) {
	id, err := r.q.GetLatestRateBase(ctx, r.db(ctx))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return id, true, nil
}

// HasRateOnBaseSince reports whether a rate against baseID is dated on or after since's UTC day.
func (r *WriteRepo) HasRateOnBaseSince(ctx context.Context, baseID string, since time.Time) (bool, error) {
	since = since.UTC()
	return r.q.HasRateOnBaseSince(ctx, r.db(ctx), baseID, time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.UTC))
}

// UsedCurrencyCodes returns the global currency codes something converts from
// or to, sorted.
func (r *WriteRepo) UsedCurrencyCodes(ctx context.Context) ([]string, error) {
	return r.q.ListUsedGlobalCurrencyCodes(ctx, r.db(ctx))
}

// RatedPeriods returns every (period, code) pair with a rate against baseID in
// [from, to).
func (r *WriteRepo) RatedPeriods(ctx context.Context, baseID string, period model.RatePeriod, from, to time.Time) ([]model.RatedPeriod, error) {
	rows, err := r.q.ListRatedPeriods(ctx, r.db(ctx), ratedPeriodsP{Period: period, BaseCurrencyID: baseID, From: from, To: to})
	if err != nil {
		return nil, err
	}
	layout := periodLayout(period)
	out := make([]model.RatedPeriod, 0, len(rows))
	for _, row := range rows {
		start, err := time.Parse(layout, row.Period)
		if err != nil {
			return nil, err
		}
		out = append(out, model.RatedPeriod{Start: start, Code: row.Code})
	}
	return out, nil
}

// EarliestTransactionDate returns the oldest transaction's spent_at; ok=false
// when there are no transactions.
func (r *WriteRepo) EarliestTransactionDate(ctx context.Context) (time.Time, bool, error) {
	t, err := r.q.GetEarliestTransactionDate(ctx, r.db(ctx))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, err
	}
	return t, true, nil
}

// sqliteWriteQuerier is the native passthrough (canonical types ARE sqlite's).
type sqliteWriteQuerier struct{}

var _ writeQuerier = sqliteWriteQuerier{}

func (sqliteWriteQuerier) ListCurrencyCodes(ctx context.Context, db backend.DBTX) ([]codeRow, error) {
	return sqlitegen.New(db).ListCurrencyCodes(ctx)
}

func (sqliteWriteQuerier) GetCurrencyByCode(ctx context.Context, db backend.DBTX, code string) error {
	_, err := sqlitegen.New(db).GetCurrencyByCode(ctx, code)
	return err
}

func (sqliteWriteQuerier) InsertCurrency(ctx context.Context, db backend.DBTX, p insertCurrencyP) error {
	return sqlitegen.New(db).InsertCurrency(ctx, p)
}

func (sqliteWriteQuerier) UpsertCurrencyRate(ctx context.Context, db backend.DBTX, p upsertRateP) error {
	return sqlitegen.New(db).UpsertCurrencyRate(ctx, sqlitegen.UpsertCurrencyRateParams{
		ID:             p.ID,
		CurrencyID:     p.CurrencyID,
		BaseCurrencyID: p.BaseCurrencyID,
		PublishedAt:    p.PublishedAt.Format(datetime.DateLayout),
		Rate:           p.Rate,
	})
}

func (sqliteWriteQuerier) GetInstanceSetting(ctx context.Context, db backend.DBTX, key string) (string, error) {
	return sqlitegen.New(db).GetInstanceSetting(ctx, key)
}

func (sqliteWriteQuerier) UpsertInstanceSetting(ctx context.Context, db backend.DBTX, p upsertSettingP) error {
	return sqlitegen.New(db).UpsertInstanceSetting(ctx, p)
}

func (sqliteWriteQuerier) GetLatestRateBase(ctx context.Context, db backend.DBTX) (string, error) {
	return sqlitegen.New(db).GetLatestRateBase(ctx)
}

func (sqliteWriteQuerier) HasRateOnBaseSince(ctx context.Context, db backend.DBTX, baseID string, since time.Time) (bool, error) {
	found, err := sqlitegen.New(db).HasRateOnBaseSince(ctx, sqlitegen.HasRateOnBaseSinceParams{BaseCurrencyID: baseID, Since: since.Format(datetime.DateLayout)})
	return found != 0, err
}

func (sqliteWriteQuerier) ListUsedGlobalCurrencyCodes(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListUsedGlobalCurrencyCodes(ctx)
}

func (sqliteWriteQuerier) ListRatedPeriods(ctx context.Context, db backend.DBTX, p ratedPeriodsP) ([]ratedPeriodRow, error) {
	layout := "%Y-%m"
	if p.Period == model.RatePeriodDay {
		layout = "%Y-%m-%d"
	}
	return sqlitegen.New(db).ListRatedPeriods(ctx, sqlitegen.ListRatedPeriodsParams{
		Layout:         layout,
		BaseCurrencyID: p.BaseCurrencyID,
		FromDate:       p.From.Format(datetime.DateLayout),
		ToDate:         p.To.Format(datetime.DateLayout),
	})
}

func (sqliteWriteQuerier) GetEarliestTransactionDate(ctx context.Context, db backend.DBTX) (time.Time, error) {
	return sqlitegen.New(db).GetEarliestTransactionDate(ctx)
}

// pgsqlWriteQuerier is the thin whole-struct conversion shim.
type pgsqlWriteQuerier struct{}

var _ writeQuerier = pgsqlWriteQuerier{}

func (pgsqlWriteQuerier) ListCurrencyCodes(ctx context.Context, db backend.DBTX) ([]codeRow, error) {
	rows, err := pgsqlgen.New(db).ListCurrencyCodes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]codeRow, len(rows))
	for i, r := range rows {
		out[i] = codeRow(r)
	}
	return out, nil
}

func (pgsqlWriteQuerier) GetCurrencyByCode(ctx context.Context, db backend.DBTX, code string) error {
	_, err := pgsqlgen.New(db).GetCurrencyByCode(ctx, code)
	return err
}

func (pgsqlWriteQuerier) InsertCurrency(ctx context.Context, db backend.DBTX, p insertCurrencyP) error {
	return pgsqlgen.New(db).InsertCurrency(ctx, pgsqlgen.InsertCurrencyParams(p))
}

func (pgsqlWriteQuerier) UpsertCurrencyRate(ctx context.Context, db backend.DBTX, p upsertRateP) error {
	return pgsqlgen.New(db).UpsertCurrencyRate(ctx, pgsqlgen.UpsertCurrencyRateParams(p))
}

func (pgsqlWriteQuerier) GetInstanceSetting(ctx context.Context, db backend.DBTX, key string) (string, error) {
	return pgsqlgen.New(db).GetInstanceSetting(ctx, key)
}

func (pgsqlWriteQuerier) UpsertInstanceSetting(ctx context.Context, db backend.DBTX, p upsertSettingP) error {
	return pgsqlgen.New(db).UpsertInstanceSetting(ctx, pgsqlgen.UpsertInstanceSettingParams(p))
}

func (pgsqlWriteQuerier) GetLatestRateBase(ctx context.Context, db backend.DBTX) (string, error) {
	return pgsqlgen.New(db).GetLatestRateBase(ctx)
}

func (pgsqlWriteQuerier) HasRateOnBaseSince(ctx context.Context, db backend.DBTX, baseID string, since time.Time) (bool, error) {
	return pgsqlgen.New(db).HasRateOnBaseSince(ctx, pgsqlgen.HasRateOnBaseSinceParams{BaseCurrencyID: baseID, Since: since})
}

func (pgsqlWriteQuerier) ListUsedGlobalCurrencyCodes(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListUsedGlobalCurrencyCodes(ctx)
}

func (pgsqlWriteQuerier) ListRatedPeriods(ctx context.Context, db backend.DBTX, p ratedPeriodsP) ([]ratedPeriodRow, error) {
	layout := "YYYY-MM"
	if p.Period == model.RatePeriodDay {
		layout = "YYYY-MM-DD"
	}
	rows, err := pgsqlgen.New(db).ListRatedPeriods(ctx, pgsqlgen.ListRatedPeriodsParams{
		Layout:         layout,
		BaseCurrencyID: p.BaseCurrencyID,
		FromDate:       p.From,
		ToDate:         p.To,
	})
	if err != nil {
		return nil, err
	}
	out := make([]ratedPeriodRow, len(rows))
	for i, r := range rows {
		out[i] = ratedPeriodRow(r)
	}
	return out, nil
}

func (pgsqlWriteQuerier) GetEarliestTransactionDate(ctx context.Context, db backend.DBTX) (time.Time, error) {
	return pgsqlgen.New(db).GetEarliestTransactionDate(ctx)
}

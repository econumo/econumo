-- Write-side queries for the currency module: the CLI admin commands
-- (app:add-currency) and the rate loader
-- (app:update-currency-rates). Kept separate from currencies.sql (the user-module
-- lookup) and currency_read.sql (the CQRS read model) so the write concern is
-- visibly distinct. The HTTP API has no currency write path; these run only from
-- the CLI.
--
-- NOTE: keep these comments ASCII-only. sqlc's sqlite engine miscomputes the
-- emitted query length when a query's leading comment contains multi-byte UTF-8
-- (it truncates the SQL by the byte-vs-rune delta), which silently corrupts the
-- generated statement.

-- name: ListCurrencyCodes :many
-- Every GLOBAL currency's id + code, used to build the rate loader's symbols
-- list and the code->id map. Custom (per-user) currencies must never reach the
-- CLI/OXR path. Mirrors CurrencyRepository::getAll() (code projection only).
SELECT id, code FROM currencies WHERE user_id IS NULL;

-- name: GetCurrencyByCode :one
-- One GLOBAL currency by ISO code (full row), for the idempotency check in
-- add-currency.
SELECT id, code, symbol, name, fraction_digits, created_at
FROM currencies
WHERE code = ? AND user_id IS NULL;

-- name: InsertCurrency :exec
-- Add a new currency. Mirrors CurrencyUpdateService::updateCurrencies (create).
INSERT INTO currencies (id, code, symbol, name, fraction_digits, created_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: UpsertCurrencyRate :exec
-- Insert or update a rate for (published_at, currency, base). published_at is
-- bound as 'Y-m-d' TEXT, never a time.Time: the column is a DATE, and a
-- time.Time would store a time part, splitting one day into distinct keys of
-- the ON CONFLICT (identifier_uniq_currencies_rates) upsert.
INSERT INTO currencies_rates (id, currency_id, base_currency_id, published_at, rate)
VALUES (sqlc.arg(id), sqlc.arg(currency_id), sqlc.arg(base_currency_id), CAST(sqlc.arg(published_at) AS TEXT), sqlc.arg(rate))
ON CONFLICT (published_at, currency_id, base_currency_id)
DO UPDATE SET rate = excluded.rate;

-- name: GetInstanceSetting :one
-- One instance-wide setting by key. sql.ErrNoRows = never written.
SELECT value FROM instance_settings WHERE key = ?;

-- name: UpsertInstanceSetting :exec
INSERT INTO instance_settings (key, value, updated_at) VALUES (?, ?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at;

-- name: GetLatestRateBase :one
-- Base currency of the newest stored rate, for the boot-time drift WARN when
-- ECONUMO_CURRENCY_BASE no longer matches what the rates were written against.
SELECT base_currency_id FROM currencies_rates ORDER BY published_at DESC LIMIT 1;

-- name: HasRateOnBaseSince :one
-- Whether a rate against the configured base is dated on or after the last
-- fetch's day: the rate updater trusts its fresh mark only then, so a base
-- change fetches at once whatever other base's rows share the date.
SELECT EXISTS (SELECT 1 FROM currencies_rates WHERE base_currency_id = sqlc.arg(base_currency_id) AND date(published_at) >= date(CAST(sqlc.arg(since) AS TEXT))) AS found;

-- name: ListUsedGlobalCurrencyCodes :many
-- Global currencies something converts from or to: an account (deleted ones
-- too, their history still counts), a budget, a budget element, a debt (paid-off
-- ones too, their payments still convert), or a user's display currency. The
-- rate-gap check looks at these only.
SELECT c.code FROM currencies c
WHERE c.user_id IS NULL AND (
    EXISTS (SELECT 1 FROM accounts a WHERE a.currency_id = c.id)
    OR EXISTS (SELECT 1 FROM budgets b WHERE b.currency_id = c.id)
    OR EXISTS (SELECT 1 FROM budgets_elements e WHERE e.currency_id = c.id)
    OR EXISTS (SELECT 1 FROM debts d WHERE d.currency_id = c.id)
    OR EXISTS (SELECT 1 FROM users_options o WHERE o.name = 'currency' AND o.value = c.id)
)
ORDER BY c.code;

-- name: ListRatedPeriods :many
-- Distinct (period, code) pairs with a rate against the base in [from, to).
-- The period is published_at formatted with the bound strftime layout
-- ('%Y-%m' per month, '%Y-%m-%d' per day). date() bounds as in
-- GetAverageCurrencyRates, so a gap here is a gap for the conversions too.
SELECT DISTINCT CAST(strftime(CAST(sqlc.arg(layout) AS TEXT), r.published_at) AS TEXT) AS period, c.code
FROM currencies_rates r
JOIN currencies c ON c.id = r.currency_id
WHERE r.base_currency_id = sqlc.arg(base_currency_id)
  AND date(r.published_at) >= date(CAST(sqlc.arg(from_date) AS TEXT))
  AND date(r.published_at) < date(CAST(sqlc.arg(to_date) AS TEXT));

-- name: GetEarliestTransactionDate :one
-- Where a rate-gap check starts by default. ORDER BY ... LIMIT 1 so the
-- result types as the column. sql.ErrNoRows = no transactions yet.
SELECT spent_at FROM transactions ORDER BY spent_at ASC LIMIT 1;

-- User currency management (per-user custom currencies). Global currencies
-- have user_id NULL; custom currencies carry their owner id.

-- name: GetCurrencyRecord :one
SELECT id, code, symbol, name, fraction_digits, user_id, rate, created_at, is_deleted
FROM currencies WHERE id = ?;

-- name: GlobalCurrencyCodeExists :one
SELECT COUNT(*) FROM currencies WHERE code = ? AND user_id IS NULL;

-- Deleted customs release their code, so they must not block a re-create.
-- name: OwnerCurrencyCodeExists :one
SELECT COUNT(*) FROM currencies WHERE code = ? AND user_id = ? AND is_deleted = 0;

-- name: InsertUserCurrency :exec
INSERT INTO currencies (id, code, symbol, name, fraction_digits, user_id, rate, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateCurrencyDetails :exec
UPDATE currencies SET name = ?, symbol = ?, fraction_digits = ?, rate = ? WHERE id = ?;

-- Fixed custom-currency rates for the convertor overlay: one rate per custom,
-- period-independent. Globals never carry a rate here.
-- name: GetFixedCurrencyRates :many
SELECT id, rate FROM currencies WHERE rate IS NOT NULL;


-- Currencies are never removed: accounts.currency_id and transactions.account_id
-- both cascade, so a DELETE would destroy account and transaction history.
-- name: SoftDeleteCurrency :exec
UPDATE currencies SET is_deleted = 1 WHERE id = ?;

-- Usage census for delete protection. Only LIVE references count: a soft-deleted
-- account is unreachable and unrestorable, so it must not pin a currency forever.
-- name: CountCurrencyUsage :one
SELECT (SELECT COUNT(*) FROM accounts WHERE accounts.currency_id = ? AND accounts.is_deleted = 0)
     + (SELECT COUNT(*) FROM budgets WHERE budgets.currency_id = ?)
     + (SELECT COUNT(*) FROM budgets_elements WHERE budgets_elements.currency_id = ?)
     + (SELECT COUNT(*) FROM debts WHERE debts.currency_id = ?)
     + (SELECT COUNT(*) FROM users_options WHERE users_options.name = 'currency' AND users_options.value = ?) AS usage_count;

-- name: InsertHiddenCurrency :exec
INSERT INTO users_hidden_currencies (user_id, currency_id, created_at)
VALUES (?, ?, ?)
ON CONFLICT (user_id, currency_id) DO NOTHING;

-- name: DeleteHiddenCurrency :exec
DELETE FROM users_hidden_currencies WHERE user_id = ? AND currency_id = ?;

-- Bulk visibility over the GLOBAL currencies (customs keep their per-row
-- preference). The two exclusion slots carry the base and profile ids.
-- name: HideGlobalCurrencies :exec
INSERT INTO users_hidden_currencies (user_id, currency_id, created_at)
SELECT ?, c.id, ?
FROM currencies c
WHERE c.user_id IS NULL AND c.id != ? AND c.id != ?
ON CONFLICT (user_id, currency_id) DO NOTHING;

-- name: ShowGlobalCurrencies :exec
DELETE FROM users_hidden_currencies
WHERE users_hidden_currencies.user_id = ?
  AND currency_id IN (SELECT c.id FROM currencies c WHERE c.user_id IS NULL);

-- User deletion: a custom currency another owner's account, budget, budget
-- element or debt uses moves to that owner instead of cascading away.
-- name: ListLiveAndDeletedCustomCurrencyIDsByOwner :many
SELECT id, code, is_deleted FROM currencies WHERE user_id = ? ORDER BY id;

-- Soft-deleted accounts count too: they would cascade away with the currency.
-- No row means nobody else uses the currency.
-- name: FirstForeignOwnerOfCurrency :one
SELECT o.owner FROM (
    SELECT a.user_id AS owner FROM accounts a WHERE a.currency_id = sqlc.arg(currency_id)
    UNION
    SELECT b.user_id AS owner FROM budgets b WHERE b.currency_id = sqlc.arg(currency_id)
    UNION
    SELECT b.user_id AS owner FROM budgets_elements e JOIN budgets b ON b.id = e.budget_id WHERE e.currency_id = sqlc.arg(currency_id)
    UNION
    SELECT b.user_id AS owner FROM debts d JOIN budgets b ON b.id = d.budget_id WHERE d.currency_id = sqlc.arg(currency_id)
) o
WHERE o.owner <> CAST(sqlc.arg(user_id) AS TEXT)
ORDER BY o.owner
LIMIT 1;

-- name: MoveCurrency :exec
UPDATE currencies SET user_id = sqlc.arg(user_id), is_deleted = sqlc.arg(is_deleted) WHERE id = sqlc.arg(id);

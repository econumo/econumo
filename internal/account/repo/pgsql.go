package repo

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
)

// pgsqlQuerier converts between the canonical (sqlite) param/row types and the
// field-identical pgsql ones (whole-struct conversion).
type pgsqlQuerier struct{}

var _ querier = pgsqlQuerier{}

func (pgsqlQuerier) GetAccount(ctx context.Context, db backend.DBTX, id string) (accountRow, error) {
	a, err := pgsqlgen.New(db).GetAccountByID(ctx, id)
	return accountRow(a), err
}

func (pgsqlQuerier) ListAvailableAccounts(ctx context.Context, db backend.DBTX, userID string) ([]accountRow, error) {
	rows, err := pgsqlgen.New(db).ListAvailableAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]accountRow, len(rows))
	for i, a := range rows {
		out[i] = accountRow(a)
	}
	return out, nil
}

func (pgsqlQuerier) ListDeletedAccounts(ctx context.Context, db backend.DBTX) ([]accountRow, error) {
	rows, err := pgsqlgen.New(db).ListDeletedAccounts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]accountRow, len(rows))
	for i, a := range rows {
		out[i] = accountRow(a)
	}
	return out, nil
}

func (pgsqlQuerier) CountAvailableAccounts(ctx context.Context, db backend.DBTX, userID string) (int64, error) {
	return pgsqlgen.New(db).CountAvailableAccounts(ctx, userID)
}

func (pgsqlQuerier) GetAccountTransactionsRevision(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return pgsqlgen.New(db).GetAccountTransactionsRevision(ctx, id)
}

func (pgsqlQuerier) UpsertAccount(ctx context.Context, db backend.DBTX, p upsertAccountP) error {
	return pgsqlgen.New(db).UpsertAccount(ctx, pgsqlgen.UpsertAccountParams(p))
}

func (pgsqlQuerier) UpdateAccountKind(ctx context.Context, db backend.DBTX, p updateKindP) error {
	return pgsqlgen.New(db).UpdateAccountKind(ctx, pgsqlgen.UpdateAccountKindParams(p))
}

func (pgsqlQuerier) GetAccountOption(ctx context.Context, db backend.DBTX, p getOptionP) (optionRow, error) {
	o, err := pgsqlgen.New(db).GetAccountOption(ctx, pgsqlgen.GetAccountOptionParams(p))
	return optionRow(o), err
}

func (pgsqlQuerier) ListAccountOptionsByUser(ctx context.Context, db backend.DBTX, userID string) ([]optionRow, error) {
	rows, err := pgsqlgen.New(db).ListAccountOptionsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]optionRow, len(rows))
	for i, o := range rows {
		out[i] = optionRow(o)
	}
	return out, nil
}

func (pgsqlQuerier) UpsertAccountOption(ctx context.Context, db backend.DBTX, p upsertOptionP) error {
	return pgsqlgen.New(db).UpsertAccountOption(ctx, pgsqlgen.UpsertAccountOptionParams(p))
}

func (pgsqlQuerier) InsertCorrectionTransaction(ctx context.Context, db backend.DBTX, p insertCorrectionP) error {
	return pgsqlgen.New(db).InsertCorrectionTransaction(ctx, pgsqlgen.InsertCorrectionTransactionParams(p))
}

// pgsqlBalance builds the DEDUPED pgsql balance params (sqlc.arg names collapse
// repeated references to a single field each).
type pgsqlBalance struct{}

var _ balanceQuerier = pgsqlBalance{}

func (pgsqlBalance) GetAccountBalance(ctx context.Context, db backend.DBTX, accountID string, before time.Time) (string, error) {
	return pgsqlgen.New(db).GetAccountBalance(ctx, pgsqlgen.GetAccountBalanceParams{
		AccountID: accountID,
		Before:    before,
	})
}

func (pgsqlBalance) GetAccountTransactionsCount(ctx context.Context, db backend.DBTX, accountID string) (int64, error) {
	return pgsqlgen.New(db).GetAccountTransactionsCount(ctx, accountID)
}

func (pgsqlBalance) ListAccountTransactionsCountsForUser(ctx context.Context, db backend.DBTX, userID string) (map[string]int64, error) {
	rows, err := pgsqlgen.New(db).ListAccountTransactionsCountsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.AccountID] = r.TransactionsCount
	}
	return out, nil
}

func (pgsqlBalance) ListAccountBalancesForUser(ctx context.Context, db backend.DBTX, userID string, before time.Time) ([]balanceResult, error) {
	// own + shared: sqlc.arg(user_id) is reused for both OR sides, so the param
	// stays single. PostgreSQL's SUM(NUMERIC) is exact; the CAST AS TEXT balance
	// is the exact decimal string (no float reformatting needed).
	rows, err := pgsqlgen.New(db).ListAccountBalancesForUser(ctx, pgsqlgen.ListAccountBalancesForUserParams{
		Before: before,
		UserID: userID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]balanceResult, len(rows))
	for i, b := range rows {
		out[i] = balanceResult{AccountID: b.AccountID, Balance: b.Balance}
	}
	return out, nil
}

func (pgsqlQuerier) ListWatchedAccounts(ctx context.Context, db backend.DBTX, userID string) ([]accountRow, error) {
	rows, err := pgsqlgen.New(db).ListWatchedAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]accountRow, len(rows))
	for i, a := range rows {
		out[i] = accountRow(a)
	}
	return out, nil
}

func (pgsqlQuerier) ListAccountIDsByOwner(ctx context.Context, db backend.DBTX, userID string) ([]string, error) {
	return pgsqlgen.New(db).ListAccountIDsByOwner(ctx, userID)
}

func (pgsqlQuerier) LockAccountsByOwner(ctx context.Context, db backend.DBTX, userID string) error {
	_, err := pgsqlgen.New(db).LockAccountsByOwner(ctx, userID)
	return err
}

func (pgsqlQuerier) ReplaceAccountIcon(ctx context.Context, db backend.DBTX, p replaceIconP) (int64, error) {
	return pgsqlgen.New(db).ReplaceAccountIcon(ctx, pgsqlgen.ReplaceAccountIconParams(p))
}

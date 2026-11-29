package repo

import (
	"context"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
)

type sqliteQuerier struct{}

var _ querier = sqliteQuerier{}

func (sqliteQuerier) GetRecurringTransactionByID(ctx context.Context, db backend.DBTX, id string) (rtRow, error) {
	return sqlitegen.New(db).GetRecurringTransactionByID(ctx, id)
}

// SQLite has no row-level lock modes; its single writer already serializes
// concurrent template writes.
func (sqliteQuerier) LockRecurringTransactionRow(context.Context, backend.DBTX, string) error {
	return nil
}

func (sqliteQuerier) LockRecurringTransactionRowForDelete(context.Context, backend.DBTX, string) error {
	return nil
}

func (sqliteQuerier) UpsertRecurringTransaction(ctx context.Context, db backend.DBTX, arg upsertParams) error {
	return sqlitegen.New(db).UpsertRecurringTransaction(ctx, arg)
}

func (sqliteQuerier) DeleteRecurringTransaction(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).DeleteRecurringTransaction(ctx, id)
}

func (sqliteQuerier) DeleteRecurringLabels(ctx context.Context, db backend.DBTX, recurringTransactionID string) error {
	return sqlitegen.New(db).DeleteRecurringLabels(ctx, recurringTransactionID)
}

func (sqliteQuerier) InsertRecurringLabel(ctx context.Context, db backend.DBTX, p insertLabelParams) error {
	return sqlitegen.New(db).InsertRecurringLabel(ctx, p)
}

package repo

import (
	"context"
	"database/sql"
	"errors"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
)

type pgsqlQuerier struct{}

var _ querier = pgsqlQuerier{}

func (pgsqlQuerier) GetRecurringTransactionByID(ctx context.Context, db backend.DBTX, id string) (rtRow, error) {
	row, err := pgsqlgen.New(db).GetRecurringTransactionByID(ctx, id)
	if err != nil {
		return rtRow{}, err
	}
	return rtRow(row), nil
}

func (pgsqlQuerier) LockRecurringTransactionRow(ctx context.Context, db backend.DBTX, id string) error {
	_, err := pgsqlgen.New(db).LockRecurringTransactionRow(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (pgsqlQuerier) LockRecurringTransactionRowForDelete(ctx context.Context, db backend.DBTX, id string) error {
	_, err := pgsqlgen.New(db).LockRecurringTransactionRowForDelete(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (pgsqlQuerier) UpsertRecurringTransaction(ctx context.Context, db backend.DBTX, arg upsertParams) error {
	return pgsqlgen.New(db).UpsertRecurringTransaction(ctx, pgsqlgen.UpsertRecurringTransactionParams(arg))
}

func (pgsqlQuerier) DeleteRecurringTransaction(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).DeleteRecurringTransaction(ctx, id)
}

func (pgsqlQuerier) DeleteRecurringLabels(ctx context.Context, db backend.DBTX, recurringTransactionID string) error {
	return pgsqlgen.New(db).DeleteRecurringLabels(ctx, recurringTransactionID)
}

func (pgsqlQuerier) InsertRecurringLabel(ctx context.Context, db backend.DBTX, p insertLabelParams) error {
	return pgsqlgen.New(db).InsertRecurringLabel(ctx, pgsqlgen.InsertRecurringLabelParams(p))
}

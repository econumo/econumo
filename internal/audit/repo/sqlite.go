package repo

import (
	"context"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
)

type sqliteQuerier struct{}

var _ querier = sqliteQuerier{}

func (sqliteQuerier) InsertAuditEvent(ctx context.Context, db backend.DBTX, p insertParams) error {
	return sqlitegen.New(db).InsertAuditEvent(ctx, p)
}

func (sqliteQuerier) UpsertFoldedAuditEvent(ctx context.Context, db backend.DBTX, p upsertParams) error {
	return sqlitegen.New(db).UpsertFoldedAuditEvent(ctx, p)
}

func (sqliteQuerier) PurgeAuditEvents(ctx context.Context, db backend.DBTX, p purgeParams) (int64, error) {
	return sqlitegen.New(db).PurgeAuditEvents(ctx, p)
}

func (sqliteQuerier) GetAuditEventWatermark(ctx context.Context, db backend.DBTX, userID string) (string, error) {
	return sqlitegen.New(db).GetAuditEventWatermark(ctx, userID)
}

func (sqliteQuerier) ListAuditEventClients(ctx context.Context, db backend.DBTX, userID string) ([]clientRow, error) {
	return sqlitegen.New(db).ListAuditEventClients(ctx, userID)
}

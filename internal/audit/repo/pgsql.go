package repo

import (
	"context"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
)

type pgsqlQuerier struct{}

var _ querier = pgsqlQuerier{}

func (pgsqlQuerier) InsertAuditEvent(ctx context.Context, db backend.DBTX, p insertParams) error {
	return pgsqlgen.New(db).InsertAuditEvent(ctx, pgsqlgen.InsertAuditEventParams{
		ID: p.ID, UserID: p.UserID, ClientID: p.ClientID, GrantID: p.GrantID, AppName: p.AppName, Source: p.Source,
		Subject: p.Subject, Verb: p.Verb, Kind: p.Kind, Outcome: p.Outcome, Count: int32(p.Count),
		ResourceType: p.ResourceType, ResourceID: p.ResourceID, FoldKey: p.FoldKey, OccurredAt: p.OccurredAt,
	})
}

func (pgsqlQuerier) UpsertFoldedAuditEvent(ctx context.Context, db backend.DBTX, p upsertParams) error {
	return pgsqlgen.New(db).UpsertFoldedAuditEvent(ctx, pgsqlgen.UpsertFoldedAuditEventParams{
		ID: p.ID, UserID: p.UserID, ClientID: p.ClientID, GrantID: p.GrantID, AppName: p.AppName, Source: p.Source,
		Subject: p.Subject, Verb: p.Verb, Kind: p.Kind, Outcome: p.Outcome, Count: int32(p.Count),
		ResourceType: p.ResourceType, ResourceID: p.ResourceID, FoldKey: p.FoldKey, OccurredAt: p.OccurredAt,
	})
}

func (pgsqlQuerier) PurgeAuditEvents(ctx context.Context, db backend.DBTX, p purgeParams) (int64, error) {
	return pgsqlgen.New(db).PurgeAuditEvents(ctx, pgsqlgen.PurgeAuditEventsParams{Before: p.Before, MaxRows: int32(p.MaxRows)})
}

func (pgsqlQuerier) GetAuditEventWatermark(ctx context.Context, db backend.DBTX, userID string) (string, error) {
	return pgsqlgen.New(db).GetAuditEventWatermark(ctx, userID)
}

func (pgsqlQuerier) ListAuditEventClients(ctx context.Context, db backend.DBTX, userID string) ([]clientRow, error) {
	rows, err := pgsqlgen.New(db).ListAuditEventClients(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]clientRow, len(rows))
	for i, r := range rows {
		out[i] = clientRow(r)
	}
	return out, nil
}

package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
)

type (
	insertParams = sqlitegen.InsertAuditEventParams
	upsertParams = sqlitegen.UpsertFoldedAuditEventParams
	purgeParams  = sqlitegen.PurgeAuditEventsParams
	clientRow    = sqlitegen.ListAuditEventClientsRow
)

type querier interface {
	InsertAuditEvent(ctx context.Context, db backend.DBTX, p insertParams) error
	UpsertFoldedAuditEvent(ctx context.Context, db backend.DBTX, p upsertParams) error
	PurgeAuditEvents(ctx context.Context, db backend.DBTX, p purgeParams) (int64, error)
	GetAuditEventWatermark(ctx context.Context, db backend.DBTX, userID string) (string, error)
	ListAuditEventClients(ctx context.Context, db backend.DBTX, userID string) ([]clientRow, error)
}

type Repo struct {
	tx *backend.TxManager
	q  querier
	pg bool
}

func NewRepo(driver string, tx *backend.TxManager) *Repo {
	switch driver {
	case "sqlite":
		return &Repo{tx: tx, q: sqliteQuerier{}}
	case "postgresql":
		return &Repo{tx: tx, q: pgsqlQuerier{}, pg: true}
	default:
		panic("auditrepo: unknown database driver " + driver)
	}
}

func (r *Repo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *Repo) WriteEvents(ctx context.Context, rows []model.AuditEventRow) error {
	if len(rows) == 0 {
		return nil
	}
	return r.tx.WithTx(ctx, func(ctx context.Context) error {
		for _, row := range rows {
			if err := r.write(ctx, row); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *Repo) WriteEvent(ctx context.Context, row model.AuditEventRow) error {
	return r.write(ctx, row)
}

func (r *Repo) write(ctx context.Context, row model.AuditEventRow) error {
	p := insertParams{
		ID: row.ID.String(), UserID: row.UserID.String(), ClientID: row.ClientID.String(), GrantID: row.GrantID.String(),
		AppName: row.AppName, Source: string(row.Source), Subject: string(row.Subject), Verb: string(row.Verb), Kind: string(row.Kind),
		Outcome: string(row.Outcome), Count: int64(row.Count), ResourceType: nullIfEmpty(string(row.ResourceType)),
		ResourceID: nullIfEmpty(row.ResourceID), FoldKey: nullIfEmpty(row.FoldKey),
		OccurredAt: row.OccurredAt.UTC().Truncate(time.Second),
	}
	if row.FoldKey != "" {
		return r.q.UpsertFoldedAuditEvent(ctx, r.db(ctx), upsertParams(p))
	}
	return r.q.InsertAuditEvent(ctx, r.db(ctx), p)
}

func (r *Repo) PurgeEvents(ctx context.Context, before time.Time, limit int) (int64, error) {
	return r.q.PurgeAuditEvents(ctx, r.db(ctx), purgeParams{Before: before.UTC().Truncate(time.Second), MaxRows: int64(limit)})
}

func (r *Repo) Watermark(ctx context.Context, userID vo.Id) (vo.Id, bool, error) {
	id, err := r.q.GetAuditEventWatermark(ctx, r.db(ctx), userID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return vo.Id{}, false, nil
	}
	if err != nil {
		return vo.Id{}, false, err
	}
	parsed, err := vo.ParseId(id)
	if err != nil {
		return vo.Id{}, false, err
	}
	return parsed, true, nil
}

func (r *Repo) Clients(ctx context.Context, userID vo.Id) ([]model.AuditEventApp, error) {
	rows, err := r.q.ListAuditEventClients(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.AuditEventApp, 0, len(rows))
	for _, row := range rows {
		id, err := vo.ParseId(row.ClientID)
		if err != nil {
			return nil, err
		}
		out = append(out, model.AuditEventApp{ID: id, Name: row.AppName, Source: activity.Source(row.Source)})
	}
	return out, nil
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

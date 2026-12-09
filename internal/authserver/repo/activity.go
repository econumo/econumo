package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type ActivityRepo struct {
	tx *backend.TxManager
	q  querier
	pg bool
}

func NewActivityRepo(driver string, tx *backend.TxManager) *ActivityRepo {
	switch driver {
	case "sqlite":
		return &ActivityRepo{tx: tx, q: sqliteQuerier{}}
	case "postgresql":
		return &ActivityRepo{tx: tx, q: pgsqlQuerier{}, pg: true}
	default:
		panic("authserverrepo: unknown database driver " + driver)
	}
}

func (r *ActivityRepo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *ActivityRepo) WriteActivity(ctx context.Context, rows []model.AppActivityRow) error {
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

func (r *ActivityRepo) WriteActivityRow(ctx context.Context, row model.AppActivityRow) error {
	return r.write(ctx, row)
}

func (r *ActivityRepo) write(ctx context.Context, row model.AppActivityRow) error {
	p := insertActivityParams{
		ID: row.ID.String(), UserID: row.UserID.String(), ClientID: row.ClientID.String(), GrantID: row.GrantID.String(),
		AppName: row.AppName, Subject: string(row.Subject), Verb: string(row.Verb), Kind: string(row.Kind),
		Outcome: string(row.Outcome), Count: int64(row.Count), ResourceType: nullIfEmpty(string(row.ResourceType)),
		ResourceID: nullIfEmpty(row.ResourceID), FoldKey: nullIfEmpty(row.FoldKey),
		OccurredAt: row.OccurredAt.UTC().Truncate(time.Second),
	}
	if row.FoldKey != "" {
		return r.q.UpsertFoldedAppActivity(ctx, r.db(ctx), upsertActivityParams(p))
	}
	return r.q.InsertAppActivity(ctx, r.db(ctx), p)
}

func (r *ActivityRepo) PurgeActivity(ctx context.Context, before time.Time, limit int) (int64, error) {
	return r.q.PurgeAppActivity(ctx, r.db(ctx), purgeActivityParams{Before: before.UTC().Truncate(time.Second), MaxRows: int64(limit)})
}

func (r *ActivityRepo) ActivityWatermark(ctx context.Context, userID vo.Id) (vo.Id, bool, error) {
	id, err := r.q.GetAppActivityWatermark(ctx, r.db(ctx), userID.String())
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

func (r *ActivityRepo) ActivityClients(ctx context.Context, userID vo.Id) ([]model.AppActivityApp, error) {
	rows, err := r.q.ListAppActivityClients(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.AppActivityApp, 0, len(rows))
	for _, row := range rows {
		id, err := vo.ParseId(row.ClientID)
		if err != nil {
			return nil, err
		}
		out = append(out, model.AppActivityApp{ID: id, Name: row.AppName})
	}
	return out, nil
}

func (r *ActivityRepo) DeleteActivityForClient(ctx context.Context, clientID vo.Id) error {
	return r.q.DeleteAppActivityForClient(ctx, r.db(ctx), clientID.String())
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

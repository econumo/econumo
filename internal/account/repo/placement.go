package repo

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

type (
	placementRow     = sqlitegen.AppPlacement
	upsertPlacementP = sqlitegen.UpsertAppPlacementParams
	placementKeyP    = sqlitegen.UpdateAppPlacementKeyParams
	movePlacementsP  = sqlitegen.MoveAppPlacementsParams
	clearOtherAppsP  = sqlitegen.ClearOtherAppsFoldersParams
	markAppsP        = sqlitegen.MarkAppsFolderParams
)

type placementQuerier interface {
	ListPlacements(ctx context.Context, db backend.DBTX, userID string) ([]placementRow, error)
	UpsertPlacement(ctx context.Context, db backend.DBTX, p upsertPlacementP) error
	UpdatePlacementKey(ctx context.Context, db backend.DBTX, p placementKeyP) error
	MovePlacements(ctx context.Context, db backend.DBTX, p movePlacementsP) error
	ClearOtherAppsFolders(ctx context.Context, db backend.DBTX, p clearOtherAppsP) error
	MarkAppsFolder(ctx context.Context, db backend.DBTX, p markAppsP) (int64, error)
}

func (r *FolderRepo) PlacementsByUser(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error) {
	rows, err := r.q.ListPlacements(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.AppPlacement, 0, len(rows))
	for _, row := range rows {
		p, herr := hydratePlacement(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, p)
	}
	return out, nil
}

func (r *FolderRepo) SavePlacement(ctx context.Context, userID vo.Id, p model.AppPlacement, now time.Time) error {
	var folderID *string
	if p.FolderID != nil {
		s := p.FolderID.String()
		folderID = &s
	}
	return r.q.UpsertPlacement(ctx, r.db(ctx), upsertPlacementP{
		UserID:    userID.String(),
		AppID:     p.AppID.String(),
		FolderID:  folderID,
		SortKey:   string(p.SortKey),
		CreatedAt: now,
		UpdatedAt: now,
	})
}

func (r *FolderRepo) SavePlacementKey(ctx context.Context, userID, appID vo.Id, key sortkey.Key, now time.Time) error {
	return r.q.UpdatePlacementKey(ctx, r.db(ctx), placementKeyP{
		SortKey: string(key), UpdatedAt: now, UserID: userID.String(), AppID: appID.String(),
	})
}

func (r *FolderRepo) MovePlacements(ctx context.Context, fromFolderID, toFolderID vo.Id, now time.Time) error {
	from, to := fromFolderID.String(), toFolderID.String()
	return r.q.MovePlacements(ctx, r.db(ctx), movePlacementsP{ToFolderID: &to, UpdatedAt: now, FromFolderID: &from})
}

func (r *FolderRepo) SetAppsFolder(ctx context.Context, userID, folderID vo.Id) error {
	db := r.db(ctx)
	if err := r.q.ClearOtherAppsFolders(ctx, db, clearOtherAppsP{UserID: userID.String(), ID: folderID.String()}); err != nil {
		return err
	}
	marked, err := r.q.MarkAppsFolder(ctx, db, markAppsP{UserID: userID.String(), ID: folderID.String()})
	if err != nil {
		return err
	}
	if marked == 0 {
		return errs.NewNotFound("Folder not found")
	}
	return nil
}

func hydratePlacement(row placementRow) (model.AppPlacement, error) {
	appID, err := vo.ParseId(row.AppID)
	if err != nil {
		return model.AppPlacement{}, err
	}
	p := model.AppPlacement{AppID: appID, SortKey: sortkey.Key(row.SortKey)}
	if row.FolderID != nil {
		folderID, err := vo.ParseId(*row.FolderID)
		if err != nil {
			return model.AppPlacement{}, err
		}
		p.FolderID = &folderID
	}
	return p, nil
}

func (sqliteFolderQuerier) ListPlacements(ctx context.Context, db backend.DBTX, userID string) ([]placementRow, error) {
	return sqlitegen.New(db).ListAppPlacementsByUser(ctx, userID)
}
func (sqliteFolderQuerier) UpsertPlacement(ctx context.Context, db backend.DBTX, p upsertPlacementP) error {
	return sqlitegen.New(db).UpsertAppPlacement(ctx, p)
}
func (sqliteFolderQuerier) UpdatePlacementKey(ctx context.Context, db backend.DBTX, p placementKeyP) error {
	return sqlitegen.New(db).UpdateAppPlacementKey(ctx, p)
}
func (sqliteFolderQuerier) MovePlacements(ctx context.Context, db backend.DBTX, p movePlacementsP) error {
	return sqlitegen.New(db).MoveAppPlacements(ctx, p)
}
func (sqliteFolderQuerier) ClearOtherAppsFolders(ctx context.Context, db backend.DBTX, p clearOtherAppsP) error {
	return sqlitegen.New(db).ClearOtherAppsFolders(ctx, p)
}
func (sqliteFolderQuerier) MarkAppsFolder(ctx context.Context, db backend.DBTX, p markAppsP) (int64, error) {
	return sqlitegen.New(db).MarkAppsFolder(ctx, p)
}

func (pgsqlFolderQuerier) ListPlacements(ctx context.Context, db backend.DBTX, userID string) ([]placementRow, error) {
	rows, err := pgsqlgen.New(db).ListAppPlacementsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]placementRow, len(rows))
	for i, p := range rows {
		out[i] = placementRow(p)
	}
	return out, nil
}
func (pgsqlFolderQuerier) UpsertPlacement(ctx context.Context, db backend.DBTX, p upsertPlacementP) error {
	return pgsqlgen.New(db).UpsertAppPlacement(ctx, pgsqlgen.UpsertAppPlacementParams(p))
}
func (pgsqlFolderQuerier) UpdatePlacementKey(ctx context.Context, db backend.DBTX, p placementKeyP) error {
	return pgsqlgen.New(db).UpdateAppPlacementKey(ctx, pgsqlgen.UpdateAppPlacementKeyParams(p))
}
func (pgsqlFolderQuerier) MovePlacements(ctx context.Context, db backend.DBTX, p movePlacementsP) error {
	return pgsqlgen.New(db).MoveAppPlacements(ctx, pgsqlgen.MoveAppPlacementsParams(p))
}
func (pgsqlFolderQuerier) ClearOtherAppsFolders(ctx context.Context, db backend.DBTX, p clearOtherAppsP) error {
	return pgsqlgen.New(db).ClearOtherAppsFolders(ctx, pgsqlgen.ClearOtherAppsFoldersParams(p))
}
func (pgsqlFolderQuerier) MarkAppsFolder(ctx context.Context, db backend.DBTX, p markAppsP) (int64, error) {
	return pgsqlgen.New(db).MarkAppsFolder(ctx, pgsqlgen.MarkAppsFolderParams(p))
}

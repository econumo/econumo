package audit

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type Repository interface {
	// WriteEvents writes the rows in one transaction; a row with a FoldKey
	// adds its count to the row already holding that key. Rows of a user
	// deleted before the statement are skipped.
	WriteEvents(ctx context.Context, rows []model.AuditEventRow) error
	WriteEvent(ctx context.Context, row model.AuditEventRow) error
	PurgeEvents(ctx context.Context, before time.Time, limit int) (int64, error)
	// Watermark is the user's newest row id; false when the user has none.
	Watermark(ctx context.Context, userID vo.Id) (vo.Id, bool, error)
	// Clients lists the clients in the user's history, unsorted, each with
	// the app name of its newest row.
	Clients(ctx context.Context, userID vo.Id) ([]model.AuditEventApp, error)
	ListEvents(ctx context.Context, q model.AuditEventQuery) ([]model.AuditEventEntry, error)
}

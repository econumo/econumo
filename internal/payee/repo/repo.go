// Package repo implements payee.Repository.
//
// Idempotency for create-payee is NOT here — it is the shared
// internal/infra/operation.Guard, wired alongside this repo.
package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/infra/txrevision"
	"github.com/econumo/econumo/internal/model"
	dompayee "github.com/econumo/econumo/internal/payee"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

type (
	payeeRow          = sqlitegen.Payee
	upsertParams      = sqlitegen.UpsertPayeeParams
	reassignTxParams  = sqlitegen.ReassignPayeeTransactionsParams
	reassignRecParams = sqlitegen.ReassignPayeeRecurringParams
)

type querier interface {
	GetPayeeByID(ctx context.Context, db backend.DBTX, id string) (payeeRow, error)
	ListPayeesByOwner(ctx context.Context, db backend.DBTX, userID string) ([]payeeRow, error)
	ListPayeesByIDs(ctx context.Context, db backend.DBTX, ids string) ([]payeeRow, error)
	UpsertPayee(ctx context.Context, db backend.DBTX, p upsertParams) error
	DeletePayee(ctx context.Context, db backend.DBTX, id string) error
	ReassignPayeeTransactions(ctx context.Context, db backend.DBTX, p reassignTxParams) error
	ReassignPayeeRecurring(ctx context.Context, db backend.DBTX, p reassignRecParams) error
	LockPayeeOwner(ctx context.Context, db backend.DBTX, userID string) error
}

type Repo struct {
	tx  *backend.TxManager
	q   querier
	rev *txrevision.Bumper
}

var _ dompayee.Repository = (*Repo)(nil)

func NewRepo(driver string, tx *backend.TxManager) *Repo {
	switch driver {
	case "sqlite":
		return NewSQLiteRepo(tx)
	case "postgresql":
		return NewPgsqlRepo(tx)
	default:
		panic("payeerepo: unknown database driver " + driver)
	}
}

func NewSQLiteRepo(tx *backend.TxManager) *Repo {
	return &Repo{tx: tx, q: sqliteQuerier{}, rev: txrevision.New("sqlite", tx)}
}

func NewPgsqlRepo(tx *backend.TxManager) *Repo {
	return &Repo{tx: tx, q: pgsqlQuerier{}, rev: txrevision.New("postgresql", tx)}
}

func (r *Repo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *Repo) NextIdentity() vo.Id { return vo.NewId() }

func (r *Repo) LockOwner(ctx context.Context, userID vo.Id) error {
	return r.q.LockPayeeOwner(ctx, r.db(ctx), userID.String())
}

func (r *Repo) GetByID(ctx context.Context, id vo.Id) (*model.Payee, error) {
	row, err := r.q.GetPayeeByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Payee not found")
		}
		return nil, err
	}
	return hydrate(row)
}

// ListByIDs loads the given payee rows whoever owns them, in one query;
// an unknown id is absent from the result.
func (r *Repo) ListByIDs(ctx context.Context, ids []vo.Id) ([]*model.Payee, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	strs := make([]string, len(ids))
	for i, id := range ids {
		strs[i] = id.String()
	}
	raw, err := json.Marshal(strs)
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListPayeesByIDs(ctx, r.db(ctx), string(raw))
	if err != nil {
		return nil, err
	}
	out := make([]*model.Payee, 0, len(rows))
	for _, row := range rows {
		p, herr := hydrate(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, p)
	}
	return out, nil
}

func (r *Repo) ListByOwner(ctx context.Context, userID vo.Id) ([]*model.Payee, error) {
	rows, err := r.q.ListPayeesByOwner(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*model.Payee, 0, len(rows))
	for _, row := range rows {
		p, herr := hydrate(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, p)
	}
	return out, nil
}

// Save: the caller runs this inside TxManager.WithTx.
func (r *Repo) Save(ctx context.Context, p *model.Payee) error {
	return r.q.UpsertPayee(ctx, r.db(ctx), upsertParams{
		ID:         p.ID.String(),
		UserID:     p.UserID.String(),
		Name:       p.Name,
		SortKey:    string(p.SortKey),
		IsArchived: p.IsArchived,
		CreatedAt:  p.CreatedAt,
		UpdatedAt:  p.UpdatedAt,
	})
}

func (r *Repo) Delete(ctx context.Context, id vo.Id) error {
	if err := r.rev.BumpWhere(ctx, "payee_id = ?", id.String()); err != nil {
		return err
	}
	return r.q.DeletePayee(ctx, r.db(ctx), id.String())
}

// ReassignTransactions points every transaction on oldID at newID.
func (r *Repo) ReassignTransactions(ctx context.Context, oldID, newID vo.Id) error {
	newStr, oldStr := newID.String(), oldID.String()
	if err := r.rev.BumpWhere(ctx, "payee_id = ?", oldStr); err != nil {
		return err
	}
	return r.q.ReassignPayeeTransactions(ctx, r.db(ctx), reassignTxParams{PayeeID: &newStr, PayeeID_2: &oldStr})
}

// ReassignRecurring points every recurring template on oldID at newID.
func (r *Repo) ReassignRecurring(ctx context.Context, oldID, newID vo.Id) error {
	newStr, oldStr := newID.String(), oldID.String()
	return r.q.ReassignPayeeRecurring(ctx, r.db(ctx), reassignRecParams{PayeeID: &newStr, PayeeID_2: &oldStr})
}

func hydrate(row payeeRow) (*model.Payee, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	return &model.Payee{ID: id, UserID: userID, Name: row.Name, SortKey: sortkey.Key(row.SortKey),
		IsArchived: row.IsArchived, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}, nil
}

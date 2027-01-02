package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (r *Repo) NextPendingFetchSeq(ctx context.Context, sourceID vo.Id) (int64, error) {
	seq, err := r.q.NextImportSourcePendingFetchSeq(ctx, r.db(ctx), sourceID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errs.NewNotFound("Import source not found")
	}
	return seq, err
}

func (r *Repo) LockSourceForPending(ctx context.Context, sourceID vo.Id) (*string, int64, error) {
	row, err := r.q.LockImportSourceForPending(ctx, r.db(ctx), sourceID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, errs.NewNotFound("Import source not found")
		}
		return nil, 0, err
	}
	return row.CredentialCiphertext, row.PendingFetchSeq, nil
}

func (r *Repo) KeyShareUser(ctx context.Context, userID vo.Id) error {
	_, err := r.q.KeyShareImportUser(ctx, r.db(ctx), userID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return errs.NewNotFound("User not found")
	}
	return err
}

func (r *Repo) KeyShareAccount(ctx context.Context, accountID vo.Id) error {
	_, err := r.q.KeyShareImportAccount(ctx, r.db(ctx), accountID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return errs.NewNotFound("Account not found")
	}
	return err
}

func (r *Repo) LockAccountLink(ctx context.Context, linkID vo.Id) (*model.ImportAccountLink, error) {
	row, err := r.q.LockImportAccountLink(ctx, r.db(ctx), linkID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Import account link not found")
		}
		return nil, err
	}
	return accountLinkFromRow(row)
}

func (r *Repo) SetAccountLinkPendingAppliedSeq(ctx context.Context, linkID vo.Id, seq int64) error {
	return r.q.SetImportAccountLinkPendingAppliedSeq(ctx, r.db(ctx), linkAppliedSeqParams{PendingAppliedSeq: seq, ID: linkID.String()})
}

func (r *Repo) SetAccountLinkPendingCheckedAt(ctx context.Context, linkID vo.Id, at time.Time) error {
	return r.q.SetImportAccountLinkPendingCheckedAt(ctx, r.db(ctx), linkCheckedAtParams{PendingCheckedAt: &at, ID: linkID.String()})
}

func (r *Repo) UpsertPendingTransaction(ctx context.Context, p *model.ImportPendingTransaction) error {
	return r.q.UpsertImportPendingTransaction(ctx, r.db(ctx), upsertPendingParams{
		ID: p.ID.String(), AccountLinkID: p.AccountLinkID.String(), ExternalID: p.ExternalID,
		Amount: p.Amount, Currency: p.Currency, Payee: p.Payee, Description: p.Description,
		TransactedAt: p.TransactedAt, FirstSeenAt: p.FirstSeenAt, LastSeenAt: p.LastSeenAt,
	})
}

func (r *Repo) ListPendingByAccountLink(ctx context.Context, linkID vo.Id) ([]model.ImportPendingTransaction, error) {
	rows, err := r.q.ListImportPendingTransactionsByAccountLink(ctx, r.db(ctx), linkID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportPendingTransaction, 0, len(rows))
	for _, row := range rows {
		p, err := pendingFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (r *Repo) DeletePendingTransaction(ctx context.Context, id vo.Id) error {
	return r.q.DeleteImportPendingTransaction(ctx, r.db(ctx), id.String())
}

func (r *Repo) ClearPendingByAccountLink(ctx context.Context, linkID vo.Id) error {
	if err := r.q.DeleteImportPendingTransactionsByAccountLink(ctx, r.db(ctx), linkID.String()); err != nil {
		return err
	}
	return r.q.ClearImportAccountLinkPendingCheckedAt(ctx, r.db(ctx), linkID.String())
}

func (r *Repo) ClearPendingBySource(ctx context.Context, sourceID vo.Id) error {
	if err := r.q.DeleteImportPendingTransactionsBySource(ctx, r.db(ctx), sourceID.String()); err != nil {
		return err
	}
	return r.q.ClearImportAccountLinksPendingCheckedAtBySource(ctx, r.db(ctx), sourceID.String())
}

func (r *Repo) ListPendingByAccount(ctx context.Context, accountID vo.Id) ([]model.ImportPendingView, error) {
	id := accountID.String()
	rows, err := r.q.ListImportPendingTransactionsByAccount(ctx, r.db(ctx), &id)
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportPendingView, 0, len(rows))
	for _, row := range rows {
		v, err := pendingViewFromRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func pendingFromRow(row pendingRow) (model.ImportPendingTransaction, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return model.ImportPendingTransaction{}, err
	}
	linkID, err := vo.ParseId(row.AccountLinkID)
	if err != nil {
		return model.ImportPendingTransaction{}, err
	}
	return model.ImportPendingTransaction{
		ID: id, AccountLinkID: linkID, ExternalID: row.ExternalID,
		Amount: row.Amount, Currency: row.Currency, Payee: row.Payee, Description: row.Description,
		TransactedAt: row.TransactedAt, FirstSeenAt: row.FirstSeenAt, LastSeenAt: row.LastSeenAt,
	}, nil
}

func pendingViewFromRow(row pendingViewRow) (model.ImportPendingView, error) {
	p, err := pendingFromRow(pendingRow{
		ID: row.ID, AccountLinkID: row.AccountLinkID, ExternalID: row.ExternalID,
		Amount: row.Amount, Currency: row.Currency, Payee: row.Payee, Description: row.Description,
		TransactedAt: row.TransactedAt, FirstSeenAt: row.FirstSeenAt, LastSeenAt: row.LastSeenAt,
	})
	if err != nil {
		return model.ImportPendingView{}, err
	}
	v := model.ImportPendingView{ImportPendingTransaction: p, Mode: row.Mode, PendingCheckedAt: row.PendingCheckedAt, Provider: row.Provider, SourcePending: row.SourcePendingEnabled, SourceName: row.SourceName}
	// Never NULL: the query filters on account_id.
	if row.AccountID != nil {
		if v.AccountID, err = vo.ParseId(*row.AccountID); err != nil {
			return model.ImportPendingView{}, err
		}
	}
	if v.SourceID, err = vo.ParseId(row.SourceID); err != nil {
		return model.ImportPendingView{}, err
	}
	if v.SourceUserID, err = vo.ParseId(row.SourceUserID); err != nil {
		return model.ImportPendingView{}, err
	}
	return v, nil
}

package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (r *Repo) ListEBridges(ctx context.Context) ([]model.EBridge, error) {
	rows, err := r.q.ListImportBridges(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]model.EBridge, len(rows))
	for i, row := range rows {
		out[i] = ebridgeFromRow(row)
	}
	return out, nil
}

func ebridgeFromRow(row ebridgeRow) model.EBridge {
	return model.EBridge{ID: row.ID, Name: row.Name, Address: row.Address, Secret: row.Secret, AnswerKeySeen: row.AnswerKeySeen, UpdatedAt: row.UpdatedAt}
}

// GetEBridge also returns a removed bridge, whose connections are still to be
// ended; nil for one that was never added.
func (r *Repo) GetEBridge(ctx context.Context, id string) (*model.EBridge, error) {
	row, err := r.q.GetImportBridge(ctx, r.db(ctx), id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b := ebridgeFromRow(row)
	return &b, nil
}

// UpsertEBridge replaces everything but the id, so connections made before a
// new address or a removal keep working.
func (r *Repo) UpsertEBridge(ctx context.Context, b model.EBridge, now time.Time) error {
	return r.q.UpsertImportBridge(ctx, r.db(ctx), upsertEBridgeParams{
		ID: b.ID, Name: b.Name, Address: b.Address, Secret: b.Secret, AnswerKeySeen: b.AnswerKeySeen, CreatedAt: now, UpdatedAt: now,
	})
}

func (r *Repo) RemoveEBridge(ctx context.Context, id string, now time.Time) (bool, error) {
	n, err := r.q.RemoveImportBridge(ctx, r.db(ctx), removeEBridgeParams{RemovedAt: &now, UpdatedAt: now, ID: id})
	return n > 0, err
}

func (r *Repo) MarkEBridgeAnswerKeySeen(ctx context.Context, id string) error {
	return r.q.MarkImportBridgeAnswerKeySeen(ctx, r.db(ctx), id)
}

func (r *Repo) ListEBridgeConnections(ctx context.Context) ([]BridgeConnections, error) {
	rows, err := r.q.ListImportEBridgeConnections(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]BridgeConnections, len(rows))
	for i, row := range rows {
		out[i] = BridgeConnections{Provider: row.Provider, Count: int(row.Connections)}
	}
	return out, nil
}

func (r *Repo) SetSourceLogin(ctx context.Context, id vo.Id, number int64, loginID, name string, at time.Time) (bool, error) {
	n, err := r.q.SetImportSourceLogin(ctx, r.db(ctx), setSourceLoginParams{LoginID: &loginID, Name: name, UpdatedAt: at, ID: id.String(), ConnectionNumber: number})
	return n > 0, err
}

func (r *Repo) EndSourceConnection(ctx context.Context, id vo.Id, at time.Time) error {
	if err := r.q.DeleteImportBridgeConnection(ctx, r.db(ctx), id.String()); err != nil {
		return err
	}
	return r.q.EndImportSourceConnection(ctx, r.db(ctx), endConnectionParams{UpdatedAt: at, ID: id.String()})
}

func (r *Repo) PutBridgeConnection(ctx context.Context, sourceID vo.Id, connectionID, ciphertext string, at time.Time) (int64, error) {
	return r.q.PutImportBridgeConnection(ctx, r.db(ctx), putConnectionParams{SourceID: sourceID.String(), ConnectionID: connectionID, Ciphertext: ciphertext, UpdatedAt: at})
}

func (r *Repo) GetBridgeConnection(ctx context.Context, sourceID vo.Id) (*model.EBridgeConnection, error) {
	row, err := r.q.GetImportBridgeConnection(ctx, r.db(ctx), sourceID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &model.EBridgeConnection{ConnectionID: row.ConnectionID, Ciphertext: row.Ciphertext, Revision: row.Revision}, nil
}

func (r *Repo) ListBridgeConnectionSources(ctx context.Context, userID vo.Id) ([]vo.Id, error) {
	rows, err := r.q.ListImportBridgeConnectionSources(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]vo.Id, len(rows))
	for i, id := range rows {
		if out[i], err = vo.ParseId(id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *Repo) SetAccountLinkPendingFetchedAt(ctx context.Context, linkID vo.Id, at time.Time) error {
	return r.q.SetImportAccountLinkPendingFetchedAt(ctx, r.db(ctx), linkFetchedAtParams{PendingFetchedAt: &at, ID: linkID.String()})
}

func (r *Repo) PutBridgeTicket(ctx context.Context, connectionID, provider, ticket string, at time.Time) error {
	return r.q.PutImportBridgeTicket(ctx, r.db(ctx), putTicketParams{ConnectionID: connectionID, Provider: provider, Ticket: ticket, NextAttemptAt: at, CreatedAt: at})
}

func (r *Repo) ListDueBridgeTickets(ctx context.Context, at time.Time) ([]model.EBridgeTicket, error) {
	rows, err := r.q.ListDueImportBridgeTickets(ctx, r.db(ctx), at)
	if err != nil {
		return nil, err
	}
	out := make([]model.EBridgeTicket, len(rows))
	for i, row := range rows {
		out[i] = model.EBridgeTicket{ConnectionID: row.ConnectionID, Provider: row.Provider, Ticket: row.Ticket, Attempts: row.Attempts}
	}
	return out, nil
}

func (r *Repo) ClaimBridgeTicket(ctx context.Context, t model.EBridgeTicket, next time.Time) (bool, error) {
	n, err := r.q.ClaimImportBridgeTicket(ctx, r.db(ctx), claimTicketParams{NextAttemptAt: next, ConnectionID: t.ConnectionID, Ticket: t.Ticket, Attempts: t.Attempts})
	return n > 0, err
}

func (r *Repo) PostponeBridgeTicket(ctx context.Context, t model.EBridgeTicket, next time.Time) error {
	return r.q.PostponeImportBridgeTicket(ctx, r.db(ctx), postponeTicketParams{NextAttemptAt: next, ConnectionID: t.ConnectionID, Ticket: t.Ticket})
}

func (r *Repo) DeleteBridgeTicket(ctx context.Context, t model.EBridgeTicket) error {
	return r.q.DeleteImportBridgeTicket(ctx, r.db(ctx), deleteTicketParams{ConnectionID: t.ConnectionID, Ticket: t.Ticket})
}

// ListEBridgeTicketCounts counts the connections a bridge is still to be told
// about.
func (r *Repo) ListEBridgeTicketCounts(ctx context.Context) ([]BridgeConnections, error) {
	rows, err := r.q.CountImportBridgeTickets(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]BridgeConnections, len(rows))
	for i, row := range rows {
		out[i] = BridgeConnections{Provider: row.Provider, Count: int(row.Tickets)}
	}
	return out, nil
}

func (r *Repo) ListRemovedEBridgeConnections(ctx context.Context) ([]model.ImportSourceRef, error) {
	rows, err := r.q.ListConnectionsOfRemovedImportBridges(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportSourceRef, len(rows))
	for i, row := range rows {
		if out[i], err = sourceRef(row.ID, row.UserID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *Repo) ListUnfinishedEBridgeSources(ctx context.Context, before time.Time) ([]model.ImportSourceRef, error) {
	rows, err := r.q.ListUnfinishedImportBridgeSources(ctx, r.db(ctx), before)
	if err != nil {
		return nil, err
	}
	out := make([]model.ImportSourceRef, len(rows))
	for i, row := range rows {
		if out[i], err = sourceRef(row.ID, row.UserID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func sourceRef(id, userID string) (ref model.ImportSourceRef, err error) {
	if ref.ID, err = vo.ParseId(id); err == nil {
		ref.UserID, err = vo.ParseId(userID)
	}
	return ref, err
}

func (r *Repo) ForgetRemovedEBridges(ctx context.Context, before time.Time) error {
	return r.q.ForgetRemovedImportBridges(ctx, r.db(ctx), &before)
}

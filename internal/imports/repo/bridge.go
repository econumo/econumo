package repo

import (
	"context"

	"github.com/econumo/econumo/internal/shared/vo"
)

type BridgeConnections struct {
	Provider string
	Count    int
}

func (r *Repo) ListBridgeConnections(ctx context.Context) ([]BridgeConnections, error) {
	rows, err := r.q.ListImportBridgeConnections(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]BridgeConnections, len(rows))
	for i, row := range rows {
		out[i] = BridgeConnections{Provider: row.Provider, Count: int(row.Connections)}
	}
	return out, nil
}

func (r *Repo) ListSourceIDsByProvider(ctx context.Context, provider string) ([]vo.Id, error) {
	rows, err := r.q.ListImportSourceIDsByProvider(ctx, r.db(ctx), provider)
	if err != nil {
		return nil, err
	}
	out := make([]vo.Id, len(rows))
	for i, raw := range rows {
		id, err := vo.ParseId(raw)
		if err != nil {
			return nil, err
		}
		out[i] = id
	}
	return out, nil
}

func (r *Repo) RenameSourcesProvider(ctx context.Context, from, to, name string) (int, error) {
	n, err := r.q.RenameImportSourcesProvider(ctx, r.db(ctx), renameSourcesProviderPs{Provider: to, Name: name, Provider_2: from})
	return int(n), err
}

func (r *Repo) RenameRunsProvider(ctx context.Context, from, to string) error {
	return r.q.RenameImportRunsProvider(ctx, r.db(ctx), renameRunsProviderPs{Provider: to, Provider_2: from})
}

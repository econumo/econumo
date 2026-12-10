package imports

import (
	"context"
	"sort"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// GetPendingTransactionList lists the holds of every account the caller can
// read. A row is shown only while its mapping is active (mapped, account not
// deleted, the source's owner still able to write to it) and its bridge is
// enabled: the next sync clears a dormant mapping's rows, and until then the
// read must hide them itself.
func (s *Service) GetPendingTransactionList(ctx context.Context, userID vo.Id) (*model.GetImportPendingTransactionListResult, error) {
	type dated struct {
		item model.ImportPendingTransactionResult
		at   *time.Time
	}
	var rows []dated
	read := func(ctx context.Context) error {
		rows = nil
		if s.readable == nil {
			return nil
		}
		ids, err := s.readable.AvailableAccountIDs(ctx, userID)
		if err != nil {
			return err
		}
		type grant struct{ owner, account string }
		writable := map[grant]bool{}
		live := map[string]bool{}
		for _, id := range ids {
			views, err := s.repo.ListPendingByAccount(ctx, id)
			if err != nil {
				return err
			}
			for _, v := range views {
				if _, bridge := model.ImportBridgeProviderID(v.Provider); !bridge || !s.providerEnabled(v.Provider) {
					continue
				}
				if v.Mode != model.ImportAccountLinkModeImport || !v.SourcePending {
					continue
				}
				alive, seen := live[v.AccountID.String()]
				if !seen {
					deleted, err := s.accounts.AccountDeleted(ctx, v.AccountID)
					if err != nil {
						if _, ok := errs.AsNotFound(err); !ok {
							return err
						}
						deleted = true
					}
					alive = !deleted
					live[v.AccountID.String()] = alive
				}
				if !alive {
					continue
				}
				key := grant{v.SourceUserID.String(), v.AccountID.String()}
				ok, seen := writable[key]
				if !seen {
					if _, ok, err = s.writeAccess(ctx, v.SourceUserID, v.AccountID); err != nil {
						return err
					}
					writable[key] = ok
				}
				if !ok {
					continue
				}
				rows = append(rows, dated{at: v.TransactedAt, item: model.ImportPendingTransactionResult{
					Id: v.ID.String(), AccountId: v.AccountID.String(), SourceId: v.SourceID.String(),
					SourceName: s.providerName(v.Provider), Payee: v.Payee, Description: v.Description,
					Amount: v.Amount, Currency: v.Currency,
					Date: optionalTime(utcPtr(v.TransactedAt)), CheckedAt: optionalTime(utcPtr(v.PendingCheckedAt)),
				}})
			}
		}
		return nil
	}
	var err error
	if s.snapshot != nil {
		err = s.snapshot.WithReadSnapshot(ctx, read)
	} else {
		err = s.tx.WithTx(ctx, read)
	}
	if err != nil {
		return nil, err
	}
	// NULL ordering differs between the engines, so the order is Go's.
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.item.AccountId != b.item.AccountId {
			return a.item.AccountId < b.item.AccountId
		}
		if (a.at == nil) != (b.at == nil) {
			return a.at == nil
		}
		if a.at != nil && !a.at.Equal(*b.at) {
			return a.at.After(*b.at)
		}
		return a.item.Id < b.item.Id
	})
	out := &model.GetImportPendingTransactionListResult{Items: make([]model.ImportPendingTransactionResult, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, r.item)
	}
	return out, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

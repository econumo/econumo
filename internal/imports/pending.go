package imports

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	maxPendingPerMapping = 200
	pendingStaleAfter    = 14 * 24 * time.Hour
)

type pendingSync struct {
	seq        int64
	credential *string
	// connectionID, of an "ebridge:" source, is what the answer came through.
	connectionID string
	sentAt       time.Time
	complete     bool
	rows         map[string][]model.ExternalPendingTransaction
	count        int
}

// newPendingSync carries an answer's holds to the accounts; covered is whether
// the requested dates reach the moment the bank was read.
func newPendingSync(fetched *FetchResult, seq int64, readAt time.Time, covered bool) *pendingSync {
	ps := &pendingSync{seq: seq, sentAt: readAt, complete: !fetched.ErrorsReported && covered, rows: map[string][]model.ExternalPendingTransaction{}}
	for _, r := range fetched.Pending {
		ps.rows[r.ExternalAccountID] = append(ps.rows[r.ExternalAccountID], r)
	}
	return ps
}

// pendingGate is what an account's transaction may do with the mapping's
// holds; the zero value writes nothing.
type pendingGate struct {
	link  *model.ImportAccountLink
	write bool
	clear bool
}

func isBridgeSource(src *model.ImportSource) bool {
	return isBridgeProvider(src.Provider)
}

// isBridgeProvider covers both kinds of bridge, the ones that can report
// holds; isEBridgeSource only those that speak the Econumo protocol.
func isBridgeProvider(provider string) bool {
	_, ok := model.ImportBridgeProviderID(provider)
	return ok || strings.HasPrefix(provider, model.EBridgeProviderPrefix)
}

func isEBridgeSource(src *model.ImportSource) bool {
	return strings.HasPrefix(src.Provider, model.EBridgeProviderPrefix)
}

// lockSourceForPending takes the first two locks of a bridge source's pending
// lock order and returns the source's current fetch number. The user's
// key-share comes first because the user wipe locks the user row FOR UPDATE
// and then reaches the source and its links through the cascade: holding the
// source before the user would deadlock with it.
func (s *Service) lockSourceForPending(ctx context.Context, src *model.ImportSource) (int64, error) {
	if err := s.repo.KeyShareUser(ctx, src.UserID); err != nil {
		return 0, err
	}
	_, seq, err := s.repo.LockSourceForPending(ctx, src.ID)
	return seq, err
}

func (s *Service) keyShareAccounts(ctx context.Context, ids ...*vo.Id) error {
	var keys []vo.Id
	for _, id := range ids {
		if id != nil && !containsID(keys, *id) {
			keys = append(keys, *id)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
	for _, id := range keys {
		if err := s.repo.KeyShareAccount(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func containsID(ids []vo.Id, id vo.Id) bool {
	for _, x := range ids {
		if x.Equal(id) {
			return true
		}
	}
	return false
}

// pendingGate takes the pending locks for one account (user key-share,
// source, mapped account key-share, link) and decides from the link as read
// under its lock. Anything gone means "write nothing"; a database error fails
// the account, so a transient failure can never read as an inactive mapping
// and clear the holds.
func (s *Service) pendingGate(ctx context.Context, src *model.ImportSource, externalAccountID string, ps *pendingSync) (pendingGate, error) {
	if err := s.repo.KeyShareUser(ctx, src.UserID); err != nil {
		return gone(err)
	}
	cred, _, err := s.repo.LockSourceForPending(ctx, src.ID)
	if err != nil {
		return gone(err)
	}
	// A reconnect since the fetch was sent: the answer may be another
	// connection's.
	if !equalCredential(cred, ps.credential) {
		return pendingGate{}, nil
	}
	if isEBridgeSource(src) {
		now, err := s.repo.GetSource(ctx, src.ID)
		if err != nil {
			return gone(err)
		}
		if now.EBridgeConnectionID() != ps.connectionID {
			return pendingGate{}, nil
		}
	}
	links, err := s.repo.ListAccountLinksBySource(ctx, src.ID)
	if err != nil {
		return pendingGate{}, err
	}
	l := findAccountLink(links, NormalizeExternalAccountID(externalAccountID))
	if l == nil {
		return pendingGate{}, nil
	}
	if l.AccountID != nil {
		if err := s.repo.KeyShareAccount(ctx, *l.AccountID); err != nil {
			return gone(err)
		}
	}
	cur, err := s.repo.LockAccountLink(ctx, l.ID)
	if err != nil {
		return gone(err)
	}
	if cur.PendingAppliedSeq >= ps.seq {
		return pendingGate{}, nil
	}
	// A bridge may repeat a kept answer after a newer one was applied.
	if isEBridgeSource(src) && cur.PendingFetchedAt != nil && cur.PendingFetchedAt.After(ps.sentAt) {
		return pendingGate{}, nil
	}
	active, err := s.pendingMappingActive(ctx, src, cur)
	if err != nil {
		return pendingGate{}, err
	}
	if active {
		return pendingGate{link: cur, write: true}, nil
	}
	return pendingGate{link: cur, clear: true}, nil
}

func gone(err error) (pendingGate, error) {
	if _, ok := errs.AsNotFound(err); ok {
		return pendingGate{}, nil
	}
	return pendingGate{}, err
}

// pendingMappingActive is ingest's dormant-mapping rule: mapped, the account
// live, and the source's owner still able to write to it.
func (s *Service) pendingMappingActive(ctx context.Context, src *model.ImportSource, l *model.ImportAccountLink) (bool, error) {
	if l.Mode != model.ImportAccountLinkModeImport || l.AccountID == nil {
		return false, nil
	}
	deleted, err := s.accounts.AccountDeleted(ctx, *l.AccountID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return false, nil
		}
		return false, err
	}
	if deleted {
		return false, nil
	}
	_, writable, err := s.writeAccess(ctx, src.UserID, *l.AccountID)
	if err != nil {
		return false, err
	}
	return writable, nil
}

func equalCredential(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (s *Service) storePending(ctx context.Context, gate pendingGate, account model.ExternalAccount, ps *pendingSync) (int, error) {
	switch {
	case gate.clear:
		if err := s.repo.ClearPendingByAccountLink(ctx, gate.link.ID); err != nil {
			return 0, err
		}
		return 0, s.repo.SetAccountLinkPendingAppliedSeq(ctx, gate.link.ID, ps.seq)
	case !gate.write:
		return 0, nil
	}
	// PostgreSQL text cannot hold a NUL byte: storing it would fail the
	// account's booked rows too.
	if strings.Contains(account.Currency, "\x00") {
		return 0, nil
	}
	linkID := gate.link.ID
	answered := map[string]bool{}
	for _, row := range ps.rows[account.ID] {
		answered[row.ID] = true
		if err := s.repo.UpsertPendingTransaction(ctx, &model.ImportPendingTransaction{
			ID: vo.NewId(), AccountLinkID: linkID, ExternalID: row.ID, Amount: row.Amount,
			Currency: strings.TrimSpace(account.Currency), Payee: row.Payee, Description: row.Description,
			TransactedAt: row.At, FirstSeenAt: ps.sentAt, LastSeenAt: ps.sentAt,
		}); err != nil {
			return 0, err
		}
	}
	all, err := s.repo.ListPendingByAccountLink(ctx, linkID)
	if err != nil {
		return 0, err
	}
	// A complete view is the bank's whole current list, whatever the dates:
	// holds often settle days after their purchase. Any other answer only
	// adds, so a bridge that always warns still loses holds it stopped
	// reporting two weeks ago.
	stale := ps.sentAt.Add(-pendingStaleAfter)
	stored := all[:0]
	for _, p := range all {
		if !answered[p.ExternalID] && (ps.complete || p.LastSeenAt.Before(stale)) {
			if err := s.repo.DeletePendingTransaction(ctx, p.ID); err != nil {
				return 0, err
			}
			continue
		}
		stored = append(stored, p)
	}
	if ps.complete {
		if err := s.repo.SetAccountLinkPendingCheckedAt(ctx, linkID, ps.sentAt); err != nil {
			return 0, err
		}
	}
	if len(stored) > maxPendingPerMapping {
		sort.Slice(stored, func(i, j int) bool {
			a, b := stored[i].TransactedAt, stored[j].TransactedAt
			switch {
			case a == nil || b == nil:
				if (a == nil) != (b == nil) {
					return a == nil
				}
			case !a.Equal(*b):
				return a.After(*b)
			}
			return stored[i].ExternalID < stored[j].ExternalID
		})
		for _, p := range stored[maxPendingPerMapping:] {
			if err := s.repo.DeletePendingTransaction(ctx, p.ID); err != nil {
				return 0, err
			}
		}
		stored = stored[:maxPendingPerMapping]
	}
	if err := s.repo.SetAccountLinkPendingAppliedSeq(ctx, linkID, ps.seq); err != nil {
		return 0, err
	}
	if ps.connectionID != "" {
		if err := s.repo.SetAccountLinkPendingFetchedAt(ctx, linkID, ps.sentAt); err != nil {
			return 0, err
		}
	}
	return len(stored), nil
}

// resetPending empties a link whose mapping just changed (clear) or that was
// just created, and sets its applied number to the source's current fetch
// number: every fetch already sent has a number at or below it, so none of
// them can publish holds read for the old mapping onto the new one.
func (s *Service) resetPending(ctx context.Context, linkID vo.Id, fetchSeq int64, clear bool) error {
	if clear {
		if err := s.repo.ClearPendingByAccountLink(ctx, linkID); err != nil {
			return err
		}
	}
	return s.repo.SetAccountLinkPendingAppliedSeq(ctx, linkID, fetchSeq)
}

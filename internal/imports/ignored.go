package imports

import (
	"context"
	"slices"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// A bank account is ignored until its user maps it: its name is saved, its
// rows are not, so that the first sync after the mapping finds them new.
// Apple Wallet differs: a tap comes once, so an unmapped card's taps queue.

func isPullSource(src *model.ImportSource) bool {
	return !model.ImportProviderIsPush(src.Provider)
}

func (s *Service) accountMapped(ctx context.Context, src *model.ImportSource, externalAccountID string) (bool, error) {
	links, err := s.repo.ListAccountLinksBySource(ctx, src.ID)
	if err != nil {
		return false, err
	}
	al := findAccountLink(links, NormalizeExternalAccountID(externalAccountID))
	return al != nil && al.Mode == model.ImportAccountLinkModeImport && al.AccountID != nil, nil
}

// waitingAccounts are the external accounts, in lower case, with rows in the
// queue. A bank account has some only from before accounts were ignored by
// default, or from a time its mapping was dormant.
func waitingAccounts(ledger []model.ImportTransactionLink) map[string]bool {
	out := map[string]bool{}
	for _, l := range ledger {
		if l.Status == model.ImportLinkStatusQueued {
			out[strings.ToLower(l.ExternalAccountID)] = true
		}
	}
	return out
}

// rememberAccounts saves the accounts a bank reported for the first time as
// ignored ones, so that every device lists them without asking the bank.
func (s *Service) rememberAccounts(ctx context.Context, src *model.ImportSource, accounts []model.ExternalAccount) error {
	known, err := s.repo.ListAccountLinksBySource(ctx, src.ID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(accounts, func(a model.ExternalAccount) bool {
		return findAccountLink(known, NormalizeExternalAccountID(a.ID)) == nil
	}) {
		return nil
	}
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if isEBridgeSource(src) {
			if _, err := s.lockEBridgeConnection(ctx, src); err != nil {
				return err
			}
		} else if _, err := s.lockSourceForPending(ctx, src); err != nil {
			return err
		}
		links, err := s.repo.ListAccountLinksBySource(ctx, src.ID)
		if err != nil {
			return err
		}
		var waiting map[string]bool
		now := s.clk.Now().UTC()
		for _, a := range accounts {
			ext := NormalizeExternalAccountID(a.ID)
			// PostgreSQL text cannot hold a NUL byte.
			if ext == "" || strings.Contains(ext, "\x00") || findAccountLink(links, ext) != nil {
				continue
			}
			if waiting == nil {
				ledger, err := s.repo.ListLinksBySource(ctx, src.ID)
				if err != nil {
					return err
				}
				waiting = waitingAccounts(ledger)
			}
			if waiting[strings.ToLower(ext)] {
				continue
			}
			l := model.ImportAccountLink{
				ID: vo.NewId(), SourceID: src.ID, ExternalAccountID: ext, ExternalName: externalName(withoutNUL(a.Name), ext),
				ExternalCurrency: optionalString(strings.TrimSpace(withoutNUL(a.Currency))), Mode: model.ImportAccountLinkModeIgnore,
				CreatedAt: now, UpdatedAt: now,
			}
			if err := s.repo.InsertAccountLink(ctx, &l); err != nil {
				return err
			}
			links = append(links, l)
		}
		return nil
	})
}

func withoutNUL(s string) string { return strings.ReplaceAll(s, "\x00", "") }

// dropQueued forgets an account's queued rows and their events, so that they
// are new again when they come back. Seen rows (linked/skipped) stay: they are
// the dedupe memory.
func (s *Service) dropQueued(ctx context.Context, src *model.ImportSource, ext string) error {
	ledger, err := s.repo.ListLinksBySource(ctx, src.ID)
	if err != nil {
		return err
	}
	var eventIDs []vo.Id
	for _, l := range ledger {
		if l.Status == model.ImportLinkStatusQueued && strings.EqualFold(l.ExternalAccountID, ext) && l.EventID != nil {
			eventIDs = append(eventIDs, *l.EventID)
		}
	}
	// the purge folds case in SQL, so one call covers every spelling this
	// card's taps arrived in
	if err := s.repo.DeleteQueuedLinksByExternalAccount(ctx, src.ID, ext); err != nil {
		return err
	}
	for _, id := range eventIDs {
		if err := s.repo.DeleteEvent(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

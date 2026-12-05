package notification

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// List returns the caller's active warnings. Each row is checked again
// against live data (rule on, account still watched: the caller can still
// write to it and has not hidden it, payment still debiting it and not yet
// past); a row that fails is left out here and resolved by the next
// reconciliation.
func (s *Service) List(ctx context.Context, userID vo.Id) (*model.GetNotificationListResult, error) {
	items := []model.NotificationListItem{}
	err := s.tx.WithReadSnapshot(ctx, func(ctx context.Context) error {
		var rerr error
		items, rerr = s.listItems(ctx, userID)
		return rerr
	})
	if err != nil {
		return nil, err
	}
	return &model.GetNotificationListResult{Items: items}, nil
}

func (s *Service) listItems(ctx context.Context, userID vo.Id) ([]model.NotificationListItem, error) {
	items := []model.NotificationListItem{}
	rows, err := s.repo.ListForUser(ctx, userID, model.NotificationActive)
	if err != nil || len(rows) == 0 {
		return items, err
	}
	enabled, days, _, err := s.users.NotifySettings(ctx, userID)
	if err != nil || !enabled {
		return items, err
	}
	loc, err := s.users.Location(ctx, userID)
	if err != nil {
		return items, err
	}
	today, until := localDay(s.clock.Now(), loc, days)
	watched, err := s.accounts.WatchedAccounts(ctx, userID)
	if err != nil {
		return items, err
	}
	accounts := make(map[vo.Id]WatchedAccount, len(watched))
	for _, a := range watched {
		accounts[a.ID] = a
	}

	type listed struct {
		item model.NotificationListItem
		date time.Time
	}
	var out []listed
	for _, n := range rows {
		account, ok := accounts[n.AccountID]
		if !ok || n.PaymentDate == nil || n.Amount == nil || n.Needed == nil {
			continue
		}
		if n.PaymentDate.Before(today) || !n.PaymentDate.Before(until) {
			continue
		}
		item, ok, err := s.listItem(ctx, n, account)
		if err != nil {
			return items, err
		}
		if ok {
			out = append(out, listed{item: item, date: *n.PaymentDate})
		}
	}
	slices.SortFunc(out, func(a, b listed) int {
		return cmp.Or(a.date.Compare(b.date), cmp.Compare(a.item.AccountName, b.item.AccountName), cmp.Compare(a.item.Id, b.item.Id))
	})
	for _, l := range out {
		items = append(items, l.item)
	}
	return items, nil
}

func (s *Service) listItem(ctx context.Context, n *model.Notification, account WatchedAccount) (model.NotificationListItem, bool, error) {
	var debits bool
	var label PaymentLabel
	var err error
	if n.PaymentKind == model.PaymentKindRecurring {
		if debits, err = s.recurring.TemplateStillDebits(ctx, n.PaymentID, n.AccountID, n.DueAtKey); err == nil && debits {
			label, err = s.recurring.TemplateName(ctx, n.UserID, n.PaymentID)
		}
	} else {
		if debits, err = s.transactions.StillDebits(ctx, n.PaymentID, n.AccountID); err == nil && debits {
			label, err = s.transactions.PaymentName(ctx, n.UserID, n.PaymentID)
		}
	}
	if err != nil || !debits {
		return model.NotificationListItem{}, false, err
	}
	_, digits, err := s.accounts.Currency(ctx, n.AccountID)
	if err != nil {
		return model.NotificationListItem{}, false, err
	}
	return model.NotificationListItem{
		Id:          n.ID.String(),
		Kind:        string(n.Kind),
		AccountId:   account.ID.String(),
		AccountName: CleanName(account.Name),
		CurrencyId:  account.CurrencyID.String(),
		PaymentKind: string(n.PaymentKind),
		PaymentId:   n.PaymentID.String(),
		PaymentDate: n.PaymentDate.Format(time.DateOnly),
		NameKind:    string(label.Kind),
		Name:        label.Name,
		Amount:      formatMoney(*n.Amount, "", digits),
		Needed:      formatMoney(*n.Needed, "", digits),
	}, true, nil
}

func notificationNotFound() error {
	return &errs.ValidationError{Msg: "This notification no longer exists.", MsgCode: errs.CodeNotificationNotFound}
}

// Dismiss hides one of the caller's warnings for good. Only the notification
// row is locked and written: the dispatcher locks a delivery before its
// notification, so touching deliveries here would invert that order. A pending
// delivery of a dismissed row is skipped by the dispatcher's claim check. A
// candidate was never shown, so it reads as not found.
func (s *Service) Dismiss(ctx context.Context, userID vo.Id, req model.DismissNotificationRequest) (*struct{}, error) {
	id, err := vo.ParseId(req.Id)
	if err != nil {
		return nil, notificationNotFound()
	}
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockRow(ctx, id); err != nil {
			return err
		}
		n, err := s.repo.Get(ctx, id)
		var nf *errs.NotFoundError
		if errors.As(err, &nf) {
			return notificationNotFound()
		}
		if err != nil {
			return err
		}
		if !n.UserID.Equal(userID) || n.State == model.NotificationCandidate {
			return notificationNotFound()
		}
		if n.State == model.NotificationDismissed {
			return nil
		}
		n.State = model.NotificationDismissed
		n.UpdatedAt = s.clock.Now().UTC().Truncate(time.Second)
		return s.repo.Save(ctx, n)
	})
	if err != nil {
		return nil, err
	}
	return &struct{}{}, nil
}

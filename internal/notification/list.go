package notification

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// List returns the caller's active warnings, none while their Inbox switch is
// off (the warnings are still reconciled for the other channels). Each account with rows is
// projected again from the same read snapshot (rule on, account still
// watched: the caller can still write to it and has not hidden it); a row
// whose payment is no longer uncovered there is left out, and the others
// carry the fresh date, amount and needed amount. Nothing is written: the
// next reconciliation resolves what was left out.
func (s *Service) List(ctx context.Context, userID vo.Id) (*model.GetNotificationListResult, error) {
	res := &model.GetNotificationListResult{Items: []model.NotificationListItem{}}
	err := s.tx.WithReadSnapshot(ctx, func(ctx context.Context) error {
		recipe, ok, err := s.users.NumberFormat(ctx, userID)
		if err != nil {
			return err
		}
		if ok {
			raw := recipe.JSON()
			res.NumberFormat = &raw
		}
		res.Items, err = s.listItems(ctx, userID)
		if err != nil {
			return err
		}
		res.Reminder, err = s.listReminder(ctx, userID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Service) listItems(ctx context.Context, userID vo.Id) ([]model.NotificationListItem, error) {
	items := []model.NotificationListItem{}
	rows, err := s.repo.ListLowBalance(ctx, userID, model.NotificationActive)
	if err != nil || len(rows) == 0 {
		return items, err
	}
	ns, err := s.users.NotifySettings(ctx, userID)
	if err != nil || !ns.LowBalance || !ns.Inbox {
		return items, err
	}
	loc, err := s.users.Location(ctx, userID)
	if err != nil {
		return items, err
	}
	today, until := localDay(s.clock.Now(), loc)
	view := recipientView{enabled: true, loc: loc, today: today, until: until}
	watched, err := s.accounts.WatchedAccounts(ctx, userID)
	if err != nil {
		return items, err
	}
	accounts := make(map[vo.Id]WatchedAccount, len(watched))
	for _, a := range watched {
		accounts[a.ID] = a
	}

	projected := map[vo.Id]map[identity]Uncovered{}
	type listed struct {
		item model.NotificationListItem
		date time.Time
	}
	var out []listed
	for _, n := range rows {
		account, ok := accounts[n.AccountID]
		if !ok {
			continue
		}
		uncovered, done := projected[n.AccountID]
		if !done {
			in, due, err := s.readAccount(ctx, account, view)
			if err != nil {
				return items, err
			}
			uncovered = map[identity]Uncovered{}
			if due {
				for _, u := range Project(in) {
					uncovered[identity{kind: u.Kind, id: u.ID, dueAtKey: u.DueAtKey}] = u
				}
			}
			projected[n.AccountID] = uncovered
		}
		u, ok := uncovered[identityOf(n)]
		if !ok {
			continue
		}
		item, err := s.listItem(ctx, n, account, u)
		if err != nil {
			return items, err
		}
		out = append(out, listed{item: item, date: u.Date})
	}
	slices.SortFunc(out, func(a, b listed) int {
		return cmp.Or(a.date.Compare(b.date), cmp.Compare(a.item.AccountName, b.item.AccountName), cmp.Compare(a.item.Id, b.item.Id))
	})
	for _, l := range out {
		items = append(items, l.item)
	}
	return items, nil
}

// listReminder is today's reminder while it is still due, with the expiry
// as the current settings make it. It only judges: a row no longer due stays
// for the pass to resolve.
func (s *Service) listReminder(ctx context.Context, userID vo.Id) (*model.NotificationReminderItem, error) {
	rows, err := s.repo.OpenReminders(ctx, userID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	now := s.clock.Now()
	day, ns, due, err := s.judgeReminder(ctx, userID, now)
	if err != nil || !due || !ns.Inbox {
		return nil, err
	}
	for _, n := range rows {
		if n.State != model.NotificationActive || reminderStale(n, day, due, now) {
			continue
		}
		return &model.NotificationReminderItem{
			Id:        n.ID.String(),
			Date:      n.DueAtKey,
			ExpiresAt: effectiveExpiry(n, day).UTC().Format(datetime.Layout),
		}, nil
	}
	return nil, nil
}

func (s *Service) listItem(ctx context.Context, n *model.Notification, account WatchedAccount, u Uncovered) (model.NotificationListItem, error) {
	var label PaymentLabel
	var err error
	if n.PaymentKind == model.PaymentKindRecurring {
		label, err = s.recurring.TemplateName(ctx, n.UserID, n.PaymentID)
	} else {
		label, err = s.transactions.PaymentName(ctx, n.UserID, n.PaymentID)
	}
	if err != nil {
		return model.NotificationListItem{}, err
	}
	currency, err := s.accounts.Currency(ctx, n.AccountID)
	if err != nil {
		return model.NotificationListItem{}, err
	}
	digits := currency.FractionDigits
	return model.NotificationListItem{
		Id:             n.ID.String(),
		Kind:           string(n.Kind),
		AccountId:      account.ID.String(),
		AccountName:    CleanName(account.Name),
		CurrencyId:     account.CurrencyID.String(),
		CurrencyCode:   currency.Code,
		CurrencySymbol: currency.Symbol,
		PaymentKind:    string(n.PaymentKind),
		PaymentId:      n.PaymentID.String(),
		PaymentDate:    u.Date.Format(time.DateOnly),
		NameKind:       string(label.Kind),
		Name:           label.Name,
		Amount:         formatMoney(u.Amount, "", digits),
		Needed:         formatNeeded(u.Needed, "", digits),
	}, nil
}

func notificationNotFound() error {
	return &errs.ValidationError{Msg: "This notification no longer exists.", MsgCode: errs.CodeNotificationNotFound}
}

// Dismiss hides one of the caller's notifications for good. Only the
// notification row is written and no delivery is touched: the dispatcher
// locks a delivery before its notification, so touching deliveries here would
// invert that order. A pending delivery of a dismissed row is skipped by the
// dispatcher's claim check. A candidate was never shown, so it reads as not
// found.
func (s *Service) Dismiss(ctx context.Context, userID, tokenID vo.Id, req model.DismissNotificationRequest) (*struct{}, error) {
	id, err := vo.ParseId(req.Id)
	if err != nil {
		return nil, notificationNotFound()
	}
	n, err := s.ownRow(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if n.Kind == model.NotificationKindApp {
		err = s.dismissApp(ctx, userID, tokenID, n)
	} else {
		err = s.dismissRow(ctx, userID, id)
	}
	if err != nil {
		return nil, err
	}
	return &struct{}{}, nil
}

// ownRow reads the caller's shown row; anything else reads as not found.
func (s *Service) ownRow(ctx context.Context, userID, id vo.Id) (*model.Notification, error) {
	n, err := s.repo.Get(ctx, id)
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return nil, notificationNotFound()
	}
	if err != nil {
		return nil, err
	}
	if !n.UserID.Equal(userID) || n.State == model.NotificationCandidate {
		return nil, notificationNotFound()
	}
	return n, nil
}

func (s *Service) dismissRow(ctx context.Context, userID, id vo.Id) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockRow(ctx, id); err != nil {
			return err
		}
		n, err := s.ownRow(ctx, userID, id)
		if err != nil {
			return err
		}
		if n.State == model.NotificationDismissed {
			return nil
		}
		return s.repo.Dismiss(ctx, id, s.clock.Now())
	})
}

// dismissApp takes the user row before the client share lock and the
// notification row, the order a send and a clear take them in, so a send
// that read the row as active commits before the dismissal reads it.
func (s *Service) dismissApp(ctx context.Context, userID, tokenID vo.Id, n *model.Notification) error {
	if s.apps == nil {
		return notificationNotFound()
	}
	if err := s.requireLiveSession(ctx, userID, tokenID); err != nil {
		return err
	}
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.users.LockRow(ctx, userID); err != nil {
			return err
		}
		if err := s.requireLiveSession(ctx, userID, tokenID); err != nil {
			return err
		}
		var nf *errs.NotFoundError
		if err := s.apps.LockForDismiss(ctx, userID, n.App.ClientID); errors.As(err, &nf) {
			return notificationNotFound()
		} else if err != nil {
			return err
		}
		if err := s.repo.LockRow(ctx, n.ID); err != nil {
			return err
		}
		cur, err := s.ownRow(ctx, userID, n.ID)
		if err != nil {
			return err
		}
		if cur.State == model.NotificationDismissed {
			return nil
		}
		return s.repo.Dismiss(ctx, n.ID, s.clock.Now())
	})
}

func (s *Service) requireLiveSession(ctx context.Context, userID, tokenID vo.Id) error {
	live, err := s.users.PresenterIsLiveSession(ctx, userID, tokenID)
	if err != nil {
		return err
	}
	if !live {
		return errs.NewUnauthorized("Invalid access token")
	}
	return nil
}

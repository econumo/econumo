package server

import (
	"context"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// The naming and re-validation facts serve the Inbox list and the
// dispatcher; they are wired by the tasks that add those.
var errNotificationFactNotWired = errors.New("notification fact not implemented yet")

type notificationAccountRepo interface {
	ListWatched(ctx context.Context, userID vo.Id) ([]*model.Account, error)
	Balance(ctx context.Context, accountID vo.Id, before time.Time) (string, error)
}

type NotificationAccounts struct{ repo notificationAccountRepo }

var _ appnotification.AccountFacts = (*NotificationAccounts)(nil)

func NewNotificationAccounts(repo notificationAccountRepo) *NotificationAccounts {
	return &NotificationAccounts{repo: repo}
}

func (n *NotificationAccounts) WatchedAccounts(ctx context.Context, userID vo.Id) ([]appnotification.WatchedAccount, error) {
	accounts, err := n.repo.ListWatched(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]appnotification.WatchedAccount, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, appnotification.WatchedAccount{ID: a.ID, Name: a.Name, CurrencyID: a.CurrencyID})
	}
	return out, nil
}

// OpeningBalance is the account balance from every row dated before `before`,
// the same SQL the account list uses.
func (n *NotificationAccounts) OpeningBalance(ctx context.Context, accountID vo.Id, before time.Time) (vo.DecimalNumber, error) {
	raw, err := n.repo.Balance(ctx, accountID, before)
	if err != nil {
		return vo.DecimalNumber{}, err
	}
	return vo.NewDecimal(raw), nil
}

func (n *NotificationAccounts) AccountName(context.Context, vo.Id, vo.Id) (string, bool, error) {
	return "", false, errNotificationFactNotWired
}

type notificationTransactionRepo interface {
	ListByAccountIDs(ctx context.Context, accountIDs []vo.Id, filter model.TransactionFilter) ([]*model.Transaction, error)
}

type NotificationTransactions struct{ repo notificationTransactionRepo }

var _ appnotification.TransactionFacts = (*NotificationTransactions)(nil)

func NewNotificationTransactions(repo notificationTransactionRepo) *NotificationTransactions {
	return &NotificationTransactions{repo: repo}
}

// InWindow lists the rows on the account (either side) dated in [from, until).
// A NULL recipient amount counts as zero, as it does in the balance SQL.
func (n *NotificationTransactions) InWindow(ctx context.Context, accountID vo.Id, from, until time.Time) ([]appnotification.RealTx, error) {
	txs, err := n.repo.ListByAccountIDs(ctx, []vo.Id{accountID}, model.TransactionFilter{PeriodStart: from, PeriodEnd: until})
	if err != nil {
		return nil, err
	}
	out := make([]appnotification.RealTx, 0, len(txs))
	for _, t := range txs {
		r := appnotification.RealTx{
			ID: t.ID, Type: t.Type, AccountID: t.AccountID, RecipientID: t.AccountRecipID,
			Amount: vo.NewDecimal(t.Amount), AmountRecipient: vo.NewDecimal("0"),
			SpentAt: t.SpentAt, CreatedAt: t.CreatedAt, SortKey: t.SortKey,
		}
		if t.AmountRecipient != nil {
			r.AmountRecipient = vo.NewDecimal(*t.AmountRecipient)
		}
		if t.RecipientSortKey != nil {
			r.RecipientSortKey = *t.RecipientSortKey
		}
		out = append(out, r)
	}
	return out, nil
}

func (n *NotificationTransactions) PaymentName(context.Context, vo.Id, vo.Id) (*string, error) {
	return nil, errNotificationFactNotWired
}

func (n *NotificationTransactions) StillDebits(context.Context, vo.Id, vo.Id) (bool, error) {
	return false, errNotificationFactNotWired
}

type notificationRecurringRepo interface {
	ListByAccountIDs(ctx context.Context, accountIDs []vo.Id) ([]*model.RecurringTransaction, error)
}

type notificationAccountLookup interface {
	GetByID(ctx context.Context, id vo.Id) (*model.Account, error)
}

type NotificationRecurring struct {
	repo     notificationRecurringRepo
	accounts notificationAccountLookup
}

var _ appnotification.RecurringFacts = (*NotificationRecurring)(nil)

func NewNotificationRecurring(repo notificationRecurringRepo, accounts notificationAccountLookup) *NotificationRecurring {
	return &NotificationRecurring{repo: repo, accounts: accounts}
}

// OutgoingTemplates lists the account's uncompleted templates, whoever owns
// them; the projection keeps only those taking money out. A transfer to a
// deleted account is left out, as in the budget's upcoming money: it can be
// neither posted nor removed, so nothing could clear its warning.
func (n *NotificationRecurring) OutgoingTemplates(ctx context.Context, accountID vo.Id) ([]*model.RecurringTransaction, error) {
	templates, err := n.repo.ListByAccountIDs(ctx, []vo.Id{accountID})
	if err != nil {
		return nil, err
	}
	deleted := map[vo.Id]bool{}
	out := make([]*model.RecurringTransaction, 0, len(templates))
	for _, t := range templates {
		if t.IsCompleted() {
			continue
		}
		if t.Type.IsTransfer() && t.AccountRecipID != nil {
			gone, seen := deleted[*t.AccountRecipID]
			if !seen {
				recipient, err := n.accounts.GetByID(ctx, *t.AccountRecipID)
				var nf *errs.NotFoundError
				switch {
				case errors.As(err, &nf):
					gone = true
				case err != nil:
					return nil, err
				default:
					gone = recipient.IsDeleted
				}
				deleted[*t.AccountRecipID] = gone
			}
			if gone {
				continue
			}
		}
		out = append(out, t)
	}
	return out, nil
}

func (n *NotificationRecurring) TemplateName(context.Context, vo.Id, vo.Id) (*string, error) {
	return nil, errNotificationFactNotWired
}

func (n *NotificationRecurring) TemplateStillDebits(context.Context, vo.Id, vo.Id, string) (bool, error) {
	return false, errNotificationFactNotWired
}

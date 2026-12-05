package server

import (
	"context"
	"errors"
	"slices"
	"time"

	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type notificationAccountRepo interface {
	ListWatched(ctx context.Context, userID vo.Id) ([]*model.Account, error)
	Balance(ctx context.Context, accountID vo.Id, before time.Time) (string, error)
	GetByID(ctx context.Context, id vo.Id) (*model.Account, error)
}

// notificationVisibleAccounts is the account list a user may open: available
// accounts outside their hidden folders.
type notificationVisibleAccounts interface {
	VisibleAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
}

type notificationCurrencyLookup interface {
	GetByID(ctx context.Context, id string) (currencyrepo.CurrencyView, error)
}

type NotificationAccounts struct {
	repo       notificationAccountRepo
	visible    notificationVisibleAccounts
	currencies notificationCurrencyLookup
}

var _ appnotification.AccountFacts = (*NotificationAccounts)(nil)

func NewNotificationAccounts(repo notificationAccountRepo, visible notificationVisibleAccounts, currencies notificationCurrencyLookup) *NotificationAccounts {
	return &NotificationAccounts{repo: repo, visible: visible, currencies: currencies}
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

// AccountName is the account's cleaned name; visible says whether the viewer
// may open the account.
func (n *NotificationAccounts) AccountName(ctx context.Context, viewerID, accountID vo.Id) (string, bool, error) {
	a, err := n.repo.GetByID(ctx, accountID)
	if err != nil {
		return "", false, err
	}
	ids, err := n.visible.VisibleAccountIDs(ctx, viewerID)
	if err != nil {
		return "", false, err
	}
	return appnotification.CleanName(a.Name), slices.ContainsFunc(ids, accountID.Equal), nil
}

func (n *NotificationAccounts) Currency(ctx context.Context, accountID vo.Id) (string, int, error) {
	a, err := n.repo.GetByID(ctx, accountID)
	if err != nil {
		return "", 0, err
	}
	c, err := n.currencies.GetByID(ctx, a.CurrencyID.String())
	if err != nil {
		return "", 0, err
	}
	return c.Code, c.FractionDigits, nil
}

type notificationTransactionRepo interface {
	ListByAccountIDs(ctx context.Context, accountIDs []vo.Id, filter model.TransactionFilter) ([]*model.Transaction, error)
	GetByID(ctx context.Context, id vo.Id) (*model.Transaction, error)
}

type NotificationTransactions struct {
	repo  notificationTransactionRepo
	names *NotificationNames
}

var _ appnotification.TransactionFacts = (*NotificationTransactions)(nil)

func NewNotificationTransactions(repo notificationTransactionRepo, names *NotificationNames) *NotificationTransactions {
	return &NotificationTransactions{repo: repo, names: names}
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

func (n *NotificationTransactions) PaymentName(ctx context.Context, viewerID, txID vo.Id) (appnotification.PaymentLabel, error) {
	t, err := n.repo.GetByID(ctx, txID)
	if err != nil {
		return appnotification.PaymentLabel{}, err
	}
	return n.names.name(ctx, viewerID, t.Type, t.AccountRecipID, t.PayeeID, t.CategoryID, t.Description)
}

// StillDebits says whether the transaction still exists and still takes
// money out of the account.
func (n *NotificationTransactions) StillDebits(ctx context.Context, txID, accountID vo.Id) (bool, error) {
	t, err := n.repo.GetByID(ctx, txID)
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return debitsAccount(t.Type, t.AccountID, t.AccountRecipID, accountID), nil
}

func debitsAccount(typ model.TransactionType, from vo.Id, recipient *vo.Id, accountID vo.Id) bool {
	if !from.Equal(accountID) {
		return false
	}
	switch {
	case typ == model.TransactionTypeExpense:
		return true
	case typ.IsTransfer():
		// A NULL recipient is a hard-deleted account: the money still left.
		return recipient == nil || !recipient.Equal(accountID)
	}
	return false
}

type notificationRecurringRepo interface {
	ListByAccountIDs(ctx context.Context, accountIDs []vo.Id) ([]*model.RecurringTransaction, error)
	GetByID(ctx context.Context, id vo.Id) (*model.RecurringTransaction, error)
}

type notificationAccountLookup interface {
	GetByID(ctx context.Context, id vo.Id) (*model.Account, error)
}

type NotificationRecurring struct {
	repo     notificationRecurringRepo
	accounts notificationAccountLookup
	names    *NotificationNames
}

var _ appnotification.RecurringFacts = (*NotificationRecurring)(nil)

func NewNotificationRecurring(repo notificationRecurringRepo, accounts notificationAccountLookup, names *NotificationNames) *NotificationRecurring {
	return &NotificationRecurring{repo: repo, accounts: accounts, names: names}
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

func (n *NotificationRecurring) TemplateName(ctx context.Context, viewerID, templateID vo.Id) (appnotification.PaymentLabel, error) {
	t, err := n.repo.GetByID(ctx, templateID)
	if err != nil {
		return appnotification.PaymentLabel{}, err
	}
	return n.names.name(ctx, viewerID, t.Type, t.AccountRecipID, t.PayeeID, t.CategoryID, t.Description)
}

// TemplateStillDebits says whether the template still takes money out of the
// account and still has an occurrence due on dueAtKey (not yet posted or
// skipped).
func (n *NotificationRecurring) TemplateStillDebits(ctx context.Context, templateID, accountID vo.Id, dueAtKey string) (bool, error) {
	t, err := n.repo.GetByID(ctx, templateID)
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !debitsAccount(t.Type, t.AccountID, t.AccountRecipID, accountID) {
		return false, nil
	}
	due, err := time.Parse(time.DateOnly, dueAtKey)
	if err != nil {
		return false, nil
	}
	for _, o := range model.ProjectOccurrences(t, due, due.AddDate(0, 0, 1)) {
		if o.DueAt.Format(time.DateOnly) == dueAtKey {
			return true, nil
		}
	}
	return false, nil
}

type notificationNameRepo[T any] interface {
	GetByID(ctx context.Context, id vo.Id) (T, error)
}

// NotificationNames builds a PaymentLabel: payee, else category, else
// description; a transfer carries its recipient account's name when the
// viewer may open it. Names are cleaned and cut to 64 runes.
type NotificationNames struct {
	payees     notificationNameRepo[*model.Payee]
	categories notificationNameRepo[*model.Category]
	accounts   notificationNameRepo[*model.Account]
	visible    notificationVisibleAccounts
}

func NewNotificationNames(payees notificationNameRepo[*model.Payee], categories notificationNameRepo[*model.Category], accounts notificationNameRepo[*model.Account], visible notificationVisibleAccounts) *NotificationNames {
	return &NotificationNames{payees: payees, categories: categories, accounts: accounts, visible: visible}
}

func (n *NotificationNames) name(ctx context.Context, viewerID vo.Id, typ model.TransactionType, recipient, payee, category *vo.Id, description string) (appnotification.PaymentLabel, error) {
	if typ.IsTransfer() {
		label := appnotification.PaymentLabel{Kind: appnotification.NameKindTransfer}
		if recipient == nil {
			return label, nil
		}
		ids, err := n.visible.VisibleAccountIDs(ctx, viewerID)
		if err != nil || !slices.ContainsFunc(ids, recipient.Equal) {
			return label, err
		}
		a, err := n.accounts.GetByID(ctx, *recipient)
		if err != nil {
			return appnotification.PaymentLabel{}, err
		}
		name := appnotification.CleanName(a.Name)
		label.Name = &name
		return label, nil
	}
	label := appnotification.PaymentLabel{Kind: appnotification.NameKindPayment}
	candidates := []func() (string, error){
		func() (string, error) {
			return lookupName(ctx, n.payees, payee, func(p *model.Payee) string { return p.Name })
		},
		func() (string, error) {
			return lookupName(ctx, n.categories, category, func(c *model.Category) string { return c.Name })
		},
		func() (string, error) { return description, nil },
	}
	for _, c := range candidates {
		raw, err := c()
		if err != nil {
			return appnotification.PaymentLabel{}, err
		}
		if name := appnotification.CleanName(raw); name != "" {
			label.Name = &name
			return label, nil
		}
	}
	empty := ""
	label.Name = &empty
	return label, nil
}

// lookupName answers "" for an unset or deleted reference, so the next
// naming source is tried.
func lookupName[T any](ctx context.Context, repo notificationNameRepo[T], id *vo.Id, name func(T) string) (string, error) {
	if id == nil {
		return "", nil
	}
	v, err := repo.GetByID(ctx, *id)
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return name(v), nil
}

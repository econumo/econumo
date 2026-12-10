package notification

import (
	"context"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type lowBalanceKind struct{ s *Service }

func (lowBalanceKind) lifetime(n *model.Notification) (time.Time, bool) {
	if n.ActivatedAt == nil {
		return time.Time{}, false
	}
	return n.ActivatedAt.Add(deliveryLifetime), true
}

// lowBalanceSnapshot is a warning's account re-projected right before its
// claim. It is read in its own snapshot because the claim transaction is
// READ COMMITTED on PostgreSQL: there the opening balance, the window and the
// templates would each see their own commits, and a payment redated between
// two reads could be counted twice or not at all.
type lowBalanceSnapshot struct {
	userID, accountID vo.Id
	key               identity
	view              recipientView
	uncovered         []Uncovered
	// projected says the account was projected; kind and limit are the ones
	// that projection used.
	projected bool
	kind      model.AccountKind
	limit     *vo.DecimalNumber
}

func (s *lowBalanceSnapshot) sameRule(a WatchedAccount) bool {
	if s.kind != a.Kind || (s.limit == nil) != (a.NegativeLimit == nil) {
		return false
	}
	return s.limit == nil || s.limit.Equals(*a.NegativeLimit)
}

func (k lowBalanceKind) snapshot(ctx context.Context, n *model.Notification, now time.Time) (any, error) {
	s := k.s
	view, inputs, err := s.readInputs(ctx, n.UserID, now, &n.AccountID)
	if err != nil {
		return nil, err
	}
	snap := &lowBalanceSnapshot{userID: n.UserID, accountID: n.AccountID, key: identityOf(n), view: view}
	if len(inputs) > 0 {
		snap.uncovered = Project(inputs[0])
		snap.projected, snap.kind = true, inputs[0].Kind
		if l := inputs[0].NegativeLimit; l != nil {
			limit := *l
			snap.limit = &limit
		}
	}
	return snap, nil
}

func (k lowBalanceKind) prepare(ctx context.Context, p preparing) (verdict, error) {
	s, n, dest, now, lifetime := k.s, p.n, p.dest, p.now, p.lifetime
	snap, _ := p.snap.(*lowBalanceSnapshot)
	// A rekey or a move committed after the snapshot: project again next time
	// rather than judge this row by another payment or account.
	if snap == nil || !snap.userID.Equal(n.UserID) || !snap.accountID.Equal(n.AccountID) || snap.key != identityOf(n) {
		return waitUntil(now), nil
	}
	current, err := s.eligibleAccount(ctx, n.UserID, n.AccountID)
	if err != nil {
		return verdict{}, err
	}
	// The account's kind or limit changed after the snapshot, which judged the
	// payment by the old rule either way: neither send nor resolve, and let
	// the next dispatch project afresh.
	if snap.projected && current != nil && !snap.sameRule(*current) {
		return waitUntil(now), nil
	}
	view := snap.view
	var found uncoveredOn
	uncovered := false
	for _, u := range snap.uncovered {
		if (identity{kind: u.Kind, id: u.ID, dueAtKey: u.DueAtKey}) == identityOf(n) {
			found, uncovered = uncoveredOn{account: n.AccountID, u: u}, true
			break
		}
	}
	// The snapshot closed before this transaction: the rule turned off, the
	// account hidden or its write access lost since then counts as covered,
	// as the snapshot itself would have read it.
	if uncovered && current == nil {
		found, uncovered = uncoveredOn{}, false
	}
	// The stored date can be stale: a payment redated from the past into the
	// future since the last reconciliation is judged by the fresh occurrence.
	date := n.PaymentDate
	if uncovered {
		date = &found.u.Date
	}
	if date == nil || date.Before(view.today) {
		return skipDelivery("past"), nil
	}
	if n.State != model.NotificationActive {
		return waitUntil(now.Add(parkRecheck)), nil
	}
	if !view.inWindow(now) {
		return waitUntil(nextWindowCheck(view, now)), nil
	}
	if decide(n, found, uncovered, now, view) == save {
		if err := s.repo.Save(ctx, n); err != nil {
			return verdict{}, err
		}
	}
	if !uncovered {
		return waitUntil(now.Add(parkRecheck)), nil
	}

	msg := Message{Lifetime: lifetime, Deadline: lifetime}
	if dest.Provider == model.ProviderWebPush {
		local := now.In(view.loc)
		if closes := time.Date(local.Year(), local.Month(), local.Day(), view.to, 0, 0, 0, view.loc); closes.Before(lifetime) {
			msg.Deadline = closes
		}
		if _, ok := pushTTL(now, msg.Deadline); !ok {
			return waitUntil(msg.Deadline), nil
		}
	}

	facts, err := s.messageFacts(ctx, n, view)
	if err != nil {
		return verdict{}, err
	}
	lang := s.language(ctx, n.UserID)
	if dest.Provider == model.ProviderWebPush {
		push := RenderPush(lang, facts, n.ID, n.AccountID, msg.Deadline)
		msg.Push = &push
	} else {
		inboxURL := s.inboxURL
		if !view.inbox {
			inboxURL = ""
		}
		msg.Text = RenderLowBalance(lang, facts, inboxURL)
	}
	return sendMessage(msg), nil
}

// eligibleAccount is readInputs' recipient check for one account: the
// account as currently watched by an active user with the rule on who can
// still write to it outside their hidden folders, nil otherwise.
func (s *Service) eligibleAccount(ctx context.Context, userID, accountID vo.Id) (*WatchedAccount, error) {
	active, err := s.users.IsActive(ctx, userID)
	if err != nil || !active {
		return nil, err
	}
	ns, err := s.users.NotifySettings(ctx, userID)
	if err != nil || !ns.LowBalance {
		return nil, err
	}
	watched, err := s.accounts.WatchedAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(watched, func(a WatchedAccount) bool { return a.ID.Equal(accountID) })
	if i < 0 {
		return nil, nil
	}
	return &watched[i], nil
}

func (s *Service) messageFacts(ctx context.Context, n *model.Notification, view recipientView) (MessageFacts, error) {
	account, _, err := s.accounts.AccountName(ctx, n.UserID, n.AccountID)
	if err != nil {
		return MessageFacts{}, err
	}
	currency, err := s.accounts.Currency(ctx, n.AccountID)
	if err != nil {
		return MessageFacts{}, err
	}
	recipe, hasRecipe, err := s.users.NumberFormat(ctx, n.UserID)
	if err != nil {
		return MessageFacts{}, err
	}
	var label PaymentLabel
	if n.PaymentKind == model.PaymentKindRecurring {
		label, err = s.recurring.TemplateName(ctx, n.UserID, n.PaymentID)
	} else {
		label, err = s.transactions.PaymentName(ctx, n.UserID, n.PaymentID)
	}
	if err != nil {
		return MessageFacts{}, err
	}
	f := MessageFacts{
		Account: account, Transfer: label.Kind == NameKindTransfer,
		Amount: *n.Amount, Needed: *n.Needed, CurrencyCode: currency.Code, FractionDigits: currency.FractionDigits,
		Symbol: currency.Symbol, Date: *n.PaymentDate, Today: view.today,
	}
	if hasRecipe {
		f.Recipe = &recipe
	}
	if label.Name != nil {
		f.Name = *label.Name
	}
	return f, nil
}

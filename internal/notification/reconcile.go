package notification

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	// A candidate must survive this long before it is shown or sent, so a
	// half-entered change (an expense before its matching transfer in) never
	// warns.
	candidateConfirmation = 4 * time.Minute
)

type identity struct {
	kind     model.PaymentKind
	id       vo.Id
	dueAtKey string
}

func identityOf(n *model.Notification) identity {
	return identity{kind: n.PaymentKind, id: n.PaymentID, dueAtKey: n.DueAtKey}
}

type uncoveredOn struct {
	account vo.Id
	u       Uncovered
}

// recipientView is one reconciliation's clock and rule for one warned user.
type recipientView struct {
	enabled bool
	inbox   bool
	from    int
	to      int
	loc     *time.Location
	today   time.Time
	until   time.Time
}

func (v recipientView) inWindow(now time.Time) bool {
	h := now.In(v.loc).Hour()
	return h >= v.from && h < v.to
}

// localDay returns today and the projection window end as calendar midnights
// in the repo's wall clock (UTC-typed, like spent_at), from the user's local
// date.
func localDay(now time.Time, loc *time.Location) (today, until time.Time) {
	y, m, d := now.In(loc).Date()
	today = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return today, today.AddDate(0, 0, model.NotifyLookAheadDays+1)
}

// localWallClock re-types a real instant (created_at) as the user's local
// wall clock, so "created before today" means an earlier user-local date.
func localWallClock(t time.Time, loc *time.Location) time.Time {
	w := t.In(loc)
	return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), w.Nanosecond(), time.UTC)
}

// UsersToReconcile lists the active users who can write to a live account and
// keep warnings on (each is warned on their own) plus every user still holding candidate or
// active rows, so rows that became ineligible (a share revoked or made
// read-only, an account hidden) get resolved too.
func (s *Service) UsersToReconcile(ctx context.Context) ([]vo.Id, error) {
	writers, err := s.users.UsersToReconcile(ctx)
	if err != nil {
		return nil, err
	}
	open, err := s.repo.UsersWithOpenLowBalance(ctx)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(writers)
	seen := make(map[string]bool, len(writers))
	for _, id := range writers {
		seen[id.String()] = true
	}
	for _, id := range open {
		if !seen[id.String()] {
			seen[id.String()] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// errRecipientGone wraps the not-found of the recipient's first read.
var errRecipientGone = errors.New("notification: recipient gone")

// ReconcileUser reads the user's inputs in one snapshot, projects every
// watched account, then applies the transitions in one write transaction
// that starts with fence.
func (s *Service) ReconcileUser(ctx context.Context, userID vo.Id, now time.Time, fence func(ctx context.Context) error) error {
	var view recipientView
	var inputs []ProjectionInput
	var snapshotRows []*model.Notification
	err := s.tx.WithReadSnapshot(ctx, func(ctx context.Context) error {
		var rerr error
		view, inputs, rerr = s.readInputs(ctx, userID, now, nil)
		if rerr != nil {
			return rerr
		}
		snapshotRows, rerr = s.repo.ListLowBalance(ctx, userID)
		return rerr
	})
	if errors.Is(err, errRecipientGone) {
		// Wiped after the worker listed it: nothing left to reconcile.
		slog.Debug("notification reconcile skipped: user gone", "user_id", userID.String())
		return nil
	}
	if err != nil {
		return err
	}
	rowsAtRead := make(map[string]identity, len(snapshotRows))
	for _, r := range snapshotRows {
		rowsAtRead[r.ID.String()] = identityOf(r)
	}

	found := map[identity]uncoveredOn{}
	var order []identity
	for _, in := range inputs {
		for _, u := range Project(in) {
			key := identity{kind: u.Kind, id: u.ID, dueAtKey: u.DueAtKey}
			if _, dup := found[key]; dup {
				continue
			}
			found[key] = uncoveredOn{account: in.AccountID, u: u}
			order = append(order, key)
		}
	}

	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := fence(ctx); err != nil {
			return err
		}
		return s.apply(ctx, userID, now, view, found, order, rowsAtRead)
	})
}

// ProjectAccount re-projects one account from a fresh read. It answers
// nothing when the rule is off or the account is no longer watched.
func (s *Service) ProjectAccount(ctx context.Context, userID vo.Id, accountID vo.Id, now time.Time) ([]Uncovered, error) {
	var inputs []ProjectionInput
	err := s.tx.WithReadSnapshot(ctx, func(ctx context.Context) error {
		var rerr error
		_, inputs, rerr = s.readInputs(ctx, userID, now, &accountID)
		return rerr
	})
	if err != nil || len(inputs) == 0 {
		return nil, err
	}
	return Project(inputs[0]), nil
}

// readInputs reads the user's rule, clock and, while the rule is on, one
// ProjectionInput per watched account (only the given one when set).
func (s *Service) readInputs(ctx context.Context, userID vo.Id, now time.Time, only *vo.Id) (recipientView, []ProjectionInput, error) {
	active, err := s.users.IsActive(ctx, userID)
	if err != nil {
		var nf *errs.NotFoundError
		if errors.As(err, &nf) {
			return recipientView{}, nil, fmt.Errorf("%w: %w", errRecipientGone, err)
		}
		return recipientView{}, nil, err
	}
	ns, err := s.users.NotifySettings(ctx, userID)
	if err != nil {
		return recipientView{}, nil, err
	}
	loc, err := s.users.Location(ctx, userID)
	if err != nil {
		return recipientView{}, nil, err
	}
	today, until := localDay(now, loc)
	view := recipientView{enabled: ns.LowBalance && active, inbox: ns.Inbox, from: ns.From, to: ns.To, loc: loc, today: today, until: until}
	if !view.enabled {
		return view, nil, nil
	}

	watched, err := s.accounts.WatchedAccounts(ctx, userID)
	if err != nil {
		return view, nil, err
	}
	var inputs []ProjectionInput
	for _, a := range watched {
		if only != nil && !a.ID.Equal(*only) {
			continue
		}
		in, due, err := s.readAccount(ctx, a, view)
		if err != nil {
			return view, nil, err
		}
		if due {
			inputs = append(inputs, in)
		}
	}
	return view, inputs, nil
}

// readAccount answers false, without the full-history balance sum, when
// nothing leaves the account in the window: such an account cannot have an
// uncovered payment.
func (s *Service) readAccount(ctx context.Context, a WatchedAccount, view recipientView) (ProjectionInput, bool, error) {
	accountID := a.ID
	txs, err := s.transactions.InWindow(ctx, accountID, view.today, view.until)
	if err != nil {
		return ProjectionInput{}, false, err
	}
	for i := range txs {
		txs[i].CreatedAt = localWallClock(txs[i].CreatedAt, view.loc)
	}
	templates, err := s.recurring.OutgoingTemplates(ctx, accountID)
	if err != nil {
		return ProjectionInput{}, false, err
	}
	in := ProjectionInput{
		Kind: a.Kind, NegativeLimit: a.NegativeLimit,
		Today: view.today, Until: view.until,
		Real: txs, Templates: templates, AccountID: accountID,
	}
	if !slices.ContainsFunc(projectEvents(in), func(e ProjectedEvent) bool { return e.Delta.IsNegative() }) {
		return ProjectionInput{}, false, nil
	}
	in.Opening, err = s.accounts.OpeningBalance(ctx, accountID, view.today)
	if err != nil {
		return ProjectionInput{}, false, err
	}
	return in, true, nil
}

type transition int

const (
	keep transition = iota
	save
	promote
	deleteCandidate
)

// decide applies the reconciliation rules to n in place and says what to
// write. found is the payment's current projection when it is uncovered.
func decide(n *model.Notification, found uncoveredOn, uncovered bool, now time.Time, view recipientView) transition {
	switch n.State {
	case model.NotificationCandidate:
		if !uncovered {
			return deleteCandidate
		}
		changed := setFacts(n, found, now)
		if view.inWindow(now) && now.Sub(n.FirstSeenAt) >= candidateConfirmation {
			n.State = model.NotificationActive
			if n.ActivatedAt == nil {
				activated := now
				n.ActivatedAt = &activated
			}
			n.UpdatedAt = now
			return promote
		}
		if changed {
			return save
		}
	case model.NotificationActive:
		if !uncovered {
			resolved := now
			n.State, n.ResolvedAt, n.UpdatedAt = model.NotificationResolved, &resolved, now
			return save
		}
		if setFacts(n, found, now) {
			return save
		}
	case model.NotificationResolved:
		if uncovered {
			setFacts(n, found, now)
			n.State, n.ResolvedAt, n.UpdatedAt = model.NotificationActive, nil, now
			return save
		}
	}
	return keep
}

func setFacts(n *model.Notification, found uncoveredOn, now time.Time) bool {
	u := found.u
	same := n.AccountID.Equal(found.account) &&
		n.PaymentDate != nil && n.PaymentDate.Equal(u.Date) &&
		n.Amount != nil && n.Amount.Equals(u.Amount) &&
		n.Needed != nil && n.Needed.Equals(u.Needed)
	if same {
		return false
	}
	date, amount, needed := u.Date, u.Amount, u.Needed
	n.AccountID, n.PaymentDate, n.Amount, n.Needed, n.UpdatedAt = found.account, &date, &amount, &needed, now
	return true
}

// apply runs inside the fenced write transaction. It plans from the unlocked
// listing, share-locks the recipient's users row and the accounts the plan
// writes on (lockScope), and only then locks each planned row, re-reads it
// and decides again: SaveLowBalance rewrites every column, so a dismiss or a posting
// rekey committed since the list must not be overwritten, and a row whose
// locked state needs an account outside the locked set is left for the next
// pass. Nothing is locked when the plan is empty.
func (s *Service) apply(ctx context.Context, userID vo.Id, now time.Time, view recipientView, found map[identity]uncoveredOn, order []identity, rowsAtRead map[string]identity) error {
	rows, err := s.repo.ListLowBalance(ctx, userID)
	if err != nil {
		return err
	}
	seen := map[identity]bool{}
	var planned []*model.Notification
	var accounts []vo.Id
	for _, listed := range rows {
		seen[identityOf(listed)] = true
		if was, ok := rowsAtRead[listed.ID.String()]; ok && was != identityOf(listed) {
			// Rekeyed since the projection was read: it knows nothing of the
			// new identity, and the old one must not get a fresh candidate.
			seen[was] = true
			continue
		}
		accountID := listed.AccountID
		f, ok := found[identityOf(listed)]
		if decide(listed, f, ok, now, view) == keep {
			continue
		}
		planned = append(planned, listed)
		accounts = append(accounts, accountID)
		if ok {
			accounts = append(accounts, f.account)
		}
	}
	var inserts []identity
	for _, key := range order {
		if !seen[key] {
			inserts = append(inserts, key)
			accounts = append(accounts, found[key].account)
		}
	}
	if len(planned) == 0 && len(inserts) == 0 {
		return nil
	}
	locked, err := s.lockScope(ctx, userID, accounts)
	if err != nil || locked == nil {
		return err
	}

	rekeyed := map[identity]bool{}
	for _, listed := range planned {
		if err := s.repo.LockRow(ctx, listed.ID); err != nil {
			return err
		}
		n, err := s.repo.Get(ctx, listed.ID)
		var nf *errs.NotFoundError
		if errors.As(err, &nf) {
			continue
		}
		if err != nil {
			return err
		}
		if identityOf(n) != identityOf(listed) {
			rekeyed[identityOf(n)] = true
			continue
		}
		f, ok := found[identityOf(n)]
		if !locked[n.AccountID.String()] || (ok && !locked[f.account.String()]) {
			continue
		}
		switch decide(n, f, ok, now, view) {
		case deleteCandidate:
			err = s.repo.DeleteLowBalanceCandidate(ctx, n.ID)
		case save:
			err = s.repo.SaveLowBalance(ctx, n)
		case promote:
			if err = s.repo.SaveLowBalance(ctx, n); err == nil {
				err = s.createDeliveries(ctx, n, now)
			}
		}
		if err != nil {
			return err
		}
	}

	for _, key := range inserts {
		f := found[key]
		if rekeyed[key] || !locked[f.account.String()] {
			continue
		}
		date, amount, needed := f.u.Date, f.u.Amount, f.u.Needed
		if err := s.repo.InsertLowBalance(ctx, &model.Notification{
			ID: vo.NewId(), UserID: userID, AccountID: f.account,
			Kind: model.NotificationKindLowBalance, State: model.NotificationCandidate,
			PaymentKind: key.kind, PaymentID: key.id, DueAtKey: key.dueAtKey,
			PaymentDate: &date, Amount: &amount, Needed: &needed,
			FirstSeenAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
	}
	return nil
}

// lockScope share-locks the recipient's users row, then the planned writes'
// accounts in id order, before any notification row. A wipe holds these rows
// FOR UPDATE from before it deletes warnings until it commits, so the write
// waits for it and then skips what is gone; locking a warning first would
// deadlock with the wipe. It answers the accounts that still exist (only those
// may be written on), nil when the recipient is gone.
func (s *Service) lockScope(ctx context.Context, userID vo.Id, accounts []vo.Id) (map[string]bool, error) {
	ok, err := s.repo.ShareLockRecipient(ctx, userID)
	if err != nil || !ok {
		return nil, err
	}
	return s.repo.ShareLockAccounts(ctx, accounts)
}

// createDeliveries binds a delivery to each destination the user holds of
// every offered provider at promotion, whatever sender instance it was
// verified with: the dispatcher checks the instance at claim time, so a bot
// still unknown at startup never drops a warning.
func (s *Service) createDeliveries(ctx context.Context, n *model.Notification, now time.Time) error {
	providers := s.Providers()
	if len(providers) == 0 {
		return nil
	}
	refs, err := s.destinations.DestinationRefs(ctx, n.UserID, providers)
	if err != nil {
		return err
	}
	for _, d := range refs {
		if err := s.repo.InsertDelivery(ctx, model.Delivery{
			NotificationID: n.ID, DestinationID: d.ID, Provider: d.Provider,
			Status: model.DeliveryPending, NextAttemptAt: now,
		}); err != nil {
			return err
		}
	}
	return nil
}

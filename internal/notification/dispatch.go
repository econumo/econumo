package notification

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	dispatchBatch    = 50
	claimDuration    = 2 * time.Minute
	deliveryLifetime = 24 * time.Hour
	// A parked delivery is looked at again this often, so the rows parked at
	// the head of the due list never starve the others.
	parkRecheck = time.Minute
	// A delivery waiting for the window is looked at again at least this
	// often, so an earlier range start takes effect.
	windowRecheck       = time.Hour
	outcomeWriteTimeout = 5 * time.Second
)

var sendBackoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// outcome is a send result still to be written. A message that was handed to
// Telegram is never sent again, so a failed write is kept and retried.
type outcome struct {
	d       model.Delivery
	userID  vo.Id
	blocked bool
}

type unrecordedOutcomes struct {
	mu   sync.Mutex
	list []outcome
}

type sendJob struct {
	d   model.Delivery
	r   Recipient
	msg Message
}

// DispatchOnce sends the deliveries due at now, each claimed right before its
// send in a transaction that starts with fence and re-checks the warning
// against a projection read just before, at the clock's current time.
func (s *Service) DispatchOnce(ctx context.Context, now time.Time, fence func(context.Context) error) error {
	sender := s.senders[s.provider]
	if sender == nil {
		return nil
	}
	instance, known := sender.SenderInstance()
	if !known {
		return ErrBotUnknown
	}
	if err := s.retryOutcomes(ctx, fence); err != nil {
		return err
	}
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := fence(ctx); err != nil {
			return err
		}
		return s.repo.ExpireClaims(ctx, now)
	})
	if err != nil {
		return err
	}
	due, err := s.repo.DueDeliveries(ctx, sender.Provider(), now, dispatchBatch)
	if err != nil {
		return err
	}
	for _, d := range due {
		if err := ctx.Err(); err != nil {
			return err
		}
		stop, err := s.dispatchOne(ctx, sender, instance, d, s.timeNow(now), fence)
		if errors.Is(err, ErrLeaseLost) || ctx.Err() != nil {
			return err
		}
		if err != nil {
			slog.Warn("notification delivery failed", "notification_id", d.NotificationID.String(), "err_type", dispatchErrType(err))
		}
		if stop {
			break
		}
	}
	return nil
}

// timeNow is the clock's current time; a batch takes long enough (one send
// can take 15 s) that the window, lifetime and claim are judged per delivery.
func (s *Service) timeNow(fallback time.Time) time.Time {
	if s.clock == nil {
		return fallback
	}
	return s.clock.Now()
}

// dispatchOne claims, sends and records one delivery at now. stop is true
// after a result that says the next send would fail too (rate limit,
// network or a send that timed out).
func (s *Service) dispatchOne(ctx context.Context, sender Sender, instance string, d model.Delivery, now time.Time, fence func(context.Context) error) (stop bool, err error) {
	claimID := vo.NewId().String()
	var job *sendJob
	snap, err := s.readDispatchSnapshot(ctx, d.NotificationID, now)
	if err == nil {
		err = s.tx.WithTx(ctx, func(ctx context.Context) error {
			if err := fence(ctx); err != nil {
				return err
			}
			ok, err := s.repo.ClaimDelivery(ctx, d.NotificationID, d.DestinationID, claimID, now, now.Add(claimDuration))
			if err != nil || !ok {
				return err
			}
			d.ClaimID = claimID
			job, err = s.prepare(ctx, d, instance, now, snap)
			return err
		})
	}
	if err != nil && !errors.Is(err, ErrLeaseLost) && ctx.Err() == nil {
		if derr := s.deferFailing(ctx, d, now, fence); derr != nil {
			return false, errors.Join(err, derr)
		}
	}
	if err != nil || job == nil {
		return false, err
	}

	sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	sendErr := sender.Send(sendCtx, job.r, job.msg)
	cancel()
	now = s.timeNow(now)

	o := outcome{d: job.d, userID: job.r.UserID}
	o.d.Attempts++
	var retryAfter *telegram.RetryAfterError
	switch {
	case sendErr == nil:
		sentAt := now
		o.d.Status, o.d.SentAt, o.d.ErrorKind = model.DeliverySent, &sentAt, ""
	case errors.Is(sendErr, telegram.ErrBlocked):
		o.d.Status, o.d.ErrorKind, o.blocked = model.DeliveryFailed, "blocked", true
	case errors.Is(sendErr, telegram.ErrPermanent):
		o.d.Status, o.d.ErrorKind = model.DeliveryFailed, "permanent"
	case errors.As(sendErr, &retryAfter), errors.Is(sendErr, telegram.ErrTemporary):
		wait := sendBackoff[min(o.d.Attempts, len(sendBackoff))-1]
		if retryAfter != nil && retryAfter.After > wait {
			wait = retryAfter.After
		}
		o.d.Status, o.d.ErrorKind, o.d.NextAttemptAt = model.DeliveryPending, "temporary", now.Add(wait)
		stop = true
	default:
		o.d.Status, o.d.ErrorKind = model.DeliveryUnknown, "unknown"
		stop = true
	}
	if sendErr != nil {
		slog.Warn("notification send failed", "notification_id", o.d.NotificationID.String(), "user_id", o.userID.String(), "err_type", telegramErrType(sendErr))
	}

	// Detached so a shutdown during the send still records it: a row left
	// `sending` becomes unknown after the restart and is never sent.
	writeCtx, cancelWrite := context.WithTimeout(context.WithoutCancel(ctx), outcomeWriteTimeout)
	err = s.recordOutcome(writeCtx, o, fence)
	cancelWrite()
	if err != nil {
		s.unrecorded.mu.Lock()
		s.unrecorded.list = append(s.unrecorded.list, o)
		s.unrecorded.mu.Unlock()
		return stop, err
	}
	return stop, nil
}

// deferFailing moves a delivery whose checks failed (the claim transaction
// rolled back) to a later attempt, so a row that keeps failing cannot hold
// the head of the due list.
func (s *Service) deferFailing(ctx context.Context, d model.Delivery, now time.Time, fence func(context.Context) error) error {
	claimID := vo.NewId().String()
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := fence(ctx); err != nil {
			return err
		}
		ok, err := s.repo.ClaimDelivery(ctx, d.NotificationID, d.DestinationID, claimID, now, now.Add(claimDuration))
		if err != nil || !ok {
			return err
		}
		d.ClaimID, d.Status, d.ErrorKind = claimID, model.DeliveryPending, "prepare"
		d.Attempts++
		d.NextAttemptAt = now.Add(sendBackoff[min(d.Attempts, len(sendBackoff))-1])
		return s.repo.FinishDelivery(ctx, d)
	})
}

// dispatchSnapshot is a warning's account re-projected right before its
// claim. It is read in its own snapshot because the claim transaction is
// READ COMMITTED on PostgreSQL: there the opening balance, the window and the
// templates would each see their own commits, and a payment redated between
// two reads could be counted twice or not at all.
type dispatchSnapshot struct {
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

func (s *dispatchSnapshot) sameRule(a WatchedAccount) bool {
	if s.kind != a.Kind || (s.limit == nil) != (a.NegativeLimit == nil) {
		return false
	}
	return s.limit == nil || s.limit.Equals(*a.NegativeLimit)
}

// readDispatchSnapshot answers nil when the warning is gone.
func (s *Service) readDispatchSnapshot(ctx context.Context, id vo.Id, now time.Time) (*dispatchSnapshot, error) {
	var snap *dispatchSnapshot
	err := s.tx.WithReadSnapshot(ctx, func(ctx context.Context) error {
		n, err := s.repo.Get(ctx, id)
		var nf *errs.NotFoundError
		if errors.As(err, &nf) {
			return nil
		}
		if err != nil {
			return err
		}
		view, inputs, err := s.readInputs(ctx, n.UserID, now, &n.AccountID)
		if err != nil {
			return err
		}
		snap = &dispatchSnapshot{userID: n.UserID, accountID: n.AccountID, key: identityOf(n), view: view}
		if len(inputs) > 0 {
			snap.uncovered = Project(inputs[0])
			snap.projected, snap.kind = true, inputs[0].Kind
			if l := inputs[0].NegativeLimit; l != nil {
				limit := *l
				snap.limit = &limit
			}
		}
		return nil
	})
	return snap, err
}

// prepare runs inside the claim transaction. It settles a delivery that must
// not be sent now and returns nil, or returns the message to send. The
// projection comes from snap; the row, its destination and the window are
// checked here, under the row lock.
func (s *Service) prepare(ctx context.Context, d model.Delivery, instance string, now time.Time, snap *dispatchSnapshot) (*sendJob, error) {
	settle := func(status model.DeliveryStatus, next time.Time, errorKind string) (*sendJob, error) {
		d.Status, d.NextAttemptAt = status, next
		if errorKind != "" {
			d.ErrorKind = errorKind
		}
		return nil, s.repo.FinishDelivery(ctx, d)
	}
	skip := func(reason string) (*sendJob, error) { return settle(model.DeliverySkipped, d.NextAttemptAt, reason) }
	wait := func(next time.Time) (*sendJob, error) { return settle(model.DeliveryPending, next, "") }

	if err := s.repo.LockRow(ctx, d.NotificationID); err != nil {
		return nil, err
	}
	n, err := s.repo.Get(ctx, d.NotificationID)
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return skip("gone")
	}
	if err != nil {
		return nil, err
	}
	if n.State == model.NotificationDismissed {
		return skip("dismissed")
	}
	if n.ActivatedAt == nil || !now.Before(n.ActivatedAt.Add(deliveryLifetime)) {
		return skip("expired")
	}
	// the exact destination the delivery was bound to, never the user's
	// current one: a reconnect makes a new destination
	dest, err := s.destinations.Destination(ctx, d.DestinationID)
	if err != nil {
		return nil, err
	}
	if dest == nil || !dest.UserID.Equal(n.UserID) || dest.Provider != d.Provider || dest.SenderInstanceID != instance {
		return skip("destination")
	}
	// A rekey or a move committed after the snapshot: project again next time
	// rather than judge this row by another payment or account.
	if snap == nil || !snap.userID.Equal(n.UserID) || !snap.accountID.Equal(n.AccountID) || snap.key != identityOf(n) {
		return wait(now)
	}
	current, err := s.eligibleAccount(ctx, n.UserID, n.AccountID)
	if err != nil {
		return nil, err
	}
	// The account's kind or limit changed after the snapshot, which judged the
	// payment by the old rule either way: neither send nor resolve, and let
	// the next dispatch project afresh.
	if snap.projected && current != nil && !snap.sameRule(*current) {
		return wait(now)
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
		return skip("past")
	}
	if n.State != model.NotificationActive {
		return wait(now.Add(parkRecheck))
	}
	if !view.inWindow(now) {
		return wait(nextWindowCheck(view, now))
	}
	if decide(n, found, uncovered, now, view) == save {
		if err := s.repo.Save(ctx, n); err != nil {
			return nil, err
		}
	}
	if !uncovered {
		return wait(now.Add(parkRecheck))
	}

	facts, err := s.messageFacts(ctx, n, view)
	if err != nil {
		return nil, err
	}
	inboxURL := s.inboxURL
	if !view.inbox {
		inboxURL = ""
	}
	text := RenderLowBalance(s.language(ctx, n.UserID), facts, inboxURL)
	return &sendJob{
		d: d,
		r: Recipient{
			UserID: n.UserID, DestinationID: dest.ID, Provider: dest.Provider,
			Address: dest.Address, SenderInstanceID: dest.SenderInstanceID,
		},
		msg: Message{Text: text},
	}, nil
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
	code, digits, err := s.accounts.Currency(ctx, n.AccountID)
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
		Amount: *n.Amount, Needed: *n.Needed, CurrencyCode: code, FractionDigits: digits,
		Date: *n.PaymentDate, Today: view.today,
	}
	if label.Name != nil {
		f.Name = *label.Name
	}
	return f, nil
}

// nextWindowCheck is when a delivery outside the window is looked at again:
// the next window start, or sooner.
func nextWindowCheck(view recipientView, now time.Time) time.Time {
	local := now.In(view.loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), view.from, 0, 0, 0, view.loc)
	if !local.Before(start) {
		start = time.Date(local.Year(), local.Month(), local.Day()+1, view.from, 0, 0, 0, view.loc)
	}
	if start.Sub(now) > windowRecheck {
		return now.Add(windowRecheck)
	}
	return start
}

// recordOutcome writes a send result fenced by the delivery's claim. A 403
// removes only the destination the delivery was bound to, if it still
// exists.
func (s *Service) recordOutcome(ctx context.Context, o outcome, fence func(context.Context) error) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := fence(ctx); err != nil {
			return err
		}
		err := s.repo.FinishDelivery(ctx, o.d)
		if errors.Is(err, ErrClaimLost) {
			slog.Warn("notification delivery claim lost", "notification_id", o.d.NotificationID.String(), "user_id", o.userID.String())
		} else if err != nil {
			return err
		}
		if !o.blocked {
			return nil
		}
		dest, err := s.destinations.Destination(ctx, o.d.DestinationID)
		if err != nil || dest == nil || !dest.UserID.Equal(o.userID) {
			return err
		}
		return s.destinations.RemoveDestination(ctx, dest.ID)
	})
}

// retryOutcomes writes the results whose first write failed. They stay in
// memory until written; the message is never sent again.
func (s *Service) retryOutcomes(ctx context.Context, fence func(context.Context) error) error {
	s.unrecorded.mu.Lock()
	defer s.unrecorded.mu.Unlock()
	var kept []outcome
	var firstErr error
	for _, o := range s.unrecorded.list {
		if err := s.recordOutcome(ctx, o, fence); err != nil {
			kept = append(kept, o)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	s.unrecorded.list = kept
	if errors.Is(firstErr, ErrLeaseLost) || ctx.Err() != nil {
		return firstErr
	}
	if firstErr != nil {
		slog.Warn("notification outcome write failed", "err_type", dispatchErrType(firstErr))
	}
	return nil
}

func dispatchErrType(err error) string {
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return "not_found"
	}
	return fmt.Sprintf("%T", err)
}

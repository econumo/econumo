package notification

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/infra/webpush"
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
	// A push device refused by its push service this many times in a row
	// needs repair and is not sent to.
	pushRepairFailures = 3
)

var sendBackoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// effect is what an outcome changes on its destination, besides the
// delivery row.
type effect int

const (
	effectNone effect = iota
	effectRemove
	effectMarkExpired
	effectBumpFailures
	effectResetFailures
)

// outcome is a send result still to be written. A message that was handed to
// the provider is never sent again, so a failed write is kept and retried.
// generation is the lease generation the send ran under.
type outcome struct {
	d          model.Delivery
	userID     vo.Id
	effect     effect
	generation int64
}

type unrecordedOutcomes struct {
	mu   sync.Mutex
	list []outcome
}

func (q *unrecordedOutcomes) add(o outcome) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.list = append(q.list, o)
}

// holds is whether an outcome for the destination is still to be written.
func (q *unrecordedOutcomes) holds(destinationID vo.Id) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.ContainsFunc(q.list, func(o outcome) bool { return o.d.DestinationID.Equal(destinationID) })
}

type sendJob struct {
	d   model.Delivery
	r   Recipient
	msg Message
}

// DispatchOnce sends provider's deliveries due at now, each claimed right
// before its send in a transaction that starts with the lease fence and
// re-checks the warning against a projection read just before, at the
// clock's current time.
func (s *Service) DispatchOnce(ctx context.Context, provider string, now time.Time, lease LeaseHold) error {
	sender := s.senders[provider]
	if sender == nil {
		return nil
	}
	instance, known := sender.SenderInstance()
	if !known {
		return ErrBotUnknown
	}
	if err := s.retryOutcomes(ctx, lease); err != nil {
		return err
	}
	due, err := s.repo.DueDeliveries(ctx, provider, now, dispatchBatch)
	if err != nil {
		return err
	}
	// Telegram has one API host, so a failure that says the next send would
	// fail too stops the batch. Web push spans many push services that fail
	// on their own: the other rows of the failing service are held for a short
	// service-level interval, so they leave the head of the due list and the
	// other services' rows behind them get into the next batch.
	var stopped map[string]time.Time
	for _, d := range due {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(stopped) > 0 {
			held, err := s.holdForStoppedService(ctx, d, stopped, s.timeNow(now), lease)
			if errors.Is(err, ErrLeaseLost) || ctx.Err() != nil {
				return err
			}
			if err != nil {
				slog.Warn("notification delivery failed", "notification_id", d.NotificationID.String(), "err_type", dispatchErrType(err))
			}
			if held || err != nil {
				continue
			}
		}
		stopUntil, address, err := s.dispatchOne(ctx, sender, instance, d, s.timeNow(now), lease)
		if errors.Is(err, ErrLeaseLost) || ctx.Err() != nil {
			return err
		}
		if err != nil {
			slog.Warn("notification delivery failed", "notification_id", d.NotificationID.String(), "err_type", dispatchErrType(err))
		}
		if stopUntil.IsZero() {
			continue
		}
		if provider != model.ProviderWebPush {
			break
		}
		if stopped == nil {
			stopped = map[string]time.Time{}
		}
		stopped[pushService(address)] = stopUntil
	}
	return nil
}

// holdForStoppedService holds d when it goes to a push service that already
// failed in this batch.
func (s *Service) holdForStoppedService(ctx context.Context, d model.Delivery, stopped map[string]time.Time, now time.Time, lease LeaseHold) (bool, error) {
	dest, err := s.destinations.Destination(ctx, d.DestinationID)
	if err != nil || dest == nil {
		return false, err
	}
	until, ok := stopped[pushService(dest.Address)]
	if !ok {
		return false, nil
	}
	return true, s.hold(ctx, d, now, until, lease)
}

// hold moves a delivery off the head of the due list to until without a send
// or a counted attempt. The wait is another row's, so it never ends this row:
// a hold past the row's lifetime stops at the lifetime end, where prepare
// ends it on its own turn.
func (s *Service) hold(ctx context.Context, d model.Delivery, now, until time.Time, lease LeaseHold) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := lease.Fence(ctx); err != nil {
			return err
		}
		n, err := s.repo.Get(ctx, d.NotificationID)
		var nf *errs.NotFoundError
		if err != nil && !errors.As(err, &nf) {
			return err
		}
		if err == nil {
			if end, ok := s.lifetimeOf(n); ok {
				until = minTime(until, end)
			}
		}
		return s.repo.HoldDelivery(ctx, d.NotificationID, d.DestinationID, now, until)
	})
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// serviceHold is how long a push service's other rows wait after one of its
// rows failed: the failing row's own backoff or Retry-After is that
// subscription's, so the service gets the first backoff, or a shorter
// Retry-After.
func serviceHold(retryAfter time.Duration) time.Duration {
	if retryAfter > 0 && retryAfter < sendBackoff[0] {
		return retryAfter
	}
	return sendBackoff[0]
}

// pushService is the push service an endpoint belongs to; an endpoint
// without an origin stands for itself.
func pushService(address string) string {
	if a := webpush.Audience(address); a != "" {
		return a
	}
	return address
}

// timeNow is the clock's current time; a batch takes long enough (one send
// can take 15 s) that the window, lifetime and claim are judged per delivery.
func (s *Service) timeNow(fallback time.Time) time.Time {
	if s.clock == nil {
		return fallback
	}
	return s.clock.Now()
}

// dispatchOne claims, sends and records one delivery at now. stopUntil is
// set after a result that says the next send to address would fail too (rate
// limit, network or a send that timed out): until when the other rows of
// that service wait.
func (s *Service) dispatchOne(ctx context.Context, sender Sender, instance string, d model.Delivery, now time.Time, lease LeaseHold) (stopUntil time.Time, address string, err error) {
	// Read before the claim transaction: the queue's lock is held across
	// fenced writes, so taking it inside one could deadlock on the lease row.
	if s.unrecorded.holds(d.DestinationID) {
		return time.Time{}, "", s.park(ctx, d, now, lease)
	}
	claimID := vo.NewId().String()
	var job *sendJob
	snap, err := s.readDispatchSnapshot(ctx, d.NotificationID, now)
	if err == nil {
		err = s.tx.WithTx(ctx, func(ctx context.Context) error {
			if err := lease.Fence(ctx); err != nil {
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
		if derr := s.deferFailing(ctx, d, now, lease); derr != nil {
			return time.Time{}, "", errors.Join(err, derr)
		}
	}
	if err != nil || job == nil {
		return time.Time{}, "", err
	}

	sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	sendErr := sender.Send(sendCtx, job.r, job.msg)
	cancel()
	now = s.timeNow(now)

	o := outcome{d: job.d, userID: job.r.UserID, generation: lease.Generation}
	o.d.Attempts++
	var retryAfter SendRetryAfter
	warn := sendErr != nil
	switch {
	case sendErr == nil:
		sentAt := now
		o.d.Status, o.d.SentAt, o.d.ErrorKind = model.DeliverySent, &sentAt, ""
		if job.r.Provider == model.ProviderWebPush {
			o.effect = effectResetFailures
		}
	case errors.As(sendErr, &retryAfter):
		retryLater(&o, job.msg, now, retryAfter.After)
		stopUntil = now.Add(serviceHold(retryAfter.After))
	case errors.Is(sendErr, ErrSendNotAttempted):
		o.d.Attempts--
		o.d.Status, o.d.NextAttemptAt, o.d.ErrorKind = model.DeliveryPending, job.msg.Deadline, ""
		warn = false
	case errors.Is(sendErr, ErrSendForbidden):
		o.d.Status, o.d.ErrorKind, o.effect = model.DeliveryFailed, "permanent", effectBumpFailures
	case errors.Is(sendErr, ErrSendGone):
		o.d.Status, o.d.ErrorKind, o.effect = model.DeliveryFailed, "blocked", effectRemove
		if job.r.Provider == model.ProviderWebPush {
			o.effect = effectMarkExpired
		}
	case errors.Is(sendErr, ErrSendPermanent):
		o.d.Status, o.d.ErrorKind = model.DeliveryFailed, "permanent"
	case errors.Is(sendErr, ErrSendTemporary):
		retryLater(&o, job.msg, now, 0)
		stopUntil = now.Add(serviceHold(0))
	default:
		o.d.Status, o.d.ErrorKind = model.DeliveryUnknown, "unknown"
		stopUntil = now.Add(serviceHold(0))
	}
	if warn {
		logSendFailure(o, job.r, sendErr)
	}

	// Detached so a shutdown during the send still records it: a row left
	// `sending` becomes unknown after the restart and is never sent.
	writeCtx, cancelWrite := context.WithTimeout(context.WithoutCancel(ctx), outcomeWriteTimeout)
	err = s.recordOutcome(writeCtx, o, lease)
	cancelWrite()
	if err != nil {
		s.unrecorded.add(o)
		return stopUntil, job.r.Address, err
	}
	return stopUntil, job.r.Address, nil
}

// retryLater backs a temporary failure off, or gives up on a delivery whose
// next attempt would come too late to be worth sending.
func retryLater(o *outcome, msg Message, now time.Time, after time.Duration) {
	wait := max(sendBackoff[min(o.d.Attempts, len(sendBackoff))-1], after)
	if !now.Add(wait).Before(msg.Lifetime) {
		o.d.Status, o.d.ErrorKind = model.DeliverySkipped, "expired"
		return
	}
	o.d.Status, o.d.ErrorKind, o.d.NextAttemptAt = model.DeliveryPending, "temporary", now.Add(wait)
}

func logSendFailure(o outcome, r Recipient, err error) {
	if r.Provider == model.ProviderTelegram {
		slog.Warn("notification send failed", "notification_id", o.d.NotificationID.String(), "user_id", o.userID.String(), "err_type", telegramErrType(err))
		return
	}
	attrs := []any{"destination_id", r.DestinationID.String(), "err_type", sendErrType(err)}
	var status SendStatus
	if errors.As(err, &status) {
		attrs = append(attrs, "http_status", status.HTTPStatus())
	}
	slog.Warn("notification send failed", attrs...)
}

func sendErrType(err error) string {
	for _, c := range []struct {
		target error
		name   string
	}{
		{ErrSendForbidden, "forbidden"},
		{ErrSendGone, "gone"},
		{ErrSendPermanent, "permanent"},
		{ErrSendTemporary, "temporary"},
	} {
		if errors.Is(err, c.target) {
			return c.name
		}
	}
	return "unknown"
}

// park moves a delivery whose destination still has an unwritten outcome
// off the head of the due list without a send, so that outcome's effect
// lands first and the rows behind it are not held up. A row past its
// lifetime is skipped instead, so an outcome that never gets written does
// not keep it parked for good.
func (s *Service) park(ctx context.Context, d model.Delivery, now time.Time, lease LeaseHold) error {
	claimID := vo.NewId().String()
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := lease.Fence(ctx); err != nil {
			return err
		}
		ok, err := s.repo.ClaimDelivery(ctx, d.NotificationID, d.DestinationID, claimID, now, now.Add(claimDuration))
		if err != nil || !ok {
			return err
		}
		d.ClaimID, d.Status, d.NextAttemptAt = claimID, model.DeliveryPending, now.Add(parkRecheck)
		n, err := s.repo.Get(ctx, d.NotificationID)
		var nf *errs.NotFoundError
		switch {
		case errors.As(err, &nf):
			d.Status, d.ErrorKind = model.DeliverySkipped, "gone"
		case err != nil:
			return err
		case s.handlerOf(n) == nil && now.Before(unhandledEnd(n)):
			s.warnUnhandled(n, now)
			d.NextAttemptAt = now.Add(unhandledRecheck)
		case s.handlerOf(n) == nil:
			s.warnUnhandled(n, now)
			d.Status, d.ErrorKind = model.DeliverySkipped, "kind"
		default:
			if end, ok := s.lifetimeOf(n); !ok || !now.Before(end) {
				d.Status, d.ErrorKind = model.DeliverySkipped, "expired"
			}
		}
		return s.repo.FinishDelivery(ctx, d)
	})
}

// deferFailing moves a delivery whose checks failed (the claim transaction
// rolled back) to a later attempt, so a row that keeps failing cannot hold
// the head of the due list.
func (s *Service) deferFailing(ctx context.Context, d model.Delivery, now time.Time, lease LeaseHold) error {
	claimID := vo.NewId().String()
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := lease.Fence(ctx); err != nil {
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
		if s.handlerOf(n) == nil {
			return nil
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
	if s.handlerOf(n) == nil {
		s.warnUnhandled(n, now)
		if now.Before(unhandledEnd(n)) {
			return wait(now.Add(unhandledRecheck))
		}
		return skip("kind")
	}
	end, ok := s.lifetimeOf(n)
	if !ok || !now.Before(end) {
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
	if dest.Provider == model.ProviderWebPush {
		if dest.Corrupt {
			return settle(model.DeliveryFailed, d.NextAttemptAt, "data")
		}
		// The token row read here is the cutoff: a sign-out that commits after
		// it does not stop this one send.
		live := false
		if session, err := vo.ParseId(dest.Data.SessionID); err == nil {
			if live, err = s.users.PresenterIsLiveSession(ctx, n.UserID, session); err != nil {
				return nil, err
			}
		}
		switch {
		case !live:
			return skip("signedOut")
		case dest.Data.Expired:
			return skip("expired")
		case pushNeedsRepair(dest.Data):
			return skip("repair")
		}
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
		if err := s.repo.SaveLowBalance(ctx, n); err != nil {
			return nil, err
		}
	}
	if !uncovered {
		return wait(now.Add(parkRecheck))
	}

	lifetime := end
	msg := Message{Lifetime: lifetime, Deadline: lifetime}
	if dest.Provider == model.ProviderWebPush {
		local := now.In(view.loc)
		if closes := time.Date(local.Year(), local.Month(), local.Day(), view.to, 0, 0, 0, view.loc); closes.Before(lifetime) {
			msg.Deadline = closes
		}
		if _, ok := pushTTL(now, msg.Deadline); !ok {
			return wait(msg.Deadline)
		}
	}

	facts, err := s.messageFacts(ctx, n, view)
	if err != nil {
		return nil, err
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
	return &sendJob{
		d: d,
		r: Recipient{
			UserID: n.UserID, DestinationID: dest.ID, Provider: dest.Provider,
			Address: dest.Address, SenderInstanceID: dest.SenderInstanceID, Data: dest.Data,
		},
		msg: msg,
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

// recordOutcome writes a send result fenced by the delivery's claim. A lost
// claim ends it: the delivery belongs to a later attempt and the destination
// is left alone.
func (s *Service) recordOutcome(ctx context.Context, o outcome, lease LeaseHold) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := lease.Fence(ctx); err != nil {
			return err
		}
		err := s.repo.FinishDelivery(ctx, o.d)
		if errors.Is(err, ErrClaimLost) {
			slog.Warn("notification delivery claim lost", "notification_id", o.d.NotificationID.String(), "user_id", o.userID.String())
			return nil
		}
		if err != nil {
			return err
		}
		// Produced under an older lease: another process may have changed the
		// destination since, so only the delivery's result is recorded.
		if o.generation != lease.Generation {
			return nil
		}
		return s.applyEffect(ctx, o)
	})
}

// applyEffect changes only the destination the delivery was bound to, and
// only while it still belongs to the delivery's user.
func (s *Service) applyEffect(ctx context.Context, o outcome) error {
	if o.effect == effectNone {
		return nil
	}
	dest, err := s.destinations.Destination(ctx, o.d.DestinationID)
	if err != nil || dest == nil || !dest.UserID.Equal(o.userID) {
		return err
	}
	if o.effect == effectRemove {
		return s.destinations.RemoveDestination(ctx, dest.ID)
	}
	if dest.Provider != model.ProviderWebPush {
		return nil
	}
	// Computed from the row as stored now, never from the data the send was
	// claimed with: another outcome may have landed since.
	_, err = s.destinations.UpdateDestinationData(ctx, dest.ID, func(data model.DestinationData, corrupt bool) (model.DestinationData, *string, bool) {
		if corrupt {
			return data, nil, false
		}
		switch o.effect {
		case effectMarkExpired:
			if data.Expired {
				return data, nil, false
			}
			data.Expired = true
		case effectBumpFailures:
			data.Failures++
		case effectResetFailures:
			if data.Failures == 0 {
				return data, nil, false
			}
			data.Failures = 0
		default:
			return data, nil, false
		}
		return data, nil, true
	})
	return err
}

// retryOutcomes writes the results whose first write failed, in the order
// they were produced. They stay in memory until written; the message is never
// sent again.
func (s *Service) retryOutcomes(ctx context.Context, lease LeaseHold) error {
	s.unrecorded.mu.Lock()
	defer s.unrecorded.mu.Unlock()
	var kept []outcome
	var firstErr error
	for _, o := range s.unrecorded.list {
		if err := s.recordOutcome(ctx, o, lease); err != nil {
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

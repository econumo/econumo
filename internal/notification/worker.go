package notification

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/shared/port"
)

const (
	reconcileEvery  = time.Hour
	remindEvery     = 5 * time.Minute
	purgeEvery      = 24 * time.Hour
	dispatchEvery   = 5 * time.Second
	renewEvery      = 30 * time.Second
	acquireEvery    = 30 * time.Second
	conflictBackoff = 60 * time.Second
	botUnknownWait  = 5 * time.Second
	// minPollGap only matters when getUpdates answers early; a normal long
	// poll already takes its 30 s.
	minPollGap = time.Second
	// getMeTimeout bounds one getMe: the client has no timeout of its own, so a
	// stalled connection would otherwise keep linking unavailable for good.
	getMeTimeout   = 15 * time.Second
	releaseTimeout = 2 * time.Second
)

var workerBackoff = []time.Duration{5 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute}

// Worker runs the reconciler, the dispatchers, their maintenance and the
// Telegram poller while this process holds the worker lease, so only one
// process per database does.
type Worker struct {
	svc    *Service
	lease  Lease
	poller *Poller
	clock  port.Clock
	owner  string

	reconcileEvery, purgeEvery, dispatchEvery   time.Duration
	remindEvery                                 time.Duration
	renewEvery, acquireEvery                    time.Duration
	conflictBackoff, botUnknownWait, minPollGap time.Duration
	backoff                                     []time.Duration
	getMeTimeout, leaseDuration                 time.Duration
	// pollSleep is the poll loop's wait, replaced in tests.
	pollSleep func(context.Context, time.Duration) bool
}

// NewWorker starts nothing; poller is nil when no bot token is configured.
func NewWorker(svc *Service, lease Lease, poller *Poller, clock port.Clock, owner string) *Worker {
	return &Worker{
		svc: svc, lease: lease, poller: poller, clock: clock, owner: owner,
		reconcileEvery: reconcileEvery, purgeEvery: purgeEvery, dispatchEvery: dispatchEvery, remindEvery: remindEvery,
		renewEvery: renewEvery, acquireEvery: acquireEvery,
		conflictBackoff: conflictBackoff, botUnknownWait: botUnknownWait, minPollGap: minPollGap,
		backoff: workerBackoff, getMeTimeout: getMeTimeout, leaseDuration: LeaseDuration,
		pollSleep: sleep,
	}
}

// SetCheckInterval sets how often every user is re-checked; the first check
// still runs when the worker starts.
func (w *Worker) SetCheckInterval(d time.Duration) {
	if d > 0 {
		w.reconcileEvery = d
	}
}

func (w *Worker) PollsTelegram() bool { return w.poller != nil }

// Providers are the senders the worker runs a dispatch loop for.
func (w *Worker) Providers() []string { return w.svc.Providers() }

// Start runs the worker in the background; the returned channel closes once
// every loop has stopped after ctx is done, so the caller can close the
// database only after that.
func (w *Worker) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()
	return done
}

// Run blocks until ctx is done. getMe runs whether or not this process holds
// the lease: request handlers of every process need the bot to offer linking.
func (w *Worker) Run(ctx context.Context) {
	var wg sync.WaitGroup
	if w.poller != nil && w.svc.client != nil {
		wg.Go(func() { w.discoverBot(ctx) })
	}
	for ctx.Err() == nil {
		gen, ok, err := w.lease.Acquire(ctx, w.owner, w.clock.Now())
		if err != nil && ctx.Err() == nil {
			slog.Warn("notification worker lease acquire failed", "err_type", workerErrType(err))
		}
		if ok {
			w.hold(ctx, gen)
		}
		if !sleep(ctx, w.acquireEvery) {
			break
		}
	}
	wg.Wait()
}

// hold runs the loops until the lease is lost or ctx is done, and returns only
// after every loop has stopped, so a re-acquire never overlaps old loops.
func (w *Worker) hold(ctx context.Context, generation int64) {
	hctx, lost := context.WithCancel(ctx)
	defer lost()
	fence := func(ctx context.Context) error {
		return w.lease.Fence(ctx, w.owner, generation, w.clock.Now())
	}
	lease := LeaseHold{Generation: generation, Fence: fence}
	var wg sync.WaitGroup
	wg.Go(func() { w.reconcileLoop(hctx, lease, lost) })
	wg.Go(func() { w.reminderLoop(hctx, lease, lost) })
	wg.Go(func() { w.maintainLoop(hctx, lease, lost) })
	for _, provider := range w.svc.Providers() {
		wg.Go(func() { w.dispatchLoop(hctx, provider, lease, lost) })
	}
	if w.poller != nil {
		wg.Go(func() { w.pollLoop(hctx, fence, lost) })
	}

	lastRenewed := w.clock.Now()
	t := time.NewTicker(w.renewEvery)
	defer t.Stop()
	for {
		select {
		case <-hctx.Done():
			wg.Wait()
			w.release(generation)
			return
		case <-t.C:
			started := w.clock.Now()
			// A hung renew must count toward the lease-loss rule like a failed one.
			rctx, cancel := context.WithTimeout(hctx, w.renewEvery)
			ok, err := w.lease.Renew(rctx, w.owner, generation, started)
			cancel()
			// judged after the renew returns: it may have stalled to its timeout
			now := w.clock.Now()
			switch {
			case err != nil:
				if hctx.Err() != nil {
					continue
				}
				slog.Warn("notification worker lease renew failed", "err_type", workerErrType(err))
				// Past the lease's own expiry another process may hold it, and
				// a process cut off from the database must stop long-polling.
				if now.Sub(lastRenewed) >= w.leaseDuration {
					slog.Info("notification worker lease lost")
					lost()
				}
			case ok:
				// the lease's new expiry counts from the time sent with the renew
				lastRenewed = started
			default:
				slog.Info("notification worker lease lost")
				lost()
			}
		}
	}
}

// release hands the lease back after the loops stopped, so a restarted process
// takes over at once instead of waiting for expiry. ctx is already done, hence
// the fresh one.
func (w *Worker) release(generation int64) {
	ctx, cancel := context.WithTimeout(context.Background(), releaseTimeout)
	defer cancel()
	if err := w.lease.Release(ctx, w.owner, generation); err != nil {
		slog.Warn("notification worker lease release failed", "err_type", workerErrType(err))
	}
}

func (w *Worker) reconcileLoop(ctx context.Context, lease LeaseHold, lost func()) {
	var lastPurge time.Time
	t := time.NewTicker(w.reconcileEvery)
	defer t.Stop()
	for {
		if !w.reconcileAll(ctx, lease.Fence, lost) {
			return
		}
		if !w.handled(ctx, w.svc.SweepDevices(ctx, w.clock.Now(), lease), lost, "notification device sweep failed") {
			return
		}
		if !w.handled(ctx, w.svc.SweepExpiredAppNotifications(ctx, w.clock.Now(), lease), lost, "app notification sweep failed") {
			return
		}
		if now := w.clock.Now(); lastPurge.IsZero() || now.Sub(lastPurge) >= w.purgeEvery {
			err := w.svc.purge(ctx, now, lease.Fence)
			if !w.handled(ctx, err, lost, "notification purge failed") {
				return
			}
			if err == nil {
				lastPurge = now
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// reconcileAll answers false once the loop must stop.
func (w *Worker) reconcileAll(ctx context.Context, fence func(context.Context) error, lost func()) bool {
	ids, err := w.svc.UsersToReconcile(ctx)
	if err != nil {
		return w.handled(ctx, err, lost, "notification reconcile listing failed")
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return false
		}
		err := w.svc.ReconcileUser(ctx, id, w.clock.Now(), fence)
		if errors.Is(err, ErrLeaseLost) || ctx.Err() != nil {
			lost()
			return false
		}
		if err != nil {
			slog.Warn("notification reconcile failed", "user_id", id.String(), "err_type", workerErrType(err))
		}
	}
	return true
}

func (w *Worker) reminderLoop(ctx context.Context, lease LeaseHold, lost func()) {
	t := time.NewTicker(w.remindEvery)
	defer t.Stop()
	for {
		err := w.svc.RemindPass(ctx, w.clock.Now(), lease.Fence)
		if !w.handled(ctx, err, lost, "notification reminder pass failed") {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// maintainLoop runs even with no sender configured: claims left by a
// provider no longer offered still have to expire.
func (w *Worker) maintainLoop(ctx context.Context, lease LeaseHold, lost func()) {
	t := time.NewTicker(w.dispatchEvery)
	defer t.Stop()
	for {
		err := w.svc.MaintainOnce(ctx, w.clock.Now(), lease)
		if !w.handled(ctx, err, lost, "notification maintenance failed") {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// dispatchLoop sends one provider's deliveries; a sender whose instance is
// not known yet idles only its own loop.
func (w *Worker) dispatchLoop(ctx context.Context, provider string, lease LeaseHold, lost func()) {
	t := time.NewTicker(w.dispatchEvery)
	defer t.Stop()
	for {
		err := w.svc.DispatchOnce(ctx, provider, w.clock.Now(), lease)
		if !errors.Is(err, ErrBotUnknown) && !w.handled(ctx, err, lost, "notification dispatch failed") {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (w *Worker) pollLoop(ctx context.Context, fence func(context.Context) error, lost func()) {
	// Only a polling process can see a 409; once it stops, the flag would
	// otherwise keep linking unavailable on a process that no longer polls.
	defer w.svc.setPollConflict(false)
	failures := 0
	inConflict := false
	for ctx.Err() == nil {
		started := time.Now()
		err := w.poller.RunOnce(ctx, fence)
		var retry *telegram.RetryAfterError
		var wait time.Duration
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, ErrLeaseLost):
			lost()
			return
		case err == nil:
			failures, inConflict = 0, false
			wait = w.minPollGap - time.Since(started)
		case errors.Is(err, telegram.ErrConflict):
			if !inConflict {
				slog.Warn("telegram updates taken by another consumer")
				inConflict = true
			}
			wait = w.conflictBackoff
		case errors.As(err, &retry):
			wait = max(w.nextBackoff(&failures), retry.After)
		case errors.Is(err, ErrBotUnknown):
			wait = w.botUnknownWait
		default:
			slog.Warn("telegram poll failed", "err_type", workerErrType(err))
			wait = w.nextBackoff(&failures)
		}
		if wait > 0 && !w.pollSleep(ctx, wait) {
			return
		}
	}
}

// discoverBot calls getMe until it answers, so linking becomes available.
func (w *Worker) discoverBot(ctx context.Context) {
	failures := 0
	for ctx.Err() == nil {
		callCtx, cancel := context.WithTimeout(ctx, w.getMeTimeout)
		bot, err := w.svc.client.GetMe(callCtx)
		cancel()
		if err == nil {
			w.svc.SetBot(bot)
			return
		}
		if ctx.Err() != nil {
			return
		}
		slog.Warn("telegram getMe failed", "err_type", workerErrType(err))
		wait := w.nextBackoff(&failures)
		var retry *telegram.RetryAfterError
		if errors.As(err, &retry) {
			wait = max(wait, retry.After)
		}
		if !sleep(ctx, wait) {
			return
		}
	}
}

// handled logs err and answers whether the loop may go on.
func (w *Worker) handled(ctx context.Context, err error, lost func(), msg string) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, ErrLeaseLost):
		lost()
		return false
	case ctx.Err() != nil:
		return false
	}
	slog.Warn(msg, "err_type", workerErrType(err))
	return true
}

func (w *Worker) nextBackoff(failures *int) time.Duration {
	d := w.backoff[min(*failures, len(w.backoff)-1)]
	*failures++
	return d
}

func (s *Service) purge(ctx context.Context, now time.Time, fence func(context.Context) error) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := fence(ctx); err != nil {
			return err
		}
		return s.repo.Purge(ctx, now)
	})
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func workerErrType(err error) string {
	for _, e := range []struct {
		target error
		name   string
	}{
		{telegram.ErrConflict, "telegram_conflict"},
		{telegram.ErrBlocked, "telegram_blocked"},
		{telegram.ErrTemporary, "telegram_temporary"},
		{telegram.ErrPermanent, "telegram_permanent"},
		{telegram.ErrUnknown, "telegram_unknown"},
		{context.DeadlineExceeded, "timeout"},
	} {
		if errors.Is(err, e.target) {
			return e.name
		}
	}
	return dispatchErrType(err)
}

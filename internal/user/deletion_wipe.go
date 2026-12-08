package user

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type WipeOutcome string

const (
	WipeDone      WipeOutcome = "deleted"
	WipeNotMarked WipeOutcome = "not_marked" // cancelled meanwhile, or a different mark than selected
	WipeReleased  WipeOutcome = "released"   // inactive mark cancelled by the household rule
)

type deletedAuditDetails struct {
	Reason         model.DeletionReason `json:"reason"`
	LifetimeAccess bool                 `json:"lifetimeAccess"`
}

// Wipe deletes one marked user. selectedMark is the deletion_marked_at an age-based
// caller selected (nil for user:delete): a different value under the lock is WipeNotMarked.
//
// Ordinary writers lock the rows the wipe needs in orders that do not agree
// with each other, so on PostgreSQL a top-level wipe bounds its lock waits and,
// when it has to back out (lock timeout, deadlock, serialization failure),
// runs again from the start: at most maxWipeAttempts attempts, each a fresh
// transaction that re-takes the locks and re-reads the mark.
func (s *Service) Wipe(ctx context.Context, userID vo.Id, selectedMark *time.Time) (WipeOutcome, error) {
	if s.deletion == nil || s.audit == nil {
		return "", errors.New("user deletion is not wired")
	}
	if s.wiper == nil {
		return "", errors.New("wipe is not wired")
	}
	// Read before WithTx: inside it every context carries the transaction. A
	// wipe nested in a caller's transaction cannot know whether that commits,
	// and a timeout set there would outlive the wipe in the caller's work.
	nested := s.txState == nil || s.txState.InTx(ctx)
	for attempt := 1; ; attempt++ {
		outcome, contact, lang, bounded, err := s.wipeOnce(ctx, userID, selectedMark, !nested)
		if err == nil {
			if outcome == WipeDone && !nested {
				s.sendDeletedNotice(ctx, userID, lang, contact)
			}
			return outcome, nil
		}
		if !bounded || attempt >= maxWipeAttempts || !retryableWipeError(err) {
			return "", err
		}
		slog.Warn("deletion: wipe will retry", "user_id", userID.String(), "attempt", attempt, "err_type", failureReason(err))
		if serr := s.waitBeforeWipeRetry(ctx, wipeRetryDelay(attempt)); serr != nil {
			return "", serr
		}
	}
}

const maxWipeAttempts = 4

// wipeRetryBase is the wait after attempt i+1, before jitter.
var wipeRetryBase = []time.Duration{200 * time.Millisecond, 600 * time.Millisecond, 1500 * time.Millisecond}

// wipeRetryDelay is the base wait after the attempt, within 25% either way.
func wipeRetryDelay(attempt int) time.Duration {
	base := wipeRetryBase[min(attempt, len(wipeRetryBase))-1]
	return time.Duration(float64(base) * (0.75 + rand.Float64()*0.5))
}

func (s *Service) waitBeforeWipeRetry(ctx context.Context, d time.Duration) error {
	if s.wipeRetrySleep != nil {
		return s.wipeRetrySleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// retryableWipeError: the attempt was rolled back by a lock conflict (lock
// not available, deadlock, serialization failure). Any other error, an
// ambiguous connection or commit error included, is never replayed.
func retryableWipeError(err error) bool {
	var st interface{ SQLState() string }
	if !errors.As(err, &st) {
		return false
	}
	switch st.SQLState() {
	case "55P03", "40P01", "40001":
		return true
	}
	return false
}

// wipeOnce is one attempt in its own transaction. bounded reports whether its
// lock waits were bounded, which is when a lock conflict may be retried.
func (s *Service) wipeOnce(ctx context.Context, userID vo.Id, selectedMark *time.Time, bound bool) (outcome WipeOutcome, contact deletedContact, lang string, bounded bool, err error) {
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		var lerr error
		bounded, lerr = s.lockForWipe(ctx, userID, bound)
		if lerr != nil {
			return lerr
		}
		st, err := s.deletion.GetState(ctx, userID)
		if err != nil {
			if _, ok := errs.AsNotFound(err); ok {
				outcome = WipeNotMarked
				return nil
			}
			return err
		}
		if st.MarkedAt == nil || (selectedMark != nil && !st.MarkedAt.Equal(*selectedMark)) {
			outcome = WipeNotMarked
			return nil
		}
		if st.Reason == model.DeletionReasonInactive {
			released, err := s.releaseInactiveMark(ctx, userID)
			if err != nil {
				return err
			}
			if released {
				outcome = WipeReleased
				return nil
			}
		}
		c, err := s.eraseMarked(ctx, userID, st.Reason)
		if err != nil {
			return err
		}
		contact, lang, outcome = c, st.Language, WipeDone
		return nil
	})
	if err != nil {
		return "", deletedContact{}, "", bounded, err
	}
	return outcome, contact, lang, bounded, nil
}

// deletedContact is the wiped row's address, read under the wipe's lock.
type deletedContact struct {
	email    string
	verified bool
}

const deletedNoticeTimeout = 30 * time.Second

// sendDeletedNotice runs after the commit: best effort, one attempt, and a
// failure changes nothing about the wipe. Only a verified address is written
// to; desktop profiles have no mailbox to tell.
func (s *Service) sendDeletedNotice(ctx context.Context, userID vo.Id, lang string, c deletedContact) {
	if s.deletionSender == nil || s.deletionCfg.Desktop || !c.verified || c.email == "" {
		return
	}
	// The wipe has committed: a panicking transport is a failed send, not a
	// failed wipe. Only the panic's type is logged; its value may quote the address.
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("deletion: deleted notice failed", "user_id", userID.String(), "err_type", fmt.Sprintf("panic:%T", r))
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, deletedNoticeTimeout)
	defer cancel()
	if err := s.deletionSender.SendDataDeleted(ctx, lang, c.email); err != nil {
		slog.Warn("deletion: deleted notice failed", "user_id", userID.String(), "err_type", failureReason(err))
	}
}

// lockForWipe takes the wipe's locks in their order; first in the transaction.
// With bound, the waits after the global wipe lock are bounded (wipes still
// queue behind each other under the session's own settings); it answers
// whether they were.
func (s *Service) lockForWipe(ctx context.Context, userID vo.Id, bound bool) (bool, error) {
	if err := s.deletion.LockWipes(ctx); err != nil {
		return false, err
	}
	bounded := false
	if bound {
		var err error
		if bounded, err = s.deletion.BoundWipeLockWaits(ctx); err != nil {
			return false, err
		}
	}
	if err := s.wiper.LockBudgets(ctx, userID); err != nil {
		return bounded, err
	}
	// FOR UPDATE, not LockRow: a request that authenticated before the mark
	// could otherwise still insert a row authored by the user into a
	// partner's account after Erase scanned it, and the cascade would
	// delete it with no correction.
	return bounded, s.deletion.LockRowForWipe(ctx, userID)
}

// eraseMarked deletes a user whose mark was established under lockForWipe's
// locks, records the deletion with the mark's reason, and returns the address
// the row held.
func (s *Service) eraseMarked(ctx context.Context, userID vo.Id, reason model.DeletionReason) (deletedContact, error) {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return deletedContact{}, err
	}
	email, err := s.encode.Decode(u.Email)
	if err != nil {
		return deletedContact{}, err
	}
	lifetime := u.AccessLevel == model.AccessLevelFull && u.AccessUntil == nil
	if err := s.wiper.Erase(ctx, userID); err != nil {
		return deletedContact{}, err
	}
	n, err := s.deletion.DeleteUser(ctx, userID)
	if err != nil {
		return deletedContact{}, err
	}
	if n != 1 {
		return deletedContact{}, fmt.Errorf("wipe: deleted %d user rows, want 1", n)
	}
	var hash *string
	if lifetime {
		h := model.EmailHash(email)
		hash = &h
	}
	// Read last: wipes are serialized by LockWipes, so deleted rows become
	// visible in created_at order as long as the clock does not go back.
	now := s.clock.Now()
	if err := s.insertAudit(ctx, userID, model.AuditDeleted, deletedAuditDetails{Reason: reason, LifetimeAccess: lifetime}, hash, now); err != nil {
		return deletedContact{}, err
	}
	return deletedContact{email: email, verified: u.EmailVerified}, nil
}

// AdminDelete is user:delete: wipes a marked user now, whatever the mark's age.
// WipeReleased is returned as an outcome, not an error: the caller reports it.
func (s *Service) AdminDelete(ctx context.Context, email string) (WipeOutcome, error) {
	if err := s.requireDeletionStores(); err != nil {
		return "", err
	}
	u, err := s.userByEmail(ctx, email)
	if err != nil {
		return "", err
	}
	outcome, err := s.Wipe(ctx, u.ID, nil)
	if err != nil {
		return "", err
	}
	if outcome == WipeNotMarked {
		return "", &errs.ValidationError{Msg: "This user is not marked for deletion.", MsgCode: errs.CodeUserDeletionNotMarked}
	}
	return outcome, nil
}

// ListPendingDeletion is user:list-pending-deletion, in ListMarked's order.
func (s *Service) ListPendingDeletion(ctx context.Context) ([]model.PendingDeletion, error) {
	if err := s.requireDeletionStores(); err != nil {
		return nil, err
	}
	marks, err := s.deletion.ListMarked(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.PendingDeletion, 0, len(marks))
	for _, m := range marks {
		email, err := s.encode.Decode(m.Email)
		if err != nil {
			return nil, err
		}
		p := model.PendingDeletion{ID: m.ID.String(), Email: email, Reason: string(m.Reason), MarkedAt: m.MarkedAt}
		if s.deletionCfg.DeletionDays > 0 {
			at := m.MarkedAt.Add(time.Duration(s.deletionCfg.DeletionDays) * 24 * time.Hour)
			p.WipeAt = &at
		}
		out = append(out, p)
	}
	return out, nil
}

// releaseInactiveMark applies the household rule under the lock. The
// connected users' rows are locked first, in id order: their sign-in and
// activity stamp write those rows, so they land before the check or wait for
// the wipe, never between the check and the delete.
func (s *Service) releaseInactiveMark(ctx context.Context, userID vo.Id) (bool, error) {
	connected, err := s.deletion.ConnectedUserIDs(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, id := range connected {
		if err := s.repo.LockRow(ctx, id); err != nil {
			return false, err
		}
	}
	allowed, err := s.inactiveMarkStillAllowed(ctx, userID)
	if err != nil || allowed {
		return false, err
	}
	return true, s.unmarkInactive(ctx, userID)
}

// unmarkInactive cancels an inactive mark the household rule no longer allows.
func (s *Service) unmarkInactive(ctx context.Context, userID vo.Id) error {
	if _, err := s.deletion.Unmark(ctx, userID); err != nil {
		return err
	}
	cause := model.CancelCauseActiveConnection
	if s.deletionCfg.InactiveMonths == 0 {
		cause = model.CancelCauseInactivityOff
	}
	return s.writeDeletionAudit(ctx, userID, model.AuditDeletionCancelled,
		deletionAuditDetails{Reason: model.DeletionReasonInactive, Cause: cause}, s.clock.Now())
}

// inactiveMarkStillAllowed runs under the user's row lock. Partners count as
// active within the marked user's own period. With the policy off there is no
// window left to measure, so no inactive mark is allowed.
func (s *Service) inactiveMarkStillAllowed(ctx context.Context, userID vo.Id) (bool, error) {
	if s.deletionCfg.InactiveMonths == 0 {
		return false, nil
	}
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return false, err
	}
	cutoff := s.inactiveCutoff(u.InactivityMonths(s.deletionCfg.InactiveMonths))
	active, err := s.deletion.HasActiveConnection(ctx, userID, cutoff)
	if err != nil {
		return false, err
	}
	return !active, nil
}

// maxInactivityMonths caps a stored period before it becomes a duration: the
// option is free text in the database, time.Duration overflows near 106,752
// days, and an overflowed cutoff would land in the future and mark everyone.
// It stays above every choosable period (twice the 600-month setting cap).
const maxInactivityMonths = 3500

// inactiveCutoff: the stamp has day precision, so the extra day keeps both
// errors on the side of keeping data.
func (s *Service) inactiveCutoff(months int) time.Time {
	months = min(months, maxInactivityMonths)
	return s.clock.Now().Add(-time.Duration(months*model.DaysPerInactivityMonth+1) * 24 * time.Hour)
}

package user

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type DeletionPassResult struct {
	Released, Wiped, Marked int
	Failed                  []PassFailure // wipe failures only
	Err                     error         // a pass that could not run at all (listing failed)
}

// PassFailure carries the error for the operator's console; logs keep the
// classification (ErrType) only.
type PassFailure struct {
	UserID  vo.Id
	ErrType string
	Err     error
}

// failureReason names what went wrong without the error's message, which can
// carry values: a known sentinel anywhere in the chain gives its name, a
// driver error its code, anything else the root error's Go type.
func failureReason(err error) string {
	var named interface{ SentinelName() string }
	if errors.As(err, &named) {
		return named.SentinelName()
	}
	var pg interface{ SQLState() string }
	if errors.As(err, &pg) {
		return "sqlstate " + pg.SQLState()
	}
	var lite interface{ Code() int }
	if errors.As(err, &lite) {
		return fmt.Sprintf("sqlite %d", lite.Code())
	}
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
		err = next
	}
	return fmt.Sprintf("%T", err)
}

func (s *Service) requireDeletionStores() error {
	if s.deletion == nil || s.audit == nil {
		return errors.New("user deletion is not wired")
	}
	return nil
}

// ReleaseInactiveMarks cancels inactive marks the household rule no longer allows,
// and all of them when InactiveMonths is 0.
func (s *Service) ReleaseInactiveMarks(ctx context.Context) (int, error) {
	if err := s.requireDeletionStores(); err != nil {
		return 0, err
	}
	marks, err := s.deletion.ListMarked(ctx)
	if err != nil {
		return 0, err
	}
	released := 0
	for _, m := range marks {
		if m.Reason != model.DeletionReasonInactive {
			continue
		}
		ok, err := s.releaseListedMark(ctx, m)
		if err != nil {
			slog.Warn("deletion: release failed", "user_id", m.ID.String(), "err_type", failureReason(err))
			continue
		}
		if ok {
			released++
		}
	}
	return released, nil
}

// releaseListedMark locks only the user's own row: unlike the wipe, a stale
// check here can only keep a mark one pass longer, never lose data, and locking
// partners would take their rows in the opposite order to their own release.
func (s *Service) releaseListedMark(ctx context.Context, m model.MarkedUser) (bool, error) {
	released := false
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockRow(ctx, m.ID); err != nil {
			return err
		}
		st, err := s.deletion.GetState(ctx, m.ID)
		if err != nil {
			if _, ok := errs.AsNotFound(err); ok {
				return nil
			}
			return err
		}
		// Only the mark that was listed: one made after it (a sign-in and a new
		// mark in between) is not this pass's to cancel.
		if st.MarkedAt == nil || st.Reason != model.DeletionReasonInactive || !st.MarkedAt.Equal(m.MarkedAt) {
			return nil
		}
		allowed, err := s.inactiveMarkStillAllowed(ctx, m.ID)
		if err != nil || allowed {
			return err
		}
		released = true
		return s.unmarkInactive(ctx, m.ID)
	})
	if err != nil {
		return false, err
	}
	return released, nil
}

// WipeExpired wipes users marked at least DeletionDays ago; nobody when
// DeletionDays is 0. released counts inactive marks the wipe cancelled instead,
// because a partner became active after ReleaseInactiveMarks ran.
func (s *Service) WipeExpired(ctx context.Context) (wiped, released int, failed []PassFailure, err error) {
	if err := s.requireDeletionStores(); err != nil {
		return 0, 0, nil, err
	}
	if s.deletionCfg.DeletionDays == 0 {
		return 0, 0, nil, nil
	}
	marks, err := s.deletion.ListMarked(ctx)
	if err != nil {
		return 0, 0, nil, err
	}
	due := s.clock.Now().Add(-time.Duration(s.deletionCfg.DeletionDays) * 24 * time.Hour)
	for _, m := range marks {
		if m.MarkedAt.After(due) {
			continue
		}
		markedAt := m.MarkedAt
		outcome, werr := s.wipeRecovering(ctx, m.ID, &markedAt)
		var panicked *wipePanicError
		if errors.As(werr, &panicked) {
			failed = append(failed, PassFailure{UserID: m.ID, ErrType: "panic:" + panicked.valueType, Err: werr})
			continue
		}
		if werr != nil {
			reason := failureReason(werr)
			slog.Error("deletion: wipe failed", "user_id", m.ID.String(), "err_type", reason)
			failed = append(failed, PassFailure{UserID: m.ID, ErrType: reason, Err: werr})
			continue
		}
		switch outcome {
		case WipeDone:
			wiped++
		case WipeReleased:
			released++
		}
	}
	return wiped, released, failed, nil
}

// wipePanicError stands for a wipe that panicked. It carries the panic value's
// Go type only: the value can hold data.
type wipePanicError struct{ valueType string }

func (e *wipePanicError) Error() string { return "the wipe panicked (" + e.valueType + ")" }

// wipeRecovering turns a panic in one user's wipe into that user's failure, so
// one broken account does not stop the other wipes or the marking pass.
func (s *Service) wipeRecovering(ctx context.Context, userID vo.Id, markedAt *time.Time) (outcome WipeOutcome, err error) {
	defer func() {
		if p := recover(); p != nil {
			valueType := fmt.Sprintf("%T", p)
			slog.Error("deletion: wipe panicked", "user_id", userID.String(), "panic_type", valueType, "stack", string(debug.Stack()))
			outcome, err = "", &wipePanicError{valueType: valueType}
		}
	}()
	return s.Wipe(ctx, userID, markedAt)
}

// MarkInactive emails and marks; nobody when InactiveMonths is 0. Each user is
// judged by their own period; the listing only narrows to those past the
// shortest one any account can have.
func (s *Service) MarkInactive(ctx context.Context) (int, error) {
	if err := s.requireDeletionStores(); err != nil {
		return 0, err
	}
	if s.deletionCfg.InactiveMonths == 0 {
		return 0, nil
	}
	if s.deletionSender == nil {
		return 0, errors.New("user deletion sender is not wired")
	}
	candidates, err := s.deletion.ListInactiveCandidates(ctx, s.inactiveCutoff(1))
	if err != nil {
		return 0, err
	}
	marked := 0
	for _, c := range candidates {
		months := c.InactivityMonths(s.deletionCfg.InactiveMonths)
		cutoff := s.inactiveCutoff(months)
		if !c.Stamp().Before(cutoff) {
			continue
		}
		email, err := s.encode.Decode(c.Email)
		if err != nil {
			slog.Warn("deletion: inactivity mark failed", "user_id", c.ID.String(), "err_type", failureReason(err))
			continue
		}
		if s.deletionCfg.Exclude[model.NormalizeEmail(email)] {
			continue
		}
		// The listing measured partners against the shortest period; without this
		// check a user with a longer one would get the notice on every pass and
		// never be marked.
		active, err := s.deletion.HasActiveConnection(ctx, c.ID, cutoff)
		if err != nil {
			slog.Warn("deletion: inactivity mark failed", "user_id", c.ID.String(), "err_type", failureReason(err))
			continue
		}
		if active {
			continue
		}
		// Nobody is marked without the notice going out.
		if err := s.deletionSender.SendInactivityNotice(ctx, c.Language, email, c.Name, months*model.DaysPerInactivityMonth); err != nil {
			slog.Warn("deletion: inactivity notice failed", "user_id", c.ID.String(), "err_type", failureReason(err))
			continue
		}
		ok, err := s.markIfStillInactive(ctx, c)
		if err != nil {
			slog.Warn("deletion: inactivity mark failed", "user_id", c.ID.String(), "err_type", failureReason(err))
			continue
		}
		if ok {
			marked++
		}
	}
	return marked, nil
}

// markIfStillInactive re-reads, under the row lock, everything the selection
// relied on: the notice took time, and a user who signed in, moved to another
// address or changed their period meanwhile must not be marked.
func (s *Service) markIfStillInactive(ctx context.Context, c model.InactiveCandidate) (bool, error) {
	marked := false
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockRow(ctx, c.ID); err != nil {
			return err
		}
		u, err := s.repo.GetByID(ctx, c.ID)
		if err != nil {
			if _, ok := errs.AsNotFound(err); ok {
				return nil
			}
			return err
		}
		if !u.IsActive || u.Email != c.Email {
			return nil
		}
		st, err := s.deletion.GetState(ctx, c.ID)
		if err != nil {
			return err
		}
		stamp := st.CreatedAt
		if st.LastActiveAt != nil {
			stamp = *st.LastActiveAt
		}
		cutoff := s.inactiveCutoff(u.InactivityMonths(s.deletionCfg.InactiveMonths))
		if st.MarkedAt != nil || !stamp.Before(cutoff) {
			return nil
		}
		active, err := s.deletion.HasActiveConnection(ctx, c.ID, cutoff)
		if err != nil || active {
			return err
		}
		if err := s.markForDeletion(ctx, c.ID, model.DeletionReasonInactive); err != nil {
			return err
		}
		marked = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return marked, nil
}

// PurgeDeleted = ReleaseInactiveMarks + WipeExpired (user:purge-deleted).
func (s *Service) PurgeDeleted(ctx context.Context) DeletionPassResult {
	var res DeletionPassResult
	res.Released, res.Err = s.ReleaseInactiveMarks(ctx)
	if res.Err != nil {
		return res
	}
	var released int
	res.Wiped, released, res.Failed, res.Err = s.WipeExpired(ctx)
	res.Released += released
	return res
}

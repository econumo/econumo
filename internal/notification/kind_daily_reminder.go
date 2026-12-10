package notification

import (
	"context"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
)

// dailyReminderKind only judges its own claimed delivery (Invariant A): the
// row and its sibling deliveries are resolved by the reminder pass and the
// settings write alone.
type dailyReminderKind struct{ s *Service }

func (dailyReminderKind) lifetime(n *model.Notification) (time.Time, bool) {
	if n.ExpiresAt == nil {
		return time.Time{}, false
	}
	return *n.ExpiresAt, true
}

// snapshot is empty: every fact the reminder is judged by is read inside the
// claim transaction, the one place a commit after the claim cannot slip by.
func (dailyReminderKind) snapshot(context.Context, *model.Notification, time.Time) (any, error) {
	return nil, nil
}

func (k dailyReminderKind) prepare(ctx context.Context, p preparing) (verdict, error) {
	s, n := k.s, p.n
	now := s.timeNow(p.now)
	if n.State != model.NotificationActive {
		return skipDelivery("resolved"), nil
	}
	day, _, due, err := s.judgeReminder(ctx, n.UserID, now)
	if err != nil {
		return verdict{}, err
	}
	if !due || n.DueAtKey != day.date {
		return skipDelivery("resolved"), nil
	}
	expiry := effectiveExpiry(n, day)
	if !now.Before(expiry) {
		return skipDelivery("expired"), nil
	}
	msg := Message{Lifetime: expiry, Deadline: expiry}
	lang := s.language(ctx, n.UserID)
	if p.dest.Provider == model.ProviderWebPush {
		if _, ok := pushTTL(now, expiry); !ok {
			return skipDelivery("expired"), nil
		}
		push := RenderReminderPush(lang, n.ID, expiry)
		msg.Push = &push
	} else {
		msg.Text = RenderReminder(lang, AddTransactionURL(s.appURL, p.dest.Provider))
	}
	return sendMessage(msg), nil
}

// sendable is the pre-send re-read: a plain read of the row and the
// settings, with no lock, right before the provider call. reason is empty
// when the message may go; expiry is the recomputed one, never later than
// the message's own.
func (k dailyReminderKind) sendable(ctx context.Context, n *model.Notification, now time.Time) (reason string, expiry time.Time, err error) {
	s := k.s
	cur, err := s.repo.Get(ctx, n.ID)
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return "gone", time.Time{}, nil
	}
	if err != nil {
		return "", time.Time{}, err
	}
	switch cur.State {
	case model.NotificationActive:
	case model.NotificationDismissed:
		return "dismissed", time.Time{}, nil
	default:
		return "resolved", time.Time{}, nil
	}
	ns, err := s.users.NotifySettings(ctx, n.UserID)
	if err != nil {
		if ignoreNotFound(err) == nil {
			return "resolved", time.Time{}, nil
		}
		return "", time.Time{}, err
	}
	if !ns.Reminder {
		return "resolved", time.Time{}, nil
	}
	loc, err := s.users.Location(ctx, n.UserID)
	if err != nil {
		if ignoreNotFound(err) == nil {
			return "resolved", time.Time{}, nil
		}
		return "", time.Time{}, err
	}
	// The clock is read after the reads, as close to the send as it gets.
	now = s.timeNow(now)
	expiry = effectiveExpiry(cur, reminderDayOf(now, loc, ns.To))
	if !now.Before(expiry) {
		return "expired", time.Time{}, nil
	}
	return "", expiry, nil
}

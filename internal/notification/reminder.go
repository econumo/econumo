package notification

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// reminderDay is one user-local calendar day as real instants: start and end
// are the local midnights (23 or 25 hours apart on a DST day) and close is
// the day's notify_to hour.
type reminderDay struct {
	loc               *time.Location
	date              string
	start, end, close time.Time
}

func reminderDayOf(now time.Time, loc *time.Location, to int) reminderDay {
	y, m, d := now.In(loc).Date()
	return reminderDay{
		loc:   loc,
		date:  time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Format("2006-01-02"),
		start: time.Date(y, m, d, 0, 0, 0, 0, loc),
		end:   time.Date(y, m, d+1, 0, 0, 0, 0, loc),
		close: time.Date(y, m, d, to, 0, 0, 0, loc),
	}
}

// sendEnd is the day's notify_to close, capped by the next local midnight.
func (d reminderDay) sendEnd() time.Time {
	if d.end.Before(d.close) {
		return d.end
	}
	return d.close
}

// reminderHourCame gates creation only: on, and the local hour in
// [reminder hour, notify_to). Every settings read clamps the hour into
// [From, To-1]. An existing row ignores the hour, so moving it later never
// takes back a reminder already shown.
func reminderHourCame(ns model.NotifySettings, now time.Time, loc *time.Location) bool {
	h := now.In(loc).Hour()
	return ns.Reminder && h >= ns.ReminderHour && h < ns.To
}

// effectiveExpiry: the settings may have moved notify_to since the row was
// stored, so the current close also caps it; it never moves later.
func effectiveExpiry(n *model.Notification, day reminderDay) time.Time {
	exp := day.sendEnd()
	if n.ExpiresAt != nil && n.ExpiresAt.Before(exp) {
		exp = *n.ExpiresAt
	}
	return exp
}

// judgeReminder answers whether the user still needs today's reminder at now:
// on, full access, a writable account and nothing logged today. The reminder
// hour is not part of it (see reminderHourCame). A user gone since the
// listing is never due.
func (s *Service) judgeReminder(ctx context.Context, userID vo.Id, now time.Time) (reminderDay, model.NotifySettings, bool, error) {
	day, ns, due, err := s.judgeReminderStrict(ctx, userID, now)
	if err != nil {
		return day, ns, false, ignoreNotFound(err)
	}
	return day, ns, due, nil
}

func ignoreNotFound(err error) error {
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return nil
	}
	return err
}

func (s *Service) judgeReminderStrict(ctx context.Context, userID vo.Id, now time.Time) (reminderDay, model.NotifySettings, bool, error) {
	ns, err := s.users.NotifySettings(ctx, userID)
	if err != nil {
		return reminderDay{}, ns, false, err
	}
	loc, err := s.users.Location(ctx, userID)
	if err != nil {
		return reminderDay{}, ns, false, err
	}
	day, due, err := s.judgeWith(ctx, userID, ns, loc, now)
	return day, ns, due, err
}

// judgeWith judges with settings and a location the caller already holds.
func (s *Service) judgeWith(ctx context.Context, userID vo.Id, ns model.NotifySettings, loc *time.Location, now time.Time) (reminderDay, bool, error) {
	day := reminderDayOf(now, loc, ns.To)
	if !ns.Reminder {
		return day, false, nil
	}
	if ok, err := s.users.WriteAccess(ctx, userID, now); err != nil || !ok {
		return day, false, err
	}
	if ok, err := s.users.HasWritableAccount(ctx, userID); err != nil || !ok {
		return day, false, err
	}
	logged, err := s.transactions.LoggedBetween(ctx, userID, day.start, day.end)
	if err != nil {
		return day, false, err
	}
	return day, !logged, nil
}

// openReminderVerdict is the one rule for an existing row, used by the pass,
// update-reminder, dispatch and the list: "" while it is still today's due
// reminder, else why not ("resolved" or "expired"). due is judgeReminder's.
func openReminderVerdict(n *model.Notification, day reminderDay, due bool, now time.Time) string {
	if !due || n.DueAtKey != day.date {
		return "resolved"
	}
	if !now.Before(effectiveExpiry(n, day)) {
		return "expired"
	}
	return ""
}

func reminderStale(n *model.Notification, day reminderDay, due bool, now time.Time) bool {
	return openReminderVerdict(n, day, due, now) != ""
}

// RemindPass resolves open reminders that are no longer due and creates
// today's reminder for each opted-in user whose hour has come. Every judgement
// is made on plain reads first, so a pass where nothing changes opens no
// write transaction; a write re-judges under the user row lock.
func (s *Service) RemindPass(ctx context.Context, now time.Time, fence func(context.Context) error) error {
	open, err := s.repo.UsersWithOpenReminders(ctx)
	if err != nil {
		return err
	}
	for _, userID := range open {
		if err := s.passUser(ctx, userID, func() error { return s.resolveStale(ctx, userID, now, fence) }); err != nil {
			return err
		}
	}

	cands, err := s.users.ReminderCandidates(ctx)
	if err != nil {
		return err
	}
	for _, c := range cands {
		loc := locationOf(c.Timezone)
		day := reminderDayOf(now, loc, c.Settings.To)
		if !reminderHourCame(c.Settings, now, loc) || c.LatestReminderDate >= day.date {
			continue
		}
		if err := s.passUser(ctx, c.UserID, func() error { return s.createReminder(ctx, c, loc, now, fence) }); err != nil {
			return err
		}
	}
	return nil
}

// passUser runs one user's step: a failure is logged and the pass goes on,
// except a lost lease or an ended context, which stop it.
func (s *Service) passUser(ctx context.Context, userID vo.Id, step func() error) error {
	err := step()
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrLeaseLost) || ctx.Err() != nil {
		return err
	}
	slog.Warn("notification reminder failed", "user_id", userID.String(), "err_type", workerErrType(err))
	return nil
}

func (s *Service) resolveStale(ctx context.Context, userID vo.Id, now time.Time, fence func(context.Context) error) error {
	day, _, due, err := s.judgeReminder(ctx, userID, now)
	if err != nil {
		return err
	}
	rows, err := s.repo.OpenReminders(ctx, userID)
	if err != nil {
		return err
	}
	anyStale := false
	for _, n := range rows {
		anyStale = anyStale || reminderStale(n, day, due, now)
	}
	if !anyStale {
		return nil
	}
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := fence(ctx); err != nil {
			return err
		}
		if err := s.users.LockRow(ctx, userID); err != nil {
			return err
		}
		return s.resolveStaleLocked(ctx, userID, now)
	})
}

// resolveStaleLocked re-judges and resolves the user's open reminders that are
// no longer due. The caller holds the user row lock inside its transaction.
func (s *Service) resolveStaleLocked(ctx context.Context, userID vo.Id, now time.Time) error {
	day, _, due, err := s.judgeReminder(ctx, userID, now)
	if err != nil {
		return err
	}
	rows, err := s.repo.OpenReminders(ctx, userID)
	if err != nil {
		return err
	}
	for _, n := range rows {
		if !reminderStale(n, day, due, now) {
			continue
		}
		if _, err := s.repo.ResolveReminderTx(ctx, n.ID, now); err != nil {
			return err
		}
	}
	return nil
}

// createReminder pre-judges with the candidate row's settings and timezone;
// the re-judge under the lock reads them fresh.
func (s *Service) createReminder(ctx context.Context, c model.ReminderCandidate, loc *time.Location, now time.Time, fence func(context.Context) error) error {
	userID := c.UserID
	if !reminderHourCame(c.Settings, now, loc) {
		return nil
	}
	if _, due, err := s.judgeWith(ctx, userID, c.Settings, loc, now); err != nil || !due {
		return ignoreNotFound(err)
	}
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := fence(ctx); err != nil {
			return err
		}
		if err := s.users.LockRow(ctx, userID); err != nil {
			return err
		}
		// A settings write (an opt-out) takes the same lock, so one committed
		// since the unlocked judgement is seen here and none can land before
		// COMMIT.
		day, ns, due, err := s.judgeReminder(ctx, userID, now)
		if err != nil || !due || !reminderHourCame(ns, now, day.loc) {
			return err
		}
		expires := day.sendEnd().UTC()
		activated := now
		n := &model.Notification{
			ID: vo.NewId(), UserID: userID,
			Kind: model.NotificationKindDailyReminder, State: model.NotificationActive,
			DueAtKey: day.date, FirstSeenAt: now, ActivatedAt: &activated, UpdatedAt: now,
			ExpiresAt: &expires,
		}
		inserted, err := s.repo.InsertReminder(ctx, n)
		if err != nil || !inserted {
			return err
		}
		return s.createDeliveries(ctx, n, now)
	})
}

// locationOf falls back to UTC for an absent or unloadable name, like the
// users glue's Location.
func locationOf(tz string) *time.Location {
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

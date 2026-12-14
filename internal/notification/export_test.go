package notification

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
)

// SetTimingsForTest shortens every interval so tests run in milliseconds.
func (w *Worker) SetTimingsForTest(d time.Duration, conflict time.Duration) {
	w.reconcileEvery, w.purgeEvery, w.dispatchEvery, w.remindEvery = d, d, d, d
	w.renewEvery, w.acquireEvery = d, d
	w.botUnknownWait, w.minPollGap = d, d
	w.conflictBackoff = conflict
	w.backoff = []time.Duration{d}
	w.getMeTimeout, w.leaseDuration = 10*d, 10*d
}

func (w *Worker) SetPollWaitsForTest(botUnknown time.Duration, backoff []time.Duration, minGap time.Duration) {
	w.botUnknownWait, w.backoff, w.minPollGap = botUnknown, backoff, minGap
}

func (w *Worker) SetPollSleepForTest(f func(context.Context, time.Duration) bool) { w.pollSleep = f }

func (s *Service) PollConflictForTest() bool {
	s.bot.mu.Lock()
	defer s.bot.mu.Unlock()
	return s.bot.conflict
}

func (s *Service) BotKnownForTest() bool {
	_, ok := s.currentBot()
	return ok
}

var CleanDisplayNameForTest = cleanDisplayName

func (s *Service) SetPollConflictForTest(on bool) { s.setPollConflict(on) }

// UseSenderForTest makes snd the installation's only sender, so a test can
// stand in a provider whose users hold several destinations.
func (s *Service) UseSenderForTest(snd Sender) {
	s.senders = map[string]Sender{snd.Provider(): snd}
}

// AddSenderForTest offers snd's provider next to the configured ones.
func (s *Service) AddSenderForTest(snd Sender) { s.senders[snd.Provider()] = snd }

var NewTelegramSenderForTest = newTelegramSender

var NewWebpushSenderForTest = newWebpushSender

// noVerdictKind is a handler written wrong: it never decides.
type noVerdictKind struct{}

func (noVerdictKind) lifetime(n *model.Notification) (time.Time, bool) {
	if n.ActivatedAt == nil {
		return time.Time{}, false
	}
	return n.ActivatedAt.Add(deliveryLifetime), true
}

func (noVerdictKind) snapshot(context.Context, *model.Notification, time.Time) (any, error) {
	return nil, nil
}

func (noVerdictKind) prepare(context.Context, preparing) (verdict, error) { return verdict{}, nil }

// HandleKindWithNoVerdictForTest registers, for kind, a handler whose prepare
// returns the zero verdict.
func (s *Service) HandleKindWithNoVerdictForTest(kind model.NotificationKind) {
	s.kinds[kind] = noVerdictKind{}
}

// RemoveKindHandlerForTest makes kind an unknown kind for this service, as every
// kind of a newer release is to an older worker.
func (s *Service) RemoveKindHandlerForTest(kind model.NotificationKind) { delete(s.kinds, kind) }

// DropKindForTest makes the service a build that has no handler for kind.
func (s *Service) DropKindForTest(kind model.NotificationKind) { delete(s.kinds, kind) }

// ReminderDayOfForTest exposes reminderDayOf's fields.
func ReminderDayOfForTest(now time.Time, loc *time.Location, to int) (date string, start, end, close time.Time) {
	d := reminderDayOf(now, loc, to)
	return d.date, d.start, d.end, d.close
}

func EffectiveExpiryForTest(n *model.Notification, now time.Time, loc *time.Location, to int) time.Time {
	return effectiveExpiry(n, reminderDayOf(now, loc, to))
}

// ReminderLoopForTest runs the reminder loop alone under the given fence.
func (w *Worker) ReminderLoopForTest(ctx context.Context, fence func(context.Context) error, lost func()) {
	w.reminderLoop(ctx, LeaseHold{Fence: fence}, lost)
}

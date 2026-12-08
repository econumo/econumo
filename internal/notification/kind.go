package notification

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/model"
)

// kindHandler is what the dispatcher needs from one kind of notification.
type kindHandler interface {
	// lifetime is when the notification stops being worth sending; ok is
	// false while it has none (never activated).
	lifetime(n *model.Notification) (end time.Time, ok bool)
	// snapshot reads, inside the caller's read snapshot and before the claim,
	// what prepare judges the notification by.
	snapshot(ctx context.Context, n *model.Notification, now time.Time) (any, error)
	// prepare runs inside the claim transaction, after the checks every kind
	// shares: the row lock, dismissed, the lifetime and the destination.
	prepare(ctx context.Context, p preparing) (verdict, error)
}

type preparing struct {
	n        *model.Notification
	dest     *model.Destination
	now      time.Time
	lifetime time.Time
	// snap is the handler's own snapshot, nil when none was taken (the row
	// was gone or its kind unhandled then).
	snap any
}

type verdictAction int

const (
	// The zero action is no verdict: prepare refuses it, so a handler that
	// forgets to decide can never send an empty message.
	verdictSend verdictAction = iota + 1
	verdictSkip
	verdictWait
)

type verdict struct {
	action verdictAction
	reason string    // verdictSkip: the delivery's error_kind
	next   time.Time // verdictWait: the next attempt
	msg    Message   // verdictSend
}

func sendMessage(msg Message) verdict { return verdict{action: verdictSend, msg: msg} }

func skipDelivery(reason string) verdict { return verdict{action: verdictSkip, reason: reason} }

func waitUntil(next time.Time) verdict { return verdict{action: verdictWait, next: next} }

// handlerOf answers nil for a kind this build does not handle, and for nil.
func (s *Service) handlerOf(n *model.Notification) kindHandler {
	if n == nil {
		return nil
	}
	return s.kinds[n.Kind]
}

// lifetimeOf is the one lifetime rule of hold, park, prepare and, through
// Message.Lifetime, retry. ok is false for an unhandled kind too.
func (s *Service) lifetimeOf(n *model.Notification) (end time.Time, ok bool) {
	h := s.handlerOf(n)
	if h == nil {
		return time.Time{}, false
	}
	return h.lifetime(n)
}

// unhandledRecheck is how long a delivery of a kind this build has no handler
// for waits between looks: a build that handles the kind may hold the lease by then.
const unhandledRecheck = 15 * time.Minute

// unhandledEnd is when such a delivery stops being rescheduled and is
// skipped: the delivery lifetime counted from activation, or from first sight
// for a row never activated.
func unhandledEnd(n *model.Notification) time.Time {
	if n.ActivatedAt != nil {
		return n.ActivatedAt.Add(deliveryLifetime)
	}
	return n.FirstSeenAt.Add(deliveryLifetime)
}

type unhandledWarnings struct {
	mu   sync.Mutex
	last map[model.NotificationKind]time.Time
}

// unhandledWarnDue is whether the warning for kind may be logged at now: at
// most once a minute per kind. It records now when it answers true.
func (s *Service) unhandledWarnDue(kind model.NotificationKind, now time.Time) bool {
	w := &s.unhandled
	w.mu.Lock()
	defer w.mu.Unlock()
	if last, ok := w.last[kind]; ok && now.Before(last.Add(time.Minute)) {
		return false
	}
	if w.last == nil {
		w.last = map[model.NotificationKind]time.Time{}
	}
	w.last[kind] = now
	return true
}

// warnUnhandled logs WARN "notification kind not handled" (notification_id,
// kind) when unhandledWarnDue allows.
func (s *Service) warnUnhandled(n *model.Notification, now time.Time) {
	if s.unhandledWarnDue(n.Kind, now) {
		slog.Warn("notification kind not handled", "notification_id", n.ID.String(), "kind", string(n.Kind))
	}
}

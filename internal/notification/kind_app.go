package notification

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
)

type appKind struct{ s *Service }

func (appKind) lifetime(n *model.Notification) (time.Time, bool) {
	if n.App == nil || n.ActivatedAt == nil {
		return time.Time{}, false
	}
	return minTime(n.App.ExpiresAt, n.ActivatedAt.Add(deliveryLifetime)), true
}

func (appKind) snapshot(context.Context, *model.Notification, time.Time) (any, error) {
	return nil, nil
}

// prepare reads the app's eligibility without a lock: dispatch takes no user
// or client lock after the delivery's. It runs again whenever a delivery
// comes back to pending, so Send turned off, or off and on again, ends a
// delivery that was in flight at the time instead of sending a backlog.
func (k appKind) prepare(ctx context.Context, p preparing) (verdict, error) {
	s, n, now := k.s, p.n, p.now
	active, err := s.users.IsActive(ctx, n.UserID)
	if err != nil {
		return verdict{}, err
	}
	if !active {
		return skipDelivery("inactive"), nil
	}
	if s.apps == nil {
		return waitUntil(now.Add(appHoldRecheck)), nil
	}
	lang := s.language(ctx, n.UserID)
	e, err := s.apps.NotifyEligibility(ctx, n.UserID, n.App.ClientID, lang)
	if err != nil {
		return verdict{}, err
	}
	switch e.State {
	case model.AppNotifyAllowed:
	case model.AppNotifyGone:
		return skipDelivery("app"), nil
	default:
		return waitUntil(now.Add(appHoldRecheck)), nil
	}
	if !e.ApprovalID.Equal(n.App.ApprovalID) {
		return skipDelivery("generation"), nil
	}
	if !model.AppSendEligible(e.Send, e.SendSince, *n.ActivatedAt) {
		return skipDelivery("off"), nil
	}
	view, err := s.timeRange(ctx, n.UserID, now)
	if err != nil {
		return verdict{}, err
	}
	if !view.inWindow(now) {
		return waitUntil(nextWindowCheck(view, now)), nil
	}
	msg, sendable := messageBounds(p.dest, view, now, p.lifetime)
	if !sendable {
		return waitUntil(msg.Deadline), nil
	}
	facts := AppMessageFacts{ClientID: n.App.ClientID, Name: e.Name, Text: n.App.Text, Path: n.App.Path}
	if p.dest.Provider == model.ProviderWebPush {
		push := RenderAppPush(lang, facts, n.ID, msg.Deadline)
		msg.Push = &push
	} else {
		msg.Text = RenderAppNotification(lang, facts, s.appBaseURL)
	}
	return sendMessage(msg), nil
}

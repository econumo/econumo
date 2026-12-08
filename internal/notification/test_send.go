package notification

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const RateScopeTest = "notification-test"

const (
	testSendTimeout = 10 * time.Second
	testLifetime    = 10 * time.Minute
	testSpacing     = 5 * time.Second
	testURL         = "/settings/profile/notifications"
)

func testNotConnected() error {
	return &errs.ValidationError{Msg: "This channel is not connected. Connect it and try again.", MsgCode: errs.CodeNotificationTestNotConnected}
}

// SendTest sends a fixed message through one of the caller's own
// destinations and answers what the provider said. It writes nothing; only
// requests that reach the provider spend the caller's quota.
func (s *Service) SendTest(ctx context.Context, userID vo.Id, req model.SendTestNotificationRequest) (model.SendTestNotificationResult, error) {
	if err := req.Validate(); err != nil {
		return model.SendTestNotificationResult{}, err
	}
	var dest *model.Destination
	var err error
	switch req.Provider {
	case model.ProviderTelegram:
		dest, err = s.telegramTestDestination(ctx, userID)
	case model.ProviderWebPush:
		dest, err = s.pushTestDestination(ctx, userID, req.DeviceId)
	default:
		return model.SendTestNotificationResult{}, channelUnsupported()
	}
	if err != nil {
		return model.SendTestNotificationResult{}, err
	}

	if err := s.tests.enter(userID, dest.ID, s.clock.Now()); err != nil {
		return model.SendTestNotificationResult{}, err
	}
	var next time.Time
	defer func() { s.tests.leave(userID, dest.ID, next) }()
	if s.limiter != nil {
		if err := s.limiter.Allow(ctx, RateScopeTest, userID.String()); err != nil {
			return model.SendTestNotificationResult{}, err
		}
		if err := s.limiter.Reserve(RateScopeTest, userID.String()); err != nil {
			return model.SendTestNotificationResult{}, err
		}
	}
	start := s.clock.Now()
	next = start.Add(testSpacing)

	sendCtx, cancel := context.WithTimeout(ctx, testSendTimeout)
	sendErr := s.senders[dest.Provider].Send(sendCtx, Recipient{
		UserID: userID, DestinationID: dest.ID, Provider: dest.Provider,
		Address: dest.Address, SenderInstanceID: dest.SenderInstanceID, Data: dest.Data,
	}, s.testMessage(ctx, userID, dest.Provider, start))
	cancel()

	var retry SendRetryAfter
	if errors.As(sendErr, &retry) {
		// bounded like the dispatcher's first backoff: a week-long Retry-After
		// must not lock the device out of tests or keep its gate entry
		if until := s.clock.Now().Add(max(testSpacing, min(retry.After, sendBackoff[0]))); until.After(next) {
			next = until
		}
	}
	result := model.TestFailed
	switch {
	case sendErr == nil:
		return model.SendTestNotificationResult{Result: model.TestSent}, nil
	case errors.Is(sendErr, ErrSendGone), errors.Is(sendErr, ErrSendForbidden):
		result = model.TestUnreachable
	}
	attrs := []any{"provider", dest.Provider, "destination_id", dest.ID.String(), "err_type", sendErrType(sendErr)}
	var status SendStatus
	if errors.As(sendErr, &status) {
		attrs = append(attrs, "http_status", status.HTTPStatus())
	}
	slog.WarnContext(ctx, "notification test send failed", attrs...)
	return model.SendTestNotificationResult{Result: result}, nil
}

// telegramTestDestination needs the bot identity, not a reachable poller: a
// polling conflict does not stop sending.
func (s *Service) telegramTestDestination(ctx context.Context, userID vo.Id) (*model.Destination, error) {
	sender := s.senders[model.ProviderTelegram]
	if sender == nil {
		return nil, telegramUnavailable()
	}
	instance, ok := sender.SenderInstance()
	if !ok {
		return nil, telegramUnavailable()
	}
	dests, err := s.destinations.Destinations(ctx, userID, model.ProviderTelegram)
	if err != nil {
		return nil, deviceStorageError(err)
	}
	for _, d := range dests {
		if d.SenderInstanceID == instance {
			return &d, nil
		}
	}
	return nil, testNotConnected()
}

// pushTestDestination looks the device up among the caller's own devices
// only, so another user's id reads exactly like a missing one.
func (s *Service) pushTestDestination(ctx context.Context, userID vo.Id, deviceID string) (*model.Destination, error) {
	if s.senders[model.ProviderWebPush] == nil {
		return nil, pushUnavailable()
	}
	id, err := vo.ParseId(deviceID)
	if err != nil {
		return nil, testNotConnected()
	}
	dests, err := s.destinations.Destinations(ctx, userID, model.ProviderWebPush)
	if err != nil {
		return nil, deviceStorageError(err)
	}
	for _, d := range dests {
		if !d.ID.Equal(id) {
			continue
		}
		state, err := s.deviceState(ctx, userID, d)
		if err != nil {
			return nil, deviceStorageError(err)
		}
		if state != model.PushDeviceActive {
			break
		}
		return &d, nil
	}
	return nil, testNotConnected()
}

func (s *Service) testMessage(ctx context.Context, userID vo.Id, provider string, now time.Time) Message {
	lang := s.language(ctx, userID)
	expires := now.Add(testLifetime)
	msg := Message{Lifetime: expires, Deadline: expires}
	body := i18n.T(lang, "notifications.test.message", nil)
	if provider == model.ProviderWebPush {
		msg.Push = &PushContent{
			Tag:     "econumo-test-" + vo.NewId().String(),
			Title:   i18n.T(lang, "notifications.test.title", nil),
			Body:    body,
			URL:     testURL,
			Expires: expires.Unix(),
		}
	} else {
		msg.Text = body
	}
	return msg
}

// testGate admits at most one test per user at a time, and one per
// destination every testSpacing (longer after the provider asked to wait).
// It is process-local, like the limiter.
type testGate struct {
	mu    sync.Mutex
	users map[vo.Id]*userTests
}

type userTests struct {
	busy bool
	next map[vo.Id]time.Time
}

func newTestGate() *testGate { return &testGate{users: map[vo.Id]*userTests{}} }

func (g *testGate) enter(userID, destID vo.Id, now time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.prune(now)
	u := g.users[userID]
	if u == nil {
		u = &userTests{next: map[vo.Id]time.Time{}}
		g.users[userID] = u
	}
	if u.busy {
		return errs.NewTooManyRequestsRetryAfter(ratelimit.Message, int(testSpacing/time.Second))
	}
	if next, ok := u.next[destID]; ok && now.Before(next) {
		return errs.NewTooManyRequestsRetryAfter(ratelimit.Message, int((next.Sub(now)+time.Second-1)/time.Second))
	}
	u.busy = true
	return nil
}

// leave ends the user's test; a zero next means nothing was sent, so the
// destination keeps the spacing it had.
func (g *testGate) leave(userID, destID vo.Id, next time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	u := g.users[userID]
	if u == nil {
		return
	}
	u.busy = false
	if next.After(u.next[destID]) {
		u.next[destID] = next
	}
}

func (g *testGate) prune(now time.Time) {
	for userID, u := range g.users {
		for destID, next := range u.next {
			if !now.Before(next) {
				delete(u.next, destID)
			}
		}
		if !u.busy && len(u.next) == 0 {
			delete(g.users, userID)
		}
	}
}

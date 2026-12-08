package notification

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// recipientView is one reconciliation's clock and rule for one warned user.
type recipientView struct {
	enabled bool
	inbox   bool
	from    int
	to      int
	loc     *time.Location
	today   time.Time
	until   time.Time
}

// timeRange is the recipient's range of hours and clock, read from the user's
// settings and location only: unlike a low-balance warning's view it does not
// depend on the low balance switch.
func (s *Service) timeRange(ctx context.Context, userID vo.Id, now time.Time) (recipientView, error) {
	ns, err := s.users.NotifySettings(ctx, userID)
	if err != nil {
		return recipientView{}, err
	}
	loc, err := s.users.Location(ctx, userID)
	if err != nil {
		return recipientView{}, err
	}
	today, until := localDay(now, loc)
	return recipientView{inbox: ns.Inbox, from: ns.From, to: ns.To, loc: loc, today: today, until: until}, nil
}

func (v recipientView) inWindow(now time.Time) bool {
	h := now.In(v.loc).Hour()
	return h >= v.from && h < v.to
}

// localDay returns today and the projection window end as calendar midnights
// in the repo's wall clock (UTC-typed, like spent_at), from the user's local
// date.
func localDay(now time.Time, loc *time.Location) (today, until time.Time) {
	y, m, d := now.In(loc).Date()
	today = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return today, today.AddDate(0, 0, model.NotifyLookAheadDays+1)
}

// messageBounds is the lifetime and deadline of a message to dest: a push is
// also bounded by the close of the recipient's window. sendable is false for
// a push too close to its deadline to be worth sending.
func messageBounds(dest *model.Destination, view recipientView, now, lifetime time.Time) (msg Message, sendable bool) {
	msg = Message{Lifetime: lifetime, Deadline: lifetime}
	if dest.Provider == model.ProviderWebPush {
		local := now.In(view.loc)
		if closes := time.Date(local.Year(), local.Month(), local.Day(), view.to, 0, 0, 0, view.loc); closes.Before(lifetime) {
			msg.Deadline = closes
		}
		if _, ok := pushTTL(now, msg.Deadline); !ok {
			return msg, false
		}
	}
	return msg, true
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

package repo

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// ReminderCandidates lists the active users who opted in to the daily
// reminder. Settings go through the model's own option parsing, so the
// defaults and the hour clamp match every other read.
func (r *Repo) ReminderCandidates(ctx context.Context) ([]model.ReminderCandidate, error) {
	rows, err := r.q.ListReminderCandidates(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]model.ReminderCandidate, 0, len(rows))
	for _, row := range rows {
		id, err := vo.ParseId(row.ID)
		if err != nil {
			return nil, err
		}
		on := "1"
		u := &model.User{}
		for name, value := range map[string]*string{
			model.OptionNotifyLowBalance:   row.NotifyLowBalance,
			model.OptionNotifyInbox:        row.NotifyInbox,
			model.OptionNotifyFrom:         row.NotifyFrom,
			model.OptionNotifyTo:           row.NotifyTo,
			model.OptionNotifyReminderHour: row.NotifyReminderHour,
			model.OptionNotifyReminder:     &on,
		} {
			if value != nil {
				u.Options = append(u.Options, model.NewUserOption(id, name, value, time.Time{}))
			}
		}
		c := model.ReminderCandidate{UserID: id, Timezone: row.Timezone, Settings: u.NotifySettings()}
		if row.LatestReminderDate != nil {
			c.LatestReminderDate = *row.LatestReminderDate
		}
		out = append(out, c)
	}
	return out, nil
}

// HasWritableAccount: the user owns a live account or holds an accepted admin
// or user grant on one.
func (r *Repo) HasWritableAccount(ctx context.Context, userID vo.Id) (bool, error) {
	return r.q.HasWritableAccount(ctx, r.db(ctx), userID.String())
}

// IsMarkedForDeletion: the user carries a deletion mark (a marked user is
// reminded of nothing).
func (r *Repo) IsMarkedForDeletion(ctx context.Context, userID vo.Id) (bool, error) {
	return r.q.IsUserMarkedForDeletion(ctx, r.db(ctx), userID.String())
}

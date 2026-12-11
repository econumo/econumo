package authserver

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	defaultActivityPageSize = 50
	activityDayCount        = 92
)

// AccountVisibility says which accounts a user can open now; internal/server
// wires the account feature in.
type AccountVisibility interface {
	AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
}

func (s *Service) SetActivity(repo ActivityRepository, accounts AccountVisibility) {
	s.activity, s.accounts = repo, accounts
}

// ListAppActivity reads only the caller's own rows: the filter, the options
// and the cursor are all checked against them, never against clients.
func (s *Service) ListAppActivity(ctx context.Context, userID, tokenID vo.Id, req model.GetAppActivityListRequest) (*model.GetAppActivityListResult, error) {
	if err := s.requireLiveSession(ctx, userID, tokenID); err != nil {
		return nil, err
	}
	if s.activity == nil || s.accounts == nil {
		return nil, errors.New("authserver: activity log not configured")
	}
	loc := reqctx.Location(ctx)
	tz := loc.String()
	var after *activityCursor
	if req.Cursor != "" {
		c, ok := decodeActivityCursor(req.Cursor)
		if !ok || c.U != userID.String() || c.A != req.AppID || c.Z != tz {
			return nil, cursorInvalid()
		}
		after = &c
	}

	apps, err := s.activity.ActivityClients(ctx, userID)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(apps, func(a, b model.AppActivityApp) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID.String(), b.ID.String()))
	})
	res := &model.GetAppActivityListResult{Items: []model.AppActivityItem{}, Apps: apps, Timezone: tz}
	if res.Apps == nil {
		res.Apps = []model.AppActivityApp{}
	}

	pageSize := cmp.Or(s.activityPageSize, defaultActivityPageSize)
	q := model.AppActivityQuery{UserID: userID, Days: model.ActivityDays(s.clock.Now(), loc, activityDayCount), Limit: pageSize + 1}
	if req.AppID != "" {
		id, err := vo.ParseId(req.AppID)
		if err != nil || !slices.ContainsFunc(apps, func(a model.AppActivityApp) bool { return a.ID == id }) {
			return res, nil
		}
		q.ClientID = &id
	}
	if after != nil {
		q.Watermark = vo.MustParseId(after.W)
		t, _ := time.Parse(time.DateTime, after.T)
		q.After = &model.AppActivityPosition{At: t, ID: after.I}
	} else {
		wm, ok, err := s.activity.ActivityWatermark(ctx, userID)
		if err != nil || !ok {
			return res, err
		}
		q.Watermark = wm
	}

	entries, err := s.activity.ListActivity(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(entries) > pageSize {
		last := entries[pageSize-1]
		next := encodeActivityCursor(activityCursor{V: activityCursorVersion, U: userID.String(), A: req.AppID, Z: tz,
			W: q.Watermark.String(), T: last.SortAt.UTC().Format(time.DateTime), I: last.SortID})
		res.NextCursor = &next
		entries = entries[:pageSize]
	}
	visible, err := s.visibleAccounts(ctx, userID, entries)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		res.Items = append(res.Items, activityItem(e, loc, visible))
	}
	return res, nil
}

// visibleAccounts asks once per page, with the viewer's current access, so a
// deleted or no longer shared account is plain text.
func (s *Service) visibleAccounts(ctx context.Context, userID vo.Id, entries []model.AppActivityEntry) (map[string]bool, error) {
	if !slices.ContainsFunc(entries, func(e model.AppActivityEntry) bool { return e.ResourceType == activity.SubjectAccount }) {
		return nil, nil
	}
	ids, err := s.accounts.AvailableAccountIDs(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id.String()] = true
	}
	return out, nil
}

func activityItem(e model.AppActivityEntry, loc *time.Location, visible map[string]bool) model.AppActivityItem {
	local := e.SortAt.In(loc)
	it := model.AppActivityItem{ClientID: e.ClientID.String(), AppName: e.AppName, Source: string(e.Source), Subject: string(e.Subject), Verb: string(e.Verb),
		At: local.Format(time.DateTime), Count: e.Count}
	if e.Kind == activity.KindRead {
		it.Type, it.Day = "reads", e.Day
		it.Counts = &model.AppActivityCounts{OK: e.OK, Refused: e.Refused, Failed: e.Failed}
		return it
	}
	outcome := string(e.Outcome)
	it.Type, it.Day, it.Outcome = "write", local.Format(time.DateOnly), &outcome
	if e.ResourceType == activity.SubjectAccount && visible[e.ResourceID] {
		it.Link = &model.AppActivityLink{Type: string(activity.SubjectAccount), ID: e.ResourceID}
	}
	return it
}

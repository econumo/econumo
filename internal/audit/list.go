package audit

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	defaultPageSize = 50
	dayCount        = 92
)

// ListEvents reads only the caller's own rows: the filter, the options
// and the cursor are all checked against them, never against clients.
func (s *Service) ListEvents(ctx context.Context, userID, tokenID vo.Id, req model.GetAuditEventListRequest) (*model.GetAuditEventListResult, error) {
	live, err := s.sessions.IsLiveSession(ctx, userID, tokenID)
	if err != nil {
		return nil, err
	}
	if !live {
		return nil, errs.NewUnauthorized("Invalid access token")
	}
	loc := reqctx.Location(ctx)
	tz := loc.String()
	var after *cursor
	if req.Cursor != "" {
		c, ok := decodeCursor(req.Cursor)
		if !ok || c.U != userID.String() || c.A != req.AppID || c.Z != tz {
			return nil, cursorInvalid()
		}
		after = &c
	}

	apps, err := s.repo.Clients(ctx, userID)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(apps, func(a, b model.AuditEventApp) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID.String(), b.ID.String()))
	})
	res := &model.GetAuditEventListResult{Items: []model.AuditEventItem{}, Apps: apps, Timezone: tz}
	if res.Apps == nil {
		res.Apps = []model.AuditEventApp{}
	}

	pageSize := cmp.Or(s.pageSize, defaultPageSize)
	q := model.AuditEventQuery{UserID: userID, Days: model.AuditDays(s.clock.Now(), loc, dayCount), Limit: pageSize + 1}
	if req.AppID != "" {
		id, err := vo.ParseId(req.AppID)
		if err != nil || !slices.ContainsFunc(apps, func(a model.AuditEventApp) bool { return a.ID == id }) {
			return res, nil
		}
		q.ClientID = &id
	}
	if after != nil {
		q.Watermark = vo.MustParseId(after.W)
		t, _ := time.Parse(time.DateTime, after.T)
		q.After = &model.AuditEventPosition{At: t, ID: after.I}
	} else {
		wm, ok, err := s.repo.Watermark(ctx, userID)
		if err != nil || !ok {
			return res, err
		}
		q.Watermark = wm
	}

	entries, err := s.repo.ListEvents(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(entries) > pageSize {
		last := entries[pageSize-1]
		next := encodeCursor(cursor{V: cursorVersion, U: userID.String(), A: req.AppID, Z: tz,
			W: q.Watermark.String(), T: last.SortAt.UTC().Format(time.DateTime), I: last.SortID})
		res.NextCursor = &next
		entries = entries[:pageSize]
	}
	visible, err := s.visibleAccounts(ctx, userID, entries)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		res.Items = append(res.Items, eventItem(e, loc, visible))
	}
	return res, nil
}

// visibleAccounts asks once per page, with the viewer's current access, so a
// deleted or no longer shared account is plain text.
func (s *Service) visibleAccounts(ctx context.Context, userID vo.Id, entries []model.AuditEventEntry) (map[string]bool, error) {
	if !slices.ContainsFunc(entries, func(e model.AuditEventEntry) bool { return e.ResourceType == activity.SubjectAccount }) {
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

func eventItem(e model.AuditEventEntry, loc *time.Location, visible map[string]bool) model.AuditEventItem {
	local := e.SortAt.In(loc)
	it := model.AuditEventItem{ClientID: e.ClientID.String(), AppName: e.AppName, Source: string(e.Source), Subject: string(e.Subject), Verb: string(e.Verb),
		At: local.Format(time.DateTime), Count: e.Count}
	if e.Kind == activity.KindRead {
		it.Type, it.Day = "reads", e.Day
		it.Counts = &model.AuditEventCounts{OK: e.OK, Refused: e.Refused, Failed: e.Failed}
		return it
	}
	outcome := string(e.Outcome)
	it.Type, it.Day, it.Outcome = "write", local.Format(time.DateOnly), &outcome
	if e.ResourceType == activity.SubjectAccount && visible[e.ResourceID] {
		it.Link = &model.AuditEventLink{Type: string(activity.SubjectAccount), ID: e.ResourceID}
	}
	return it
}

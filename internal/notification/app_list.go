package notification

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// ListAppNotifications returns the user's active, unexpired app notifications
// of apps that may notify now and whose Send is on, newest activation first,
// with each listed app's name, logo and icon; nothing while the Inbox switch
// is off. Only a live session may read it.
func (s *Service) ListAppNotifications(ctx context.Context, userID, tokenID vo.Id) (*model.GetAppNotificationListResult, error) {
	if err := s.requireLiveSession(ctx, userID, tokenID); err != nil {
		return nil, err
	}
	res := &model.GetAppNotificationListResult{Items: []model.AppNotificationItem{}, Apps: map[string]model.AppNotificationApp{}}
	if s.apps == nil {
		return res, nil
	}
	err := s.tx.WithReadSnapshot(ctx, func(ctx context.Context) error {
		ns, err := s.users.NotifySettings(ctx, userID)
		if err != nil || !ns.Inbox {
			return err
		}
		facts, err := s.apps.NotifyingApps(ctx, userID, reqctx.Language(ctx))
		if err != nil {
			return err
		}
		apps := make(map[vo.Id]model.AppNotifyFacts, len(facts))
		for _, f := range facts {
			apps[f.ClientID] = f
		}
		rows, err := s.repo.ListActiveApp(ctx, userID, s.clock.Now())
		if err != nil {
			return err
		}
		for _, n := range rows {
			f, ok := apps[n.App.ClientID]
			if !ok || !f.Send || !f.ApprovalID.Equal(n.App.ApprovalID) {
				continue
			}
			res.Items = append(res.Items, model.AppNotificationItem{
				ID: n.ID.String(), AppID: f.ClientID.String(), Text: n.App.Text, Path: n.App.Path,
				ExpiresAt: n.App.ExpiresAt.UTC().Format(datetime.Layout),
			})
			res.Apps[f.ClientID.String()] = model.AppNotificationApp{Name: f.Name, Logo: f.Logo, Icon: f.Icon}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

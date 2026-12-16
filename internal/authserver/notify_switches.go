package authserver

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// SetAppNotifySwitches sets the user's switches of an app approved to notify;
// an approval without the notifications permission is refused. Send off skips
// what is still pending. Every switch off withdraws the permission, as the SPA
// shows them under Allow notifications: every stored notification of the app
// for the user goes, dismissed ones included, so their ids are free.
func (s *Service) SetAppNotifySwitches(ctx context.Context, userID, tokenID vo.Id, req model.SetAppNotificationsRequest) (model.AppView, error) {
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppView{}, err
	}
	id := vo.MustParseId(req.ID)
	reqctx.AddLogAttr(ctx, "client_id", id.String())
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.lockLiveSession(ctx, userID, tokenID); err != nil {
			return err
		}
		if err := s.repo.ShareLockClient(ctx, id); err != nil {
			return fetchError(err)
		}
		c, err := s.visibleApp(ctx, userID, id)
		if err != nil {
			return err
		}
		if s.excluded(c) {
			return appNotForServer()
		}
		in, err := s.repo.GetInstall(ctx, userID, id)
		if isNotFound(err) {
			in, err = nil, nil
		}
		if err != nil {
			return err
		}
		// The settings popup can be opened before the app's first launch.
		if in == nil {
			if in, err = s.materializeOperatorApproval(ctx, userID, c, nil); err != nil {
				return err
			}
		}
		if in == nil || !in.Covers(c.App.Manifest.Asks(c.App.Origin)) {
			return appNotApproved()
		}
		if !notifyApproved(in) {
			return appNotificationsNotApproved()
		}
		// Status absent keeps the stored one, except with Send and Dot both
		// off: a client that knows only those two still withdraws, as
		// AppNotifyFieldError reads an absent status in notify.
		sw := model.AppNotificationSettings{Send: *req.Send, Dot: *req.Dot, Status: in.NotifyStatus && (*req.Send || *req.Dot)}
		if req.Status != nil {
			sw.Status = *req.Status
		}
		now := s.clock.Now().UTC().Truncate(time.Second)
		n, err := s.repo.SetNotifySwitches(ctx, userID, id, sw, now.Add(time.Second), now)
		if err != nil {
			return err
		}
		if n == 0 {
			return appNotApproved()
		}
		if sw.AllOff() {
			if err := s.dropAppNotifications(ctx, id, &userID); err != nil {
				return err
			}
			granted := in.Granted.Without(model.PermissionNotifications)
			if n, err = s.repo.SetGrantedPermissions(ctx, userID, id, *in.ApprovalID, granted, nil, now); err != nil {
				return err
			}
			if n == 0 {
				return appNotApproved()
			}
			return nil
		}
		if !sw.Send && s.notifications != nil {
			return s.notifications.SkipPending(ctx, id, userID)
		}
		return nil
	})
	if err != nil {
		return model.AppView{}, err
	}
	return s.viewApp(ctx, userID, id)
}

// appDots answers, per app, whether its launcher dot shows. It reads the
// stored approval, never the manifest, and not notify_send_since: a notice
// stored while Send was off still shows its dot.
func (s *Service) appDots(ctx context.Context, userID vo.Id, apps []model.VisibleApp, now time.Time) (map[vo.Id]bool, error) {
	dots := map[vo.Id]bool{}
	if s.notifications == nil {
		return dots, nil
	}
	approval := map[vo.Id]vo.Id{}
	for _, a := range apps {
		if notifyApproved(a.Install) && a.Install.NotifyDot && !s.inert(&a.Client) && !s.excluded(&a.Client) {
			approval[a.Client.ID] = *a.Install.ApprovalID
		}
	}
	if len(approval) == 0 {
		return dots, nil
	}
	granted, err := s.repo.ListGrantedClientIDs(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	waiting, err := s.notifications.Waiting(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	live := map[vo.Id]bool{}
	for _, id := range granted {
		live[id] = true
	}
	for _, p := range waiting {
		if want, ok := approval[p.ClientID]; ok && live[p.ClientID] && want.Equal(p.ApprovalID) {
			dots[p.ClientID] = true
		}
	}
	return dots, nil
}

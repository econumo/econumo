package authserver

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// SetAppPermissions switches one optional permission of an approved app on or
// off under the same approval: its tokens keep working, and the request gate
// reads the new set on their next call. The new set is the stored one with
// that name changed, so two popups switching different names both stick.
func (s *Service) SetAppPermissions(ctx context.Context, userID, tokenID vo.Id, req model.SetAppPermissionsRequest) (model.AppView, error) {
	if err := model.AppNotifyFieldError(req.Notify); err != nil {
		return model.AppView{}, err
	}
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
		// Before the approval check: an approval a manifest change cleared
		// must read as changed, which sends the user to review it again.
		asks := c.App.Manifest.Asks(c.App.Origin)
		if shown, err := model.ParseRequestedPermissions(req.Permissions); err != nil || shown != asks.Requested {
			return manifestChanged()
		}
		in, err := s.repo.GetInstall(ctx, userID, id)
		if isNotFound(err) {
			in, err = nil, nil
		}
		if err != nil {
			return err
		}
		if in == nil {
			if in, err = s.materializeOperatorApproval(ctx, userID, c, nil); err != nil {
				return err
			}
		}
		if in == nil || in.ApprovalID == nil || !in.Covers(asks) {
			return appNotApproved()
		}
		if err := req.SwitchFieldError(); err != nil {
			return err
		}
		p, err := asks.Requested.SwitchableIn("permission", req.Permission)
		if err != nil {
			return err
		}
		granted := in.Granted.Without(p)
		if *req.On {
			granted = in.Granted.With(p)
		}
		if err := aiNeedsGlobal(granted, c); err != nil {
			return err
		}
		if granted == in.Granted {
			// A retry, or another device granted it first: the choice still stands.
			if *req.On && p == model.PermissionNotifications {
				return s.restoreNotifyChoice(ctx, userID, id, req.Notify, in)
			}
			return nil
		}
		var since *time.Time
		had, has := in.Granted.Has(model.PermissionNotifications), granted.Has(model.PermissionNotifications)
		if had && !has {
			if err := s.dropAppNotifications(ctx, id, &userID); err != nil {
				return err
			}
		}
		now := s.clock.Now().UTC().Truncate(time.Second)
		if has && !had {
			next := now.Add(time.Second)
			since = &next
		}
		n, err := s.repo.SetGrantedPermissions(ctx, userID, id, *in.ApprovalID, granted, since, now)
		if err != nil {
			return err
		}
		if n == 0 {
			return appNotApproved()
		}
		if has && !had {
			return s.applyNotifyChoice(ctx, userID, id, req.Notify, granted)
		}
		return nil
	})
	if err != nil {
		return model.AppView{}, err
	}
	return s.viewApp(ctx, userID, id)
}

// applyNotifyChoice stores the switches chosen with a grant of notifications,
// in the grant's transaction: the grant turns every switch on, and a Send
// meant to stay off must never be on in between.
func (s *Service) applyNotifyChoice(ctx context.Context, userID, clientID vo.Id, n *model.AppNotifyChoice, granted model.PermissionSet) error {
	allOn := model.AppNotificationSettings{Send: true, Dot: true, Status: true}
	if n == nil || !granted.Has(model.PermissionNotifications) {
		return nil
	}
	sw := n.Over(allOn)
	if sw == allOn {
		return nil
	}
	now := s.clock.Now().UTC().Truncate(time.Second)
	_, err := s.repo.SetNotifySwitches(ctx, userID, clientID, sw, now.Add(time.Second), now)
	return err
}

// restoreNotifyChoice applies a choice sent with a grant the install already
// holds. Unlike a fresh grant the switches may be anything, so Send going off
// also skips what is still pending, as set-app-notifications does.
func (s *Service) restoreNotifyChoice(ctx context.Context, userID, clientID vo.Id, n *model.AppNotifyChoice, in *model.OAuthAppInstall) error {
	if n == nil || !notifyApproved(in) {
		return nil
	}
	sw := n.Over(in.NotifySwitches())
	if sw == in.NotifySwitches() {
		return nil
	}
	now := s.clock.Now().UTC().Truncate(time.Second)
	if _, err := s.repo.SetNotifySwitches(ctx, userID, clientID, sw, now.Add(time.Second), now); err != nil {
		return err
	}
	if !n.Send && in.NotifySend && s.notifications != nil {
		return s.notifications.SkipPending(ctx, clientID, userID)
	}
	return nil
}

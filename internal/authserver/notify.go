package authserver

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func appNotificationsNotApproved() error {
	return coded("This app isn't approved to send notifications.", errs.CodeAuthServerAppNotificationsNotApproved)
}

func invalidToken() error { return errs.NewUnauthorized("Invalid access token") }

// notifyApproved reads the stored approval only: a manifest that stopped
// asking for notifications is not consulted, because a real refresh would have
// invalidated the approval already.
func notifyApproved(in *model.OAuthAppInstall) bool {
	return in != nil && in.State == model.AppInstallApproved && in.Approved != nil &&
		in.Granted.Has(model.PermissionNotifications) && in.ApprovalID != nil
}

func (s *Service) notifyInstall(ctx context.Context, userID, clientID vo.Id) (*model.OAuthAppInstall, error) {
	in, err := s.repo.GetInstall(ctx, userID, clientID)
	if isNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !notifyApproved(in) {
		return nil, nil
	}
	return in, nil
}

func (s *Service) LockForNotify(ctx context.Context, userID, clientID, tokenID vo.Id) (model.AppNotifyAccess, error) {
	if !s.Enabled() {
		return model.AppNotifyAccess{}, invalidToken()
	}
	if err := s.repo.ShareLockClient(ctx, clientID); err != nil {
		if isNotFound(err) {
			return model.AppNotifyAccess{}, invalidToken()
		}
		return model.AppNotifyAccess{}, err
	}
	grantID, ok, err := s.creds.OAuthTokenGrant(ctx, userID, tokenID)
	if err != nil {
		return model.AppNotifyAccess{}, err
	}
	if !ok {
		return model.AppNotifyAccess{}, invalidToken()
	}
	g, err := s.repo.GetGrant(ctx, grantID)
	if isNotFound(err) {
		return model.AppNotifyAccess{}, invalidToken()
	}
	if err != nil {
		return model.AppNotifyAccess{}, err
	}
	if !g.IsLive(s.clock.Now()) || !g.UserID.Equal(userID) || !g.ClientID.Equal(clientID) {
		return model.AppNotifyAccess{}, invalidToken()
	}
	c, err := s.repo.GetClient(ctx, clientID)
	if isNotFound(err) {
		return model.AppNotifyAccess{}, invalidToken()
	}
	if err != nil {
		return model.AppNotifyAccess{}, err
	}
	if c.App == nil || s.inert(c) || s.excluded(c) {
		return model.AppNotifyAccess{}, invalidToken()
	}
	in, err := s.notifyInstall(ctx, userID, clientID)
	if err != nil {
		return model.AppNotifyAccess{}, err
	}
	if in == nil {
		return model.AppNotifyAccess{}, appNotificationsNotApproved()
	}
	return model.AppNotifyAccess{ApprovalID: *in.ApprovalID, Send: in.NotifySend, Dot: in.NotifyDot, SendSince: in.NotifySendSince}, nil
}

func (s *Service) LockForDismiss(ctx context.Context, _, clientID vo.Id) error {
	if err := s.repo.ShareLockClient(ctx, clientID); err != nil {
		if isNotFound(err) {
			return appNotFound()
		}
		return err
	}
	return nil
}

func (s *Service) NotifyEligibility(ctx context.Context, userID, clientID vo.Id, lang string) (model.AppNotifyEligibility, error) {
	if !s.Enabled() {
		return model.AppNotifyEligibility{State: model.AppNotifyHeld}, nil
	}
	gone := model.AppNotifyEligibility{State: model.AppNotifyGone}
	c, err := s.repo.GetClient(ctx, clientID)
	if isNotFound(err) {
		return gone, nil
	}
	if err != nil {
		return model.AppNotifyEligibility{}, err
	}
	if c.App == nil {
		return gone, nil
	}
	if s.inert(c) || s.excluded(c) {
		return model.AppNotifyEligibility{State: model.AppNotifyHeld}, nil
	}
	in, err := s.notifyInstall(ctx, userID, clientID)
	if err != nil {
		return model.AppNotifyEligibility{}, err
	}
	if in == nil {
		return gone, nil
	}
	return model.AppNotifyEligibility{State: model.AppNotifyAllowed, ApprovalID: *in.ApprovalID, Send: in.NotifySend,
		SendSince: in.NotifySendSince, Name: c.App.Manifest.LocalizedName(lang)}, nil
}

func (s *Service) NotifyingApps(ctx context.Context, userID vo.Id, lang string) ([]model.AppNotifyFacts, error) {
	out := []model.AppNotifyFacts{}
	if !s.Enabled() {
		return out, nil
	}
	apps, err := s.repo.ListVisibleApps(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		if s.inert(&a.Client) || s.excluded(&a.Client) || !notifyApproved(a.Install) {
			continue
		}
		v := s.appView(a.Client, a.Logo, a.Install, lang)
		out = append(out, model.AppNotifyFacts{ClientID: a.Client.ID, ApprovalID: *a.Install.ApprovalID, Name: v.Name,
			Logo: v.Logo, Icon: v.Icon, Send: a.Install.NotifySend, Dot: a.Install.NotifyDot})
	}
	return out, nil
}

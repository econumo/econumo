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

// lockAppGrant admits an app token's call under the caller's user row lock: it
// takes the client share lock, then requires the token's grant to be a live app
// grant of this user and client, on an embeddable client that is neither inert
// nor excluded, issued under the install's current approval. Anything else is
// the frozen 401: a token outliving its approval reaches nothing.
func (s *Service) lockAppGrant(ctx context.Context, userID, clientID, tokenID vo.Id) (*model.OAuthAppInstall, *model.OAuthClient, error) {
	if !s.Enabled() {
		return nil, nil, invalidToken()
	}
	if err := s.repo.ShareLockClient(ctx, clientID); err != nil {
		if isNotFound(err) {
			return nil, nil, invalidToken()
		}
		return nil, nil, err
	}
	grantID, ok, err := s.creds.OAuthTokenGrant(ctx, userID, tokenID)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, invalidToken()
	}
	g, err := s.repo.GetGrant(ctx, grantID)
	if isNotFound(err) {
		return nil, nil, invalidToken()
	}
	if err != nil {
		return nil, nil, err
	}
	if !g.IsLive(s.clock.Now()) || !g.UserID.Equal(userID) || !g.ClientID.Equal(clientID) ||
		g.Scope != model.TokenScopeApp || g.ApprovalID == nil {
		return nil, nil, invalidToken()
	}
	c, err := s.repo.GetClient(ctx, clientID)
	if isNotFound(err) {
		return nil, nil, invalidToken()
	}
	if err != nil {
		return nil, nil, err
	}
	if c.App == nil || s.inert(c) || s.excluded(c) {
		return nil, nil, invalidToken()
	}
	in, err := s.repo.GetInstall(ctx, userID, clientID)
	if isNotFound(err) {
		return nil, nil, invalidToken()
	}
	if err != nil {
		return nil, nil, err
	}
	if in.State != model.AppInstallApproved || in.ApprovalID == nil || !in.ApprovalID.Equal(*g.ApprovalID) {
		return nil, nil, invalidToken()
	}
	return in, c, nil
}

// LockForNotify: a stale approval is the frozen 401, a current one without
// notifications the coded refusal an app can match on.
func (s *Service) LockForNotify(ctx context.Context, userID, clientID, tokenID vo.Id) (model.AppNotifyAccess, error) {
	in, _, err := s.lockAppGrant(ctx, userID, clientID, tokenID)
	if err != nil {
		return model.AppNotifyAccess{}, err
	}
	if !notifyApproved(in) {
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
		v := s.appView(a.Client, a.Logo, a.Install, nil, lang)
		out = append(out, model.AppNotifyFacts{ClientID: a.Client.ID, ApprovalID: *a.Install.ApprovalID, Name: v.Name,
			Logo: v.Logo, Icon: v.Icon, Send: a.Install.NotifySend, Dot: a.Install.NotifyDot})
	}
	return out, nil
}

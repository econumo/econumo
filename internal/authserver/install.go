package authserver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

func coded(msg, code string) error { return &errs.ValidationError{Msg: msg, MsgCode: code} }

func serverDisabled() error {
	return coded("Connecting apps is not available on this server.", errs.CodeAuthServerDisabled)
}

func userAppNotFound() error { return coded("App not found.", errs.CodeAuthServerAppNotFound) }

func appNotForServer() error {
	return coded("This app isn't available on this server.", errs.CodeAuthServerAppNotForServer)
}

func manifestChanged() error {
	return coded("The app changed since you looked at it. Review it again.", errs.CodeAuthServerManifestChanged)
}

func aiNotAllowed() error {
	return coded("Only official apps can use AI.", errs.CodeAuthServerAppAINotAllowed)
}

func isAINotAllowed(err error) bool {
	v, ok := errs.AsValidation(err)
	return ok && v.MsgCode == errs.CodeAuthServerAppAINotAllowed
}

// aiNeedsGlobal refuses a set holding ai unless c, the client it is stored or
// approved for, is global (c is nil for an address no client has): an app's AI
// requests run on the operator's provider, so only an app the operator made
// global may ask for them.
func aiNeedsGlobal(asks model.PermissionSet, c *model.OAuthClient) error {
	if asks.Has(model.PermissionAI) && (c == nil || !c.IsGlobal) {
		return aiNotAllowed()
	}
	return nil
}

func fetchError(err error) error {
	switch {
	case errors.Is(err, ErrManifestUnavailable):
		return coded("Econumo couldn't load this app. Check the address and try again.", errs.CodeAuthServerManifestUnavailable)
	case errors.Is(err, ErrManifestInvalid):
		return coded("This address doesn't serve a valid Econumo app.", errs.CodeAuthServerManifestInvalid)
	case isNotFound(err), errors.Is(err, ErrAppNotEmbeddable):
		return userAppNotFound()
	}
	return err
}

func (s *Service) requireLiveSession(ctx context.Context, userID, tokenID vo.Id) error {
	live, err := s.creds.IsLiveSession(ctx, userID, tokenID)
	if err != nil {
		return err
	}
	if !live {
		return errs.NewUnauthorized("Invalid access token")
	}
	return nil
}

// lockLiveSession checks the session under the user row lock, which a reclaim
// takes before it revokes the sessions.
func (s *Service) lockLiveSession(ctx context.Context, userID, tokenID vo.Id) (int64, error) {
	gen, err := s.creds.LockForOAuth(ctx, userID)
	if err != nil {
		return 0, err
	}
	if err := s.requireLiveSession(ctx, userID, tokenID); err != nil {
		return 0, err
	}
	return gen, nil
}

// appRoute is the session check first, so that nothing, a fetch included,
// happens for a personal or OAuth token.
func (s *Service) appRoute(ctx context.Context, userID, tokenID vo.Id) error {
	if err := s.requireLiveSession(ctx, userID, tokenID); err != nil {
		return err
	}
	if !s.Enabled() {
		return serverDisabled()
	}
	return nil
}

func (s *Service) visibleApp(ctx context.Context, userID, clientID vo.Id) (*model.OAuthClient, error) {
	c, err := s.ownApp(ctx, userID, clientID)
	if err != nil {
		return nil, err
	}
	if s.inert(c) {
		return nil, userAppNotFound()
	}
	return c, nil
}

// ownApp is visibleApp for uninstall, which also removes an inert app.
func (s *Service) ownApp(ctx context.Context, userID, clientID vo.Id) (*model.OAuthClient, error) {
	c, err := s.repo.GetClient(ctx, clientID)
	if isNotFound(err) {
		return nil, userAppNotFound()
	}
	if err != nil {
		return nil, err
	}
	if c.App == nil || !c.IsGlobal && (c.OwnerUserID == nil || !c.OwnerUserID.Equal(userID)) {
		return nil, userAppNotFound()
	}
	return c, nil
}

func (s *Service) appView(c model.OAuthClient, logo *model.AppLogo, in *model.OAuthAppInstall, at *model.AppPlacement, lang string) model.AppView {
	m := c.App.Manifest
	perms := m.Asks(c.App.Origin)
	v := model.AppView{
		ID: c.ID.String(), Name: m.LocalizedName(lang), Description: m.LocalizedDescription(lang), Icon: m.Icon,
		Origin: c.App.Origin, Page: m.Page, Website: m.Website, Permissions: perms.Requested.Names(),
		Granted: []string{}, IsGlobal: c.IsGlobal, IsInstalled: installed(&c, in),
		IsApproved:           in.Covers(perms),
		Offline:              m.Offline,
		DeletesData:          m.DataDeletion != "",
		MCPURL:               s.appResource(&c),
		NotificationSettings: model.AppNotificationSettings{Send: true, Dot: true, Status: true},
		NotForServer:         s.excluded(&c),
	}
	if v.IsApproved {
		v.ApprovedByOperator, v.Granted = in.ApprovedByOperator, in.Granted.Names()
		if in.ApprovalID != nil {
			v.Approval = in.ApprovalID.String()
		}
	}
	if logo != nil {
		v.Logo = logo.DataURL()
	}
	if at != nil {
		v.SortKey = string(at.SortKey)
		folder := at.FolderID.String()
		v.FolderID = &folder
	}
	if in != nil {
		// The launcher text shows only under Allow notifications with Status
		// text on; the app may still set it, and never learns it is hidden.
		if v.IsApproved && notifyApproved(in) && in.NotifyStatus {
			v.LauncherText = in.LauncherText
		}
		v.NotificationSettings = in.NotifySwitches()
	}
	return v
}

func (s *Service) viewApp(ctx context.Context, userID, clientID vo.Id) (model.AppView, error) {
	a, err := s.repo.GetVisibleApp(ctx, userID, clientID)
	if isNotFound(err) || err == nil && s.inert(&a.Client) {
		return model.AppView{}, userAppNotFound()
	}
	if err != nil {
		return model.AppView{}, err
	}
	dots, err := s.appDots(ctx, userID, []model.VisibleApp{a}, s.clock.Now().UTC())
	if err != nil {
		return model.AppView{}, err
	}
	placements, err := s.appPlacements(ctx, userID)
	if err != nil {
		return model.AppView{}, err
	}
	var at *model.AppPlacement
	if i := slices.IndexFunc(placements, func(p model.AppPlacement) bool { return p.AppID.Equal(clientID) }); i >= 0 {
		at = &placements[i]
	}
	v := s.appView(a.Client, a.Logo, a.Install, at, reqctx.Language(ctx))
	v.HasNotifications = dots[clientID]
	return v, nil
}

func (s *Service) countAppInstall(ctx context.Context, userID vo.Id) error {
	if s.limiter == nil {
		return nil
	}
	if err := s.limiter.Allow(ctx, RateScopeAppInstall, userID.String()); err != nil {
		return err
	}
	return s.limiter.Reserve(RateScopeAppInstall, userID.String())
}

// fetchUserApp is the start of a preview and of an install by address. A
// user-supplied address is never trusted, even when it is a global app's.
func (s *Service) fetchUserApp(ctx context.Context, userID vo.Id, raw string) (string, model.FetchedApp, error) {
	if s.appsDisabled || !s.userInstall {
		return "", model.FetchedApp{}, coded("Installing apps by address is not available on this server.", errs.CodeAuthServerAppInstallDisabled)
	}
	if err := s.countAppInstall(ctx, userID); err != nil {
		return "", model.FetchedApp{}, err
	}
	origin, err := s.normalizeUserOrigin(raw)
	if err != nil {
		return "", model.FetchedApp{}, coded("This address doesn't serve a valid Econumo app.", errs.CodeAuthServerManifestInvalid)
	}
	fetched, err := s.fetchApp(ctx, origin, s.userFetchPolicy())
	if err != nil {
		return "", model.FetchedApp{}, fetchError(err)
	}
	if !fetched.Manifest.AllowsIssuer(s.issuerKey) {
		return "", model.FetchedApp{}, appNotForServer()
	}
	return origin, fetched, nil
}

// hasInstalled reports whether c is on the user's launcher.
func (s *Service) hasInstalled(ctx context.Context, userID vo.Id, c *model.OAuthClient) (bool, error) {
	in, err := s.repo.GetInstall(ctx, userID, c.ID)
	if isNotFound(err) {
		in, err = nil, nil
	}
	if err != nil {
		return false, err
	}
	return installed(c, in), nil
}

func (s *Service) existingApp(ctx context.Context, userID vo.Id, origin string) (*model.OAuthClient, error) {
	c, err := s.repo.FindUserAppByOrigin(ctx, userID, origin)
	if isNotFound(err) {
		return nil, nil
	}
	return c, err
}

func (s *Service) ListUserApps(ctx context.Context, userID, tokenID vo.Id) ([]model.AppView, error) {
	if err := s.requireLiveSession(ctx, userID, tokenID); err != nil {
		return nil, err
	}
	out := []model.AppView{}
	if !s.Enabled() || s.appsDisabled {
		return out, nil
	}
	apps, err := s.repo.ListVisibleApps(ctx, userID)
	if err != nil {
		return nil, err
	}
	placements, err := s.appPlacements(ctx, userID)
	if err != nil {
		return nil, err
	}
	var order []string
	if s.order != nil {
		if order, err = s.order.GetAppOrder(ctx, userID); err != nil {
			return nil, err
		}
	}
	apps = slices.DeleteFunc(apps, func(a model.VisibleApp) bool { return s.inert(&a.Client) })
	dots, err := s.appDots(ctx, userID, apps, s.clock.Now().UTC())
	if err != nil {
		return nil, err
	}
	lang := reqctx.Language(ctx)
	placed := make([]bool, len(apps))
	add := func(i int, at *model.AppPlacement) {
		placed[i] = true
		v := s.appView(apps[i].Client, apps[i].Logo, apps[i].Install, at, lang)
		v.HasNotifications = dots[apps[i].Client.ID]
		out = append(out, v)
	}
	for _, p := range placements {
		if i := slices.IndexFunc(apps, func(a model.VisibleApp) bool { return a.Client.ID.Equal(p.AppID) }); i >= 0 {
			add(i, &p)
		}
	}
	for _, raw := range order {
		for i, a := range apps {
			if !placed[i] && a.Client.ID.String() == raw {
				add(i, nil)
			}
		}
	}
	for i := range apps {
		if !placed[i] {
			add(i, nil)
		}
	}
	return out, nil
}

func (s *Service) PreviewApp(ctx context.Context, userID, tokenID vo.Id, req model.PreviewAppRequest) (model.AppPreviewResult, error) {
	if err := s.userURLFieldError("url", req.URL, false, nil, nil); err != nil {
		return model.AppPreviewResult{}, err
	}
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppPreviewResult{}, err
	}
	origin, fetched, err := s.fetchUserApp(ctx, userID, req.URL)
	if err != nil {
		return model.AppPreviewResult{}, err
	}
	lang, m := reqctx.Language(ctx), fetched.Manifest
	res := model.AppPreviewResult{Origin: origin, Name: m.LocalizedName(lang), Description: m.LocalizedDescription(lang),
		Icon: m.Icon, Website: m.Website, Permissions: m.Asks(origin).Requested.Names()}
	if fetched.Logo != nil {
		res.Logo = fetched.Logo.DataURL()
	}
	existing, err := s.existingApp(ctx, userID, origin)
	if err != nil {
		return model.AppPreviewResult{}, err
	}
	if err := aiNeedsGlobal(m.Asks(origin).Requested, existing); err != nil {
		return model.AppPreviewResult{}, err
	}
	if existing != nil {
		res.IsGlobal = existing.IsGlobal
		has, err := s.hasInstalled(ctx, userID, existing)
		if err != nil {
			return model.AppPreviewResult{}, err
		}
		// An official app the user has not installed goes through the
		// consent step like any other address.
		if has {
			res.ExistingID = existing.ID.String()
		} else if existing.IsGlobal {
			return s.storedPreview(ctx, userID, existing.ID, lang)
		}
	}
	return res, nil
}

// storedPreview shows an official app as the server stores it: install-app
// approves against that copy, which a live manifest may have outrun until the
// next refresh.
func (s *Service) storedPreview(ctx context.Context, userID, id vo.Id, lang string) (model.AppPreviewResult, error) {
	a, err := s.repo.GetVisibleApp(ctx, userID, id)
	if err != nil {
		return model.AppPreviewResult{}, err
	}
	app := a.Client.App
	if app == nil {
		return model.AppPreviewResult{}, userAppNotFound()
	}
	// The live manifest may list this server already; install-app checks the stored one.
	if s.excluded(&a.Client) {
		return model.AppPreviewResult{}, appNotForServer()
	}
	m := app.Manifest
	res := model.AppPreviewResult{Origin: app.Origin, Name: m.LocalizedName(lang), Description: m.LocalizedDescription(lang),
		Icon: m.Icon, Website: m.Website, Permissions: m.Asks(app.Origin).Requested.Names(), IsGlobal: true}
	if a.Logo != nil {
		res.Logo = a.Logo.DataURL()
	}
	return res, nil
}

// InstallApp puts a global app back on the user's launcher (by id) or adds and
// approves the app at an address (by url). The approval is of the snapshot the
// user was shown, compared against what is fetched now.
func (s *Service) InstallApp(ctx context.Context, userID, tokenID vo.Id, req model.InstallAppRequest) (model.AppView, error) {
	if err := model.AppNotifyFieldError(req.Notify); err != nil {
		return model.AppView{}, err
	}
	if strings.TrimSpace(req.ID) == "" {
		if err := s.userURLFieldError("url", req.URL, true, req.Permissions, req.Grant); err != nil {
			return model.AppView{}, err
		}
	}
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppView{}, err
	}
	if strings.TrimSpace(req.ID) != "" {
		id := vo.MustParseId(req.ID)
		reqctx.AddLogAttr(ctx, "client_id", id.String())
		if err := s.putBackGlobal(ctx, userID, tokenID, id); err != nil {
			return model.AppView{}, err
		}
		return s.viewApp(ctx, userID, id)
	}
	origin, fetched, err := s.fetchUserApp(ctx, userID, req.URL)
	if err != nil {
		return model.AppView{}, err
	}
	var existing *model.OAuthClient
	if existing, err = s.existingApp(ctx, userID, origin); err != nil {
		return model.AppView{}, err
	}
	if existing != nil && existing.IsGlobal {
		had, err := s.hasInstalled(ctx, userID, existing)
		if err != nil {
			return model.AppView{}, err
		}
		if !had {
			// The user consented on the address's preview, which showed the
			// stored copy: that consent installs and approves the official
			// app in one transaction, checked against that copy, so a
			// refusal installs nothing.
			return s.approveApp(ctx, userID, tokenID, model.ApproveAppRequest{ID: existing.ID.String(), Origin: origin,
				Permissions: req.Permissions, Grant: req.Grant, Notify: req.Notify}, true)
		}
	}
	perms := fetched.Manifest.Asks(origin)
	granted, err := approvalFor(perms, req.Permissions, req.Grant)
	if err != nil {
		return model.AppView{}, err
	}
	if err := aiNeedsGlobal(perms.Requested, existing); err != nil {
		return model.AppView{}, err
	}
	var id vo.Id
	if existing == nil {
		err = s.tx.WithTx(ctx, func(ctx context.Context) error {
			if _, err := s.lockLiveSession(ctx, userID, tokenID); err != nil {
				return err
			}
			if existing, err = s.existingApp(ctx, userID, origin); err != nil || existing != nil {
				return err
			}
			n, err := s.repo.CountUserInstalledApps(ctx, userID)
			if err != nil {
				return err
			}
			if n >= model.AppOrderMax {
				return coded("You have reached the limit of installed apps. Uninstall one to add another.", errs.CodeAuthServerTooManyApps)
			}
			if id, err = s.insertUserApp(ctx, userID, origin, fetched, perms, granted, req.Notify); err != nil {
				return err
			}
			s.appOriginsChanged(ctx)
			return nil
		})
		if err != nil {
			return model.AppView{}, err
		}
	}
	if existing != nil {
		id = existing.ID
		if existing.IsGlobal {
			if err := s.putBackGlobal(ctx, userID, tokenID, id); err != nil {
				return model.AppView{}, err
			}
		}
	}
	reqctx.AddLogAttr(ctx, "client_id", id.String())
	return s.viewApp(ctx, userID, id)
}

func (s *Service) insertUserApp(ctx context.Context, userID vo.Id, origin string, fetched model.FetchedApp, perms model.AppPermissions, granted model.PermissionSet, notify *model.AppNotifyChoice) (vo.Id, error) {
	if err := aiNeedsGlobal(perms.Requested, nil); err != nil {
		return vo.Id{}, err
	}
	now := s.clock.Now().UTC()
	c := model.OAuthClient{ID: vo.NewId(), Name: fetched.Manifest.Name, RedirectURIs: []string{origin}, CreatedAt: now,
		LastUsedAt: &now, OwnerUserID: &userID}
	if err := s.repo.InsertClient(ctx, &c); err != nil {
		return vo.Id{}, err
	}
	if err := s.repo.ShareLockClient(ctx, c.ID); err != nil {
		return vo.Id{}, err
	}
	if _, err := s.repo.SetClientApp(ctx, c.ID, storedApp(origin, fetched, now, nil), fetched.Logo, false); err != nil {
		return vo.Id{}, err
	}
	if err := s.repo.UpsertApprovedInstall(ctx, newApproval(userID, c.ID, perms, granted, now)); err != nil {
		return vo.Id{}, err
	}
	return c.ID, s.applyNotifyChoice(ctx, userID, c.ID, notify, granted)
}

// approvalFor checks a consent against what the manifest asks now: the list the
// screen showed must still be the manifest's (manifest_changed otherwise, as for
// a list that does not parse), and grant may switch on only optional names it
// lists. It returns what the approval grants.
func approvalFor(asks model.AppPermissions, shown, grant []string) (model.PermissionSet, error) {
	requested, err := model.ParseRequestedPermissions(shown)
	if err != nil || requested != asks.Requested {
		return "", manifestChanged()
	}
	return model.AppGrant(requested, grant)
}

func newApproval(userID, clientID vo.Id, perms model.AppPermissions, granted model.PermissionSet, now time.Time) *model.OAuthAppInstall {
	approval, since := vo.NewId(), now.Truncate(time.Second)
	return &model.OAuthAppInstall{UserID: userID, ClientID: clientID, State: model.AppInstallApproved,
		Approved: &perms, Granted: granted, ApprovalID: &approval, ApprovedAt: &now, NotifySendSince: &since,
		CreatedAt: now, UpdatedAt: now}
}

func (s *Service) putBackGlobal(ctx context.Context, userID, tokenID, id vo.Id) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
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
		if !c.IsGlobal {
			return userAppNotFound()
		}
		if s.excluded(c) {
			return appNotForServer()
		}
		// Also reached for an app the user still has: nothing is put back
		// then, and its notifications stay.
		in, err := s.repo.GetInstall(ctx, userID, id)
		if err != nil && !isNotFound(err) {
			return err
		}
		if installed(c, in) {
			return nil
		}
		if in != nil {
			if err := s.dropAppNotifications(ctx, id, &userID); err != nil {
				return err
			}
		}
		// For the user's own approval: the operator's never applies to an app
		// the user installed or put back themselves.
		_, err = s.repo.Reinstall(ctx, userID, id, s.clock.Now().UTC())
		return err
	})
}

// UpdateUserApp fetches a user app's manifest again; a changed permission
// snapshot clears its approval.
func (s *Service) UpdateUserApp(ctx context.Context, userID, tokenID vo.Id, req model.AppIDRequest) (model.AppView, error) {
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppView{}, err
	}
	id := vo.MustParseId(req.ID)
	reqctx.AddLogAttr(ctx, "client_id", id.String())
	c, err := s.visibleApp(ctx, userID, id)
	if err != nil {
		return model.AppView{}, err
	}
	if c.IsGlobal {
		return model.AppView{}, coded("Official apps are updated by the server.", errs.CodeAuthServerAppGlobal)
	}
	if err := s.countAppInstall(ctx, userID); err != nil {
		return model.AppView{}, err
	}
	if _, err := s.RefreshApp(ctx, id); err != nil {
		return model.AppView{}, fetchError(err)
	}
	return s.viewApp(ctx, userID, id)
}

// UninstallApp ends the user's access to the app: a user app is deleted, a
// global one is marked uninstalled for this user only. Which of the two is
// decided again under the locks, since the operator can make an app global
// meanwhile.
func (s *Service) UninstallApp(ctx context.Context, userID, tokenID vo.Id, req model.AppIDRequest) (model.AppRemovalResult, error) {
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppRemovalResult{}, err
	}
	id := vo.MustParseId(req.ID)
	reqctx.AddLogAttr(ctx, "client_id", id.String())
	for range deleteAppAttempts {
		approval := ""
		c, err := s.ownApp(ctx, userID, id)
		if err != nil {
			return model.AppRemovalResult{}, err
		}
		global := c.IsGlobal
		// Read under the locks before the approval is dropped: the request
		// is decided on the row as the user left it.
		var cur *model.OAuthClient
		var in *model.OAuthAppInstall
		queued := false
		inv := invalidation{actor: &userID, before: func(ctx context.Context) error {
			if err := s.requireLiveSession(ctx, userID, tokenID); err != nil {
				return err
			}
			var err error
			cur, err = s.ownApp(ctx, userID, id)
			if err != nil {
				return err
			}
			if cur.IsGlobal != global {
				return errSkipInvalidation
			}
			in, err = s.repo.GetInstall(ctx, userID, id)
			if isNotFound(err) {
				in, err = nil, nil
			}
			if err != nil {
				return err
			}
			approval = ""
			if in != nil && in.ApprovalID != nil {
				approval = in.ApprovalID.String()
			}
			return nil
		}}
		queue := func(ctx context.Context) error {
			queued = s.dataDeletionDue(cur, in)
			return s.queueDataDeletion(ctx, userID, cur, in, model.AppDataDeletionUninstalled)
		}
		if global {
			inv.scope = &userID
			inv.after = func(ctx context.Context) error {
				// An official app the user never installed stays without a
				// row: an uninstalled mark would opt them out of app:install.
				if _, err := s.repo.GetInstall(ctx, userID, id); isNotFound(err) {
					return nil
				} else if err != nil {
					return err
				}
				if err := queue(ctx); err != nil {
					return err
				}
				return s.repo.SetInstallUninstalled(ctx, userID, id, s.clock.Now().UTC())
			}
		} else {
			inv.after = func(ctx context.Context) error {
				if err := queue(ctx); err != nil {
					return err
				}
				if _, err := s.repo.DeleteClient(ctx, id); err != nil {
					return err
				}
				s.appOriginsChanged(ctx)
				return nil
			}
		}
		_, err = s.invalidateApp(ctx, id, inv)
		if errors.Is(err, errSkipInvalidation) {
			continue
		}
		if isNotFound(err) {
			return model.AppRemovalResult{}, userAppNotFound()
		}
		if err != nil {
			return model.AppRemovalResult{}, err
		}
		if queued {
			s.WakeDataDeletions()
		}
		return model.AppRemovalResult{AppID: id.String(), Approval: approval}, nil
	}
	return model.AppRemovalResult{}, ErrAppBusy
}

// ApproveApp records the user's consent to the snapshot they were shown. It
// holds the client's share lock, so an invalidation either runs before and the
// snapshot no longer matches, or runs after and drops this approval too. A
// readonly user may approve any permissions: approving changes no data.
func (s *Service) ApproveApp(ctx context.Context, userID, tokenID vo.Id, req model.ApproveAppRequest) (model.AppView, error) {
	return s.approveApp(ctx, userID, tokenID, req, false)
}

// approveApp with putBack first puts a global app the user does not have
// back on their launcher, in the same transaction as the approval.
func (s *Service) approveApp(ctx context.Context, userID, tokenID vo.Id, req model.ApproveAppRequest, putBack bool) (model.AppView, error) {
	if err := model.AppNotifyFieldError(req.Notify); err != nil {
		return model.AppView{}, err
	}
	if err := s.userURLFieldError("origin", req.Origin, true, req.Permissions, req.Grant); err != nil {
		return model.AppView{}, err
	}
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppView{}, err
	}
	id := vo.MustParseId(req.ID)
	reqctx.AddLogAttr(ctx, "client_id", id.String())
	origin, err := s.normalizeUserOrigin(req.Origin)
	if err != nil {
		return model.AppView{}, manifestChanged()
	}
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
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
		in, err := s.repo.GetInstall(ctx, userID, id)
		if isNotFound(err) {
			in, err = nil, nil
		}
		if err != nil {
			return err
		}
		if s.excluded(c) {
			return appNotForServer()
		}
		if putBack && c.IsGlobal && !installed(c, in) {
			if in != nil {
				if err := s.dropAppNotifications(ctx, id, &userID); err != nil {
					return err
				}
			}
			if _, err := s.repo.Reinstall(ctx, userID, id, s.clock.Now().UTC()); err != nil {
				return err
			}
			if in, err = s.repo.GetInstall(ctx, userID, id); err != nil {
				return err
			}
		}
		if !installed(c, in) {
			return appNotInstalled()
		}
		asks := c.App.Manifest.Asks(c.App.Origin)
		if asks.Origin != origin {
			return manifestChanged()
		}
		granted, err := approvalFor(asks, req.Permissions, req.Grant)
		if err != nil {
			return err
		}
		if err := aiNeedsGlobal(granted, c); err != nil {
			return err
		}
		// The same consent again mints no new approval, one click or many.
		if in.Covers(asks) && in.Granted == granted {
			return s.restoreNotifyChoice(ctx, userID, id, req.Notify, in)
		}
		if err := s.dropAppNotifications(ctx, id, &userID); err != nil {
			return err
		}
		if in != nil && in.ApprovalID != nil {
			if err := s.revokeUserAppGrants(ctx, userID, id); err != nil {
				return err
			}
		}
		if err := s.repo.UpsertApprovedInstall(ctx, newApproval(userID, id, asks, granted, s.clock.Now().UTC())); err != nil {
			return err
		}
		return s.applyNotifyChoice(ctx, userID, id, req.Notify, granted)
	})
	if err != nil {
		return model.AppView{}, err
	}
	return s.viewApp(ctx, userID, id)
}

// revokeUserAppGrants revokes the user's app grants of the client, and their
// assistants' grants and codes for it, before a new approval replaces the one
// they are bound to: they could no longer act, but would stay listed in
// Connected apps and counted against the user's grant cap until idle.
// Redirect-flow grants are not bound to an approval and stay.
func (s *Service) revokeUserAppGrants(ctx context.Context, userID, clientID vo.Id) error {
	grants, err := s.repo.ListUnrevokedGrants(ctx, userID)
	if err != nil {
		return err
	}
	var app []model.OAuthGrant
	for _, g := range grants {
		if (g.Grant.ClientID.Equal(clientID) && g.Grant.Scope == model.TokenScopeApp) || g.Grant.IsFor(clientID) {
			app = append(app, g.Grant)
		}
	}
	if _, err := s.repo.DeleteResourceCodes(ctx, clientID, &userID); err != nil {
		return err
	}
	_, err = s.revokeGrants(ctx, app, s.clock.Now())
	return err
}

// SetAppOrder drops the ids of apps the user does not see.
func (s *Service) SetAppOrder(ctx context.Context, userID, tokenID vo.Id, req model.SetAppOrderRequest) (model.AppEmptyResult, error) {
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.AppEmptyResult{}, err
	}
	// Every app is inert while apps are off: writing would empty the order
	// the user gets back when they are turned on.
	if s.appsDisabled {
		return model.AppEmptyResult{}, nil
	}
	apps, err := s.repo.ListVisibleAppRefs(ctx, userID)
	if err != nil {
		return model.AppEmptyResult{}, err
	}
	ids := []string{}
	for _, raw := range req.IDs {
		id, err := vo.ParseId(raw)
		if err != nil {
			continue
		}
		for _, a := range apps {
			if a.ID.Equal(id) && !s.inert(&a) {
				ids = append(ids, id.String())
			}
		}
	}
	if s.order == nil {
		return model.AppEmptyResult{}, nil
	}
	return model.AppEmptyResult{}, s.order.SetAppOrder(ctx, userID, ids)
}

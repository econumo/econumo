package authserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

var (
	ErrPreinstallPermissionNotRequested = errors.New("the permission is not an optional one the app's manifest asks for")
	ErrAppNotFetched                    = errors.New("the app's manifest has not been fetched")
	ErrAppNotForServer                  = errors.New("the app's manifest does not list this server among its issuers")
)

// PreinstallNotRequestedError names the permission app:preinstall was asked
// to grant that is not an optional one of the manifest.
type PreinstallNotRequestedError struct{ Permission model.Permission }

func (e PreinstallNotRequestedError) Error() string {
	return fmt.Sprintf("%v: %q", ErrPreinstallPermissionNotRequested, e.Permission)
}

func (e PreinstallNotRequestedError) Is(target error) bool {
	return target == ErrPreinstallPermissionNotRequested
}

// installedWithoutRow reports whether the app is on the launcher of a user with
// no install row. An official app is opt-in unless the operator preinstalled
// it; an app installed by address always has its owner's row, except after an
// invalidation dropped it, and stays on the owner's launcher.
func installedWithoutRow(c *model.OAuthClient) bool {
	return !c.IsGlobal || c.App != nil && c.App.Preinstall != nil
}

// installed reports whether the app is on the user's launcher given their
// install row (nil: none).
func installed(c *model.OAuthClient, in *model.OAuthAppInstall) bool {
	if in == nil {
		return installedWithoutRow(c)
	}
	return in.State != model.AppInstallUninstalled
}

func appNotInstalled() error {
	return coded("Install this app first.", errs.CodeAuthServerAppNotInstalled)
}

// operatorApproval is the operator's approval that applies to a user with no
// install row (in == nil): only for a global app, and only while it covers
// exactly the permissions the stored manifest asks for, so a change the
// clearing paths missed still fails closed.
func operatorApproval(c *model.OAuthClient, in *model.OAuthAppInstall) *model.AppPreinstall {
	if in != nil || !c.IsGlobal || c.App == nil || !c.App.Preinstall.Covers(c.App.Manifest.Asks(c.App.Origin)) {
		return nil
	}
	return c.App.Preinstall
}

// materializeOperatorApproval stores the operator's approval for userID, who
// has no install row. The caller holds the user row lock and the client's
// share lock and read c and in under them; it returns the stored install, or
// nil when no operator approval applies.
func (s *Service) materializeOperatorApproval(ctx context.Context, userID vo.Id, c *model.OAuthClient, in *model.OAuthAppInstall) (*model.OAuthAppInstall, error) {
	p := operatorApproval(c, in)
	if p == nil {
		return nil, nil
	}
	approved := newApproval(userID, c.ID, model.AppPermissions{Origin: p.Origin, Requested: p.Requested}, p.Granted, s.clock.Now().UTC())
	approved.ApprovedByOperator = true
	if _, err := s.repo.InsertOperatorInstall(ctx, approved); err != nil {
		return nil, err
	}
	// Re-read: the row is the record, whoever wrote it.
	got, err := s.repo.GetInstall(ctx, userID, c.ID)
	if isNotFound(err) {
		return nil, nil
	}
	return got, err
}

// PreinstallApp approves a global app for every user (app:preinstall): every
// required permission its manifest asks for, and the optional ones in grant.
// It covers the manifest as stored now: a change to its permissions clears it.
// Users who already have an install row (approved, uninstalled or needing
// consent) keep it.
func (s *Service) PreinstallApp(ctx context.Context, id vo.Id, grant []model.Permission) (model.AppPreinstall, error) {
	var out model.AppPreinstall
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockClient(ctx, id); err != nil {
			return err
		}
		c, err := s.getApp(ctx, id)
		if err != nil {
			return err
		}
		if !c.IsGlobal {
			return ErrAppNotGlobal
		}
		if c.App == nil {
			return ErrAppNotEmbeddable
		}
		if c.App.FetchedAt.IsZero() {
			return ErrAppNotFetched
		}
		if s.excluded(c) {
			return ErrAppNotForServer
		}
		perms := c.App.Manifest.Asks(c.App.Origin)
		if perms.Requested == "" {
			return ErrManifestInvalid
		}
		granted := perms.Requested.Required()
		for _, p := range grant {
			if !p.Optional() || !perms.Requested.Has(p) {
				return PreinstallNotRequestedError{Permission: p}
			}
			granted = granted.With(p)
		}
		out = model.AppPreinstall{Origin: perms.Origin, Requested: perms.Requested, Granted: granted, At: s.clock.Now().UTC()}
		n, err := s.repo.SetAppPreinstall(ctx, id, out)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrAppNotFetched
		}
		return nil
	})
	if isNotFound(err) {
		return model.AppPreinstall{}, appNotFound()
	}
	return out, err
}

// StopPreinstall clears the operator's approval (app:preinstall --off) and
// reports whether there was one. It is prospective: approvals users already
// got stay; app:disconnect revokes them.
func (s *Service) StopPreinstall(ctx context.Context, id vo.Id) (bool, error) {
	var cleared bool
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockClient(ctx, id); err != nil {
			return err
		}
		if _, err := s.getApp(ctx, id); err != nil {
			return err
		}
		n, err := s.repo.ClearAppPreinstall(ctx, id)
		cleared = n > 0
		return err
	})
	if isNotFound(err) {
		return false, appNotFound()
	}
	return cleared, err
}

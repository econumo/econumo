package authserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

var (
	ErrInstallPermissionNotRequested = errors.New("the permission is not an optional one the app's manifest asks for")
	ErrAppNotFetched                 = errors.New("the app's manifest has not been fetched")
	ErrAppNotForServer               = errors.New("the app's manifest does not list this server among its issuers")
)

// InstallNotRequestedError names the permission app:install was asked to
// grant that is not an optional one of the manifest.
type InstallNotRequestedError struct{ Permission model.Permission }

func (e InstallNotRequestedError) Error() string {
	return fmt.Sprintf("%v: %q", ErrInstallPermissionNotRequested, e.Permission)
}

func (e InstallNotRequestedError) Is(target error) bool {
	return target == ErrInstallPermissionNotRequested
}

// installed reports whether the app is on the user's launcher given their
// install row (nil: none). An official app is opt-in; an app installed by
// address has its owner's row, except after an invalidation dropped it, and
// stays on the owner's launcher.
func installed(c *model.OAuthClient, in *model.OAuthAppInstall) bool {
	if in == nil {
		return !c.IsGlobal
	}
	return in.State != model.AppInstallUninstalled
}

func appNotInstalled() error {
	return coded("Install this app first.", errs.CodeAuthServerAppNotInstalled)
}

// OperatorInstall is what app:install did: the permissions approved and how
// many users got the app.
type OperatorInstall struct {
	Origin             string
	Requested, Granted model.PermissionSet
	Installed          int
}

// InstallForUsers installs and approves a global app, once, for every active
// user who has no install row: every required permission its manifest asks
// for, and the optional ones in grant. A user who has the app, uninstalled it
// or must approve it again keeps that row; users created later install it
// themselves.
func (s *Service) InstallForUsers(ctx context.Context, id vo.Id, grant []model.Permission) (OperatorInstall, error) {
	c, err := s.getApp(ctx, id)
	if err != nil {
		return OperatorInstall{}, err
	}
	out, err := s.operatorInstall(c, grant)
	if err != nil {
		return OperatorInstall{}, err
	}
	users, err := s.repo.ListUsersWithoutInstall(ctx, id)
	if err != nil {
		return out, err
	}
	// One transaction a user, in the user-then-client lock order: the user
	// lock orders the insert against a deactivation, deletion mark or reclaim,
	// and the insert re-checks the user and skips one who got a row meanwhile.
	for _, userID := range users {
		err := s.tx.WithTx(ctx, func(ctx context.Context) error {
			if _, err := s.creds.LockForOAuth(ctx, userID); err != nil {
				if isNotFound(err) {
					return nil
				}
				return err
			}
			if err := s.repo.ShareLockClient(ctx, id); err != nil {
				return err
			}
			c, err := s.getApp(ctx, id)
			if err != nil {
				return err
			}
			now, err := s.operatorInstall(c, grant)
			if err != nil {
				return err
			}
			if now.Origin != out.Origin || now.Requested != out.Requested || now.Granted != out.Granted {
				return ErrAppChangedDuringInstall
			}
			in := newApproval(userID, id, model.AppPermissions{Origin: out.Origin, Requested: out.Requested}, out.Granted, s.clock.Now().UTC())
			in.ApprovedByOperator = true
			ok, err := s.repo.InsertOperatorInstall(ctx, in)
			if ok {
				out.Installed++
			}
			return err
		})
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// ErrAppChangedDuringInstall stops app:install when the app's manifest or
// standing changed while it ran; the users done keep the app.
var ErrAppChangedDuringInstall = errors.New("the app changed while it was being installed; run app:install again")

// operatorInstall checks that c can be installed by the operator and returns
// what the install approves, with Installed zero.
func (s *Service) operatorInstall(c *model.OAuthClient, grant []model.Permission) (OperatorInstall, error) {
	if !c.IsGlobal {
		return OperatorInstall{}, ErrAppNotGlobal
	}
	if c.App == nil {
		return OperatorInstall{}, ErrAppNotEmbeddable
	}
	if c.App.FetchedAt.IsZero() {
		return OperatorInstall{}, ErrAppNotFetched
	}
	if s.excluded(c) {
		return OperatorInstall{}, ErrAppNotForServer
	}
	perms := c.App.Manifest.Asks(c.App.Origin)
	if perms.Requested == "" {
		return OperatorInstall{}, ErrManifestInvalid
	}
	granted := perms.Requested.Required()
	for _, p := range grant {
		if !p.Optional() || !perms.Requested.Has(p) {
			return OperatorInstall{}, InstallNotRequestedError{Permission: p}
		}
		granted = granted.With(p)
	}
	return OperatorInstall{Origin: perms.Origin, Requested: perms.Requested, Granted: granted}, nil
}

// insertOperatorInstalls is the boot step's: it runs before the server takes
// requests, under the exclusive client lock, and the insert skips a user who
// has a row.
func (s *Service) insertOperatorInstalls(ctx context.Context, clientID vo.Id, perms model.AppPermissions, granted model.PermissionSet) (int, error) {
	users, err := s.repo.ListUsersWithoutInstall(ctx, clientID)
	if err != nil {
		return 0, err
	}
	now := s.clock.Now().UTC()
	n := 0
	for _, userID := range users {
		in := newApproval(userID, clientID, perms, granted, now)
		in.ApprovedByOperator = true
		ok, err := s.repo.InsertOperatorInstall(ctx, in)
		if err != nil {
			return n, err
		}
		if ok {
			n++
		}
	}
	return n, nil
}

// MaterializePreinstalls is migration:materialize-app-preinstalls. Before
// official apps were opt-in, app:preinstall stored a standing approval that
// put the app on the launcher of every user with no install row. Each one
// becomes approved rows for the users it covered then, and is cleared.
// Idempotent: a cleared app is skipped.
func (s *Service) MaterializePreinstalls(ctx context.Context) (int, error) {
	ids, err := s.repo.ListPreinstalledClientIDs(ctx)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, id := range ids {
		err := s.tx.WithTx(ctx, func(ctx context.Context) error {
			if err := s.repo.LockClient(ctx, id); err != nil {
				return err
			}
			c, err := s.getApp(ctx, id)
			if isNotFound(err) {
				return nil
			}
			if errors.Is(err, model.ErrStoredClientUnreadable) {
				// A row the server cannot decode (no app row, a bad manifest)
				// must not stop the boot: its snapshot goes, unused. Any other
				// error fails the step, which runs again on the next boot.
				slog.WarnContext(ctx, "materialize app preinstall: app unreadable", "client_id", id.String(), "err", err)
				_, err = s.repo.ClearAppPreinstall(ctx, id)
				return err
			}
			if err != nil {
				return err
			}
			if c.App != nil && c.App.Preinstall != nil && c.IsGlobal && c.App.Preinstall.Covers(c.App.Manifest.Asks(c.App.Origin)) {
				p := c.App.Preinstall
				n, err := s.insertOperatorInstalls(ctx, c.ID, model.AppPermissions{Origin: p.Origin, Requested: p.Requested}, p.Granted)
				if err != nil {
					return err
				}
				total += n
			}
			// One that no longer covered the manifest applied to nobody.
			_, err = s.repo.ClearAppPreinstall(ctx, id)
			return err
		})
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

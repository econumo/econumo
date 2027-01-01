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
	out.Installed, err = s.installEachUser(ctx, id, out, true, func(c *model.OAuthClient) error {
		now, err := s.operatorInstall(c, grant)
		if err != nil {
			return err
		}
		if !now.same(out) {
			return ErrAppChangedDuringInstall
		}
		return nil
	})
	return out, err
}

func (o OperatorInstall) same(p OperatorInstall) bool {
	return o.Origin == p.Origin && o.Requested == p.Requested && o.Granted == p.Granted
}

// installEachUser approves want for every active user with no install row, in
// one transaction that locks those users in id order and then the client, the
// order invalidation uses: the user locks order the inserts against a
// deactivation, deletion mark or reclaim, and the insert re-checks the user
// and skips one who got a row meanwhile. One transaction, so a client-wide
// invalidation never meets a new approval between its attempts. still
// re-checks the app under the locks; its error stops the run. place is false for
// the migration step that runs before the table of placements exists. A user whose
// stored order is malformed gets the app without a place, listed last, so that
// they do not keep it from everybody else.
func (s *Service) installEachUser(ctx context.Context, id vo.Id, want OperatorInstall, place bool, still func(*model.OAuthClient) error) (int, error) {
	users, err := s.repo.ListUsersWithoutInstall(ctx, id)
	if err != nil || len(users) == 0 {
		return 0, err
	}
	users = addUsers(nil, users...)
	n := 0
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		n = 0
		for _, userID := range users {
			if _, err := s.creds.LockForOAuth(ctx, userID); err != nil && !isNotFound(err) {
				return err
			}
		}
		if err := s.repo.LockClient(ctx, id); err != nil {
			return err
		}
		c, err := s.getApp(ctx, id)
		if err != nil {
			return err
		}
		if err := still(c); err != nil {
			return err
		}
		now := s.clock.Now().UTC()
		for _, userID := range users {
			in := newApproval(userID, id, model.AppPermissions{Origin: want.Origin, Requested: want.Requested}, want.Granted, now)
			in.ApprovedByOperator = true
			ok, err := s.repo.InsertOperatorInstall(ctx, in)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			n++
			if place {
				// A savepoint, so that a user who cannot be placed keeps the install but
				// no folder half made for it.
				err := s.tx.WithTx(ctx, func(ctx context.Context) error { return s.placeApp(ctx, userID, id) })
				if _, corrupt := errs.AsValidation(err); corrupt {
					// A malformed stored id or sort key, as in PlaceInstalledApps.
					slog.WarnContext(ctx, "install for users: app left without a place", "user_id", userID.String(), "client_id", id.String(), "err", err)
				} else if err != nil {
					return fmt.Errorf("place the app for user %s: %w", userID, err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// ErrAppChangedDuringInstall stops app:install when the app's manifest or
// standing changed before it took its locks; nobody got the app.
var ErrAppChangedDuringInstall = errors.New("the app changed while it was being installed; nobody got it, run app:install again")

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
		n, err := s.materializePreinstall(ctx, id)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// materializePreinstall turns one app's snapshot into rows and clears it. A
// snapshot that changed under the locks is read again: a stale one applies to
// nobody, a new one that still covers the manifest is materialized in turn.
func (s *Service) materializePreinstall(ctx context.Context, id vo.Id) (int, error) {
	for range deleteAppAttempts {
		c, err := s.getApp(ctx, id)
		if isNotFound(err) {
			return 0, nil
		}
		unreadable := errors.Is(err, model.ErrStoredClientUnreadable)
		if err != nil && !unreadable {
			return 0, err
		}
		n := 0
		if unreadable {
			// A row the server cannot decode (no app row, a bad manifest)
			// must not stop the boot: its snapshot goes, unused. Any other
			// error fails the step, which runs again on the next boot.
			slog.WarnContext(ctx, "materialize app preinstall: app unreadable", "client_id", id.String(), "err", err)
		} else if want, ok := preinstallOf(c); ok {
			n, err = s.installEachUser(ctx, id, want, false, func(c *model.OAuthClient) error {
				if now, ok := preinstallOf(c); !ok || !now.same(want) {
					return errPreinstallChanged
				}
				return nil
			})
			if errors.Is(err, errPreinstallChanged) {
				continue
			}
			if err != nil {
				return n, err
			}
		}
		// One that no longer covered the manifest applied to nobody.
		_, err = s.repo.ClearAppPreinstall(ctx, id)
		return n, err
	}
	return 0, ErrAppBusy
}

// errPreinstallChanged stops materializing a snapshot that changed after it
// was read; materializePreinstall reads it again.
var errPreinstallChanged = errors.New("app preinstall changed")

// preinstallOf is what c's legacy snapshot approves, when it still applies.
func preinstallOf(c *model.OAuthClient) (OperatorInstall, bool) {
	if c.App == nil || c.App.Preinstall == nil || !c.IsGlobal {
		return OperatorInstall{}, false
	}
	p := c.App.Preinstall
	if !p.Covers(c.App.Manifest.Asks(c.App.Origin)) {
		return OperatorInstall{}, false
	}
	return OperatorInstall{Origin: p.Origin, Requested: p.Requested, Granted: p.Granted}, true
}

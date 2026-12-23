package authserver

import (
	"context"
	"errors"
	"log/slog"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// DeleteAppsOwnedBy deletes every app the user owns the way DeleteApp does,
// revoking other users' grants and tokens on it. An app an operator made
// global, or deleted, after the listing is no longer the user's and is left
// alone.
func (s *Service) DeleteAppsOwnedBy(ctx context.Context, userID vo.Id) error {
	ids, err := s.repo.ListClientIDsByOwner(ctx, userID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.deleteApp(ctx, id, &userID); err != nil {
			// Only an app that is no longer the user's, or no longer exists, is
			// skipped. Any other error, a grantee's missing user row included, fails the
			// wipe: skipping the app would let the user-row cascade delete it
			// without revoking the other grantees' access tokens.
			if errors.Is(err, errAppOwnerChanged) || errors.Is(err, errAppGone) {
				continue
			}
			return err
		}
	}
	return nil
}

// QueueDataDeletionsForWipe asks every app that signed the user in to delete
// their data, in the wipe's transaction. It must run before the wipe deletes
// the user's apps and install rows, which hold what it reads. Another user's
// client is share-locked, after the user row as every writer does, so an
// operator's app:delete either commits first (nothing is asked) or waits for
// the wipe. The user's own apps are not: DeleteAppsOwnedBy, later in the same
// transaction, locks their grantees' user rows before the client, and a lock
// on the client held from here would invert that order.
func (s *Service) QueueDataDeletionsForWipe(ctx context.Context, userID vo.Id) error {
	if !s.Enabled() {
		return nil
	}
	// Only the origin is read: a row whose permissions no longer decode must
	// not block the user's deletion for good.
	installs, err := s.repo.ListUserInstallOrigins(ctx, userID)
	if err != nil {
		return err
	}
	for _, in := range installs {
		if in.State == model.AppInstallUninstalled || in.ConnectedOrigin == "" {
			continue
		}
		c, err := s.wipeClient(ctx, userID, in.ClientID)
		if err != nil {
			return err
		}
		if c == nil {
			continue
		}
		if err := s.queueDataDeletion(ctx, userID, c, in, model.AppDataDeletionUserDeleted); err != nil {
			return err
		}
	}
	return nil
}

// wipeClient returns nil for a client that is gone (an operator's app:delete
// committed after the listing asks the app for nothing) or unreadable (no
// deletion URL to ask, and failing would block the user's deletion for good).
func (s *Service) wipeClient(ctx context.Context, userID, id vo.Id) (*model.OAuthClient, error) {
	c, err := s.repo.GetClient(ctx, id)
	if err == nil && (c.OwnerUserID == nil || !c.OwnerUserID.Equal(userID)) {
		err = s.repo.ShareLockClient(ctx, id)
		if err == nil {
			// An operator write may have committed while the lock waited.
			c, err = s.repo.GetClient(ctx, id)
		}
	}
	if err == nil {
		return c, nil
	}
	if _, ok := errs.AsNotFound(err); ok {
		return nil, nil
	}
	if errors.Is(err, model.ErrStoredClientUnreadable) {
		slog.WarnContext(ctx, "app data deletion skipped for an unreadable client", "client_id", id.String())
		return nil, nil
	}
	return nil, err
}

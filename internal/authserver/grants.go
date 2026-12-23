package authserver

import (
	"context"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

func grantNotFound() error {
	return &errs.ValidationError{Msg: "Connected app not found.", MsgCode: errs.CodeAuthServerGrantNotFound}
}

// The user row lock comes first, matching reclaim and deactivate (users, then
// access_tokens, then oauth_grants); the opposite order deadlocks on PostgreSQL.
// revokeGrant reports whether this call revoked the grant, as opposed to
// finding it already revoked.
func (s *Service) revokeGrant(ctx context.Context, userID, id vo.Id, now time.Time) (bool, error) {
	var n int64
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.creds.LockForOAuth(ctx, userID); err != nil {
			return err
		}
		var err error
		if n, err = s.repo.RevokeGrant(ctx, id, now); err != nil {
			return err
		}
		return s.creds.RevokeOAuthGrantTokens(ctx, id)
	})
	return n > 0, err
}

func (s *Service) ListConnectedApps(ctx context.Context, userID vo.Id) ([]model.ConnectedAppResult, error) {
	rows, err := s.repo.ListUnrevokedGrants(ctx, userID)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	out := []model.ConnectedAppResult{}
	deletes := map[string]bool{}
	for _, r := range rows {
		if !r.Grant.IsLive(now) {
			continue
		}
		clientID := r.Grant.ClientID.String()
		// An assistant's connection to an app is removed on its own, also when
		// the assistant has become an app itself.
		embeddable := r.ClientIsEmbeddable && r.Grant.ResourceClientID == nil
		if _, seen := deletes[clientID]; !seen && embeddable {
			if deletes[clientID], err = s.appDeletesData(ctx, r.Grant.ClientID); err != nil {
				return nil, err
			}
		}
		host, loopback := "", false
		if len(r.RedirectURIs) > 0 {
			host, loopback = RedirectHost(r.RedirectURIs[0])
		}
		out = append(out, model.ConnectedAppResult{
			ID: r.Grant.ID.String(), ClientName: r.ClientName, RedirectHost: host, IsLoopback: loopback, IsGlobal: r.ClientIsGlobal,
			CreatedAt: r.Grant.CreatedAt.UTC().Format(datetime.Layout), LastUsedAt: r.Grant.LastUsedAt.UTC().Format(datetime.Layout),
			ClientID: clientID, IsEmbeddable: embeddable, DeletesData: embeddable && deletes[clientID], ResourceName: r.ResourceName,
		})
	}
	return out, nil
}

// appDeletesData reports whether the app's manifest asks for data deletion.
// A client deleted or unreadable since the listing answers false rather than
// failing the whole list.
func (s *Service) appDeletesData(ctx context.Context, clientID vo.Id) (bool, error) {
	c, err := s.repo.GetClient(ctx, clientID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok || errors.Is(err, model.ErrStoredClientUnreadable) {
			return false, nil
		}
		return false, err
	}
	return c.App != nil && c.App.Manifest.DataDeletion != "", nil
}

func (s *Service) RevokeConnectedApp(ctx context.Context, userID, grantID vo.Id) (model.AppRemovalResult, error) {
	g, err := s.repo.GetGrant(ctx, grantID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return model.AppRemovalResult{}, grantNotFound()
		}
		return model.AppRemovalResult{}, err
	}
	if !g.UserID.Equal(userID) || g.RevokedAt != nil {
		return model.AppRemovalResult{}, grantNotFound()
	}
	reqctx.AddLogAttr(ctx, "grant_id", grantID.String())
	// Decided on the client read under its lock: an app URL set after an
	// earlier read must not leave the approval and codes behind.
	var out model.AppRemovalResult
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		out = model.AppRemovalResult{}
		if err := s.lockUsersAndClient(ctx, g.ClientID, []vo.Id{userID}); err != nil {
			return err
		}
		c, err := s.repo.GetClient(ctx, g.ClientID)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		// An assistant's connection to an app ends alone, whatever the
		// assistant has become since.
		if g.ResourceClientID != nil || c.App == nil {
			if _, err := s.repo.RevokeGrant(ctx, grantID, now); err != nil {
				return err
			}
			return s.creds.RevokeOAuthGrantTokens(ctx, grantID)
		}
		// An embedded app keeps running on any sibling grant or a fresh code,
		// so the revoke ends all of the user's access to it, approval included.
		in, err := s.repo.GetInstall(ctx, userID, g.ClientID)
		if err != nil && !isNotFound(err) {
			return err
		}
		out.AppID = g.ClientID.String()
		if err == nil && in.ApprovalID != nil {
			out.Approval = in.ApprovalID.String()
		}
		grants, err := s.repo.ListClientGrants(ctx, g.ClientID)
		if err != nil {
			return err
		}
		_, err = s.dropClientAccess(ctx, g.ClientID, &userID, grants, now)
		return err
	})
	err = publicAppErr(err)
	if _, ok := errs.AsNotFound(err); ok {
		return model.AppRemovalResult{}, grantNotFound()
	}
	if err != nil {
		return model.AppRemovalResult{}, err
	}
	return out, nil
}

// RevokeAllForUser runs inside the reclaim/deactivate transaction, which holds
// the user row lock and whose own token sweep already revokes every oauth
// access token.
func (s *Service) RevokeAllForUser(ctx context.Context, userID vo.Id) (int64, error) {
	if s.notifications != nil {
		if err := s.notifications.DeleteForUser(ctx, userID); err != nil {
			return 0, err
		}
	}
	// consent_required, not deleted: an app the operator installed for
	// everyone must not approve itself again after a reclaim.
	if _, err := s.repo.RequireUserConsent(ctx, userID, s.clock.Now().UTC()); err != nil {
		return 0, err
	}
	if _, err := s.repo.DeleteUserCodes(ctx, userID); err != nil {
		return 0, err
	}
	return s.repo.RevokeUserGrants(ctx, userID, s.clock.Now())
}

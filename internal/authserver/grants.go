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
	lang := reqctx.Language(ctx)
	manifests := map[string]*model.AppManifest{}
	manifest := func(clientID vo.Id) (*model.AppManifest, error) {
		id := clientID.String()
		if m, seen := manifests[id]; seen {
			return m, nil
		}
		m, err := s.storedManifest(ctx, clientID)
		if err != nil {
			return nil, err
		}
		manifests[id] = m
		return m, nil
	}
	for _, r := range rows {
		if !r.Grant.IsLive(now) {
			continue
		}
		// An assistant's connection to an app is removed on its own, also when
		// the assistant has become an app itself.
		embeddable := r.ClientIsEmbeddable && r.Grant.ResourceClientID == nil
		clientName, resourceName, deletesData := r.ClientName, r.ResourceName, false
		if r.ClientIsEmbeddable {
			m, err := manifest(r.Grant.ClientID)
			if err != nil {
				return nil, err
			}
			if m != nil {
				clientName = m.LocalizedName(lang)
				deletesData = embeddable && m.DataDeletion != ""
			}
		}
		if r.Grant.ResourceClientID != nil {
			m, err := manifest(*r.Grant.ResourceClientID)
			if err != nil {
				return nil, err
			}
			if m != nil {
				resourceName = m.LocalizedName(lang)
			}
		}
		host, loopback := "", false
		if len(r.RedirectURIs) > 0 {
			host, loopback = RedirectHost(r.RedirectURIs[0])
		}
		out = append(out, model.ConnectedAppResult{
			ID: r.Grant.ID.String(), ClientName: clientName, RedirectHost: host, IsLoopback: loopback, IsGlobal: r.ClientIsGlobal,
			CreatedAt: r.Grant.CreatedAt.UTC().Format(datetime.Layout), LastUsedAt: r.Grant.LastUsedAt.UTC().Format(datetime.Layout),
			ClientID: r.Grant.ClientID.String(), IsEmbeddable: embeddable, DeletesData: deletesData, ResourceName: resourceName,
		})
	}
	return out, nil
}

// storedManifest is the client's app manifest, nil when it is not an app. A
// client deleted or unreadable since the listing answers nil rather than
// failing the whole list.
func (s *Service) storedManifest(ctx context.Context, clientID vo.Id) (*model.AppManifest, error) {
	c, err := s.repo.GetClient(ctx, clientID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok || errors.Is(err, model.ErrStoredClientUnreadable) {
			return nil, nil
		}
		return nil, err
	}
	if c.App == nil {
		return nil, nil
	}
	return &c.App.Manifest, nil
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

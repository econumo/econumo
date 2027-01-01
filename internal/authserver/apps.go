package authserver

import (
	"context"
	"errors"
	"slices"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

var (
	ErrAppNotGlobal     = errors.New("only a global app can be changed; a user app's redirect URIs belong to its user's client")
	ErrAppAlreadyGlobal = errors.New("the app is already global")
	ErrAppPublic        = errors.New("the app is public: it has no secret to rotate")
	ErrAppNameRequired  = errors.New("name is required")
	ErrAppBusy          = errs.NewSentinel("authserver.ErrAppBusy", "the app keeps getting new connections; try again")
)

func appNotFound() error { return errs.NewNotFound("OAuth app not found") }

func plain(oe *OAuthError) error { return errors.New(oe.Description) }

func (s *Service) getApp(ctx context.Context, id vo.Id) (*model.OAuthClient, error) {
	c, err := s.repo.GetClient(ctx, id)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return nil, appNotFound()
		}
		return nil, err
	}
	return c, nil
}

func globalName(raw string) (string, error) {
	name, oe := cleanClientName(raw)
	if oe != nil {
		return "", plain(oe)
	}
	if name == "" {
		return "", ErrAppNameRequired
	}
	return name, nil
}

// RegisterGlobalApp returns the raw secret, "" for a public app.
func (s *Service) RegisterGlobalApp(ctx context.Context, name string, redirectURIs []string, public bool) (model.OAuthClient, string, error) {
	name, err := globalName(name)
	if err != nil {
		return model.OAuthClient{}, "", err
	}
	if oe := checkRedirectURIs(redirectURIs); oe != nil {
		return model.OAuthClient{}, "", plain(oe)
	}
	c := model.OAuthClient{ID: vo.NewId(), Name: name, RedirectURIs: slices.Clone(redirectURIs), CreatedAt: s.clock.Now().UTC(), IsGlobal: true}
	var raw string
	if !public {
		r, hash, err := newSecret()
		if err != nil {
			return model.OAuthClient{}, "", err
		}
		raw, c.SecretHash = r, &hash
	}
	if err := s.repo.InsertClient(ctx, &c); err != nil {
		return model.OAuthClient{}, "", err
	}
	return c, raw, nil
}

func (s *Service) ListApps(ctx context.Context) ([]model.OAuthApp, error) {
	clients, err := s.repo.ListClients(ctx)
	if err != nil {
		return nil, err
	}
	grants, err := s.repo.ListAllUnrevokedGrants(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	byClient := map[vo.Id][]model.OAuthGrant{}
	for _, g := range grants {
		if g.IsLive(now) {
			byClient[g.ClientID] = append(byClient[g.ClientID], g)
			if g.ResourceClientID != nil {
				byClient[*g.ResourceClientID] = append(byClient[*g.ResourceClientID], g)
			}
		}
	}
	out := make([]model.OAuthApp, 0, len(clients))
	for _, c := range clients {
		out = append(out, model.OAuthApp{Client: c, Grants: byClient[c.ID]})
	}
	return out, nil
}

// GetApp reads the client after its grants, so a client deleted in between is
// reported as not found rather than with an empty grant list.
// ExcludesThisServer reports a client whose stored manifest lists issuers
// without this server.
func (s *Service) ExcludesThisServer(c model.OAuthClient) bool { return s.excluded(&c) }

func (s *Service) GetApp(ctx context.Context, id vo.Id) (model.OAuthApp, error) {
	grants, err := s.liveGrants(ctx, id)
	if err != nil {
		return model.OAuthApp{}, err
	}
	c, err := s.getApp(ctx, id)
	if err != nil {
		return model.OAuthApp{}, err
	}
	return model.OAuthApp{Client: *c, Grants: grants}, nil
}

func (s *Service) liveGrants(ctx context.Context, clientID vo.Id) ([]model.OAuthGrant, error) {
	all, err := s.repo.ListClientGrants(ctx, clientID)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	return slices.DeleteFunc(all, func(g model.OAuthGrant) bool { return !g.IsLive(now) }), nil
}

// ValidateGlobalAppUpdate checks UpdateGlobalApp's arguments without writing
// anything, for a caller that must refuse before its other changes.
func ValidateGlobalAppUpdate(name *string, redirectURIs []string) error {
	_, err := validGlobalAppUpdate(name, redirectURIs)
	return err
}

// validGlobalAppUpdate returns the cleaned name, "" when name is nil.
func validGlobalAppUpdate(name *string, redirectURIs []string) (string, error) {
	var cleaned string
	if name != nil {
		var err error
		if cleaned, err = globalName(*name); err != nil {
			return "", err
		}
	}
	if len(redirectURIs) > 0 {
		if oe := checkRedirectURIs(redirectURIs); oe != nil {
			return "", plain(oe)
		}
	}
	return cleaned, nil
}

// UpdateGlobalApp leaves the name unchanged when name is nil and the redirect
// URIs when redirectURIs is empty. The read and the write share the client row
// lock, so a concurrent change to the field left alone is not overwritten.
// An embeddable app's origin stays among new redirect URIs: the code exchange
// presents it as the redirect URI.
func (s *Service) UpdateGlobalApp(ctx context.Context, id vo.Id, name *string, redirectURIs []string) error {
	newName, err := validGlobalAppUpdate(name, redirectURIs)
	if err != nil {
		return err
	}
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockClient(ctx, id); err != nil {
			if _, ok := errs.AsNotFound(err); ok {
				return appNotFound()
			}
			return err
		}
		c, err := s.getApp(ctx, id)
		if err != nil {
			return err
		}
		if !c.IsGlobal {
			return ErrAppNotGlobal
		}
		if name == nil {
			newName = c.Name
		}
		uris := c.RedirectURIs
		if len(redirectURIs) > 0 {
			uris = slices.Clone(redirectURIs)
			if c.App != nil && !slices.Contains(uris, c.App.Origin) {
				uris = append(uris, c.App.Origin)
				if oe := checkRedirectURIs(uris); oe != nil {
					return plain(oe)
				}
			}
		}
		n, err := s.repo.UpdateGlobalClient(ctx, id, newName, uris)
		if err != nil {
			return err
		}
		if n == 0 {
			return appNotFound()
		}
		return nil
	})
}

func (s *Service) MakeAppGlobal(ctx context.Context, id vo.Id) error {
	c, err := s.getApp(ctx, id)
	if err != nil {
		return err
	}
	if c.IsGlobal {
		return ErrAppAlreadyGlobal
	}
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if c.OwnerUserID != nil {
			if _, err := s.creds.LockForOAuth(ctx, *c.OwnerUserID); err != nil && !isNotFound(err) {
				return err
			}
		}
		if err := s.repo.LockClient(ctx, id); err != nil {
			return err
		}
		n, err := s.repo.MakeClientGlobal(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := s.getApp(ctx, id); err != nil {
				return err
			}
			return ErrAppAlreadyGlobal
		}
		if c.OwnerUserID == nil {
			return nil
		}
		// A user app is installed for its owner with no row; an official app
		// is not, so an owner with none keeps it, to approve again.
		_, err = s.repo.GetInstall(ctx, *c.OwnerUserID, id)
		if !isNotFound(err) {
			return err
		}
		if _, err := s.repo.Reinstall(ctx, *c.OwnerUserID, id, s.clock.Now().UTC()); err != nil {
			return err
		}
		return s.placeApp(ctx, *c.OwnerUserID, id)
	})
}

// RotateAppSecret returns the new raw secret; the old one stops working at once.
func (s *Service) RotateAppSecret(ctx context.Context, id vo.Id) (string, error) {
	c, err := s.getApp(ctx, id)
	if err != nil {
		return "", err
	}
	if c.SecretHash == nil {
		return "", ErrAppPublic
	}
	raw, hash, err := newSecret()
	if err != nil {
		return "", err
	}
	n, err := s.repo.SetClientSecret(ctx, id, hash)
	if err != nil {
		return "", err
	}
	if n == 0 {
		if _, err := s.getApp(ctx, id); err != nil {
			return "", err
		}
		return "", ErrAppPublic
	}
	return raw, nil
}

// DisconnectApp revokes the app's grants and drops its outstanding
// authorization codes and approvals, only userID's when it is set, and returns
// how many live grants it revoked. A consent given after this commits is a new
// connection. The app stays installed: each approval becomes consent_required.
func (s *Service) DisconnectApp(ctx context.Context, id vo.Id, userID *vo.Id) (int, error) {
	if _, err := s.getApp(ctx, id); err != nil {
		return 0, err
	}
	return s.invalidateApp(ctx, id, invalidation{scope: userID})
}

// DeleteApp revokes every grant and its access tokens, then deletes the client.
func (s *Service) DeleteApp(ctx context.Context, id vo.Id) (int, error) {
	n, err := s.deleteApp(ctx, id, nil)
	return n, publicAppErr(err)
}

var errAppOwnerChanged = errors.New("the app no longer belongs to the user")

// deleteApp deletes only while the app is still expectedOwner's when that is
// set, returning errAppOwnerChanged otherwise, and errAppGone when the client
// row no longer exists.
func (s *Service) deleteApp(ctx context.Context, id vo.Id, expectedOwner *vo.Id) (int, error) {
	inv := invalidation{after: func(ctx context.Context) error {
		_, err := s.repo.DeleteClient(ctx, id)
		return err
	}}
	if expectedOwner != nil {
		inv.locked = func(ctx context.Context) error {
			c, err := s.getApp(ctx, id)
			if err != nil {
				return err
			}
			if c.OwnerUserID == nil || !c.OwnerUserID.Equal(*expectedOwner) {
				return errAppOwnerChanged
			}
			return nil
		}
	}
	return s.invalidateAppRaw(ctx, id, inv)
}

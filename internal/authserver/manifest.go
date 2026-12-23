package authserver

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	ManifestRefreshInterval = 24 * time.Hour
	ManifestCheckEvery      = time.Hour
)

var ErrAppNotEmbeddable = errors.New("the app has no app URL")

func (s *Service) SetManifestFetcher(f ManifestFetcher) { s.fetcher = f }

func (s *Service) fetchApp(ctx context.Context, origin string, policy FetchPolicy) (model.FetchedApp, error) {
	if s.fetcher == nil {
		return model.FetchedApp{}, ErrManifestUnavailable
	}
	return s.fetcher.FetchManifest(ctx, origin, policy)
}

func isNotFound(err error) bool {
	_, ok := errs.AsNotFound(err)
	return ok
}

// storedApp is the copy to store over held, the copy read under the client
// lock (nil for a new app). A reset page that gave no answer keeps held's
// offline, but only on the same origin: another one has yet to prove it.
func storedApp(origin string, f model.FetchedApp, now time.Time, held *model.OAuthClientApp) model.OAuthClientApp {
	m := f.Manifest
	if f.OfflineUnknown {
		m.Offline = held != nil && held.Origin == origin && held.Manifest.Offline
	}
	return model.OAuthClientApp{Origin: origin, Manifest: m, HasLogo: f.Logo != nil, FetchedAt: now, CheckedAt: &now}
}

// keepLogo: a logo that failed to download keeps the previous copy, but a
// manifest that no longer names one clears it.
func keepLogo(f model.FetchedApp) bool {
	return f.Logo == nil && f.Manifest.Logo != ""
}

// withOrigin replaces the previous origin in the redirect URIs with origin, or
// adds it.
func withOrigin(uris []string, previous, origin string) []string {
	out := make([]string, 0, len(uris)+1)
	for _, u := range uris {
		if previous != "" && u == previous {
			u = origin
		}
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	if !slices.Contains(out, origin) {
		out = append(out, origin)
	}
	return out
}

// RegisterEmbeddableApp registers a global app that the shell embeds from
// appURL, public unless confidential; it returns the raw secret, "" for a
// public app. Nothing is stored unless the manifest was fetched and is valid.
func (s *Service) RegisterEmbeddableApp(ctx context.Context, name, appURL string, redirectURIs []string, confidential bool) (model.OAuthClient, string, error) {
	name, err := globalName(name)
	if err != nil {
		return model.OAuthClient{}, "", err
	}
	origin, err := model.NormalizeAppOrigin(appURL)
	if err != nil {
		return model.OAuthClient{}, "", err
	}
	uris := withOrigin(redirectURIs, "", origin)
	if oe := checkRedirectURIs(uris); oe != nil {
		return model.OAuthClient{}, "", plain(oe)
	}
	fetched, err := s.fetchApp(ctx, origin, globalFetchPolicy)
	if err != nil {
		return model.OAuthClient{}, "", err
	}
	if !fetched.Manifest.AllowsIssuer(s.issuerKey) {
		return model.OAuthClient{}, "", ErrAppNotForServer
	}
	now := s.clock.Now().UTC()
	app := storedApp(origin, fetched, now, nil)
	c := model.OAuthClient{ID: vo.NewId(), Name: name, RedirectURIs: uris, CreatedAt: now, IsGlobal: true}
	var raw string
	if confidential {
		r, hash, err := newSecret()
		if err != nil {
			return model.OAuthClient{}, "", err
		}
		raw, c.SecretHash = r, &hash
	}
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.InsertClient(ctx, &c); err != nil {
			return err
		}
		_, err := s.repo.SetClientApp(ctx, c.ID, app, fetched.Logo, false)
		return err
	})
	if err != nil {
		return model.OAuthClient{}, "", err
	}
	c.App = &app
	return c, raw, nil
}

// accessLoss is what storing a new copy of an app ends.
type accessLoss int

const (
	losesNothing accessLoss = iota
	// losesAssistants: the app's MCP server moved or is gone. Its assistants'
	// connections end, so that the old address, restored later, revives none.
	losesAssistants
	// losesAll: the permission snapshot users approved changed.
	losesAll
)

func lossFrom(held *model.OAuthClient, origin string, m model.AppManifest) accessLoss {
	switch {
	case held.App == nil:
		return losesNothing
	case held.App.Manifest.Asks(held.App.Origin) != m.Asks(origin):
		return losesAll
	case appAddress(held) != "" && held.App.Manifest.MCP != m.MCP:
		return losesAssistants
	}
	return losesNothing
}

// logAssistantsLost records a change that is not reported to the caller: it can
// disconnect every user's assistants, also from the daily refresh.
func logAssistantsLost(ctx context.Context, id vo.Id, loss accessLoss, revoked int, err error) {
	if err == nil && loss == losesAssistants {
		slog.InfoContext(ctx, "app mcp address changed, assistants disconnected", "client_id", id.String(), "grants", revoked)
	}
}

// SetAppURL points a global app at a new address, replacing its previous
// origin among the redirect URIs. Approvals and grants are invalidated only
// when the app already had an address and the permission snapshot users
// approved (origin and permission list) changes: a client that had none has
// no approvals, and its grants come from the redirect consent flow. It
// reports whether it invalidated them; a changed MCP address alone ends only
// the assistants' connections and is not reported.
func (s *Service) SetAppURL(ctx context.Context, id vo.Id, appURL string) (bool, error) {
	origin, err := model.NormalizeAppOrigin(appURL)
	if err != nil {
		return false, err
	}
	c, err := s.getApp(ctx, id)
	if err != nil {
		return false, err
	}
	if !c.IsGlobal {
		return false, ErrAppNotGlobal
	}
	fetched, err := s.fetchApp(ctx, origin, globalFetchPolicy)
	if err != nil {
		return false, err
	}
	if !fetched.Manifest.AllowsIssuer(s.issuerKey) {
		return false, ErrAppNotForServer
	}
	now := s.clock.Now().UTC()
	// current is read under the client lock; loss is decided on it.
	var current *model.OAuthClient
	var loss accessLoss
	reread := func(ctx context.Context) error {
		cur, err := s.getApp(ctx, id)
		if err != nil {
			return err
		}
		if !cur.IsGlobal {
			return ErrAppNotGlobal
		}
		current, loss = cur, lossFrom(cur, origin, fetched.Manifest)
		return nil
	}
	store := func(ctx context.Context) error {
		previous := ""
		if current.App != nil {
			previous = current.App.Origin
		}
		uris := withOrigin(current.RedirectURIs, previous, origin)
		if oe := checkRedirectURIs(uris); oe != nil {
			return plain(oe)
		}
		if _, err := s.repo.UpdateGlobalClient(ctx, id, current.Name, uris); err != nil {
			return err
		}
		keep := current.App != nil && current.App.Origin == origin && keepLogo(fetched)
		_, err := s.repo.SetClientApp(ctx, id, storedApp(origin, fetched, now, current.App), fetched.Logo, keep)
		return err
	}
	// A concurrent change can flip the verdict between the two transactions;
	// each attempt decides again under the lock.
	for range deleteAppAttempts {
		invalidate := false
		err := s.tx.WithTx(ctx, func(ctx context.Context) error {
			if err := s.repo.LockClient(ctx, id); err != nil {
				return err
			}
			if err := reread(ctx); err != nil {
				return err
			}
			if loss != losesNothing {
				invalidate = true
				return nil
			}
			return store(ctx)
		})
		if isNotFound(err) {
			return false, appNotFound()
		}
		if err != nil || !invalidate {
			return false, err
		}
		revoked, err := s.invalidateApp(ctx, id, invalidation{
			before: func(ctx context.Context) error {
				err := reread(ctx)
				if err == nil && loss == losesNothing {
					return errSkipInvalidation
				}
				return err
			},
			resourceOnly: func() bool { return loss == losesAssistants },
			after:        store,
		})
		if !errors.Is(err, errSkipInvalidation) {
			logAssistantsLost(ctx, id, loss, revoked, err)
			return err == nil && loss == losesAll, err
		}
	}
	return false, ErrAppBusy
}

// ClearAppURL stops embedding a global app and invalidates its approvals and
// grants; the redirect URIs are left alone. It reports whether there was an
// app URL to clear: an app that is not embeddable is left untouched, its
// grants included.
func (s *Service) ClearAppURL(ctx context.Context, id vo.Id) (bool, error) {
	c, err := s.getApp(ctx, id)
	if err != nil {
		return false, err
	}
	if !c.IsGlobal {
		return false, ErrAppNotGlobal
	}
	if c.App == nil {
		return false, nil
	}
	_, err = s.invalidateApp(ctx, id, invalidation{
		before: func(ctx context.Context) error {
			cur, err := s.getApp(ctx, id)
			if err != nil {
				return err
			}
			if !cur.IsGlobal {
				return ErrAppNotGlobal
			}
			if cur.App == nil {
				return errSkipInvalidation
			}
			return nil
		},
		after: func(ctx context.Context) error {
			_, err := s.repo.ClearClientApp(ctx, id)
			return err
		},
	})
	if errors.Is(err, errSkipInvalidation) {
		return false, nil
	}
	return err == nil, err
}

// RefreshApp reports whether the permission snapshot changed (approvals and
// grants were then invalidated); a changed MCP address alone ends only the
// assistants' connections and is not reported. A failed fetch keeps the stored
// copy and only stamps the check time.
func (s *Service) RefreshApp(ctx context.Context, id vo.Id) (bool, error) {
	c, err := s.getApp(ctx, id)
	if err != nil {
		return false, err
	}
	if c.App == nil {
		return false, ErrAppNotEmbeddable
	}
	origin := c.App.Origin
	policy := s.userFetchPolicy()
	if c.IsGlobal {
		policy = globalFetchPolicy
	}
	fetched, err := s.fetchApp(ctx, origin, policy)
	now := s.clock.Now().UTC()
	if err != nil {
		if merr := s.repo.MarkClientAppChecked(ctx, id, now); merr != nil {
			return false, merr
		}
		errType := "unavailable"
		if errors.Is(err, ErrManifestInvalid) {
			errType = "invalid"
		}
		slog.WarnContext(ctx, "app manifest refresh failed", "client_id", id.String(), "err_type", errType)
		return false, err
	}
	perms := fetched.Manifest.Asks(origin)
	// Refused like an invalid manifest: the stored copy stays, approvals too.
	if err := aiNeedsGlobal(perms.Requested, c); err != nil {
		if merr := s.repo.MarkClientAppChecked(ctx, id, now); merr != nil {
			return false, merr
		}
		slog.WarnContext(ctx, "app manifest refresh failed", "client_id", id.String(), "err_type", "ai_not_allowed")
		return false, err
	}
	// held is the copy stale last read under the client lock; store runs
	// only after it, in the same transaction.
	var held *model.OAuthClientApp
	store := func(ctx context.Context) error {
		_, err := s.repo.SetClientApp(ctx, id, storedApp(origin, fetched, now, held), fetched.Logo, keepLogo(fetched))
		return err
	}
	// Compared against the copy re-read under the client lock, not against c:
	// a concurrent --app-url or another refresher may have moved it meanwhile.
	stale := func(ctx context.Context) (moved bool, loss accessLoss, err error) {
		cur, err := s.getApp(ctx, id)
		if err != nil {
			return false, losesNothing, err
		}
		held = cur.App
		if cur.App == nil || cur.App.Origin != origin {
			return true, losesNothing, nil
		}
		if err := aiNeedsGlobal(perms.Requested, cur); err != nil {
			return false, losesNothing, err
		}
		// A copy stored while this one was being fetched is the newer one:
		// this answer may predate it, so it neither replaces nor judges it.
		if !cur.App.FetchedAt.Equal(c.App.FetchedAt) || !reflect.DeepEqual(cur.App.Manifest, c.App.Manifest) {
			return true, losesNothing, nil
		}
		return false, lossFrom(cur, origin, fetched.Manifest), nil
	}
	loss := losesNothing
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockClient(ctx, id); err != nil {
			return err
		}
		var moved bool
		var err error
		moved, loss, err = stale(ctx)
		if err != nil || moved || loss != losesNothing {
			return err
		}
		return store(ctx)
	})
	if err != nil || loss == losesNothing {
		if isNotFound(err) {
			return false, appNotFound()
		}
		return false, err
	}
	revoked, err := s.invalidateApp(ctx, id, invalidation{
		before: func(ctx context.Context) error {
			var moved bool
			var err error
			moved, loss, err = stale(ctx)
			if err != nil {
				return err
			}
			// Another refresher may have applied the same change and users
			// approved it since: theirs are not to be dropped again.
			if moved || loss == losesNothing {
				return errSkipInvalidation
			}
			return nil
		},
		resourceOnly: func() bool { return loss == losesAssistants },
		after:        store,
	})
	if errors.Is(err, errSkipInvalidation) {
		return false, nil
	}
	logAssistantsLost(ctx, id, loss, revoked, err)
	return err == nil && loss == losesAll, err
}

// RefreshDueApps refreshes the apps whose last check is older than
// ManifestRefreshInterval, each only after claiming it, so that of several
// processes one fetches. It returns how many it refreshed.
func (s *Service) RefreshDueApps(ctx context.Context) int {
	if s.appsDisabled {
		return 0
	}
	now := s.clock.Now().UTC()
	cutoff := now.Add(-ManifestRefreshInterval)
	due, err := s.repo.ListAppsDueForCheck(ctx, cutoff)
	if err != nil {
		slog.WarnContext(ctx, "app manifest refresh: listing due apps failed", "err", err)
		return 0
	}
	// Global apps first, so slow addresses users supplied cannot starve them.
	slices.SortStableFunc(due, func(a, b model.OAuthClient) int {
		switch {
		case a.IsGlobal == b.IsGlobal:
			return 0
		case a.IsGlobal:
			return -1
		}
		return 1
	})
	refreshed := 0
	for _, c := range due {
		if ctx.Err() != nil {
			break
		}
		if s.inert(&c) {
			continue
		}
		won, err := s.repo.ClaimAppCheck(ctx, c.ID, cutoff, now)
		if err != nil {
			slog.WarnContext(ctx, "app manifest refresh: claim failed", "client_id", c.ID.String(), "err", err)
			continue
		}
		if !won {
			continue
		}
		_, err = s.RefreshApp(ctx, c.ID)
		switch {
		case err == nil:
			refreshed++
		case !errors.Is(err, ErrManifestUnavailable) && !errors.Is(err, ErrManifestInvalid) && !isAINotAllowed(err):
			slog.WarnContext(ctx, "app manifest refresh: store failed", "client_id", c.ID.String(), "err", err)
		}
	}
	return refreshed
}

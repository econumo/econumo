package authserver

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/port"
)

const (
	AppOriginReload        = time.Minute
	appOriginReloadTimeout = 5 * time.Second
)

func (s *Service) AppOrigins(ctx context.Context) ([]string, error) {
	if s.appsDisabled {
		return nil, nil
	}
	if !s.userInstall || s.allowHTTP {
		return s.repo.ListAppOrigins(ctx, !s.userInstall)
	}
	global, err := s.repo.ListAppOrigins(ctx, true)
	if err != nil {
		return nil, err
	}
	all, err := s.repo.ListAppOrigins(ctx, false)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(o string) bool {
		return model.AppOriginNeedsHTTPAllowance(o) && !slices.Contains(global, o)
	}), nil
}

func (s *Service) SetAppOriginsChanged(fn func()) { s.originsChanged = fn }

type afterCommitter interface {
	AfterCommit(ctx context.Context, key any, fn func(ctx context.Context)) bool
}

type appOriginsChangedKey struct{}

// appOriginsChanged runs inside the transaction that adds or removes an app
// origin; the set is told only once that transaction commits, since a reload
// before the commit would read the old rows on another connection.
func (s *Service) appOriginsChanged(ctx context.Context) {
	fn := s.originsChanged
	if fn == nil {
		return
	}
	if ac, ok := s.tx.(afterCommitter); ok && ac.AfterCommit(ctx, appOriginsChangedKey{}, func(context.Context) { fn() }) {
		return
	}
	fn()
}

type AppOriginSource interface {
	AppOrigins(ctx context.Context) ([]string, error)
}

// AppOriginCache is the origin set the CORS middleware consults on every
// cross-origin API request, so it reads the database at most once per
// AppOriginReload, or on the next request after Invalidate.
type AppOriginCache struct {
	src           AppOriginSource
	clock         port.Clock
	reloadTimeout time.Duration

	// reload admits one reloader; requests arriving meanwhile answer from the
	// current set instead of queueing behind the database.
	reload sync.Mutex

	mu       sync.RWMutex
	set      map[string]struct{}
	loadedAt time.Time
	tried    bool
	// gen moves on Invalidate; a load records the gen it started at, so an
	// invalidation during a running load still makes the next request reload.
	gen       uint64
	loadedGen uint64
}

func NewAppOriginCache(src AppOriginSource, clock port.Clock) *AppOriginCache {
	return &AppOriginCache{src: src, clock: clock, reloadTimeout: appOriginReloadTimeout}
}

func (c *AppOriginCache) HasOrigin(ctx context.Context, origin string) bool {
	if origin == "" || origin == "null" {
		return false
	}
	if c.due() && c.reload.TryLock() {
		if c.due() {
			c.load(ctx)
		}
		c.reload.Unlock()
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.set[origin]
	return ok
}

// Invalidate makes the next request reload the set: this process just added
// or removed an app origin. Changes made by the CLI run in another process
// and wait for the regular reload.
func (c *AppOriginCache) Invalidate() {
	c.mu.Lock()
	c.gen++
	c.mu.Unlock()
}

func (c *AppOriginCache) due() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	now := c.clock.Now()
	return !c.tried || c.gen != c.loadedGen || now.Sub(c.loadedAt) >= AppOriginReload || now.Before(c.loadedAt)
}

// A failed reload keeps the previous set (none before the first success, so
// no app origin is allowed) and waits a full interval before the next try.
// The reload outlives a cancelled request but not a hung database: it holds
// the reload lock, so without its own deadline no reload would run again.
func (c *AppOriginCache) load(ctx context.Context) {
	c.mu.RLock()
	gen := c.gen
	c.mu.RUnlock()
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.reloadTimeout)
	defer cancel()
	origins, err := c.src.AppOrigins(rctx)
	now := c.clock.Now()
	if err != nil {
		slog.WarnContext(ctx, "app origin reload failed", "err_type", fmt.Sprintf("%T", err))
		c.mu.Lock()
		c.tried, c.loadedAt, c.loadedGen = true, now, gen
		c.mu.Unlock()
		return
	}
	set := make(map[string]struct{}, len(origins))
	for _, o := range origins {
		if o != "" && o != "null" {
			set[o] = struct{}{}
		}
	}
	c.mu.Lock()
	c.set, c.tried, c.loadedAt, c.loadedGen = set, true, now, gen
	c.mu.Unlock()
}

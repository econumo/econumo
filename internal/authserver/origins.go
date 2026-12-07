package authserver

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/shared/port"
)

const (
	AppOriginReload        = time.Minute
	appOriginReloadTimeout = 5 * time.Second
)

func (s *Service) AppOrigins(ctx context.Context) ([]string, error) {
	return s.repo.ListAppOrigins(ctx, !s.userInstall)
}

type AppOriginSource interface {
	AppOrigins(ctx context.Context) ([]string, error)
}

// AppOriginCache is the origin set the CORS middleware consults on every
// cross-origin API request, so it reads the database at most once per
// AppOriginReload.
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

func (c *AppOriginCache) due() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	now := c.clock.Now()
	return !c.tried || now.Sub(c.loadedAt) >= AppOriginReload || now.Before(c.loadedAt)
}

// A failed reload keeps the previous set (none before the first success, so
// no app origin is allowed) and waits a full interval before the next try.
// The reload outlives a cancelled request but not a hung database: it holds
// the reload lock, so without its own deadline no reload would run again.
func (c *AppOriginCache) load(ctx context.Context) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.reloadTimeout)
	defer cancel()
	origins, err := c.src.AppOrigins(rctx)
	now := c.clock.Now()
	if err != nil {
		slog.WarnContext(ctx, "app origin reload failed", "err_type", fmt.Sprintf("%T", err))
		c.mu.Lock()
		c.tried, c.loadedAt = true, now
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
	c.set, c.tried, c.loadedAt = set, true, now
	c.mu.Unlock()
}

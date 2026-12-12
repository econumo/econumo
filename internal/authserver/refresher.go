package authserver

import (
	"context"
	"time"
)

type ManifestRefresher struct {
	svc   *Service
	every time.Duration
}

func NewManifestRefresher(s *Service) *ManifestRefresher {
	return &ManifestRefresher{svc: s, every: ManifestCheckEvery}
}

// StartPolling refreshes the due apps now and then every ManifestCheckEvery
// until ctx ends; it does nothing while the OAuth server is disabled or no
// fetcher is set.
func (r *ManifestRefresher) StartPolling(ctx context.Context) {
	if !r.svc.Enabled() || r.svc.fetcher == nil {
		return
	}
	go func() {
		r.svc.RefreshDueApps(ctx)
		ticker := time.NewTicker(r.every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r.svc.RefreshDueApps(ctx)
			}
		}
	}()
}

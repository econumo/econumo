package router

import (
	"context"
	"net/http"
	"time"

	"github.com/econumo/econumo/internal/web/httpx"
)

// Pinger is the minimal database-health contract the health-check needs. The
// storage backend's *sql.DB satisfies this (PingContext), but the router only
// depends on this narrow interface so it stays decoupled from database/sql.
type Pinger interface {
	Ping(ctx context.Context) error
}

// healthPingTimeout stays under the 5 s the healthcheck command waits, so a
// database that hangs is answered with a 503. It is not much shorter because
// SQLite has a single connection and the ping can queue behind a long write.
const healthPingTimeout = 4 * time.Second

// healthCheckHandler returns a handler for GET /health: 200 with
// {"database": true}, or 503 with {"database": false} when the database does
// not answer. When db is nil the database is reported as healthy, used before
// a backend is wired so the route is always mountable.
func healthCheckHandler(db Pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dbUp := true
		if db != nil {
			ctx, cancel := context.WithTimeout(r.Context(), healthPingTimeout)
			defer cancel()
			dbUp = db.Ping(ctx) == nil
		}
		// a cached answer would report the server up after it went down
		w.Header().Set("Cache-Control", "no-store")
		data := map[string]bool{"database": dbUp}
		if !dbUp {
			httpx.Unavailable(w, data)
			return
		}
		httpx.OK(w, data)
	}
}

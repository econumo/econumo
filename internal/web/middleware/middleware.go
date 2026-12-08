// Package middleware provides the global HTTP middleware chain for the Econumo
// API. Each middleware is a plain func(http.Handler) http.Handler (stdlib only
// — no router dependency). The chain order (outer -> inner) is:
//
//	requestid -> accesslog -> activity -> recover -> cors -> timezone -> language -> [auth]
//
// The router wraps the whole tree, SPA included, in SecurityHeaders and then
// Compress, outside every per-group chain.
//
// The token-authentication middleware is intentionally NOT implemented here: it
// is security-sensitive and is built as part of the user module (Phase 2),
// where it will verify the RS256 token and stash the user id into the request
// context. See the documented placeholder near the bottom of this file.
package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/web/httpx"
)

// Middleware is a single composable HTTP middleware.
type Middleware func(http.Handler) http.Handler

// Chain composes middlewares so that the first argument is the outermost
// wrapper and the last is closest to the final handler. Given
// Chain(a, b, c)(h) the request flows a -> b -> c -> h.
func Chain(mws ...Middleware) Middleware {
	return func(next http.Handler) http.Handler {
		// Apply in reverse so the first middleware ends up outermost.
		for i := len(mws) - 1; i >= 0; i-- {
			next = mws[i](next)
		}
		return next
	}
}

type ctxKey int

const (
	ctxKeyRequestID ctxKey = iota
)

// requestIDHeader is the response header carrying the generated id.
const requestIDHeader = "X-Request-Id"

// exposedHeaders are the response headers a cross-origin caller may READ.
// Browsers hide every other header from JS on a cross-origin response, so a
// separately-hosted SPA would silently see no Retry-After and fall back to a
// guessed cooldown. Retry-After is meaningful on 200 (the resend cooldown),
// 403 (the email-verification handshake) and 429 (the rate-limit cap).
const exposedHeaders = requestIDHeader + ", Retry-After"

// SecurityHeaders sets conservative browser-hardening headers on every response
// (API and the served SPA alike): nosniff, deny framing (bearer tokens live in
// localStorage, so clickjacking matters), and a tight referrer policy. It sets
// no resource-restricting CSP — that needs per-deployment origin allowlisting —
// but `frame-ancestors 'none'` closes the framing hole without touching resource
// loads. HSTS is intentionally omitted: TLS is terminated by the deployment's
// proxy, and hardcoding it would break plain-HTTP LAN installs.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// RequestID generates a random hex id for each request, sets it on the
// X-Request-Id response header, and stashes it in the request context.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newRequestID()
		w.Header().Set(requestIDHeader, id)
		ctx := context.WithValue(r.Context(), ctxKeyRequestID, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequestIDFromCtx returns the request id stored by RequestID, or "" if absent.
func RequestIDFromCtx(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID).(string); ok {
		return v
	}
	return ""
}

func newRequestID() string {
	// UUIDv7: time-ordered, so request ids sort by arrival and correlate cleanly
	// across log lines. Same lib/idiom as domain ids (vo.NewId). NewV7 only fails
	// if the OS entropy source fails (effectively never); fall back to a random
	// UUID so a request id is always present.
	if u, err := uuid.NewV7(); err == nil {
		return u.String()
	}
	return uuid.NewString()
}

// Recover catches panics from downstream handlers, logs them (with the request
// id and full stack trace), and writes the frozen 500 exception envelope. The
// response body never carries the recovered value or stack — logs only.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				activity.FromContext(r.Context()).MarkPanic()
				stack := debug.Stack()
				slog.Error("panic recovered",
					"request_id", RequestIDFromCtx(r.Context()),
					"method", r.Method,
					"path", r.URL.Path,
					"panic", rec,
					"stack", string(stack),
				)
				// Surface the panic to the access log's operation line too
				// (the detailed stack stays in the dedicated record above).
				if lw, ok := w.(*logResponseWriter); ok {
					lw.SetError(fmt.Errorf("panic: %v", rec))
				}
				httpx.Exception(w, "Internal Server Error", "panic")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// CORS controls cross-origin access via an allowlist (ECONUMO_CORS_ALLOW_ORIGIN). The
// default (empty list) is same-domain only: no Access-Control-Allow-Origin is
// emitted, so cross-origin reads are blocked while same-origin requests — which
// the browser never subjects to CORS — keep working (the bundled SPA and API
// share an origin). A configured list reflects a matching request Origin back
// (with Vary: Origin); an unmatched Origin gets no CORS headers. The special
// entry "*" restores allow-all.
//
// The method/header/max-age values are frozen (wire-compatible with existing
// clients, see CLAUDE.md) and are emitted only when an origin is allowed.
// Preflight OPTIONS requests short-circuit with 200.
func CORS(origins []string) Middleware {
	return CORSWithApps(origins, nil)
}

// OriginSet answers whether an origin belongs to an embeddable app.
type OriginSet interface {
	HasOrigin(ctx context.Context, origin string) bool
}

// CORSWithApps is CORS plus the origins of embeddable apps, which get the
// static entries' answer on /api/v1/ only. The answer grants nothing by
// itself: every route still needs a token.
func CORSWithApps(origins []string, apps OriginSet) Middleware {
	allowAll := false
	allowed := make(map[string]struct{}, len(origins))
	for _, o := range origins {
		o = strings.TrimSpace(o)
		switch {
		case o == "":
			continue
		case o == "*":
			allowAll = true
		default:
			allowed[o] = struct{}{}
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			origin := r.Header.Get("Origin")
			switch {
			case allowAll:
				h.Set("Access-Control-Allow-Origin", "*")
			case origin != "":
				_, ok := allowed[origin]
				if !ok && apps != nil && strings.HasPrefix(r.URL.Path, "/api/v1/") {
					ok = apps.HasOrigin(r.Context(), origin)
				}
				if ok {
					h.Set("Access-Control-Allow-Origin", origin)
					h.Add("Vary", "Origin")
				}
			}
			if h.Get("Access-Control-Allow-Origin") != "" {
				h.Set("Access-Control-Allow-Methods", "OPTIONS, POST, GET")
				h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Timezone, X-Request-Id, Idempotency-Key")
				h.Set("Access-Control-Expose-Headers", exposedHeaders)
				h.Set("Access-Control-Max-Age", "3600")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusOK)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Timezone reads the X-Timezone request header, resolves it to a *time.Location
// via time.LoadLocation, and stashes it in the request context. On a missing or
// invalid header the location defaults to UTC.
func Timezone(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		loc := time.UTC
		explicit := false
		if tz := r.Header.Get("X-Timezone"); tz != "" {
			if l, err := time.LoadLocation(tz); err == nil {
				loc, explicit = l, true
			}
		}
		if explicit {
			ctx = reqctx.WithExplicitLocation(ctx, loc)
		} else {
			ctx = reqctx.WithLocation(ctx, loc)
		}
		// Record the resolved timezone as a log dimension. Timezone runs inside
		// AccessLog, so the pointer accumulator carries it back out to both lines.
		reqctx.AddLogAttr(ctx, "timezone", loc.String())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// LocationFromCtx returns the *time.Location stored by Timezone, or time.UTC if
// none was set. It delegates to reqctx so the app layer can read the same value
// without importing this (ui) package.
func LocationFromCtx(ctx context.Context) *time.Location {
	return reqctx.Location(ctx)
}

// Language resolves the Accept-Language header to a supported two-letter tag
// and stores it in the request context. Entries are honored in header order
// (q-values are ignored: browsers already order by preference); the primary
// subtag is matched case-insensitively. No match or no header means the
// context default ("en") applies, and an unservable preference is recorded on
// the operation line as unsupported_language. supported is passed in by the
// composition root (e.g. i18n.Supported) so this package stays decoupled from
// the translation catalogue.
func Language(supported []string) func(http.Handler) http.Handler {
	set := make(map[string]bool, len(supported))
	for _, s := range supported {
		set[s] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var matched, unmatched string
			for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
				tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
				if primary, _, found := strings.Cut(tag, "-"); found {
					tag = primary
				}
				if set[tag] {
					matched = tag
					break
				}
				if unmatched == "" && isLanguageSubtag(tag) {
					unmatched = tag
				}
			}
			// Demand signal for locales we don't ship yet: the caller's top
			// preference we could not serve, recorded even when a lower-ranked
			// entry did match — a non-English speaker almost always lists en as a
			// fallback, so match-only logging would miss exactly who we want to count.
			if unmatched != "" {
				reqctx.AddLogAttr(r.Context(), "unsupported_language", unmatched)
			}
			if matched != "" {
				r = r.WithContext(reqctx.WithLanguage(r.Context(), matched))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// isLanguageSubtag reports whether tag is a bare 2-3 letter primary subtag. The
// Accept-Language header is caller-controlled, so only this shape is recorded —
// it keeps arbitrary bytes out of the logs and the dimension's cardinality bounded.
func isLanguageSubtag(tag string) bool {
	if len(tag) < 2 || len(tag) > 3 {
		return false
	}
	for i := 0; i < len(tag); i++ {
		if tag[i] < 'a' || tag[i] > 'z' {
			return false
		}
	}
	return true
}

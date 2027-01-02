// Package spa serves the built single-page application from an fs.FS (the
// SPA embedded in the binary, or a directory on disk) with SPA history-mode
// fallback: any request that does not map to an existing file and is not an
// API or internal route is served index.html so the client-side router can
// take over.
package spa

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

// indexFile is the SPA entrypoint served for client-routed paths.
const indexFile = "index.html"

// bridgeCallbackPath is where a bank sends the user back with a one-time code
// in the address, which nothing may store or send on as a referrer.
const bridgeCallbackPath = "/import/bridge-callback"

// Handler returns an http.Handler that serves static files from fsys, falling
// back to index.html for unknown paths (SPA history mode). Requests under /api
// or /_ are never rewritten to index.html (they should be handled by the API /
// internal routes; if they reach here they 404 honestly rather than masquerade
// as the SPA shell).
func Handler(fsys fs.FS, overrides map[string]any) http.Handler {
	fileServer := http.FileServerFS(fsys)
	tags := &etags{fsys: fsys, byName: map[string]etagEntry{}}

	// The runtime config is the one templated response. When the caller
	// supplies a config map (production: internal/web/router always builds a
	// COMPLETE one, every key with its default filled in Go), the served
	// document is generated ENTIRELY from it — the dist file is never read,
	// so its content is irrelevant once a map is supplied. The map is fixed
	// for the process lifetime, so the document is built once here
	// (encoding/json sorts map keys — the output is deterministic). Nil/empty
	// overrides fall back to serving the dist file verbatim below: that is
	// the seam several tests use, and the reason the dist file's defaults
	// still matter for `pnpm dev` without a backend (no Go process in front of
	// it to generate this document).
	var runtimeConfig []byte
	if len(overrides) > 0 {
		marshaled, err := json.Marshal(overrides)
		if err != nil {
			panic(fmt.Sprintf("spa: unmarshalable config overrides: %v", err))
		}
		runtimeConfig = fmt.Appendf(nil, "window.econumoConfig = %s;\n", marshaled)
	}
	runtimeConfigTag := etagOf(runtimeConfig)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Clean the request path to prevent directory traversal. path.Clean on
		// an absolute-rooted path collapses ".." segments safely.
		upath := r.URL.Path
		if !strings.HasPrefix(upath, "/") {
			upath = "/" + upath
		}
		cleaned := path.Clean(upath)

		// API and internal routes must not fall back to the SPA shell.
		if isReservedPath(cleaned) {
			http.NotFound(w, r)
			return
		}

		if cleaned == "/econumo-config.js" && runtimeConfig != nil {
			serveRuntimeConfig(w, r, runtimeConfig, runtimeConfigTag)
			return
		}

		// Map the cleaned URL path onto an fs.FS name. path.Clean already
		// collapsed any ".." against the leading "/", but fs.ValidPath
		// re-asserts containment (rooted, no ".."), so the lookup can never
		// escape fsys even if the cleaning above is later weakened.
		name := strings.TrimPrefix(cleaned, "/")
		if name == "" {
			name = "."
		}
		if !fs.ValidPath(name) {
			http.NotFound(w, r)
			return
		}

		if fileExists(fsys, name) {
			setCacheControl(w, cleaned)
			tags.set(w, name)
			fileServer.ServeHTTP(w, r)
			return
		}

		// A missing path that LOOKS like a static asset (has a file extension) must
		// 404, not fall back to the SPA shell. Returning index.html (200) for a
		// missing .svg/.js/.png masks the error: an <object data="...">, <img>, or
		// fetch() for that asset receives HTML with a 200 and never triggers its
		// error/fallback path. (Concretely: the app-header logo uses
		// <object data="~assets/econumo.svg"> with an <img> fallback; under nginx
		// the missing data URL 404'd so the <img> rendered, but the SPA-shell
		// fallback hid that 404 and the logo vanished.) Client routes are
		// extensionless and still fall through to index.html below.
		if path.Ext(cleaned) != "" {
			http.NotFound(w, r)
			return
		}

		// SPA fallback: serve index.html for client-side routes.
		if cleaned == bridgeCallbackPath {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
		} else {
			setCacheControl(w, "/"+indexFile)
			tags.set(w, indexFile)
		}
		http.ServeFileFS(w, r, fsys, indexFile)
	})
}

func serveRuntimeConfig(w http.ResponseWriter, r *http.Request, content []byte, tag string) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", tag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
}

// Files embedded in the binary carry no modification time, so without an ETag
// a no-cache file can never be answered 304 and every revalidation downloads it
// whole. The tag is weak because Compress serves the same file gzipped or not.
// Entries are keyed by size and mtime so a directory on disk that changes under
// a running server (local development) gets fresh tags.
type etags struct {
	fsys   fs.FS
	mu     sync.Mutex
	byName map[string]etagEntry
}

type etagEntry struct {
	size    int64
	modTime time.Time
	tag     string
}

func (e *etags) set(w http.ResponseWriter, name string) {
	if tag := e.get(name); tag != "" {
		w.Header().Set("ETag", tag)
	}
}

func (e *etags) get(name string) string {
	info, err := fs.Stat(e.fsys, name)
	if err != nil {
		return ""
	}
	e.mu.Lock()
	entry, ok := e.byName[name]
	e.mu.Unlock()
	if ok && entry.size == info.Size() && entry.modTime.Equal(info.ModTime()) {
		return entry.tag
	}
	data, err := fs.ReadFile(e.fsys, name)
	if err != nil {
		return ""
	}
	tag := etagOf(data)
	e.mu.Lock()
	e.byName[name] = etagEntry{size: info.Size(), modTime: info.ModTime(), tag: tag}
	e.mu.Unlock()
	return tag
}

func etagOf(data []byte) string {
	sum := sha256.Sum256(data)
	return `W/"` + hex.EncodeToString(sum[:16]) + `"`
}

// setCacheControl picks the caching policy by path. Vite-fingerprinted files
// under /assets/ are content-addressed, so they never change and cache forever.
// Everything else (index.html, econumo-config.js, manifest, icons) keeps its
// name across deploys and must revalidate on every load: without an explicit
// Cache-Control, iOS home-screen web apps heuristically cache the shell across
// launches and keep running the old bundle until the icon is re-added.
// no-cache still allows storing — revalidation is a cheap 304 via the ETag.
func setCacheControl(w http.ResponseWriter, cleaned string) {
	if strings.HasPrefix(cleaned, "/assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
}

// isReservedPath reports whether the path belongs to a server-side route group
// (API, internal, or the RFC 8615 /.well-known/ namespace) that must never be
// served the SPA shell. The well-known documents (ACME challenges, OAuth
// metadata, …) are fetched by robots that parse them as JSON or text: handing
// them index.html with a 200 turns "not configured" into a parse error, and the
// missing-asset rule only catches paths that carry a file extension.
func isReservedPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/") ||
		p == "/_" || strings.HasPrefix(p, "/_/") ||
		p == "/.well-known" || strings.HasPrefix(p, "/.well-known/")
}

// fileExists reports whether name is an existing regular file (not a
// directory). Directories fall through to the SPA fallback so that e.g.
// "/accounts" does not accidentally serve a directory listing.
func fileExists(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

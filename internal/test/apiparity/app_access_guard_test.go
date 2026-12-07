package apiparity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/web/middleware"
)

// appClassifiedRouteLines scans every route registration a write-scoped app
// token could reach, desktop included (routeSourceLines skips it because the
// parity harness never mounts it): only the private admin listener is left out.
func appClassifiedRouteLines(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRoot(t), "internal", "*", "api", "routes.go"))
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]string{}
	for _, f := range files {
		if rel, _ := filepath.Rel(repoRoot(t), f); filepath.ToSlash(rel) == "internal/admin/api/routes.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			if m := routePatternRe.FindStringSubmatch(line); m != nil {
				if _, dup := routes[m[1]]; dup {
					t.Fatalf("route %s is registered twice", m[1])
				}
				routes[m[1]] = line
			}
		}
	}
	if _, ok := routes["POST /api/v1/desktop/set-password"]; !ok {
		t.Fatal("the app-access scan missed the desktop routes")
	}
	if len(routes) < len(registeredRoutes(t)) {
		t.Fatal("the app-access scan found fewer routes than the parity scan")
	}
	return routes
}

func TestGuard_EveryRouteIsAppClassified(t *testing.T) {
	for route := range appClassifiedRouteLines(t) {
		if _, ok := middleware.AppAccessRoutes[route]; !ok {
			t.Errorf("%s is not in middleware.AppAccessRoutes: classify it (app-denied unless reviewed)", route)
		}
	}
}

func TestGuard_AppAccessTableHasNoStaleRoutes(t *testing.T) {
	routes := appClassifiedRouteLines(t)
	for route := range middleware.AppAccessRoutes {
		if _, ok := routes[route]; !ok {
			t.Errorf("middleware.AppAccessRoutes has %s, but no such route is registered", route)
		}
	}
}

func TestGuard_ReadonlyAllowedPathsAreAppDenied(t *testing.T) {
	for path := range middleware.ReadonlyAllowedPaths {
		if middleware.AppAccessRoutes["POST "+path] != middleware.AppDenied {
			t.Errorf("POST %s is on ReadonlyAllowedPaths and must be app-denied", path)
		}
	}
}

func TestGuard_ReadScopePathsAreAppAllowed(t *testing.T) {
	for path := range middleware.ReadScopePaths {
		if middleware.AppAccessRoutes["GET "+path] != middleware.AppAllowed {
			t.Errorf("GET %s is readable with a read token and must be app-allowed", path)
		}
	}
}

func TestGuard_AppDenyCategories(t *testing.T) {
	deniedPrefixes := []string{
		"/api/v1/authserver/", "/api/v1/oauth/", "/api/v1/connection/", "/api/v1/desktop/", "/api/v1/import/ingest-",
	}
	deniedActions := []string{"grant-access", "accept-access", "decline-access", "revoke-access"}
	deniedPaths := map[string]bool{}
	for _, a := range []string{
		"logout-user", "get-session-list", "revoke-session", "revoke-other-sessions", "get-personal-token-list",
		"create-personal-token", "revoke-personal-token", "update-password", "request-email-change", "confirm-email-change",
		"resend-email-change-code", "create-billing-link", "get-billing-access", "update-analytics", "update-ai", "update-ai-suggestions",
	} {
		deniedPaths["/api/v1/user/"+a] = true
	}
	for _, a := range []string{
		"create-source", "delete-source", "link-account", "ignore-account", "unlink-account", "claim-setup-token",
		"get-credential-key", "set-credential-key", "list-external-accounts", "sync-source",
	} {
		deniedPaths["/api/v1/import/"+a] = true
	}
	for _, a := range []string{
		"get-settings", "update-settings", "start-channel-link", "confirm-channel-link", "cancel-channel-link", "disconnect-channel",
	} {
		deniedPaths["/api/v1/notification/"+a] = true
	}

	lines := appClassifiedRouteLines(t)
	seen := map[string]bool{}
	for route, access := range middleware.AppAccessRoutes {
		_, path, _ := strings.Cut(route, " ")
		seen[path] = true
		var reason string
		for _, p := range deniedPrefixes {
			if strings.HasPrefix(path, p) {
				reason = "its route family " + p
			}
		}
		for _, a := range deniedActions {
			if strings.HasSuffix(path, "/"+a) {
				reason = "it shares access"
			}
		}
		if deniedPaths[path] {
			reason = "it is named on the deny list"
		}
		if line, ok := lines[route]; ok && !strings.Contains(line, "auth(") {
			reason = "it is a public route"
		}
		if reason != "" && access != middleware.AppDenied {
			t.Errorf("%s must be app-denied: %s", route, reason)
		}
	}
	for path := range deniedPaths {
		if !seen[path] {
			t.Errorf("the deny list names %s, which is not in AppAccessRoutes", path)
		}
	}
}

package apiparity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/shared/activity"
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

// The named exceptions are the routes an app's own token calls for itself,
// which a readonly user's apps keep reaching.
func TestGuard_ReadonlyAllowedPathsAreAppDenied(t *testing.T) {
	except := map[string]bool{middleware.AppLauncherPath: true, middleware.AppNotifySendPath: true, middleware.AppNotifyClearPath: true}
	for path := range middleware.ReadonlyAllowedPaths {
		if except[path] {
			continue
		}
		if middleware.AppAccessRoutes["POST "+path].Access != middleware.AppDenied {
			t.Errorf("POST %s is on ReadonlyAllowedPaths and must be app-denied", path)
		}
	}
}

func TestGuard_ReadScopePathsAreAppAllowed(t *testing.T) {
	for path := range middleware.ReadScopePaths {
		if middleware.AppAccessRoutes["GET "+path].Access != middleware.AppAllowed {
			t.Errorf("GET %s is readable with a read token and must be app-allowed", path)
		}
	}
}

func TestGuard_AppDenyCategories(t *testing.T) {
	deniedPrefixes := []string{
		"/api/v1/authserver/", "/api/v1/apps/", "/api/v1/audit/", "/api/v1/oauth/", "/api/v1/connection/", "/api/v1/desktop/", "/api/v1/import/ingest-",
	}
	// The apps module is the SPA's app management (session only) plus the
	// routes an app calls with its own token; of those, only these two are
	// app-allowed (set-app-launcher is reached through its own exception).
	// The connection list is a read; every other connection route shares.
	appTokenRoutes := map[string]bool{
		middleware.AppNotifySendPath: true, middleware.AppNotifyClearPath: true,
		"/api/v1/connection/get-connection-list": true,
	}
	// An app writes transactions, budget comments and import work only: every
	// write in these families changes structure or settings.
	deniedWriteFamilies := []string{
		"/api/v1/account/", "/api/v1/budget/", "/api/v1/category/", "/api/v1/currency/", "/api/v1/debt/",
		"/api/v1/label/", "/api/v1/payee/", "/api/v1/recurring/", "/api/v1/tag/", "/api/v1/user/",
		"/api/v1/onboarding/", "/api/v1/notification/",
	}
	importIn := map[string]bool{
		"/api/v1/transaction/import-transaction-list": true, "/api/v1/import/import-queued-event": true,
		"/api/v1/import/retry-event": true, "/api/v1/import/reimport-link": true,
	}
	commentWrites := map[string]bool{
		"/api/v1/budget/create-comment": true, "/api/v1/budget/update-comment": true, "/api/v1/budget/delete-comment": true,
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
	for route, entry := range middleware.AppAccessRoutes {
		method, path, _ := strings.Cut(route, " ")
		seen[path] = true
		var reason string
		for _, p := range deniedPrefixes {
			if strings.HasPrefix(path, p) && !appTokenRoutes[path] {
				reason = "its route family " + p
			}
		}
		for _, p := range deniedWriteFamilies {
			if method == "POST" && strings.HasPrefix(path, p) && !commentWrites[path] {
				reason = "it is a write in " + p
			}
		}
		if method == "POST" && strings.HasPrefix(path, "/api/v1/import/") && !importIn[path] {
			reason = "an app's import writes only bring data in"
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
		if reason != "" && entry.Access != middleware.AppDenied {
			t.Errorf("%s must be app-denied: %s", route, reason)
		}
	}
	for path := range deniedPaths {
		if !seen[path] {
			t.Errorf("the deny list names %s, which is not in AppAccessRoutes", path)
		}
	}
}

func TestGuard_EveryAppAllowedRouteHasAnAction(t *testing.T) {
	for route, r := range middleware.AppAccessRoutes {
		if r.Access != middleware.AppAllowed {
			continue
		}
		if !r.Subject.Valid() || !r.Verb.Valid() || (r.Kind != activity.KindRead && r.Kind != activity.KindWrite) {
			t.Errorf("%s is app-allowed but its action %+v is not a valid subject, verb and kind", route, r)
		}
		if r.Subject == activity.SubjectRequest || r.Verb == activity.VerbDenied {
			t.Errorf("%s is app-allowed but uses the generic action's subject or verb: %+v", route, r)
		}
	}
}

// A denied route keeps an action only so a personal token's entries read
// specifically; it is then a complete action on a POST route.
func TestGuard_AppDeniedRouteActionsAreComplete(t *testing.T) {
	for route, r := range middleware.AppAccessRoutes {
		if r.Access != middleware.AppDenied || (r.Subject == "" && r.Verb == "" && r.Kind == "") {
			continue
		}
		if !r.Subject.Valid() || !r.Verb.Valid() || (r.Kind != activity.KindRead && r.Kind != activity.KindWrite) ||
			!strings.HasPrefix(route, "POST ") {
			t.Errorf("%s is app-denied with an incomplete action or on a GET: %+v", route, r)
		}
	}
}

func TestGuard_ReadKindUsesReadVerbs(t *testing.T) {
	readVerbs := map[activity.Verb]bool{activity.VerbRead: true, activity.VerbPreviewed: true, activity.VerbExported: true}
	for route, r := range middleware.AppAccessRoutes {
		if r.Subject == "" {
			continue
		}
		if r.Kind == activity.KindRead && !readVerbs[r.Verb] {
			t.Errorf("%s is a read but its verb is %q", route, r.Verb)
		}
		if r.Kind == activity.KindWrite && readVerbs[r.Verb] {
			t.Errorf("%s is a write but its verb %q is a read verb", route, r.Verb)
		}
	}
}

func TestGuard_AppAllowedCount(t *testing.T) {
	n := 0
	for _, r := range middleware.AppAccessRoutes {
		if r.Access == middleware.AppAllowed {
			n++
		}
	}
	if n != 46 {
		t.Fatalf("%d app-allowed routes, want 46: opening or closing a route changes this number on purpose", n)
	}
}

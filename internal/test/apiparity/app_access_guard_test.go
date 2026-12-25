package apiparity

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/web/middleware"
)

// appClassifiedRouteLines scans every route registration an app token could
// reach, desktop included (routeSourceLines skips it because the parity
// harness never mounts it): only the private admin listener is left out.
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

// The redirect flow's read scope is frozen: exactly these nine GETs, each an
// app read.
func TestGuard_RedirectReadRoutesAreRegisteredGETs(t *testing.T) {
	registered := registeredRoutes(t)
	n := 0
	for route, r := range middleware.AppAccessRoutes {
		if !r.RedirectRead {
			continue
		}
		n++
		if !strings.HasPrefix(route, "GET ") || !registered[route] {
			t.Errorf("%s is a redirect read but not a registered GET route; the route was likely renamed", route)
		}
		if r.Permission != model.PermissionRead {
			t.Errorf("%s is a redirect read but needs %q, want %q", route, r.Permission, model.PermissionRead)
		}
	}
	if n != 9 {
		t.Fatalf("%d redirect-read routes, want the frozen 9", n)
	}
}

// A lapsed route must stay a real POST: a rename would otherwise strand a
// restricted user unable to log out or rotate a password. The named
// exceptions are the routes an app's own token calls for itself, which a
// readonly user's apps keep reaching.
func TestGuard_LapsedOKRoutesArePOSTs(t *testing.T) {
	lines := appClassifiedRouteLines(t)
	except := map[string]bool{
		"POST " + middleware.AppLauncherPath: true, "POST " + middleware.AppNotifySendPath: true, "POST " + middleware.AppNotifyClearPath: true,
	}
	for route, r := range middleware.AppAccessRoutes {
		if !r.LapsedOK {
			continue
		}
		if _, ok := lines[route]; !ok || !strings.HasPrefix(route, "POST ") {
			t.Errorf("%s is lapsed-OK but not a registered POST route; the route was likely renamed", route)
		}
		if r.AppReachable() && !except[route] {
			t.Errorf("%s is lapsed-OK and must be closed to apps", route)
		}
	}
}

func TestGuard_AppOnlyRoutes(t *testing.T) {
	want := map[string]bool{
		"POST " + middleware.AppLauncherPath: true, "POST " + middleware.AppNotifySendPath: true, "POST " + middleware.AppNotifyClearPath: true,
		"POST " + middleware.AppAskAIPath: true, "POST " + middleware.AppDecideAIPath: true,
	}
	for route, r := range middleware.AppAccessRoutes {
		if r.AppOnly != want[route] {
			t.Errorf("%s: AppOnly = %v, want %v", route, r.AppOnly, want[route])
		}
		if r.AppOnly && r.Permission != "" {
			t.Errorf("%s is app-only but also needs %q", route, r.Permission)
		}
	}
}

// "users" is the narrow read of who the user is and knows: no route with
// account, budget or transaction data may join it.
func TestGuard_UsersRoutes(t *testing.T) {
	want := map[string]bool{
		"GET /api/v1/connection/get-connection-list": true, "GET /api/v1/user/get-user-data": true,
	}
	for route, r := range middleware.AppAccessRoutes {
		if r.UsersOK != want[route] {
			t.Errorf("%s: UsersOK = %v, want %v", route, r.UsersOK, want[route])
		}
		if r.UsersOK && r.Permission != model.PermissionRead {
			t.Errorf("%s: a users route must be a read route, needs %q", route, r.Permission)
		}
		if r.Permission == model.PermissionUsers {
			t.Errorf("%s: mark it usersOK(reads(...)): read covers everything users does", route)
		}
	}
}

func TestGuard_ImportRoutes(t *testing.T) {
	want := map[string]bool{
		"POST /api/v1/transaction/import-transaction-list": true, "POST /api/v1/import/import-queued-event": true,
		"POST /api/v1/import/retry-event": true, "POST /api/v1/import/reimport-link": true,
	}
	for route, r := range middleware.AppAccessRoutes {
		if (r.Permission == model.PermissionImport) != want[route] {
			t.Errorf("%s needs %q, want import: %v", route, r.Permission, want[route])
		}
	}
}

func TestGuard_AppDenyCategories(t *testing.T) {
	deniedPrefixes := []string{
		"/api/v1/authserver/", "/api/v1/apps/", "/api/v1/audit/", "/api/v1/oauth/", "/api/v1/connection/", "/api/v1/desktop/", "/api/v1/import/ingest-",
	}
	// The apps module is the SPA's app management (session only) plus the
	// five routes an app calls with its own token.
	// The connection list is a read; every other connection route shares.
	appTokenRoutes := map[string]bool{
		middleware.AppLauncherPath: true, middleware.AppNotifySendPath: true, middleware.AppNotifyClearPath: true,
		middleware.AppAskAIPath: true, middleware.AppDecideAIPath: true,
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
		"start-bridge-connection", "get-bridge-connection", "call-bridge", "cancel-bridge-session", "sign-out-bridge", "search-bank-list",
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
		if reason != "" && entry.AppReachable() {
			t.Errorf("%s must be closed to apps: %s", route, reason)
		}
	}
	for path := range deniedPaths {
		if !seen[path] {
			t.Errorf("the deny list names %s, which is not in AppAccessRoutes", path)
		}
	}
}

// The launcher is the one app-reachable route without an action: an app's
// launcher call is not recorded.
func TestGuard_EveryAppReachableRouteHasAnAction(t *testing.T) {
	for route, r := range middleware.AppAccessRoutes {
		if !r.AppReachable() || route == "POST "+middleware.AppLauncherPath {
			continue
		}
		if !r.Subject.Valid() || !r.Verb.Valid() || (r.Kind != activity.KindRead && r.Kind != activity.KindWrite) {
			t.Errorf("%s is app-reachable but its action %+v is not a valid subject, verb and kind", route, r)
		}
		if r.Subject == activity.SubjectRequest || r.Verb == activity.VerbDenied {
			t.Errorf("%s is app-reachable but uses the generic action's subject or verb: %+v", route, r)
		}
	}
}

// A route closed to apps keeps an action only so a personal token's entries
// read specifically; it is then a complete action on a POST route.
func TestGuard_AppClosedRouteActionsAreComplete(t *testing.T) {
	for route, r := range middleware.AppAccessRoutes {
		if r.AppReachable() || (r.Subject == "" && r.Verb == "" && r.Kind == "") {
			continue
		}
		if !r.Subject.Valid() || !r.Verb.Valid() || (r.Kind != activity.KindRead && r.Kind != activity.KindWrite) ||
			!strings.HasPrefix(route, "POST ") {
			t.Errorf("%s is closed to apps with an incomplete action or on a GET: %+v", route, r)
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

func TestGuard_AppReachableCount(t *testing.T) {
	n := 0
	for _, r := range middleware.AppAccessRoutes {
		if r.AppReachable() {
			n++
		}
	}
	if n != 49 {
		t.Fatalf("%d app-reachable routes, want 49: opening or closing a route changes this number on purpose", n)
	}
}

// The app-only routes act as the calling app, so every credential that is not
// an app token of a current approval is refused with the frozen 401: a
// session, personal tokens, an mcp token and a redirect-flow read token, even
// one of the same embeddable client. It covers the whole stack, middleware and
// handlers; the middleware rule alone is pinned by TestAuth_AppPermissionAdmission.
func TestGuard_AppOnlyRoutesRefuseOtherCredentials(t *testing.T) {
	db := dbtest.NewSQLite(t)
	h := NewHarness(t, db)
	SeedFullPAT(t, h)
	SeedMCPToken(t, h)
	SeedAppRedirectReadToken(t, h)
	credentials := map[string]string{
		"session":                   h.Token(t, OwnerID, OwnerEmail),
		"full personal token":       FullPATToken,
		"ingest token":              IngestToken,
		"mcp token":                 MCPToken,
		"redirect read token":       ReadToken,
		"redirect read token (app)": AppRedirectReadToken,
	}
	for route, r := range middleware.AppAccessRoutes {
		if !r.AppOnly {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		for name, token := range credentials {
			req, err := http.NewRequest(method, h.URL()+path, strings.NewReader(`{"text":"x","id":"k"}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var body struct{ Message string }
			_ = json.NewDecoder(res.Body).Decode(&body)
			res.Body.Close()
			if res.StatusCode != http.StatusUnauthorized || body.Message != "Invalid access token" {
				t.Errorf("%s with a %s = %d %q, want the frozen 401", route, name, res.StatusCode, body.Message)
			}
		}
	}
}

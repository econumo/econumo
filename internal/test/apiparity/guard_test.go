// guard_test.go
package apiparity

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/web/middleware"
)

var routePatternRe = regexp.MustCompile(`"((?:GET|POST) /api/v1/[a-z-]+/[a-z-]+)"`)

// repoRoot resolves the repository root from this file's location, so every
// path a guard reads (route sources, the committed swagger.json) derives from
// one hand-counted ".." chain instead of several.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
}

// routeSourceLines scans the route-registration source files and maps each
// literal "METHOD /path" mux pattern to its registration source line, so a
// caller can also classify a route by HOW it is mounted (e.g. with or without
// the auth wrapper). Source-scanning (vs runtime introspection) is deliberate:
// http.ServeMux does not expose its patterns. If registration files move,
// update handlerGlobs — the guards failing loudly on zero matches protect
// against silently scanning nothing.
func routeSourceLines(t *testing.T) map[string]string {
	t.Helper()
	handlerGlobs := []string{"internal/*/api/routes.go"}
	// Excluded explicitly rather than by naming the files outside the glob, so
	// each reason survives the next refactor.
	excluded := map[string]bool{
		// The PRIVATE admin listener, served by a separate http.Server and
		// mounted on no public mux — so it has no parity scenario and no golden,
		// and scanning it would demand both. TestAdminRoutesAreNotOnThePublicMux
		// asserts the separation actually holds.
		"internal/admin/api/routes.go": true,
		// Mounted only in desktop mode (cfg.Desktop()), which the parity harness
		// never runs, so server goldens stay unchanged. Covered by
		// internal/server/desktop_profiles_test.go instead, including that a
		// server does not route them.
		"internal/desktop/api/routes.go": true,
	}
	routes := map[string]string{}
	for _, g := range handlerGlobs {
		files, err := filepath.Glob(filepath.Join(repoRoot(t), g))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if rel, rerr := filepath.Rel(repoRoot(t), f); rerr == nil && excluded[filepath.ToSlash(rel)] {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(string(src), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "//") {
					continue // a route quoted in a comment is not a registration
				}
				if m := routePatternRe.FindStringSubmatch(line); m != nil {
					routes[m[1]] = line
				}
			}
		}
	}
	if len(routes) == 0 {
		t.Fatal("route scan found nothing — handlerGlobs are stale")
	}
	return routes
}

func registeredRoutes(t *testing.T) map[string]bool {
	t.Helper()
	routes := map[string]bool{}
	for r := range routeSourceLines(t) {
		routes[r] = true
	}
	// minRoutes is a floor, not a target: it catches the scan silently finding
	// fewer routes than it used to, which happens for one of two reasons —
	// (1) a registration file moved outside handlerGlobs, or (2) a route is no
	// longer written as a literal "METHOD /path" string (e.g. built from a
	// constant or concatenation) so routePatternRe stops matching it. Update
	// handlerGlobs for cause (1); for cause (2), keep routes literal or extend
	// the regex. Raise minRoutes as routes are added — never lower it.
	// 102 -> 101 on 2026-07-31: set-currency-rate was deliberately removed
	// pre-release (fixed custom rates ride create/update-currency).
	// 101 -> 104 on 2026-08-03: sort-{category,tag,payee}-list added alongside
	// the move-* routes (the seven order-*-list routes were swapped 1:1, so
	// only the three bulk-sort routes are net new).
	// 104 -> 112 on 2026-08-05: the 8 label routes were added.
	// 112 -> 119 on 2026-09-09: the 7 import rule routes (rules stage) were added.
	// 119 -> 128 on 2026-09-07: the 9 oauth routes were added.
	// 128 -> 129 on 2026-09-13: oauth/complete-link (the link write moved off
	// the public callback onto an authenticated completion).
	// 129 -> 133 on 2026-09-23: +4 budget cell comment routes (get-comment-list,
	// create/update/delete-comment).
	// 133 -> 134 on 2026-10-11: transaction/get-account-transaction-list.
	// 134 -> 135 on 2026-11-03: report/get-net-worth-report.
	// 135 -> 141 on 2026-11-07: the 6 debt routes were added.
	// 141 -> 142 on 2026-11-08: debt/get-debt-forecast.
	// 142 -> 147 on 2026-11-11: merged main's 5 onboarding routes (finish-import,
	// save-categories, save-accounts, save-plan, get-plan-suggestions).
	// 147 -> 148 on 2026-11-11: onboarding/suggest-icon.
	// 148 -> 149 on 2026-11-11: onboarding/apply-suggested-icon.
	// 149 -> 151 on 2026-11-12: debt/add-debt-rule and debt/get-debt-rule-options.
	// 151 -> 150 on 2026-11-13: debts attach to budget elements, so the two
	// rule routes went (unreleased) and debt/reopen-debt was added.
	// 150 -> 151 on 2026-12-03: report/get-flow-report.
	// 151 -> 153 on 2026-12-04: user/request-user-deletion and
	// user/confirm-user-deletion.
	// 153 -> 154 on 2026-12-04: user/update-inactivity-period.
	// 154 -> 155 on 2026-12-05: user/schedule-user-deletion.
	// 155 -> 156 on 2026-12-09: import/get-bridge-list.
	// 156 -> 157 on 2026-12-09: import/get-pending-transaction-list.
	// 157 -> 158 on 2026-12-09: import/update-source-pending.
	// 158 -> 160 on 2026-12-10: onboarding/set-notifications-step and
	// onboarding/turn-on-reminder.
	const minRoutes = 160
	if len(routes) < minRoutes {
		t.Fatalf("route scan found only %d routes, want >= %d — a registration file moved outside handlerGlobs, or a route is no longer a literal \"METHOD /path\" string (see comment above)", len(routes), minRoutes)
	}
	return routes
}

// TestGuard_EveryRouteHasScenario fails when a registered route has no
// catalogue call — so a new endpoint cannot ship without landing in the
// smoke+parity safety net.
func TestGuard_EveryRouteHasScenario(t *testing.T) {
	covered := map[string]bool{}
	for _, sc := range Catalogue() {
		for _, c := range sc.Calls() {
			path := c.Path
			if i := strings.IndexByte(path, '?'); i >= 0 {
				path = path[:i]
			}
			covered[c.Method+" "+path] = true
		}
	}
	var missing []string
	for r := range registeredRoutes(t) {
		if !covered[r] {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		t.Errorf("routes with no catalogue scenario (add one):\n  %s", strings.Join(missing, "\n  "))
	}
}

// TestGuard_NoOrphanedGoldens fails when testdata/golden holds a file whose
// scenario was renamed or deleted — a stale golden that TestSmoke_Catalogue
// will never read again, silently rotting instead of being cleaned up.
func TestGuard_NoOrphanedGoldens(t *testing.T) {
	_, thisFile, _, _ := runtime.Caller(0)
	goldenDir := filepath.Join(filepath.Dir(thisFile), "testdata", "golden")
	files, err := filepath.Glob(filepath.Join(goldenDir, "*.golden"))
	if err != nil {
		t.Fatal(err)
	}
	scenarios := map[string]bool{}
	for _, sc := range Catalogue() {
		scenarios[sc.Name] = true
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".golden")
		if !scenarios[name] {
			t.Errorf("orphaned golden (scenario renamed or deleted): %s — delete the stale golden or restore the scenario", f)
		}
	}
}

// TestReadScopePathsAreRegisteredGETRoutes fails when a path in
// middleware.ReadScopePaths is not a registered GET route, e.g. after a rename,
// which would silently cut read-scoped apps off from it.
func TestReadScopePathsAreRegisteredGETRoutes(t *testing.T) {
	routes := registeredRoutes(t)
	for path := range middleware.ReadScopePaths {
		if !routes["GET "+path] {
			t.Errorf("ReadScopePaths has %q, but no registered GET route matches it; the route was likely renamed", path)
		}
	}
}

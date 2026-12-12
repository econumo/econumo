package sqlc

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Most of these statements cannot meet an app row today (the table's CHECK
// keeps its payment facts NULL and its state active or dismissed), so a missing
// kind predicate shows in no behavioural test; the generated SQL is read
// instead. The rekey conflicts match two rows and need it on both sides.
// InsertNotification and UpdateNotification write the low balance and daily
// reminder kinds alike: the repository refuses an app row before them, and
// the update also skips one by its predicate.
var lowBalanceStatements = map[string]int{
	"ListNotificationsByUser":                   1,
	"ListNotificationsByUserStates":             1,
	"ListUserIDsWithOpenNotifications":          1,
	"RekeyNotification":                         1,
	"DeleteNotificationRekeyConflictDeliveries": 2,
	"DeleteNotificationRekeyConflict":           2,
	"DeleteStaleNotificationCandidates":         1,
	"DeleteNotificationCandidate":               1,
	"DeleteOrphanNotificationDeliveries":        1,
	"DeleteOrphanNotifications":                 1,
	"DeleteExpiredNotificationDeliveries":       1,
	"ClearExpiredNotificationFacts":             1,
}

var commonNotificationStatements = []string{"GetNotification", "LockNotificationRow", "DismissNotification"}

var (
	lowBalancePredicate = regexp.MustCompile(`\bkind = 'low_balance'`)
	notAppPredicate     = regexp.MustCompile(`\bkind <> 'app'`)
)

func TestLowBalanceStatementsSelectTheirKind(t *testing.T) {
	for _, engine := range []string{"sqlite", "pgsql"} {
		t.Run(engine, func(t *testing.T) {
			queries := generatedQueries(t, filepath.Join("gen", engine))
			read := func(name string) string {
				t.Helper()
				q, ok := queries[name]
				if !ok {
					t.Fatalf("%s: no generated statement", name)
				}
				return q
			}
			for name, want := range lowBalanceStatements {
				if got := len(lowBalancePredicate.FindAllString(read(name), -1)); got != want {
					t.Errorf("%s carries kind = 'low_balance' %d times, want %d:\n%s", name, got, want, queries[name])
				}
			}
			if q := read("UpdateNotification"); !notAppPredicate.MatchString(q) {
				t.Errorf("UpdateNotification does not skip app rows:\n%s", q)
			}
			for _, name := range commonNotificationStatements {
				if q := read(name); strings.Contains(q, "low_balance") {
					t.Errorf("%s is common to every kind but names low_balance:\n%s", name, q)
				}
			}
		})
	}
}

// Every app statement names its kind, so a low balance id or row never reaches
// an app read or write. A new app statement in notifications.sql must be listed.
var appStatements = map[string]int{
	"GetAppNotification":                 1,
	"UpdateActiveAppNotification":        1,
	"ListActiveAppNotificationIDs":       1,
	"DeleteAppDeliveriesOfNotification":  1,
	"DeleteAppNotification":              1,
	"DeleteAppDeliveriesByClient":        1,
	"DeleteAppNotificationsByClient":     1,
	"DeleteAppDeliveriesByClientUser":    1,
	"DeleteAppNotificationsByClientUser": 1,
	"DeleteAppDeliveriesByUser":          1,
	"DeleteAppNotificationsByUser":       1,
	"DeleteExpiredAppDeliveriesOf":       1,
	"DeleteExpiredAppNotificationsOf":    1,
	"ListAppNotificationsByUser":         1,
	"ListWaitingAppNotificationPairs":    1,
	"ListExpiredAppNotifications":        1,
	"SkipPendingDeliveriesForApp":        1,
}

var (
	appPredicate = regexp.MustCompile(`\bkind = 'app'`)
	appInsert    = regexp.MustCompile(`^INSERT INTO notifications \(id, user_id, kind, [^)]*\)\s+VALUES \((\?|\$1), (\?|\$2), 'app', `)
)

func TestAppStatementsSelectTheirKind(t *testing.T) {
	for _, engine := range []string{"sqlite", "pgsql"} {
		t.Run(engine, func(t *testing.T) {
			queries := generatedQueriesIn(t, filepath.Join("gen", engine, "notifications.sql.go"))
			for name, want := range appStatements {
				q, ok := queries[name]
				if !ok {
					t.Errorf("%s: no generated statement", name)
					continue
				}
				if got := len(appPredicate.FindAllString(q, -1)); got != want {
					t.Errorf("%s carries kind = 'app' %d times, want %d:\n%s", name, got, want, q)
				}
			}
			if q, ok := queries["InsertAppNotification"]; !ok || !appInsert.MatchString(q) {
				t.Errorf("InsertAppNotification does not write the literal kind 'app':\n%s", q)
			}
			for name := range queries {
				if _, listed := appStatements[name]; strings.Contains(name, "App") && !listed && name != "InsertAppNotification" {
					t.Errorf("%s is an app statement missing from appStatements", name)
				}
			}
		})
	}
}

// generatedQueries maps each sqlc statement name to its SQL, the body of the
// statement after its "-- name:" line, as the generated package runs it.
func generatedQueries(t *testing.T, dir string) map[string]string {
	t.Helper()
	return generatedQueriesIn(t, filepath.Join(dir, "*.sql.go"))
}

func generatedQueriesIn(t *testing.T, pattern string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(pattern)
	if err != nil || len(files) == 0 {
		t.Fatalf("generated files %s: %v", pattern, err)
	}
	out := map[string]string{}
	fset := token.NewFileSet()
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || !strings.HasPrefix(s, "-- name: ") {
				return true
			}
			header, body, _ := strings.Cut(s, "\n")
			fields := strings.Fields(header)
			if len(fields) < 3 {
				t.Fatalf("%s: malformed statement header %q", path, header)
			}
			out[fields[2]] = body
			return true
		})
	}
	return out
}
